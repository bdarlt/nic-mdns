# Spec: Extract DNS shaping, inject config, test the listener trio

Status: draft, not implemented. Written before any code change. Single source
of truth for this refactor: the decisions, evidence, edges, and gates below
are all in this file.

## Goal

`main.go` is 503 lines and mixes three layers: the pure DNS reply shaping
(no I/O), the socket lifecycle (syscalls and loop), and startup wiring. The
socket layer has no tests at all because its functions take an interface
name and reach the kernel directly. Move the pure layer behind a package
boundary, pass configuration explicitly instead of package globals, and give
`openMcastSocket`, `handleDatagram`, and the listener loop real tests.

Behavior of the running responder must not change. The contract is the
current code's wire output, captured as bytes before the refactor and
replayed after it (see Equivalence harness). Unit tests written against the
current behavior are a second pin, not the first.

## Raw material to start from

- `git show 5f42b3b` (the prior lint-driven split of `openMcastSocket` and
  `listenInterface`) and `main.go` at HEAD.
- `docs/rfc6762.txt` for every clause a test cites.
- A captured wire trace of the current responder as the contract.

Not the summaries in this spec as a substitute for reading the code.

## Target shape

### Package `internal/mdns` (option 2)

New package holds everything that turns a query into a reply. No sockets, no
interface lookup, no globals.

```go
package mdns

type Config struct {
    Hosts     map[string]struct{} // lowercase FQDN with trailing dot
    TTL       uint32
    LegacyTTL uint32
}

type Match struct {
    Original   []dns.Question // echoed verbatim in legacy replies (RFC 6762 §6.7)
    Normalised []dns.Question // QU bit cleared
    Unicast    bool           // any question had the QU bit (RFC 6762 §5.4)
}

func (c Config) MatchQuestions(msg *dns.Msg) Match
func (c Config) BuildResponse(query *dns.Msg, m Match, ip4 net.IP, legacy bool) *dns.Msg
func nsecNoIPv6(name string, class uint16, ttl uint32) *dns.NSEC
```

- `Config` is the single owner of `vhosts`, `ttl`, `legacyTTL`. The `vhosts`
  invariant (lowercase, trailing dot) moves into the `Config` doc comment and
  a test that every key satisfies it.
- `MatchQuestions` and `BuildResponse` become methods on `Config`. No free
  function takes `vhosts` as a separate argument.
- `mcastAddr`, `mcastIP`, `mdnsMaxMsgSize` stay in package `main`: they are
  listener concerns, not DNS shaping.
- Logging stays in `main`. The pure package does not log. The
  `name not configured` debug line currently inside `matchQuestions` moves
  to the caller, which already knows the question. This is the only logging
  move and it must keep the same message and fields.

Files: `internal/mdns/mdns.go`, `internal/mdns/mdns_test.go`. The existing
cases in `main_linux_test.go` (`TestMatchQuestions`,
`TestBuildResponse_*`, `TestVhostsMatch`) move here, table driven, no
mocking, same `requireCitation` contract. Where `citationIndex` lives is an
open decision; the clause set itself does not change.

### Package `main` (option 4)

```go
type config struct {
    interfaces []string
    mdns       mdns.Config
}

func newConfig() config // the current ifaces, vhosts, ttl values
```

- `ifaces`, `vhosts`, `ttl`, `legacyTTL` package vars are deleted.
- `main` builds one `config` and passes it down. No code reads a config
  package var.
- `logLevel` stays a package var: `slog.LevelVar` is the one piece of state
  that must be shared between the flag parser and every log call, and it is
  already the idiomatic owner.
- ADR-008 ("static configuration in package-level vars") is superseded by
  this: still static, but a value instead of globals. Write ADR-018.

### Listener functions (testability)

Keep the function names and the loop semantics. Change only the signatures so
tests can substitute what the kernel would provide.

```go
type socketOpener func(ifname string) (*net.UDPConn, error)
type interfaceIPFunc func(name string) (net.IP, error)
type udpWriter interface {
    WriteToUDP(b []byte, addr *net.UDPAddr) (int, error)
}

func openMcastSocket(ifname string) (*net.UDPConn, error) // unchanged
func listenInterface(cfg config, ifname string, dst *net.UDPAddr, wg *sync.WaitGroup)

type listener struct {
    cfg    config
    ifname string
    dst    *net.UDPAddr
    open   socketOpener
    ipOf   interfaceIPFunc
    sleep  func(context.Context, time.Duration) // nil means time.Sleep
}

func (l *listener) run(ctx context.Context)
func (l *listener) handle(w udpWriter, src *net.UDPAddr, packet []byte, flags int)
func handleDatagram(cfg config, w udpWriter, ifname string, dst, src *net.UDPAddr, packet []byte, flags int)
```

- `listenInterface` becomes a three-line wrapper that builds a `listener`
  with `openMcastSocket`, `getInterfaceIPv4`, and nil sleep, and calls
  `run(context.Background())`. The wrapper is what `main` calls. `run` is
  what tests call.
- `run` takes a `context.Context` and returns when it is done. It is the
  only place the loop lives. `listenInterface` keeps the `wg.Done()` and
  cancels nothing today, so behavior is identical until ADR-010 lands.
- `handleDatagram` keeps a free-function form taking a `udpWriter` so the
  existing name and call shape survive; `listener.handle` is the method form
  tests use. Both share one body; do not duplicate.
- Tests need a fake for `getInterfaceIPv4`; `listener.ipOf` holds it.
- `*net.UDPConn` satisfies `udpWriter`.

## Equivalence harness

The first artifact built, before any code move: a small Go program (or a
test under `//go:build linux`) that drives the pre-refactor binary on a
loopback socket through these inputs and records the raw reply bytes and
target address:

- A query from port 5353, multicast shape
- A query from an ephemeral port, legacy shape
- AAAA query, multicast and legacy
- ANY query, multicast and legacy
- QU-bit query from port 5353 (unicast delivery, multicast shape)
- unknown name, no reply
- response packet, no reply
- truncated datagram (`MSG_TRUNC`), no reply
- malformed bytes, no reply
- interface with no IPv4, no reply
- write failure path, no panic

The harness lives in `testdata/` or `docs/specs/refactor-main/` as captured
bytes with the input that produced them. After the refactor, replay the same
inputs through the new code and diff bytes. Byte-identical is the gate.

`testdata/` goldens must be derived from the RFC or the capture, never
generated by running the code under test in the same run that checks it. The
capture is from the old binary, so it is independent of the new code.

## Tests to write

All `//go:build linux`, standard `testing`, `goleak.VerifyTestMain` already
present. No testify. Each case cites the RFC clause where one applies and
the clause is added to `citationIndex`.

### `internal/mdns`

- Move `TestMatchQuestions`, `TestBuildResponse_Answers`,
  `TestBuildResponse_RFC_6_7_EchoesQuestionUnmutated`,
  `TestBuildResponse_RFC_18_7_RA`, `TestVhostsMatch` unchanged in behavior.
- Add `TestConfigHostsAreCanonical`: every key in the default config is
  lowercase and ends in `.`.

### `handleDatagram` / `listener.handle`

Fake writer records the target address and the packed bytes; fake `ipOf`
returns a set address or an error. Assert on the parsed reply
(`dns.Msg.Unpack`), not on raw bytes.

| Case | Input | Expected |
|---|---|---|
| truncated datagram | `flags = unix.MSG_TRUNC` | no write |
| malformed packet | random bytes | no write |
| response packet | `msg.Response = true` | no write |
| unconfigured name | query for `other.local.` | no write |
| no IPv4 on interface | `ipOf` returns error | no write |
| legacy query (src port 65432) | A query for `home.local.` | one write to `src`, ID echoed, question echoed, TTL <= 10, no cache-flush |
| mDNS query (src port 5353) | A query for `home.local.` | one write to `dst`, ID 0, no question section, cache-flush set, TTL 120 |
| QU query (src port 5353, QU bit set) | A query for `home.local.` | one write to `src`, multicast shape |
| AAAA query | AAAA for `home.local.` | one write, NSEC answer with only A in bitmap |
| write fails | fake writer returns error | no panic, returns |

Edge cases to cover in the same table: leading dot or trailing-dot-less
name in a query (unconfigured), qclass neither IN nor ANY (no write),
question with both QU bit and non-IN class (no write), zero questions (no
write), `ipOf` returning `nil, nil`.

### `openMcastSocket`

Tests have to bind 224.0.0.251:5353 with `SO_BINDTODEVICE`. That needs root
or `CAP_NET_RAW`, and a real interface. Whether the container test binary
holds those is an experiment (see Experiments), not an assumption.

| Case | Input | Expected |
|---|---|---|
| unknown interface | `"nosuchif0"` | error, no socket |
| real interface | first NIC that has an IPv4 (or `lo`) | socket returned; `SO_BINDTODEVICE` equals the name; `IP_MULTICAST_TTL` is 255; `IP_MULTICAST_IF` ifindex matches the NIC; membership joined |
| second socket on same NIC | open twice | both succeed (proves `SO_REUSEADDR` + `SO_REUSEPORT`) |
| no IPv4 yet | NIC without IPv4 | open still succeeds (join by ifindex) |

Verify kernel state with `unix.Getsockopt*` against the returned socket, not
by trusting the options were set. Skip with `t.Skip` only when the process
truly cannot bind; a skipped run is reported as skipped, never as a pass.
The skip condition is fixed after the experiment below.

### The loop (`run`)

The loop never returns on its own today: it sleeps 5s on setup error and 2s
on read error, forever. Tests need it to stop without real time.

- `open` fake returns a `*net.UDPConn` the test created with
  `net.ListenUDP("udp4", nil)` on loopback; the test writes a query to that
  socket from a second loopback socket and reads the reply back.
- `sleep` fake returns immediately in tests; production passes nil which
  means `time.Sleep` and must honor `ctx` so cancellation during a sleep is
  prompt.
- `open` fake fails once, then succeeds.

Cases:

- setup error then success: server opens, answers one query.
- ctx cancelled while reading: `run` returns, socket closed, no goroutine
  left (`goleak` proves it).
- ctx cancelled while sleeping between retries: `run` returns promptly
  (bounded wall time, e.g. under 100ms with a fake sleep; with the real
  sleep the ctx must still break it).
- read error: socket closed and reopened, next query answered.
- write error: logged, loop continues.
- `listenInterface` calls `wg.Done` on return.

## Experiments to run before implementing

Prototype these, observe, and record the result in this file before the
code that depends on it.

1. **Unprivileged socket tests.** In the Linux container, check whether the
   test binary (default root in `golang:1.27-alpine`, and a non-root user)
   can `SO_BINDTODEVICE` and join `224.0.0.251:5353`. Record the observed
   errno and the skip condition that falls out of it. This settles whether
   the `openMcastSocket` table runs or skips in the container.
2. **Cancel model.** Prototype `context.Context` on `run` against a stop
   channel with a `goleak` test and a cancellation-during-sleep test. Pick
   the one whose test is simpler and leak-free; `context` is expected to
   win because `contextcheck` is enabled and ADR-010 is deferred, but record
   what was observed.
3. **Loopback reply path.** Confirm the two-socket loopback setup (responder
   socket + querying socket on `127.0.0.1`) yields the same reply bytes the
   equivalence harness captures on the multicast socket.

## Decisions settled by experiment

None yet. Each experiment above writes its result and the chosen option
here.

## Decisions reserved for the owner

No experiment settles these; they are product or preference calls.

1. **Public API names** in `internal/mdns` (`Config`, `Match`,
   `MatchQuestions`, `BuildResponse`) and whether `nsecNoIPv6` stays
   unexported.
2. **Whether `docs/specs/refactor-main.md` stays in the repo** or is a
   transient planning file.
3. **ADR-018 wording** and status of ADR-008 (superseded vs amended).
4. **Where `citationIndex` lives** if a shared test helper is rejected:
   one index in `internal/mdns` plus one in `main`, or a small shared
   `internal/rfccite` package. Either is acceptable; the owner picks.
5. **Stray root `nic-mdns` binary and uncommitted `.gitignore` change**
   (`bin`, `NUL`): remove the binary before the first commit; commit the
   ignore lines with this refactor or separately, owner's call.

## Execution discipline

- TDD for every new test: write the failing test first, citing the clause in
  its `citation` field, confirm it fails for the stated reason, then change
  code.
- Capture the equivalence baseline before the first code move and replay it
  after every structural step; keep it green.
- One behavior-preserving step per commit: move pure tests, create
  `internal/mdns`, replace globals with `config`, introduce `listener`,
  add tests, ADR-018. Each commit leaves the gate green.
- Apply the experiment results before writing code that depends on them.
- Every delegate gets a worktree or exclusive branch; no shared checkout
  writes while a delegate holds it.

## Gates

Finish only when all of these pass on this tree:

- `GOOS=linux GOARCH=amd64 go vet ./...`
- `GOOS=linux GOARCH=amd64 golangci-lint run` (cold cache, after
  `golangci-lint cache clean`)
- `GOOS=linux GOARCH=amd64 golangci-lint fmt --diff`
- full `-race` suite in the Linux container: `task test` or the
  `golang:1.27-alpine` command from AGENTS.md
- `task check` on the target machine, or its components (`build`, `vet`,
  `lint`, `hygiene`) where `task` is not installed
- equivalence harness: byte-identical old-vs-new replies for every input
- mutation spot-check: flip one behavior at a time (e.g. QU reply target,
  cache-flush bit, legacy TTL cap, `MSG_TRUNC` drop, no-IPv4 skip) and
  confirm a new test fails for that reason

## Measurements to report

- Wire diff result from the equivalence harness.
- `gocognit` score per function before and after, measured with
  `golangci-lint run --enable-only gocognit` and `min-complexity: 1`.
- Lines in `main.go` and in `internal/mdns` before and after.
- Test count and pass/skip status per new test table.
- Which experiments ran and what each observed.

## Out of scope

- Graceful shutdown signals (ADR-010, separate issue).
- Config file or env loading (ADR-008 stays static).
- Any change to the response wire format.
- Any change to retry delays (5s, 2s) or logging text.
