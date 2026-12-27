# Brief: apply the refactor-main plan

  Repo: /workspace (nic-mdns). Linux-only Go. Start from commit 24bd52e   (the tree before the refactor). Read docs/specs/done/refactor-main.md first if it   is present; otherwise this brief is the source of truth.

  ## What to build

  1. internal/rfctest/rfctest.go (untagged, test-helper package):      package rfctest with:
       var Index = []string{ <the 9 existing RFC 6762 clauses + the 3 §6 additions below> }
       func Check() error
       func Require(t *testing.T, citation string)
     Move citationIndex/checkCitations/requireCitation out of      conformance_linux_test.go; that file keeps only TestMain (calls rfctest.Check      after m.Run, then goleak.VerifyTestMain, same as today) and nothing else.      Index additions (exact strings, all verified against docs/rfc6762.txt):        "RFC 6762 §6: Multicast DNS responses MUST NOT contain any questions in the Question Section"
       "RFC 6762 §6.7: a legacy unicast response MUST be sent directly back to the querier via unicast"
       "RFC 6762 §5.4: a responder SHOULD usually respond with a unicast packet directed back to the querier"

  2. internal/mdns/mdns.go (//go:build linux) — pure shaping, no sockets,      no globals, no logging:
       type Config struct { Hosts map[string]struct{}; TTL uint32; LegacyTTL uint32 }        type Match  struct { Received []dns.Question; Matched []dns.Question; Unicast bool }
       func (c Config) Match(msg *dns.Msg) Match
       func (c Config) BuildResponse(query *dns.Msg, m Match, ip4 net.IP, legacy bool) *dns.Msg
       func nsecNoIPv6(name string, class uint16, ttl uint32) *dns.NSEC // unexported      Bodies are the current matchQuestions / buildResponse / nsecNoIPv6 moved      verbatim (only cfg.Hosts, c.TTL, c.LegacyTTL replace vhosts/ttl/legacyTTL).      Doc comment names the return type: "Match returns the questions...".      Keep the QU detection BEFORE the class check so a QU+non-IN question still      sets Unicast (current main.go:375-377).

  3. internal/mdns/mdns_test.go (//go:build linux):
     TestMain with goleak + rfctest.Check(); moved table tests:      TestConfigMatch (14 rows), TestBuildResponse_Answers (6 rows),      TestBuildResponse_RFC_6_7_EchoesQuestionUnmutated, TestBuildResponse_RFC_18_7_RA,      TestConfigHostsAreCanonical, TestConfigMatch_ReceivedIsUnmutated.      Local testConfig() with Hosts={"home.local."}, TTL 120, LegacyTTL 10.

  4. main.go:
     - Delete package vars ifaces, vhosts, ttl, legacyTTL. Keep logLevel.      - type config struct { interfaces []string; mdns mdns.Config }        func newConfig() config  // eth0/wlan0; same 11 hosts; TTL 120; LegacyTTL 10      - Seams:
         type socketOpener func(string) (*net.UDPConn, error)          type interfaceIPFunc func(string) (net.IP, error)          type udpWriter interface { WriteToUDP([]byte, *net.UDPAddr) (int, error) }        type listener struct { cfg config; ifname string; dst *net.UDPAddr;                                open socketOpener; ipOf interfaceIPFunc;                                sleep func(context.Context, time.Duration) } // nil=time.Sleep
         func (l *listener) run(ctx context.Context)          func (l *listener) handle(w udpWriter, src *net.UDPAddr, packet []byte, flags int)
         func handleDatagram(cfg config, w udpWriter, ifname string, dst, src *net. UDPAddr, packet []byte, flags int)
         handleDatagramWith(... ipOf interfaceIPFunc)  // one shared body      - listenInterface(cfg, ifname, dst, wg) is a 3-line wrapper: defer wg.Done,        build listener{open: openMcastSocket, ipOf: getInterfaceIPv4}, run(listenContext).
     - var listenContext = context.Background()  // test seam; ADR-010 replaces it      - Loop semantics identical: 5s setup retry, 2s read retry, same log text/fields.        Cancellation: closer goroutine closes conn on ctx.Done; sleep/select honours ctx.
       Read error with ctx.Err()!=nil returns (do not retry).      - handleDatagramWith: same body as today's handleDatagram replacing        conn with w and getInterfaceIPv4 with ipOf; move the        slog.Debug("name not configured", "name", strings.ToLower(q.Name))        loop to the caller (after ipOf lookup, before Match); use        m := cfg.mdns.Match(msg); resp := cfg.mdns.BuildResponse(msg, m, ip4, legacy);        if legacy || m.Unicast { unicast }.
     - main(): cfg := newConfig(); for _, iface := range cfg.interfaces { go listenInterface(cfg, iface, dst, &wg) }.

  5. Tests (all //go:build linux, standard testing, goleak already in TestMain):      - listener_linux_test.go: fakeWriter{addr,payload,err}; captureLogs helper        (slog.SetDefault to buffer + restore). TestHandleDatagram table:        MSG_TRUNC drop, malformed, response, unconfigured, ipOf err, ipOf nil,nil,        legacy query (src port 65432) => to src, ID echoed, question echoed,        TTL<=10, no cache-flush; mDNS port 5353 A => to dst, ID 0, no question,        cache-flush, TTL 120; QU query => to src, multicast shape; AAAA => NSEC        only A; write error no panic; zero questions; qclass not IN/ANY;        QU+non-IN; leading-dot raw packet unconfigured. Plus:        TestHandleDatagram_MSGTRUNCLogs (asserts "truncated datagram dropped",        NOT "malformed packet"), TestHandleDatagram_NameNotConfiguredLogs        (asserts `msg="name not configured" name=other.local.`),        TestHandleDatagram_ANY (2 records), TestHandleDatagram_TwoQuestionsOneQU        (whole message goes unicast - ADR-016 gap), TestHandleDatagram_FreeFunction.      - listener_loop_linux_test.go: loopbackPair (two net.ListenUDP on 127.0.0.1:0),        sendQuery helper. Tests: setup error then success (query answered);        cancel while reading (run returns, socket closed); cancel while sleeping        (real time.Sleep, <200ms); read error reopens and next query answered;        listenInterface calls wg.Done (temporarily set listenContext to cancelled        ctx). Use atomic.Int32 for open counters (race detector).      - socket_linux_test.go: firstIPv4Interface helper (skip if none);        skipIfNoBindDevice (skip ONLY on EPERM/EACCES); unknown iface errors;        real iface: SO_BINDTODEVICE == name, IP_MULTICAST_TTL == 255 (do NOT assert        IP_MULTICAST_IF: getsockopt returns the 4-byte in_addr form only);        two sockets same NIC both succeed.
     - equivalence_linux_test.go + testdata/equiv/manifest.json: drives a real        binary via exec (-log-level=debug), sends 10 inputs to 224.0.0.251:5353        on eth0 (port-5353 rows bind :5353 with SO_REUSEADDR|SO_REUSEPORT| SO_BINDTODEVICE
       and join the group; legacy rows bind NIC IPv4 ephemeral port), records        target + reply hex; -capture-binary <path> writes manifest; replay builds        the tree with `go build`, refuses a manifest whose source_commit is not an        ancestor of HEAD, compares ReplyHex and Target separately. Filter out a        received packet equal to what we sent (multicast echo). Close each row's        socket per-row (defer), not t.Cleanup (SO_REUSEPORT rows stole each other's        QU reply otherwise). Manifest source_commit = the pre-refactor HEAD.

  6. Docs: ADR-018 (config value; supersedes ADR-008; ADR-008 status becomes      "Superseded by ADR-018"), ADR-019 (linux tag on internal/mdns: consistency      over portability; drop tag from both files to change), neededADRs.md rows,      README config/layout sections, AGENTS.md Architecture section, verify skill      answer-local-name.md sed line ->
     `sed -n '/Hosts: map\[string\]struct{}{/,/^\t\t\t},/p' main.go`.      Remove stray ./nic-mdns (hygiene gate); commit .gitignore as-is.      Archive spec to docs/specs/done/refactor-main.md.

  ## Decisions already made (do not relitigate)
  - No new protocol guards. msg.Response and MSG_TRUNC keep their existing lines;     zero-question rejection stays implicit (matcher returns no match). MSG_TRUNC     proven by log assertion, not a no-write row.
  - Index only clauses that gate an assertion.
  - Surface: (Config).Match -> Match{Received,Matched,Unicast}; nsecNoIPv6 unexported.   - linux tag on internal/mdns (ADR-019).

  ## Gates (all must pass)
    GOOS=linux GOARCH=amd64 go build ./...
    GOOS=linux GOARCH=amd64 go vet ./...
    golangci-lint cache clean; GOOS=linux GOARCH=amd64 golangci-lint run   # 0 issues     GOOS=linux GOARCH=amd64 golangci-lint fmt --diff     CGO_ENABLED=1 go test -race -count=1 ./...
    go test -run TestEquivalence -count=1 .        # needs eth0 + CAP_NET_RAW; skips otherwise
    no ./nic-mdns, no *.nogo in root

  ## Sandbox facts observed
  - root in container has CAP_NET_RAW: SO_BINDTODEVICE eth0, bind 224.0.0.251:5353     and join all succeed; bogus iface => ENODEV.
  - getsockopt(IP_MULTICAST_IF) returns only 4 bytes (in_addr form, 0 here).   - context closer-goroutine unblocks ReadMsgUDP with net.ErrClosed; sleep select     returns immediately on cancel.
  - Loopback and eth0 multicast replies are byte-identical for the same query/ip4.

  ## Lint gotchas hit (tests):
    errcheck on conn.Close/raw.Control -> check error or `_ =` / nolint with reason;     gosec G204/G301/G306 -> CommandContext + nolint:gosec with reason, 0750/0600;     noctx -> exec.CommandContext; govet shadow -> reuse err with `=`;     staticcheck QF1006 -> lift into for condition; unused conformanceCase removed.