//go:build linux

package main

import (
	"net"
	"testing"

	"github.com/miekg/dns"
)

// matchCase is one row of the [matchQuestions] conformance table.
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

// TestMatchQuestions covers question selection for the responder.
//
// The function must be authoritative about names in [vhosts] only, and must
// react to the top bit of qclass per RFC 6762 §5.4 and §18.12 without losing
// the caller's original class.
func TestMatchQuestions(t *testing.T) {
	const (
		citeQU     = "RFC 6762 §5.4: the top bit of qclass indicates the querier will accept a unicast reply"
		citeQClass = "RFC 6762 §18.12: the top bit of the qclass field in a query indicates unicast responses are preferred"
		citeName   = "RFC 6762 §3: a responder answers only for names it is authoritative for"
	)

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
			name:        "AAAA query is not answered",
			citation:    citeName,
			question:    dns.Question{Name: "home.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET},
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
			requireCitation(t, tt.citation)

			query := newQuery(tt.question)

			_, matched, unicast := matchQuestions(query)

			if gotMatched := len(matched) == 1; gotMatched != tt.wantMatched {
				t.Fatalf("matched = %v, want %v (%s)", gotMatched, tt.wantMatched, tt.citation)
			}

			if !tt.wantMatched {
				if unicast {
					t.Errorf("unicast = true for an unmatched question")
				}

				return
			}

			if unicast != tt.wantUnicast {
				t.Errorf("unicast = %v, want %v (%s)", unicast, tt.wantUnicast, tt.citation)
			}

			if got := matched[0].Qclass; got != tt.wantClass {
				t.Errorf("matched class = %#04x, want %#04x", got, tt.wantClass)
			}

			if got := matched[0].Qclass & 0x8000; got != 0 {
				t.Errorf("QU bit still set on matched question: class = %#04x", matched[0].Qclass)
			}
		})
	}
}

// TestBuildResponse_RFC_6_7_EchoesQuestionUnmutated is the real red step for
// nic-mdns-jiu.
//
// RFC 6762 §6.7 requires a legacy unicast response to repeat the question
// given in the query. matchQuestions returns the class with the QU bit
// stripped, and buildResponse echoes that slice verbatim, so a QU query is
// answered with a mutated question. The assertion is on the packed bytes so it
// cannot pass for a vacuous reason: it compares the decoded response Question
// section against the query the caller actually received.
func TestBuildResponse_RFC_6_7_EchoesQuestionUnmutated(t *testing.T) {
	const citation = "RFC 6762 §6.7: a legacy unicast response MUST repeat the query ID and the question given in the query message"

	requireCitation(t, citation)

	original := dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000}
	query := newQuery(original)

	originalQ, matched, _ := matchQuestions(query)
	resp := buildResponse(query, originalQ, matched, net.ParseIP("192.168.1.10").To4(), true)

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

// TestBuildResponse_RFC_18_7_RA ensures [buildResponse] transmits RA=0.
func TestBuildResponse_RFC_18_7_RA(t *testing.T) {
	const citation = "RFC 6762 §18.7: the Recursion Available bit MUST be zero on transmission"

	endpoint := net.ParseIP("192.168.1.10").To4()

	tests := []conformanceCase[bool]{
		{name: "multicast shape", citation: citation, input: false},
		{name: "legacy unicast shape", citation: citation, input: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireCitation(t, tt.citation)

			query := newQuery(dns.Question{
				Name:   "home.local.",
				Qtype:  dns.TypeA,
				Qclass: dns.ClassINET,
			})
			query.RecursionDesired = true

			resp := buildResponse(query, query.Question, query.Question, endpoint, tt.input)

			if resp.RecursionAvailable {
				t.Errorf("RA = true, MUST be false (%s)", tt.citation)
			}
		})
	}
}

// newQuery builds a multicast query carrying the given questions.
func newQuery(questions ...dns.Question) *dns.Msg {
	return &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id: dns.Id(),
		},
		Question: questions,
	}
}
