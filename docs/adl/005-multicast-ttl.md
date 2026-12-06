# ADR-005: Multicast TTL 255

- Status: Accepted (Adopted)
- Date: 2026-12-06

**Y-statement:** In the context of sending mDNS replies, facing RFC 6762 §11
requiring TTL 255 on all mDNS packets, we decided for setting `IP_MULTICAST_TTL`
to 255 on each socket at the `IPPROTO_IP` level, and neglected the default TTL,
to achieve compliance with clients that validate the TTL, accepting nothing but
one setsockopt per socket, because clients that validate TTL drop answers
arriving with a lower value.

**Note:** The option level is `IPPROTO_IP`, not `SOL_SOCKET` (all three
preceding `setsockopt` calls use `SOL_SOCKET`). Using the wrong level returns
`ENOPROTOOPT` and the socket never opens.
