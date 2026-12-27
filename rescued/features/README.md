# nic-mdns verification map

This directory is the maintained source for proving nic-mdns behaviour. Read this
index, then use the matching feature file as the recipe. Every step runs through
`.claude/skills/verify/scripts/lab.sh`, described in `../SKILL.md`.

## Baseline preconditions

- A Linux container from `docker.io/library/golang:1.27-alpine`, started with
  `--cap-add NET_RAW`, because `SO_BINDTODEVICE` needs it.
- The interface under test exists in the container with an IPv4 address. `launch`
  creates `eth0` as a dummy device at `10.70.0.5/24`.
- `config.interfaces` in `newConfig()` names `wlan0`, which the container does not
  create. Its `socket setup failed` warning is expected and never counts as a
  failure of the interface under test.
- `bash .claude/skills/verify/scripts/lab.sh doctor` exits 0.
- Never drive a responder this run did not launch.

## Driving conventions

- Run every command from the repo root in Bash. The script disables Git Bash path
  mangling itself.
- Treat every command as literal. Keep the quoted names unchanged.
- Send queries with `lab.sh query`. It uses an ephemeral source port, which is
  the legacy unicast path in RFC 6762 section 6.7.
- Read the JSON, not the exit code alone. Exit 0 means a reply arrived; the
  claim is in the fields.
- One `LAB_RUN` per concurrent run. Two runs contend for port 5353.

## Proof and skip reporting

- A proof is the reply JSON plus the responder log lines for that same query,
  matched by source port and answer address.
- Record the interface, the feature ID, the command, and `git rev-parse HEAD`
  with every artefact. Artefacts go in `.verify/evidence/$LAB_RUN/`.
- A timeout is a result. Record exit code 3 and the name queried.
- Do not report a branch as proven through the other branch. The multicast reply
  shape needs a port 5353 sender and is not proven by a legacy query.

## Feature entry contract

Each feature file starts with an H1 title and one paragraph of user-visible
behaviour, then uses exactly these four H2s in this order: `Sub-features`,
`How to get to it (user POV)`, `Driving it with lab.sh`, and `Gotchas`.

## Features

- [Answer the local name](./answer-local-name.md) covers a legacy A query for a
  published hostname and the address it returns.
- [Per-interface address](./per-interface-address.md) covers the promise that a
  query on one NIC is answered with that NIC's address.
- [Dynamic address re-read](./dynamic-address.md) covers answering with the
  current address after it changes, with no restart.
- [Unanswered queries](./unanswered-queries.md) covers non-A types, unconfigured
  names, and packets the responder must ignore.
- [Failure and recovery](./failure-recovery.md) covers the socket setup retry
  loop and the log lines that expose it.
