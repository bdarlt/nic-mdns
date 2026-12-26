# ADR-018: Repeated command sequences live in the Taskfile

- Status: Accepted
- Date: 2026-12-26

## Status

Accepted

## Context

The same command sequences are written out in prose in several places, and
they drift. `AGENTS.md` lists raw `GOOS=linux go build ./...` /
`golangci-lint run` lines immediately below the sentence that says to use
`task build` and never the raw command. `.claude/skills/verify/SKILL.md` is a
multi-step sequence of `lab.sh build`, `launch`, `doctor`, `query`, `logs`,
`teardown`. `sandbox:review` and `sandbox:verify` were added as tasks so the
agent would not have to re-derive them.

A README with steps ages: each copy can be wrong in a different way, and
humans and agents read different copies. A task declares its preconditions
(podman, bash) and its dependencies, and there is one copy to fix.

## Decision

A command sequence that is **repeated**, **sequenced** (build → launch → query
→ teardown), or **environment-sensitive** (needs `GOOS=linux`, a container, or
the sandbox) is a Taskfile target.

Documentation names the target — `task check`, `task sandbox:verify` — and does
not restate the steps. A restated step list is a bug: it is a second copy that
will drift.

One-off and exploratory commands (a single `git reflog`, a one-off diagnostic)
do not get a task; the ceremony would cost more than it saves.

## Consequences

Positive: one source of truth; humans and agents run the same command; tool
requirements and ordering are declared in the task, not remembered from prose.

Negative: adding a command means editing the Taskfile; a genuinely one-off
sequence is slightly more awkward to express as a task.

This is a convention, not an enforced rule. Nothing fails a build if someone
pastes steps into a README. The lever, where enforcement is wanted, is to
have the doc reference only `task <name>` and delete the inline command block.

## Rejected

- **README with steps.** Two audiences read different copies; the copies drift
  (already visible in `AGENTS.md`).
- **Makefile.** A Taskfile already exists and its runner is cross-platform;
  adding a second build entry point would split the source of truth.
