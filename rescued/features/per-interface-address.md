# Per-interface address

The reason this project exists. A query that arrives on one NIC is answered with
that NIC's own address, never another NIC's, so a name resolves to the address of
the network the asker can actually reach.

## Sub-features

- `nic-own-address` the answer address equals the IPv4 address of the interface
  the query arrived on.
- `nic-reply-from-same-interface` the reply leaves from the interface under test,
  not from whichever NIC the routing table prefers.

## How to get to it (user POV)

- The same entry points as [answer-local-name](./answer-local-name.md), on a host
  with more than one NIC.
- A home router or NAS with both a wired and a wireless segment, resolving the
  same name from each side.

## Driving it with lab.sh

Preconditions:

- `lab.sh doctor` exits 0 for the first interface.
- Two interfaces exist in the container. Create the second one for this run:
  `podman exec $CONTAINER ip link add eth1 type dummy`,
  `podman exec $CONTAINER ip addr add 10.71.0.5/24 dev eth1`,
  `podman exec $CONTAINER ip link set eth1 up` where `$CONTAINER` is
  `nic-mdns-verify-$LAB_RUN`.
- `config.interfaces` in `newConfig()` lists both interfaces, so the responder
  opened a socket for each. If it lists only `eth0`, this feature reports a
  failure: the code, not the recipe, decides which NICs are served.

- **Query on the first interface.** Run
  `bash .claude/skills/verify/scripts/lab.sh query home.local`. The answer `"a"`
  is `10.70.0.5`.
- **Query on the second interface.** Run
  `LAB_IFACE=eth1 bash .claude/skills/verify/scripts/lab.sh launch eth1` and then
  `LAB_IFACE=eth1 bash .claude/skills/verify/scripts/lab.sh query home.local`.
  The answer `"a"` is `10.71.0.5`. A reply carrying `10.70.0.5` here is the
  cross-interface leak this feature exists to catch.
- **Check the log names the right interface.** Run
  `bash .claude/skills/verify/scripts/lab.sh logs`. The `unicast reply` line with
  `iface=eth1` carries `answer=10.71.0.5`.
- **Proof.** Save both replies:
  `out=.verify/evidence/$LAB_RUN/per-interface && mkdir -p "$out"`, then
  `LAB_IFACE=eth0 bash .claude/skills/verify/scripts/lab.sh query home.local > "$out/eth0.json"`
  and
  `LAB_IFACE=eth1 bash .claude/skills/verify/scripts/lab.sh query home.local > "$out/eth1.json"`.

## Gotchas

- `config.interfaces` decides everything. With the shipped
  `[]string{"eth0", "wlan0"}` the second interface must be named `wlan0` in the
  container, or this feature fails for a configuration reason and the reason
  belongs here.
- The container's own `eth0` already has an address from podman. `launch`
  replaces it only when the interface has none, so read the actual address with
  `lab.sh doctor` rather than assuming `10.70.0.5`.
- `SO_BINDTODEVICE` needs the container started with `--cap-add NET_RAW`. Without
  it the socket setup fails outright, which looks like a code bug.
- A query sent from inside the same container may not be delivered to a socket
  pinned to the interface. The lab sends to the multicast group from the
  wildcard address, which is what works; do not switch to binding the sender to
  the interface.
