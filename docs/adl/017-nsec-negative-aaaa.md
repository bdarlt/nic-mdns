# ADR-017: Answer AAAA queries with an NSEC negative answer

- Status: Accepted (Adopted)
- Date: 2026-12-13

## Context and Problem Statement

The responder is authoritative for names in `vhosts` on IPv4 only, but it
silently dropped `AAAA` queries. Android 12's resolver sends `A` and `AAAA` at
the same time and waits for both before handing addresses to Firefox's Happy
Eyeballs stack, so a silent `AAAA` made it block until the IPv6 query timed out.
Firefox's first navigation to the `.local` name failed; the second succeeded
from the cached `A` record. `avahi-daemon` does not have this failure because it
answers `AAAA` with an `NSEC` record. Should the responder stay silent on types
it has no record for, or assert the nonexistence of the record?

## Decision Drivers

- RFC 6762 §6.1: a responder MUST respond asserting the nonexistence of a
  record the name has none of, and names the `AAAA`/no-IPv6 case as the example.
- RFC 6762 §6.1: a synthesized NSEC record MUST NOT have the NSEC bit set in the
  Type Bit Map, which is what tells it apart from a conventional signed record.
- RFC 6762 §6.5: an `ANY` query MUST be answered with *ALL* records the name has.
- The response shapes fixed by ADR-016 must not change: TTL, class, cache-flush
  and the echoed question all have to keep their transport-specific values.

## Considered Options

1. Emit an NSEC with `TypeBitMap: {A}` and match `AAAA` in `matchQuestions`.
2. Stay silent on `AAAA` (the pre-fix behaviour).
3. Emit an NSEC with `TypeBitMap: {A, NSEC}`.

## Decision Outcome

Chosen option: **1**. It fixes the timeout for clients that wait on IPv6 and
clears a MUST violation at the same time. The bitmap lists `A` alone: that is
exactly what the name has, and it keeps the record a synthesized one.

| Question | Records in Answer |
|---|---|
| `A` | `A` |
| `AAAA` | `NSEC` (`TypeBitMap: {A}`) |
| `ANY` | `A` and `NSEC` (§6.5) |

The NSEC reuses the `class` and `recordTTL` [ADR-016](016-response-shape.md)
already computes, so it carries the cache-flush bit on a multicast or QU reply,
never on a legacy one (§10.2), and its TTL is 120 or 10 accordingly. §6.1 says
the NSEC TTL SHOULD match the TTL the record would have had.

### Consequences

- Good, because an Android resolver stops waiting and the first page load works.
- Good, because `avahi-resolve`, which sends both `A` and `AAAA`, now gets two
  replies instead of one, so its behaviour is no longer transport-dependent.
- Bad, because the reply to an `AAAA` query is larger than silence, and a
  querier that expected no reply will now see one. This is what §6.1 requires.
- Bad, because `TypeBitMap` must be kept in step with what `buildResponse`
  actually emits. `TestBuildResponse_Answers` asserts the set per question type,
  so adding a record type without updating the bitmap fails the build.

### Confirmation

`TestBuildResponse_Answers` covers all six question-type and shape
combinations, and `TestVhostsMatch` pins every `vhosts` key against `A`, `AAAA`
and mixed case. On the wire, `lab.sh query home.local AAAA` must return one
`type: 47` answer with `type_bit_map: [1]`.

## Pros and Cons of the Options

### NSEC with a one-type bitmap

- Good, because it satisfies §6.1 in the direction the RFC describes.
- Good, because a one-byte bitmap is the smallest valid encoding.
- Bad, because a querier can no longer distinguish "no reply yet" from "no such
  type" by silence alone; it must read the record.

### Stay silent

- Good, because it is less code and less traffic per query.
- Bad, because §6.1 is a MUST, and a client that waits on both families hangs
  until it times out. This is the bug that produced this ADR.

### NSEC with `{A, NSEC}`

- Bad, because §6.1 says a synthesized record MUST NOT have the NSEC bit set;
  setting it would claim the name has an NSEC record of its own.
- Bad, because it widens the bitmap block from 1 byte to 6 for no information.

## More Information

**Why not answer `AAAA` with a zero-length record?** §6.1's Appendix E rejects
that: a zero-length answer cannot be told apart from a record that does not
exist, which is the entire purpose of the NSEC.

**Why not add IPv6 addresses instead?** The responder answers per NIC with that
NIC's IPv4 address and has no IPv6 source of truth; a generated `AAAA` would be
wrong on most interfaces. The negative answer states the truth.
