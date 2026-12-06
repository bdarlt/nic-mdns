# ADR-007: Structured logging with `log/slog`, level chosen by flag

- Status: Accepted (Adopted)
- Date: 2026-12-06

## Status

Accepted

## Context

`log` has no levels. The alternative to `slog` is adding and removing
`log.Printf` calls, which loses the diagnostic exactly when it is needed.
Per-query tracing is wanted permanently but must stay silent by default.

## Decision

Use the stdlib `log/slog` default logger, with a `slog.LevelVar` wired to a
`-log-level` flag. Emit per-query tracing permanently at `Debug`. With `slog`,
`-log-level=debug` turns on the full trace and the default (`info`) leaves it
silent — nothing is added or removed between debug sessions.

Why `LevelVar` and not a plain `slog.Level`: `HandlerOptions.Level` accepts a
`Leveler`; `*LevelVar` is re-read for each record, so the threshold can be
changed at runtime (e.g. later SIGHUP handling) without rebuilding the handler.

Why a flag and not an env var: discoverable, visible in `--help`, and
expressible in a systemd unit. Env-var fallback can be added later without
breaking the flag.

## Consequences

Positive: the full diagnostic trace is always present and toggled by level.
Negative/operational: `slog` has no `Fatal` by design; `log.Fatalf` is retained
for the two startup failures where the process must not continue.
