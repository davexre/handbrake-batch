package discovery

import (
	"path/filepath"

	"handbrake-batch/watcher/internal/state"
)

// Paths owns every path derivation between the input tree and the
// output tree (ADR 0010), and between the output tree and the work
// root (ADR 0011): the input-relative form of a source, its final
// published output path, its .processing staging path, and its
// sidecar path. One home — the planner, the startup census, every
// API command handler, and the worker all hold the same Paths — so
// no two callers can disagree about where a file lands or where its
// state lives (the drift discipline ADR 0001 exists for; until now
// the trees traveled as loose strings and the derivations as free
// functions anyone could call with any of them). The queue stays
// filesystem-ignorant: jobs carry the path strings Paths derives.
//
// Callers that learn about files from the watcher must go through
// Paths, never the free functions below — the output mapping
// (ADR 0010) applies at exactly this seam, and a direct
// FinalOutputPath call would bypass it.
type Paths struct {
	inputDir      string
	outputDir     string
	processingDir string
	workDir       string // "" or outputDir: sidecars next to outputs — byte-identical to pre-ADR-0011 (ADR 0011)
	mapping       *OutputMapping // nil or empty: identity — byte-identical to pre-ADR-0010 behavior
}

// NewPaths creates a Paths over the watcher's three trees. The
// processing dir is main's <output>/.processing — or the work
// root's, when WORK_DIR is configured.
func NewPaths(inputDir, outputDir, processingDir string) *Paths {
	return &Paths{
		inputDir:      inputDir,
		outputDir:     outputDir,
		processingDir: processingDir,
	}
}

// SetMapping attaches the compiled OUTPUT_MAPPINGS rules (ADR 0010).
// Rules are process-lifetime config: call this once, before the
// watcher starts — a running planner never re-reads them.
func (p *Paths) SetMapping(m *OutputMapping) {
	p.mapping = m
}

// SetWorkRoot attaches the work root (ADR 0011): where the watcher
// keeps everything that is not an output. Like SetMapping, this is
// process-lifetime config, set once by main before the watcher
// starts. An empty or output-equal root means the legacy layout —
// sidecars next to outputs — byte for byte.
func (p *Paths) SetWorkRoot(workDir string) {
	p.workDir = workDir
}

// Relocated reports whether the work root is separate from the
// output tree (ADR 0011): the moment the startup migration and the
// re-rooted sidecar derivation arm.
func (p *Paths) Relocated() bool {
	return p.workDir != "" && p.workDir != p.outputDir
}

// Relative maps a source path back to its input-relative form
// ("Show/movie.mkv"). An un-derivable path is returned as-is, the
// planner's historical fallback.
func (p *Paths) Relative(sourcePath string) string {
	return RelativePath(p.inputDir, sourcePath)
}

// OutputRel maps an input-relative path to its output-relative form
// (ADR 0010): the first matching OUTPUT_MAPPINGS rule wins, and a
// path no rule matches mirrors unchanged. ok is false when the
// winning rule's result is not a path the watcher may write — empty,
// absolute, or climbing out with ".." — because a $1 capture can
// build those and static validation cannot. Callers refuse the file
// on ok=false (the planner refuses classification; the command
// handlers answer 409) rather than encode it somewhere unintended.
func (p *Paths) OutputRel(rel string) (string, bool) {
	if p.mapping.Empty() {
		return rel, true
	}
	return p.mapping.apply(rel)
}

// Final maps an input-relative path to its final published output
// path — the atomic-publish destination, and the base for the
// sidecar and journal keys. The mapping applies first (ADR 0010),
// the .m4v extension swap always last, so a directory-rewriting rule
// is the common case and no rule can fight the extension contract.
// rel must have passed OutputRel: the planner and the command
// handlers refuse unmappable files before any state is written.
func (p *Paths) Final(rel string) string {
	mapped, _ := p.OutputRel(rel)
	return FinalOutputPath(p.outputDir, mapped)
}

// Processing maps an input-relative path to its .processing staging
// path — where HandBrakeCLI writes before the atomic move, and the
// output path a job carries through the queue. The mapping applies
// first (ADR 0010), the extension swap last; rel must have passed
// OutputRel.
func (p *Paths) Processing(rel string) string {
	mapped, _ := p.OutputRel(rel)
	return ProcessingOutputPath(p.processingDir, mapped)
}

// Sidecar maps a final output path to its .failed sidecar path
// (ADR 0011): under the work root, mirroring the output tree's
// structure, when one is configured — byte-identical to the legacy
// location (next to the output) when it is not. One derivation for
// the planner, the census, every API command handler, and the
// worker; state.SidecarPath stays as the file-naming primitive.
func (p *Paths) Sidecar(final string) string {
	if !p.Relocated() {
		return state.SidecarPath(final)
	}
	rel, err := filepath.Rel(p.outputDir, final)
	if err != nil {
		// A final path outside the output tree cannot be re-rooted;
		// fall back to the legacy location rather than invent one.
		return state.SidecarPath(final)
	}
	return state.SidecarPath(filepath.Join(p.workDir, rel))
}
