//go:build linux

// Package mdns shapes the DNS replies a nic-mdns responder sends for a
// received query. It holds no sockets, no interface lookup and no globals:
// every input, including the configured host names and TTLs, is passed in.
//
// Why this pure package carries the linux tag: the rest of the repo is
// Linux-only and the integration suite runs in a Linux container, so every
// file follows the same rule. It has no Linux-only imports; the tag can be
// dropped from both files of this package if a host test ever needs it.
// See docs/adl/019-mdns-linux-tag.md.
package mdns

import (
	"net"
	"strings"

	"github.com/miekg/dns"
)

// Config is the single owner of the names and TTLs the responder answers
// with.
//
// Hosts is the set of lowercase fully-qualified host names (with a trailing
// dot) this responder is authoritative for. A key that is not lowercase or
// does not end in "." can never match a query, because Match compares against
// strings.ToLower(q.Name) and [dns.Msg.Unpack] always produces a trailing dot.
type Config struct {
	Hosts     map[string]struct{}
	TTL       uint32
	LegacyTTL uint32
}

// Match is the result of matching a query's questions against [Config].
type Match struct {
	// Received holds the questions exactly as the query carried them, echoed
	// verbatim in a legacy unicast reply (RFC 6762 §6.7).
	Received []dns.Question
	// Matched holds the matched questions with the QU bit cleared, which is
	// what BuildResponse uses to generate answers.
	Matched []dns.Question
	// Unicast is true when any question carried the QU bit, meaning the
	// querier will accept a unicast reply (RFC 6762 §5.4).
	Unicast bool
}

// Match returns the questions this responder will answer, with the QU bit
// cleared on a copy, plus whether any of them requested a unicast reply.
//
// A question matches when its name is in [Config.Hosts] (compared lowercase),
// its class is IN or ANY, and its type is A, AAAA, or ANY. The caller's
// [dns.Question] values are never mutated.
func (c Config) Match(msg *dns.Msg) Match {
	var m Match
	for _, q := range msg.Question {
		qname := strings.ToLower(q.Name)
		if _, ok := c.Hosts[qname]; !ok {
			continue
		}
		// Top bit of Qclass requests a unicast reply (RFC 6762 section 5.4).
		if q.Qclass&0x8000 != 0 {
			m.Unicast = true
		}

		candidate := q
		// Strip the QU bit on a copy so class comparison sees the real class.
		if candidate.Qclass &= 0x7fff; candidate.Qclass != dns.ClassINET && candidate.Qclass != dns.ClassANY {
			continue
		}
		if candidate.Qtype == dns.TypeA || candidate.Qtype == dns.TypeAAAA ||
			candidate.Qtype == dns.TypeANY {
			m.Received = append(m.Received, q)
			m.Matched = append(m.Matched, candidate)
		}
	}

	return m
}

// BuildResponse builds the reply for the matched questions.
//
// It produces one of the two shapes RFC 6762 requires:
//
//   - multicast shape: ID 0, no Question Section (section 18.1, section 6),
//     cache-flush bit set (section 10.2), TTL [Config.TTL].
//   - legacy unicast shape: repeats the query ID and questions, clears the
//     cache-flush bit, and caps the TTL at [Config.LegacyTTL] (section 6.7).
//
// A QU question from a full mDNS participant is a unicast delivery of the
// multicast shape, not a legacy response: section 5.4 states that unicast
// replies follow the same packet generation rules as multicast replies,
// including the cache-flush bit.
//
// Each matched question contributes the records the name actually has: an A
// record for an A or ANY question, and an NSEC negative answer for an AAAA or
// ANY question (see [nsecNoIPv6]).
func (c Config) BuildResponse(query *dns.Msg, m Match, ip4 net.IP, legacy bool) *dns.Msg {
	resp := new(dns.Msg)
	resp.Response = true
	resp.Opcode = query.Opcode
	resp.Rcode = dns.RcodeSuccess
	resp.Authoritative = true
	// RFC 6762 section 18.7: the Recursion Available bit MUST be zero on
	// transmission. It is deliberately not copied from the query, and
	// RecursionDesired is not copied either (section 18.6).

	class := uint16(dns.ClassINET | 0x8000)
	recordTTL := c.TTL
	if legacy {
		resp.Id = query.Id
		// Echo the questions exactly as received (section 6.7); Matched is
		// normalised and would drop the querier's QU bit.
		resp.Question = m.Received
		class = dns.ClassINET
		recordTTL = min(recordTTL, c.LegacyTTL)
	}
	// Multicast shape: ID 0 and no Question Section.

	// An A question yields one record; an AAAA question yields one NSEC and an
	// ANY question yields both (section 6.5: MUST respond with *ALL* of its
	// records that match the query). One slot per question covers the A and
	// AAAA cases; the ANY case grows by one.
	resp.Answer = make([]dns.RR, 0, len(m.Matched))
	for _, q := range m.Matched {
		if q.Qtype == dns.TypeA || q.Qtype == dns.TypeANY {
			resp.Answer = append(resp.Answer, &dns.A{
				Hdr: dns.RR_Header{
					Name:   q.Name,
					Rrtype: dns.TypeA,
					Class:  class,
					Ttl:    recordTTL,
				},
				A: ip4.To4(),
			})
		}
		if q.Qtype == dns.TypeAAAA || q.Qtype == dns.TypeANY {
			resp.Answer = append(resp.Answer, nsecNoIPv6(q.Name, class, recordTTL))
		}
	}
	return resp
}

// nsecNoIPv6 builds the negative answer RFC 6762 section 6.1 requires for a
// name that has an address record for IPv4 but none for IPv6.
//
// The Type Bit Map lists A and nothing else. Section 6.1 also says a
// synthesized Multicast DNS NSEC record MUST NOT have the NSEC bit set in the
// Type Bit Map, which is how a querier tells it from a conventional signed
// NSEC record. The Next Domain Name field repeats the record's own name, the
// restricted form section 6.1 describes, and the TTL is the caller's so the
// negative cache lifetime matches the address record it stands in for.
func nsecNoIPv6(name string, class uint16, recordTTL uint32) *dns.NSEC {
	return &dns.NSEC{
		Hdr: dns.RR_Header{
			Name:   name,
			Rrtype: dns.TypeNSEC,
			Class:  class,
			Ttl:    recordTTL,
		},
		NextDomain: name,
		TypeBitMap: []uint16{dns.TypeA},
	}
}
