package main

import (
	"net"
	"testing"
)

func TestBuildQuery(t *testing.T) {
	got := buildQuery("home.local.", typeA, false)
	want := []byte{
		0x42, 0x42, // ID
		0x00, 0x00, // no flags
		0x00, 0x01, // one question
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // no other records
		0x04, 'h', 'o', 'm', 'e',
		0x05, 'l', 'o', 'c', 'a', 'l',
		0x00,
		0x00, 0x01, // type A
		0x00, 0x01, // class IN
	}
	if string(got) != string(want) {
		t.Fatalf("query = % x, want % x", got, want)
	}

	qu := buildQuery("home.local.", typeA, true)
	if qu[len(qu)-2] != 0x80 || qu[len(qu)-1] != 0x01 {
		t.Fatalf("QU class = % x, want 80 01", qu[len(qu)-2:])
	}
}

func TestParseLegacyUnicastReply(t *testing.T) {
	msg := []byte{
		0x42, 0x42, // echoed ID
		0x84, 0x00, // response, authoritative
		0x00, 0x01, // one question echoed
		0x00, 0x01, // one answer
		0x00, 0x00, 0x00, 0x00,
		0x04, 'h', 'o', 'm', 'e',
		0x05, 'l', 'o', 'c', 'a', 'l',
		0x00,
		0x00, 0x01, 0x00, 0x01, // question A IN
		0xc0, 0x0c, // answer name points at the question name
		0x00, 0x01, 0x00, 0x01, // type A, class IN without cache-flush
		0x00, 0x00, 0x00, 0x0a, // TTL 10
		0x00, 0x04, // rdlength
		192, 168, 1, 7,
	}

	rep, err := parse(msg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if rep.ID != 0x4242 {
		t.Errorf("ID = %#x, want 0x4242", rep.ID)
	}
	if !rep.AA || rep.TC || rep.RA {
		t.Errorf("flags = AA:%v TC:%v RA:%v, want AA true, TC false, RA false", rep.AA, rep.TC, rep.RA)
	}
	if len(rep.Question) != 1 || rep.Question[0] != "home.local. type=1 class=0x0001" {
		t.Errorf("question = %v", rep.Question)
	}
	if len(rep.Answers) != 1 {
		t.Fatalf("answers = %d, want 1", len(rep.Answers))
	}
	a := rep.Answers[0]
	if a.Name != "home.local." || a.Type != typeA || a.Class != classIN || a.CacheFlush {
		t.Errorf("answer header = %+v", a)
	}
	if a.TTL != 10 {
		t.Errorf("TTL = %d, want 10", a.TTL)
	}
	if a.A != "192.168.1.7" {
		t.Errorf("A = %q, want 192.168.1.7", a.A)
	}
}

func TestParseMulticastShape(t *testing.T) {
	msg := []byte{
		0x00, 0x00, // ID 0
		0x84, 0x00, // response, authoritative
		0x00, 0x00, // no question section
		0x00, 0x01,
		0x00, 0x00, 0x00, 0x00,
		0x04, 'h', 'o', 'm', 'e',
		0x05, 'l', 'o', 'c', 'a', 'l',
		0x00,
		0x00, 0x01, 0x80, 0x01, // type A, class IN with cache-flush
		0x00, 0x00, 0x00, 0x78, // TTL 120
		0x00, 0x04,
		10, 0, 0, 2,
	}

	rep, err := parse(msg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(rep.Question) != 0 {
		t.Errorf("question = %v, want none", rep.Question)
	}
	if len(rep.Answers) != 1 {
		t.Fatalf("answers = %d, want 1", len(rep.Answers))
	}
	a := rep.Answers[0]
	if !a.CacheFlush {
		t.Error("cache-flush bit not decoded")
	}
	if a.TTL != 120 {
		t.Errorf("TTL = %d, want 120", a.TTL)
	}
	if a.A != net.IPv4(10, 0, 0, 2).String() {
		t.Errorf("A = %q", a.A)
	}
}

func TestParseRejectsQuery(t *testing.T) {
	query := buildQuery("home.local.", typeA, false)
	if _, err := parse(query); err == nil {
		t.Fatal("a query was parsed as a response")
	}
}

// TestParseNSECNegativeReply decodes what nic-mdns sends for a legacy AAAA
// query: one NSEC record, class IN with no cache-flush bit, TTL 10, the name
// repeated in Next Domain Name, and a one-byte Type Bit Map holding type 1.
func TestParseNSECNegativeReply(t *testing.T) {
	msg := []byte{
		0x42, 0x42, // echoed ID
		0x84, 0x00, // response, authoritative
		0x00, 0x01, // one question echoed
		0x00, 0x01, // one answer
		0x00, 0x00, 0x00, 0x00,
		0x04, 'h', 'o', 'm', 'e',
		0x05, 'l', 'o', 'c', 'a', 'l',
		0x00,
		0x00, 0x1c, 0x00, 0x01, // question AAAA IN
		0xc0, 0x0c, // answer name points at the question name
		0x00, 0x2f, 0x00, 0x01, // type NSEC, class IN without cache-flush
		0x00, 0x00, 0x00, 0x0a, // TTL 10
		0x00, 0x05, // rdlength: 2-byte name pointer plus a 3-byte Type Bit Map
		0xc0, 0x0c, // Next Domain Name, points back at home.local.
		0x00, 0x01, 0x40, // window 0, length 1, only bit 1 (A) set
	}

	rep, err := parse(msg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(rep.Answers) != 1 {
		t.Fatalf("answers = %d, want 1", len(rep.Answers))
	}

	a := rep.Answers[0]
	if a.Type != typeNSEC {
		t.Errorf("type = %d, want %d", a.Type, typeNSEC)
	}
	if a.Name != "home.local." || a.NextDomain != "home.local." {
		t.Errorf("name = %q, next_domain = %q, want both home.local.", a.Name, a.NextDomain)
	}
	if a.CacheFlush {
		t.Error("cache-flush bit set on a legacy unicast reply")
	}
	if a.TTL != 10 {
		t.Errorf("TTL = %d, want 10", a.TTL)
	}
	if len(a.TypeBitMap) != 1 || a.TypeBitMap[0] != typeA {
		t.Errorf("type_bit_map = %v, want [%d]", a.TypeBitMap, typeA)
	}
}

func TestDecodeTypeBitMap(t *testing.T) {
	tests := []struct {
		name  string
		rdata []byte
		want  []uint16
	}{
		{
			name:  "A only, the shape RFC 6762 section 6.1 requires",
			rdata: []byte{0x00, 0x01, 0x40},
			want:  []uint16{typeA},
		},
		{
			name:  "A and NSEC clears the MUST NOT for synthesized records",
			rdata: []byte{0x00, 0x06, 0x40, 0x00, 0x00, 0x00, 0x00, 0x01},
			want:  []uint16{typeA, typeNSEC},
		},
		{
			name:  "A and AAAA share one block",
			rdata: []byte{0x00, 0x04, 0x40, 0x00, 0x00, 0x08},
			want:  []uint16{typeA, typeAAAA},
		},
		{
			name:  "block length past the end stops rather than panicking",
			rdata: []byte{0x00, 0x20, 0x40},
			want:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decodeTypeBitMap(tt.rdata)
			if len(got) != len(tt.want) {
				t.Fatalf("types = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("types = %v, want %v", got, tt.want)
				}
			}
		})
	}
}
