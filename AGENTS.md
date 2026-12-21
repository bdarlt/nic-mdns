# AGENTS.md

nic-mdns: small Linux-only Go mDNS responder, answers `.local` names per-NIC
(query on `eth0` answered with `eth0`'s own IPv4). Single `package main` in
`main.go`; RFC 6762 conformance lives in `conformance_linux_test.go`.

## Non-negotiable

- Run `task check` before any change lands, and `task test` for anything
  touching packet handling or sockets. Fix what is red. Failures are the rules;
  there is no other rulebook.
- Code builds for Linux only (`golang.org/x/sys/unix` sockets). `undefined:
  unix.*` errors on a Windows host are platform artifacts, not bugs. Use
  `task build` (cross-build), never `go build ./...` raw.
- Tests run only in the Linux container: `task test`.

## TDD rule for conformance fixes

Every fix driven by RFC 6762:

1. Write the failing test first, citing the clause in the case's `citation`
   field.
2. Confirm it fails for the stated reason, not a compile error.
3. Only then change `main.go`.
4. Every cited clause must exist in `citationIndex`
   (`conformance_linux_test.go`); `TestHarness` fails the build otherwise.
   `MUST` violations fail the build; `SHOULD` deviations are documented in
   `docs/adl/` and recorded on the `bd` issue.
5. Golden files in `testdata/` are derived from the RFC or an independent
   implementation (`dig`, `avahi-resolve`), never from running the code under
   test.

## Architecture

- `main()` spawns one `listenInterface` goroutine per entry in the `ifaces`
  package var, then blocks on a `sync.WaitGroup`.
- `listenInterface` owns the per-NIC loop: `openMcastSocket` sets
  `SO_REUSEPORT` + `SO_BINDTODEVICE` (needs root / `CAP_NET_RAW`), joins group
  `224.0.0.251:5353` via `IPMreqn` (falls back to `IPMreq`), re-resolves the
  NIC IPv4 per query so DHCP changes need no restart, and answers `A` with an
  authoritative record and `AAAA` with an `NSEC` negative answer (RFC 6762
  §6.1, synthesized: `TypeBitMap` = `{dns.TypeA}`, no `NSEC` bit set). `ANY`
  returns both (§6.5). Other types intentionally unimplemented.
- Config is package vars in `main.go` on purpose (no flags/env/files):
  `ifaces`, `vhosts` (lowercase FQDNs with trailing dot), `ttl = 120`.

## Conventions

- Doc comments use Go doc links (`[mcastAddr]`); logging is the standard `log/slog`
  package with a `[ifname]` prefix; errors wrap with
  `fmt.Errorf("...: %w", err)`. Formatting: `task fmt`.
- Deployment and ops gotchas: `docs/gotchas.md`.

## Issue tracking

This project uses **bd (beads)** for all task tracking; run `bd prime` for the
session-close protocol.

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
