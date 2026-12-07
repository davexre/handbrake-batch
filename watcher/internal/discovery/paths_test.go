package discovery

import (
	"path/filepath"
	"testing"

	"handbrake-batch/watcher/internal/config"
	"handbrake-batch/watcher/internal/state"
)

// The sidecar derivation (ADR 0011): byte-identical to the legacy
// location next to the output when no work root is configured, and
// re-rooted under the work root — mirroring the output tree's
// structure — when one is.
func TestPathsSidecar(t *testing.T) {
	const (
		input      = "/input"
		output     = "/output"
		work       = "/work"
		processing = "/output/.processing"
	)
	final := filepath.Join(output, "Movies", "Night.m4v")

	t.Run("no work root: the legacy location, byte-identical", func(t *testing.T) {
		paths := NewPaths(input, output, processing)
		if got := paths.Sidecar(final); got != state.SidecarPath(final) {
			t.Errorf("Sidecar = %q, want the legacy %q", got, state.SidecarPath(final))
		}
		if paths.Relocated() {
			t.Error("Relocated must be false without a work root")
		}
	})

	t.Run("work root equal to output: still the legacy location", func(t *testing.T) {
		paths := NewPaths(input, output, processing)
		paths.SetWorkRoot(output)
		if got := paths.Sidecar(final); got != state.SidecarPath(final) {
			t.Errorf("Sidecar = %q, want the legacy %q", got, state.SidecarPath(final))
		}
		if paths.Relocated() {
			t.Error("Relocated must be false when the work root IS the output tree")
		}
	})

	t.Run("work root: re-rooted, mirroring the output tree", func(t *testing.T) {
		paths := NewPaths(input, output, work+"/.processing")
		paths.SetWorkRoot(work)
		if !paths.Relocated() {
			t.Fatal("Relocated must be true under a separate work root")
		}
		want := filepath.Join(work, "Movies", "Night.m4v.failed")
		if got := paths.Sidecar(final); got != want {
			t.Errorf("Sidecar = %q, want the re-rooted %q", got, want)
		}
	})

	t.Run("a final path outside the output tree falls back to legacy", func(t *testing.T) {
		paths := NewPaths(input, output, work+"/.processing")
		paths.SetWorkRoot(work)
		stray := "/elsewhere/x.m4v"
		if got := paths.Sidecar(stray); got != state.SidecarPath(stray) {
			t.Errorf("Sidecar of a stray path = %q, want the legacy fallback", got)
		}
	})
}

// The sidecar follows the MAPPED final (ADR 0010 + 0011 compose): a
// rule that rewrites where the output lands also rewrites where its
// sidecar lives under the work root.
func TestPathsSidecarThroughMapping(t *testing.T) {
	paths := NewPaths("/input", "/output", "/work/.processing")
	paths.SetMapping(mustMapping(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Film Library/"},
	))
	paths.SetWorkRoot("/work")

	final := paths.Final("movies/Night.mkv")
	if want := filepath.Join("/output", "Film Library", "Night.m4v"); final != want {
		t.Fatalf("Final = %q, want %q", final, want)
	}
	want := filepath.Join("/work", "Film Library", "Night.m4v.failed")
	if got := paths.Sidecar(final); got != want {
		t.Errorf("Sidecar = %q, want the mapped, re-rooted %q", got, want)
	}
}
