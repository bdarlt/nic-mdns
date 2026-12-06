# ADR-014: Do not bounds-check what the runtime already enforces

- Status: Accepted (Adopted)
- Date: 2026-12-06

## Status

Accepted

## Context

The receive path does `conn.ReadMsgUDP(buf, nil)` then `msg.Unpack(buf[:n])`.
A C-trained reader expects an `if n > len(buf)` guard. In Go, is such a check
needed?

## Decision

No explicit `if n > len(buf)` check is made, and none should be added.

`buf[:n]` is a re-slice, not a resize. The Go runtime bounds-checks the slice
expression and panics if `n` exceeds `cap(buf)`. Separately, `n` is returned by
the kernel, which never reports writing more bytes than the buffer holds. The
bound is enforced twice before any of our code runs, so an explicit check is
dead code.

## Consequences

Positive: no dead defensive code implying a threat model that cannot occur.
Negative: needs explaining to readers from a C background.

**Rule:** validate *values* the system reports that you cannot otherwise derive.
Never validate *bounds* the runtime enforces. Dead defensive code is worse than
none: it implies a threat model that cannot occur and invites copy-paste into
places where the same check really is load-bearing.

**Where the real risk lives:** a DNS parser's dangers are integer overflow on
RDATA lengths, compression-pointer loops, label lengths over 63, and unbounded
allocation from attacker-supplied length fields. All of those are inside
`dns.Msg.Unpack`, not in our slice arithmetic. Our mitigation is therefore not a
length check but the choice of library plus `gosec` with the `G115` integer
overflow check enabled (see `.golangci.yml`).

**Applies to a C-trained reader:** this is the one place where C habits actively
mislead. In C, `buf[n]` with a kernel-supplied `n` is a live hazard because the
compiler trusts you. In Go it is not, and adding the familiar check is pure
noise.
