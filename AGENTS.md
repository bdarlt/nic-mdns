# AGENTS.md

Guidance for agents working in `nic-mdns`, a small Linux-only Go mDNS responder.
It answers `.local` hostname queries on a **per-NIC basis**: a query arriving on
`eth0` is answered with `eth0`'s own IPv4 address, and likewise for `wlan0`.

## Critical gotchas (read first)

- **The code only builds for Linux.** `main.go` uses `golang.org/x/sys/unix` APIs
  (`SetsockoptInt`, `SO_REUSEPORT`, `SO_BINDTODEVICE`, `IPMreq`, `IPMreqn`) that
  do **not** exist on the `windows` target. `go build ./...` on a Windows host
  fails with `undefined: unix.SetsockoptInt`. Always validate with an explicit
  Linux cross-build:
  ```sh
  GOOS=linux GOARCH=amd64 go build ./...   # this is the "it compiles" check here
  ```
  gopls/IDE diagnostics will also show these "undefined" errors on Windows; they
  are a platform artifact, not a real bug. **This also means the test suite
  cannot run on Windows** — see the Testing section for the container command.
- **`main.go` carries no build tag**, so it is always compiled. Because of the
  `unix` dependency above, this effectively makes the whole module Linux-only.
  If you split platform-specific code, keep in mind there is currently no
  `_linux.go` / `_windows.go` separation.
- **`gemini-main.nogo` is not compiled** (the `.nogo` suffix keeps `go build`
  from touching it). It is an alternate/experimental responder draft and
  currently has imports that are not modules (e.g. `"https://github.com"`) and
  imports `golang.org/x/net/ipv4`, which is only an indirect dependency. If you
  rename it to a `.go` file it will break the build; it needs cleanup first.
- **The `nic-mdns` file at repo root** is a build artifact (a binary produced
  by a build), not source. The `.gitignore` ignores `*.exe` etc. but not this
  extension-less binary name.
- **Run as root / with `CAP_NET_RAW`.** `SO_BINDTODEVICE` requires elevated
  privileges; without them socket setup fails and `listenInterface` retries in a
  loop (`5s` on setup failure, `2s` after a read error before reopening).

## Build / vet / lint commands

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
4. Cite every clause you enforce in `citationIndex`
   (`conformance_linux_test.go`). `TestHarness` fails the build if a clause
   lacks a `§` section reference or a `MUST`/`SHOULD`/`MAY` keyword, or if a
   test table cites a clause missing from the index.
5. `MUST` violations fail the build. `SHOULD` deviations are documented in
   `docs/adl/` and recorded on the `bd` issue instead.

Golden files in `testdata/` must be **derived from the RFC or an independent
implementation** (`dig`, `avahi-resolve`), never generated by running the code
under test, or they silently accept whatever the code emits.

## Architecture and control flow

Single `package main`, driven from `main.go`:

1. `main()` (`main.go`) resolves `224.0.0.251:5353` and spawns one
   `listenInterface` goroutine per entry in the `ifaces` slice, then blocks on a
   `sync.WaitGroup` forever.
2. `listenInterface` (`main.go`) owns the per-NIC lifecycle loop:
   - `openMcastSocket(ifname)` creates a UDP socket with `SO_REUSEADDR` +
     `SO_REUSEPORT` (so it can coexist with `avahi-daemon`), pins it to the NIC
     with `SO_BINDTODEVICE`, and joins the mDNS group with `IP_ADD_MEMBERSHIP`
     (prefers `IPMreqn`/ifindex, falls back to `IPMreq`).
   - Reads packets, `dns.Msg.Unpack`s them, skips `msg.Response` packets (only
     queries get answered), and re-resolves the NIC's IPv4 **per query** via
     `getInterfaceIPv4` so DHCP changes take effect without restart.
   - Builds an authoritative reply for matching names (`A` for an IPv4 query,
     `NSEC` for an `AAAA` query), `Pack`s, and writes it back to the sender `dst`.
   - On read error: closes the socket, sleeps `2s`, breaks to reopen. On setup
     error: logs and sleeps `5s` before retrying.
3. `getInterfaceIPv4(name)` returns the first IPv4 (via `ip.To4()`); errors if
   the interface has no IPv4.

## Configuration lives in package-level vars

There is **no CLI flag / env / config-file parsing**. To change behavior, edit
`main.go` directly:

- `ifaces = []string{"eth0", "wlan0"}` — which NICs to serve.
- `vhosts` — a `map[string]struct{}` of **lowercase, fully-qualified** names
  **including the trailing dot** (`"home.local."`). Matching is done with
  `strings.ToLower(q.Name)`, so keys must be lowercase and end in `.`.
- `ttl = 120` — TTL on returned `A` records, and on the `NSEC` negative answer
  that stands in for a nonexistent `AAAA` record.
- `mcastAddr` / `mcastIP` — the mDNS group `224.0.0.251:5353`.

`A`, `AAAA`, and `ANY` query types are answered. The host is authoritative for
IPv4 only, so an `AAAA` query is answered with an `NSEC` record asserting that
no IPv6 address exists (RFC 6762 §6.1) rather than with silence; a `TypeBitMap`
of `{dns.TypeA}` keeps it a synthesized record, because §6.1 also says such a
record MUST NOT have the `NSEC` bit set. `ANY` returns both records (§6.5).
Other record types (`PTR`, `SRV`) are intentionally not implemented.

## Conventions

- Doc comments reference identifiers with Go doc links (`[mcastAddr]`,
  `[unix.SO_REUSEADDR]`) and use `//` lines above exported and key unexported
  functions.
- Logging is the standard `log` package with a `[ifname]` prefix per interface
  (e.g. `log.Printf("[%s] ...", ifname)`). `gemini-main.nogo` uses `slog`
  instead, but the active code does not.
- Error wrapping uses `fmt.Errorf("...: %w", err)`.
- Formatting is enforced by `gofumpt` + `goimports`; run `golangci-lint fmt`.

## Operational / deployment notes

See `docs/gotchas.md` for the full Linux deployment checklist. Highlights:

- Coexistence with `avahi-daemon` / `systemd-resolved` depends on them not
  answering the same `.local` names (`systemd-resolved` should not set
  `MulticastDNS=yes`).
- On Linux, binding `0.0.0.0:5353` still can deliver packets from other NICs;
  `SO_BINDTODEVICE` here handles that at the kernel level (needs privileges),
  which is why the code relies on it rather than `IP_PKTINFO` filtering.
- Open UDP `5353` in the firewall (`ufw allow 5353/udp`) or multicast replies
  are dropped.
- The README at repo root is a one-line description only; behavioral detail
  lives in the package doc comment in `main.go` and in `docs/gotchas.md`.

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
