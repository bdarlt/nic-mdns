# ADR-002: Reply unicast to the querier, multicast only for port-5353 peers

- Status: Accepted (Adopted)
- Date: 2026-12-06

## Status

Accepted

## Context

RFC 6762 §6.7. Normal clients (Avahi, macOS, Windows, phones) query from an
ephemeral port and expect a unicast reply there. The original code replied to
the multicast group unconditionally, which real clients ignore, causing
universal timeouts.

## Decision

Capture the sender address from `ReadFromUDP` and choose the reply destination:

- source port != 5353, or the QU bit is set → unicast to the sender
- otherwise → multicast to `224.0.0.251:5353`

Rejected: also multicasting every reply "as well as" the unicast. That would
work but doubles traffic on a network segment and makes the responder look like
it is participating in a name conflict.

## Consequences

Positive: real clients receive replies where they listen. Negative: none
material. Verified by `getent hosts home.local` resolving correctly on both
NICs. Note that `avahi-resolve`, `getent`, and `libnss-mdns` all query from port
5353, so they only exercise the multicast branch. The unicast-to-ephemeral-port
branch is only proven by a real client on the AP (a phone opening
`http://home.local`).

Do not verify with `dig @224.0.0.251` — it is not a valid mDNS test. See
`docs/gotchas.md` §7 for the two reasons it silently times out.
