// Package encode runs HandBrakeCLI for a single file. It absorbed
// hbbatch's per-file pipeline per docs/adr/0001-absorb-hbbatch-into-watcher.md:
// probe, apply the Selection policy (internal/selection), build the
// HandBrakeCLI arguments, run with live output streaming, and post-process
// (work-result masking, bounded excerpt, progress extraction).
//
// The exit-code contract between watcher and transcoder is now an internal
// struct instead of a shell contract:
//
//	Success = HandBrakeCLI exited 0 (or was masked to 0 — see below)
//	Skip     = recoverable: probe failure, no audio, missing input, dry run
//	          (hbbatch's exit-code-1 skips)
//	failure  = anything else; the caller retries with backoff
//
// HandBrakeCLI can exit non-zero (e.g. exit 2: HB_ERROR_WRONG_INPUT) even
// when the encode succeeded internally ("libhb: work result = 0" in its
// output); as in hbbatch, such exits are masked to success.
package encode

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"handbrake-batch/watcher/internal/selection"
)

// Result describes the outcome of encoding one file.
type Result struct {
	Success      bool
	Skip         bool // recoverable: probe failure, no audio, missing input, dry run
	ExitCode     int
	Stderr       string
	LastProgress string // last "Encoding: task N of M, X %" line observed
	Decision     *selection.Decision
	// Args is the exact HandBrakeCLI argument vector the encode ran
	// with (ADR 0017) — the parameters the completion record
	// persists beside the Selection's reasons. Set whenever a
	// Decision is.
	Args []string
}

// Encoder probes and encodes one file at a time with HandBrakeCLI.
type Encoder struct {
	handBrakePath string
	ffprobePath   string
	presetFile    string
	presetName    string
	dryRun        bool
	audioSlots    *audioSlots
}

// NewEncoder creates an Encoder. presetFile/presetName control HandBrake's
// encoding parameters; ffprobePath drives the Selection probe.
//
// The preset's two AudioList slots are translated to per-track CLI
// settings here, once: HandBrakeCLI ignores AudioList for tracks picked
// with --audio, so without this translation both output slots silently
// fall back to HandBrakeCLI's default audio (issue #36, ADR 0008). A
// preset that loads but doesn't translate is a loud warning plus
// today's command line — warn-and-encode-anyway, the operator's chosen
// failure policy — never a silent guess at settings. (A preset that
// cannot load at all never gets this far: main's VerifyPreset gate
// refuses to start first.)
func NewEncoder(handBrakePath, ffprobePath, presetFile, presetName string, dryRun bool) *Encoder {
	slots, err := loadAudioSlots(presetFile, presetName)
	if err != nil {
		log.Printf("encode: preset audio slots not translated: %v — both audio tracks will use HandBrakeCLI's defaults; fix the preset to enforce the two-slot contract (issue #36, ADR 0008)", err)
	}
	return &Encoder{
		handBrakePath: handBrakePath,
		ffprobePath:   ffprobePath,
		presetFile:    presetFile,
		presetName:    presetName,
		dryRun:        dryRun,
		audioSlots:    slots,
	}
}

// progressRe matches HandBrakeCLI's progress stream lines:
//
//	Encoding: task 1 of 2, 45.32 % (81.23 fps, avg 72.10 fps, ETA ...)
var progressRe = regexp.MustCompile(`^Encoding: task (\d+) of (\d+), ([0-9]+(?:\.[0-9]+)?) %`)

// Encode probes sourcePath, applies the Selection policy, and runs
// HandBrakeCLI writing to outputPath (the .processing staging copy; the
// watcher publishes it). onProgress, if non-nil, receives the live encode
// percentage. The command honors ctx cancellation (source changed mid-encode).
func (e *Encoder) Encode(ctx context.Context, sourcePath, outputPath string, onProgress func(percent float64), override *selection.Override) (*Result, error) {
	result := &Result{ExitCode: -1}

	// --------------------------------------------------------------
	// Probe and select, as hbbatch's process_file did. Probe and
	// selection failures are skips: recoverable, no output written, not
	// worth burning retry attempts.
	// --------------------------------------------------------------

	probe, err := selection.ProbeFile(e.ffprobePath, sourcePath)
	if err != nil {
		result.Skip = true
		result.Stderr = fmt.Sprintf("probe failed: %v", err)
		log.Printf("encode skipped: probe failed: file=%s err=%v", sourcePath, err)
		return result, nil
	}

	decision, err := selection.Decide(probe)
	if err != nil {
		result.Skip = true
		result.Stderr = fmt.Sprintf("selection failed: %v", err)
		log.Printf("encode skipped: %v: file=%s", err, sourcePath)
		return result, nil
	}
	// A one-shot operator override (ADR 0018) outranks the rule's
	// picks before anything renders — the exact invocation and the
	// encode-details record show what actually ran.
	if override != nil {
		decision.Apply(*override)
	}
	result.Decision = decision

	log.Printf("selection: file=%s audio=track %d (%s) reason=%s subtitle=%s",
		sourcePath, decision.Audio.Track, decision.Audio.Language, decision.Audio.Reason,
		subtitleSummary(decision.Subtitle))

	// hbbatch verified the input still exists right before encoding (the
	// stability gate makes this unlikely, but a file may be unlinked in
	// the window between enqueue and encode).
	if info, err := os.Stat(sourcePath); err != nil || info.IsDir() {
		result.Skip = true
		result.Stderr = "input file does not exist or is not a regular file"
		log.Printf("encode skipped: input missing: file=%s", sourcePath)
		return result, nil
	}

	args := e.buildArgs(decision, sourcePath, outputPath)
	// The exact invocation rides the Result (ADR 0017): the
	// completion record persists the parameters beside the
	// Selection's reasons.
	result.Args = args

	// --------------------------------------------------------------
	// Dry run: show the command, encode nothing. Reported as a skip so
	// the watcher cleanly drops the job instead of trying to publish a
	// file that was never written.
	// --------------------------------------------------------------

	if e.dryRun {
		result.Skip = true
		result.Stderr = "DRY RUN: " + strings.Join(args, " ")
		log.Printf("DRY RUN: HandBrakeCLI command: %q", args)
		return result, nil
	}

	// hbbatch created the output's parent directory (mirrored paths can
	// nest deeper than the processing dir itself).
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o775); err != nil {
		result.Stderr = fmt.Sprintf("creating output directory: %v", err)
		return result, nil
	}

	start := time.Now()

	// --------------------------------------------------------------
	// Run HandBrakeCLI with live output streaming: the carriage-return
	// progress flood is parsed as it arrives and never accumulated or
	// logged, while every diagnostic line is collected for the bounded
	// excerpt below.
	// --------------------------------------------------------------

	cmd := exec.CommandContext(ctx, e.handBrakePath, args...)
	pr, pw, err := os.Pipe()
	if err != nil {
		result.Stderr = fmt.Sprintf("pipe: %v", err)
		return result, nil
	}
	cmd.Stdout, cmd.Stderr = pw, pw

	startErr := cmd.Start()
	pw.Close() // the child holds its own dup; closing ours lets the reader see EOF at exit
	if startErr != nil {
		pr.Close()
		result.Stderr = fmt.Sprintf("HandBrakeCLI invocation error: %v", startErr)
		log.Printf("encode: HandBrakeCLI invocation error: file=%s err=%v", sourcePath, startErr)
		return result, nil
	}

	var collected []byte
	var lastProgress string
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		// HandBrakeCLI separates its progress frames with carriage
		// returns and its diagnostics with newlines; treat both.
		scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
			if atEOF && len(data) == 0 {
				return 0, nil, nil
			}
			if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
				return i + 1, data[:i], nil
			}
			if atEOF {
				return len(data), data, nil
			}
			return 0, nil, nil
		})
		for scanner.Scan() {
			line := scanner.Text()
			if m := progressRe.FindStringSubmatch(line); m != nil {
				lastProgress = line
				if onProgress != nil {
					if pct, perr := strconv.ParseFloat(m[3], 64); perr == nil {
						onProgress(pct)
					}
				}
				continue // progress frames never enter the collected log
			}
			collected = append(collected, line...)
			collected = append(collected, '\n')
		}
	}()

	waitErr := cmd.Wait()
	<-done
	pr.Close()

	switch exitErr := waitErr.(type) {
	case nil:
		result.ExitCode = 0
	case *exec.ExitError:
		result.ExitCode = exitErr.ExitCode()
		if result.ExitCode == -1 {
			// Process died from a signal (SIGKILL, SIGTERM, ...).
			log.Printf("encode: HandBrakeCLI killed by signal (%v): file=%s", exitErr, sourcePath)
		} else {
			log.Printf("encode: HandBrakeCLI exited with code %d: file=%s", result.ExitCode, sourcePath)
		}
	default:
		result.ExitCode = -1
		result.Stderr = fmt.Sprintf("HandBrakeCLI invocation error: %v", waitErr)
		log.Printf("encode: HandBrakeCLI invocation error: file=%s err=%v", sourcePath, waitErr)
		return result, nil
	}

	// If HandBrakeCLI exited non-zero (including -1 signal termination) but
	// the encode succeeded internally (libhb: work result = 0 in its output),
	// mask the exit code to 0 so the result contract works correctly.
	// (Both hbbatch and the earlier Go wrapper did this; exit 2 with a good
	// work result is HandBrakeCLI's known wrong-input quirk.)
	if result.ExitCode != 0 && bytes.Contains(collected, []byte("libhb: work result = 0")) {
		log.Printf("encode: masking HandBrakeCLI exit code %d to 0 (libhb: work result = 0 in output): file=%s",
			result.ExitCode, sourcePath)
		result.ExitCode = 0
	}

	// Bounded diagnostic excerpt, with HandBrake's progress spam removed.
	excerpt := SummarizeOutput(collected, 40)
	result.LastProgress = lastProgress

	elapsed := time.Since(start).Round(time.Second)

	switch result.ExitCode {
	case 0:
		result.Success = true
		result.Stderr = excerpt
		log.Printf("encode complete: file=%s elapsed=%v", sourcePath, elapsed)
	case 1:
		// HandBrakeCLI's own exit 1 (rare; not its documented error
		// codes). Preserve the old shell contract's mapping of 1 to a
		// recoverable skip.
		result.Skip = true
		result.Stderr = excerpt
		log.Printf("encode skipped by HandBrakeCLI exit 1: file=%s elapsed=%v", sourcePath, elapsed)
	default:
		result.Stderr = excerpt
		log.Printf("encode failed: file=%s exit=%d elapsed=%v", sourcePath, result.ExitCode, elapsed)
	}

	if !result.Success && excerpt != "" {
		log.Printf("HandBrakeCLI output excerpt for %s (progress lines removed):\n%s", sourcePath, excerpt)
	}

	return result, nil
}

// buildArgs constructs the HandBrakeCLI command: the preset (all video
// and container parameters), the selected audio track duplicated into
// the preset's two audio output slots, the translated per-slot audio
// settings (HandBrakeCLI ignores a preset's AudioList for --audio
// tracks, so the slots must ride the command line — issue #36, ADR
// 0008), and the subtitle decision (a specific burned-in track, or
// HandBrake's Foreign Audio Scan, burned in), and the normalized
// Title tag — the saved name, so metadata can't contradict the
// library (issue #72, ADR 0020).
func (e *Encoder) buildArgs(decision *selection.Decision, sourcePath, outputPath string) []string {
	audioTrack := strconv.Itoa(decision.Audio.Track)
	args := []string{
		"--preset-import-file", e.presetFile,
		"--preset", e.presetName,
		"--audio", audioTrack + "," + audioTrack,
	}
	args = append(args, e.audioSlots.args()...)

	switch decision.Subtitle.Mode {
	case selection.ModeNone:
		// The operator override (ADR 0018): no subtitle flags at all.
	case selection.ModeForced, selection.ModeEnglish:
		args = append(args,
			"--subtitle", strconv.Itoa(decision.Subtitle.Track),
			"--subtitle-burned", "1",
		)
	default: // selection.ModeScan
		args = append(args,
			"--subtitle", "scan",
			"--subtitle-burned", "1",
		)
	}

	// Normalize the Title tag (issue #72, ADR 0020): the source's
	// embedded title can surface in Plex as the old name; the tag
	// matches the name we're saving the file as — the output's base
	// name, extension stripped — so the library reads one identity.
	args = append(args,
		"--metadata", "title="+strings.TrimSuffix(filepath.Base(outputPath), filepath.Ext(outputPath)),
	)

	return append(args, "-i", sourcePath, "-o", outputPath)
}

// subtitleSummary renders the subtitle half of the selection for one log
// line, mirroring the intent of hbbatch's printed decision block.
func subtitleSummary(s selection.SubtitleDecision) string {
	switch s.Mode {
	case selection.ModeForced:
		return fmt.Sprintf("forced track %d (%s) burned in", s.Track, s.Language)
	case selection.ModeEnglish:
		return fmt.Sprintf("English track %d (%s) burned in", s.Track, s.Language)
	default:
		return "Foreign Audio Scan burned in"
	}
}

// SummarizeOutput flattens HandBrakeCLI's carriage-return progress
// stream, drops the repetitive "Encoding: task N of M, X %" updates and
// blank lines, and returns at most maxLines of the remainder (keeping
// the tail, which holds the error and work-result lines). This keeps a
// single run diagnosable without flooding the container logs.
func SummarizeOutput(out []byte, maxLines int) string {
	flat := strings.ReplaceAll(string(out), "\r", "\n")
	var lines []string
	for _, ln := range strings.Split(flat, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		if strings.Contains(ln, "Encoding: task") {
			// Progress spam; the last observed percentage is preserved
			// by Result.LastProgress instead.
			continue
		}
		lines = append(lines, ln)
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

// FormatError produces a human-readable one-line error from a Result.
func (r *Result) FormatError(sourcePath string) string {
	if r.Skip {
		return fmt.Sprintf("skip: %s", sourcePath)
	}
	if r.Success {
		return fmt.Sprintf("success: %s", sourcePath)
	}
	trimmed := strings.TrimSpace(r.Stderr)
	if trimmed == "" {
		trimmed = fmt.Sprintf("exit code %d", r.ExitCode)
	} else if strings.Contains(trimmed, "\n") {
		// Keep the log line bounded; the full excerpt was already
		// logged when the failure was detected. The tail holds the
		// most diagnostic value (work result, error summary).
		lines := strings.Split(trimmed, "\n")
		const keep = 3
		if len(lines) > keep {
			lines = lines[len(lines)-keep:]
		}
		trimmed = strings.Join(lines, " | ")
	}
	return fmt.Sprintf("fail: %s — %s", sourcePath, trimmed)
}
