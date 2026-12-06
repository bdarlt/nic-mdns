# ADR-012: Normalise line endings to LF in the working tree

- Status: Accepted (Decided, action outstanding)
- Date: 2026-12-06

## Status

Accepted (decided, action outstanding)

## Context

`core.autocrlf=true` on the Windows dev box leaves the working tree in CRLF
while the index holds LF. `golangci-lint fmt` writes LF and git converts back,
so the formatter diff never converges and every format check produces a
whole-file diff.

## Decision

Add `.gitattributes` with `* text=auto eol=lf`.

## Consequences

Positive: formatter diffs converge; no phantom whole-file diffs. Outstanding: a
one-time `git add --renormalize .` commit to rewrite the working tree. Until
then the phantom diff persists.
