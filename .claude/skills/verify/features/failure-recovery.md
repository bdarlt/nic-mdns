# Failure and recovery

When an interface cannot be opened or a socket read fails, the responder says so,
waits, and tries again. A missing interface at boot therefore recovers on its own
once the interface appears.

## Sub-features

- `setup-retry` a socket that cannot be set up logs `socket setup failed` with
  `retry_in=5s` and is retried.
- `recovery` when the interface appears, the responder reaches `listening`
  without a restart.
- `privilege-error` a missing capability surfaces as a setup failure, not a
  silent hang.

## How to get to it (user POV)

- A box where `wlan0` comes up after the service, or where the service account
  lost `CAP_NET_RAW`. `journalctl -u nic-mdns -f` is the entry point.

## Driving it with lab.sh

Preconditions:

- A fresh container for this feature, because it starts from a failure:
  `LAB_RUN=$LAB_RUN bash .claude/skills/verify/scripts/lab.sh teardown`, then
  `build`, then create the container without launching:
  `podman run -d --name nic-mdns-verify-$LAB_RUN --cap-add NET_RAW --mount ...`.
  Prefer to let `launch` create it after the interface work below.
- `config.interfaces` in `newConfig()` names an interface that does not exist yet.

- **Setup failure is logged and retried.** Start the responder while `eth0` is
  absent. The log holds `socket setup failed` for it with `retry_in=5s`, more than
  once, and the process is alive.
- **Recovery once the interface appears.** Create it:
  `podman exec nic-mdns-verify-$LAB_RUN ip link add eth0 type dummy`,
  `ip addr add 10.70.0.5/24 dev eth0`, `ip link set eth0 up`. Within 5 seconds the
  log gains `msg=listening iface=eth0` and `lab.sh query home.local` answers.
- **No capability means a logged failure.** Start a second container without
  `--cap-add NET_RAW` and launch there. The log holds `socket setup failed` with
  `operation not permitted`, and `lab.sh doctor` exits non-zero.
- **Proof.** Save the failing slice and the recovery line:
  `out=.verify/evidence/$LAB_RUN/failure-recovery && mkdir -p "$out"`,
  `bash .claude/skills/verify/scripts/lab.sh logs > "$out/responder.log"` after the
  interface is created.

## Gotchas

- `launch` creates `eth0` for you, so a failure run needs the interface created
  after the responder starts, or `launch` must be given a name it does not
  create. Use `LAB_IFACE=eth9 lab.sh launch eth9` for the ready-wait to fail, then
  create `eth9` and watch the retry succeed.
- The `wlan0` warning in every normal run is this same path. Do not count it as a
  recovery proof.
- The retry interval is 5 seconds for setup and 2 seconds after a read error.
  A check that waits 1 second proves nothing.
- The container without `CAP_NET_RAW` cannot serve any interface at all, so it
  produces no `listening` line and no replies. Both facts matter.
