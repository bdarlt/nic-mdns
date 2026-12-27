# AGENTS.md

nic-mdns: small Linux-only Go mDNS responder, answers `.local` names per-NIC
(query on `eth0` answered with `eth0`'s own IPv4). `package main` in `main.go`
wires sockets and the listener loop; pure DNS reply shaping is
`internal/mdns`. RFC 6762 conformance lives in `conformance_linux_test.go` and
`listener_linux_test.go`, citing clauses from `internal/rfctest`.

## Non-negotiable

- Run `task check` before any change lands, and `task test` for anything
  touching packet handling or sockets. Fix what is red. Failures are the rules;
  there is no other rulebook.
- Code builds for Linux only (`golang.org/x/sys/unix` sockets). `undefined:
  unix.*` errors on a Windows host are platform artifacts, not bugs. Use
  `task build` (cross-build), never `go build ./...` raw.
- Tests run only in the Linux container: `task test`.

```sh
GOOS=linux GOARCH=amd64 go build ./...   # primary compile check on this repo
GOOS=linux GOARCH=amd64 go vet ./...     # vet for the real target
GOOS=linux GOARCH=amd64 golangci-lint run  # lint for the real target
GOOS=linux GOARCH=amd64 golangci-lint fmt  # gofumpt + goimports formatters
```

**`GOOS=linux` is not optional for `golangci-lint`.** Without it the run
typechecks the Windows target, where every `unix.*` symbol is undefined; the
linter then reports a typecheck error and still prints `0 issues`, which reads
as a pass. Never take a bare `golangci-lint run` as evidence.

- `.golangci.yml` uses the **golangci-lint v2** schema (`version: "2"`). Notable
  enabled linters and why they matter here:
  - `gosec` (G115 integer overflow matters for binary parsing); `G404` is
    excluded so `math/rand/v2` is allowed for jitter/backoff.
  - `gocognit` threshold `min-complexity: 25` (higher tolerance for DNS packet
    parsing / label compression loops).
  - `contextcheck`, `errorlint`, `nilnil`, `prealloc`, `revive`, `unparam`,
    `modernize`, `govet` with `enable-all` but `fieldalignment` disabled.
  - `_test.go` files are exempt from `gocognit`, `gosec`, `prealloc`.

## Testing

Tests **cannot run on Windows**. The `_test.go` files carry `//go:build linux`,
but that does not help: `main.go` itself fails to build off-Linux
(`undefined: unix.SO_BINDTODEVICE`), and `go test ./...` on Windows reports
`[build failed]`, not `no test files`. Run the suite in a Linux container:

```sh
# Full suite with the race detector. The copy is required because /work must
# be writable (go test rewrites go.mod) and the host mount is read-only.
podman run --rm -v /mnt/c/Users/patma/source/nic-mdns:/src:ro \
  docker.io/library/golang:1.27-alpine \
  sh -c 'apk add -q --no-cache gcc musl-dev; mkdir -p /work && cp -r /src/. /work/ \
         && rm -f /work/nic-mdns && cd /work && CGO_ENABLED=1 go test -race ./...'

# Compile-only check from the host (no execution possible).
GOOS=linux GOARCH=amd64 go vet ./...
```

- `podman machine start` is needed first if the VM is stopped. WSL `Ubuntu`
  has no Go toolchain installed; do not rely on it.
- `-race` requires `CGO_ENABLED=1` plus `gcc`/`musl-dev` in the container.
- The harness is standard `testing` plus `go.uber.org/goleak`
  (`goleak.VerifyTestMain` in `TestMain`, because `listenInterface` starts a
  goroutine per NIC and `-race` cannot detect a goroutine that never exits).
  There is no testify; tests build real packets with `miekg/dns` instead of
  mocking it.

### TDD rule for conformance fixes

Every fix driven by RFC 6762 follows this, without exception:

1. Write the failing test **first**, citing the clause in the case's
   `citation` field.
2. Run it and confirm it fails **for the stated reason**, not a compile error.
3. Only then change `main.go`.
4. Every cited clause must exist in `rfctest.Index`
   (`internal/rfctest/rfctest.go`); `rfctest.Require` fails the test otherwise.
   `MUST` violations fail the build; `SHOULD` deviations are documented in
   `docs/adl/` and recorded on the `bd` issue.
5. Golden files in `testdata/` are derived from the RFC or an independent
   implementation (`dig`, `avahi-resolve`), or from the pre-refactor wire
   capture, never from running the code under test in the same run.

## Architecture

- `main()` builds one `config` with `newConfig()` and spawns one
  `listenInterface` goroutine per entry in `config.interfaces`, then blocks on
  a `sync.WaitGroup`. Config is a value, not package vars (ADR-019); `logLevel`
  stays a package var because `*slog.LevelVar` is shared with the flag parser.
- `internal/mdns` is pure reply shaping: `Config` owns `Hosts`, `TTL`, and
  `LegacyTTL`; `Match` selects questions and the `BuildResponse` method builds
  the multicast or legacy shape. No sockets, no globals, no logging. The
  `linux` build tag matches the rest of the repo (ADR-020).
- `listenInterface` wraps `listener.run` with `openMcastSocket` and
  `getInterfaceIPv4`; `listener.handle` (behind free `handleDatagram`) answers
  one datagram. `openMcastSocket` sets `SO_REUSEPORT` + `SO_BINDTODEVICE` (needs
  root / `CAP_NET_RAW`), joins group `224.0.0.251:5353` via `IPMreqn` (falls
  back to `IPMreq`), re-resolves the NIC IPv4 per query so DHCP changes need no
  restart, and answers `A` with an authoritative record and `AAAA` with an
  `NSEC` negative answer (RFC 6762 §6.1, synthesized: `TypeBitMap` =
  `{dns.TypeA}`, no `NSEC` bit set). `ANY` returns both (§6.5). Other types
  intentionally unimplemented.

## Conventions

- Doc comments use Go doc links (`[mcastAddr]`); logging is the standard `log/slog`
  package with a `[ifname]` prefix; errors wrap with
  `fmt.Errorf("...: %w", err)`. Formatting: `task fmt`.
- Deployment and ops gotchas: `docs/gotchas.md`.

## Issue tracking

This project uses **bd (beads)** for all task tracking; run `bd prime` for the
session-close protocol. GitHub issues are the external backlog and are read
with `gh` (`gh issue list`, `gh issue view N`); `gh` is authenticated on this
host. Do not ask for an issue to be pasted into a file, and do not copy an
issue body into the repo; read it from the tracker.

| Rule | Enforced by |
|---|---|
| Issue lives in the tracker, never a local copy | this section |
| Read an issue with `gh issue view N` | `gh` auth on the host; no check |

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:7510c1e2 -->
<!-- (keep the generated beads block exactly as it is today) -->
<!-- END BEADS INTEGRATION -->
<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:7510c1e2 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md for details and anti-patterns.

## Session Completion

**When ending a work session**, you MUST complete ALL steps below. Work is NOT complete until `git push` succeeds.

**MANDATORY WORKFLOW:**

1. **File issues for remaining work** - Create issues for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **PUSH TO REMOTE** - This is MANDATORY:
   ```bash
   git pull --rebase
   git push
   git status  # MUST show "up to date with origin"
   ```
5. **Clean up** - Clear stashes, prune remote branches
6. **Verify** - All changes committed AND pushed
7. **Hand off** - Provide context for next session

**CRITICAL RULES:**
- Work is NOT complete until `git push` succeeds
- NEVER stop before pushing - that leaves work stranded locally
- NEVER say "ready to push when you are" - YOU must push
- If push fails, resolve and retry until it succeeds
<!-- END BEADS INTEGRATION -->
