# ADR index and decision log — `nic-mdns`

This directory is the single source of truth for architectural decisions.
Decisions made while bringing `nic-mdns` from "compiles" to "answers queries",
recorded so they are not relitigated. Each entry states the decision, the
reasoning, and what was rejected.

Each ADR is its own file. A Y-statement may be copied elsewhere (release notes,
PRs, stand-ups), but the copy is a pointer — the authoritative record is the
numbered file here.

**Status key:** **Accepted** = implemented in `main.go` (informal: *Adopted*).
**Proposed** = decided but not yet implemented (informal: *Open*). Plus
**Rejected**, **Deprecated**, **Superseded by ADR-NNN**.

| ADR | Title | Status | Format |
|---|---|---|---|
| [ADR-001](001-socket-options.md) | Three socket options are required for per-NIC correctness | Accepted | MADR |
| [ADR-002](002-unicast-replies.md) | Reply unicast to the querier, multicast only for port-5353 peers | Accepted | Nygard |
| [ADR-003](003-cache-flush-bit.md) | Cache-flush bit on answers | Accepted | Nygard |
| [ADR-004](004-qclass-qu-bit.md) | Validate Qclass, honour the QU bit | Accepted | Y-statement |
| [ADR-005](005-multicast-ttl.md) | Multicast TTL 255 | Accepted | Y-statement |
| [ADR-006](006-ip4-to4.md) | `ip4.To4()` at the record, not just at the source | Accepted | Y-statement |
| [ADR-007](007-structured-logging.md) | Structured logging with `log/slog`, level chosen by flag | Accepted | Nygard |
| [ADR-008](008-static-config.md) | Static configuration in package-level vars | Superseded by ADR-019 | Nygard |
| [ADR-009](009-reread-ipv4.md) | Re-read the interface IPv4 on every query | Accepted | Y-statement |
| [ADR-010](010-graceful-shutdown.md) | Graceful shutdown via a context-watching closer goroutine | Proposed (deferred) | Nygard |
| [ADR-011](011-lint-format.md) | Lint and format via golangci-lint v2 | Accepted | Nygard |
| [ADR-012](012-line-endings.md) | Normalise line endings to LF in the working tree | Accepted (action outstanding) | Nygard |
| [ADR-013](013-service-account.md) | Dedicated unprivileged service account, not `nobody` | Accepted | Nygard |
| [ADR-014](014-no-bounds-check.md) | Do not bounds-check what the runtime already enforces | Accepted | Nygard |
| [ADR-015](015-msg-trunc.md) | Check `MSG_TRUNC`, drop oversized datagrams loudly | Accepted | Nygard |
| [ADR-016](016-response-shape.md) | Two response shapes, chosen by source port | Accepted | MADR |
| [ADR-017](017-nsec-negative-aaaa.md) | Answer AAAA queries with an NSEC negative answer | Accepted | MADR |
| [ADR-018](018-taskfile-for-repeated-commands.md) | Repeated command sequences live in the Taskfile | Accepted | Nygard |
| [ADR-019](019-config-value.md) | Configuration is a value, not package-level vars | Accepted (supersedes ADR-008) | Nygard |
| [ADR-020](020-mdns-linux-tag.md) | The pure `internal/mdns` package carries the linux build tag | Accepted | Nygard |

## Reference material

- `docs/rfc6761.txt` — special-use domain names (`.local`, `.test`, `.invalid`)
- `docs/rfc6762.txt` — Multicast DNS (§5.4 QU bit, §6.7 legacy unicast, §10.2
  cache-flush, §11 TTL 255)
- `docs/rfc6763.txt` — DNS-Based Service Discovery
- `docs/gotchas.md` — Linux/Ubuntu deployment checklist (Avahi,
  `systemd-resolved`, firewall, privileges)
