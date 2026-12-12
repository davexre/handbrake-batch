# Dashboard usability: searchable, scrollable, re-ordered sections

Three v1.5.0 milestone issues from the operator's own use of the
dashboard on a real library: the Recent completions table sat below
the startup-skip list, so the live signal came last; a title hunt
meant scrolling the whole page; and every long section stretched
the page instead of scrolling within itself.

## The questions, answered by the operator (2026-12-12)

- **#57 — "processed above skipped":** processed is the **Recent
  completions** table; skipped is **Skipped at startup** — the only
  skipped list on the page, oracle skips deliberately being a
  count, not a list. The table moves directly above the blue
  section. The motivation recorded for it: completions are the
  live signal; startup skips are steady-state noise.
- **#56 — search:** **one filter input in the header**, client-side
  — a case-insensitive substring on each file's base name ("a
  particular title"), filtering every section at once. Zero-match
  sections hide while a filter is active; the header counts stay
  true, because they count state, not display. The dashboard stays
  an observer (ADR 0003's shape): the filter narrows what is on
  screen — the frame's lists and the recent-20 history rows — and
  deliberately does not search the whole journal; a server-side
  search API would grow the dashboard past its read surface for a
  case the operator did not ask for.
- **#55 — scrolling:** **every list section** — running, awaiting,
  queued, parked, startup-skipped, completions — becomes
  independently scrollable at a bounded height, and each section's
  heading sticks inside its own scroll box, so context never
  scrolls away. Uniform, not per-section: a long queue and a long
  park list are the same problem.

## Considered Options

- **Per-section search boxes** — declined: more knobs, and a title
  hunt means typing it several times.
- **Server-side journal search** — declined: the observer shape is
  ADR 0003's design; finding completions beyond the recent 20 is a
  library-browser feature the dashboard is not.
- **Scrolling only the three named sections** — declined: the
  operator's own framing was "keep the overall UI compact," which
  is a property of the page, not of three lists.

## Consequences

- The page gains a filter input styled like its siblings; an empty
  filter is today's behavior exactly.
- The section order becomes: Encoding, Awaiting stability, Queued,
  Parked, **Recent completions**, **Skipped at startup**.
- Sections are scroll panes with sticky headings — the page's
  height is bounded by its section count, not its item count.
- The known interaction-testing limit is acknowledged up front, the
  #26/#27 lesson: curl-driven smokes and served-HTML pins prove
  structure, not behavior — the page tests pin the input's
  presence, the section order, and the pane CSS; the real filtering
  and scrolling gate is the operator's soak.
- Ledger row 15 opened. buildVersion bumps so the soak identifies
  the build.

## The soak's scrollbar lesson (2026-12-12, three rounds)

The operator's first ask — always-visible scrollbars — turned out
to have no portable answer, and the soak proved it round by round:

1. Custom `::-webkit-scrollbar` styling (the classic recipe) failed
   on the operator's actual browser, Brave: modern Chromium ignores
   the pseudo-elements whenever its overlay/fluent scrollbar mode
   is active — macOS's default — the announced phase-out of the
   old trick. Firefox never honored them at all.
2. The page then drew its own bar — browser-independent by
   construction — but its handle was glued to the scrolling
   content: absolutely-positioned children of a scroll container
   ride along with it, so the "handle" traveled up with the list.
   The correct fix is restructuring every section into a wrapper +
   scroller + bar — real surgery.
3. **The operator's call, and the record:** the affordance is not
   worth that surgery. The panes keep native scrolling and the
   platform's own bars — overlay until scrolled on macOS, classic
   where the OS shows them — and the drawn-bar code is gone. The
   lesson for the next cold start: fighting the platform's
   scrollbar rendering was attempted twice, failed twice, and the
   operator accepted the native behavior deliberately.
