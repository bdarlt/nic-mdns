# nic-mdns

A small Linux-only mDNS responder that answers `.local` names **per network
interface**. A query arriving on `eth0` is answered with `eth0`'s own IPv4
address, and a query on `wlan0` with `wlan0`'s. One box can therefore be
`iiab.local` on the wired LAN and on the wireless AP it hosts, with each network
getting an address it can actually reach.

```mermaid
flowchart TD
    router[Personal router<br/>DHCP server]

    subgraph house["house-net (wired LAN)"]
        roku[Roku]
        epson[Epson L365]
        iiab["Ubuntu iiab<br/>dual-homed<br/>eth0 · wlan0"]
    end

    subgraph wifi["iiab-wifi (AP, hosted by iiab)"]
        phone[Moto Edge 30]
    end

    router -->|eth0 DHCP| iiab
    router --> roku
    router --> epson
    iiab -->|wlan0 hosts AP| wifi
```

It answers `A` and `ANY` queries only. `AAAA`, `PTR`, `SRV` and `TXT` are not
implemented, so service browsing such as `avahi-browse` correctly finds nothing.

## Requirements

| Requirement | Why |
|---|---|
| Linux | `SO_BINDTODEVICE`, `SO_REUSEPORT` and `IPMreqn` come from `golang.org/x/sys/unix`; the code does not compile on Windows or macOS |
| Go 1.27 or later | `go.mod` declares `go 1.27.4` |
| `CAP_NET_RAW` or root | `SO_BINDTODEVICE` needs it, and it must survive to the process, which is why the unit uses `AmbientCapabilities` |
| UDP 5353 open | otherwise multicast replies are dropped |
| `libnss-mdns`, client side | only so `getent hosts` and browsers on the same box can resolve `.local` |

Two Go libraries, both already pinned in `go.sum`:

- `github.com/miekg/dns` for packet packing and parsing
- `golang.org/x/sys` for the socket options

Nothing else is required at runtime. There is no config file, no environment
variable and no service discovery.

## How to run

Configuration is built once by `newConfig()` in `main.go` and passed by value
(see [ADR-019](docs/adl/019-config-value.md)). Edit and rebuild.

| Field | Meaning |
|---|---|
| `interfaces = []string{"eth0", "wlan0"}` | which NICs to serve |
| `mdns.Hosts` | the `.local` names to answer for, lowercase, with the trailing dot |
| `mdns.TTL = 120` | TTL on multicast answers |
| `mdns.LegacyTTL = 10` | TTL cap on legacy unicast answers (RFC 6762 §6.7) |
| `mcastAddr` | the group, `224.0.0.251:5353` |

Build on the target and run it directly:

```sh
go build -o nic-mdns .
sudo ./nic-mdns -log-level=info
```

`-log-level` accepts `debug`, `info`, `warn` or `error`. Expect one
`msg=listening iface=...` line per interface, plus a `socket setup failed` line
for any interface that does not exist on the box. That case is normal and
retries every five seconds.

As a service, with a dedicated user that keeps only `CAP_NET_RAW`:

```sh
go build -o nic-mdns .
sudo install -m 0755 nic-mdns /usr/local/bin/
sudo useradd --system --no-create-home --shell /usr/sbin/nologin nic-mdns
sudo install -m 0644 deploy/nic-mdns.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now nic-mdns
journalctl -u nic-mdns -f
```

Full deployment detail, including the capability check when it fails, is in
[`deploy/README.md`](./deploy/README.md). The Linux reasoning behind the socket
options is in [`docs/gotchas.md`](./docs/gotchas.md).

### Proving it answers

`dig` is not a valid test, for two independent reasons explained in
`docs/gotchas.md` section 7. Use one of these instead:

```sh
avahi-resolve -n home.local       # sends from port 5353, packet-level check
getent hosts home.local           # the path browsers use, needs libnss-mdns
sudo tcpdump -i eth0 -n port 5353 # watch the query and the reply
```

The project's own scripted check drives the built binary end to end and captures
evidence:

```sh
bash .claude/skills/verify/scripts/lab.sh build
bash .claude/skills/verify/scripts/lab.sh launch
bash .claude/skills/verify/scripts/lab.sh doctor
bash .claude/skills/verify/scripts/lab.sh query home.local
bash .claude/skills/verify/scripts/lab.sh teardown
```

See [`.claude/skills/verify/SKILL.md`](./.claude/skills/verify/SKILL.md) for what
each step proves and where the evidence lands.

## How to run the tests

The test files carry `//go:build linux`, and `main.go` itself does not build off
Linux, so `go test ./...` on Windows reports `[build failed]`, not `no test
files`. Run the suite in a Linux container.

```sh
# Full suite with the race detector. The copy is required because /work must be
# writable and the host mount is read-only.
podman run --rm -v /mnt/c/Users/patma/source/nic-mdns:/src:ro \
  docker.io/library/golang:1.27-alpine \
  sh -c 'apk add -q --no-cache gcc musl-dev; mkdir -p /work && cp -r /src/. /work/ \
         && rm -f /work/nic-mdns && cd /work && CGO_ENABLED=1 go test -race ./...'
```

From the host, the compile check that stands in for "it builds" is a cross-build:

```sh
GOOS=linux GOARCH=amd64 go build ./...
GOOS=linux GOARCH=amd64 go vet ./...
```

Lint and format use golangci-lint v2, configured in `.golangci.yml`:

```sh
golangci-lint run
golangci-lint fmt      # gofumpt + goimports
```

The harness is the standard `testing` package plus `go.uber.org/goleak`, which
catches a goroutine per interface that never exits. Tests build real packets with
`miekg/dns` rather than mocking the parser.

Any fix driven by an RFC 6762 clause needs a failing test first, citing the
clause, and a matching entry in `rfctest.Index` in
[`internal/rfctest/rfctest.go`](./internal/rfctest/rfctest.go). The harness fails
when an indexed clause lacks a `§` reference or a `MUST`/`SHOULD`/`MAY` keyword.

## Repository layout

| Path | What lives there |
|---|---|
| `main.go` | startup wiring, sockets, and the per-NIC listener loop |
| `internal/mdns/` | pure DNS reply shaping (`Config`, `Match`, `BuildResponse`) |
| `internal/rfctest/` | the shared RFC 6762 citation index |
| `*_linux_test.go` | conformance, handler, loop, socket and equivalence tests |
| `testdata/equiv/` | the pre-refactor wire capture the equivalence test replays |
| `deploy/` | systemd unit and deployment guide |
| `docs/adl/` | architecture decision records |
| `docs/gotchas.md` | the Linux deployment checklist |
| `.claude/skills/verify/` | the scripted end-to-end proof |

## License

See [LICENSE](./LICENSE).
