//go:build linux

package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"nic-mdns/internal/mdns"
	"nic-mdns/internal/rfctest"
	"strings"
	"testing"

	"github.com/miekg/dns"
	"golang.org/x/sys/unix"
)

// writeCall is one reply the fake writer recorded.
type writeCall struct {
	addr    *net.UDPAddr
	payload []byte
}

// fakeWriter records writes instead of sending them.
type fakeWriter struct {
	calls []writeCall
	err   error
}

func (f *fakeWriter) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.calls = append(f.calls, writeCall{addr: addr, payload: append([]byte(nil), b...)})
	return len(b), nil
}

// captureLogs swaps the default slog logger for one that writes to a buffer
// for the duration of the test, returning the buffer.
func captureLogs(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// handlerConfig is the config the handler tests run against.
func handlerConfig() config {
	return config{
		interfaces: []string{"eth0"},
		mdns: mdns.Config{
			Hosts:     map[string]struct{}{"home.local.": {}},
			TTL:       120,
			LegacyTTL: 10,
		},
	}
}

const (
	handlerIfname = "eth0"
	handlerIP     = "192.168.1.10"
	handlerPort   = 5353
)

var (
	handlerDst = &net.UDPAddr{IP: net.ParseIP("224.0.0.251"), Port: 5353}
	handlerSrc = &net.UDPAddr{IP: net.ParseIP("192.168.1.50"), Port: 65432}
)

// queryPacket packs a single-question query with the given id and question.
func queryPacket(t *testing.T, id uint16, q dns.Question) []byte {
	t.Helper()
	m := new(dns.Msg)
	m.Id = id
	m.Question = []dns.Question{q}
	p, err := m.Pack()
	if err != nil {
		t.Fatalf("pack query: %v", err)
	}
	return p
}

// TestHandleDatagram covers the per-datagram decision table.
func TestHandleDatagram(t *testing.T) {
	const (
		citeName     = "RFC 6762 §3: a responder answers only for names it is authoritative for"
		citeQU       = "RFC 6762 §5.4: the top bit of qclass indicates the querier will accept a unicast reply"
		citeUnicast  = "RFC 6762 §5.4: a responder SHOULD usually respond with a unicast packet directed back to the querier"
		citeLegacy   = "RFC 6762 §6.7: a legacy unicast response MUST be sent directly back to the querier via unicast"
		citeEcho     = "RFC 6762 §6.7: a legacy unicast response MUST repeat the query ID and the question given in the query message"
		citeNoQ      = "RFC 6762 §6: Multicast DNS responses MUST NOT contain any questions in the Question Section"
		citeFlush    = "RFC 6762 §10.2: the cache-flush bit MUST NOT be set in any resource records in a legacy unicast response"
		citeNegative = "RFC 6762 §6.1: a responder MUST respond asserting the nonexistence of that record using a DNS NSEC record"
		citeANY      = "RFC 6762 §6.5: a Multicast DNS responder MUST respond with *ALL* of its records that match the query"
	)

	ipOfOK := func(string) (net.IP, error) { return net.ParseIP(handlerIP).To4(), nil }
	ipOfErr := func(string) (net.IP, error) { return nil, errors.New("no IPv4") }
	ipOfNil := func(string) (net.IP, error) { return nil, nil }

	tests := []struct {
		name     string
		citation string

		packet  []byte
		src     *net.UDPAddr
		flags   int
		ipOf    interfaceIPFunc
		writeER error

		wantTo     *net.UDPAddr
		checkReply func(t *testing.T, resp *dns.Msg, raw []byte)
	}{
		{
			name:   "truncated datagram is dropped",
			packet: queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:    handlerSrc,
			flags:  unix.MSG_TRUNC,
			ipOf:   ipOfOK,
		},
		{
			name:   "malformed packet is dropped",
			packet: []byte{0xde, 0xad, 0xbe, 0xef, 0x01, 0x02},
			src:    handlerSrc,
			ipOf:   ipOfOK,
		},
		{
			name:   "response packet is ignored",
			packet: responseQueryPacket(t),
			src:    handlerSrc,
			ipOf:   ipOfOK,
		},
		{
			name:     "unconfigured name is ignored",
			citation: citeName,
			packet:   queryPacket(t, 1, dns.Question{Name: "other.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:      handlerSrc,
			ipOf:     ipOfOK,
		},
		{
			name:   "no IPv4 on interface is skipped",
			packet: queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:    handlerSrc,
			ipOf:   ipOfErr,
		},
		{
			name:   "ipOf returns nil,nil is skipped",
			packet: queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:    handlerSrc,
			ipOf:   ipOfNil,
		},
		{
			name:     "legacy query gets a legacy unicast reply to src",
			citation: citeLegacy,
			packet:   queryPacket(t, 0x4242, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:      handlerSrc,
			ipOf:     ipOfOK,
			wantTo:   handlerSrc,
			checkReply: func(t *testing.T, resp *dns.Msg, raw []byte) {
				t.Helper()
				if resp.Id != 0x4242 {
					t.Errorf("ID = %#x, want 0x4242 (%s)", resp.Id, citeEcho)
				}
				if len(resp.Question) != 1 || resp.Question[0].Name != "home.local." {
					t.Errorf("Question = %+v, want [home.local.] (%s)", resp.Question, citeEcho)
				}
				if len(resp.Answer) != 1 {
					t.Fatalf("answers = %d, want 1", len(resp.Answer))
				}
				rr := resp.Answer[0]
				if rr.Header().Ttl > 10 {
					t.Errorf("TTL = %d, want <= 10", rr.Header().Ttl)
				}
				if rr.Header().Class&0x8000 != 0 {
					t.Errorf("cache-flush set in legacy reply (%s)", citeFlush)
				}
			},
		},
		{
			name:     "mDNS query from port 5353 gets a multicast reply to dst",
			citation: citeNoQ,
			packet:   queryPacket(t, 0, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:      &net.UDPAddr{IP: handlerSrc.IP, Port: handlerPort},
			ipOf:     ipOfOK,
			wantTo:   handlerDst,
			checkReply: func(t *testing.T, resp *dns.Msg, raw []byte) {
				t.Helper()
				if resp.Id != 0 {
					t.Errorf("ID = %#x, want 0", resp.Id)
				}
				if len(resp.Question) != 0 {
					t.Errorf("Question = %+v, want none (%s)", resp.Question, citeNoQ)
				}
				if len(resp.Answer) != 1 {
					t.Fatalf("answers = %d, want 1", len(resp.Answer))
				}
				rr := resp.Answer[0]
				if rr.Header().Class&0x8000 == 0 {
					t.Errorf("cache-flush not set in multicast reply")
				}
				if rr.Header().Ttl != 120 {
					t.Errorf("TTL = %d, want 120", rr.Header().Ttl)
				}
			},
		},
		{
			name:     "QU query from port 5353 is unicast to src with multicast shape",
			citation: citeQU,
			packet:   queryPacket(t, 0x4245, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000}),
			src:      &net.UDPAddr{IP: handlerSrc.IP, Port: handlerPort},
			ipOf:     ipOfOK,
			wantTo:   &net.UDPAddr{IP: handlerSrc.IP, Port: handlerPort},
			checkReply: func(t *testing.T, resp *dns.Msg, raw []byte) {
				t.Helper()
				if len(resp.Answer) != 1 {
					t.Fatalf("answers = %d, want 1", len(resp.Answer))
				}
				if resp.Answer[0].Header().Class&0x8000 == 0 {
					t.Errorf("QU reply must keep cache-flush (multicast shape)")
				}
				if resp.Id != 0 || len(resp.Question) != 0 {
					t.Errorf("QU reply must be multicast shape: ID=%#x questions=%d", resp.Id, len(resp.Question))
				}
			},
		},
		{
			name:     "AAAA query gets an NSEC negative answer",
			citation: citeNegative,
			packet:   queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET}),
			src:      handlerSrc,
			ipOf:     ipOfOK,
			wantTo:   handlerSrc,
			checkReply: func(t *testing.T, resp *dns.Msg, raw []byte) {
				t.Helper()
				if len(resp.Answer) != 1 {
					t.Fatalf("answers = %d, want 1", len(resp.Answer))
				}
				nsec, ok := resp.Answer[0].(*dns.NSEC)
				if !ok {
					t.Fatalf("answer = %T, want *dns.NSEC", resp.Answer[0])
				}
				if len(nsec.TypeBitMap) != 1 || nsec.TypeBitMap[0] != dns.TypeA {
					t.Errorf("TypeBitMap = %v, want [A]", nsec.TypeBitMap)
				}
			},
		},
		{
			name:    "write failure does not panic",
			packet:  queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}),
			src:     handlerSrc,
			ipOf:    ipOfOK,
			writeER: errors.New("write boom"),
		},
		{
			name:   "zero questions is ignored",
			packet: zeroQuestionPacket(t),
			src:    handlerSrc,
			ipOf:   ipOfOK,
		},
		{
			name:   "qclass nor IN nor ANY is ignored",
			packet: queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassCHAOS}),
			src:    handlerSrc,
			ipOf:   ipOfOK,
		},
		{
			name:   "QU bit with non-IN class is ignored",
			packet: queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassCHAOS | 0x8000}),
			src:    handlerSrc,
			ipOf:   ipOfOK,
		},
	}

	cfg := handlerConfig()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.citation != "" {
				rfctest.Require(t, tt.citation)
			}

			w := &fakeWriter{err: tt.writeER}
			l := &listener{
				cfg:    cfg,
				ifname: handlerIfname,
				dst:    handlerDst,
				ipOf:   tt.ipOf,
			}

			l.handle(w, tt.src, tt.packet, tt.flags)

			if tt.wantTo == nil {
				if len(w.calls) != 0 {
					t.Fatalf("wrote %d replies, want 0", len(w.calls))
				}
				return
			}

			if len(w.calls) != 1 {
				t.Fatalf("wrote %d replies, want 1", len(w.calls))
			}
			call := w.calls[0]
			if tt.wantTo != nil && (call.addr.IP.String() != tt.wantTo.IP.String() || call.addr.Port != tt.wantTo.Port) {
				t.Errorf("reply to %v, want %v", call.addr, tt.wantTo)
			}
			resp := new(dns.Msg)
			if err := resp.Unpack(call.payload); err != nil {
				t.Fatalf("unpack reply: %v", err)
			}
			if !resp.Response || !resp.Authoritative {
				t.Errorf("reply is not an authoritative response")
			}
			if tt.checkReply != nil {
				tt.checkReply(t, resp, call.payload)
			}
		})
	}
}

func responseQueryPacket(t *testing.T) []byte {
	t.Helper()
	m := new(dns.Msg)
	m.Response = true
	m.Question = []dns.Question{{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}}
	p, err := m.Pack()
	if err != nil {
		t.Fatalf("pack response: %v", err)
	}
	return p
}

func zeroQuestionPacket(t *testing.T) []byte {
	t.Helper()
	m := new(dns.Msg)
	m.Id = 1
	p, err := m.Pack()
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	return p
}

// TestHandleDatagram_MSGTRUNCLogs asserts the truncation branch is diagnosed
// as truncation and not as a malformed packet (ADR-015).
func TestHandleDatagram_MSGTRUNCLogs(t *testing.T) {
	buf := captureLogs(t, slog.LevelDebug)

	cfg := handlerConfig()
	w := &fakeWriter{}
	l := &listener{
		cfg:    cfg,
		ifname: handlerIfname,
		dst:    handlerDst,
		ipOf:   func(string) (net.IP, error) { return net.ParseIP(handlerIP).To4(), nil },
	}
	l.handle(w, handlerSrc, queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}), unix.MSG_TRUNC)

	out := buf.String()
	if !strings.Contains(out, `msg="truncated datagram dropped"`) {
		t.Errorf("log missing truncated datagram line:\n%s", out)
	}
	if strings.Contains(out, `msg="malformed packet"`) {
		t.Errorf("truncated datagram was reported as malformed:\n%s", out)
	}
	if len(w.calls) != 0 {
		t.Errorf("truncated datagram produced %d writes, want 0", len(w.calls))
	}
}

// TestHandleDatagram_NameNotConfiguredLogs pins the debug line moved out of
// the pure package: same message and field, emitted for an unknown name.
func TestHandleDatagram_NameNotConfiguredLogs(t *testing.T) {
	buf := captureLogs(t, slog.LevelDebug)

	cfg := handlerConfig()
	w := &fakeWriter{}
	l := &listener{
		cfg:    cfg,
		ifname: handlerIfname,
		dst:    handlerDst,
		ipOf:   func(string) (net.IP, error) { return net.ParseIP(handlerIP).To4(), nil },
	}
	l.handle(w, handlerSrc, queryPacket(t, 1, dns.Question{Name: "Other.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}), 0)

	out := buf.String()
	if !strings.Contains(out, `msg="name not configured" name=other.local.`) {
		t.Errorf("log missing name not configured line:\n%s", out)
	}
}

// TestHandleDatagram_ANY covers the ANY query returning every record.
func TestHandleDatagram_ANY(t *testing.T) {
	const citeANY = "RFC 6762 §6.5: a Multicast DNS responder MUST respond with *ALL* of its records that match the query"
	rfctest.Require(t, citeANY)

	cfg := handlerConfig()
	w := &fakeWriter{}
	l := &listener{
		cfg:    cfg,
		ifname: handlerIfname,
		dst:    handlerDst,
		ipOf:   func(string) (net.IP, error) { return net.ParseIP(handlerIP).To4(), nil },
	}
	l.handle(w, handlerSrc, queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeANY, Qclass: dns.ClassINET}), 0)

	if len(w.calls) != 1 {
		t.Fatalf("wrote %d replies, want 1", len(w.calls))
	}
	resp := new(dns.Msg)
	if err := resp.Unpack(w.calls[0].payload); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if len(resp.Answer) != 2 {
		t.Fatalf("answers = %d, want 2 (%v)", len(resp.Answer), resp.Answer)
	}
}

// TestHandleDatagram_TwoQuestionsOneQU documents ADR-016's known gap: the QU
// bit is a single bool across all questions, so a mixed message goes unicast.
func TestHandleDatagram_TwoQuestionsOneQU(t *testing.T) {
	cfg := handlerConfig()
	w := &fakeWriter{}
	l := &listener{
		cfg:    cfg,
		ifname: handlerIfname,
		dst:    handlerDst,
		ipOf:   func(string) (net.IP, error) { return net.ParseIP(handlerIP).To4(), nil },
	}
	m := new(dns.Msg)
	m.Id = 0
	m.Question = []dns.Question{
		{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
		{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000},
	}
	p, err := m.Pack()
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	l.handle(w, &net.UDPAddr{IP: handlerSrc.IP, Port: handlerPort}, p, 0)

	if len(w.calls) != 1 {
		t.Fatalf("wrote %d replies, want 1", len(w.calls))
	}
	if got := w.calls[0].addr; got.Port != handlerPort || !got.IP.Equal(handlerSrc.IP) {
		t.Errorf("mixed QU message went to %v, want unicast to %v", got, handlerSrc)
	}
}

// TestHandleDatagram_LeadingDotAndNoTrailingDot pins that names that differ
// TestHandleDatagram_LeadingDotNameIsUnconfigured pins that a name that is
// not exactly a configured key (here with a leading empty label) is treated
// as unconfigured. The name cannot be packed by miekg/dns, so it is built as
// raw wire bytes.
func TestHandleDatagram_LeadingDotNameIsUnconfigured(t *testing.T) {
	cfg := handlerConfig()
	w := &fakeWriter{}
	l := &listener{
		cfg:    cfg,
		ifname: handlerIfname,
		dst:    handlerDst,
		ipOf:   func(string) (net.IP, error) { return net.ParseIP(handlerIP).To4(), nil },
	}

	// Header: ID=1, QDCOUNT=1. Question: empty label, then "home", "local",
	// root; type A, class IN.
	pkt := []byte{
		0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00,
		0x04, 'h', 'o', 'm', 'e',
		0x05, 'l', 'o', 'c', 'a', 'l',
		0x00,
		0x00, 0x01, 0x00, 0x01,
	}
	l.handle(w, handlerSrc, pkt, 0)
	if len(w.calls) != 0 {
		t.Errorf("leading-dot name produced %d writes, want 0", len(w.calls))
	}
}

// TestHandleDatagram_FreeFunction exercises the free-function form directly.
// It uses the real getInterfaceIPv4, so it only asserts that an unknown
// interface produces no write (no IPv4), which is the no-IPv4 path.
func TestHandleDatagram_FreeFunction(t *testing.T) {
	w := &fakeWriter{}
	handleDatagram(handlerConfig(), w, "nosuchif0", handlerDst, handlerSrc,
		queryPacket(t, 1, dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}), 0)
	if len(w.calls) != 0 {
		t.Fatalf("wrote %d replies, want 0", len(w.calls))
	}
}
