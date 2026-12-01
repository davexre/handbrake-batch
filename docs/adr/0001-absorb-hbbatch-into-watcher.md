# Absorb hbbatch into the Go watcher

The transcoder lived in a bash script (`hbbatch`) that the Go watcher drove
through env vars and exit codes. Every cross-boundary contract between the two
drifted at least once: the skip check silently repointed at the `.processing`
staging path (making restarts re-encode the whole library), the work-result
exit-code masking was implemented twice (once in bash, once in Go), and the
`.failed` sidecar package was never wired. We decided to port hbbatch into the
watcher as Go code — Selection policy (English-audio preference, forced-subtitle
detection, Foreign Audio Scan fallback), ffprobe invocation, HandBrakeCLI
execution, masking, and log excerpting — as its own behavior-preserving
workstream that lands *before* the Web UI, verified identical against the
original script on real files.

## Considered Options

- **Keep bash, add seam hacks** (progress via `tee` to a scratch file, skip via
  a new env var): smallest diff, but the seam that produced the drifts stays
  load-bearing and the Selection policy stays untested bash.
- **Ship the UI first, absorb later**: lands the UI sooner, but builds the
  journal/skip/progress features on the boundary we already distrust, then pays
  the port cost anyway.

## Consequences

- The standalone directory-batch mode (`hbbatch /media/movies`) is dropped;
  the watcher and its HTTP API become the only interface.
- `jq` and the `hbbatch` artifact leave the runtime image.
- Live encode progress comes from streaming HandBrakeCLI's stdout in Go — no
  scratch files, no resurrected log flood (the excerpter still bounds logging).
- The Selection policy becomes unit-testable Go code; the exit-code contract
  (0/1/2+) becomes an internal struct and the drift class it enabled dies.
- Port risk is real: the git history of encode fixes (exit-code masking,
  partial-output cleanup, permission handling) is the regression checklist.
