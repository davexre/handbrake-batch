package discovery

// Paths owns every path derivation between the input tree and the
// output tree (ADR 0010): the input-relative form of a source, its
// final published output path, and its .processing staging path. One
// home — the planner, the startup census, every API command handler,
// and the worker all hold the same Paths — so no two callers can
// disagree about where a file lands (the drift discipline ADR 0001
// exists for; until now the three trees traveled as loose strings
// and the derivations as free functions anyone could call with any
// of them). The queue stays filesystem-ignorant: jobs carry the path
// strings Paths derives.
//
// Callers that learn about files from the watcher must go through
// Paths, never the free functions below — the output mapping
// (ADR 0010) applies at exactly this seam, and a direct
// FinalOutputPath call would bypass it.
type Paths struct {
	inputDir      string
	outputDir     string
	processingDir string
}

// NewPaths creates a Paths over the watcher's three trees. The
// processing dir is main's <output>/.processing.
func NewPaths(inputDir, outputDir, processingDir string) *Paths {
	return &Paths{
		inputDir:      inputDir,
		outputDir:     outputDir,
		processingDir: processingDir,
	}
}

// Relative maps a source path back to its input-relative form
// ("Show/movie.mkv"). An un-derivable path is returned as-is, the
// planner's historical fallback.
func (p *Paths) Relative(sourcePath string) string {
	return RelativePath(p.inputDir, sourcePath)
}

// Final maps an input-relative path to its final published output
// path — the atomic-publish destination, and the base for the
// sidecar and journal keys.
func (p *Paths) Final(rel string) string {
	return FinalOutputPath(p.outputDir, rel)
}

// Processing maps an input-relative path to its .processing staging
// path — where HandBrakeCLI writes before the atomic move, and the
// output path a job carries through the queue.
func (p *Paths) Processing(rel string) string {
	return ProcessingOutputPath(p.processingDir, rel)
}
