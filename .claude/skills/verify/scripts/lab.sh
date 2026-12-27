#!/usr/bin/env bash
# nic-mdns verification lab. Runs build, launch, doctor and teardown inside a
# disposable Linux container, because nic-mdns builds only for Linux and its
# socket options need CAP_NET_RAW.
#
# Everything a run creates lives in one state directory. The container is named
# after that directory, the binary and logs sit inside it, and teardown removes
# the container by name. Nothing is ever killed by process name.
#
# The evidence directory is separate from the state directory and survives
# teardown.
#
# Usage:
#   lab.sh build                      # compile binary and query tool into the state dir
#   lab.sh launch [iface]             # start the responder (default iface eth0)
#   lab.sh doctor                     # read-only health check, exit 0 when usable
#   lab.sh query NAME [TYPE] [QU]     # send an mDNS query, print the reply as JSON
#   lab.sh logs                       # responder log
#   lab.sh teardown                   # remove the container for this run
#
# Environment:
#   LAB_RUN       run name, default smoke-1. Selects state and evidence dirs.
#   LAB_IFACE     interface for launch and query, default eth0.
#   LAB_EVIDENCE  evidence root, default <repo>/.verify/evidence.
#   LAB_PODMAN    container engine binary, default the first podman on PATH.
#   LAB_IMAGE     image, default docker.io/library/golang:1.27-alpine.

set -euo pipefail

# Git Bash rewrites /mnt/... arguments into Windows paths before the client sees
# them, which makes every container mount fail with a statfs error. Turn that
# off for this script. A trailing MSYS2_ARG_CONV_EXCL value would also block the
# leading container path, so it is cleared instead.
export MSYS_NO_PATHCONV=1
unset MSYS2_ARG_CONV_EXCL

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd "$script_dir/../../../.." && pwd)

RUN=${LAB_RUN:-smoke-1}
ENGINE=${LAB_PODMAN:-$(command -v podman || echo /usr/bin/podman)}
IMAGE=${LAB_IMAGE:-docker.io/library/golang:1.27-alpine}
EVIDENCE=${LAB_EVIDENCE:-$repo_root/.verify/evidence}
STATE=${TMPDIR:-/tmp}/nic-mdns-verify/$RUN
CONTAINER=nic-mdns-verify-$RUN

tool() {
  "$ENGINE" "$@"
}

# The Windows client resolves mount sources itself, so give it the Windows form
# of the path. A Linux host passes the path through unchanged.
src_mount() {
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -w "$1"
    return
  fi
  printf '%s\n' "$1"
}

in_ctr() {
  tool exec "$CONTAINER" /bin/sh -c "$1"
}

need_container() {
  if ! tool container exists "$CONTAINER" >/dev/null 2>&1; then
    echo "no lab container $CONTAINER, run: lab.sh launch" >&2
    exit 2
  fi
}

case "${1:-}" in
build)
  mkdir -p "$STATE/bin"
  tool run --rm --replace --pull=missing \
    --name "${CONTAINER}-build" \
    --mount "type=bind,src=$(src_mount "$repo_root"),dst=/src,ro" \
    --mount "type=bind,src=$(src_mount "$STATE"),dst=/lab,rw" \
    -w /src \
    "$IMAGE" \
    sh -c 'set -e; apk add -q --no-cache bash >/dev/null
            go build -o /lab/bin/nic-mdns .
            go build -o /lab/bin/mdnsq ./.claude/skills/verify/scripts/mdnsq
            go test -count=1 ./.claude/skills/verify/scripts/mdnsq'
  echo "built $STATE/bin/nic-mdns and $STATE/bin/mdnsq"
  ;;

launch)
  IFACE=${2:-${LAB_IFACE:-eth0}}
  mkdir -p "$STATE"
  # Network setup uses busybox applets only. Adding packages would make every
  # launch depend on Alpine's mirror over a network this container can reach
  # but whose DNS may be slow or blocked.
  tool run -d --replace --pull=missing \
    --name "$CONTAINER" \
    --cap-add NET_RAW \
    --mount "type=bind,src=$(src_mount "$STATE"),dst=/lab,rw" \
    "$IMAGE" \
    /bin/sh -c 'exec sleep infinity'

  # The interface is created as a dummy device with a fixed address, so a run
  # does not depend on the host's DHCP lease.
  tool exec "$CONTAINER" /bin/sh -c \
    "ip link show $IFACE >/dev/null 2>&1 || { ip link add $IFACE type dummy; ip link set $IFACE up; }; \
     ip addr show dev $IFACE | grep -q 'inet ' || ip addr add 10.70.0.5/24 dev $IFACE; \
     ip link set $IFACE up"

  pid=$(tool exec "$CONTAINER" /bin/sh -c 'cat /lab/responder.pid 2>/dev/null' || true)
  if [ -n "$pid" ] && tool exec "$CONTAINER" kill -0 "$pid" 2>/dev/null; then
    echo "responder already running in $CONTAINER"
    exit 0
  fi
  # setsid makes the responder its own session leader, so it survives the exec
  # that started it. The detached shell records the pid and nothing else.
  tool exec "$CONTAINER" /bin/sh -c \
    "setsid /lab/bin/nic-mdns -log-level=debug >>/lab/responder.log 2>&1 & echo \$! >/lab/responder.pid" \
    </dev/null >/dev/null 2>&1 &

  for _ in $(seq 1 60); do
    if tool exec "$CONTAINER" grep -q "msg=listening.*iface=$IFACE" /lab/responder.log 2>/dev/null; then
      echo "responder up in $CONTAINER on $IFACE"
      exit 0
    fi
    sleep 0.25
  done
  echo "responder did not reach a listening state on $IFACE, log follows" >&2
  tool exec "$CONTAINER" cat /lab/responder.log >&2 || true
  exit 1
  ;;

doctor)
  need_container
  IFACE=${LAB_IFACE:-eth0}
  fail=0
  check() { printf '%-28s %s\n' "$1" "$2"; }

  pid=$(in_ctr 'cat /lab/responder.pid 2>/dev/null' || true)
  if [ -n "$pid" ] && tool exec "$CONTAINER" kill -0 "$pid" 2>/dev/null; then
    check "responder process" "up (pid $pid)"
  else
    check "responder process" "DOWN"
    fail=1
  fi

  # A dead child that is not yet reaped still answers kill -0. BusyBox ps
  # cannot select a single pid, so read the state field from /proc.
  state=$(in_ctr "awk '{print \$3}' /proc/$pid/stat 2>/dev/null" || true)
  case "$state" in
    Z)
      check "responder state" "zombie, nothing is serving"
      fail=1
      ;;
    "")
      check "responder state" "unreadable"
      fail=1
      ;;
    *)
      check "responder state" "$state"
      ;;
  esac

  have_iface=$(in_ctr "ip -4 -o addr show dev $IFACE" || true)
  if [ -n "$have_iface" ]; then
    check "interface $IFACE" "$have_iface"
  else
    check "interface $IFACE" "MISSING or no IPv4"
    fail=1
  fi

  listens=$(in_ctr "grep -c 'msg=listening.*iface=$IFACE' /lab/responder.log 2>/dev/null" || echo 0)
  if [ "${listens:-0}" -ge 1 ]; then
    check "listening log line" "present ($listens)"
  else
    check "listening log line" "ABSENT"
    fail=1
  fi

  # A NIC in config.interfaces that the container does not create still fails socket
  # setup with the same message. Name the interfaces that failed, and fail the
  # doctor only when the one under test is among them.
  if in_ctr "grep -q 'socket setup failed' /lab/responder.log 2>/dev/null"; then
    failed=$(in_ctr "grep 'socket setup failed' /lab/responder.log | sed 's/.*iface=\([a-z0-9]*\).*/\1/' | sort -u | tr '\n' ' '" || true)
    if tool exec "$CONTAINER" grep -q "socket setup failed.*iface=$IFACE " /lab/responder.log 2>/dev/null; then
      check "socket setup errors" "on $IFACE, the interface under test"
      fail=1
    else
      check "socket setup errors" "only on NICs this container has: $failed"
    fi
  else
    check "socket setup errors" "none"
  fi

  exit "$fail"
  ;;

query)
  need_container
  IFACE=${LAB_IFACE:-eth0}
  name=${2:?usage: lab.sh query NAME [TYPE] [QU]}
  qtype=${3:-A}
  qu=""
  if [ "${4:-}" = "qu" ]; then qu="-qu"; fi
  # The query leaves from an ephemeral port, which is the legacy unicast path.
  in_ctr "/lab/bin/mdnsq -name '$name' -qtype '$qtype' -iface $IFACE -timeout 3s $qu"
  ;;

logs)
  need_container
  in_ctr 'cat /lab/responder.log'
  ;;

teardown)
  if tool container exists "$CONTAINER" >/dev/null 2>&1; then
    tool rm -f "$CONTAINER" >/dev/null
    echo "removed container $CONTAINER"
  else
    echo "no container $CONTAINER"
  fi
  rm -rf "$STATE"
  echo "evidence kept at $EVIDENCE"
  ;;

*)
  sed -n '2,30p' "$0" >&2
  exit 2
  ;;
esac
