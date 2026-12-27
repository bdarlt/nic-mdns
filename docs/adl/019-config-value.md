# ADR-019: Configuration is a value, not package-level vars

- Status: Accepted (Adopted — supersedes ADR-008)
- Date: 2026-12-26

## Status

Accepted. Supersedes [ADR-008](008-static-config.md).

## Context

ADR-008 kept `ifaces`, `vhosts`, and `ttl` as package-level vars in `main.go`.
That made the reply shaping reach into globals for the host set and TTLs, so no
caller could vary them and no test could run the pure logic against a different
config. The refactor splits the pure layer into `internal/mdns`, which has to
own the host set and TTLs as inputs.

## Decision

Configuration stays static — no config file, no env, no discovery — but it is
constructed once in `main` by `newConfig()` and passed by value:

```go
type config struct {
    interfaces []string
    mdns       mdns.Config // Hosts, TTL, LegacyTTL
}
```

The package vars `ifaces`, `vhosts`, `ttl`, `legacyTTL` are deleted. `logLevel`
remains a package var: `*slog.LevelVar` is shared between the flag parser and
every record and is the idiomatic owner.

The `vhosts` invariant (lowercase, trailing dot) moves into the `mdns.Config`
doc comment and `TestConfigHostsAreCanonical`.

## Consequences

Positive: the pure layer is testable and reusable; no code reads a config
global; the invariant has a home at the type.

Negative: changing the host set still requires a rebuild (unchanged from
ADR-008). A caller that wants a different config can build one, which is the
point.

## Relations

Supersedes [ADR-008](008-static-config.md). See
[ADR-020](020-mdns-linux-tag.md) for the build tag on the extracted package.
