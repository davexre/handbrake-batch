package discovery

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"handbrake-batch/watcher/internal/config"
)

// OutputMapping is the compiled OUTPUT_MAPPINGS rule list (ADR 0010):
// ordered regex rewrites of the input-relative path into its
// output-relative form. First match wins; a path no rule matches
// mirrors unchanged. The nil or empty mapping is the identity — a
// deployment with no rules behaves exactly as it did before the
// option existed.
type OutputMapping struct {
	rules []mappingRule
}

// mappingRule is one compiled {match, replace} pair.
type mappingRule struct {
	match   *regexp.Regexp
	replace string
}

// NewOutputMapping compiles the configured rule specs in order. A
// spec that will not compile names its position and pattern in the
// returned error — main's startup gate refuses on it (the
// preset-gate precedent, ADR 0008: churning the queue against a
// config that cannot be honored is worse than refusing to start).
// An empty match is rejected here too: an empty regex matches at
// every position of every path and cannot be what the operator
// means by a rule.
func NewOutputMapping(specs []config.OutputMappingSpec) (*OutputMapping, error) {
	m := &OutputMapping{}
	for i, spec := range specs {
		if spec.Match == "" {
			return nil, fmt.Errorf("rule %d: match must not be empty — an empty regex matches at every position and rewrites the whole path", i+1)
		}
		re, err := regexp.Compile(spec.Match)
		if err != nil {
			return nil, fmt.Errorf("rule %d: match %q does not compile: %w", i+1, spec.Match, err)
		}
		m.rules = append(m.rules, mappingRule{match: re, replace: spec.Replace})
	}
	return m, nil
}

// Empty reports whether the mapping does nothing.
func (m *OutputMapping) Empty() bool {
	return m == nil || len(m.rules) == 0
}

// Describe renders the rules for the startup log ("^movies/ ->
// Movies/"), one entry per rule.
func (m *OutputMapping) Describe() []string {
	out := make([]string, 0, len(m.rules))
	for _, r := range m.rules {
		out = append(out, r.match.String()+" -> "+r.replace)
	}
	return out
}

// apply rewrites an input-relative path to its output-relative form:
// the FIRST matching rule wins, an unmatched path mirrors unchanged.
// ok is false when the winning rule's result is not a path the
// watcher may write — empty, absolute, or climbing out with "..".
// A $1 capture can build any of those, so the guard runs per file,
// not at startup; the rule list is trusted operator config, but a
// mistake must not write outside the output tree.
func (m *OutputMapping) apply(rel string) (string, bool) {
	if m.Empty() {
		return rel, true
	}
	for _, r := range m.rules {
		if !r.match.MatchString(rel) {
			continue
		}
		mapped := r.match.ReplaceAllString(rel, r.replace)
		return mapped, mappable(mapped)
	}
	return rel, true
}

// mappable reports whether a mapped output-relative path may be
// written: non-empty, relative, and no ".." segment.
func mappable(mapped string) bool {
	if mapped == "" || mapped == "." || filepath.IsAbs(mapped) {
		return false
	}
	for _, seg := range strings.Split(filepath.ToSlash(mapped), "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}
