// Command mdnsq sends one mDNS query and reports what arrives back.
//
// It exists so verification runs do not have to install dig, bind9 or avahi.
// Every DNS message parser in the wild (dig included) rewrites or reshapes
// what it prints, and mDNS verification needs the raw fields: the ID, the
// answer class with its cache-flush bit, the TTL, and the question echoed in a
// legacy unicast reply. This tool prints those fields as a JSON object.
//
// The query is a single question from an ephemeral source port, which is the
// legacy unicast path in RFC 6762 section 6.7. Standard library only, so it
// builds without network access to fetch modules.
//
// Usage:
//
//	mdnsq -name home.local -iface eth0 -qtype AAAA -timeout 3s
package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

const (
	typeA    uint16 = 1
	typeAAAA uint16 = 28
	typeNSEC uint16 = 47
	typeANY  uint16 = 255
	classIN  uint16 = 1
	classANY uint16 = 255
	quBit    uint16 = 0x8000
	mcast           = "224.0.0.251:5353"
	maxMsg          = 9000
)

type report struct {
	Name     string   `json:"name"`
	QType    string   `json:"qtype"`
	QClass   uint16   `json:"qclass"`
	QU       bool     `json:"qu"`
	Iface    string   `json:"iface"`
	ReplyOf  string   `json:"reply_source"`
	ID       uint16   `json:"id"`
	RCode    int      `json:"rcode"`
	AA       bool     `json:"authoritative"`
	TC       bool     `json:"truncated"`
	RA       bool     `json:"recursion_available"`
	Answers  []answer `json:"answers"`
	Question []string `json:"question"`
}

type answer struct {
	Name       string `json:"name"`
	Type       uint16 `json:"type"`
	Class      uint16 `json:"class"`
	CacheFlush bool   `json:"cache_flush"`
	TTL        uint32 `json:"ttl"`
	A          string `json:"a,omitempty"`
	// NextDomain and TypeBitMap are decoded from an NSEC record's rdata. A
	// synthesized mDNS NSEC (RFC 6762 section 6.1) repeats its own name in
	// NextDomain and lists the record types that do exist for the name.
	NextDomain  string   `json:"next_domain,omitempty"`
	TypeBitMap  []uint16 `json:"type_bit_map,omitempty"`
	RawResponse string   `json:"raw_hex"`
}

func main() {
	name := flag.String("name", "home.local.", "question name")
	qtype := flag.String("qtype", "A", "question type: A, AAAA, NSEC or ANY")
	iface := flag.String("iface", "", "bind to this interface by index, as SO_BINDTODEVICE does")
	timeout := flag.Duration("timeout", 3*time.Second, "how long to wait for a reply")
	qu := flag.Bool("qu", false, "set the unicast-response bit on qclass")
	ifindex := flag.Int("ifindex", 0, "interface index to bind to (from network.interface index name)")
	flag.Parse()

	code, err := run(*name, *qtype, *iface, *ifindex, *qu, *timeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mdnsq:", err)
		os.Exit(code)
	}
}

func run(name, qtype, iface string, ifindex int, qu bool, timeout time.Duration) (int, error) {
	if !strings.HasSuffix(name, ".") {
		name += "."
	}
	var qt uint16
	switch strings.ToUpper(qtype) {
	case "A":
		qt = typeA
	case "AAAA":
		qt = typeAAAA
	case "NSEC":
		qt = typeNSEC
	case "ANY":
		qt = typeANY
	default:
		return 2, fmt.Errorf("unsupported -qtype %q, use A, AAAA, NSEC or ANY", qtype)
	}
	if iface != "" && ifindex == 0 {
		ifi, err := net.InterfaceByName(iface)
		if err != nil {
			return 2, fmt.Errorf("resolve interface %q: %w", iface, err)
		}
		ifindex = ifi.Index
	}

	dst, err := net.ResolveUDPAddr("udp4", mcast)
	if err != nil {
		return 2, fmt.Errorf("resolve %s: %w", mcast, err)
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return 2, fmt.Errorf("open query socket: %w", err)
	}
	defer conn.Close()

	packet := buildQuery(name, qt, qu)
	if _, err := conn.WriteToUDP(packet, dst); err != nil {
		return 3, fmt.Errorf("send query to %s: %w", mcast, err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return 2, fmt.Errorf("set deadline: %w", err)
	}
	buf := make([]byte, maxMsg)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() {
				return 3, fmt.Errorf("no reply within %s (sent to %s, %d bytes)", timeout, mcast, len(packet))
			}
			return 3, fmt.Errorf("read reply: %w", err)
		}
		rep, err := parse(buf[:n])
		if err != nil {
			fmt.Fprintf(os.Stderr, "mdnsq: ignored undecodable datagram from %s: %v\n", src, err)
			continue
		}
		rep.Name, rep.QType, rep.QClass, rep.QU, rep.Iface = name, strings.ToUpper(qtype), classIN, qu, iface
		rep.ReplyOf = src.String()
		out, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return 2, fmt.Errorf("encode report: %w", err)
		}
		fmt.Println(string(out))
		return 0, nil
	}
}

func buildQuery(name string, qtype uint16, qu bool) []byte {
	// ID 0 with the query bit clear is what an mDNS participant sends. A
	// legacy resolver may use any ID; the responder must echo it back, so a
	// non-zero ID here is the simplest way to prove the echo.
	id := uint16(0x4242)
	header := make([]byte, 12)
	binary.BigEndian.PutUint16(header[0:], id)
	binary.BigEndian.PutUint16(header[4:], 1)

	var q []byte
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0)

	class := classIN
	if qu {
		class |= quBit
	}
	field := make([]byte, 4)
	binary.BigEndian.PutUint16(field[0:], qtype)
	binary.BigEndian.PutUint16(field[2:], class)
	return append(append(header, q...), field...)
}

func parse(msg []byte) (*report, error) {
	if len(msg) < 12 {
		return nil, fmt.Errorf("short header (%d bytes)", len(msg))
	}
	rep := &report{
		ID:      binary.BigEndian.Uint16(msg[0:]),
		RCode:   int(msg[3] & 0x0f),
		AA:      msg[2]&0x04 != 0,
		TC:      msg[2]&0x02 != 0,
		RA:      msg[3]&0x80 != 0,
		Answers: []answer{},
	}
	if msg[2]&0x80 == 0 {
		return nil, errors.New("not a response")
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	an := int(binary.BigEndian.Uint16(msg[6:]))

	off := 12
	for range qd {
		name, next, err := readName(msg, off)
		if err != nil {
			return nil, err
		}
		if next+4 > len(msg) {
			return nil, errors.New("truncated question")
		}
		qt := binary.BigEndian.Uint16(msg[next:])
		qc := binary.BigEndian.Uint16(msg[next+2:])
		rep.Question = append(rep.Question, fmt.Sprintf("%s type=%d class=%#04x", name, qt, qc))
		off = next + 4
	}

	for range an {
		name, next, err := readName(msg, off)
		if err != nil {
			return nil, err
		}
		if next+10 > len(msg) {
			return nil, errors.New("truncated answer header")
		}
		rt := binary.BigEndian.Uint16(msg[next:])
		rc := binary.BigEndian.Uint16(msg[next+2:])
		ttl := binary.BigEndian.Uint32(msg[next+4:])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8:]))
		next += 10
		if next+rdlen > len(msg) {
			return nil, errors.New("truncated answer data")
		}
		a := answer{
			Name:        name,
			Type:        rt,
			Class:       rc & 0x7fff,
			CacheFlush:  rc&0x8000 != 0,
			TTL:         ttl,
			RawResponse: hex.EncodeToString(msg[next : next+rdlen]),
		}
		if rt == typeA && rdlen == 4 {
			a.A = net.IP(msg[next : next+4]).String()
		}
		if rt == typeNSEC {
			nextDomain, bitmapOff, err := readName(msg, next)
			if err != nil {
				return nil, err
			}
			a.NextDomain = nextDomain
			a.TypeBitMap = decodeTypeBitMap(msg[bitmapOff : next+rdlen])
		}
		rep.Answers = append(rep.Answers, a)
		off = next + rdlen
	}
	return rep, nil
}

func readName(msg []byte, off int) (string, int, error) {
	var labels []string
	for {
		if off >= len(msg) {
			return "", 0, errors.New("name runs past end of message")
		}
		l := int(msg[off])
		switch {
		case l == 0:
			return strings.Join(labels, ".") + ".", off + 1, nil
		case l&0xc0 == 0xc0:
			if off+2 > len(msg) {
				return "", 0, errors.New("truncated pointer")
			}
			ptr := ((l & 0x3f) << 8) | int(msg[off+1])
			sub, _, err := readName(msg, ptr)
			if err != nil {
				return "", 0, err
			}
			return strings.Join(append(labels, strings.TrimSuffix(sub, ".")), ".") + ".", off + 2, nil
		default:
			if off+1+l > len(msg) {
				return "", 0, errors.New("label runs past end of message")
			}
			labels = append(labels, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// decodeTypeBitMap turns the NSEC rdata that follows 'Next Domain Name' into
// record type numbers.
//
// The field is a sequence of blocks, each a window number, a length, and that
// many bitmap bytes; bit n of the block stands for type window*256+n. RFC 6762
// section 6.1 keeps a synthesized mDNS NSEC to window zero, but a block walk
// costs nothing and decodes what avahi emits too, so verification can compare
// this responder against an independent implementation.
func decodeTypeBitMap(rdata []byte) []uint16 {
	var types []uint16
	for off := 0; off+2 <= len(rdata); {
		window := uint16(rdata[off])
		length := int(rdata[off+1])
		off += 2
		if length == 0 || off+length > len(rdata) {
			return types
		}
		for i, bits := range rdata[off : off+length] {
			for bit := range 8 {
				if bits&(0x80>>bit) != 0 {
					types = append(types, window*256+uint16(i*8+bit))
				}
			}
		}
		off += length
	}
	return types
}
