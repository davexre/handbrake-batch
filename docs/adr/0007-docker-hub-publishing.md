# Docker Hub publishing on release tags

Issue #19's ask — CI/CD that publishes to Docker Hub "when a new
release is created" — decomposed into sub-issues #30 (the workflow),
#31 (credentials, operator-manual), and #32 (adoption docs), per the
operator's explicit instruction to lay the work out first. The design
space was settled with the operator on 2026-12-03; this ADR
consolidates it.

The seam this workstream plugs into already exists: ADR 0005 made a
release a gated, annotated semver tag cut by `scripts/release.sh`, so
publishing has a trustworthy trigger — the tag is the proof the gate
ran (clean main, full suite, both smokes). The workflow consumes it
and adds no gate of its own beyond the build itself succeeding.

The decisions:

- **Trigger — `v*` tag pushes.** The release identity is the event;
  nothing publishes from branch pushes.
- **Image — `davexre/handbrake-batch`, private for now** (the
  operator's Docker Hub account), CPU build only. The GPU/VAAPI path
  stays a documented local-build option: publishing it would double
  the per-release HandBrake-from-source build time for a variant only
  the passthrough deployment uses.
- **Tags per release — the exact `vX.Y.Z` plus `:latest` moved to it.**
  Floating minor tags add nothing to a private repo; `latest` keeps
  the pull convenient.
- **Architecture — linux/amd64 only.** Each extra architecture is a
  full second HandBrake build; widening later is a workflow change,
  not a rebuild of the past.
- **Machinery — plain `docker build` / `docker push` run steps**, no
  third-party actions — the same stdlib-first reasoning that chose
  net/http over a router in ADR 0003, applied to CI. The first
  publish includes the full HandBrake-from-source build (tens of
  minutes; the Actions default timeout covers it).

Credentials are operator-manual steps (issue #31): a Docker Hub
write-scope token, `DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN` as repo
secrets, and a server-side `docker login` for pulling the private
image — a generated wizard walks the operator through and verifies
each step, because a documented pull that cannot work is worse than
no documentation.

## Considered Options

- **CPU + GPU image pair**: doubles CI time per release for a variant
  one deployment uses; the GPU path keeps working as a local build
  without being published.
- **amd64 + arm64**: doubles build time again; no current arm
  deployment to pay for it.
- **Exact tag only, no `:latest`**: purest immutability, but every
  pull must name its version — a convenience the operator asked to
  keep.
- **`docker/build-push-action`**: the conventional choice, but it
  brings buildx and third-party machinery the amd64-only, single-image
  case does not need.
- **Re-running the test suite in the workflow**: the tag already IS
  the gate's output — re-gating publishes distrust of the release
  process.

## Consequences

- The workflow file is the entire CI surface: build, tag `vX.Y.Z` +
  `:latest`, push — one job, no matrix, nothing to babysit.
- Until the credentials exist (issue #31), the workflow fails on its
  first run — deliberately: the first real publish is v1.0.0, and its
  pipeline should not fire until the operator has provisioned what it
  needs.
- The README and compose gain the pull-and-run path for the private
  image (issue #32), with the local-build path preserved for GPU
  users; the quick start notes that anonymous pulls fail until
  `docker login`.
- A failed publish after a tag cut is recoverable by re-running the
  workflow — the tag is immutable, the image is not yet.
