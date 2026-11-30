package encode

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Result describes the outcome of running hbbatch for one file.
type Result struct {
	Success  bool
	Skip     bool // hbbatch skipped the file (recoverable, no output written)
	ExitCode int
	Stderr   string
}

// Encoder runs hbbatch.sh for a single file.
type Encoder struct {
	hbbatchPath string
	env         []string
	dryRun      bool
}

// NewEncoder creates an Encoder that execs hbbatchPath with the given
// environment variables. When dryRun is true, hbbatch is invoked with
// DRY_RUN=1 so it only prints the would-be command.
func NewEncoder(hbbatchPath string, env []string, dryRun bool) *Encoder {
	return &Encoder{
		hbbatchPath: hbbatchPath,
		env:         env,
		dryRun:      dryRun,
	}
}

// Encode runs hbbatch for the given source and output paths. It honors
// hbbatch's exit-code contract:
//
//	0 = success, 1 = skip/recoverable (probe failure or similar), other = hard failure.
//
// hbbatch's combined output is logged only as a bounded, progress-stripped
// excerpt: HandBrakeCLI's "\r"-separated "% done" stream would otherwise
// flood the container logs. The excerpt keeps every diagnostic clue
// (exit codes, libhb work result, error lines, encode summary).
func (e *Encoder) Encode(ctx context.Context, sourcePath, outputPath string) (*Result, error) {
	args := []string{sourcePath}
	if e.dryRun {
		args = append([]string{"-n"}, args...)
	}

	env := append(e.env, "OUTPUT_FILE="+outputPath)

	cmd := exec.CommandContext(ctx, e.hbbatchPath, args...)
	cmd.Env = env

	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start).Round(time.Second)

	result := &Result{ExitCode: -1}
	switch exitErr := err.(type) {
	case nil:
		result.ExitCode = 0
	case *exec.ExitError:
		result.ExitCode = exitErr.ExitCode()
		if result.ExitCode == -1 {
			// Process died from a signal (SIGKILL, SIGTERM, ...).
			log.Printf("encode: hbbatch killed by signal (%v): file=%s elapsed=%v", exitErr, sourcePath, elapsed)
		} else {
			log.Printf("encode: hbbatch exited with code %d: file=%s elapsed=%v", result.ExitCode, sourcePath, elapsed)
		}
	default:
		result.ExitCode = -1
		result.Stderr = fmt.Sprintf("hbbatch invocation error: %v", err)
		log.Printf("encode: hbbatch invocation error: file=%s err=%v", sourcePath, err)
		return result, nil
	}

	// If hbbatch exited non-zero (including -1 signal termination) but the
	// encode succeeded internally (libhb: work result = 0 in its output),
	// mask the exit code to 0 so the watcher's exit code contract
	// (0=success, 1=skip, 2+=hard failure) works correctly.
	if result.ExitCode != 0 && strings.Contains(string(out), "libhb: work result = 0") {
		log.Printf("encode: masking hbbatch exit code %d to 0 (libhb: work result = 0 in output): file=%s", result.ExitCode, sourcePath)
		result.ExitCode = 0
	}

	// Bounded diagnostic excerpt, with HandBrake's progress spam removed.
	excerpt := SummarizeOutput(out, 40)

	switch result.ExitCode {
	case 0:
		result.Success = true
		result.Stderr = excerpt
		log.Printf("encode complete: file=%s elapsed=%v", sourcePath, elapsed)
	case 1:
		result.Success = false
		result.Skip = true
		result.Stderr = excerpt
		log.Printf("encode skipped by hbbatch: file=%s elapsed=%v", sourcePath, elapsed)
	default:
		result.Success = false
		result.Stderr = excerpt
		log.Printf("encode failed: file=%s exit=%d elapsed=%v", sourcePath, result.ExitCode, elapsed)
	}

	if !result.Success && excerpt != "" {
		log.Printf("hbbatch output excerpt for %s (progress lines removed):\n%s", sourcePath, excerpt)
	}

	return result, nil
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
			// by hbbatch's "Last progress" line instead.
			continue
		}
		lines = append(lines, ln)
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

// EnvFor builds the environment slice for hbbatch from config values.
// PATH is included so that commands hbbatch invokes (jq, ffprobe, mkdir,
// dirname, etc.) are found by the shell even though we replace the entire
// environment.
func EnvFor(inputDir, outputDir, presetFile, presetName, handBrake, ffProbe string, dryRun bool) []string {
	env := []string{
		"INPUT_DIR=" + inputDir,
		"OUTPUT_DIR=" + outputDir,
		"PRESET_FILE=" + presetFile,
		"PRESET_NAME=" + presetName,
		"HAND_BRAKE=" + handBrake,
		"FFPROBE=" + ffProbe,
		"PATH=" + envOrDefaultPath(),
	}
	if dryRun {
		env = append(env, "DRY_RUN=1")
	} else {
		env = append(env, "DRY_RUN=0")
	}
	return env
}

// envOrDefaultPath returns the current PATH, or a sane default if unset.
func envOrDefaultPath() string {
	if p := os.Getenv("PATH"); p != "" {
		return p
	}
	return "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
}

// IsRecoverable reports whether an exit code means the file should be
// retried later rather than abandoned.
func IsRecoverable(exitCode int) bool {
	return exitCode == 1 || exitCode == -1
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
