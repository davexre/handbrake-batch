# Changelog

Generated at each release by scripts/release.sh (ADR 0005): each
section is produced from the commit subjects and bodies since the
previous tag. Sections are generated — never hand-edited; if a
section is wrong, the fix belongs in the generator or the commits,
not in this file.

## v1.7.0 — 2026-12-14

Build: `2026-12-14-encode-details`

### Documentation

- **docs: close out workstream 17 in the ledger**

- **docs: ledger row 17 references PR #66**

- **docs: README for the encode-details modal (ADR 0017)**
  The dashboard section documents the Details button — the modal,
  never a navigation, showing the Selection's per-track reasons and
  the exact re-runnable invocation, with pre-field completions
  showing "not recorded" honestly — and the routes table notes that
  history entries carry the business logic and invocation.


### Internal

- **encode details: the Selection's reasons and the exact invocation ride every completion (issue #65)**
  The operator asked for the how-and-why of each encode to be
  recorded and shown on demand — which audio and subtitle tracks,
  and why each was chosen, stored beside the encode history,
  displayed in a pop-up.

  The pleasant surprise, recorded in ADR 0017: the Selection already
  carries the why (the audio reason — English audio or the
  no-English fallback warning — and the subtitle mode: forced, full
  English, Foreign Audio Scan), and every Result already carries the
  Decision back to runJob. What never existed was the persistence
  and the display.

  The operator answered the two open questions on 2026-12-14: record
  the Selection with its reasons plus the exact HandBrakeCLI
  invocation — the args ARE the parameters, re-runnable by hand —
  with no CLI output kept (the flood-never-accumulated stance,
  ADR 0001, preserved); and the button reads "Details".

  Mechanism, additive at every layer per the DurationMs precedent:
  the journal's Record gains selection (the journal owns the record
  type — no dependency on the policy package) and cli_args; the
  encoder's Result gains the args beside the Decision it already
  carries, captured where buildArgs renders; runJob stamps both at
  success, so a re-encode supersedes them with the fresh values like
  every other field. The served history entries carry both fields;
  entries predating them parse unchanged and the modal shows
  "parameters not recorded (predates this build)" — never a lie.

  The page: a Details button beside Re-encode per completions row,
  identifying its entry by output path from the client-side history
  copy — no new route — opening a fixed-overlay modal (the issue's
  no-navigation requirement) with the per-track reasons in prose and
  the exact command line in monospace, args-with-spaces quoted so
  the line is re-runnable. The press-aware, diff-skipped rendering
  never touches the modal; Esc and the backdrop close it.

  Pinned at every layer: the journal round-trip (legacy lines parse
  without phantom fields), the runJob end-to-end entry (the golden
  Selection's audio reason and forced mode, the rendered
  invocation), the served history fields (pre-field entries serve
  clean), and the modal's structural surface. One test lesson
  folded in: decoding into a reused response struct leaves absent
  JSON fields at their previous values — the pre-field entry
  inherited the previous entry's fields and failed an assertion
  about the server; the fresh-struct fix carries the comment.

  buildVersion bumps to 2026-12-14-encode-details so the soak
  identifies the build.

  Gate: go vet + go test -race (203 tests) + all five smokes green,
  the web-ui smoke now asserting the served selection and cli_args
  and the modal's presence on the page.

- **ADR 0017: encode details — the how-and-why of every completion, on demand**
  Issue #65: record the parameters used to transcode each file, with
  some indication of why each was chosen, stored alongside the
  encode history, displayed on request in a pop-up.

  The Selection already carries the why — the audio reason
  (English audio, or the no-English fallback warning) and the
  subtitle mode (forced, full English, Foreign Audio Scan) — and
  every Result already carries the Decision back. What never existed
  was the persistence and the display.

  The operator answered the two open questions on 2026-12-14:

  - What gets recorded: the Selection with its reasons plus the
    exact HandBrakeCLI invocation — the args ARE the parameters; no
    CLI output is kept, preserving the flood-never-accumulated
    stance ADR 0001 recorded. The journal stays lean; old entries
    show "not recorded (predates this build)".
  - The button reads "Details" — accurate for the scope.

  Mechanism: the journal entry gains two additive fields —
  selection (the journal owns the record type; no dependency on the
  policy package) and cli_args (the exact argument vector). The
  encoder's Result gains the args beside the Decision it already
  carries; runJob stamps both at success; a re-encode supersedes
  them with the fresh values, like every other field. The page's
  Recent completions gains a per-row Details button identifying its
  entry by output path from the client-side history copy — no new
  route — opening a modal that never navigates away.

  Considered and declined: bounded or full CLI output (noise at
  per-entry cost; full storage reverses a recorded stance), a
  separate detail store (the journal already is the completion
  record — a second store is a second sync, declined twice before),
  and a per-file API route (the entry rides /api/history).

  Ledger row 17 opened; the behavior lands as the next commits on
  this branch.
## v1.6.0 — 2026-12-12

Build: `2026-12-12-journal-vouch`

### Documentation

- **docs: close out workstream 16 in the ledger**

- **docs: ledger row 16 references PR #63**

- **docs: README and GLOSSARY for the journal vouch (ADR 0016)**
  The README's skip-check step states the rule's new order — the
  journal is consulted first, a matching witnessed entry vouches
  completion even when the encoded file has moved on — with the
  knob's escape hatch named and the deliberate re-do paths
  unchanged (Re-encode command, source change). The config table
  gains JOURNAL_VOUCH, config.json-only like OUTPUT_MAPPINGS, with
  the old-rule semantics spelled out for deployments that want
  delete-to-re-encode back.

  GLOSSARY: Skip loses its output-existence clause — the definition
  is the journal vouch — and gains a new term, Moved completion
  (avoid: deleted output, orphan, lost file), naming the state the
  operator's tooling produces.


### Internal

- **journal vouch: a moved completion is complete, not work (issue #62)**
  The operator's tooling moves finished encodes out of the output
  tree after they publish. The skip oracle went blind — its rule
  required the output file to exist before consulting the journal —
  so a discovered source whose encoded file had moved on classified
  as fresh work and re-encoded, hours per file, forever.

  The operator answered the three open questions on 2026-12-12
  (ADR 0016): a knob, defaulting on; the journal rule, nothing new;
  the same skipped counter with a distinct log line.

  The oracle consults the journal FIRST: a witnessed entry whose
  fingerprint matches the source vouches completion regardless of
  the output's presence — "skip: journaled complete, the encoded
  file has moved on" when the file is gone, today's line when it
  is not. No journal entry and no output stays fresh, exactly as
  today; the inferred-completion bootstrap remains gated on the
  output's existence (nothing to infer without the file); a
  fingerprint mismatch re-arms fresh — which also fixes a latent
  wart the journal-first order exposed: the old flow never
  consulted the journal without the output, so a changed source
  with a moved-away output fell through to the failure-restore
  branch and replayed the OLD source's attempt budget against the
  NEW file, stale sidecar and all. ADR 0016 records the wart.

  JOURNAL_VOUCH (config.json-only, default on; only explicit falsy
  values disarm it) is the escape hatch to the pre-v2 semantics —
  deleting an output then forces a re-encode again. New knobs get
  no deprecated env form: the v2.0 event removes those, and
  OUTPUT_MAPPINGS set the config.json-only precedent. The planner's
  zero value is deliberately the old rule, so every test written
  against it stays pinned; main bridges the config default.

  Pinned at every layer: the planner table (vouch on + moved →
  skip, counted; vouch off + moved → the old re-encode; vouch on +
  changed-source + moved output → fresh budget, stale sidecar
  cleared), the config surface (default on, falsy-only disarm,
  truthy keeps), the copy-safe example ships the knob at its
  default, and the durable-state smoke gains run 5 — encode, move
  the output away, restart: the moved-on line fires, zero new
  invocations, the journal (the Recent completions list's own
  source) still carries the entry.

  buildVersion bumps to 2026-12-12-journal-vouch so the soak
  identifies the build.

  Gate: go vet + go test -race (199 tests) + all five smokes green.

- **ADR 0016: moved completions — the journal vouches without the output**
  Issue #62: the operator's tooling moves finished encodes out of the
  output tree, and the skip oracle went blind — its rule required
  the output file to exist before consulting the journal, so a
  discovered source whose encoded file had moved on classified as
  fresh work and re-encoded.

  The operator answered the three open questions on 2026-12-12:

  - Opt-in, defaulting on: a config.json knob arms the rule, default
    on — the deployments that need it shouldn't have to set anything;
    the knob is the escape hatch for the old delete-to-re-encode
    semantics.
  - The journal rule, nothing new: the journal already is the
    completion store, and the Recent completions list is
    journal-driven, so moved files already show there. The change is
    the oracle's derivation order — a journal entry matching the
    source's fingerprint vouches completion regardless of the output
    file's presence. The issue's sketched alternatives (a small
    database, post-processing sidecars) would duplicate ADR 0002's
    machinery.
  - Same skipped counter, a distinct "the encoded file has moved on"
    log line, completions list as today.

  The rule's mismatch branch also fixes a latent wart: the old flow
  never consulted the journal without the output, so a changed
  source with a moved-away output replayed the OLD source's attempt
  budget against the NEW file — the journal-first order clears stale
  failure records and re-arms fresh, like every other changed-source
  path.

  JOURNAL_VOUCH is config.json-only with no env form — the v2.0 event
  removes those, and OUTPUT_MAPPINGS already set the
  config.json-only precedent for new surface.

  Versioning, at release time and eyes open: the knob defaults on,
  which is a changed default — ADR 0012's definition of breaking.
  The call leans major, and a v2.0.0 cut wants #50's env removals
  bundled, because the deprecation warnings already promise them "in
  v2.0." The operator picks the number at the cut; this ADR names
  the considerations.

  Ledger row 16 opened; the behavior lands as the next commits on
  this branch.
## v1.5.0 — 2026-12-12

Build: `2026-12-12-native-scrollbars`

### Documentation

- **docs: close out workstream 15 in the ledger**
  Row 15 verified against reality before editing: PR #60 MERGED
  (2026-12-12), issues #55, #56, and #57 all CLOSED via the PR body.

  The row records both halves of the soak honestly, the rows 8/9
  pattern: search confirmed perfect — titles-only and instant on
  every section, with the 30-second history lag exposed as the real
  bug behind the "what does it match" confusion — and the scrollbar
  affordance accepted as native after two failed approaches
  (Chromium's overlay mode ignores the classic webkit recipe, and a
  drawn bar glued itself to the scrolling content). ADR 0015's
  closing section carries the full arc for the next cold start: a
  closed lesson, not an open problem.

  With this the v1.5.0 milestone's build phase is done — one
  workstream, three issues, five soak-feedback commits, one
  deliberate reversal — and the release cut is the remaining step.

- **docs: ledger row 15 references PR #60**


### Internal

- **dashboard: native scrollbars accepted — the drawn bar retires (issue #55 soak feedback, round 3)**
  The drawn bar's handle was glued to the scrolling content — an
  absolutely-positioned child of a scroll container rides along
  with it, so the "handle" traveled up with the list instead of
  tracking the viewport. The operator watched it happen, weighed the
  correct fix (restructuring every section into a wrapper + scroller
  + bar — real surgery on the page for an affordance nicety), and
  made the call: fall back and live with the platform's own
  behavior.

  The fallback is deliberate and total: no ::-webkit-scrollbar
  styling (which modern Chromium ignores under overlay/fluent mode
  anyway — the round-1 lesson on the operator's Brave), no drawn
  machinery (gone, with the test and smoke pins flipped to catch
  remnants), just the panes — max-height, overflow-y, sticky
  headings — and the platform's bars, overlay until scrolled on
  macOS, classic where the OS shows them. scrollbar-gutter: stable
  returns for the environments whose bars take space.

  ADR 0015 gains the arc as its closing section, the way the next
  cold start should meet it: the affordance was attempted twice,
  failed twice — once on the platform's phase-out, once on the
  scroll-container geometry — and the operator accepted native
  behavior deliberately. Fighting scrollbar rendering is a closed
  lesson, not an open problem.

  The confirmed search fixes are untouched: titles-only matcher
  pinned by shape, instant local re-render of both sources on every
  keystroke.

  buildVersion bumps to 2026-12-12-native-scrollbars so the re-soak
  identifies the final state.

  Gate: go vet + go test -race (191 tests) + the web-ui smoke green
  with the flipped pins.

- **dashboard: drawn scrollbars — no CSS forces native bars in every browser (issue #55 soak feedback, round 2)**
  The first fix (custom ::-webkit-scrollbar styling, the classic
  recipe) failed on the operator's actual browser: Brave, which is
  Chromium — where the recipe's classic-bar forcing has quietly
  stopped applying. Modern Chromium ignores webkit scrollbar
  styling whenever its overlay/fluent scrollbar mode is active
  (macOS's default), the announced phase-out of the old trick;
  Firefox never honored the pseudo-elements at all. The deduction at
  the time blamed Firefox; the operator's browser report corrected
  it. Either way the conclusion is the same and final: no CSS can
  force native scrollbars visible across browsers, so the page stops
  asking and draws its own.

  The drawn scrollbar: the native bar is hidden everywhere
  (scrollbar-width: none; ::-webkit-scrollbar { display: none }), and
  a themed bar overlays each section — shown exactly when the
  section overflows, hidden when the content fits, identical in every
  browser, visible before the first scroll. Thumbs re-sync after
  every render pass (the per-second frame, the filter keystroke, the
  history refresh) and on every scroll; the bar is pointer-draggable
  with the same math reversed; wheel, trackpad, and keyboard
  scrolling stay native underneath. The press-aware rendering never
  interferes — setHTML touches only the list containers, and a frame
  deferred during a drag lands on release.

  Same ethos as issue #26's inline-SVG icons: platform rendering
  that varies by box is replaced with something the page controls.
  The pins updated with it: the unit test and the web-ui smoke pin
  the .sbar CSS, syncBars, and BOTH native-hidden rules — a
  regression back to native bars fails them.

  Known cosmetic edge, honestly stated: if a browser also ignores the
  hiding rules, its overlay bar appears alongside the drawn one
  during scroll — overlap at the same right edge, harmless; the
  re-soak will show whether Brave honors the hide.

  Structure pins only, per the standing #26/#27 acknowledgment — the
  visible affordance and the drag gate is the operator's re-soak.

  buildVersion bumps to 2026-12-12-drawn-scrollbars so the re-soak
  identifies the build.

  Gate: go vet + go test -race (191 tests) + the web-ui smoke green
  with the updated pins.

- **dashboard: soak feedback — visible scrollbars, pinned title-only search, instant filtering (issues #55, #56)**
  Two rounds of soak feedback on the dashboard-usability branch,
  one causal arc.

  Item 1 — always-visible scrollbars (issue #55): the panes reserved
  the scrollbar gutter but overlay scrollbars stay hidden until the
  user scrolls, so a bounded section read as a truncated list rather
  than a scrollable one. Custom-styled scrollbars render
  permanently whenever a pane is scrollable — and show nothing when
  the content fits, the honest default. The webkit family gets the
  themed 8px bar (track transparent, thumb the line color, accent on
  hover); Firefox gets the standard scrollbar-color and thin gauge.

  Items 2 and 3 — one discovery (issue #56): the operator asked to
  "limit search to the titles, leave out other fields like the
  completion date," and then found what actually confused them — some
  sections took a long time to apply the filter. Both observations
  are the same bug. The matcher was ALWAYS title-only — base names,
  never dates, durations, attempt counts, or notes, exactly ADR
  0015's contract — but the Recent completions table renders from
  /api/history, not the SSE frame, so a filter left it untouched for
  up to the 30-second refresh. The table kept showing every row with
  its date while the operator hunted a title, reading exactly as
  "search looks at the completion date."

  The fix mirrors the frame pattern: loadHistory stores its last
  response, renderHistory renders from it, and the filter's input
  handler re-renders BOTH sources locally on the keystroke — zero
  network, every section narrows instantly. The title-only contract
  is now stated at the matcher itself and pinned by shape at both
  test layers: widening it to any other field breaks
  TestDashboardPageUsabilitySurface and the web-ui smoke alike, and
  losing the instant history re-render breaks them too.

  The structure pins are honest about their limit, as the #26/#27
  lesson requires: shape, not behavior — the real keystroke
  snappiness and the permanent bars gate is the operator's re-soak.

  buildVersion bumps to 2026-12-12-dashboard-feedback so the
  re-soak identifies the build.

  Gate: go vet + go test -race (191 tests) + the web-ui smoke green
  with the new pins.

- **dashboard: searchable, scrollable, re-ordered sections (issues #55, #56, #57)**
  Three v1.5.0 milestone issues from the operator's own use of the
  dashboard on a real library, one ADR (0015) recording the
  2026-12-12 answers, one page — one commit, the #23/#24 house
  pattern for polish items that share the page file.

  #57 — the Recent completions table moves directly above Skipped at
  startup: completions are the live signal, startup skips are
  steady-state noise. "Processed" meant the completions table and
  "skipped" the startup list — the only skipped list on the page,
  oracle skips deliberately being a count, not a list.

  #55 — every list section becomes an independently scrolling pane
  at a bounded height with its heading sticky inside its own scroll
  box: the page's height is now bounded by its section count, not
  its item count. Uniform on purpose — a long queue and a long park
  list are the same problem, and "keep the UI compact" is a property
  of the page, not of three named lists.

  #56 — one filter input in the header, client-side: a
  case-insensitive substring on each file's base name ("a particular
  title"), narrowing every section at once; zero-match sections hide
  while a filter is active; the header counts stay true, because
  they count state, not display. The dashboard stays an observer
  (ADR 0003's shape) — the filter narrows what is on screen and
  deliberately does not search the whole journal. One honesty rule
  rides with it: the reorder buttons disable while a filter is active
  (a displayed neighbor is not a true neighbor — a "move down" that
  looks like the last row would lie), with the title saying why;
  Hold, Cancel, Re-arm, and Forget stay live because they act on the
  row itself.

  The interaction-testing limit is acknowledged the way #26/#27
  taught: served-HTML pins and the smoke's greps prove structure —
  the input, the order, the pane CSS, the honesty title — while the
  real filtering and scrolling gate is the operator's soak.
  TestDashboardPageUsabilitySurface pins the structure;
  smoke-web-ui.sh pins it again at process level.

  buildVersion bumps to 2026-12-12-dashboard-usability so the soak
  identifies the build.

  Gate: go vet + go test -race (191 tests) + all five smokes green.

- **ADR 0015: dashboard usability — searchable, scrollable, re-ordered sections**
  Three v1.5.0 milestone issues from the operator's own use of the
  dashboard on a real library.

  The operator answered the three open questions on 2026-12-12:

  - #57: "processed" is the Recent completions table and "skipped"
    is Skipped at startup — the only skipped list on the page, oracle
    skips deliberately being a count, not a list. The table moves
    directly above the blue section; completions are the live signal,
    startup skips are steady-state noise.
  - #56: one filter input in the header, client-side — a
    case-insensitive substring on each file's base name, filtering
    every section at once. Zero-match sections hide while a filter is
    active; the header counts stay true (they count state, not
    display). The dashboard stays an observer (ADR 0003): the filter
    narrows what is on screen, and deliberately does not search the
    whole journal — a server-side search API would grow the dashboard
    past its read surface for a case nobody asked for.
  - #55: every list section — running, awaiting, queued, parked,
    startup-skipped, completions — becomes an independently
    scrollable pane at a bounded height with its heading sticky
    inside the scroll box. Uniform: a long queue and a long park list
    are the same problem.

  Considered and declined: per-section search boxes (a title hunt
  means typing it several times), server-side journal search (the
  observer shape is the design), and scrolling only the three named
  sections ("keep the UI compact" is a property of the page, not of
  three lists).

  The interaction-testing limit is acknowledged up front — the #26/#27
  lesson: served-HTML pins prove structure, not behavior. The page
  tests pin the input, the section order, and the pane CSS; the real
  filtering and scrolling gate is the operator's soak.

  Ledger row 15 opened; the behavior lands as the next commits on
  this branch.
## v1.4.1 — 2026-12-11

Build: `2026-12-11-cross-device-publish`

### Documentation

- **docs: changelog for v1.4.0**


### Internal

- **publish: cross-device atomic publish, and publish failures stop lying (issue #58)**
  The operator's production soak caught it: with WORK_DIR on its own
  mount, every finished encode failed to move — "rename
  /work/.processing/TV Shows/... /output/TV Shows/...: invalid
  cross-device link" — hours of encode per file left stranded in
  .processing, and "We didn't see this in test because both
  directories were on the same linux filesystem." The ADR 0011
  migration already knew and recorded the fact — it copies state
  "deliberately not a rename, because the work root may be its own
  mount and rename(2) does not cross filesystems" — but the publish
  path kept its same-filesystem rename, so the one move that carries
  the actual media was the one place the principle never reached.

  Two defects, one fix:

  1. The atomic publish survives cross-device: rename when staging
     and final share a filesystem; on EXDEV, copy by content to a
     temporary BESIDE the final path, then rename within the
     destination's filesystem — atomic because the landing rename
     never crosses a device. The copy restores the source's mode
     explicitly, because creation modes are umask-masked and the
     umask-002 group-write contract must not depend on the caller's
     umask. This class cannot fire in a single-filesystem CI — the
     operator's soak is that path's gate, the same limitation the
     ADR 0011 migration carries — so the fallback is pinned at the
     piece level: isCrossDevice classifies EXDEV and nothing else
     (a same-device rename failure returns unchanged, not masked by
     a pointless copy), publishCrossDevice lands content, mode, and
     no leftover temp, publish creates the destination tree.

  2. Publish failures stop lying. The old path logged the failed
     move and journaled the completion anyway: the journal vouched
     outputs that never landed, the skip oracle — which requires the
     output to exist — stayed blind to them, and every restart
     re-encoded the batch from scratch, burning hours per file, the
     loop invisible behind a success-shaped "encode complete" line.
     Now a publish failure is an encode failure in every way that
     matters: no journal entry, attempts burn toward Parked, the
     sidecar records "publish failed: ..." for the restart restore,
     the partial goes the way of every failed partial. The failure
     outcome is shared by every class via failJob — extracted from
     the default branch so the new publish-failure class gets the
     same backoff, park, and shutdown-interruptible retry semantics
     encodes always had.

  The honesty fix is pinned end-to-end through runJob: a final path
  that exists as a directory makes the landing rename fail while
  the sidecar's own path stays writable — the job parks, the
  sidecar carries attempts=1 and the publish reason, the partial is
  gone, and the journal holds nothing for the output that never
  landed.

  README's publish step names the mechanism honestly (same-device
  rename, or copy-then-rename within the destination's filesystem).

  buildVersion bumps to 2026-12-11-cross-device-publish so the soak
  identifies the build.

  Gate: go vet + go test -race (190 tests) + all five smokes green.
## v1.4.0 — 2026-12-11

Build: `2026-12-10-path-surface`

### Documentation

- **docs: close out workstream 14 in the ledger**
  Row 14 verified against reality before editing: PR #53 MERGED
  (2026-12-11). The row records the two facts the next cold start
  should carry: the smoke migration caught the -config-dir flag being
  applied after Load — too late for the JSON lookup the flag exists
  for — and the LoadFrom seam that fixed it doubles as the regression
  proof; and the operator's own slimmed compose (no path env entries
  at all) is the model deployment the ADR describes — zero
  deprecation lines, the census armed over the real tree, the
  healthcheck green at the work root.

  With this, the v1.3.0 soak's full arc is closed: the outage's
  immediate fixes shipped as v1.3.1, and its design lesson shipped
  as the path surface — the mounts are the contract.

- **docs: ledger row 14 references PR #53**

- **docs: README, compose, .env.example for the path surface (ADR 0014)**
  The README's Configuration section gains the refined framing: env
  is exactly what compose interpolates (WORK_DIR, API_PORT,
  PUID/PGID) — the config directory is not a knob but the hardcoded
  /config mount contract with a -config-dir flag escape — and the
  watcher's own paths (INPUT_DIR, OUTPUT_DIR) join the config.json
  table with a warning that overrides take CONTAINER paths, the exact
  mistake the soak made with host paths. The census gets a named
  sentence in the intro: without SKIP_EXISTING_ON_START, every
  discovered file is work — the soak's other lesson — and the refusal
  gate is stated where an operator reads before filing an "it isn't
  processing" report.

  Both compose surfaces shrink to WORK_DIR plus identity, with the
  mounts-are-the-contract comment naming the host-path trap; .env.example
  slims to the compose-interpolated set with the same note.


### Internal

- **smoke: the five smokes take the -config-dir flag (ADR 0014)**
  The CONFIG_DIR env form is deprecated, and the smokes model the
  canonical deployment — so their config locator becomes the flag
  that replaces it, passed to every watcher invocation (including the
  output-mapping smoke's second config dir for the broken-rule phase,
  which loses its inline CONFIG_DIR env).

  This migration is also what caught the workstream's one real bug:
  with the flag applied after Load, all five smokes failed identically
  (the watcher refused on the default /config it had stopped using)
  because the config directory is how config.json is FOUND — the fix
  is the LoadFrom seam, and the smokes are the regression proof that
  it reaches the lookup.

  Their zero-deprecation pins now cover the three path keys too: a
  smoke that regressed to exporting CONFIG_DIR would fail its own
  run.

  Gate: all five smokes green, plus go vet + go test -race (185
  tests).

- **path surface: the mounts are the contract (ADR 0014)**
  The v1.3.0 soak broke a real deployment three ways, all one disease:
  env forms for things the orchestrator never needed to know. The
  operator's compose carried host paths in INPUT_DIR, OUTPUT_DIR, and
  CONFIG_DIR while the volumes mounted container paths — the watcher
  watched a phantom directory, read no config.json, and sat inert
  while reporting a healthy start. The operator asked the question
  that became this workstream: shouldn't the dir knobs live in
  config.json, with the config dir hardcoded?

  The operator's 2026-12-10 answers, recorded in ADR 0014:

  - INPUT_DIR and OUTPUT_DIR become config.json keys. Compose never
    interpolates them — the mount targets are the contract and the
    defaults already match — so their env forms existed purely as a
    chance to be wrong, and the soak was wrong in exactly that
    chance. A standard-mount deployment now sets nothing.
  - CONFIG_DIR hardcodes to /config, the bootstrap locator as an
    image contract, with a -config-dir flag for non-docker runs and
    the smokes. First cut of the flag applied it after Load — too
    late for the JSON lookup that needs it — and all five smokes
    caught the watcher refusing on the default path it had stopped
    using; LoadFrom(configDir) is the seam, applied before the lookup.
  - WORK_DIR stays env forever, the one genuine exception: compose
    cannot read config.json, and the healthcheck must agree with the
    watcher about where the heartbeat lives. The refined principle:
    env is exactly what compose interpolates — nothing else.
  - A phantom INPUT_DIR refuses to start, preset-gate style (ADR
    0008's precedent as the versioning argument: a new refusal that
    fires only on a deployment that was already nonfunctional — the
    soak's watcher ran a whole session "healthy" against a directory
    that did not exist). validateInputDir is a function so the gate
    is unit-testable; the fatal names the path and its config.json
    remedy.

  The three env forms join DeprecatedEnvKeys: honored with the same
  named-key warning as the behavioral knobs, removed in v2.0 bundled
  with those — answering issue #50's single-change-or-bundled
  question with its first candidate. The Dockerfile's ENV block
  disappears entirely (the image declaring a knob's env form is the
  exact offense PR #52 fixed for the behavioral set, and the class is
  now dead rather than trimmed): the contract test flips to
  TestDockerfileDeclaresNoEnv. config.example.json gains the two dir
  keys at their defaults and its copy-safe canonical follows.

  buildVersion bumps to 2026-12-10-path-surface so the soak identifies
  the build.

  Gate: go vet + go test -race (185 tests) + all five smokes green on
  the flag-based config surface.

- **ADR 0014: path surface — the mounts are the contract**
  The v1.3.0 soak broke a real deployment three ways, all one
  disease: env forms for things the orchestrator never needed to
  know. The operator's compose carried host paths in INPUT_DIR,
  OUTPUT_DIR, and CONFIG_DIR while the volumes mounted container
  paths — the watcher watched a phantom directory, read no
  config.json, and sat inert for a whole session while reporting a
  healthy start. The operator's own words on the fix: shouldn't the
  dir knobs live in config.json, with the config dir hardcoded?

  The operator answered on 2026-12-10:

  - INPUT_DIR and OUTPUT_DIR become config.json keys. ADR 0013
    misclassified them — compose never interpolates them; the volume
    mount targets are the contract and the defaults already match.
    A standard-mount deployment now sets nothing at all.
  - CONFIG_DIR hardcodes to /config — the bootstrap locator as an
    image contract, with a -config-dir flag as the non-docker escape.
  - WORK_DIR stays env permanently, the one genuine exception:
    compose cannot read config.json, and the healthcheck must agree
    with the watcher about where the heartbeat lives. The refined
    principle: env is exactly what compose interpolates — nothing
    else. (The healthcheck now reads the container's runtime env via
    CMD-SHELL + $$, so that coupling has one source too.)
  - A phantom INPUT_DIR at startup refuses to start, preset-gate
    style: a visible restart-loop naming the path beats an invisible
    zombie that logs a healthy start against a directory that does
    not exist.

  The three env forms join DeprecatedEnvKeys — v1.4.0 honors them
  with the same warning as the behavioral knobs; v2.0.0 removes them
  bundled with those, answering issue #50's single-change-or-bundled
  question with its first candidate. The Dockerfile stops declaring
  the trio entirely (the image declaring a knob's env form is the
  exact offense PR #52 fixed for the behavioral set), and the
  contract test pins the image to no ENV at all. The refusal gate
  rides v1.4.0 with the preset-gate precedent as its versioning
  argument: a new startup refusal that fires only on a deployment
  that was already nonfunctional.

  Ledger row 14 opened; the behavior lands as the next commits on
  this branch.
## v1.3.1 — 2026-12-10

Build: `2026-12-10-image-env`

### Internal

- **compose: the healthcheck reads the runtime env, not compose-time interpolation**
  The v1.3.0 soak's third catch: with WORK_DIR set only in the
  service's environment:, the healthcheck's
  "${WORK_DIR:-/output}/.heartbeat" silently resolved to /output —
  because compose interpolates ${...} from the project-level (.env or
  shell) variables at PARSE time, never from the environment: section.
  Two different sources for the same value, and the healthcheck
  watched a heartbeat the watcher never writes.

  The fix removes the second source: CMD-SHELL with $$ (compose's
  literal-dollar escape) hands the string to the shell INSIDE the
  container, which expands $WORK_DIR at check time — the same runtime
  environment the watcher reads, wherever it was set. The shell-level
  :- default keeps an unset WORK_DIR checking the output root, so a
  minimal compose behaves exactly as before.

  Both compose surfaces carry it — the repo's docker-compose.yml and
  the README's full example — with the trap named in the comment so
  the interpolation form is not quietly reintroduced.

  Behavior-neutral for the watcher (no code touched): this is
  deployment guidance the soak proved operators need.

- **poller: the fsnotify fallback logs the Add error, not a shadowed nil**
  Every read-only-mount deployment logged "fsnotify watch failed,
  falling back to polling: <nil>" — the fallback took the outer
  err (nil, from NewWatcher's success) because the if-statement's
  err shadowed the one that mattered: watcher.Add's. The v1.3.0 soak
  made the blemish worse than cosmetic: the hidden error was almost
  certainly ENOENT for a phantom input directory, and printing it
  would have named the misconfiguration directly instead of a
  meaningless <nil>.

  The Add error gets its own name (addErr) and the fallback logs it.
  No behavior change: the fallback itself always worked.

- **image: the ENV layer declares only orchestrator env (ADR 0013)**
  The v1.3.0 first soak caught it: ten deprecation warnings
  noise-bombing every startup regardless of the operator's compose,
  because the Dockerfile's own ENV block declared every moved knob —
  PRESET_FILE, PRESET_NAME, HAND_BRAKE, FFPROBE, DRY_RUN, MAX_JOBS,
  STABILITY_SECONDS, MAX_ATTEMPTS, SHUTDOWN_GRACE, POLL_INTERVAL. The
  image was its own worst deprecation offender: an operator with a
  clean compose still saw the watcher warn about env vars nobody set.

  The ENV block shrinks to the orchestrator trio (INPUT_DIR,
  OUTPUT_DIR, CONFIG_DIR) — the knob defaults already live in the
  binary, and config.example.json shows the config.json surface, so
  the image-level declarations were a third copy of the same
  inventory (the exact drift class ADR 0013 exists to end).

  Pinned by TestDockerfileDeclaresNoDeprecatedEnv: the Dockerfile's
  ENV keys are checked against config.DeprecatedEnvKeys, so the two
  inventories cannot silently drift apart again — demonstrated
  failing against the pre-fix Dockerfile (it named PRESET_FILE,
  PRESET_NAME, HAND_BRAKE, ...) before the fix was applied.

  buildVersion bumps to 2026-12-10-image-env so the next image
  identifies itself in the startup log.

  Gate: go vet + go test -race (183 tests) + all five smokes green.
## v1.3.0 — 2026-12-10

Build: `2026-12-09-config-surface`

### Documentation

- **docs: close out workstreams 12 and 13 in the ledger**
  Post-soak close-out, the PR #42/#47 pattern. Both rows verified
  against reality before editing: PRs #48 and #49 MERGED (2026-12-10),
  issue #43 CLOSED via the PR body.

  Row 12 records the standard with its first application riding in the
  same cycle: v1.3.0 re-homes the moved knobs and warns, v2.0.0 is the
  planned removal event. Row 13 records the milestone title's question
  resolved as both — "1.3 (or 2.x or...?)" is 1.3.0 now AND a planned
  2.0.0 — with the smoke set modeling the config.json surface and
  pinning itself to zero deprecation warnings.

  Two pieces of bookkeeping ride with this close-out, both done from
  the operator's standing instructions rather than new decisions:

  - Issue #44 closes: its deliverable (the versioning standard) landed
    via PR #48 — ADR 0012 records the answers, the README's Releasing
    section carries the standard. The PR body never carried the
    closing keyword (a miss on my side), so it closes here with the
    merge as its record.
  - The v2.0 removal event parks as its own issue, labeled parking-lot,
    with its motivation and today's open questions recorded: ADR 0013's
    DeprecatedEnvKeys is exactly the list v2.0.0 deletes, with
    still-set values logging as ignored (ADR 0012's visibility rule).
    The open questions are the operator's to answer when the time
    comes, never a silent guess: how long the warning window runs,
    and whether v2.0.0 carries anything else breaking or is the
    single-change removal.

- **docs: ledger row 13 references PR #49**

- **docs: compose, .env.example, and README for the config surface split**
  The README's Configuration section inverts its framing: the
  orchestrator env table (six rows — mount topology, config locator,
  work root, port, identity) sits beside the config.json table
  (fourteen keys, every behavioral knob, DEBUG_LOGGING documented for
  the first time), with the deprecation contract stated between them
  — env forms of the moved keys still work in v1.3.0 and log their
  config.json home; v2.0 removes them, logging still-set values as
  ignored.

  Both compose surfaces — the repo's docker-compose.yml and the
  README's full example — shrink to the orchestrator set. The full
  example also gains the user: line it referenced but never had (the
  identity comment pointed at nothing) and the work-root volume entry,
  matching what an operator copying it would actually need.

  .env.example slims to the orchestrator keys and gains a commented
  config.json starting point — the same closing of the copy-from
  reference gap as the SKIP_EXISTING_ON_START and OUTPUT_MAPPINGS
  notes before it: an operator wiring from the example alone now sees
  where the knobs live, not just where they no longer do.

- **docs: ledger row 12 references PR #48**


### Internal

- **config: ship config.example.json, the copy-safe starting point**
  The new canonical surface gets its reference file, the way
  .env.example serves the env side: every documented config.json key,
  each at its baked-in default, OUTPUT_MAPPINGS an empty list — so
  "cp config.example.json /path/to/config/config.json" changes nothing
  until the operator edits it. Deliberately valid JSON with no
  comments: the file gets copied verbatim, and a commented example
  would be a parse error the moment someone followed our own docs —
  the documented-pull-that-cannot-work class the repo keeps closing.

  Pinned by TestShippedExampleIsCopySafe on both properties: the file
  parses, and its key set and values equal the documented defaults
  with no orchestrator key in sight. The canonical object inside the
  test is intentional duplication — if the example drifts from the
  defaults, the test names the diff, the same discipline that pins
  the builtin preset against the Dockerfile.

  README gains the copy line in the Configuration section and the
  quick start (step 3b), and the directory layout lists the file;
  .env.example's commented JSON block becomes a pointer to the real
  file — one source of truth for the knob shape instead of two.

  Gate: go vet + go test -race (182 tests) green.

- **smoke: the five smokes model the config.json surface (ADR 0013)**
  Every smoke's behavioral knobs — the fake binaries, the stability
  window, the poll interval, the attempt budget, the census option,
  the preset path — move from exported env vars into its $CFG
  config.json, because the smokes model deployments and the canonical
  deployment is config.json now. The orchestrator keys stay env
  (API_PORT, CONFIG_DIR; the -input/-output/-work flags were already
  the flag surface). The oldest three smokes never even set
  CONFIG_DIR — they get it now, since config.json has to be findable.

  The work-root smoke's CFG2 phase carries the same knob shape plus
  its broken OUTPUT_MAPPINGS rule, so the refusal demonstrably comes
  from the mapping gate and not from some other misconfiguration; the
  inline PRESET_FILE env that phase used goes away with the rest.

  The migration pins itself: after each smoke's first watcher start,
  the log must contain zero deprecation warnings — a smoke that
  regressed to exporting a moved knob would fail its own run.

  Gate: all five smokes green on the migrated surface, plus go vet +
  go test -race (181 tests).

- **config: config.json owns the watcher's knobs; env forms deprecated (issue #43)**
  The surface splits by who needs to know (ADR 0013, the operator's
  2026-12-09 answers): environment variables keep only what the
  orchestrator must know before the watcher starts — INPUT_DIR,
  OUTPUT_DIR, WORK_DIR, CONFIG_DIR, API_PORT, PUID/PGID, build args
  — and /config/config.json owns every behavioral knob: PRESET_FILE,
  PRESET_NAME, HAND_BRAKE, FFPROBE, DRY_RUN, MAX_JOBS,
  STABILITY_SECONDS, MAX_ATTEMPTS, SHUTDOWN_GRACE, POLL_INTERVAL,
  HISTORY_MAX_ENTRIES, SKIP_EXISTING_ON_START, DEBUG_LOGGING.

  The env forms of the moved knobs follow ADR 0012's deprecation rule
  (v1.3.0 honors + warns, v2.0.0 removes with ignored-value logs):
  Load gains Config.DeprecatedEnv — the moved keys set in this
  deployment — and main logs each entry naming its config.json home.
  Deliberately data, not log text, so the behavior is unit-testable;
  the list is also exactly what v2.0.0 deletes. Env precedence is
  unchanged this release: a set env var still wins, now with its
  warning.

  DEBUG_LOGGING joins the documented surfaces at last. It was the one
  knob read outside every one of them — the poller read the env var
  directly, the README table and config.json never mentioned it, and
  the repo compose turned it on by accident of history. Now a
  config.json key with the same truthy parsing as its siblings,
  default off — its true default all along — passed into the poller
  by the watcher, which no longer reads the environment itself.

  The audit the migration forced: two phantom surfaces died. PUID and
  PGID were read into the Config struct by no consumer — identity is
  compose's user: line, applied before the process exists; they stay
  env for the orchestrator and the config package stops pretending it
  owns them. DEBOUNCE_MS has been consumed by nothing since the
  hbbatch port. Both removals are behavior-neutral (nothing consumed
  them), so they ride this workstream instead of waiting for a major:
  the surface shrinks to what is real.

  buildVersion bumps to 2026-12-09-config-surface so the soak
  identifies the build.

  Gate: go vet + go test -race (181 tests) + all five smokes green —
  each migrated to the config.json surface in the next commit, so the
  smokes model the canonical deployment and their logs carry zero
  deprecation warnings.

- **ADR 0013: config surface — config.json owns the watcher's knobs**
  Issue #43: docker-compose.yml carried eighteen environment
  variables, most of them behavioral knobs. The operator's principle:
  only what the orchestrator needs before the watcher starts belongs
  in env; everything else goes to config.json.

  The operator answered on 2026-12-09:

  - The line: env keeps the mount topology (INPUT_DIR, OUTPUT_DIR,
    WORK_DIR — compose interpolates them for volumes and the
    healthcheck), the bootstrap locator (CONFIG_DIR), the host port
    (API_PORT), the process identity (PUID/PGID — the user: line),
    and the build args. Every behavioral knob — PRESET_FILE,
    PRESET_NAME, HAND_BRAKE, FFPROBE, DRY_RUN, MAX_JOBS,
    STABILITY_SECONDS, MAX_ATTEMPTS, SHUTDOWN_GRACE, POLL_INTERVAL,
    HISTORY_MAX_ENTRIES, SKIP_EXISTING_ON_START, DEBUG_LOGGING —
    becomes config.json.
  - The env forms of moved knobs follow ADR 0012's rule: v1.3.0
    honors them with a loud deprecation warning naming their
    config.json key; v2.0.0 removes them with ignored-value logs.
    The milestone title resolves as both — 1.3.0 now, 2.0.0 as the
    planned removal event.
  - DEBUG_LOGGING folds into the config package: it was read by the
    poller directly, outside every documented surface, and the repo
    compose turned it on by accident of history. A config.json key
    now, default off — its true default all along — and documented
    for the first time.

  Drawing the line honestly forced an audit, and two knobs turned out
  to be phantom surfaces: PUID/PGID are read into the Config struct by
  no consumer (identity is compose's user: line — they stay env for
  the orchestrator, and the dead fields go), and DEBOUNCE_MS has been
  consumed by nothing since the hbbatch port. Both removals are
  behavior-neutral, so they ride this workstream instead of waiting
  for a major: the surface shrinks to what is real.

  The mechanism is data, not log text: Config.DeprecatedEnv lists the
  moved keys set in this deployment; Load populates it; main logs
  each entry naming its config.json home. Unit-testable, and the
  moved-keys list is exactly what v2.0.0 deletes. Env precedence is
  unchanged for v1.3.0 — a set env var still wins, now with its
  warning.

  The smokes migrate with the surface — each writes its behavioral
  knobs into its config.json, because the smokes model deployments
  and the canonical deployment is now config.json. That also pins
  the migration: a smoke log must contain zero deprecation warnings.

  Ledger row 13 opened; the behavior lands as the next commits on
  this branch, stacked on the versioning standard (PR #48) it cites.

- **ADR 0012: versioning standard — breaking defined; removals owe a warning release**
  Issue #44 asked what the standard should be when a release breaks
  things: bump the major? Minor? The README carried a one-line triad
  (fixes -> patch, features -> minor, behavior-contract -> major;
  pick the number each time) — enough for numbers, not enough for
  edge cases.

  The operator answered on 2026-12-09:

  - Breaking = behavior changed without operator action: a config
    knob that stops being read (the silent-revert danger), a changed
    default, moved state, a changed file format, a new startup
    refusal. The class is defined by its consequence, not by which
    file an interface lives in.
  - Removed surfaces owe one warning release: the deprecated knob
    keeps working while logging its replacement; the removal release
    then logs any still-set value as ignored. Missed migrations are
    visible, never silent. Scoped to removals — changed defaults and
    moved state cannot "keep working" under a warning.
  - Latitude stays with the operator per release, but the changelog
    names the call and why — the judgment is recoverable at the next
    cold start, not just the result.

  The rule's first application is deliberate and immediate: the
  config-surface migration (issue #43, workstream 13, ADR 0013)
  removes env support for the behavioral knobs — v1.3.0 re-homes
  them into config.json while the env forms still work and warn,
  v2.0.0 removes them loudly. The standard and its first use ship in
  the same cycle, each citing the other; the milestone's title
  ("1.3 (or 2.x or...?)") resolves as both — 1.3.0 now, 2.0.0 as the
  planned removal event.

  README's Releasing section grows the one-liner into the standard.
  Docs-only: no watcher code, no buildVersion bump.

  Ledger row 12 opened.
## v1.2.0 — 2026-12-09

Build: `2026-12-09-work-root`

### Documentation

- **docs: close out workstreams 10 and 11 in the ledger**
  Post-soak close-out, the PR #42 pattern. Both rows verified against
  reality before editing: PR #45 and PR #46 MERGED (2026-12-09),
  issues #40 and #41 CLOSED via the PR bodies, the milestone drained
  to zero open issues.

  Row 10 records a clean soak confirmation: the mapped deployment
  held on real files — outputs in the rewritten tree, unmatched paths
  mirroring, restart skips at the mapped finals.

  Row 11 records the soak's one finding, the rows 8/9 style: the real
  deployment caught the drained legacy staging skeleton before merge
  (adoption moved every partial out but left /output/.processing's
  empty directory husk behind — the top-level os.Remove fails
  ENOTEMPTY on any nested tree, and real killed-encode partials are
  nested). The fix (PR #46, build 2026-12-09-work-root) removes the
  drained tree bottom-up and self-heals an existing leftover at the
  next restart; pinned by a unit test that failed against the
  pre-fix code and a smoke phase that now plants the killed-encode
  partial the first draft never created.

  The operator's soak notes end there: "no other soak notes other
  than the bug that we already fixed."

- **docs: ledger row 11 references PR #46**

- **docs: README, compose, GLOSSARY, and .env.example for the work root**
  The README gains the Work root section between Output mapping and
  Durable state: what moves (everything that is not an output), the
  mirrored structure, the compose shape for a separate work mount, the
  one-time migration with its logging, and the two deployment notes —
  the healthcheck follows the heartbeat to ${WORK_DIR:-/output}, and
  the journal's contents never change, only its file's home. Durable
  state's bullets and the Startup skip marker sentence gain the
  work-root cross-references; the Configuration table documents
  WORK_DIR; the Development section lists the new smoke.

  Both compose surfaces — the repo's docker-compose.yml and the
  README's full example — gain the interpolatable WORK_DIR entry and
  the healthcheck path that follows it; an operator who sets WORK_DIR
  in .env now gets a healthcheck that still finds the heartbeat
  without editing YAML (the exact reference-gap class the repo keeps
  closing: an option documented but unreachable from the surface an
  operator copies from).

  .env.example documents WORK_DIR like every other variable — this
  one is a scalar, so it has an env form, unlike the mapping note two
  entries above it.

  GLOSSARY gains Work root (avoid: work dir, scratch space, state
  dir) and Sidecar's definition names the two homes it can have.

- **docs: ledger row 10 references PR #45**

- **docs: README, GLOSSARY, and .env.example for the output mapping**
  The README gains the Output mapping section between Startup skip and
  Durable state: the rule shape, the operator's worked example, first
  match wins with Go regexp semantics ($1 captures), the
  extension-swap-last contract, the two guards (a rule that won't
  compile refuses startup naming the rule; a result that would leave
  the output tree is refused per file with the log naming it and the
  commands answering 409), and the two sharp edges — two sources must
  never map onto one output path (the journal keys on output, so the
  pair re-encodes each other forever), and adopting rules on an
  existing library moves where outputs are expected (pre-move them and
  the inferred-completion bootstrap adopts each, or accept the
  re-encode). How-it-works step 5 now says the final path is mirrored
  or rewritten by the mapping, and the Configuration section states
  config.json's first structured-key amendment to the keys-mirror-env
  rule. The Development section lists the new smoke.

  GLOSSARY gains Output mapping (avoid: path aliasing, routing,
  rewrite table) and Input / Output's mirrored-structure sentence
  gains the mapping's exception — the term list stays the vocabulary
  the code and docs write in.

  .env.example documents every variable, and the mapping is the first
  setting with no env form — a comment names that, where the key
  lives, and the rule shape, so an operator wiring from the example
  alone does not miss the feature the way the first soak missed
  SKIP_EXISTING_ON_START (the exact reference gap that v1.1.0's
  "carry the option in the env surfaces" commit existed to close).

- **docs: close out workstreams 8 and 9 in the ledger**
  Both soaks passed on real files and both PRs merged; v1.1.0 carries
  the builds. Row 8 records the soak evidence and the standing note
  that the old pipelines two-AAC encodes persist until re-encoded;
  row 9 records that its soak caught the nested-sidecar blind spot
  before merge — the incident worth remembering on the next cold
  start.


### Internal

- **release: the gate runs every smoke — the list is the glob**
  Found while preparing the v1.2.0 cut: release.sh's gate ran exactly
  two smokes (durable-state, web-ui) — the names as of ADR 0005. The
  startup-skip smoke landed with v1.1.0's workstream and was never
  added to the gate, so the v1.1.0 release shipped without its own
  workstream's smoke in the release gate; two more smokes (output
  mapping, work root) have landed since, and the v1.2.0 cut would
  have repeated the gap a third time.

  The fix removes the drift class instead of patching the list: the
  gate iterates scripts/smoke-*.sh, so a new smoke joins the release
  gate the moment its file lands, by existing. A hardcoded name list
  is a second copy of the repo's inventory, and every copy of an
  inventory drifts (the ADR 0001 lesson, applied to the release
  process).

  Verified by running the gate's exact loop on this tree: all five
  smokes green, the startup-skip smoke gated for the first time. The
  README's Releasing section states the glob; the script's header
  comment says the same.

- **work root: adoption removes the drained legacy staging tree**
  Soak finding on the work-root branch (PR #46): activating WORK_DIR
  moved every partial out but left /output/.processing behind as an
  empty directory skeleton. The removal was one os.Remove on the top
  dir — it fails ENOTEMPTY whenever the tree has subdirectories, and
  real libraries' partials are nested (a killed encode leaves
  .processing/Show/S01E01.m4v), so the drained skeleton survived
  exactly the litter the work root exists to end.

  The fix collects the walked directories and removes them bottom-up,
  children first (WalkDir visits parents first, so reversed collection
  order is the removal order), one os.Remove each: anything
  unreadable left inside refuses and keeps its parents — the
  leave-on-failure contract — and the warning now fires only when the
  legacy tree genuinely survives. A fresh deployment with no
  .processing no longer logs a could-not-remove warning either; the
  exists-check replaced it.

  Pinned at both layers the first draft missed: the unit test plants
  the nested partial and asserts the whole tree gone (demonstrated
  failing against the pre-fix code before the fix was applied), and
  the smoke's phase 1 now plants a killed-encode partial before
  adoption — its jobs' partials were always consumed, so adoption
  always removed a flat empty dir and the skeleton case never fired.
  Phase 2 asserts the partial moved tree-shaped AND the legacy tree
  gone, making its existing survived-check load-bearing for the first
  time.

  Self-healing: adoption runs at every startup while WORK_DIR is set,
  so a deployment already carrying the leftover skeleton (the soak's)
  has it removed by the next restart of this build — no manual rm
  needed.

  buildVersion bumps to 2026-12-09-work-root so the re-soak identifies
  the fixed build.

  Gate: go vet + go test -race (173 tests) + the work-root smoke green
  with the planted partial.

- **smoke: process-level work-root smoke (ADR 0011)**
  scripts/smoke-work-root.sh drives the relocation with the real
  watcher build and fake binaries, fresh phases, the house pattern of
  its four siblings — with a fake HandBrakeCLI that fails only the
  jobs whose output path says "broken" (exit 3, never the exit-1 skip
  contract), so one phase can hold a success and a failure at once:

  - phase 1: a legacy deployment accrues the full state family in the
    output tree — a startup-skip mark + sidecar via the census, a
    failure sidecar that parks (MAX_ATTEMPTS=1), the journal, the
    census marker, the heartbeat.
  - phase 2: -work-dir activates; the adoption announces itself and
    reports exactly what moved (the first draft asserted 3 sidecars
    where only 2 exist — the log's arithmetic was right and the
    smoke's was wrong); every legacy file is asserted gone from the
    output tree and present under the work root; the startup skip
    restores, the journal skip holds, the failure restores parked,
    and nothing re-encodes.
  - phase 3: a re-armed failure writes its fresh sidecar at the WORK
    location — the output tree stays clean through new failures, not
    just the migration.
  - phase 4: a restart under the work root holds every durable state
    with zero encodes.

  Two timing lessons from its first runs, both in the house style:
  restore and skip assertions are wait_for conditions, not immediate
  greps (the poller needs a flush tick after the API comes up), and
  the stale heartbeat is removed by the adoption rather than moved —
  the first draft's output-cleanliness check caught the leftover the
  unit tests could not see.

  Gate: the new smoke green, plus go vet + go test -race (172 tests)
  and all four sibling smokes re-run green.

- **work root: WORK_DIR relocates state out of the output tree (issue #41)**
  The output tree no longer has to carry the watcher's working files:
  WORK_DIR (env or config.json, like every scalar knob) names a work
  root for everything that is not an output — the .processing
  staging tree, .failed sidecars, the journal, the heartbeat, and the
  startup-census marker. Unset, it defaults to OUTPUT_DIR and the
  layout is byte-identical to v1.1.0: all 154 pre-existing tests
  passed unchanged before the new ones were written.

  The re-rooting is one derivation — Paths.Sidecar(final) — exactly
  the fan-out the ADR 0010 Paths consolidation was built to absorb:
  the planner (held, startup-skip, re-arm, failure restore), the
  census, the four API command handlers (hold, re-arm, re-encode,
  forget), and runJob (failure budget writes, success clears) all
  inherit from the same instance. state.SidecarPath stays as the
  file-naming primitive for the identity case. The sidecar mirrors the
  output tree's structure under the work root (a sidecar for
  output/Movies/Night.m4v lives at work/Movies/Night.m4v.failed), and
  it composes with the output mapping: a rule that rewrites where the
  output lands also rewrites where its state lives.

  The journal's home moves (<work>/.history.jsonl); its KEYS never
  change — entries stay keyed by final output path, so no journal
  format change and no migration of contents. The heartbeat and the
  census marker follow (the marker's dir parameter was already
  abstract; main now passes the work root). The Docker healthcheck
  must follow too — the compose update rides the docs commit.

  Migration (adoptWorkRoot, ADR 0011's one-time adoption): the
  startup that first sees a separate work root walks the output tree
  and moves every legacy state file — sidecars through state's own
  Load/Save (Save creates mirrored parent dirs, the nested-sidecar
  lesson), the journal and census marker whole when the work-side file
  is absent (a present one is authoritative), staging partials
  tree-shaped, and the transient heartbeat removed rather than moved
  (it is a timestamp from the old loop; the poller writes a fresh one
  at the work root — the first draft left the stale file behind,
  caught by the smoke's output-cleanliness check). Copy-by-content
  then remove, never rename(2): the work root may be its own mount and
  rename does not cross filesystems. Idempotent by construction; a
  work root nested inside the output tree is legal but skipped, so the
  walk can never double a path onto itself; failures log and leave
  the legacy file in place — a state file left behind is recoverable,
  a half-moved one is not.

  One flag-wiring subtlety caught while writing it: Load defaults
  WorkDir to the pre-flag OUTPUT_DIR, so a -output-dir flag override
  would arm relocation against a stale path by accident — the unset
  work root now follows the output tree wherever the flag moved it.

  buildVersion bumps to 2026-12-06-work-root.

  Tests at every layer: config (env beats json, unset follows a json
  OUTPUT_DIR — which initially failed because the test env var was
  set, not the code), Paths.Sidecar (identity, re-root, stray-path
  fallback, composition with mapping), the planner through a work root
  (a HELD record at the work location restores parked — the
  load-bearing durability — a failure budget restores pending, the
  census marks at the work location), Hold/Re-arm through the work
  root (two test-authoring lessons: the sidecar carries the OUTPUT
  extension, .m4v.failed, not the source's; and HandBrakeCLI exit 1
  is the skip contract, so failure fixtures exit 3), runJob writing
  its failure budget at the work root, and the adoption table (full
  move, nested-work-root skip, work-side journal wins).

  Gate: go vet + go test -race (172 tests) green.

- **ADR 0011: state relocation — one work root for everything that is not an output**
  Issue #41 asked for /output/.processing and the sidecar files to be
  relocatable, "another working space that's provided potentially at
  mount time, and defaults to /output as a root, or something like
  that" — with the honest caveat that it departs from the original
  design of sidecars next to output videos.

  The operator answered the three open questions on 2026-12-06:

  - What moves: everything that is not an output — .processing, the
    sidecars, the journal, the heartbeat, and the census marker, one
    work root. The issue's literal scope (.processing + sidecars) was
    offered and declined: leaving the journal behind would silently
    re-encode a whole library the day a fresh work root opened an
    empty journal.
  - Optional: WORK_DIR, defaulting to OUTPUT_DIR. A deployment that
    sets nothing is byte-identical to v1.1.0. The required-mount
    variant was declined for the compose churn.
  - Migration: one-time at first activation — held flags and failure
    budgets live in those sidecars, so ignoring the legacy files would
    silently drop operator commands. Copy-by-content then remove,
    deliberately not rename(2), because the work root may be its own
    mount and rename does not cross filesystems.

  The re-rooting is a Paths derivation (Paths.Sidecar), exactly the
  fan-out the ADR 0010 consolidation was built to absorb: the
  planner, the census, the four API command handlers, and the worker
  inherit from one instance; state.SidecarPath stays the identity
  primitive. Journal keys never change — only the file's home moves.
  The healthcheck follows the heartbeat (compose gains the
  interpolatable ${WORK_DIR:-/output} form). A work root nested inside
  the output tree is legal but skipped by the migration walk, so the
  walk can never double a path onto itself.

  Ledger row 11 opened; the behavior lands as the next commits on this
  branch (stacked on output-mapping, PR #45 — re-based if the soak
  moves anything underneath it).

- **smoke: process-level output-mapping smoke (ADR 0010)**
  scripts/smoke-output-mapping.sh drives the workstream with the real
  watcher build and fake binaries, fresh phases, the house pattern of
  its three siblings:

  - phase 1: the operator's issue #40 example — two rules rewrite
    input/movies -> output/Film Library and input/tv -> output/TV
    Shows (a nested show, like a real library), an unmatched path
    mirrors, the startup log announces the mapping and lists every
    rule, and both unmapped mirrors are asserted ABSENT — with
    replacements that differ from the input segments by more than
    case, because the first draft used Movies/ against movies/ and
    macOS's case-insensitive APFS satisfied the negative check with
    the mapped file itself (the unit-test lesson, applied before it
    could bite the smoke).
  - phase 2: a restart skips all three files at their MAPPED finals —
    grep counts the skip lines, invocations stay at 3, and the frame
    recounts "skipped":3.
  - phase 3: a broken regex in config.json refuses startup, exits
    non-zero, names rule 1, says "does not compile", and burns zero
    invocations — the preset-gate precedent visible at process level.

  Gate: the new smoke green, plus all three existing smokes re-run
  green after the Paths consolidation touched the watcher's wiring
  (go vet + go test -race, 154 tests).

- **discovery: map input-relative paths through OUTPUT_MAPPINGS (issue #40)**
  The output tree now can be structured differently from the input
  tree: an ordered rule list in /config/config.json rewrites the
  input-relative path ("movies/Night.mkv" -> "Film Library/Night.mkv")
  before the .m4v extension swap, exactly as ADR 0010 records the
  operator's 2026-12-06 answers — first match wins, $1 captures
  expand, a path no rule matches mirrors unchanged, and a deployment
  with no rules is byte-identical to v1.1.0.

  One seam. The rules apply inside Paths (the type the previous
  commit consolidated for exactly this): OutputRel is the guard
  surface, Final and Processing apply it before the extension swap,
  and the planner, the census, the four API command handlers, and
  runJob all inherit — no caller re-derives. The queue stays
  filesystem-ignorant; jobs carry the paths Paths derives.

  Config gains its first structured key: OUTPUT_MAPPINGS is a list,
  so it has no env form (a list doesn't fit an env var), and a
  malformed list is a hard Load error rather than the flat keys'
  silent skip — the rules decide where files get written, and
  half-read rules are worse than none. The README's "keys mirror env
  var names" contract gains its amendment.

  Two guards, split by what each can see:

  - Static, at startup: a rule that won't compile (or an empty
    match, which would rewrite at every position) refuses to start,
    naming the rule and pattern — the preset-gate precedent
    (ADR 0008), because churning the queue against a config that
    cannot be honored is worse than a refusal. Verified by the
    same fake-toolchain trick as the release gate: a broken
    "^(tv" aborts with rule 2 named.
  - Per file, at apply time: a $1 capture can build paths static
    validation cannot foresee, so a winning rule whose result is
    empty, absolute, or climbs with ".." is refused — the planner
    logs file and result and classifies nothing; the census writes
    no mark; hold/re-arm/re-encode/forget answer 409 before any
    mutation. The rule list is trusted operator config on a
    LAN-trust deployment; the guard exists so a mistake cannot
    write outside the output tree.

  Tests at every layer: config parse (order, empty list, malformed,
  empty match with the rule number), mapping semantics (first-match
  wins over a later, more specific rule; captures; the escape
  table), Paths derivations (mapping before the extension swap so a
  file-renaming rule cannot fight the .m4v contract; identity when
  bare), the planner through a mapped deployment (enqueue carries
  the mapped staging path and the input-relative display path;
  inferred completion records at the mapped key; the skip oracle
  finds it there), the API commands (409 table for unmappable
  sources; re-encode stages and forget journals at the mapped
  paths), and the fake-binary runJob integration (publishes
  atomically to the rewritten tree, journals at the mapped key,
  clears a planted sidecar at the mapped final).

  One test lesson folded in: the mirror-absence assertion must use a
  replacement that differs by more than case — on macOS's
  case-insensitive APFS, stat("movies/Night.m4v") finds
  "Movies/Night.m4v" and a case-only rule fakes a bypass.

  buildVersion bumps to 2026-12-06-output-mapping so the soak
  identifies the build. Startup logs the active rule count and each
  rule, so a soak can see the mapping is armed.

  Gate: go vet + go test -race (154 tests) green.

- **discovery: Paths — one home for the watcher's path derivations**
  Pure refactor, no behavior change (ADR 0010's prerequisite).

  The input/output/processing trees traveled as three loose strings
  through the planner, the API deps, and the worker, and the
  derivations were free functions (RelativePath, FinalOutputPath,
  ProcessingOutputPath) anyone could call with any of them. That was
  survivable while the derivations were pure arithmetic — but the
  output mapping needs one seam, or the planner's final path and an
  API handler's final path drift apart the first time one of them
  forgets a rule. Exactly the disease ADR 0001 was written for.

  Paths owns Relative / Final / Processing; the planner (OnStable and
  the startup census), all four API command handlers (hold, re-arm,
  re-encode, forget), and runJob hold the same instance main builds.
  The queue stays filesystem-ignorant as before — jobs carry the
  path strings Paths derives. The free functions stay exported as the
  identity kernel Paths is built on, with doc comments pointing
  watcher-learned files at Paths; issue #41's state relocation then
  lands its own path family on this type instead of fanning out over
  five callers.

  main_test's processingPathFor helper stopped re-deriving the
  processing dir by hand (filepath.Join(cfg.OutputDir, ".processing",
  OutputName(rel))) and now goes through the same Paths the watcher
  wires.

  Gate: go vet + go test -race (132 tests) green, zero behavior
  change — every derived string is byte-identical to before.

- **ADR 0010: output mapping — rewrite where files land**
  Issue #40 asked for the output tree to be free of the input tree's
  structure: /input/movies -> /output/Movies, /input/tv ->
  /output/TV Shows. Today the mirror is a contract (GLOSSARY: Input /
  Output) enforced by the one derivation the watcher shares
  (discovery.OutputName and its callers).

  The operator answered the three open questions on 2026-12-06:

  - Mechanism: ordered regex+substitution rules in an OUTPUT_MAPPINGS
    list in /config/config.json — {"match": ..., "replace": ...},
    first match wins, Go regexp semantics with $1 captures. No env
    form: a list doesn't fit an env var, so config.json gains its
    first structured key and its flat mirror rule gains an amendment.
  - Unmatched paths mirror, exactly as today — the strict alternative
    (refuse while any input path is unmapped) was declined because a
    newly created input subfolder would halt the pipeline.
  - Milestone shape: two workstreams in v1.2.0, this first; issue #41
    (state relocation) builds on the Paths consolidation this lands.

  Rules rewrite the input-relative path, not the mount path, so
  config survives mount-point changes; the .m4v extension swap stays
  last so directory rules are the common case and no rule fights the
  extension contract. Validation follows the preset-gate precedent
  (ADR 0008): a rule that won't compile refuses to start, naming the
  rule. A mapped result that would escape the output tree is guarded
  at apply time — the planner logs and encodes nothing — because $1
  captures can build paths static validation cannot foresee.

  Two sharp edges are named up front: two sources mapped onto one
  output path re-encode each other forever (the journal keys on
  output, each rediscovery of the loser mismatches), and adopting
  rules on an existing library moves where outputs are expected —
  pre-move them and the inferred-completion bootstrap adopts them,
  else the tree re-encodes under the new structure.

  The ADR also commits to the prerequisite refactor: the loose
  input/output/processing strings threaded through the planner, the
  API deps, and the worker consolidate into one discovery.Paths type
  — the mapping needs a single home or the derivations drift the
  first time a caller forgets a rule (the exact disease ADR 0001
  was written for). Issue #41 then lands its state paths on the same
  type.

  Ledger row 10 opened; the behavior lands as the next commits on
  this branch.

- **release: check the toolchain before the gate**
  The v1.1.0 cut attempt (2026-12-05) failed inside go vet with
  "Int64 not declared by package atomic" and a trailing "note: module
  requires Go 1.22" — technically accurate, completely undecipherable,
  and pointing at code (the atomic skip counter) that predates every
  recent workstream. The cause was the machine: a Go older than 1.21
  cannot even auto-download the toolchain the module's go directive
  requests, so the gate was never going to pass there no matter what
  the code said.

  The release gate now says that itself: before the unit suite runs,
  the script compares `go env GOVERSION` against the module's own go
  directive and aborts with the remedy ("install a current toolchain;
  the Dockerfile builds with golang:1.24-bookworm, keep gate and build
  in lockstep"). Version comparison is Bash-3.2-compatible arithmetic
  (Go's single-digit major makes major*100+minor a total order for
  every pairing the language will ever produce).

  Verified both ways: the standalone guard with a faked go1.18.1
  produces the abort with the remedy text; this machine's real
  toolchain passes. No behavior change to the release flow beyond
  failing earlier with a message a human can act on.
## v1.1.0 — 2026-12-05

Build: `2026-12-05-startup-skip`

### Fixed

- **fix: name the secrets-permission gap up front; gate the tag push on provisioning (#31)**
  Two fixes out of the v1.0.0 first fire, one in each script that could have prevented it. The wizard's stage 2 now pre-flights gh secret list BEFORE attempting to set: a PAT without the Secrets permission authenticates fine and then cannot set or list secrets, and the old failure text ('gh not ready') pointed at the wrong cause — the gap is now named with both remedies spelled out (add the permission, or set the two secrets in the browser, values printed). release.sh's --push path now verifies DOCKERHUB_TOKEN exists when the token in use can read secrets, and otherwise asks the operator to confirm provisioning before pushing the tag — the tag push IS the publish workflow's trigger, so the release process now refuses to fire a pipeline that cannot run; declining leaves the local tag standing with the exact recovery command printed. ADR 0005's process gains this as documented behavior in the README's Releasing section.

- **fix: the wizard never lets unconfirmed secrets pass quietly (#31)**
  The v1.0.0 first fire (Actions run 47235374820) failed exactly as ADR 0007's designed guard intends — docker login with an empty username because the repo secrets were never set — but the road there was quieter than it should have been: the operator's PAT lacks the Secrets permission, so the wizard's gh secret set failed and stage 2's only signal was a warn-and-skip that the closing summary listed under 'still to do' — easy to miss, and the release was cut anyway. Stage 2 now verifies after attempting and, if the secrets are not confirmed set, stops to spell out the browser fallback verbatim (Settings -> Secrets and variables -> Actions, both names, which values) and gates on an explicit confirmation before moving on, with the plain statement that the workflow will fail on the next release tag until both exist. Also flips ledger row 7 to merged (PR #34) with the first-fire state recorded honestly.


### Documentation

- **docs: carry SKIP_EXISTING_ON_START in the env surfaces**
  The option shipped in the README's config table but never reached
  .env.example (which claims to document every variable) or the repo
  compose's environment list — the two places an operator copies from
  when wiring it up, and exactly the reference gap that made the first
  soak attempt hard to configure correctly.

- **docs: ledger row 9 references PR #39**

- **docs: ledger row 8 references PR #37**

- **docs: record the PR-only rule for main in AGENTS.md**
  The operator confirmed the branch protection on main is intentional: every change rides a short-lived branch and a PR. This landed the moment it was confirmed, and lands as a PR itself — the first under the rule — because the alternative was pushing this directly to main, which is exactly the behavior it exists to prevent. The bullet states the bypass explicitly: credentials CAN push to main, and that makes the rule easy to violate silently, so the contract lives where every cold start reads it. The session's earlier docs-only bookkeeping commits went straight to main; the rule now covers those too.

- **docs: LICENSE (MIT) and CODEOWNERS (repo-wide, davexre)**
  MIT chosen over GPL-2.0 and GPL-3.0 with the deciding fact on the table: the published Docker image embeds HandBrake, which is GPLv2 with v2-only components — GPL-3.0 on this repo would be uncombinable with them in a distributed work, and GPL-2.0 would work but adds copyleft obligations to original wrapper code that gains nothing from them. MIT keeps the watcher maximally reusable; the image's GPL obligations ride on HandBrake's own license, with an explicit third-party notice in the LICENSE saying so — the notice matters because the repo now publishes images, and the MIT header alone would otherwise misrepresent a combined artifact. CODEOWNERS makes davexre the owner of the full tree so every PR auto-requests their review; branch-protection enforcement is deliberately left OFF, documented in the file itself: GitHub forbids a PR author from satisfying their own required code-owner review, and as the solo author of every branch in this repo, enabling it would deadlock all merges.

- **docs: workstream 7's first fire closed out in the ledger**
  The re-run published davexre/handbrake-batch:v1.0.0 and :latest — verified live on the Hub (amd64, digest sha256:cce0b5bf...). #31 closed with all three stages complete, #19's umbrella closed with all three sub-issues done, and both milestones complete: 'Release on Docker Hub' by definition, and 'Finish first release' with every bug fixed, both deferred enhancements shipped (#20 the release process, #21 the default preset), and the v1.0.0 tag carrying the changelog of everything it contains. The pipeline's first fire earned three hardening fixes that ride in the repo for the next cold start: the correct registry-auth verification endpoint, the never-pass-quietly secrets gate, and the release.sh --push provisioning check that refuses to fire an unprovisioned pipeline.


### Internal

- **poller: report stability, don't claim the planner's enqueue**
  Issue #38 soak feedback: a census-marked file logged "startup skip:
  present at the census, not encoding" and, one second later, "file
  stabilized, enqueuing" — a contradiction on screen. The poller's
  word was wrong, not the behavior: it hands stable files to the
  planner, and the planner owns the decision — a startup skip, a
  journal skip, or a held restore all report without anything entering
  the encode queue. The debug line now says what happens ("reporting
  to planner"), and the startup-skip restore says its outcome too,
  like every sibling restore (held, failed, journal skip) already did
  — a restart previously showed reporting lines with no word on why
  nothing encoded.

  No behavior change: log wording plus the restore line the durable
  restores' convention already called for. The smoke's restart phase
  now greps for the restore line so the clarity is pinned, not just
  intended. Gate: go vet + go test -race (132 tests) + the three
  smokes green.

- **state: sidecar writes create their parent directory**
  The first real soak of the startup skip (issue #38) encoded the
  whole tree despite a correct build and a set option, and the
  docker-level reproduction caught what every gate had missed: a
  sidecar lives next to the *final* output path, and a fresh output
  tree has no mirrored subdirectories until something writes there.
  The census and the Hold command can be the first writers for a
  nested file — the encode path owns MkdirAll, but nothing else did —
  so every census mark for a nested file failed
  ("recording startup skip failed: ... no such file or directory"),
  the file never entered the startup-skip list, and the normal flow
  encoded it. Real libraries are nested; the unit tests and the smoke
  used root-level files, which is exactly how the blind spot survived
  130 passing tests.

  The fix is in one place, the writer: state.Save creates the sidecar's
  parent directory (0o775, the encode path's contract) before writing,
  so every current and future sidecar caller inherits the guarantee.
  This also fixes the Hold command's latent copy of the same hole — a
  hold on a queued job in a fresh nested tree failed to persist and
  silently resurrected as a normal job after a restart.

  Pinned at every layer: Save into a fresh nested tree (plus the
  umask-002 group-writable contract asserted under the watcher's own
  umask), a census test on a nested path, and the smoke's second
  census file now lives in a subdirectory. The docker reproduction
  that caught the bug — fresh trees, nested media files, the census
  env — goes from "warning: recording startup skip failed" + immediate
  encoding to two marked files, sidecars in the mirrored subdirectory,
  and zero encodes.

  Gate: go vet + go test -race (132 tests) + all three smokes green.
  buildVersion unchanged: the branch's soak had not successfully
  started before this fix.

- **compose: make SKIP_EXISTING_ON_START interpolatable, document it**
  The previous commit hardcoded SKIP_EXISTING_ON_START=0 in the
  environment list — correct as a default, but an operator who passes
  options the PUID/PGID way (SKIP_EXISTING_ON_START=1 docker compose
  up) gets the default silently. Which is exactly how the first soak
  attempt armed nothing: the testing checkout's compose carried no
  entry, the command line carried no variable, and the watcher
  correctly encoded the tree. The interpolatable form honors both
  styles — compose-file editors change the fallback, command-line
  users override it — and the README's full compose example now lists
  the option so the reference is complete.

- **startup skip: durably ignore the tree present at first activation**
  SKIP_EXISTING_ON_START=1 (default off) makes the startup where the
  option first appears run a one-time census over the initial tree
  walk: files already in the input tree are durably recorded as
  skipped — never encoded on this or any later restart — and only
  files that arrive or change afterwards are processed. Issue #38's
  scenario: a deployment pointed at a populated tree must not chew
  through it on first contact.

  The operator's 2026-12-05 decisions (ADR 0009) shape the mechanism.
  The durable record is the sidecar — a startup_skipped status added
  additively to the .failed record, the same pattern Held followed
  (ADR 0004) — because journaling the skip as a completion would be
  inert to the skip oracle (which only consults entries whose output
  exists) while fabricating history entries with no file behind them.
  The census honors everything durable it finds: held stays held,
  unspent failure budgets re-queue, journaled and inferred completions
  defer to the normal flow that already handles them; only files that
  would have started work (fresh, or changed-before-startup journal
  mismatches) are marked. A marker at <output>/.startup-skip.done
  makes the census once per option activation, not once per restart —
  and the census never touches the oracle's skip counter, which stays
  its own telemetry.

  The planner's restore order gains one branch above the journal
  oracle (a mismatch would otherwise re-arm the skip into work at
  every rediscovery): re-arm mark -> held -> startup skip -> journal
  oracle -> re-arm -> failure restore -> fresh. A source change
  consumes its re-arm mark and releases the skip exactly like a
  parked job; the dashboard's Re-arm releases one deliberately — no
  new command, the parked family already carries it. The queue's
  Job gains a StartupSkip flag (parked-class, split at the display
  boundary); the frame gains a startup_skipped list and count; the
  dashboard gets the operator's requested blue section.

  Two defects surfaced by the new unit tests during development are
  fixed in-tree and pinned: the census initially marked
  inferred-completion candidates (output exists, no journal — that
  branch records its own no-work skip), and OnStable's startup-skip
  branch returned before honoring a consumed re-arm mark, so a
  changed source could never release its skip.

  Verification: unit coverage at every layer (sidecar round-trip and
  additive-format pin, queue restore/release, the census
  classification table, marker once-ness, poller hook seams, frame
  split, config env/JSON surfaces); a new process-level smoke,
  scripts/smoke-startup-skip.sh, drives the whole workstream with the
  real watcher build and fake binaries — census marks two files with
  zero encodes, a restart keeps them skipped, a fresh arrival
  encodes, Re-arm releases one, and a source change releases the
  last. Gate: go vet + go test -race (111 tests) + all three smokes
  green.

  buildVersion bumps so the soak identifies the build.

- **ADR 0009: startup skip — ignore the tree present at first activation**
  Issue #38 asked for an option to ignore files already in the input
  tree at startup, so a deployment pointed at a populated tree does
  not process the whole thing on first contact. The dashboard should
  show the skipped files distinctly (blue, "skipped at startup").

  The operator answered the four open questions on 2026-12-05. The
  load-bearing one: the durable record is a sidecar with a new
  startup_skipped status — journaling the skip as a completion was
  rejected on evidence, because the journal's skip oracle only
  consults entries whose output exists, so an entry for a
  never-encoded file is inert machinery that would still put
  completions in the history with no file behind them. The sidecar
  does the durability by itself and rides machinery that already
  exists: restore on every startup, cleared by re-arm on source
  change, released deliberately by the dashboard's Re-arm.

  The census runs once per option activation (SKIP_EXISTING_ON_START,
  default off), not once per restart: a marker in the output tree
  records it ran, and a deployment that predates the option can adopt
  it. It defers every file with durable state to the normal flow —
  held restores held, unspent failure sidecars re-queue, journal and
  inferred skips stay their own thing — and marks only the files that
  would have started work at startup. Deferral is what keeps the
  census from double-counting the oracle's telemetry or writing over
  evidence-backed state.

  Ledger row 9 opened; the behavior lands as the next commit on this
  branch.

- **image: bake the default preset; fall back to it when none is mounted**
  The soak's second lesson. The "default preset" was a repo file the
  operator had to copy to the config mount by hand — nothing automated
  the step — so the new startup gate turned the stale ReBurn mount into
  a crash-looping container, twice in one evening. The gate was right
  about the file; the deployment story was wrong about who provisions
  it.

  The operator's third 2026-12-04 decision (ADR 0008): the image carries
  the default. The Dockerfile bakes default-preset.json at
  /app/default-preset.json, and the watcher uses it only when the
  configured PRESET_FILE is absent — a startup log line names both
  paths. A mounted file stays authoritative (present-but-broken still
  refuses to start), so custom presets are untouched, and the compose
  config mount stays read-only — writing a default into the operator's
  config directory was considered and rejected on exactly that
  constraint.

  One contract, two files: builtinPresetFile in cmd/watcher names the
  path the Dockerfile COPYs; TestBuiltinPresetPathMatchesDockerfile
  pins them together so an edit to either cannot silently orphan the
  fallback — the drift discipline ADR 0001 exists for.

  Verified on the release image with the branch binary and no preset
  mounted:

    preset file /config/preset.json not mounted; using the image's
    built-in default preset: /app/default-preset.json
    starting handbrake-batch watcher: build=2026-12-04-builtin-preset
    ... preset=/app/default-preset.json ...

  A bare `docker compose up` now encodes with the shipped default; the
  README quick start drops the manual copy (it remains the documented
  way to pin or customize), and .env.example notes the authority rule.
  Gate: go vet + go test -race (112 tests) + both smokes green.
  buildVersion bumps so the re-soak identifies the build.

- **watcher: refuse to start when HandBrakeCLI can't load the preset**
  The workstream's first soak started against a stale /config/preset.json
  (the ReBurn-era file) while the new build requests "handbrake-batch
  default": HandBrakeCLI dumped its preset catalog and exited 2 on every
  attempt — every encode in the tree failed before starting, burned its
  attempt budget, and the durable-state design (restarts re-arm unspent
  budgets, cancel only parks in-flight encodes) made the cycle hard to
  escape by hand. Reproduced locally: a preset file without the requested
  name yields exactly the operator's catalog-dump log tail.

  The operator's revised 2026-12-04 decision (ADR 0008, second decision
  block): a preset HandBrakeCLI cannot load — unreadable, unparseable, or
  name missing — is a broken deployment, not a per-file failure, and the
  watcher refuses to start on it, like any other config-class fatal. This
  does not supersede the earlier warn-and-encode-anyway answer: that
  policy governs presets that LOAD but don't translate (encodes still
  run there); the two policies are now split by that exact line.

  Changes:

  - internal/encode: loadPresetEntry is the shared loadability check;
    VerifyPreset is the exported gate main runs before anything else
    starts. loadAudioSlots keeps translation-only failures for the
    warn path.
  - cmd/watcher/main: the gate, placed with the other config-class
    fatals, before the startup banner — a broken deployment prints one
    clear line and exits 1 (verified end-to-end on the release image:
    stale ReBurn-named preset -> "HandBrakeCLI cannot load the preset:
    preset \"handbrake-batch default\" not found", exit 1, no queue
    churn).
  - Both process-level smokes now mount the real default-preset.json as
    PRESET_FILE: they exercise the real slot translation, and a broken
    preset fails a smoke the way it fails a deployment.
  - Unit tests pin the split: VerifyPreset passes the shipped preset,
    fails the three fatal classes with their reasons, and passes a
    loadable-but-untranslatable preset (shape stays warn territory).
  - README states the boundary; buildVersion bumps to
    2026-12-04-preset-gate so the re-soak identifies the build.

  Gate: go vet + go test -race (110 tests) + both smokes green.

- **encode: translate the preset's audio slots to CLI flags (issue #36)**
  HandBrakeCLI ignores a preset's AudioList for tracks selected with
  --audio: each explicit track is appended as a bare dict and, absent
  --aencoder, stamped with the container-default AAC. Every encode this
  pipeline ever ran therefore carried two default AAC tracks — the
  video half of the preset applied, the audio half silently discarded.
  Issue #36's mediainfo (two identical AAC LC 6-channel tracks) is the
  exact signature; ADR 0008 has the source receipts and the reproduction
  matrix.

  The fix translates the preset's own two AudioList slots into the
  per-track flags HandBrakeCLI does honor (--aencoder, --mixdown, --ab,
  --arate), read once at startup from the same file HandBrakeCLI gets.
  The preset stays the single source of truth; hard-coding the settings
  in Go was rejected because it would silently override every custom
  preset's slots.

  The shipped preset changes with the code, per the operator's
  2026-12-04 decisions (ADR 0008): slot 1 becomes Auto Passthru — "pass
  through the original for the first track, even if it's 2 channel
  format" — with AudioCopyMask [aac, ac3, eac3] (mp3 offered, declined);
  non-masked sources keep the AC3 fallback; a preset the translation
  can't honor warns loudly and encodes anyway (queue liveness over a
  startup refusal, the operator's explicit choice). copy:ac3 was
  rejected on measured evidence: an EAC3 source drops slot 1 entirely
  (single aac,2 output).

  Tests pin every seam: the golden translation of the shipped preset,
  the rendered flags, the structural-failure table behind the warning,
  the warn path's command shape (no half-translated slots), and the
  full characterization of the watcher's command line read against the
  real preset file. Both smokes pass; the release gate (vet + race +
  smokes) is green.

  End-to-end on the release image, real watcher binary from this
  branch, updated preset mounted:

    ac3 5.1  -> ac3,6 + aac,2   (passthrough + ProLogic AAC)
    eac3 5.1 -> eac3,6 + aac,2  (the surround original, untouched)

  Deployment note: the code and the preset ship together — an old
  copy:ac3 preset under the new code reproduces the EAC3 slot-drop, so
  upgrading deployments must re-copy default-preset.json to their
  config mount (README states it; the operator's soak covers it).

  buildVersion bumps so the soak identifies the build.

- **ADR 0008: enforce the two-slot audio contract via CLI translation**
  Issue #36 reported two identical 6-channel AAC tracks where the default
  preset promises a passthrough surround slot plus a 2-channel ProLogic
  AAC slot. Root cause (verified against HandBrakeCLI master source and
  reproduced on the release image): --audio puts the CLI in
  explicit-tracks mode, where the preset's AudioList is never consulted
  for the selected tracks — without --aencoder the CLI stamps the
  container-default AAC onto every track. The audio half of the preset
  has been silently discarded on every encode since the hbbatch port.

  The operator answered the three open questions on 2026-12-04: slot 1
  is Auto Passthru of the original track (mask aac/ac3/eac3, mp3
  declined; "pass through the original for the first track, even if it's
  2 channel format"); non-masked sources keep the AC3 fallback; a preset
  the translation can't honor means warn-and-encode-anyway, not a
  startup refusal. The evidence matrix in the ADR records why copy:ac3
  was rejected (EAC3 sources drop slot 1 entirely) and why hard-coding
  the slot settings in Go was rejected (the preset stays the single
  source of truth).

  Ledger row 8 opened; the behavior lands as the next commit on this
  branch.
## v1.0.0 — 2026-12-03

Build: `2026-12-03-default-preset`

### Added

- **feat: tag-triggered Docker Hub publish pipeline (#19, #30-#32)**
  The entire CI surface of ADR 0007: .github/workflows/publish.yml — one job, no matrix, plain docker build/push steps (stdlib-first CI, no third-party actions) — triggered by v* tag pushes, the release gate's output per ADR 0005, so it publishes rather than re-gates. CPU build, amd64, davexre/handbrake-batch private, vX.Y.Z plus latest. It deliberately fails until the credentials exist: its first real fire is v1.0.0 and that should not happen unprovisioned. The adoption docs (README's Running-the-published-image section, private-pull note, GPU-stays-local-build) land with the workflow because a documented pull that cannot work is worse than none. The credentials themselves are operator-manual (issue #31): scripts/provision-publish-credentials.sh walks the three human-only steps — Hub token (verified live against the Hub API before anything is saved; deliberately never written to any local file, its persistence homes are the GitHub secret and the server's docker login), the two repo secrets the workflow reads, and the media server's authenticated pull login — committed per the repo's scripts-as-process-home culture so a cold start re-runs it instead of re-asking an AI. No watcher code touched, so no buildVersion bump; unit suite re-verified for branch hygiene.

- **feat: default-preset.json — ReBurn's parameters under our own name (#21)**
  ReBurn leaves the repo; the shipped default is default-preset.json, preset name 'handbrake-batch default', parameters byte-identical to ReBurn except the one name line — verified by diffing the parsed JSONs before the old file was deleted (a text-level substitution, so formatting is untouched too; the diff is literally 101c101). The operator's three calls (ADR 0006): keep the 480p/RF18/29.97 parameters for library consistency, keep the two-slot AC3+AAC audio layout (the Selection duplication contract, zero code change), and the stable name with no target baked in. Every reference now points at the new name (config default, Dockerfile, compose, .env.example, encode tests) and the README's preset notes now state what the default actually encodes — targets the ReBurn era never documented — plus the two-slot contract for custom presets. A new contract test pins the seam from the code side: the shipped file parses, carries exactly the two audio slots buildArgs duplicates into, keeps Foreign Audio Search on for the Selection scan mode, x264 RF18 as documented, and its name equals the config default — preset and code cannot silently drift apart. buildVersion bumps to 2026-12-03-default-preset; 93 tests with -race, both smokes green.

- **feat: the release gate, tag, and generated changelog (ADR 0005)**
  The necessary code the issue asked for, in two scripts with one seam: scripts/release.sh owns the process (refuse non-main or dirty trees, reject malformed or existing versions, run the full gate — vet + test -race + both smokes — generate the changelog section, commit it, cut the annotated tag recording the shipped buildVersion; --push opt-in, publishing deliberately left to issue #19), and scripts/changelog-section.sh is the pure generator so it is inspectable and testable on its own: commits since the previous tag, grouped by conventional-commit prefix (workstream features under Added, fixes under Fixed), bodies included because the repo writes them as rationale — the changelog maintains itself and reads like the ledger. CHANGELOG.md lands as the script-owned stub; the README gains the Releasing section with the version policy (fixes patch, features minor, contract changes major) and the two-identities note. Bash 3.2 throughout, per the smoke lesson. Verification without cutting a real release: gate refusals exercised live (this branch correctly refuses), the generator run against the full 70-commit history (four ordered sections, bodies indented, no leaked separators — after fixing git's %x-hex-only format escapes, BWK awk's lack of octal string escapes, git's per-record trailing newline, and an apostrophe inside the awk program that terminated its shell quoting), and the splice simulated against a hypothetical prior release. First real exercise is v1.0.0 after queue-control merges.

- **feat: Forget — drop a queued or parked cycle, output stands (#28)**
  The operator's scenario: re-encode a video, hold it, and it can never be removed — Parked offered only Re-arm, which encodes the thing they decided not to encode. The scope they chose ("previously encoded") is the design gift: for a job whose output exists, there is a clean end-state — the existing output STANDS as the completion for the source's current state — which makes removal durable. POST /api/forget drops the pending or parked cycle (running refuses; Cancel's territory), clears the sidecar so a held job cannot resurrect as parked after a restart, and journals the current source fingerprint when the journal does not already vouch it, so the skip oracle keeps the job gone across restarts and rescans until the source changes again. An already-vouched source gets no new entry — re-appending would downgrade a witnessed record to inferred. Named Forget, not delete, because nothing is removed from disk; GLOSSARY gains the term with delete in its avoid-list. Scope guard: without a published output the command refuses — a never-encoded file still needs its encode. buildVersion bumps to 2026-12-03-forget; ledger's soak line now records both confirmations and the #28 fix. The smoke phase drives the operator's exact flow (re-encode, hold, forget: gone from parked and queued, no sidecar, no invocation) — and got its own lesson: macOS bash 3.2 cannot parse the nested-$() quoting the earlier phases avoided, so the path extraction is a top-level assignment.

- **feat: error flashes read as errors; top/bottom reorder buttons (#23, #24)**
  Two dashboard-polish items from the Finish-first-release milestone, one commit because they share the page file. #23: the single flash style was green for everything, so a refusal read as 'nothing wrong' — flash() gains an error variant (red, per the issue's taste leeway; the orange --warn token is a one-line swap if preferred) and every failure path in post() uses it; the page test pins the style's presence so it cannot silently regress. #24: MoveTop/MoveBottom send a pending job's sequence below the minimum or above the maximum of the other pending jobs — boundary-refusing like the single-step moves (already first, already last, or alone in the queue, which is both) — the reorder command gains 'top'/'bottom' directions, and the rows gain double-arrow buttons with the same disabled-at-ends treatment. README documents the extended direction set; buildVersion bumps to 2026-12-02-first-release. The ledger row rides along: milestone items #18/#22-24 fixed on this branch, #20/#21 awaiting operator input, soak checklist stands.

- **feat: re-encode queues behind a running encode, no refusal (#22)**
  The 409 ("already running; cancel it first") made the operator babysit the interface for the one case that has an obvious right answer: the WS3 race fix already gave reset-Enqueue exactly the needed semantics on a running entry — flip to a fresh pending cycle at the back, and the running job's teardown removes only its own running entry, so the cycle survives it and encodes next. Removing the refusal was half the work; the frame had to stay honest, because the queue entry goes pending MID-ENCODE: Running now derives from the tracker (the live truth of what is encoding, and the owner of progress anyway — the queue-status join disappears), and Queued hides a cycle whose source is still in flight, so the file shows once as running with its next cycle waiting, never as "queued" while visibly mid-encode. The smoke initially proved the wrong thing twice over: its wait for "movie encoding" matched the PREVIOUS phase's still-running encode (that phase's own wait passes at encode start, and any progress satisfies a frame-level grep), so the second POST landed on a still-pending entry and no behind-cycle ever existed — journal 14 instead of 15. The wait now pins movie itself in the running array, and the journal count pins that both cycles completed.

- **feat: the awaiting section counts down from the poller's clock (#18)**
  The operator saw files linger in the section longer than the stability window and suspected the UI's refresh rate. The display was never the bottleneck — frames stream every second and the section cleared at the enqueue moment. The real excess is invisible state: the 60s clock restarts on every post-arrival change (downloader mtime touches, renames into place, Sonarr post-processing — each restart buys a full extra window), and on the ro-mount, where fsnotify is the documented-dead path, observation itself lags up to POLL_INTERVAL. So the fix is legibility, not cadence: the stability clock lives in the poller, so the poller now owns the read surface — every awaiting entry carries eligible_in_sec, and the page shows "eligible in ~Ns", so a restart is visible as the countdown jumping back up instead of a mysteriously slow file. Files renamed into place (which fire no change mark at all) become visible too. Planner.PendingRearms retires with its only consumer gone; the re-arm MARK mechanism stays, as queue semantics. The smoke caught the view becoming MORE honest: two waits that used to pass at queued-time now matched at awaiting-time, so they pin "queued":N explicitly — and the operator should know POLL_INTERVAL=1-2s is the config lever for observation lag on the polling-only path.

- **feat: hold and reorder commands; the frame tells the truth about order (ADR 0004)**
  Two new routes compose the primitives exactly as ADR 0003 set the pattern: /api/hold parks a pending job (MarkHeld refuses running — that is Cancel's) and writes the durable half, the held sidecar; the parked list shows "held by operator" and the existing Re-arm releases it by removing the sidecar. /api/reorder is direction-based so the buttons stay trivial; a future drag handle posts the same route. The frame's queued list now renders in dequeue order — FIFO by age with moves applied — replacing the old sort-by-CreatedAt display, so the buttons operate on exactly the order the workers honor; the test pins that display equals dequeue. The page gains up/down controls (boundary buttons disabled client-side, the server refuses races) and a Hold button per queued row. buildVersion bumps to 2026-12-01-queue-control.

- **feat: a hold outranks every rediscovery rule (ADR 0004)**
  One check at the top of OnStable's decision tree, before the skip oracle, the re-arm branch, and the budget restore — any of which would otherwise release the job. This placement is the whole decision: the operator said "do not encode this until I say," and a Sonarr upgrade is exactly the surprise the hold gates, including the while-the-watcher-was-down variant (fingerprint mismatch — no change report ever fired, so guarding only the re-arm branch would have missed it) and the already-completed variant (skip oracle would have swallowed the job into invisibility). Held sources restore as parked with the reason carried, the sidecar survives for the next restart, and the explicit Re-arm command releases by removing the sidecar, flag and all. The package's decision tree doc gains the held row at the top, where the code now classifies it.

- **feat: the sidecar gains the held flag (ADR 0004)**
  The durable half of Hold: FailureRecord.Held, omitted when false so non-held sidecars stay byte-identical to the pre-ADR-0004 format, and legacy sidecars read as unheld with no migration. This flag is what a hold outlasts restarts on — the planner's restore rule keys off it — and what an explicit Re-arm clears, since Re-arm removes the sidecar entirely.

- **feat: FIFO dequeue, manual moves, and hold on the queue (ADR 0004)**
  The ordering half's prerequisite plus the hold's queue semantics, on the owning package. Job gains EnqueueSeq — stamped when a job enters the ready set as a fresh cycle (new, re-armed, restored), preserved across plain rediscovery, which is the same cycle — and Dequeue takes the lowest seq: FIFO by age, replacing map-iteration order that was never a contract while the dashboard displayed an order the queue did not honor. MoveUp/MoveDown swap sequences with the adjacent pending job under one lock, so a worker can never dequeue mid-move; boundaries and non-pending jobs refuse. MarkHeld parks a pending job without spending an attempt and refuses running jobs — an in-flight encode is Cancel's to stop — so a hold can never race a worker that already owns the job. RestoreHeld is the ADR 0002 amendment at the queue level: held restores as parked regardless of budget, the stated exception to the unspent-budget rule. Fresh cycles append: re-arm and reset claim the back of the queue.

- **feat: re-arming state in the frame and page (ADR 0003)**
  Soak feedback, second half: the frame gains a rearming list and count sourced from the planner's pending marks, and the page shows it as its own section between Encoding and Queued — "source changed; will re-encode once stable". Deliberately NOT counted as queued: the stability window exists precisely because the file is not ready, and the queue means ready; the operator's file no longer vanishes from the UI for that whole window, it moves running -> re-arming -> queued. buildVersion bumps to 2026-12-01-web-ui-rearm per the behavior-change rule.

- **feat: the planner exposes its pending re-arms (ADR 0003)**
  Soak feedback: a file that changed mid-encode correctly stopped encoding and re-queued later, but between the cancel and the re-enqueue it was visible only in the console log — the watcher's "will re-process once stable" promise had no read surface, so the dashboard lost the file for the whole stability window. The promise was always backed by state: the planner's unconsumed re-arm marks. PendingRearms lists them (sorted, existence-checked) for the frame's re-arming section. A mark whose source vanished is consumed here rather than listed forever — nothing can report a vanished file stable, and a recreated file re-marks itself via the poller's change event — which also bounds a map that previously kept one dead entry per mid-watch deletion.

- **feat: wire the dashboard into the watcher (ADR 0003)**
  main starts the api server on API_PORT (default 8080) next to the worker pool and composes it from the owning packages; a ListenAndServe failure logs and encoding continues — the dashboard is an observer and never load-bearing. Shutdown order encodes that: workers drain first under SHUTDOWN_GRACE while the operator can still watch, then a bounded 5s apiSrv.Shutdown closes the SSE connections before exit. runJob stamps DurationMs into the completion record from encode start to publish. buildVersion bumps to 2026-12-01-web-ui so docker compose logs identify the build; API_PORT joins the env and config.json surfaces like every other knob.

- **feat: HTTP API and dashboard page (ADR 0003)**
  The operator surface: one embedded page at / (go:embed, vanilla JS, no toolchain), a JSON frame of the whole queue, and SSE at /api/progress streaming that same frame once per second — one derivation, two transports, a ticker read of shared state with zero coupling to the encode path. Commands per the Glossary: Pause/Resume, Cancel (404 when nothing runs, idempotent while the worker owns teardown), Re-arm (queue.Rearm plus the sidecar clear a source-change re-arm does, so a restart cannot resurrect the parked state), and Re-encode (journal-identified, 404/410/409 on unknown/vanished/running, fresh budget, atomic republish). go.mod bumps 1.20 to 1.22 — the minimum for ServeMux method+pattern routing; the image already built on Go 1.24. RelativePath joins the path derivations in discovery: the planner and both command handlers derive input-relative paths from one place. No auth, by decision — the LAN is the trust boundary.

- **feat: promote the in-flight map to a shared tracker (ADR 0003)**
  The in-flight entries (progress, cancel hook, output paths) were a private map in cmd/watcher, built for a dashboard that had no way to read them. ADR 0003 promotes them to internal/inflight: the worker writes, the HTTP API reads, one home for the derivation. The two stop paths share the cancel hook but now stay distinguishable, because their queue outcomes differ by contract: a source-file change (Stop) removes the entry for a fresh re-encode, while an operator Cancel (new) keeps it marked so runJob parks the job with attempts preserved and writes the sidecar — the restart restore path then treats it like any other unspent budget. main.go loses its last piece of manual lock-guarded shared state; the tests pin both cancel contracts.

- **feat: journal durations and enumeration (ADR 0003)**
  The dashboard's metrics decision: counts plus per-job encode durations with a rolling average (ADR 0003). DurationMs is one additive field, omitted when zero, so inferred completions keep the pre-ADR-0003 line format byte-identically and legacy lines read as zero — unknown, not wrong, no migration. Recent(n) walks the in-memory append order backwards to give the history view newest-first, bounded by the caller.

- **feat: queue snapshot, pause, and operator cancel (ADR 0003)**
  The dashboard's read surface starts at the queue, its owning package (ADR 0003: one derivation, one home). Snapshot returns copies split by ready/parked set so the HTTP layer can never mutate queue state by reading it. Pause blocks Dequeue — workers finish in-flight encodes, then start nothing new — and is deliberately memory-only: a fresh Queue after restart is never paused, per the Glossary. MarkCancelled parks without spending an attempt: operator Cancel preserves the budget, unlike a failure (increments) and a source-change cancel (resets), so a cancelled job is re-armable with whatever budget remained.

- **feat: wire durable state into the watcher (ADR 0002)**
  The poller now reports stable files to the discovery planner instead
  of enqueuing directly; the worker persists outcomes it used to drop:

  - journal opened at startup (fatal on error: a watcher that cannot
    read its own journal would silently re-encode the whole library);
  - success appends a witnessed completion carrying the source
    fingerprint captured at encode start, and clears the sidecar at
    the FINAL output path — the old Remove pointed at the .processing
    staging copy, where no sidecar was ever written (silent no-op);
  - failure (encode or invocation) writes the sidecar with the
    post-increment attempt budget at the final output path;
    source-change cancel writes neither sidecar nor journal (README
    contract, now pinned by a test);
  - onChange feeds the planner, so a changed source re-arms on its next
    stable report — fixing the never-called queue.Rearm gap while
    durable parked state lands in the same change (a parked job with
    no re-arm would outlive restarts forever);
  - HISTORY_MAX_ENTRIES config (default 10k) with env + config.json
    plumbing, mirroring the existing keys.

  Integration-tested against fake ffprobe/HandBrakeCLI through runJob
  itself: success journals + publishes + skips after a simulated
  restart (fresh queue, reopened journal); failure parks and restores
  parked across restart; cancel leaves no failure record.

  buildVersion bumped: docker compose logs must distinguish this
  behavior change from the absorb build.

- **feat: durable-state decision tree for stable files (ADR 0002)**
  The discovery planner is the single seam between the poller and the
  queue. Each stable file is classified once: journal skip (output
  exists + recorded fingerprint matches), inferred-completion bootstrap
  (pre-journal output: record current fingerprint, skip once), sidecar
  restore (attempt budget preserved; spent budget parked; backoff
  fresh), re-arm (source changed), or fresh enqueue.

  The re-arm trigger has two arms, deliberately:
  - the poller's change report covers upgrades that happen while the
    watcher runs;
  - a journal fingerprint MISMATCH covers upgrades that land while it
    is down — no event ever fires for those, and without this arm the
    stale output would skip forever.

  Re-arm clears the sidecar alongside the attempt budget: no failure
  record survives against the new source, or a restart would restore
  attempts the operator believed reset.

  OutputName centralizes the input-rel -> .m4v output mapping so the
  staging path, final path, and journal keys cannot drift apart (the
  drift class ADR 0001 was written for).

  Not yet wired into the watcher; main follows.

- **feat: sidecar records carry their source path**
  FailureRecord gains source_path so a .failed sidecar next to a final
  output is self-describing — the restoring side rediscovers the source
  via the poller, but humans tailing a media library and the future
  dashboard read the mapping straight from the file. The schema is free
  to change: no sidecar was ever written before this workstream (ADR
  0001 noted the package was never wired).

  Also pins state's contract with its first tests: atomic Save leaves
  no .tmp, Load distinguishes absent (ErrNotExist) from corrupt (error),
  Remove is idempotent.

- **feat: queue restores a job's durable failure state**
  RestoreFailed seeds a discovered job from its .failed sidecar:
  attempt count and last error preserved, parked when the budget is
  spent, pending otherwise (backoff starts fresh per ADR 0002). Jobs
  the queue already tracks are left alone — rediscovery must never
  demote a running job.

  queue_test.go also pins the pre-existing semantics the durable-state
  work leans on: dedupe by source path, attempt preservation across
  plain re-enqueue vs reset on re-arm, parking at maxAttempts, and that
  a plain enqueue cannot revive a parked job (only re-arm may).

- **feat: append-only JSONL completion journal (ADR 0002)**
  One record per completed encode at <output>/.history.jsonl: the
  source's path/size/mtime captured at encode time plus a witnessed
  flag, per docs/adr/0002. The record is the skip oracle's store —
  Record.Matches compares a discovered source against its recorded
  fingerprint.

  - Append-only on the hot path: completions are pure appends; the
    cap prune (HISTORY_MAX_ENTRIES, default 10k) rewrites atomically
    via write-tmp+rename, keeping the newest entries, and also fires
    at load when a shrunken cap meets an oversized file.
  - Torn-tail tolerant: a crash mid-append leaves a partial final
    line; load skips it with a warning instead of refusing to start.
  - In-memory index is last-wins per output path (a re-encode
    supersedes its earlier completion).

  No wiring yet; the discovery decision tree follows.

- **feat: run encodes through the Go Selection; absorb hbbatch's pipeline**
  The encoder now owns the whole per-file pipeline hbbatch used to run:
  ffprobe probe, Selection, HandBrakeCLI argument construction, live
  output streaming, work-result masking, and bounded excerpting.

  - The shell exit-code contract becomes the internal Result struct:
    probe/no-audio/missing-input are skips, HandBrakeCLI exit codes map
    0=success / 1=skip (the old contract) / else failure, and non-zero
    exits carrying "libhb: work result = 0" are masked to success (as
    both sides previously did).
  - Live progress: HandBrakeCLI's carriage-return stream is parsed as it
    arrives; the percentage lands on the in-flight job entry and the last
    observed frame on Result.LastProgress for failure logs. The flood is
    never accumulated or logged — SummarizeOutput still bounds excerpts.
  - hbbatch's umask 002 contract is preserved via syscall.Umask at
    watcher startup.
  - DRY_RUN now reports as a skip instead of a phantom success (the old
    path logged a failed publish for a file that was never written).
  - Misconfiguration is visible: a missing HandBrakeCLI is a failure that
    burns attempts instead of hbbatch's silent exit-1 skip.
  - HBBATCH env/config plumbing removed; HAND_BRAKE drives HandBrakeCLI
    directly. Elapsed time returns to the encode logs.

  Integration-tested against a fake ffprobe and a fake HandBrakeCLI
  (streaming, masking, progress, dry run) on top of the selection golden.
  hbbatch itself is removed in the next commit.

- **feat: port hbbatch Selection policy to Go, verified against a bash oracle**
  Characterization-first, per docs/adr/0001: testdata/oracle.sh extracts
  the selection functions from the LIVE hbbatch script and runs them over
  ten fixture probes, producing golden.txt. The golden test then proves
  the Go port decides identically, quirks included:

  - jq's alternative operator does not fall through on empty strings, so
    a present-but-empty language or title tag wins (case_10)
  - "en-US" is not English-equivalent ("en us" matches no arm) while
    "English SDH" is (case_09)
  - language case-arm order: suffix "*english" beats the regional prefix
    arms (case_08/case_09)
  - forced-only subtitles are rejected on the no-English-audio path, which
    wants a full English track instead (case_05)
  - no-audio files skip (ErrNoAudio), mirroring hbbatch's NO_AUDIO

  No wiring yet: hbbatch still drives encodes until the encoder follows.

- **feat: add PID and GID control**

- **feat: add debugging to the poller**


### Fixed

- **fix: the wizard verifies PATs at the registry auth service, not the Hub API (#31)**
  Operator soak caught a false rejection: a valid Read & Write token — proven by a manual docker login — was refused by the wizard's verification because it checked the Hub REST API (hub.docker.com/v2/user/), which is the wrong verifier for personal access tokens: the v2 API authenticates passwords, but PATs 401 there even when the registry accepts them. The check now hits auth.docker.io/token with the pull,push scope for the published image — the exact endpoint docker login and docker push authenticate through, so the wizard's verdict matches what the credentials will actually do. The token-patrol URL also moves to the operator-provided app.docker.com form (https://app.docker.com/accounts/<user>/settings/personal-access-tokens), parameterized on the username the wizard now asks for first, so the script stays re-runnable for any account.

- **fix: SVG icons and press-aware rendering (#26, #27)**
  Two browser-side soak bugs, one commit because they share the page. #26: the double-triangle codepoints rendered as a golf hole and a boat on the operator's box — the classic missing-glyph fallback for U+23EB/U+23EC — so the four reorder buttons now draw inline SVG (currentColor keeps the disabled/hover styling); the single arrows convert too, since they are one font substitution away from the same bug. #27: Hold clicks did nothing — no flash, no request — because render() reassigned innerHTML every SSE frame unconditionally, destroying the DOM mid-press; the click dispatched on the common ancestor, never the button, and the delegated listener saw nothing. curl cannot catch this class, which is why every server-side check was green. setHTML now only touches the DOM when the rendered HTML actually changed (steady-state frames rebuild nothing), and render defers to pointerup while a press is active, so the element a click starts on is the element it lands on. buildVersion bumps to 2026-12-02-soak-fixes; the ledger's milestone list covers #18/#22-27.

- **fix: first observation adopts the file's mtime; awaiting lists only in-window entries (#25)**
  The operator's soak caught the startup flood: every discovered file — completed ones included — appeared in Awaiting stability with a fresh countdown, because first observation stamped a fresh clock (stableAt=now) and the section listed every unenqueued entry. That made the section claim a state long-completed files are not in — the same lie-class it was built to remove — and it delayed the startup scan's first report behind a phantom window. The file's mtime IS its stability record: first observation now adopts it (clamped for zero/future metadata), so a long-unchanged file is immediately eligible, reports on the first flush tick, and never parks in the section; live-observed changes keep restarting the clock at now. Belt and braces: Awaiting() lists only entries genuinely inside their window, so even the sub-second flush lag cannot display an already-eligible file. The poller gets its first test file pinning all of it, and the smoke asserts the section is empty right after the restart scan.

- **fix: the limbo section is 'awaiting stability', not 're-arming' (#17)**
  The operator's soak observation was mechanistically right, not just aesthetically: a newly added file still copying into the input tree fires the same change reports as a Sonarr upgrade (every growth observation calls onChange, setting the same planner mark), so first-time files sat in a section titled Re-arming with the subtitle 'will re-encode once stable' — half of it false for them. The section's actual content is 'a discovered source inside its stability window', so it now takes its name from vocabulary the GLOSSARY already owns: Awaiting stability, with the subtitle 'still changing; will encode once stable' — true for copies and changes alike. The frame key follows the counts family (awaiting, joining queued/running/parked/skipped); the mechanism names stay honest (Planner.PendingRearms still returns re-arm marks, the same split as MarkCancelled vs the parked UI state). README and GLOSSARY now say the section lists newly-arrived files too. Rejected names: 'incoming' (vague, collides with nothing but says nothing), 'settling' (suggests the watcher is doing the settling), keeping 're-arming' with a redefinition (stretches the queue's re-arm action — a fresh-budget re-enqueue of a known job — over first-time files it never meant). buildVersion bumps to 2026-12-02-awaiting-stability.

- **fix: command buttons ride data-attributes, not inline JS (#16)**
  The soak found Re-encode dead on a previously encoded video; the code inspection found the whole class. Every path-bearing button (Cancel, Hold, reorder, Re-arm, Re-encode) interpolated file paths into single-quoted JS inside onclick attributes, and esc() escapes for HTML contexts, not JS strings — a title like Don't Look Up terminated the handler's string at render time, so the click fired no request at all. No HTML-escaping scheme can fix that: the attribute decoder runs before the JS engine, so an entity-encoded apostrophe decodes back into the same broken string. The buttons now carry data-cmd/data-path attributes and one delegated listener hands dataset values to post() — any path travels as data, never as code. The page test pins the shape (no onclick-built commands, all five data-cmds present), and the smoke gains an apostrophe-named file driving encode → history → re-encode end-to-end, pinning the server side of the same name class the synthetic smoke names could never hit. buildVersion bumps to 2026-12-02-command-buttons.

- **fix: a re-armed source must survive the old job's teardown**
  A pre-existing race, exposed by the dashboard soak and made deterministic by the smoke's slow-teardown fake: when a source changes mid-encode, the poller's re-arm Enqueue can land before the killed encode finishes winding down — it refreshed the running entry's paths and budget but left it running — and the teardown's MarkDone, keyed only by source path, then deleted that fresh cycle. With the re-arm mark already consumed, the file existed in no state at all until some later filesystem event happened to re-mark it: lost from the queue, from the counts, and from the UI, returning only by accident. Two queue changes close it: Enqueue(reset) claims a running entry back to pending immediately (a fresh cycle the dying worker must not consume), and MarkDone removes only the RUNNING entry — a pending replacement survives the old job's exit. The unit test pins the exact interleaving the smoke log showed: re-arm lands first, teardown second, the fresh job dequeues after.

- **fix: heartbeat proves poller-loop liveness; unify staging dir name**
  - Heartbeat is now written by the poller's own loop (immediately at
    startup, then every POLL_INTERVAL) instead of an independent ticker
    goroutine, and the healthcheck verifies freshness (find -mmin -2)
    instead of mere existence, so a stalled discovery loop goes unhealthy
    within ~2 minutes.
  - Unify the staging directory name on .processing: the poller's ignore
    check and the glossary still said .inprogress.
  - README: match the healthcheck example; fold the "Queue dashboard /
    metrics" roadmap bullet into "Web UI / HTTP API".

- **fix: add log line for software version**

- **fix: GLM takes a stab at the bugs**

- **fix: correct directory permissions issues**

- **fix: yet one more watcher fix for exit codes**

- **fix: handle hb CLI exit code 2 more correctly**

- **fix: remove </dev/null from handbrake call**

- **fix: additional debug logging**

- **fix: rejigger ownership handling**

- **fix: encode loop and hbbatch uid/gid**

- **fix: use .processing directory, remove partially processed files**

- **fix: missing wiring to run hbbatch**

- **fix: add debugging and input file check to hbbatch**

- **fix: add PATH to hbbatch env, better logging**

- **fix: output directory specification**

- **fix: address stale fsnotify in ro mount**

- **fix: correct .gitignore leaving out watcher/internal/config**


### Documentation

- **docs: record workstream 7 decisions as ADR 0007**
  Issue #19 sequenced as workstream 7, decomposed per the operator's explicit instruction into sub-issues #30 (workflow), #31 (operator-manual credentials), #32 (adoption docs), with the design settled: v*-tag-triggered (the tag is ADR 0005's gate output, so the workflow publishes rather than re-gates), davexre/handbrake-batch private CPU-only, vX.Y.Z plus latest, amd64 only, and plain docker build/push steps — stdlib-first CI, the same reasoning that chose net/http over a router. GPU stays a local build (doubling HandBrake-from-source CI time for one deployment loses); arm64 waits for an arm deployment; the workflow deliberately fails until #31's credentials exist, because its first real fire is v1.0.0 and that should not happen unprovisioned.

- **docs: mark workstream 6 merged in the ledger**
  Operator soak confirmed the default-preset build and PR #33 merged 2026-12-03 — git's rename detection tracking the old ReBurn file to default-preset.json at 98% similarity is its own corroboration of ADR 0006's byte-identical-except-the-name claim. Row 6 flips to Merged; recorded directly on main per the no-trailing-branch bookkeeping pattern.

- **docs: workstream 6 soak confirmation in the ledger**
  Operator confirmed the default-preset build encodes correctly against their library (2026-12-03) — the byte-identical-parameters claim from ADR 0006, verified the only way that matters: a real file landing visually identical. Row 6 awaits the merge.

- **docs: record workstream 6 decisions as ADR 0006**
  Issue #21 sequenced as workstream 6. Reading the shipped ReBurn preset reframed the question: it encodes at a 480p ceiling, RF18, forced 29.97 CFR — parameters the operator's whole library shares. The operator's call was deliberate conservatism on every axis: keep the 480p parameters (library consistency over modernization — a re-authored target stays available as a one-file future decision), keep the two-slot AC3+AAC audio layout (the Selection policy's duplication contract, so zero code change), and the stable name 'handbrake-batch default' with no target baked in — the naming decision the 480p decision immediately vindicated. ReBurn leaves the repo; a contract test pins the preset/code seam so the layout cannot silently drift again.

- **docs: mark workstreams 4 and 5 merged in the ledger**
  Operator soak passed and both workstreams merged 2026-12-03 via PR #29 — the stacked branch structure meant one rebase-merged PR carried both: workstream 4 (queue control: Hold, Forget, FIFO + manual ordering, plus the milestone's soak-fix batch through #28) and workstream 5 (the release process). Rows 4 and 5 both cite #29 for exactly that reason. Recorded directly on main: no trailing branch exists to carry it, and the ledger cannot tell cold starts that merged workstreams are still soaking — the same rationale as the workstream-3 merge bookkeeping.

- **docs: record workstream 5 decisions as ADR 0005**
  Issue #20 sequenced as workstream 5 (per the AGENTS.md rule: sequencing closes the issue) with its four decisions answered by the operator: a release is a gated tag — clean main, full suite, annotated semver tag; the changelog is generated from commit bodies since the last tag (the repo already writes commit bodies as rationale, so the changelog maintains itself); the tag and the buildVersion date-string stay distinct identities, tied per release by the changelog — the date-string convention just spent a week pinpointing exact builds in every soak report, and replacing or dual-stamping it buys nothing; and the first release is v1.0.0 from main once queue-control merges, with semver policy stated in the README (fixes patch, features minor, contract changes major). Docker Hub publishing is deliberately left to issue #19, whose text literally consumes this process ('publishing when a new release is created'). The branch stacks on queue-control rather than main: workstream 5's first use requires workstream 4 merged, and parallel ledger-row appends on two branches would be a self-inflicted merge conflict.

- **docs: milestone items #20/#21 deferred by the operator**
  The operator's call on the two decision-heavy milestone items: both are enhancements, not bugs, and are skipped for now — they stay open in the Finish-first-release milestone, unscheduled, rather than closing or moving to the parking lot. The ledger now says deferred so a cold start does not treat them as awaiting input. The milestone's four bug-shaped items (#18, #22, #23, #24) are fixed, closed, and pushed on queue-control at build 2026-12-02-first-release.

- **docs: workstream 4 soak progress in the ledger**
  The operator confirmed the queue-order buttons work on real files (2026-12-02) — recorded as partial soak state, because conversation evaporates and the ledger is the status source of truth. One caveat travels with it: the #16 fix rewired every command button from inline onclick to the delegated data-cmd listener, so a confirmation made on the earlier queue-control build certifies the old code path; the remaining soak should happen on build 2026-12-02-awaiting-stability, where one reorder click re-certifies the new path. Outstanding before merge: Hold end-to-end (park, source upgrade does not release, Re-arm runs it), a held job across a restart, the #16 re-encode re-test on the originally-dead video, and the #17 section check on a newly copying file.

- **docs: record workstream 4 decisions as ADR 0004**
  Queue control sequenced from the parking lot (issues #9, #10 — both soak-born, both touching the queue's semantics and its operator commands, hence one workstream). The seven answers: Hold outlasts restarts (additive sidecar 'held' flag; ADR 0002's restore rule gains a held branch — held restores as parked regardless of budget — stated as an explicit amendment, not a quiet override); held jobs present in the parked list with 'held by operator' and release via the existing Re-arm; and the operator's deliberate override of my consistency recommendation: Hold blocks re-arm. A Sonarr upgrade does not release a hold — only an explicit Re-arm does. That is the load-bearing decision: it splits Hold from Cancel (stop this run, re-arms on its own) and makes 'until I say' mean something, gating exactly the surprises a hold exists for. The ordering half: the queue becomes FIFO by age — today Dequeue is map-random while the dashboard displays an order the queue does not honor, so this is the deterministic prerequisite and a behavior change in its own right — then up/down buttons over a reorder command (the drag handle joins later on the same command), session-scoped like Pause, fresh cycles appending. Design notes stay in the closed issues; the ADR and this ledger carry the decisions from here.

- **docs: mark workstream 3 merged in the ledger**
  Operator soak passed (2026-12-01) and PR #14 — the Web UI workstream, including the re-arm visibility state and the queue teardown race fix from soak feedback — merged to main. Recorded directly on main rather than riding a trailing branch: none is in flight (sequencing the next workstream was deliberately deferred until this one closed), and the ledger cannot tell cold starts that a merged workstream is still awaiting its soak. The trailing-branch pattern resumes with the next workstream's branch.

- **docs: the parking lot is GitHub Issues (label parking-lot)**
  The operator's call over a docs/backlog.md, and the right one: unsequenced ideas get real parking-lot UX — close-on-ship, comments as the decision log, zero doc churn per idea — while the in-repo recovery path keeps only what it needs (ADRs carry decisions; issues carry not-yet-decisions). Cold-start discovery is the one real risk of parking ideas outside the repo, so AGENTS.md now instructs every future session to check open parking-lot issues, and README + the ledger point at the label instead of keeping their own copies. The three former README roadmap bullets migrated to issues #11-#13 so there is exactly one list; the two soak-born queue-control ideas (#9 Hold, #10 manual ordering) carry their design constraints and open questions in the issue bodies — including the fact that queue ordering has a prerequisite: Dequeue is map-random today, so the queue needs a defined order before anything can be reordered.

- **docs: the dashboard in the README; compose publishes the API port**
  Documents the operator surface next to the durable-state section it reads: the endpoint table, the command semantics with their restart caveats (cancelled jobs restore their remaining budget like any failure state; skipped counts are process-lifetime telemetry; pre-build completions show unknown durations), and the explicit no-auth LAN-only trust model so widening exposure is a knowing act. compose publishes "${API_PORT:-8080}:8080" — Docker binds published ports on all interfaces by default, which is exactly why the trust assumption is written down. Web UI leaves the roadmap; it shipped.

- **docs: mark workstream 2 merged in the ledger**
  Operator soak on real files passed (2026-12-01) and durable-state merged to main as PRs #7 and #8. Recorded here rather than on main directly, following the pattern the repo already set: WS1's merge status shipped with the trailing durable-state branch (the cold-start artifacts commit), so WS2's rides web-ui and lands with WS3's PR.

- **docs: record workstream 3 decisions as ADR 0003**
  The seven open questions in the workstream ledger are answered and recorded: stdlib net/http (go.mod bumps from 1.20 for ServeMux pattern routing; the image already builds on Go 1.24), SSE for live progress (a one-way stream carried by stdlib Flusher with EventSource reconnect), no auth (LAN-only trust model — a token stays an additive env var if exposure ever widens), counts + per-job encode durations as the metrics (one additive journal field; pre-existing entries read as zero, no migration), ports "${API_PORT:-8080}:8080" in compose, the read surface on the owning packages (queue snapshot, journal enumeration, in-flight map promoted out of cmd/watcher — one derivation, one home, the ADR 0001 rule), and an embedded static page via go:embed (no node toolchain).

  Already decided going in and restated in the ADR: the dashboard's commands are Pause (not remembered across restarts), Cancel, and Re-encode per the Glossary, and it reads state that is durable by design — ADR 0002 was this workstream's prerequisite, which is why this branch stacks on durable-state rather than main.

  Doc-only commit: compose, README, and code land with the implementation as their own commits, per the behavior-change rule.

- **docs: cold-start artifacts for the agent handoff**
  Four additions so a fresh session picks up the arc from the repo
  alone, in the order it should read it:

  - AGENTS.md — auto-loaded by agents: cold-start read order, the
    ADR-per-workstream and commit-rationale conventions, and the
    verification culture (characterization-first, fake-binary
    integration, process smoke, operator soak). A map to the other
    docs, not a second README.
  - docs/workstreams.md — the status ledger: workstream 1 merged
    (ADR 0001, PR #6), workstream 2 on this branch awaiting soak
    (ADR 0002, PR #7), workstream 3 (Web UI) not started, with its
    open decisions listed as questions to ask, never to guess: HTTP
    surface, dashboard transport, auth, metrics scope, port
    exposure, and the read surface the packages still lack (no queue
    snapshot API, no journal enumeration; live progress sits in a
    private map in cmd/watcher/main.go, built for the dashboard).
  - GLOSSARY: Fingerprint (journal's size+mtime at encode time) and
    Backoff (2^attempt minutes, fresh after restart while attempts
    persist) — both coined into hard use by workstream 2.
  - README: roadmap section now points at the ledger.

- **docs: durable state in the README; add the process-level smoke test**
  README: skip check becomes a numbered step (journal-driven, matching
  GLOSSARY's Skip); failure handling documents sidecars at the FINAL
  output path and the re-arm semantics; new 'Durable state and
  restarts' section (journal cap, sidecar restore, backoff-fresh
  restarts, what deleting the journal means); the Sonarr section gains
  the while-down upgrade case — the journal fingerprint catches it on
  the next startup scan. Config table and directory tree gain
  HISTORY_MAX_ENTRIES and the journal/discovery packages.

  scripts/smoke-durable-state.sh: drives the real binary against
  fake HandBrakeCLI/ffprobe through four fresh processes — encode,
  restart-skip, upgrade-while-down re-encode, skip on the new
  fingerprint — and asserts the journal contents. Run before a soak;
  it caught a leaked watcher in this very session.

- **docs: domain vocabulary and ADRs for the Web UI plan**
  GLOSSARY: add Pause, Cancel (operator) vs Source-change cancel,
  Journal, Re-encode, and Witnessed/Inferred completion; redefine Skip
  as the journal-driven check; drop the hbbatch reference from Worker.

  ADRs: 0001 absorb hbbatch into the watcher (behavior-preserving,
  standalone batch mode dropped); 0002 durable state via .failed
  sidecars plus the JSONL completion journal (journal doubles as the
  skip oracle, with inferred-completion bootstrap).


### Internal

- **test+docs: hold and reorder end-to-end; Hold named; ledger status**
  The smoke drives the whole ADR 0004 contract at process level: a held queued job waits out its peers AND a Sonarr-style upgrade of its own source (only Re-arm runs it); a manual reorder is honored by the workers, proven by the fake's per-source run log; and a held job held across a restart restores as parked — never encoding — until re-armed. The order phase initially flaked on its own assumption: three files dropped at once enqueue in map-random discovery order, so moving the last-named one 'up' intermittently meant moving the already-first job. The phase now drops files one at a time, waiting for each enqueue, pinning the one nondeterministic thing it depended on — the same lesson the journal-key fix taught. README documents the two commands, the amended restore rule where the original is stated, and the hold exception in the Sonarr section; GLOSSARY names Hold, with Cancel in its avoid-list because the two get confused exactly when it matters. Ledger row 4: implementation complete on queue-control, awaiting operator soak.

- **test+docs: pin the mid-encode source change end-to-end; re-arming named**
  The smoke gains the operator's exact scenario: a file overwritten mid-encode (Sonarr-style) must show as re-arming in the frame, write no sidecar, and re-encode once stable — the phase failed before the queue race fix and passes after, so the fix stays pinned at process level. Downstream expectations shift for the extra file (restart skips 3, journal has 4 entries). The README documents the re-arming surface in the endpoint table, the command semantics, and the Sonarr section; GLOSSARY names the state so the UI, docs, and future work share one word for it — the action stays Re-arm, the limbo is Re-arming.

- **test: process-level smoke for the dashboard; ledger status**
  The ADR's verification promise: a process-level phase that curls a running watcher. One process drives the whole operator loop — page, frame, SSE, pause (a dropped file waits), resume (encodes and publishes), cancel (parks with the sidecar written), re-arm (fresh budget, finishes), restart (startup scan skips both files on the journal oracle and the skipped count shows in the frame), and re-encode (a completed job encodes again by command). Two script bugs surfaced and are now pinned in it: pipefail turns curl --max-time's success-path exit 28 into a failure, so the SSE window is captured before asserting; and journal keys are Go-cleaned paths, so the re-encode takes its output_path from /api/history exactly as the dashboard does rather than hand-building it (a trailing-slash TMPDIR made the hand-built key miss). Ledger row 3 moves to awaiting operator soak.

- **refactor: one home for the output-path derivations; skip counter**
  FinalOutputPath and ProcessingOutputPath join OutputName in discovery so the planner, the worker, and (next) the HTTP API's re-encode and re-arm handlers all derive staging and final paths from one place — four callers was exactly the cross-boundary drift AGENTS.md exists to prevent. Behavior-identical adoption in the planner and runJob. SkipCount is the dashboard's skipped metric (ADR 0003): the planner owns the skip decision, so it owns the count; cumulative since process start by design, since a restart re-evaluates and re-counts the tree.

- **chore: remove hbbatch; the watcher is the transcoder**
  Deletes the shell script per docs/adr/0001. Its final state — the
  source the Selection golden was characterized against — is retrievable
  as "git show b990640:hbbatch".

  - Dockerfile: drop the hbbatch COPY and the jq runtime dependency
    (only the script's selection parsing needed it).
  - README: transcode step, directory tree, Sonarr cancellation, and
    preset notes now describe the in-process Selection policy and
    HandBrakeCLI invocation.
  - oracle.sh is deleted with its source; golden.txt stands as the
    frozen characterization contract and the Go test keeps enforcing
    it (see the provenance note in golden_test.go).

- **style: gofmt the watcher tree before the hbbatch absorption**
  Mechanical formatting only (struct-field alignment); no behavior
  change. Isolates formatting noise from the Selection port diff.

- **debug: add additional debug logging**

- **Fix Go builder stage: copy source before go mod download**
  Copy all watcher source files into the builder image before running
  go mod download and go build. Previously go mod download ran with only
  go.mod/go.sum present (no .go files), which caused Go to fail resolving
  local module packages during the subsequent go build step with
  'package ... is not in std'.

- **Handle source file changes mid-encode (Sonarr quality upgrades)**
  Detect when an enqueued/encoding source file changes on disk (e.g. Sonarr
  replacing a file with a higher-quality encode after stabilization), signal
  the in-flight hbbatch/HandBrakeCLI process to stop via the per-job context,
  remove partial output, and let the poller re-enqueue the file once it
  re-stabilizes as a fresh job (attempts reset).

  - poller: track enqueued files and fire an onChange callback when a tracked
    file's size/mtime changes (fsnotify + polling fallback).
  - watcher: maintain an in-flight encode registry (sourcePath -> cancel func);
    onChange cancels the in-flight encode context. The worker treats context
    cancellation as a re-process trigger, not a failure (no mark-failed/park,
    no .failed sidecar).
  - README: document the Sonarr upgrade handling behavior.

- **Add full docker compose example to README**
  Document every compose option in use: GPU and HANDBRAKE_REF build args,
  all watcher environment overrides, read-only input/output/config mounts,
  /dev/dri device passthrough, and the heartbeat healthcheck, plus the
  matching docker compose up/logs/ps workflow.

- **Fix runtime image: add missing shared libraries for HandBrakeCLI**
  Add runtime dependencies (ffmpeg/ffprobe, jq, ca-certificates,
  libjansson4, libturbojpeg0, libbluray2, libdvdnav4) to the Debian
  slim runtime stage so HandBrakeCLI starts without missing shared
  library errors. VAAPI drivers installed when GPU=1.

  Also add supporting project files:
  - Dockerfile (multi-stage: Go watcher builder + HandBrake source
    build + slim runtime)
  - docker-compose.yml with healthcheck
  - README, GLOSSARY, .env.example, reference preset JSON
  - .gitignore (excludes .DS_Store and local input/output/config)
  - watcher Go daemon (cmd + internal: config, poller, queue, encode,
    state)

- **initial commit**
