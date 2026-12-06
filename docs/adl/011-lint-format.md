# ADR-011: Lint and format via golangci-lint v2

- Status: Accepted (Adopted — pre-existing, reaffirmed)
- Date: 2026-12-06

## Status

Accepted (pre-existing, reaffirmed)

## Context

The project needs a single lint and formatting configuration that works with
the current `golangci-lint` v2 schema.

## Decision

Keep `.golangci.yml` as the single lint configuration, with `gofumpt` +
`goimports` as the formatters.

Confirmed behaviour: `revive`'s `indent-error-flow` rule flags else-after-return
and is already active under the default `revive` rule set.

## Consequences

Positive: one config, consistent formatting, matches the v2 schema. Negative:
some useful linters are deferred.

Deferred: `varnamelen` (flags names too short for their scope). It is the
closest Go analogue to Unicorn's `prevent-abbreviations`, but it is not
abbreviation-aware, and `ignore-decls` panics golangci-lint v2.15.0. Also
`min-name-length` appears to be exclusive: `3` permits `idx`/`out`/`qq`, `4`
rejects them. Tune before enabling.
