# ADR-009: Re-read the interface IPv4 on every query

- Status: Accepted (Adopted — pre-existing, reaffirmed)
- Date: 2026-12-06

**Y-statement:** In the context of answering queries on DHCP-backed `eth0`,
facing address renewal invalidating a cached value without signal, we decided
for calling `getInterfaceIPv4(ifname)` per query and neglected caching at
startup, to achieve always-current answers across lease changes, accepting one
`net.InterfaceByName` + `Addrs()` syscall pair per query, because a cached value
goes stale on renewal with no signal beyond a wrong answer.

**Trade-off accepted:** One `net.InterfaceByName` + `Addrs()` syscall pair per
received query. Measured in microseconds, against a query rate in the tens per
second on a home network. Not worth a netlink subscription.
