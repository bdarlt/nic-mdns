# ADR-015: Check `MSG_TRUNC`, drop oversized datagrams loudly

- Status: Accepted (Adopted)
- Date: 2026-12-06

## Status

Accepted

## Context

A datagram larger than the receive buffer cannot be fully read. Without a
check, what happens, and is it visible?

## Decision

Use `ReadMsgUDP` and reject any datagram with `flags&unix.MSG_TRUNC != 0`,
logging a warning rather than falling through to `Unpack`. Receive buffer is
`mdnsMaxMsgSize = 9000` (RFC 6762 §17).

Why this check exists when ADR-014 says not to check lengths: the two are
opposites. `MSG_TRUNC` is not an out-of-bounds defence — the kernel cannot write
past the buffer, so there is nothing to defend. It reports **silent data loss**.
When a datagram exceeds the buffer, the kernel copies a prefix, sets the flag,
and returns **no error**. Without the check, the shortened packet reaches
`Unpack`, which fails, and we log "malformed packet" — a misleading diagnosis
that hides a real size problem behind a parser error.

This is a value the system reports that we cannot otherwise derive. That is
precisely the case ADR-014 says *should* be checked.

Rejected: silently growing the buffer on `MSG_TRUNC`. `recvmsg` cannot recover
the discarded tail of a truncated datagram; the packet is gone and the sender
must retransmit.

## Consequences

Positive: truncation is diagnosed as truncation, not as malformed input.
Negative: none material.

**Why 9000 and not `dns.MaxMsgSize` (65535):** RFC 6762 §17 caps mDNS messages at
9000 bytes. Allocating 65535 per interface would be 128 KB held for the socket's
lifetime to accommodate packets the protocol does not permit.
