---
name: verify
description: Drive nic-mdns, the per-interface mDNS responder, end to end on Linux and prove what it answers. Use whenever a change to main.go, the socket options, question matching, or the response shapes needs proof beyond the unit tests, and before any claim that the responder works.
---

# Verify nic-mdns

nic-mdns answers IPv4 mDNS queries on every interface listed in `config.interfaces`,
replying with the querier's own NIC address. It builds only for Linux and its
socket options need `CAP_NET_RAW`, so it cannot be launched on this Windows
checkout. Every step below runs inside a disposable Linux container through
managed by `.claude/skills/verify/scripts/lab.sh`.

The proof is what comes back on the wire and what the responder logs, not that
the build exited zero.

## State, evidence, and isolation

| What | Where |
|---|---|
| Helper scripts | `.claude/skills/verify/scripts/lab.sh`, `.claude/skills/verify/scripts/mdnsq/` |
| Run state, dies with teardown | `/tmp/nic-mdns-verify/$LAB_RUN` on the host, mounted at `/lab` |
| Responder log | `/lab/responder.log` inside the container, `lab.sh logs` from the host |
| Container | `nic-mdns-verify-$LAB_RUN`, host networking as podman gives it by default |
| Evidence, survives teardown | `.verify/evidence/$LAB_RUN/` in the repo, gitignored |

`LAB_RUN` defaults to `smoke-1`. Two runs side by side need two `LAB_RUN`
values; they share port 5353 and only one socket per interface can own multicast
delivery, so do not drive two runs at once expecting both to answer.

Never kill a process by name. Teardown removes the container named after the
run, which takes every process in it with it.

## Launch

Run from the repo root, in Bash (Git Bash on Windows is fine; the script turns
off path mangling itself).

```sh
bash .claude/skills/verify/scripts/lab.sh build    # compile nic-mdns and mdnsq into /lab/bin
bash .claude/skills/verify/scripts/lab.sh launch   # eth0, dummy NIC, fixed 10.70.0.5/24
```

Ready means the log holds `msg=listening` for the interface under test, which is
what `launch` waits for before it returns. `launch` is idempotent: if the
responder from this run is still alive it says so and returns.

What launch does that the target host will not: it creates `eth0` as a dummy
device with a fixed address `10.70.0.5/24`. Names in `config.interfaces` that the container
does not create, `wlan0` today, fail socket setup and log
`msg="socket setup failed" iface=wlan0`. That is expected here and is not a
failure of the interface under test.

## Doctor

```sh
bash .claude/skills/verify/scripts/lab.sh doctor; echo "exit $?"
```

Exit 0 means the instance is worth driving. It checks the responder is alive and
not a zombie, the interface has an IPv4 address, a `listening` line exists for
it, and no socket setup failure names it. Read the output, do not only read the
exit code. `socket setup errors: only on NICs this container has` is the normal
state; `on eth0, the interface under test` is a real failure.

## Drive

`lab.sh query` sends one query from an ephemeral port, which is the legacy
unicast path, and prints the reply as JSON.

```sh
bash .claude/skills/verify/scripts/lab.sh query NAME [A|ANY] [qu]
```

Fields worth asserting on: `id` (echoed from the query), `authoritative`,
`truncated` and `recursion_available` (both false), `answers[].ttl`,
`answers[].cache_flush`, `answers[].class`, `answers[].a`, and `question`
(present only for a legacy unicast reply).

Exit codes: `0` reply printed, `3` no reply within the timeout, `2` usage or
socket error.

To exercise the multicast-reply branch you need a sender on port 5353, which
`mdnsq` deliberately is not. Use `avahi-resolve -n NAME` inside the container
when the image has it, and expect the multicast shape: ID 0, empty question
section, cache-flush bit set, TTL from `ttl`. `dig` is ruled out by
`docs/gotchas.md` section 7 and will mislead you.

## Evidence

Write every artefact under `.verify/evidence/$LAB_RUN/`, one file per claim,
named after the feature and the check.

```sh
out=.verify/evidence/${LAB_RUN:-smoke-1}/answer-home
mkdir -p "$out"
bash .claude/skills/verify/scripts/lab.sh query home.local > "$out/reply.json"
bash .claude/skills/verify/scripts/lab.sh doctor    > "$out/doctor.txt" 2>&1
bash .claude/skills/verify/scripts/lab.sh logs      > "$out/responder.log"
git rev-parse --short HEAD                          > "$out/head.txt"
```

Proof standards:

- Prove the user path. A query in, a reply out. Not a unit-test-only hook and
  not a call into `buildResponse`.
- Capture both sides. `reply.json` is what the querier saw; the responder log
  holds the `query received` and `unicast reply` lines for that query, matched by
  source port and answer address.
- Verify side effects too. For the per-NIC behaviour, `answers[].a` must equal
  the container address of the interface the query arrived on, not another NIC's.
- A silent timeout is a result. Record it with the exit code, do not retry until
  it passes.

## Cleanup

```sh
bash .claude/skills/verify/scripts/lab.sh teardown
```

This removes the container and `/tmp/nic-mdns-verify/$LAB_RUN`, and prints where
the evidence lives. Cleanup never touches `.verify/evidence`. After cleanup,
confirm the evidence files still exist. A cleanup that eats the proof has failed
its own job.

Run teardown after every failed attempt too, so a broken run does not leave a
container owning port 5353.

## Helpers

- `lab.sh` actions: `build`, `launch [iface]`, `doctor`, `query NAME [TYPE] [QU]`,
  `logs`, `teardown`. Its own header lists the environment variables.
- `mdnsq` is a standard-library-only Go program at
  `.claude/skills/verify/scripts/mdnsq/`. `lab.sh build` compiles it and runs its
  unit tests, which pin the query bytes and the reply decoding to the RFC 6762
  response shapes. `go test ./.claude/skills/verify/scripts/mdnsq/` runs them on
  the host.

## Feature map

Read [`features/README.md`](./features/README.md) before driving. Each feature
file names every user entry point and the observable end state that proves it.
