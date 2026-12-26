---
name: go-factory-tools
description: High-signal Go codebase exploration, AST refactoring, impact analysis, and tiered verification tools (ast-grep, goda, scc, ctags, gotestsum, govulncheck, gremlins, deadcode). Use when exploring Go packages, planning multi-file refactors, or running quality gates.
---

# Go Software Factory Tooling

Use these pre-installed CLI tools to minimize token consumption, map blast radius before editing, and verify changes deterministically.

## 1. Exploration & Token Reduction (Before Reading Files)

Do not read entire `.go` files just to inspect exported APIs or search for code patterns.

* **Codebase overview & hotspots (`scc`)**:
  * Get language breakdown and complexity without generated files:
    `scc --no-cocomo --no-gen`
  * Identify high-churn, high-complexity files to prioritize during reviews:
    `scc --no-cocomo --no-gen --hotspots`
* **Compact symbol index (`ctags`)**:
  * Extract function signatures, structs, and interfaces for a package without reading bodies:
    `ctags -x --languages=Go --kinds-Go=fpsit ./internal/<pkg>/...`
* **Structural AST search (`ast-grep` / `sg`)**:
  * Prefer `sg` over `rg` when matching Go syntax constructs (ignores comments and string literals):
    `sg -p 'http.Client{$$$}' -l go`
    `sg -p 'func ($R $T) $NAME($$$) error' -l go`

## 2. Impact & Dependency Mapping (Before Refactoring)

Before modifying a shared struct, interface, or package signature, calculate the exact blast radius:

* **Find downstream dependents (`goda`)**:
  * List all packages in the module that transitively depend on a target package:
    `goda list "incoming(./internal/<pkg>)"`
  * Inspect direct dependencies of a package:
    `goda list "deps(./internal/<pkg>)"`
* **AST-safe codemods (`ast-grep` / `sg`)**:
  * Preview structural replacements across the repo before applying:
    `sg -p 'fmt.Errorf($MSG)' -r 'errors.New($MSG)' -l go`
  * Apply changes in-place once verified:
    `sg -p 'fmt.Errorf($MSG)' -r 'errors.New($MSG)' -l go -U`

## 3. Tiered Verification Loop (After Editing)

Run checks from fastest to slowest. Fix failures at each tier before advancing to the next.

1. **Format & Imports**:
   `goimports -w . && gofumpt -w .`
2. **Targeted Tests (Fast Feedback)**:
   Run tests only for the modified package and its `goda` dependents using compact failure output:
   `gotestsum --format pkgname-and-test-fails -- -race ./internal/<pkg>/...`
3. **Static Analysis & Reachable CVEs**:
   `golangci-lint run ./...`
   `govulncheck ./...`
4. **Full Suite & Final Quality Gates (Before PR / Bundle Export)**:
   * Full race-enabled test run:
     `gotestsum --format pkgname-and-test-fails -- -race ./...`
   * Unreachable code check:
     `deadcode ./...`
   * Mutation testing on critical logic (verifies test suite actually catches bugs):
     `gremlins unleash ./internal/<pkg>`

## 4. Structured Config Editing (`yq` / `jq`)

Never use `sed` or manual string replacement on YAML or JSON files:

* Query or update YAML (`Taskfile.yml`, workflows):
  `yq '.tasks.check' Taskfile.yml`
* Query JSON output from tools (`scc -f json`, `gotestsum --jsonfile`):
  `jq '.'`
