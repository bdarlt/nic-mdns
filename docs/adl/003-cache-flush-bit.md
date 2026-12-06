# ADR-003: Cache-flush bit on answers

- Status: Accepted (Adopted)
- Date: 2026-12-06

## Status

Accepted

## Context

RFC 6762 §10.2. `eth0` takes its address over DHCP. When the lease changes, a
client that cached the old address would otherwise keep using it for the full
120 s TTL.

## Decision

Set `Class: dns.ClassINET | 0x8000` on every `A` record returned. The
cache-flush bit tells clients to discard the stale record on the first new
answer.

Rejected: lowering `ttl`. It shortens the stale window but increases query
traffic and does not solve the case where the address changes immediately after
a client caches.

## Consequences

Positive: stale addresses are discarded immediately after a lease change.
Negative: none material.
