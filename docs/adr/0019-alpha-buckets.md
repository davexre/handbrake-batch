# {{alpha}}: the alphabetical-hierarchy token

Issue #70: mapped deployments want letter-bucketed trees — movies
under `Movies/A`, `Movies/B`, … `Movies/0-9`, TV by show name —
with configurable leading words ignored ("The Big Run" sorts under
B, not T).

## The operator's sketch, adopted as the mechanism

`{{alpha}}` in a rule's replace: `{"match": "^movies/", "replace":
"Movies/{{alpha}}/"}`. The token expands per file — the title's
base name, extension stripped, configured ignore-prefixes dropped,
first alphanumeric character bucketed (digits → `0-9`, letters →
their uppercase). The expansion runs inside `OutputMapping.apply`,
the one derivation seam every mapped path already flows through:
staging, final, journal keys, sidecars, and census marks inherit
it, and the mappable guard still runs per file (the token expands
to a clean single-segment bucket by construction).

`ALPHA_IGNORE_PREFIXES` (config.json-only, like OUTPUT_MAPPINGS)
carries the ignore list — shipped default `["the"]`, the
operator's example. Exact-word matching with a space: "a" does not
drop "An Education" (only words on the list drop, and "an" is not
on it unless configured).

## Considered and declined

- A separate bucketing pass outside the mapping rules — the token
  rides the rules the operator already writes, one seam, no second
  derivation to drift.
- Collapsing letters+digits into one "misc" bucket — the issue
  names `0-9` explicitly; titles with no alphanumeric character
  fall back there, the honest catch-all.

## Consequences

- The skip oracle, sidecars, and encode details all key on the
  bucketed final path with no changes of their own.
- README's config table documents the token and the prefix list;
  `config.example.json` ships both.
- Ledger row 19; buildVersion bumps.
