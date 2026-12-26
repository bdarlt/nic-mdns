#!/usr/bin/env bash
set -euo pipefail

# 1. Copy read-only host repo into isolated writable workspace
mkdir -p /workspace
cp -a /src/. /workspace/
cd /workspace

# 2. Strip remotes so push is impossible, and snapshot starting state
git remote | xargs -r -n1 git remote remove 2>/dev/null || true
if [[ -n "$(git status --porcelain)" ]]; then
  git add -A
  git commit -q -m "sandbox: snapshot uncommitted host state"
fi
git tag -f sandbox-base

# 3. Guarantee bundle export on any exit (clean exit, error, or Ctrl+C)
export_bundle() {
  cd /workspace
  if [[ -n "$(git status --porcelain)" ]]; then
    git add -A
    git commit -q -m "sandbox: auto-commit remaining changes on exit"
  fi
  if [[ "$(git rev-parse sandbox-base)" != "$(git rev-parse HEAD)" ]]; then
    mkdir -p /out
    git bundle create /out/changes.bundle sandbox-base..HEAD
    echo ""
    echo "✅ Exported session commits to /out/changes.bundle"
  else
    echo ""
    echo "ℹ️  No changes committed during session."
  fi
}
trap export_bundle EXIT

# 4. Launch Crush (defaults to `--yolo` interactive, or runs `crush run --yolo "..."`)
crush "$@"
