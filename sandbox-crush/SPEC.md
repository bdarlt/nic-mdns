# Containerized Crush Sandbox — Specification

**Status:** implemented. Every claim below is checkable against a file in this
directory or a command named in it. Anything not checkable is listed under
[Open Items](#7-open-items).

## 1. Problem

Crush in permission-prompting mode interrupts on every tool call. Approving
each one is prompt fatigue; blanket-approving is worse, because YOLO mode gives
the agent an unsupervised shell on the developer's machine.

This sandbox moves the safety boundary from *per-command approval* to
*container isolation*. The agent gets `--yolo`; the host keeps a read-only
mount and a git bundle.

## 2. Goals and Non-Goals

**Goals**

| # | Goal | Mechanism |
| :-- | :--- | :--- |
| G1 | Run Crush unattended, no prompts | `--yolo` inside the container |
| G2 | Host working tree cannot be modified | repo mounted `:ro` at `/src`; all writes go to `/workspace` |
| G3 | Git history cannot be rewritten or pushed | `entrypoint.sh` strips remotes; no credentials in the container |
| G4 | Work leaves the container in reviewable form | `git bundle` of `sandbox-base..HEAD`, written on exit |
| G5 | Same toolchain on every host | versions pinned in `versions.env` |
| G6 | `.env` files are not readable by the agent | `PreToolUse` hook; no `.env` in the image or in `/workspace` |

**Non-Goals** — deliberately out of scope; do not "fix" these:

* **N1 — Sandboxing the image build.** `podman build` runs network-enabled and
  without digest pins. Supply-chain hardening is not covered.
* **N2 — Multi-architecture images.** The image is built for the host
  architecture; there is no QEMU stage.
* **N3 — Preventing git-history mutation inside the container.** The agent may
  rewrite `.git` in `/workspace`; that copy is discarded. G3 protects the
  *host*.
* **N4 — Network egress control.** The container has unrestricted outbound
  access. See O2.
* **N5 — Defending against a malicious agent.** The hook and the read-only
  mount are guardrails against mistakes, not a security boundary against an
  adversary who has read this file.

## 3. Platform Matrix

| Role | OS | Arch | Notes |
| :--- | :--- | :--- | :--- |
| Host A | Windows | `amd64` | Podman Machine / WSL2 |
| Host B | Linux | `amd64` or `arm64` | native rootless Podman |
| Container | Ubuntu 24.04 | **host arch** | `FROM ubuntu:24.04`, no `--platform` |

`TARGETARCH` is supplied by the build platform, so an `amd64` host produces an
`amd64` image. A `linux/arm64` image on an `amd64` host would need
`--platform linux/arm64` plus an emulator, which is not configured (N2).

## 4. Image Contents

Base `ubuntu:24.04`. Versions come from `versions.env` via
`podman build --build-arg-file versions.env`.

| Component | `versions.env` key | Path | Purpose |
| :--- | :--- | :--- | :--- |
| Go | `GO_VERSION` (1.27.4) | `/usr/local/go` | build, test |
| crush | `CRUSH_VERSION` (1.2.1) | `/usr/local/bin/crush` | the agent |
| task | `TASK_VERSION` (3.55.0) | `/usr/local/bin/task` | task runner |
| golangci-lint | `GOLANGCI_LINT_VERSION` (2.16.0) | `/usr/local/bin/golangci-lint` | static analysis |
| gremlins | `GREMLINS_VERSION` (0.10.0) | `/usr/local/bin/gremlins` | mutation testing |
| ast-grep | `AST_GREP_VERSION` (0.51.4) | `/usr/local/bin/sg` | structural search |
| yq | `YQ_VERSION` (4.55.1) | `/usr/local/bin/yq` | YAML |
| scc | `SCC_VERSION` (4.1.0) | `/usr/local/bin/scc` | LOC count |
| gotestsum | `GOTESTSUM_VERSION` (1.13.0) | `/usr/local/bin/gotestsum` | test output |
| gofumpt | `GOFUMPT_VERSION` (0.12.0) | `/usr/local/bin/gofumpt` | formatting |

apt packages: `git bash curl unzip ca-certificates gcc libc6-dev ripgrep fd jq
universal-ctags`. `gcc` is present so `go test -race` works.

Installed with `go install ... @latest` and therefore **not pinned** (O1):
`govulncheck`, `deadcode`, `goimports`, `goda`.

Two files are copied in and made executable:

* `entrypoint.sh` → `/usr/local/bin/entrypoint.sh`
* `.crush/hook-dotenv.sh` → `/usr/local/bin/hook-dotenv.sh`

The image sets a Git identity (`Crush Sandbox <crush@sandbox.local>`) and bakes
in no credentials and no remotes.

## 5. Runtime Contract

### 5.1 Mounts

| Host path | Container path | Mode | Why |
| :--- | :--- | :--- | :--- |
| repo root | `/src` | `ro` | G2 |
| `sandbox-crush/.sandbox-out` | `/out` | `rw` | bundle export |
| `sandbox-crush/crush.json` | `/root/.config/crush/crush.json` | `ro` | config |
| `$HOME/.local/share/open-pstack/pstack/skills` | `/root/.config/crush/skills` | `ro` | skills |
| volume `crush-go-mod` | `/go/pkg/mod` | rw | module cache |
| volume `crush-go-build` | `/root/.cache/go-build` | rw | build cache |

The skills mount targets the **resolved** pstack directory, not
`~/.config/agents/skills`: those entries are Windows junctions whose targets do
not resolve inside the Podman VM, so the container sees empty directories.

### 5.2 Secrets

`sandbox-run.ps1` reads API keys from Windows Credential Manager (targets
`crush/<NAME>`) and passes them to `podman run` as `-e NAME=value`.

* No temp file, no `--env-file`, no image layer, no git object holds a key.
* `api_key` values in `crush.json` are `$NAME` references to those variables,
  never literals.
* If no `crush/*` credential exists, `sandbox-run.ps1` throws before starting
  the container.

### 5.3 Secret-guard hook

`crush.json` registers a `PreToolUse` hook matching
`view|edit|write|grep|bash|ls|glob|fetch` that runs
`/usr/local/bin/hook-dotenv.sh`.

The hook reads two variables crush exports per tool call —
`CRUSH_TOOL_INPUT_FILE_PATH` and `CRUSH_TOOL_INPUT_COMMAND` — and **exits 2**
(block; stderr becomes the deny reason shown to the model) when:

* the basename of a file path is `.env` or `.env.*`, or
* a bash command contains a `.env` token (bounded by start, whitespace, quote,
  `=`, or `/`).

Accepted limits: the bash matcher does not catch glob forms such as `.env*` or
`.env?` (O6), and it over-blocks harmless commands such as `echo .env`. The
hook is belt-and-suspenders (N5); the primary control is that no `.env` file
reaches `/workspace` and no key reaches disk.

### 5.4 Entrypoint sequence

`entrypoint.sh`, in order:

1. `cp -a /src/. /workspace/` — `/src` is read-only; `/workspace` is the only
   writable copy.
2. `git remote | xargs -r -n1 git remote remove` — G3.
3. Record `base=$(git rev-parse HEAD)` and `git tag -f sandbox-base "$base"`
   — the export baseline, pinned to the host commit.
4. Register an `EXIT` trap.
5. `crush "$@"` (image `CMD` is `--yolo`).

`sandbox-base` is the host commit `HEAD` points at, even when the tree is
dirty. A dirty tree is not snapshotted as a commit: a container-only commit
would be a prerequisite the host repo cannot satisfy, so `git fetch` would
reject the whole bundle. Uncommitted host edits stay uncommitted in
`/workspace` and ride along in the exit auto-commit on top of that baseline.

### 5.5 Export on exit

The `EXIT` trap runs on clean exit, error, or Ctrl-C, and preserves the exit
code of `crush`:

1. Auto-commit any remaining changes as
   `sandbox: auto-commit remaining changes on exit`.
2. If `HEAD` is still `$base`, print "No changes committed during session"
   and write nothing.
3. If `$base` is no longer an ancestor of `HEAD` (the agent rewrote history,
   e.g. `git reset --hard` past the baseline, `git commit --amend`, or an
   orphan branch), print an error, export nothing, and exit 1. A bundle
   built from it would carry a prerequisite the host cannot satisfy.
4. Otherwise run `git bundle create /out/changes.bundle "$base"..HEAD`, then
   `git bundle verify` on it. Verification failure exits 1.

The bundle prerequisite is `$base`, a commit the host repo already has, so
`git fetch` succeeds on the host even if the host advanced while the session
ran. The baseline is a shell variable, not the tag, so deleting or moving
`sandbox-base` inside the container cannot change what gets exported.

Host side:

```bash
git fetch sandbox-crush/.sandbox-out/changes.bundle
git log --oneline FETCH_HEAD          # task sandbox:review
git merge FETCH_HEAD                  # task sandbox:merge
```

## 6. Quality Gates

`task check` runs inside the sandbox image against a `/work` copy of the repo.

| Target | Command | Runs where |
| :--- | :--- | :--- |
| `lint` | `golangci-lint run ./...` (`GOOS=linux GOARCH=arm64`) | host, or in container via `check` |
| `test` | `go test -race -count=1 ./...` | host, or in container via `check` |
| `build:arm64` | `go build -trimpath -ldflags="-s -w" -o bin/app-linux-arm64 .` | host, or in container via `check` |
| `mutate` | `gremlins unleash --schemata --diff` | **container only** |
| `check` | `lint && test && build:arm64` in a `podman run` | container |
| `verify` | `check` + `mutate` | container |

`build:arm64` cross-compiles with `CGO_ENABLED=0` for the deployment target;
this is independent of the image's own architecture.

## 7. Open Items

* [ ] **O1 — Unpinned tools.** `versions.env` pins the four main tools, but
  `govulncheck`, `deadcode`, `goimports`, `goda` install at `@latest`, and no
  download is verified against a SHA256. A rebuild can change tool versions
  silently.
* [ ] **O2 — Network egress.** Currently unrestricted. Options: a proxy/
  allowlist for LLM APIs and `go mod download`, or a pre-warmed module cache
  volume with egress blocked.
* [ ] **O3 — Windows cross-packaging.** Unresolved whether this image should
  also produce `windows/amd64` binaries, or whether Windows developers only ever
  run the container via Podman Machine.
* [ ] **O4 — Bundle retention.** `.sandbox-out/changes.bundle` is overwritten
  each run. Decide: keep last only, or timestamp per session.
* [ ] **O5 — Headless mode.** §5.4 supports `crush run --yolo "..."` by passing
  args, but no Taskfile target drives it and no prompt/exit-code contract is
  defined.
* [ ] **O6 — Hook glob gap.** `.env*` and `.env?` bypass the bash matcher.

## 8. Decisions

| Decision | Rationale |
| :--- | :--- |
| Rootless Podman | no daemon, no root; works on Windows via Podman Machine |
| `git bundle`, not file copy-back | atomic, inspectable, reviewable with `git log -p`; no half-applied trees |
| Bundle from `sandbox-base`, not host `HEAD` | captures the agent's commits without touching host history |
| Refuse a bundle when `sandbox-base` is not an ancestor of `HEAD` | a rewritten baseline is a prerequisite the host cannot satisfy; an empty or un-fetchable bundle is worse than a loud failure |
| Baseline is the host `HEAD` commit, never a container-only snapshot | a snapshot commit is a bundle prerequisite the host cannot satisfy; `git fetch` rejects the bundle |
| `crush.json` variant in the repo | the host config's hook shells out to `pwsh`, absent from the image |
| Skills from the resolved pstack dir | Windows junctions do not resolve across the Podman VM boundary |
| Keys as `-e NAME=value` | no file, no env inheritance, no image layer |
| Host-arch image, no QEMU | no emulator dependency; arm64 images are out of scope (N2) |
