//go:build linux

package mdns

import (
	"fmt"
	"net"
	"nic-mdns/internal/rfctest"
	"os"
	"strings"
	"testing"

	"github.com/miekg/dns"
	"go.uber.org/goleak"
)

// TestMain runs the package tests and checks the shared citation index.
func TestMain(m *testing.M) {
	code := m.Run()

	var err error
	if code == 0 {
		err = rfctest.Check()
	}

	goleak.VerifyTestMain(m)

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}

// testConfig is the config the pure tests run against. It mirrors the default
// host set in package main without importing it.
func testConfig() Config {
	return Config{
		Hosts: map[string]struct{}{
			"home.local.": {},
		},
		TTL:       120,
		LegacyTTL: 10,
	}
}

// newQuery builds a multicast query carrying the given questions.
func newQuery(questions ...dns.Question) *dns.Msg {
	query := new(dns.Msg)
	query.Id = dns.Id()
	query.Question = questions
	return query
}

// matchCase is one row of the [Config.Match] conformance table.
type matchCase struct {
	name     string
	citation string

	question dns.Question

	wantMatched bool
	wantUnicast bool
	// wantClass is the class the matched question must carry. It differs from
	// question.Qclass only for QU questions, whose top bit is stripped.
	wantClass uint16
}

// TestConfigMatch covers question selection for the responder.
//
// It must be authoritative about names in [Config.Hosts] only, and must react
// to the top bit of qclass per RFC 6762 §5.4 and §18.12 without losing the
// caller's original class.
func TestConfigMatch(t *testing.T) {
	const (
		citeQU     = "RFC 6762 §5.4: the top bit of qclass indicates the querier will accept a unicast reply"
		citeQClass = "RFC 6762 §18.12: the top bit of the qclass field in a query indicates unicast responses are preferred"
		citeName   = "RFC 6762 §3: a responder answers only for names it is authoritative for"
	)

	cfg := testConfig()
	tests := []matchCase{
		{
			name:        "A record for a configured name matches",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
			wantMatched: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "name comparison is case insensitive",
			citation:    citeName,
			question:    dns.Question{Name: "HOME.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
			wantMatched: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "unconfigured name is ignored",
			citation:    citeName,
			question:    dns.Question{Name: "other.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
			wantMatched: false,
		},
		{
			name:        "ANY query for a configured name matches",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeANY, Qclass: dns.ClassINET},
			wantMatched: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "QU bit requests unicast",
			citation:    citeQU,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000},
			wantMatched: true,
			wantUnicast: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "QM question does not request unicast",
			citation:    citeQU,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
			wantMatched: true,
			wantUnicast: false,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "QU bit is stripped from the matched class",
			citation:    citeQClass,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000},
			wantMatched: true,
			wantUnicast: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "AAAA query for a configured name matches",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET},
			wantMatched: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "AAAA name comparison is case insensitive",
			citation:    citeName,
			question:    dns.Question{Name: "HOME.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET},
			wantMatched: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "AAAA QU question requests unicast",
			citation:    citeQU,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET | 0x8000},
			wantMatched: true,
			wantUnicast: true,
			wantClass:   dns.ClassINET,
		},
		{
			name:        "AAAA query for an unconfigured name is ignored",
			citation:    citeName,
			question:    dns.Question{Name: "other.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET},
			wantMatched: false,
		},
		{
			name:        "SRV query is not answered",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeSRV, Qclass: dns.ClassINET},
			wantMatched: false,
		},
		{
			name:        "PTR query is not answered",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypePTR, Qclass: dns.ClassINET},
			wantMatched: false,
		},
		{
			name:        "non-IN class is not answered",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassCHAOS},
			wantMatched: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rfctest.Require(t, tt.citation)

			query := newQuery(tt.question)

			m := cfg.Match(query)

			if gotMatched := len(m.Matched) == 1; gotMatched != tt.wantMatched {
				t.Fatalf("matched = %v, want %v (%s)", gotMatched, tt.wantMatched, tt.citation)
			}

			if !tt.wantMatched {
				if m.Unicast {
					t.Errorf("unicast = true for an unmatched question")
				}

				return
			}

			if m.Unicast != tt.wantUnicast {
				t.Errorf("unicast = %v, want %v (%s)", m.Unicast, tt.wantUnicast, tt.citation)
			}

			if got := m.Matched[0].Qclass; got != tt.wantClass {
				t.Errorf("matched class = %#04x, want %#04x", got, tt.wantClass)
			}

			if got := m.Matched[0].Qclass & 0x8000; got != 0 {
				t.Errorf("QU bit still set on matched question: class = %#04x", m.Matched[0].Qclass)
			}
		})
	}
}

// TestBuildResponse_RFC_6_7_EchoesQuestionUnmutated is the real red step for
// nic-mdns-jiu.
//
// RFC 6762 §6.7 requires a legacy unicast response to repeat the question
// given in the query. Match returns the class with the QU bit stripped, and
// BuildResponse echoes the received slice verbatim, so a QU query is answered
// with an unmutated question. The assertion is on the packed bytes so it
// cannot pass for a vacuous reason: it compares the decoded response Question
// section against the query the caller actually received.
func TestBuildResponse_RFC_6_7_EchoesQuestionUnmutated(t *testing.T) {
	const citation = "RFC 6762 §6.7: a legacy unicast response MUST repeat the query ID and the question given in the query message"

	rfctest.Require(t, citation)

	original := dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000}
	query := newQuery(original)

	cfg := testConfig()
	m := cfg.Match(query)
	resp := cfg.BuildResponse(query, m, net.ParseIP("192.168.1.10").To4(), true)

	packed, err := resp.Pack()
	if err != nil {
		t.Fatalf("pack response: %v", err)
	}

	decoded := new(dns.Msg)
	if err := decoded.Unpack(packed); err != nil {
		t.Fatalf("unpack response: %v", err)
	}

	if len(decoded.Question) != 1 {
		t.Fatalf("response Question section has %d entries, want 1 (%s)", len(decoded.Question), citation)
	}

	if got := decoded.Question[0]; got != original {
		t.Errorf("echoed question = %+v, want %+v (%s)", got, original, citation)
	}
}

// TestBuildResponse_RFC_18_7_RA ensures [Config.BuildResponse] transmits RA=0.
func TestBuildResponse_RFC_18_7_RA(t *testing.T) {
	const citation = "RFC 6762 §18.7: the Recursion Available bit MUST be zero on transmission"

	endpoint := net.ParseIP("192.168.1.10").To4()

	tests := []struct {
		name   string
		legacy bool
	}{
		{name: "multicast shape", legacy: false},
		{name: "legacy unicast shape", legacy: true},
	}

	cfg := testConfig()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rfctest.Require(t, citation)

			query := newQuery(dns.Question{
				Name:   "home.local.",
				Qtype:  dns.TypeA,
				Qclass: dns.ClassINET,
			})
			query.RecursionDesired = true

			m := cfg.Match(query)
			resp := cfg.BuildResponse(query, m, endpoint, tt.legacy)

			if resp.RecursionAvailable {
				t.Errorf("RA = true, MUST be false (%s)", citation)
			}
		})
	}
}

// wantRecord is the shape one answer must have in a [Config.BuildResponse] reply.
type wantRecord struct {
	rrtype     uint16
	ttl        uint32
	cacheFlush bool
}

// TestBuildResponse_Answers covers the record set [Config.BuildResponse]
// emits for each question type, in both response shapes.
//
// An IPv4-only responder is authoritative for the name, so RFC 6762 §6.1
// requires it to answer an AAAA query with an NSEC record asserting that no
// AAAA record exists. The bitmap must carry only A, because §6.1 also says a
// synthesized NSEC record MUST NOT have the NSEC bit set. An ANY query must
// return every record the name has (§6.5), which is the same A plus NSEC pair.
func TestBuildResponse_Answers(t *testing.T) {
	const (
		citeNegative = "RFC 6762 §6.1: a responder MUST respond asserting the nonexistence of that record using a DNS NSEC record"
		citeNoNSEC   = "RFC 6762 §6.1: Multicast DNS NSEC records MUST NOT have the NSEC bit set in the Type Bit Map"
		citeANY      = "RFC 6762 §6.5: a Multicast DNS responder MUST respond with *ALL* of its records that match the query"
		citeFlush    = "RFC 6762 §10.2: the cache-flush bit MUST NOT be set in any resource records in a legacy unicast response"
	)

	cfg := testConfig()
	tests := []struct {
		name     string
		citation string
		qtype    uint16
		legacy   bool
		// want is the ordered record set the reply must carry.
		want []wantRecord
	}{
		{
			name:     "A query returns only the A record, multicast shape",
			citation: citeANY,
			qtype:    dns.TypeA,
			legacy:   false,
			want:     []wantRecord{{dns.TypeA, cfg.TTL, true}},
		},
		{
			name:     "A query returns only the A record, legacy shape",
			citation: citeFlush,
			qtype:    dns.TypeA,
			legacy:   true,
			want:     []wantRecord{{dns.TypeA, cfg.LegacyTTL, false}},
		},
		{
			name:     "AAAA query returns an NSEC record, multicast shape",
			citation: citeNegative,
			qtype:    dns.TypeAAAA,
			legacy:   false,
			want:     []wantRecord{{dns.TypeNSEC, cfg.TTL, true}},
		},
		{
			name:     "AAAA query returns an NSEC record, legacy shape",
			citation: citeFlush,
			qtype:    dns.TypeAAAA,
			legacy:   true,
			want:     []wantRecord{{dns.TypeNSEC, cfg.LegacyTTL, false}},
		},
		{
			name:     "ANY query returns every record the name has",
			citation: citeANY,
			qtype:    dns.TypeANY,
			legacy:   false,
			want:     []wantRecord{{dns.TypeA, cfg.TTL, true}, {dns.TypeNSEC, cfg.TTL, true}},
		},
		{
			name:     "ANY query returns every record, legacy shape",
			citation: citeANY,
			qtype:    dns.TypeANY,
			legacy:   true,
			want:     []wantRecord{{dns.TypeA, cfg.LegacyTTL, false}, {dns.TypeNSEC, cfg.LegacyTTL, false}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rfctest.Require(t, tt.citation)

			question := dns.Question{Name: "home.local.", Qtype: tt.qtype, Qclass: dns.ClassINET}
			query := newQuery(question)
			m := cfg.Match(query)
			if len(m.Matched) != 1 {
				t.Fatalf("matched %d questions, want 1", len(m.Matched))
			}

			resp := cfg.BuildResponse(query, m, net.ParseIP("192.168.1.10").To4(), tt.legacy)

			packed, err := resp.Pack()
			if err != nil {
				t.Fatalf("pack response: %v", err)
			}

			decoded := new(dns.Msg)
			if err := decoded.Unpack(packed); err != nil {
				t.Fatalf("unpack response: %v", err)
			}

			if len(decoded.Answer) != len(tt.want) {
				t.Fatalf("answer count = %d, want %d: %v (%s)",
					len(decoded.Answer), len(tt.want), decoded.Answer, tt.citation)
			}

			for i, want := range tt.want {
				rr := decoded.Answer[i]
				if got := rr.Header().Rrtype; got != want.rrtype {
					t.Errorf("answer[%d] type = %d, want %d (%s)", i, got, want.rrtype, tt.citation)
				}
				if got := rr.Header().Ttl; got != want.ttl {
					t.Errorf("answer[%d] TTL = %d, want %d", i, got, want.ttl)
				}
				if got := rr.Header().Class&0x8000 != 0; got != want.cacheFlush {
					t.Errorf("answer[%d] cache-flush = %v, want %v (%s)", i, got, want.cacheFlush, tt.citation)
				}
				if got := rr.Header().Name; got != "home.local." {
					t.Errorf("answer[%d] name = %q, want home.local.", i, got)
				}

				nsec, ok := rr.(*dns.NSEC)
				if !ok {
					if rr.Header().Rrtype == dns.TypeNSEC {
						t.Errorf("answer[%d] decoded as %T, want *dns.NSEC", i, rr)
					}
					continue
				}

				// A record for home.local. and nothing else: no AAAA, and no
				// NSEC bit either (that bit distinguishes a synthesized record).
				if len(nsec.TypeBitMap) != 1 || nsec.TypeBitMap[0] != dns.TypeA {
					t.Errorf("answer[%d] TypeBitMap = %v, want [%d] (%s)",
						i, nsec.TypeBitMap, dns.TypeA, citeNoNSEC)
				}
				if got := nsec.NextDomain; got != "home.local." {
					t.Errorf("answer[%d] NSEC NextDomain = %q, want home.local.", i, got)
				}
			}
		})
	}
}

// TestConfigHostsAreCanonical guards [Config.Hosts] keys.
//
// Config.Match compares against the name [dns.Msg.Unpack] produces, which
// always ends in a dot, and lowercases the question name. A key that omits
// the trailing dot or is uppercase can therefore never be matched, so every
// key is checked here directly.
func TestConfigHostsAreCanonical(t *testing.T) {
	cfg := testConfig()
	if len(cfg.Hosts) == 0 {
		t.Fatal("Hosts is empty")
	}
	for name := range cfg.Hosts {
		if !strings.HasSuffix(name, ".") || strings.ToLower(name) != name {
			t.Errorf("Hosts key %q is not a lowercase FQDN with a trailing dot", name)
		}
	}
}

// TestConfigMatch_ReceivedIsUnmutated pins that Match never rewrites the
// caller's questions: Received must be byte-for-byte the input.
func TestConfigMatch_ReceivedIsUnmutated(t *testing.T) {
	cfg := testConfig()
	in := dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000}
	query := newQuery(in)

	m := cfg.Match(query)

	if len(m.Received) != 1 || m.Received[0] != in {
		t.Fatalf("Received = %+v, want [%+v]", m.Received, in)
	}
	if m.Matched[0].Qclass != dns.ClassINET {
		t.Fatalf("Matched[0].Qclass = %#04x, want %#04x", m.Matched[0].Qclass, dns.ClassINET)
	}
}
