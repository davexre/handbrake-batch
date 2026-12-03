# Release process: gated tags and generated changelogs

The repo has never cut a release — zero tags exist. Today's identity
story is `buildVersion`, the date-string that `docker compose logs`
prints; it identifies a *build* for soak debugging and has carried that
weight all week, but it is not something a user can hold onto, and
"Finish first release" is the milestone's name. Issue #19 (the Docker
Hub milestone) is explicitly a consumer of this process — its text is
"publishing to Docker Hub **when a new release is created**" — so this
workstream defines what a release *is* and the gate it must pass; the
CI/CD that automates image publishing builds on top of the tag.

The four questions, answered by the operator:

- **Composition — a release is a gated tag.** `scripts/release.sh
  <version>` refuses anything but a clean tree on `main`, runs the
  full gate (`go test -race`, both smokes), generates the changelog
  section, and cuts the annotated semver tag. It does not push without
  a flag, it does not publish images (#19's work), and it runs no CI —
  releases are operator actions.
- **Identity — the tag and `buildVersion` stay distinct.** The tag is
  the release identity users report; the date-string is the build
  identity soak logs pinpoint (`build=2026-12-02-soak-fixes` identified
  exact code in every bug report this week). The changelog ties them:
  each release section records the version and the build string it
  shipped.
- **Changelog — generated from commit bodies.** The repo already writes
  commit bodies as rationale by design — they are the recovery path for
  cold starts — so the changelog maintains itself: each release's
  section is the commits since the last tag, grouped by issue ref
  (workstream features, fixes), bodies included. Committed as
  `CHANGELOG.md`, riding the tag; sections are generated, never
  hand-edited.
- **First release — v1.0.0 from `main` once `queue-control` merges.**
  The content is the four workstreams plus this week's soak-hardened
  fixes. Thereafter the version is an operator call each time, against
  the stated policy: fixes → patch, features → minor, behavior-contract
  changes → major. The script takes the version as its argument.

## Considered Options

- **Include a Docker image push per tag**: cannibalizes issue #19,
  whose whole text is publishing *when a release is created* — it
  consumes the tag this process produces; the seam should stay clean.
- **Bake the tag into the binary** (ldflags + a Dockerfile ARG): two
  identities for one binary, and the dual-stamp buys nothing the
  changelog's tie does not already provide, while replacing the
  date-string outright would lose the per-build precision every soak
  report this week depended on.
- **Hand-curated changelog sections**: editorial polish at a recurring
  human cost, on material the commit bodies already carry by the
  repo's own rule.
- **v0.x first**: pre-1.0 semantics buy freedom to break a surface
  that has just survived a week of real-file soak; the milestone's
  name is the intent.
- **Tags only**: the least machinery, but then #19 has no changelog to
  publish notes from, and users get no summary between tags.

## Consequences

- A release requires a clean `main` with the full automated gate
  green. The operator's soak remains the workstream gate; the suite is
  the release gate. Whether the ledger shows all workstreams merged is
  the operator's judgment — the script's gate is mechanical, not
  organizational.
- `CHANGELOG.md` enters the repo; it is generated at each release and
  committed riding the tag. If a section is wrong, the fix belongs in
  the generator or the commits, not in the file.
- The `buildVersion` convention is unchanged: bumped per behavior
  change, date-string, identified in `docker compose logs`.
- The README documents the version policy and the release command;
  `scripts/release.sh` is the "necessary code" the issue asked for,
  and its first actual use is v1.0.0, after `queue-control` merges.
