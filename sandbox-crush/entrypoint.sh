#!/usr/bin/env bash
set -euo pipefail

# 1. Copy read-only host repo into isolated writable workspace
mkdir -p /workspace
cp -a /src/. /workspace/
cd /workspace

# 2. Strip remotes so push is impossible, and pin the export baseline.
# The baseline must be a commit the host repo already has, so the bundle's
# prerequisite is always satisfiable on the host. A container-only snapshot
# commit would be a prerequisite the host cannot supply and git fetch would
# reject the whole bundle. Uncommitted host edits stay uncommitted here and
# ride along in the exit auto-commit.
git remote | xargs -r -n1 git remote remove 2>/dev/null || true
base=$(git rev-parse HEAD)
git tag -f sandbox-base "$base"

# 3. Guarantee bundle export on any exit (clean exit, error, or Ctrl+C)
export_bundle() {
  local rc=$?
  cd /workspace
  if [[ -n "$(git status --porcelain)" ]]; then
    git add -A
    git commit -q -m "sandbox: auto-commit remaining changes on exit"
  fi
  if [[ "$(git rev-parse HEAD)" == "$base" ]]; then
    echo ""
    echo "ℹ️  No changes committed during session."
    exit "$rc"
  fi
  if ! git merge-base --is-ancestor "$base" HEAD; then
    echo ""
    echo "❌ Sandbox history no longer descends from host commit $base."
    echo "   A bundle built from it would fail to fetch on the host."
    echo "   Nothing was exported; recover from /workspace before the container exits."
    exit 1
  fi
  mkdir -p /out
  git bundle create /out/changes.bundle "$base"..HEAD
  if ! git bundle verify /out/changes.bundle >/dev/null 2>&1; then
    echo ""
    echo "❌ Bundle failed verification at /out/changes.bundle"
    exit 1
  fi
  echo ""
  echo "✅ Exported session commits to /out/changes.bundle"
  echo "   Baseline: $base (a commit the host repo already has)"
  exit "$rc"
}
trap export_bundle EXIT

# 4. Launch Crush (defaults to `--yolo` interactive, or runs `crush run --yolo "..."`)
crush "$@"
