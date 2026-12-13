//go:build linux

package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// conformanceCase is one row of a conformance test table.
//
// Every case mirrors a normative statement in RFC 6762 (docs/rfc6762.txt).
// The citation must name the section and quote the requirement, so a reader
// can check the expected value against the specification instead of against
// [main.go].
type conformanceCase[T any] struct {
	name     string
	citation string
	input    T
}

// citationIndex lists every RFC 6762 clause this package claims to enforce.
//
// It is a static declaration, not a runtime registry, so [TestHarness] can
// validate it without depending on test execution order.
var citationIndex = []string{
	"RFC 6762 §3: a responder answers only for names it is authoritative for",
	"RFC 6762 §5.4: the top bit of qclass indicates the querier will accept a unicast reply",
	"RFC 6762 §6.1: a responder MUST respond asserting the nonexistence of that record using a DNS NSEC record",
	"RFC 6762 §6.1: Multicast DNS NSEC records MUST NOT have the NSEC bit set in the Type Bit Map",
	"RFC 6762 §6.5: a Multicast DNS responder MUST respond with *ALL* of its records that match the query",
	"RFC 6762 §6.7: a legacy unicast response MUST repeat the query ID and the question given in the query message",
	"RFC 6762 §10.2: the cache-flush bit MUST NOT be set in any resource records in a legacy unicast response",
	"RFC 6762 §18.7: the Recursion Available bit MUST be zero on transmission",
	"RFC 6762 §18.12: the top bit of the qclass field in a query indicates unicast responses are preferred",
}

// checkCitations reports the first indexed clause that lacks a section
// reference or an explicit MUST/SHOULD/MAY keyword.
func checkCitations() error {
	if len(citationIndex) == 0 {
		return errors.New("no conformance cases registered")
	}

	for _, citation := range citationIndex {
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

// requireCitation fails the test unless citation is declared in
// [citationIndex]. This keeps the index and the tables from drifting apart:
// adding a case without indexing its clause fails the build.
func requireCitation(t *testing.T, citation string) {
	t.Helper()

	if !strings.Contains(citation, "§") {
		t.Fatalf("case is not cited to an RFC section: %q", citation)
	}

	for _, indexed := range citationIndex {
		if indexed == citation {
			return
		}
	}

	t.Fatalf("case cites a clause absent from citationIndex: %q", citation)
}
