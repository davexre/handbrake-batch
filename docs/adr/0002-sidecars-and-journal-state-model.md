# Durable state via sidecars and a completion journal

The watcher needed its queue state to survive restarts — parked jobs were
forgetting their attempt budget on every container restart, and the dashboard
we were about to build would have displayed state that silently reset. We
decided on two persistence mechanisms instead of one state file:

- **Failures** live in per-output `.failed` sidecars (next to the *final*
  output path, not the transient `.processing` copy), written on failure,
  removed on success, loaded on startup. A restart restores attempt counts and
  parked status; backoff timers start fresh.
- **Completions** live in a single append-only JSONL journal
  (`/output/.history.jsonl`, pruned to a cap), recording the source's
  size+mtime at encode time.

The journal is also the skip oracle: a discovered file whose final output
exists *and* whose source matches its journal entry is skipped; a source that
no longer matches its entry (e.g. a Sonarr quality upgrade) is re-encoded.
Files encoded before the journal existed get an *inferred completion* entry
(the output exists, but this watcher never witnessed encoding it), upgraded to
a witnessed completion on their next encode.

## Considered Options

- **One `state.json`** holding queue, parked, and history together: mixes
  frequently-rewritten runtime state with append-heavy history, and centralizes
  state the failure path can write incrementally per-file.
- **hbbatch checks the final output path itself**: it cannot distinguish an
  unchanged source (skip) from a Sonarr-upgraded source (must re-encode),
  breaking the documented upgrade behavior.
- **Leave state ephemeral**: the docs already promised sidecars; a dashboard
  over state that resets on restart is worse than no dashboard.

## Consequences

- Two formats to read at startup (sidecar scan + journal), but each failure
  writes only its own file and completions are pure appends — no read-modify-
  write of a global document on the hot path.
- The pre-journal bootstrap means a source that changed *before* the journal
  existed can be skipped once (inferred completion with no fingerprint to
  contradict it); its next source change or operator re-encode corrects the
  entry.
