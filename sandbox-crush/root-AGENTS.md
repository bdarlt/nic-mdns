## Environment & Go Factory Rules

* **Sandbox Environment**: You are running inside a non-interactive container with `fd`, `rg`, `sg` (`ast-grep`), `ctags`, `scc`, `goda`, `gotestsum`, `golangci-lint`, `govulncheck`, `deadcode`, `gremlins`, `gofumpt`, `goimports`, `jq`, `yq`, and `task` pre-installed.
* **Token Discipline**:
  * Use `fd` instead of `find` and `rg` instead of `grep`.
  * Use `ctags -x --languages=Go` or `sg` (`ast-grep`) to inspect APIs and syntax patterns instead of reading full files.
  * Use `gotestsum --format pkgname-and-test-fails` instead of raw `go test -v` to keep test output compact.
* **Tooling Skill**: Load the `go-factory-tools` skill (`.agents/skills/go-factory-tools/SKILL.md`) whenever exploring unfamiliar packages, planning refactors, or running verification gates.

