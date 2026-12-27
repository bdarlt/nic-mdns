// Package rfctest holds the RFC 6762 clause index shared by the test
// binaries of this repo.
//
// A conformance test row cites a clause and the harness checks that the
// citation is in Index. Because internal/mdns and package main are separate
// test binaries, the index lives here rather than in either one.
package rfctest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Index lists every RFC 6762 clause a test asserts against.
//
// It is a static declaration, not a runtime registry, so Check can validate
// it without depending on test execution order.
var Index = []string{
	"RFC 6762 §3: a responder answers only for names it is authoritative for",
	"RFC 6762 §5.4: the top bit of qclass indicates the querier will accept a unicast reply",
	"RFC 6762 §5.4: a responder SHOULD usually respond with a unicast packet directed back to the querier",
	"RFC 6762 §6.1: a responder MUST respond asserting the nonexistence of that record using a DNS NSEC record",
	"RFC 6762 §6.1: Multicast DNS NSEC records MUST NOT have the NSEC bit set in the Type Bit Map",
	"RFC 6762 §6.5: a Multicast DNS responder MUST respond with *ALL* of its records that match the query",
	"RFC 6762 §6: Multicast DNS responses MUST NOT contain any questions in the Question Section",
	"RFC 6762 §6.7: a legacy unicast response MUST repeat the query ID and the question given in the query message",
	"RFC 6762 §6.7: a legacy unicast response MUST be sent directly back to the querier via unicast",
	"RFC 6762 §10.2: the cache-flush bit MUST NOT be set in any resource records in a legacy unicast response",
	"RFC 6762 §18.7: the Recursion Available bit MUST be zero on transmission",
	"RFC 6762 §18.12: the top bit of the qclass field in a query indicates unicast responses are preferred",
}

// Check reports the first indexed clause that lacks a section reference or an
// explicit MUST/SHOULD/MAY keyword.
func Check() error {
	if len(Index) == 0 {
		return errors.New("no conformance cases registered")
	}

	for _, citation := range Index {
		if !strings.Contains(citation, "§") {
			return fmt.Errorf("clause is not cited to an RFC section: %q", citation)
		}

		if !strings.Contains(citation, "MUST") &&
			!strings.Contains(citation, "SHOULD") &&
			!strings.Contains(citation, "MAY") {
			return fmt.Errorf("clause states no requirement level: %q", citation)
		}
	}

	return nil
}

// Require fails the test unless citation is declared in [Index]. This keeps
// the index and the tables from drifting apart: adding a case without
// indexing its clause fails the test.
func Require(t *testing.T, citation string) {
	t.Helper()

	if !strings.Contains(citation, "§") {
		t.Fatalf("case is not cited to an RFC section: %q", citation)
	}

	if slices.Contains(Index, citation) {
		return
	}

	t.Fatalf("case cites a clause absent from Index: %q", citation)
}
