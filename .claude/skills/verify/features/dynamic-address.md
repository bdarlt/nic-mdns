# Dynamic address re-read

The address answered changes when the interface's address changes, without a
restart. A box on DHCP gets a new lease, and the name starts resolving to the new
address; nothing is left answering with the old one.

## Sub-features

- `reread-on-query` each query re-reads the interface address, so a change is
  visible on the next query.
- `reread-no-restart` the responder process is the same one before and after the
  change.

## How to get to it (user POV)

- A host that gets its address from DHCP, on a network where the lease changes or
  the cable moves.
- The `ip=none` startup case, where the interface has no address yet and gains one
  later.

## Driving it with lab.sh

Preconditions:

- `lab.sh doctor` exits 0.
- The process id is recorded: `lab.sh doctor` prints `responder process up (pid N)`.

- **Baseline answer.** Run
  `bash .claude/skills/verify/scripts/lab.sh query home.local`. Record `"a"`.
- **Change the address.** Replace the interface address, keeping the pid:
  `podman exec nic-mdns-verify-$LAB_RUN ip addr flush dev eth0` then
  `podman exec nic-mdns-verify-$LAB_RUN ip addr add 10.72.0.5/24 dev eth0` then
  `podman exec nic-mdns-verify-$LAB_RUN ip link set eth0 up`.
- **Query again, same process.** Run
  `bash .claude/skills/verify/scripts/lab.sh query home.local`. The answer `"a"`
  is `10.72.0.5`, and `lab.sh doctor` still shows the same pid.
- **No address at all.** Remove it with
  `podman exec nic-mdns-verify-$LAB_RUN ip addr flush dev eth0` and query. No
  reply arrives, exit code `3`, and the log holds `no IPv4 address, skipping`
  for that interface. Put an address back before the next feature.
- **Proof.** Save both replies and the pid either side:
  `out=.verify/evidence/$LAB_RUN/dynamic-address && mkdir -p "$out"`,
  `bash .claude/skills/verify/scripts/lab.sh doctor > "$out/doctor-before.txt"`,
  change the address, then
  `bash .claude/skills/verify/scripts/lab.sh query home.local > "$out/reply-after.json"`
  and `bash .claude/skills/verify/scripts/lab.sh doctor > "$out/doctor-after.txt"`.

## Gotchas

- The lab runs with `-log-level=debug`. At `info` the `no IPv4 address, skipping`
  line is `Debug` and invisible, which makes a correct skip look like a silent
  hang.
- Flushing the address also removes the route for `10.x`. Replies still leave
  because the socket is pinned by index, but a wide flush can upset other
  interfaces. Touch only the interface under test.
- The responder re-reads the address per query, not per packet. A single query
  carrying several questions is answered from one read.
- `link set up` after `addr add` matters. An interface with an address but down
  is a different failure than no address.
