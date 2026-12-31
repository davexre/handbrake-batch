# The Title tag matches the saved name

Issue #72: HandBrakeCLI passes the source's embedded Title tag
through, so a re-named or re-encoded file can surface in Plex
under its old name. The operator's call, recorded in the issue:
make the tag match the name we're saving the file as — deletion
the fallback if that proves impossible.

## The mechanism

`--metadata title=<name>` rides every encode's command line, with
the name derived at the one seam that renders the invocation —
`buildArgs` — from the output path's base name, extension
stripped. Whatever the mapping rules, the alpha buckets, or the
overrides decided, the tag follows the file: a title-encoded
output reads one identity everywhere, in Plex and on disk.

The derivation is per-file inside `buildArgs`, so nested mirrored
paths, mapped trees, and `{{alpha}}` buckets all inherit it with no
changes of their own — the same discipline every other command-line
contract rides (the two-slot audio translation, the subtitle
decision, the override application before render).

## Considered and declined

- Deleting the tag outright — the issue's fallback, not its
  preference: a matching name is strictly more useful than an
  absent one, and the flag form is identical either way if the
  soak says otherwise.
- A config knob — the issue reads as unconditional normalization:
  no deployment wants its library contradicting its filenames, and
  a knob is a second place for the same decision.

## The honest limit

The real HandBrakeCLI's acceptance of `--metadata` is soak-gated,
like every real-binary behavior: the smokes run a fake, so the
process-level pin proves the invocation carries the flag, and the
operator's encode against the real binary proves the tag lands.
If the real binary rejects the flag, the issue's fallback — an
empty title — is the recorded next move.

## Consequences

- The command-line characterization (the pinned watcher invocation)
  gains the metadata pair; the derivation is pinned across nested,
  mapped, and bucketed outputs.
- The durable-state smoke's fake logs its full invocation and
  greps the title flag — the process-level pin.
- Ledger row 20; buildVersion bumps.
