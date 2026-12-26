# Containerized Go & Coding-Agent Sandbox Specification

## 1. Objective & Design Drivers
* **Eliminate Prompt Fatigue & Increase Velocity:** Run the coding agent (`crush`) in YOLO mode without permission prompts by moving the safety boundary from per-command approval to container isolation.
* **Host & Git Protection:** Prevent the agent from corrupting host files, mutating `.git` history, or pushing directly to remotes while allowing full local commits and reproducible patch extraction via `git bundle`.
* **Cross-Platform / Multi-Arch Reproducibility:** Build and run deterministically across developer machines (Windows `x86_64`/`amd64` and Linux `x86_64`/`arm64`), targeting the host CPU architecture.

---

## 2. Machine Types & Platform Matrix

| Role | OS | Architecture (`TARGETOS` / `TARGETARCH`) | Notes |
| :--- | :--- | :--- | :--- |
| **Dev Machine (Host A)** | Windows | `windows/amd64` (`x86_64`, 64-bit) | Runs rootless Podman via WSL2 / Podman Machine |
| **Dev Machine (Host B)** | Linux | `linux/amd64` or `linux/arm64` (64-bit) | Runs rootless Podman natively |
| **Target Container** | Linux (Ubuntu Noble `24.04`) | host architecture (`amd64` or `arm64`) | Built via `podman build`; no cross-arch emulation |

### Podman Build Variable Mapping
Podman exposes automatic `ARG`s per `FROM` stage (must be re-declared in every stage):
* `TARGETOS` -> `linux` or `windows`
* `TARGETARCH` -> `amd64` (`x86_64`), `arm64` (`aarch64`), `386`, `arm`
* `TARGETPLATFORM` -> e.g., `linux/arm64`

*(Note: The image is built for the host architecture. `TARGETARCH` resolves from the
build platform, so `amd64` hosts get an `amd64` image and `arm64` hosts get an
`arm64` image. There is no QEMU emulation stage; a `linux/arm64` image on an
`amd64` host requires `--platform linux/arm64` and an emulator, which is not
configured.)*

---

## 3. Tooling & Pinned Versions

| Component | Version / Source | Install Path / Location | Purpose |
| :--- | :--- | :--- | :--- |
| **Base OS** | `ubuntu:24.04` (`ubuntu:noble`) | Container base | Stable glibc runtime for Go & CLI tools |
| **Go Toolchain** | **`1.27.4`** | `/usr/local/go` (`PATH` includes `/usr/local/go/bin`) | Compilation and testing |
| **Crush CLI** | Pinned release binary (`linux-arm64` / `x86_64` mapped) | `/usr/local/bin/crush` | Agentic coding harness |
| **`golangci-lint`** | Pinned release binary (`v2.x` / Go 1.27 compatible) | `/usr/local/bin/golangci-lint` | Deterministic static analysis |
| **`task` (go-task)** | Pinned release binary | `/usr/local/bin/task` | Cross-platform task runner (`Taskfile.yml` `check` target) |
| **`gremlins`** | Pinned release binary | `/usr/local/bin/gremlins` | Mutation testing |
| **`goleak`** | `go.uber.org/goleak` (Go module dependency) | `go.mod` | Goroutine leak verification |

---

## 4. Agent Isolation & Git Workflow Architecture

### Container Runtime Controls (Rootless Podman)
* **Host Repo Mount:** Mounted **read-only** (`-v "$PWD:/src:ro"`) so the agent cannot alter host working-tree files or `.git` objects.
* **Writable Workspace:** `entrypoint.sh` copies `/src` into a container-local writable directory (`/workspace`), initializes a local `sandbox-base` Git tag, and relies on the image's global Git identity.
* **No Remote Credentials:** GitHub/ADO SSH keys, credential helpers, and remote push URLs are excluded from the container; `entrypoint.sh` strips any inherited remotes before the agent starts.
* **Agent Configuration & Secrets:**
  * `crush.json` is mounted **read-only** (`:ro`) into the container.
  * API keys and provider endpoints are injected at runtime via `--env-file` (never baked into image layers).
* **Go Module & Build Cache:** Named volumes (`crush-go-mod` at `/go/pkg/mod`, `crush-go-build` at `/root/.cache/go-build`) persist downloads between runs. They are outside the safety boundary and can be dropped with `podman volume rm`.
* **Execution Modes:**
  * **Interactive:** `podman run --rm -it ... --yolo` for live supervision.
  * **Headless:** `podman run --rm ...` with prompt/task input for unattended runs.

### Exporting Changes Back to Host
1. Agent commits freely inside `/workspace` without approval prompts.
2. On container exit (or via `task` target), `entrypoint.sh` writes a bundle to a dedicated mounted output directory (`-v "$PWD/.sandbox-out:/out:rw"`):
   ```bash
   git bundle create /out/changes.bundle sandbox-base..HEAD
   ```
   An `EXIT` trap guarantees the bundle is written on normal exit, error, or interrupt.
3. Host developer inspects and applies changes safely:
   ```bash
   git fetch .sandbox-out/changes.bundle
   git log --oneline FETCH_HEAD
   ```

---

## 5. Decisions Made vs. Open Items

### Decisions Made
* [x] **Runtime Engine:** Rootless Podman (`Containerfile` + `Taskfile.yml`).
* [x] **Target Image Platform:** Ubuntu Noble (`ubuntu:24.04`) for the host architecture; no cross-arch emulation.
* [x] **Go Version:** Pinned to **Go `1.27.4`** in `/usr/local/go`.
* [x] **Autonomy vs. Safety:** YOLO mode (`--yolo`) enabled inside the container; safety enforced via read-only repo mount, stripped Git remotes/credentials, and bundle-only export.
* [x] **Config & Secrets Split:** Read-only `crush.json` mount + runtime `--env-file` for API keys.
* [x] **Deterministic Quality Gates:** `Taskfile.yml` `check` target running `lint` + `test` + `build:arm64` inside the container.
* [x] **Bundle Export:** On exit, `entrypoint.sh` writes a single `changes.bundle` from `sandbox-base..HEAD` via an `EXIT` trap; the host fetches and merges it.

### Decisions Left Open
* [ ] **Exact Tool Version Pins:** Finalize exact version tags and SHA256 checksums for `crush`, `golangci-lint`, `task`, and `gremlins` in the `Containerfile`.
* [ ] **Network Egress Policy:** Decide whether the sandbox container keeps unrestricted outbound internet access (for LLM APIs + `go mod download`) or restricts egress via proxy/allowlist with a pre-warmed Go module cache volume.
* [ ] **Windows Cross-Packaging Requirement:** Confirm whether the same `Containerfile` needs a separate stage/target to fetch `windows/amd64` binaries or if host Windows developers only run the container via Podman Machine.
* [ ] **Bundle Naming & Retention:** Decide whether `.sandbox-out/` overwrites `changes.bundle` per run or timestamps bundles per session.
