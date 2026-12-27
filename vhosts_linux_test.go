//go:build linux

package main

import (
	"fmt"
	"nic-mdns/internal/mdns"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

// newQuery builds a multicast query carrying the given questions.
func newQuery(questions ...dns.Question) *dns.Msg {
	query := new(dns.Msg)
	query.Id = dns.Id()
	query.Question = questions
	return query
}

// TestVhostsMatch guards the configured [mdns.Config.Hosts] keys themselves.
//
// The pure matching logic lives in internal/mdns; this test checks the actual
// default host set in main, because a key that omits the trailing dot or is
// uppercase can never be matched and that is a configuration typo, not a
// library bug.
func TestVhostsMatch(t *testing.T) {
	cfg := newConfig()
	hosts := cfg.mdns.Hosts
	if len(hosts) == 0 {
		t.Fatal("configured hosts are empty")
	}

	for name := range hosts {
		if !strings.HasSuffix(name, ".") || strings.ToLower(name) != name {
			t.Errorf("host key %q is not a lowercase FQDN with a trailing dot", name)
		}

		for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeANY} {
			for _, spelling := range []string{name, strings.ToUpper(name)} {
				t.Run(fmt.Sprintf("%s/%s/%s", name, dns.TypeToString[qtype], spelling), func(t *testing.T) {
					query := newQuery(dns.Question{Name: spelling, Qtype: qtype, Qclass: dns.ClassINET})

					m := cfg.mdns.Match(query)

					if len(m.Matched) != 1 {
						t.Fatalf("%q type %d matched %d questions, want 1",
							spelling, qtype, len(m.Matched))
					}
				})
			}
		}
	}
}

var _ mdns.Config
