# ADR-008: Static configuration in package-level vars

- Status: Accepted (Adopted — accepted limitation)
- Date: 2026-12-06

## Status

Accepted (accepted limitation)

## Context

The target box has a fixed pair of NICs (`eth0` upstream via DHCP, `wlan0`
static AP) and a fixed set of names. Should interface names, virtual hosts, and
TTL be configurable?

## Decision

`ifaces`, `vhosts`, and `ttl` remain hard-coded vars in `main.go`. No config
file, no env, no discovery. Discovery would need virtual-interface filtering and
dynamic reconfiguration, neither of which buys anything here.

## Consequences

Positive: simplest possible startup, no config parsing, no failure modes from
malformed config. Negative: changing NICs or names requires a rebuild.

**Invariant to preserve:** `vhosts` keys must be lowercase and include the
trailing dot (`"home.local."`), because lookup is
`vhosts[strings.ToLower(q.Name)]`.
