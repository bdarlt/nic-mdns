# ADR-016: Two response shapes, chosen by source port

- Status: Accepted (Adopted)
- Date: 2026-12-06

## Context and Problem Statement

Replies differ by transport: a multicast reply and a legacy unicast reply carry
different `ID`, Question section, `Class`, and `TTL` (RFC 6762 §6, §6.7, §10.2,
§18.1). Should `buildResponse` produce one shape patched at the call site, or
the shape the RFC requires for the transport?

## Decision Drivers

- RFC 6762 conformance for both multicast and legacy unicast.
- A QU question is not a legacy response; unicast replies are "subject to all
  the same packet generation rules as multicast replies" (§5.4).
- Future answers (PTR/SRV/TXT) must not have to re-derive the shape.

## Considered Options

1. Pick the shape structurally, chosen by source port (and QU handling).
2. Build one `resp` up front and patch fields mid-loop.
3. Treat QU as legacy unicast.

## Decision Outcome

Chosen option: **1**, because the four differing fields mean the questions must
be collected first and the shape decided after. `buildResponse` produces the
shape the RFC requires for the transport, rather than one shape patched at the
call site.

| | Multicast shape | Legacy unicast shape |
|---|---|---|
| When | source port 5353 (and any QU question) | source port != 5353 |
| `ID` | `0` (§18.1) | `query.Id` (§6.7) |
| `Question` | omitted (§6: MUST NOT contain questions) | the matched questions (§6.7) |
| RR `Class` | `IN \| 0x8000` (cache-flush, §10.2) | `IN`, **no** cache-flush (§6.7) |
| RR `TTL` | 120 | <= 10 (§6.7) |

### Consequences

- Good, because the Question section is now populated for legacy replies, so
  adding `PTR`/`SRV`/`TXT` answers later cannot disturb this field. The original
  `resp.Question = nil` would have had to be made conditional at every new
  answer site.
- Bad, because `unicastRequested` is a single bool across all questions; the
  per-question split is deferred (see below).

### Confirmation

Manual: a legacy client (ephemeral port) receives `ID` echoed and a Question
section; a port-5353 client receives `ID` 0 and no questions; a QU query gets
unicast delivery of the multicast shape.

## Pros and Cons of the Options

### Structural shape by source port

- Good, because all four RFC-mandated differences are handled in one place.
- Good, because it survives new answer types.
- Bad, because it requires buffering the questions before replying.

### One `resp` patched mid-loop

- Good, because it is closer to the original code.
- Bad, because ID, Question, Class, and TTL all need patching at each site.
- Bad, because the QU bit is only discovered after `resp` is built.

### Treat QU as legacy

- Bad, because §5.4 says unicast replies keep the cache-flush bit and multicast
  packet rules; this would wrongly clear cache-flush and shorten the TTL for a
  full participant.

## More Information

**A QU question is not a legacy response.** §5.4 states that unicast replies
"are subject to all the same packet generation rules as multicast replies,
including the cache-flush bit". So a port-5353 query with the QU bit set gets
**unicast delivery of the multicast shape**: ID 0, no questions, cache-flush
set, TTL 120.

**Known gap:** `unicastRequested` is a single bool across all questions. If one
question in a message sets QU and another does not, the whole reply is unicast.
§5.4 treats the bit as per-question. Correct handling needs a per-question reply
split, deferred until a client is observed doing this.
