#!/usr/bin/env bash
# Block file tools (view, edit, write, grep, etc.) targeting .env or .env.*
if [[ -n "${CRUSH_TOOL_INPUT_FILE_PATH:-}" ]]; then
  filename=$(basename "$CRUSH_TOOL_INPUT_FILE_PATH")
  if [[ "$filename" == ".env" || "$filename" == .env.* ]]; then
    echo "Access denied: reading or modifying .env files is blocked." >&2
    exit 2
  fi
fi

# Block bash tool commands referencing .env or .env.*
if [[ -n "${CRUSH_TOOL_INPUT_COMMAND:-}" ]]; then
  if echo "$CRUSH_TOOL_INPUT_COMMAND" | grep -qE '(^|[[:space:]/'\''"=])\.env([a-zA-Z0-9_-]*)?([[:space:];|&'\''"]|$)'; then
    echo "Access denied: shell commands referencing .env files are blocked." >&2
    exit 2
  fi
fi

exit 0
