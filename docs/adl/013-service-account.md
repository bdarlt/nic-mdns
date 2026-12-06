# ADR-013: Dedicated unprivileged service account, not `nobody`

- Status: Accepted (Adopted — `deploy/nic-mdns.service`)
- Date: 2026-12-06

## Status

Accepted (implemented in `deploy/nic-mdns.service`)

## Context

`SO_BINDTODEVICE` requires `CAP_NET_RAW` (ADR-001). The service must hold that
capability but otherwise run unprivileged. Which account?

## Decision

Run under a dedicated `nic-mdns` system account, retaining only `CAP_NET_RAW`
via `AmbientCapabilities`. `AmbientCapabilities` keeps the capability across
`execve`, so the process can drop to an unprivileged user and still call
`SO_BINDTODEVICE`.

Rejected: `User=nobody`. uid 65534 is shared by every unprivileged service on
the box, so any of them could signal or interfere with the responder. systemd
flags it explicitly ("special user nobody configured, this is not safe!").

Rejected: `User=root` with `CapabilityBoundingSet=CAP_NET_RAW`. It works but
grants root filesystem access for no benefit, since the process needs exactly
one capability.

## Consequences

Positive: least privilege, no shared-uid interference. Negative: a one-time
account creation step during deploy.
