# Per-Interface mDNS Responder Checklist (Linux / Ubuntu Noble & 26.04)

## 1. Go 1.27 Installation (`/usr/local/go`)

- Remove any `apt` Go packages (`golang-go`, `golang-1.23`) to avoid PATH conflicts.
- Extract official Go tarball to `/usr/local/go` and export `/usr/local/go/bin` in `/etc/profile.d/go.sh`.
- Survives `do-release-upgrade` to Ubuntu 26.04 untouched.

## 2. Socket Options (`SO_REUSEADDR` + `SO_REUSEPORT`)

- Opening one UDP `:5353` socket per interface requires both `unix.SO_REUSEADDR` and `unix.SO_REUSEPORT` via `net.ListenConfig.Control`.
- Prevents `EADDRINUSE` between your own per-interface sockets and allows coexistence with `avahi-daemon` (provided Avahi isn't claiming the exact same `.local` hostname).

## 3. Inbound Packet Isolation (`IP_PKTINFO` / `IPV6_RECVPKTINFO`)

- **Gotcha:** On Linux, binding `0.0.0.0:5353` (or `[::]:5353`) and joining multicast on `eth0` still delivers multicast packets arriving on `eth1` to that socket.
- **Fix:** Enable interface control messages (`p.SetControlMessage(ipv4.FlagInterface, true)` / `ipv6.FlagInterface`) and drop any packet where `cm.IfIndex != targetIface.Index` before answering.
- _(Alternative)_ `SO_BINDTODEVICE` isolates sockets at the kernel level, but requires `CAP_NET_RAW` / root; `FlagInterface` filtering works unprivileged.

## 4. Outbound Multicast Routing

- Always call `p.SetMulticastInterface(targetIface)` on each `ipv4.PacketConn` / `ipv6.PacketConn`.
- Ensures responses and unsolicited announcements leave through the exact interface matching the `A` / `AAAA` record IP in the DNS payload (prevents cross-VLAN IP leaks).
- Set `SetMulticastTTL(255)` (IPv4) / `SetMulticastHopLimit(255)` (IPv6) per RFC 6762 §11.

## 5. Interface Filtering & Dynamic IP Updates

- Filter out `net.FlagLoopback`, `net.FlagPointToPoint`, down interfaces (`!FlagUp`), and virtual interfaces (`docker*`, `veth*`, `br-*`, `virbr*`).
- Do not rely solely on a one-time `net.Interfaces()` scan at startup—DHCP renewals or slow NIC bring-up on boot will leave stale IPs. Subscribe to Netlink address/link events (`vishvananda/netlink`) or periodically reconcile active interface IPs.

## 6. Ubuntu System & Firewall Checks

- **`systemd-resolved`:** Ensure `/etc/systemd/resolved.conf` does **not** set `MulticastDNS=yes` (default `resolve` is fine; `yes` makes `systemd-resolved` act as a competing responder).
- **`avahi-daemon`:** Either disable it (`systemctl disable --now avahi-daemon.socket avahi-daemon.service`) or ensure your responder uses a distinct hostname/service instance that Avahi does not own.
- **Firewall:** Allow UDP `5353` (`ufw allow 5353/udp`) and ensure multicast (`224.0.0.251` / `ff02::fb`) isn't dropped by `nftables`/`iptables` rules.

## 7. Testing an mDNS Responder

`dig` is **not** a valid test for an mDNS responder. Two independent reasons:

1. **`dig` rejects replies from an unexpected source.** It sends to `224.0.0.251` and
   discards any reply whose source address differs — which is every correct mDNS
   unicast reply, since those come from the NIC's real IP. The result is a silent
   timeout with no indication why.
2. **Locally generated multicast does not reliably reach a `SO_BINDTODEVICE`
   socket.** When the responder runs on the same host as the client, the kernel's
   loopback of the outbound packet may not be delivered to a socket pinned to a
   specific device. The query never appears in the responder's log at all.

`dig` also adds EDNS0 with a DNS Cookie, which mDNS does not use (RFC 6762 §18.6
says not to). Symptom in the responder's debug log: **no `query received` line**,
even though `dig` reports it sent the packet.

### What to use instead

| Test | Command | What it proves |
|---|---|---|
| **Best: real resolver path** | `getent hosts home.local` | The path browsers and every app use. Requires `libnss-mdns` and `hosts: ... mdns4_minimal ...` in `/etc/nsswitch.conf`. |
| Avahi lookup | `avahi-resolve -n home.local` | Packet-level correctness. Sends from port 5353, so it exercises the multicast-reply branch. |
| Service browse | `avahi-browse -art` | Only finds PTR/SRV/TXT services. An A-record-only responder correctly shows nothing here. |
| Real client | Phone on the AP → `http://home.local` | The actual acceptance test, and the only one that exercises the unicast-to-ephemeral-port path. |

### Testing the unicast path specifically

`avahi-resolve`, `getent`, and `libnss-mdns` all query from **port 5353**, so they
only ever hit the multicast-reply branch. To exercise the unicast-to-ephemeral-port
branch (RFC 6762 §6.7), you need a client that queries from a random high port:

- A phone or laptop on the AP
- macOS: `dns-sd -G v4 home.local`
- Any browser opening `http://home.local`

Verify by looking for `level=DEBUG msg="unicast reply"` in the responder log.

### Reading the debug log

Run with `-log-level=debug`. A correct exchange looks like:

```
level=DEBUG msg="query received"  iface=wlan0 from=192.168.65.1:5353 name=home.local. type=A class=1
level=DEBUG msg="multicast reply" iface=wlan0 to=224.0.0.251:5353 answer=192.168.65.1 answers=1
level=DEBUG msg="query received"  iface=wlan0 from=192.168.65.1:5353 name=home.local. type=AAAA class=1
level=DEBUG msg="multicast reply" iface=wlan0 to=224.0.0.251:5353 answer=192.168.65.1 answers=1
```

The `answer=` field is the IPv4 address regardless of question type, so an
AAAA exchange still logs it. What tells the two replies apart is the `type=` on
the `query received` line before it.

Note that `avahi-resolve` sends **both A and AAAA** queries. The responder
answers both: the A with the interface address, and the AAAA with an `NSEC`
record asserting that no IPv6 address exists for the name (RFC 6762 §6.1). Two
replies are therefore expected, and `answers=1` on each is a pass.

Answering the AAAA matters. An Android 12 resolver sends A and AAAA at the same
time and waits for both before it hands addresses to the browser's Happy
Eyeballs stack. A responder that stays silent on the AAAA makes it block until
the IPv6 query times out, and Firefox's first navigation to the `.local` name
fails. The `NSEC` negative answer keeps that empty bitmap in a synthesized
record: its `TypeBitMap` is `{A}` only, because §6.1 also says such a record
MUST NOT have the `NSEC` bit set.

A `name not configured` line means the query reached the responder but the name is
not in `mdns.Config.Hosts` — check that the key is lowercase and ends with a trailing dot,
which `TestVhostsMatch` enforces.

