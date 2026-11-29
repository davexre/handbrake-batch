package encode

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
)

// Result describes the outcome of running hbbatch for one file.
type Result struct {
	Success   bool
	Skip      bool      // output already existed; not encoded
	ExitCode  int
	Stderr    string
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
//   0 = success, 1 = skip/recoverable (output exists or similar), other = hard failure.
func (e *Encoder) Encode(ctx context.Context, sourcePath, outputPath string) (*Result, error) {
	args := []string{sourcePath}
	if e.dryRun {
		args = append([]string{"-n"}, args...)
	}

	env := append(e.env, "OUTPUT_FILE="+outputPath)

	cmd := exec.CommandContext(ctx, e.hbbatchPath, args...)
	cmd.Env = env

	out, err := cmd.CombinedOutput()
	result := &Result{
		ExitCode: -1,
		Stderr:   string(out),
	}

	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
			log.Printf("DEBUG: hbbatch process exited with code %d (stderr: %q)", result.ExitCode, string(out))
		} else {
			result.ExitCode = -1
			result.Stderr = fmt.Sprintf("hbbatch invocation error: %v\n%s", err, result.Stderr)
			log.Printf("DEBUG: hbbatch invocation error: %v", err)
		}
	} else {
		result.ExitCode = 0
		log.Printf("DEBUG: hbbatch process exited cleanly (exit code 0)")
	}

	// If HandBrakeCLI exited non-zero (including -1 signal termination) but the
	// encode succeeded internally (libhb: work result = 0), mask the exit code to 0
	// so the watcher's exit code contract (0=success, 1=skip, 2+=hard failure) works correctly.
	if result.ExitCode != 0 && strings.Contains(string(out), "libhb: work result = 0") {
		result.ExitCode = 0
		log.Printf("DEBUG: Masked non-zero exit code %d to 0 due to libhb: work result = 0", result.ExitCode)
	}

	// Always log hbbatch's output so we can see what HandBrakeCLI is doing,
	// even on success (transcodes that finish instantly are suspicious).
	if len(result.Stderr) > 0 {
		log.Printf("hbbatch output for %s:\n%s", sourcePath, result.Stderr)
	}

	switch result.ExitCode {
	case 0:
		result.Success = true
	case 1:
		result.Success = false
		result.Skip = true
	default:
		result.Success = false
	}

	return result, nil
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
	log.Printf("DEBUG IsRecoverable: exitCode=%d", exitCode)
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
	log.Printf("DEBUG FormatError: trimmed=%q rawStderr=%q", trimmed, r.Stderr)
	if trimmed == "" {
		trimmed = fmt.Sprintf("exit code %d", r.ExitCode)
	}
	return fmt.Sprintf("fail: %s — %s", sourcePath, trimmed)
}
