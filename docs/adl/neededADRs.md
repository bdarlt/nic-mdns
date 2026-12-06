# neededADRs.md

Decisions made while bringing `nic-mdns` from "compiles" to "answers queries",
recorded so they are not relitigated. Each entry states the decision, the
reasoning, and what was rejected.

Status key: **Adopted** = implemented in `main.go`. **Open** = decided but not
yet implemented.

---

## ADR-001: One UDP socket per NIC, pinned with `SO_BINDTODEVICE`

**Status:** Adopted (pre-existing, reaffirmed)

Open a separate socket bound to `224.0.0.251:5353` for each interface in
`ifaces`, set `SO_REUSEADDR` + `SO_REUSEPORT`, and pin it with
`SO_BINDTODEVICE` so the kernel delivers only that NIC's multicast traffic to
that socket.

**Why:** The whole point of this project is per-NIC answers. On Linux, binding
`0.0.0.0:5353` and joining the group on `eth0` still delivers packets that
arrived on `eth1` to the same socket. Rather than filter in userspace with
`IP_PKTINFO`, isolate at the kernel level.

**Trade-off accepted:** `SO_BINDTODEVICE` requires `CAP_NET_RAW`, so the
service must run as root or with that capability. The unprivileged alternative
(`ipv4.PacketConn` + `FlagInterface` filtering) was rejected because it adds
`golang.org/x/net/ipv4` as a direct dependency and moves cross-NIC leakage from
a kernel guarantee to application logic.

---

## ADR-002: Reply unicast to the querier, multicast only for port-5353 peers

**Status:** Adopted

Capture the sender address from `ReadFromUDP` and choose the reply destination:

- source port != 5353, or the QU bit is set → unicast to the sender
- otherwise → multicast to `224.0.0.251:5353`

**Why:** RFC 6762 §6.7. Normal clients (Avahi, macOS, Windows, phones) query
from an ephemeral port and expect a unicast reply there. The original code
replied to the multicast group unconditionally, which real clients ignore,
causing universal timeouts.

**Rejected:** Also multicasting every reply "as well as" the unicast. That would
work but doubles traffic on a network segment and makes the responder look like
it is participating in a name conflict.

**Verified by:** `getent hosts home.local` resolving correctly on both NICs. Note
that `avahi-resolve`, `getent`, and `libnss-mdns` all query from port 5353, so
they only exercise the multicast branch. The unicast-to-ephemeral-port branch is
only proven by a real client on the AP (a phone opening `http://home.local`).

**Do not verify with `dig @224.0.0.251`** — it is not a valid mDNS test. See
`docs/gotchas.md` §7 for the two reasons it silently times out.

---

## ADR-003: Cache-flush bit on answers

**Status:** Adopted

Set `Class: dns.ClassINET | 0x8000` on every `A` record returned.

**Why:** RFC 6762 §10.2. `eth0` takes its address over DHCP. When the lease
changes, a client that cached the old address would otherwise keep using it for
the full 120 s TTL. The cache-flush bit tells clients to discard the stale record
on the first new answer.

**Rejected:** Lowering `ttl`. It shortens the stale window but increases query
traffic and does not solve the case where the address changes immediately after
a client caches.

---

## ADR-004: Validate Qclass, honour the QU bit

**Status:** Adopted

Mask `Qclass` with `0x7fff` for class comparison, and treat bit `0x8000` as the
unicast-requested flag. Answer only `INET` and `ANY` class queries.

**Why:** `Qclass` packs two values into 16 bits. The original code compared
`Name` and `Qtype` only, so it would answer CHAOS-class queries and could not
tell a caller that wanted a unicast reply.

---

## ADR-005: Multicast TTL 255

**Status:** Adopted

Set `IP_MULTICAST_TTL` to 255 on each socket, at the `IPPROTO_IP` level.

**Why:** RFC 6762 §11 requires TTL 255 on all mDNS packets. Clients that
validate it drop answers arriving with a lower TTL.

**Note:** The option level is `IPPROTO_IP`, not `SOL_SOCKET` (all three
preceding `setsockopt` calls use `SOL_SOCKET`). Using the wrong level returns
`ENOPROTOOPT` and the socket never opens.

---

## ADR-006: `ip4.To4()` at the record, not just at the source

**Status:** Adopted

Write `A: ip4.To4()` rather than `A: ip4`.

**Why:** `getInterfaceIPv4` already returns `ip.To4()`, so this is a no-op
today. It removes the dependency on that function's return form, and on
`miekg/dns` normalising internally, so a future refactor cannot silently emit a
16-byte IPv4-mapped address.

---

## ADR-007: Structured logging with `log/slog`, level chosen by flag

**Status:** Adopted

Use the stdlib `log/slog` default logger, with a `slog.LevelVar` wired to a
`-log-level` flag. Emit per-query tracing permanently at `Debug`.

**Why:** `log` has no levels. The alternative to `slog` is adding and removing
`log.Printf` calls, which loses the diagnostic exactly when it is needed. With
`slog`, `-log-level=debug` turns on the full trace and the default (`info`)
leaves it silent — nothing is added or removed between debug sessions.

**Why `LevelVar` and not a plain `slog.Level`:** `HandlerOptions.Level` accepts
a `Leveler`; `*LevelVar` is re-read for each record, so the threshold can be
changed at runtime (e.g. later SIGHUP handling) without rebuilding the handler.

**Why a flag and not an env var:** discoverable, visible in `--help`, and
expressible in a systemd unit. Env-var fallback can be added later without
breaking the flag.

**Note:** `slog` has no `Fatal` by design. `log.Fatalf` is retained for the two
startup failures where the process must not continue.

---

## ADR-008: Static configuration in package-level vars

**Status:** Adopted (accepted limitation)

`ifaces`, `vhosts`, and `ttl` remain hard-coded vars in `main.go`. No config
file, no env, no discovery.

**Why:** The target box has a fixed pair of NICs (`eth0` upstream via DHCP,
`wlan0` static AP) and a fixed set of names. Discovery would need virtual-interface
filtering and dynamic reconfiguration, neither of which buys anything here.

**Invariant to preserve:** `vhosts` keys must be lowercase and include the
trailing dot (`"home.local."`), because lookup is `vhosts[strings.ToLower(q.Name)]`.

---

## ADR-009: Re-read the interface IPv4 on every query

**Status:** Adopted (pre-existing, reaffirmed)

Call `getInterfaceIPv4(ifname)` per query rather than caching at startup.

**Why:** `eth0`'s address comes from DHCP. A cached value goes stale on renewal
with no signal beyond a wrong answer.

**Trade-off accepted:** One `net.InterfaceByName` + `Addrs()` syscall pair per
received query. Measured in microseconds, against a query rate in the tens per
second on a home network. Not worth a netlink subscription.

---

## ADR-010: Graceful shutdown via a context-watching closer goroutine

**Status:** Open (deferred, not implemented)

Add `signal.NotifyContext` in `main`, pass the context into `listenInterface`,
and start a goroutine per open socket that calls `conn.Close()` on
`ctx.Done()` so the blocked `ReadFromUDP` returns `net.ErrClosed` and the loop
exits instead of reopening.

**Why deferred:** `ReadFromUDP` takes no context and no timeout, so it cannot be
interrupted without either closing the socket from another goroutine or polling
with `SetReadDeadline`. The goroutine approach is idiomatic but must be created
and torn down *inside* the outer retry loop, and a mistake there leaks a
goroutine per reconnect — a failure mode invisible in a smoke test.

**Current behaviour:** SIGTERM kills the process; the kernel closes the socket.
`SO_REUSEPORT` means a fast restart is unlikely to hit `EADDRINUSE`, and the
existing 5 s retry loop covers it if it does.

**Rejected:** `SetReadDeadline` polling. It needs no extra goroutine but wakes
the scheduler once per second forever and adds an error case to the hot path.

---

## ADR-011: Lint and format via golangci-lint v2

**Status:** Adopted (pre-existing, reaffirmed)

Keep `.golangci.yml` as the single lint configuration, with `gofumpt` +
`goimports` as the formatters.

**Confirmed behaviour:** `revive`'s `indent-error-flow` rule flags
else-after-return and is already active under the default `revive` rule set.

**Deferred:** `varnamelen` (flags names too short for their scope). It is the
closest Go analogue to Unicorn's `prevent-abbreviations`, but it is not
abbreviation-aware, and `ignore-decls` panics golangci-lint v2.15.0. Also
`min-name-length` appears to be exclusive: `3` permits `idx`/`out`/`qq`, `4`
rejects them. Tune before enabling.

---

## ADR-012: Normalise line endings to LF in the working tree

**Status:** Decided, action outstanding

Add `.gitattributes` with `* text=auto eol=lf`.

**Why:** `core.autocrlf=true` on the Windows dev box leaves the working tree in
CRLF while the index holds LF. `golangci-lint fmt` writes LF and git converts
back, so the formatter diff never converges and every format check produces a
whole-file diff.

**Outstanding:** a one-time `git add --renormalize .` commit to rewrite the
working tree. Until then the phantom diff persists.

---

## ADR-013: Dedicated unprivileged service account, not `nobody`

**Status:** Adopted (`deploy/nic-mdns.service`)

Run under a dedicated `nic-mdns` system account, retaining only `CAP_NET_RAW`
via `AmbientCapabilities`.

**Why:** `AmbientCapabilities` keeps the capability across `execve`, so the
process can drop to an unprivileged user and still call `SO_BINDTODEVICE`. The
obvious choice, `User=nobody`, is wrong: uid 65534 is shared by every
unprivileged service on the box, so any of them could signal or interfere with
the responder. systemd flags it explicitly ("special user nobody configured,
this is not safe!").

**Rejected:** `User=root` with `CapabilityBoundingSet=CAP_NET_RAW`. It works but
grants root filesystem access for no benefit, since the process needs exactly
one capability.

---

## Reference material

- `docs/rfc6761.txt` — special-use domain names (`.local`, `.test`, `.invalid`)
- `docs/rfc6762.txt` — Multicast DNS (§5.4 QU bit, §6.7 legacy unicast, §10.2
  cache-flush, §11 TTL 255)
- `docs/rfc6763.txt` — DNS-Based Service Discovery
- `docs/gotchas.md` — Linux/Ubuntu deployment checklist (Avahi,
  `systemd-resolved`, firewall, privileges)
