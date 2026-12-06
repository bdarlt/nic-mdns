# ADR-001: Three socket options are required for per-NIC correctness

- Status: Accepted (Adopted — all three options implemented)
- Date: 2026-12-06

## Context and Problem Statement

The whole point of this project is per-NIC answers: a query arriving on `eth0`
is answered from `eth0`'s IPv4, and likewise for `wlan0`. On Linux, binding
`0.0.0.0:5353` and joining the group on `eth0` still delivers packets that
arrived on `eth1` to the same socket. Which socket options isolate a NIC at the
kernel level?

## Decision Drivers

- A query must be answered with the address of the NIC it arrived on.
- Must coexist with `avahi-daemon` (other sockets already bound on `:5353`).
- Must filter ingress **and** control the egress source address.
- Must work before an interface has an IPv4 address (e.g. `wlan0` during AP
  bring-up on boot).

## Considered Options

1. Three socket options: `SO_REUSEADDR`+`SO_REUSEPORT`, `SO_BINDTODEVICE`,
   `IP_MULTICAST_IF`.
2. `SO_BINDTODEVICE` alone.
3. Userspace filtering with `ipv4.PacketConn` + `FlagInterface` (`IP_PKTINFO`).

## Decision Outcome

Chosen option: **1**, because it is the only option that isolates both ingress
and egress at the kernel level while coexisting with Avahi. Open a separate
socket bound to `224.0.0.251:5353` for each interface in `ifaces`, and apply
**all three**:

| Option | Level | Controls | Without it |
|---|---|---|---|
| `SO_REUSEADDR` + `SO_REUSEPORT` | `SOL_SOCKET` | Multiple sockets may bind `:5353` | `EADDRINUSE`, and no coexistence with Avahi |
| `SO_BINDTODEVICE` | `SOL_SOCKET` | Which packets **arrive** on the socket | Every socket sees every NIC's multicast |
| `IP_MULTICAST_IF` | `IPPROTO_IP` | Which NIC the **source address is chosen from** on egress | Reply source comes from the routing table, not the receiving NIC |

**`SO_BINDTODEVICE` alone is not sufficient.** It filters inbound packets but
says nothing about outbound source selection. The kernel chooses the source
address for a multicast send from the routing table. On a box with both NICs up
and a default route via `eth0`, a query that arrived on `wlan0` can be answered
from `eth0`'s address — a cross-VLAN leak, where a wireless client receives a
reply carrying a LAN address it cannot reach.

**What is sufficient:** `SO_BINDTODEVICE` for ingress + `IP_MULTICAST_IF` for
egress, on the same socket. Use the `ip_mreqn` form (`IPMreqn` with `Ifindex`)
rather than the address form, so the option works before the interface has an
IPv4 address — which is the normal state for `wlan0` during AP bring-up on boot.
The code already uses `IPMreqn` for `IP_ADD_MEMBERSHIP`, so this is consistent.

**Also required for RFC 6762 compliance:** `IP_MULTICAST_TTL` = 255 (ADR-005).

### Consequences

- Good, because per-NIC correctness is a kernel guarantee, not application
  logic.
- Good, because it coexists with Avahi via `SO_REUSE*`.
- Bad, because `SO_BINDTODEVICE` requires `CAP_NET_RAW`, so the service must run
  as root or with that capability (see ADR-013).

### Confirmation

Manual: verify via `docs/gotchas.md` §7. Local resolver tests (`getent`,
`avahi-resolve`) cannot distinguish the NICs, because the kernel delivers every
reply the host can reach and the resolver keeps the first. Per-NIC behavior is
provable only from a client physically on that segment.

## Pros and Cons of the Options

### Three socket options

- Good, because ingress and egress are both pinned to the NIC.
- Good, because no new direct dependency.
- Bad, because it needs elevated privileges (`CAP_NET_RAW`).

### `SO_BINDTODEVICE` alone

- Good, because it is one option and filters ingress.
- Bad, because egress source selection is left to the routing table — the
  cross-VLAN leak above.

### `ipv4.PacketConn` + `FlagInterface`

- Good, because it is unprivileged.
- Bad, because it adds `golang.org/x/net/ipv4` as a direct dependency.
- Bad, because it moves cross-NIC leakage from a kernel guarantee to
  application logic.

## More Information

**Interaction to watch:** two sockets on the same port with `SO_REUSEPORT` are
subject to kernel delivery hashing, which can include the packet's source
address. A query arriving on `eth0` could in principle be delivered to the
`wlan0` socket. `SO_BINDTODEVICE` should prevent this, but verify with the
`iface=` field in debug logs rather than assuming: a LAN client's query logged
under `iface=wlan0` means the pinning is not holding.

**Y-statement:** In the context of per-NIC mDNS answers, facing cross-NIC packet
delivery via `0.0.0.0:5353`, we decided for three socket options
(`SO_REUSE*`, `SO_BINDTODEVICE`, `IP_MULTICAST_IF`) and neglected
`SO_BINDTODEVICE` alone or userspace `IP_PKTINFO` filtering, to achieve
kernel-level ingress and egress isolation, accepting a `CAP_NET_RAW`
requirement, because the kernel picks the egress source from the routing table
unless `IP_MULTICAST_IF` forces the receiving NIC.
