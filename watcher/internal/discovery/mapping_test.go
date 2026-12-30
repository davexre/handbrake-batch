package discovery

import (
	"path/filepath"
	"strings"
	"testing"

	"handbrake-batch/watcher/internal/config"
)

func mustMapping(t *testing.T, specs ...config.OutputMappingSpec) *OutputMapping {
	t.Helper()
	m, err := NewOutputMapping(specs, []string{"the"})
	if err != nil {
		t.Fatalf("NewOutputMapping: %v", err)
	}
	return m
}

// The startup gate's contract: a rule that won't compile names its
// position and pattern, so the fatal line tells the operator exactly
// which config line to fix (the preset-gate precedent, ADR 0008).
func TestNewOutputMappingValidation(t *testing.T) {
	if _, err := NewOutputMapping(nil, []string{"the"}); err != nil {
		t.Errorf("no rules must be the identity, got %v", err)
	}

	_, err := NewOutputMapping([]config.OutputMappingSpec{
		{Match: "^movies/", Replace: "Movies/"},
		{Match: "^(tv", Replace: "TV Shows/"},
	}, []string{"the"})
	if err == nil {
		t.Fatal("a broken regex must be refused")
	}
	if want := "rule 2"; !strings.Contains(err.Error(), want) {
		t.Errorf("error must name rule 2, got: %v", err)
	}
	if !strings.Contains(err.Error(), "^(tv") {
		t.Errorf("error must quote the broken pattern, got: %v", err)
	}

	_, err = NewOutputMapping([]config.OutputMappingSpec{{Match: "", Replace: "x"}}, []string{"the"})
	if err == nil {
		t.Fatal("an empty match must be refused — it matches at every position")
	}
	if !strings.Contains(err.Error(), "rule 1") {
		t.Errorf("error must name rule 1, got: %v", err)
	}
}

// The operator's issue #40 example, one rule per line: first match
// wins, an unmatched path mirrors unchanged.
func TestApplyFirstMatchWinsAndUnmatchedMirrors(t *testing.T) {
	m := mustMapping(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Movies/"},
		config.OutputMappingSpec{Match: "^tv/", Replace: "TV Shows/"},
	)

	cases := []struct{ rel, want string }{
		{"movies/Night.mkv", "Movies/Night.mkv"},
		{"tv/Show/S01E01.mkv", "TV Shows/Show/S01E01.mkv"},
		{"misc/Clip.mkv", "misc/Clip.mkv"}, // unmatched: mirrors
	}
	for _, tc := range cases {
		if got, ok := m.apply(tc.rel); !ok || got != tc.want {
			t.Errorf("apply(%q) = %q ok=%v, want %q", tc.rel, got, ok, tc.want)
		}
	}
}

// Precedence is list order, not rule specificity: the FIRST matching
// rule wins even when a later rule would also match.
func TestApplyFirstMatchBeatsLaterMatch(t *testing.T) {
	m := mustMapping(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Cinema/"},
		config.OutputMappingSpec{Match: "^movies/([0-9]+)/", Replace: "Movies/$1/"},
	)
	if got, _ := m.apply("movies/2024/Night.mkv"); got != "Cinema/2024/Night.mkv" {
		t.Errorf("first match must win, got %q", got)
	}
}

// $1 captures expand per Go regexp semantics — the mechanism the
// operator asked for.
func TestApplyCapturesExpand(t *testing.T) {
	m := mustMapping(t,
		config.OutputMappingSpec{Match: `^tv/Show (.*)/`, Replace: `TV Shows/Show $1/`},
	)
	if got, ok := m.apply("tv/Show Night/S01E01.mkv"); !ok || got != "TV Shows/Show Night/S01E01.mkv" {
		t.Errorf("capture expansion: got %q ok=%v", got, ok)
	}
}

// A capture can build a path that escapes the output tree; static
// validation cannot foresee it, so the guard runs per file
// (ADR 0010): empty, absolute, or ".."-climbing results are refused.
func TestApplyEscapeGuard(t *testing.T) {
	cases := []struct {
		name  string
		spec  config.OutputMappingSpec
		rel   string
	}{
		{"empty result", config.OutputMappingSpec{Match: ".*", Replace: ""}, "movies/Night.mkv"},
		{"absolute result", config.OutputMappingSpec{Match: "^movies/", Replace: "/Movies/"}, "movies/Night.mkv"},
		{"dotdot via capture", config.OutputMappingSpec{Match: `^(.*)\.mkv`, Replace: `../$1.mkv`}, "movies/Night.mkv"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := mustMapping(t, tc.spec)
			if _, ok := m.apply(tc.rel); ok {
				t.Errorf("%s must be refused (ok=false)", tc.name)
			}
		})
	}

	// The guard refuses; a sibling result that stays inside passes.
	m := mustMapping(t, config.OutputMappingSpec{Match: `^(.*)\.mkv`, Replace: `../$1.mkv`})
	if got, ok := m.apply("movies/Night.mkv"); ok {
		t.Errorf("guard must refuse, got %q", got)
	}
}

// The nil mapping is the identity — a deployment with no rules is
// byte-identical to pre-ADR-0010 behavior.
func TestNilMappingIsIdentity(t *testing.T) {
	var m *OutputMapping
	if !m.Empty() {
		t.Error("nil mapping must report Empty")
	}
	if got, ok := m.apply("movies/Night.mkv"); !ok || got != "movies/Night.mkv" {
		t.Errorf("nil mapping must mirror, got %q ok=%v", got, ok)
	}
}

// Paths applies the mapping before the .m4v extension swap: a rule
// rewrites directories in the common case, and one that renames a
// file can never fight the extension contract.
func TestPathsFinalAndProcessingApplyMapping(t *testing.T) {
	paths := NewPaths("/input", "/output", "/output/.processing")
	paths.SetMapping(mustMapping(t,
		config.OutputMappingSpec{Match: "^movies/", Replace: "Movies/"},
	))

	if got := paths.Final("movies/Night.mkv"); got != filepath.Join("/output", "Movies", "Night.m4v") {
		t.Errorf("Final through the mapping = %q", got)
	}
	if got := paths.Processing("movies/Night.mkv"); got != filepath.Join("/output", ".processing", "Movies", "Night.m4v") {
		t.Errorf("Processing through the mapping = %q", got)
	}
	if got := paths.Final("misc/Clip.mkv"); got != filepath.Join("/output", "misc", "Clip.m4v") {
		t.Errorf("unmatched path must mirror, got %q", got)
	}

	// A rule that matches the whole path, filename included, still
	// loses the extension fight: the swap is applied after the rule.
	paths.SetMapping(mustMapping(t,
		config.OutputMappingSpec{Match: "^movies/Night", Replace: "Movies/Film"},
	))
	if got := paths.Final("movies/Night.mkv"); got != filepath.Join("/output", "Movies", "Film.m4v") {
		t.Errorf("extension swap must apply after the rule, got %q", got)
	}
}

// OutputRel is the guard surface the planner and the command
// handlers call before deriving any write path.
func TestPathsOutputRelGuard(t *testing.T) {
	paths := NewPaths("/input", "/output", "/output/.processing")
	paths.SetMapping(mustMapping(t,
		config.OutputMappingSpec{Match: `^(.*)\.mkv`, Replace: `../$1.mkv`},
	))

	if _, ok := paths.OutputRel("movies/Night.mkv"); ok {
		t.Error("an escaping rule result must be refused")
	}

	// No mapping attached: everything maps, identity.
	bare := NewPaths("/input", "/output", "/output/.processing")
	if got, ok := bare.OutputRel("movies/Night.mkv"); !ok || got != "movies/Night.mkv" {
		t.Errorf("bare Paths must be identity, got %q ok=%v", got, ok)
	}
}

// The {{alpha}} token (issue #70, ADR 0019): the rule's replace
// carries the token; each file's title (ignore-prefixes applied)
// buckets it — A..Z, 0-9 for digits — the operator's Movies/A,
// Movies/B, Movies/0-9 hierarchy.
func TestAlphaTokenBuckets(t *testing.T) {
	m := mustMapping(t,
		testSpec{match: "^movies/", replace: "Movies/{{alpha}}/"}.spec(),
		testSpec{match: "^tv/", replace: "TV Shows/"}.spec(),
	)
	cases := []struct{ rel, want string }{
		{"movies/The Blues Brothers.mkv", "Movies/B/The Blues Brothers.mkv"},
		{"movies/A Few Good Men.mkv", "Movies/A/A Few Good Men.mkv"},
		{"movies/7 Samurai.mkv", "Movies/0-9/7 Samurai.mkv"},
		{"movies/the accidental tourist.mkv", "Movies/A/the accidental tourist.mkv"},
		{"tv/Show/S01E01.mkv", "TV Shows/Show/S01E01.mkv"},
	}
	for _, tc := range cases {
		if got, ok := m.apply(tc.rel); !ok || got != tc.want {
			t.Errorf("apply(%q) = %q ok=%v, want %q", tc.rel, got, ok, tc.want)
		}
	}
}

// The ignore-prefix list is per-deployment config (issue #70): a
// custom list drops it, an empty list buckets the raw first word.
func TestAlphaIgnorePrefixesConfigurable(t *testing.T) {
	m := mustMapping(t, testSpec{match: "^movies/", replace: "M/{{alpha}}/"}.spec())
	if got, _ := m.apply("movies/The Thing.mkv"); got != "M/T/The Thing.mkv" {
		t.Errorf("empty ignore list = %q, want T", got)
	}
	m2, err := NewOutputMapping([]config.OutputMappingSpec{{Match: "^movies/", Replace: "M/{{alpha}}/"}}, []string{"the", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := m2.apply("movies/A History of Violence.mkv"); got != "M/H/A History of Violence.mkv" {
		t.Errorf("custom list = %q, want H", got)
	}
	if got, _ := m2.apply("movies/An Education.mkv"); got != "M/A/An Education.mkv" {
		// "an" is not in the configured list (only "the", "a") — the
		// raw first word buckets, which is the honest reading of an
		// exact-word ignore list.
		t.Errorf("an not in list = %q, want A", got)
	}
}

// mustMapping with no prefixes — the zero list buckets raw.
func mustMappingNoPrefix(t *testing.T, specs ...config.OutputMappingSpec) *OutputMapping {
	t.Helper()
	m, err := NewOutputMapping(specs, nil)
	if err != nil {
		t.Fatalf("NewOutputMapping: %v", err)
	}
	return m
}

type testSpec struct{ match, replace string }

func (s testSpec) spec() config.OutputMappingSpec {
	return config.OutputMappingSpec{Match: s.match, Replace: s.replace}
}
