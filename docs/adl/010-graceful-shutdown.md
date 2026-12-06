# ADR-010: Graceful shutdown via a context-watching closer goroutine

- Status: Proposed (Open — deferred, not implemented)
- Date: 2026-12-06

## Status

Proposed (deferred, not implemented)

## Context

`ReadFromUDP` takes no context and no timeout, so it cannot be interrupted
without either closing the socket from another goroutine or polling with
`SetReadDeadline`. Should the responder shut down gracefully on SIGTERM?

## Decision

Add `signal.NotifyContext` in `main`, pass the context into `listenInterface`,
and start a goroutine per open socket that calls `conn.Close()` on `ctx.Done()`
so the blocked `ReadFromUDP` returns `net.ErrClosed` and the loop exits instead
of reopening.

Rejected: `SetReadDeadline` polling. It needs no extra goroutine but wakes the
scheduler once per second forever and adds an error case to the hot path.

## Consequences

Positive: clean shutdown, no leaked socket. Negative: the goroutine approach
must be created and torn down *inside* the outer retry loop, and a mistake there
leaks a goroutine per reconnect — a failure mode invisible in a smoke test.

**Why deferred:** the goroutine lifecycle is easy to get subtly wrong. Current
behaviour: SIGTERM kills the process; the kernel closes the socket.
`SO_REUSEPORT` means a fast restart is unlikely to hit `EADDRINUSE`, and the
existing 5 s retry loop covers it if it does.

## More Information

Revisit when shutdown cleanliness becomes observable (e.g. a deploy that
restarts faster than the retry loop, or a monitoring gap on restart).
