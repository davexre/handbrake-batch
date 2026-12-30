package discovery

import (
	"fmt"
	"path"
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
	// alphaIgnore is the leading-title-word list ignored when the
	// {{alpha}} token buckets (issue #70, ADR 0019).
	alphaIgnore []string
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
func NewOutputMapping(specs []config.OutputMappingSpec, alphaIgnorePrefixes []string) (*OutputMapping, error) {
	m := &OutputMapping{alphaIgnore: alphaIgnorePrefixes}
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

// alphaToken is the alphabetical-hierarchy token a rule's replace
// may carry (issue #70, ADR 0019): "{{alpha}}" expands per file to
// the bucket its title sorts under — A..Z, or 0-9 for digits — with
// the configured ignore-prefixes applied first ("The Big Run" → B).
const alphaToken = "{{alpha}}"

// apply rewrites an input-relative path to its output-relative form:
// the FIRST matching rule wins, an unmatched path mirrors unchanged.
// The {{alpha}} token expands from the title (the base name,
// extension stripped, leading ignored words dropped, first
// alphanumeric character bucketed). ok is false when the winning
// rule's result is not a path the watcher may write — empty,
// absolute, or climbing out with "..". A $1 capture can build any
// of those, so the guard runs per file, not at startup; the rule
// list is trusted operator config, but a mistake must not write
// outside the output tree.
func (m *OutputMapping) apply(rel string) (string, bool) {
	if m.Empty() {
		return rel, true
	}
	for _, r := range m.rules {
		if !r.match.MatchString(rel) {
			continue
		}
		mapped := r.match.ReplaceAllString(rel, r.replace)
		if strings.Contains(mapped, alphaToken) {
			mapped = strings.ReplaceAll(mapped, alphaToken, m.alphaBucket(baseTitle(rel)))
		}
		return mapped, mappable(mapped)
	}
	return rel, true
}

// baseTitle is the base name with its extension stripped.
func baseTitle(rel string) string {
	name := rel
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSuffix(name, path.Ext(name))
}

// alphaBucket buckets a title into the alphabetical hierarchy
// (issue #70): leading configured words dropped ("the big run" →
// "big run"), then the first alphanumeric character decides — a
// digit buckets under 0-9, a letter under its uppercased self.
// Titles with no alphanumeric character bucket under 0-9, the
// honest catch-all.
func (m *OutputMapping) alphaBucket(title string) string {
	lower := strings.ToLower(strings.TrimSpace(title))
	for {
		dropped := false
		for _, prefix := range m.alphaIgnore {
			p := strings.ToLower(strings.TrimSpace(prefix)) + " "
			if p != " " && strings.HasPrefix(lower, p) {
				lower = strings.TrimSpace(strings.TrimPrefix(lower, p))
				dropped = true
				break
			}
		}
		if !dropped {
			break
		}
	}
	for _, r := range lower {
		switch {
		case r >= '0' && r <= '9':
			return "0-9"
		case r >= 'a' && r <= 'z':
			return strings.ToUpper(string(r))
		}
	}
	return "0-9"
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
