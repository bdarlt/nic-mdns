// Command nic-mdns responds to IPv4 mDNS queries on specified network
// interfaces using each interface's own IPv4 address.
//
// # How It Works
//
// The responder opens one UDP socket per configured interface on 224.0.0.251:5353
// using [unix.SO_REUSEADDR], [unix.SO_REUSEPORT], and [unix.SO_BINDTODEVICE],
// and joins the multicast group on that interface:
//
//   - Queries arriving on wlan0 are answered with wlan0's IPv4 address (such as 192.168.65.1).
//   - Queries arriving on eth0 are answered with eth0's current IPv4 address (such as 192.168.1.X).
//
// A, AAAA, and ANY queries for names in [vhosts] are answered; other queries
// and response packets are ignored. The host is authoritative for IPv4 only, so
// an AAAA query is answered with an NSEC record asserting that no IPv6 address
// exists rather than with silence.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"math"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/sys/unix"
)

const (
	// mcastAddr is the standard IPv4 mDNS multicast address and port.
	mcastAddr = "224.0.0.251:5353"

	// mcastIP is the IPv4 mDNS multicast group address without port.
	mcastIP = "224.0.0.251"

	// ttl is the DNS record time-to-live in seconds for returned A records.
	ttl = 120

	// legacyTTL caps the TTL for legacy unicast responses (RFC 6762 section
	// 6.7), because one-shot resolvers do not implement mDNS cache coherency.
	legacyTTL = 10

	// mdnsMaxMsgSize is the largest mDNS message RFC 6762 section 17 permits.
	// A datagram larger than the receive buffer is truncated by the kernel and
	// reported as a zero-length remainder, so the buffer must cover the maximum.
	mdnsMaxMsgSize = 9000
)

// ifaces lists the network interfaces that listen for mDNS queries and answer
// with their own local IPv4 address.
var ifaces = []string{"eth0", "wlan0"}

// logLevel is the minimum severity emitted by the default [slog.Logger]. It is
// set from the -log-level flag at startup and re-read for every record.
var logLevel = new(slog.LevelVar)

// vhosts defines the lowercase fully-qualified .local hostnames (including a
// trailing dot) answered by this responder.
var vhosts = map[string]struct{}{
	"home.local.":    {},
	"status.local.":  {},
	"admin.local.":   {},
	"kiwix.local.":   {},
	"git.local.":     {},
	"books.local.":   {},
	"book.local.":    {},
	"abs.local.":     {},
	"glances.local.": {},
	"audio.local.":   {},
	"kavita.local.":  {},
}

// getInterfaceIPv4 returns the first IPv4 address assigned to name.
//
// It returns an error if name does not exist, interface addresses cannot be
// read, or no IPv4 address is currently bound to the interface.
func getInterfaceIPv4(name string) (net.IP, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil {
			continue
		}
		// To4 returns nil for IPv6-only addresses.
		ip4 := ip.To4()
		if ip4 != nil {
			return ip4, nil
		}
	}
	return nil, fmt.Errorf("no IPv4 address on %s", name)
}

// openMcastSocket creates a UDP multicast socket bound to [mcastAddr] and
// scoped to ifname.
//
// The socket sets SO_REUSEADDR and SO_REUSEPORT so it can coexist with other
// mDNS listeners, binds to ifname with SO_BINDTODEVICE, and joins [mcastIP]
// on that interface using [unix.IP_ADD_MEMBERSHIP].
func openMcastSocket(ifname string) (*net.UDPConn, error) {
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return nil, err
	}
	// Interface indexes come from the kernel as positive ints and there are far
	// fewer of them than int32 can hold, but the conversion is checked rather
	// than assumed so a wrapped negative index cannot silently address the
	// wrong interface.
	if iface.Index < 0 || iface.Index > math.MaxInt32 {
		return nil, fmt.Errorf("interface index %d of %s out of range", iface.Index, ifname)
	}
	ifindex := int32(iface.Index)

	listenConfig := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			ctrlErr := c.Control(func(fd uintptr) {
				sockErr = applySocketOptions(int(fd), ifname, ifindex)
			})
			if ctrlErr != nil {
				return ctrlErr
			}
			return sockErr
		},
	}

	packetConnection, err := listenConfig.ListenPacket(context.Background(), "udp4", mcastAddr)
	if err != nil {
		return nil, err
	}
	udpConnection := packetConnection.(*net.UDPConn)

	// Join the mDNS multicast group specifically on this interface.
	group := net.ParseIP(mcastIP)
	rawConn, err := udpConnection.SyscallConn()
	if err != nil {
		// Report the reason the socket is being discarded; a failure to close a
		// socket that is already unusable adds nothing and would mask it.
		_ = udpConnection.Close()
		return nil, err
	}
	var joinErr error
	err = rawConn.Control(func(fd uintptr) {
		joinErr = joinMcastGroup(int(fd), ifname, group, ifindex)
	})
	if err != nil {
		_ = udpConnection.Close()
		return nil, err
	}
	if joinErr != nil {
		_ = udpConnection.Close()
		return nil, joinErr
	}

	return udpConnection, nil
}

// applySocketOptions configures the options the responder needs on fd, the
// socket the kernel is about to bind to [mcastAddr].
//
// They are applied before the bind so every packet the socket ever sees obeys
// them. Each is a separate early return because a failure on any one of them
// makes the socket unusable for its purpose; the caller reports the first.
func applySocketOptions(fd int, ifname string, ifindex int32) error {
	// Allow coexisting on port 5353 with avahi-daemon or other mDNS listeners.
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return err
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1); err != nil {
		return err
	}
	// Pin traffic on this socket to a single NIC so replies stay local to that link.
	if err := unix.SetsockoptString(fd, unix.SOL_SOCKET, unix.SO_BINDTODEVICE, ifname); err != nil {
		return err
	}
	// RFC 6762 section 11: mDNS packets MUST use IP TTL 255.
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, 255); err != nil {
		return err
	}
	// Choose the reply source address from this NIC rather than the routing
	// table, so an eth0 query is never answered from wlan0. The ifindex form
	// works before the interface has an IPv4 address.
	return unix.SetsockoptIPMreqn(fd, unix.IPPROTO_IP, unix.IP_MULTICAST_IF, &unix.IPMreqn{
		Ifindex: ifindex,
	})
}

// joinMcastGroup joins group on the interface named by ifname.
//
// The ifindex form is preferred so the join works even before an address is
// assigned; the [unix.IPMreq] form is the fallback for a kernel that reports no
// index.
func joinMcastGroup(fd int, ifname string, group net.IP, ifindex int32) error {
	var ifaceIP [4]byte
	if ip4, err := getInterfaceIPv4(ifname); err == nil {
		copy(ifaceIP[:], ip4)
	}
	var grp [4]byte
	copy(grp[:], group.To4())

	if ifindex > 0 {
		return unix.SetsockoptIPMreqn(fd, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &unix.IPMreqn{
			Multiaddr: grp,
			Address:   ifaceIP,
			Ifindex:   ifindex,
		})
	}
	return unix.SetsockoptIPMreq(fd, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &unix.IPMreq{
		Multiaddr: grp,
		Interface: ifaceIP,
	})
}

// listenInterface runs a receive-and-reply loop for ifname until wg is done
// or the process exits.
//
// Each datagram is handled by [handleDatagram], which re-resolves the address
// per query so DHCP changes take effect without restarting the service. Socket
// read errors reopen the socket via [openMcastSocket].
func listenInterface(ifname string, dst *net.UDPAddr, wg *sync.WaitGroup) {
	defer wg.Done()

	for {
		conn, err := openMcastSocket(ifname)
		if err != nil {
			slog.Warn("socket setup failed", "iface", ifname, "err", err, "retry_in", "5s")
			time.Sleep(5 * time.Second)
			continue
		}

		if curIP, err := getInterfaceIPv4(ifname); err == nil {
			slog.Info("listening", "iface", ifname, "addr", mcastAddr, "ip", curIP)
		} else {
			slog.Info("listening", "iface", ifname, "addr", mcastAddr, "ip", "none")
		}

		buf := make([]byte, mdnsMaxMsgSize)
		for {
			n, _, flags, src, err := conn.ReadMsgUDP(buf, nil)
			if err != nil {
				slog.Warn("read error", "iface", ifname, "err", err, "retry_in", "2s")
				// The socket is being discarded for a read error; a failure to
				// close it is not what the operator needs to see.
				_ = conn.Close()
				time.Sleep(2 * time.Second)
				break
			}

			handleDatagram(conn, ifname, dst, src, buf[:n], flags)
		}
	}
}

// handleDatagram answers one received datagram, packet, which holds n bytes
// from src on ifname.
//
// It is separate from [listenInterface] so the lifecycle loop stays a lifecycle
// loop: everything between a successful read and the reply lives here, and the
// caller decides what a read error means.
func handleDatagram(conn *net.UDPConn, ifname string, dst, src *net.UDPAddr, packet []byte, flags int) {
	// MSG_TRUNC reports silent data loss, not an out-of-bounds read. The kernel
	// cannot write past buf, so there is no overrun risk; but when a datagram
	// exceeds mdnsMaxMsgSize it copies a prefix, sets this flag, and returns no
	// error. Without this check the shortened packet would reach Unpack and be
	// reported as malformed, which hides a real size problem behind a parser
	// error.
	if flags&unix.MSG_TRUNC != 0 {
		slog.Warn("truncated datagram dropped", "iface", ifname, "from", src, "copied", len(packet))
		return
	}

	// packet is a prefix of the read buffer, not a resized one: the kernel never
	// returns more than the buffer's length, and Unpack bounds-checks the
	// contents itself. No explicit length check is needed here, and adding one
	// would be dead code implying a threat model that cannot occur; the risks in
	// a DNS parser are integer overflow and unbounded allocation inside Unpack,
	// which gosec's G115 check covers.
	msg := new(dns.Msg)
	if err := msg.Unpack(packet); err != nil {
		slog.Debug("malformed packet", "iface", ifname, "from", src, "err", err)
		return
	}
	// Ignore mDNS response packets so we only answer incoming queries.
	if msg.Response {
		slog.Debug("ignoring response packet", "iface", ifname, "from", src)
		return
	}
	for _, q := range msg.Question {
		slog.Debug("query received", "iface", ifname, "from", src, "name", q.Name,
			"type", dns.TypeToString[q.Qtype], "class", q.Qclass)
	}

	// Re-read the IPv4 address per query so DHCP changes on eth0 take effect immediately.
	ip4, err := getInterfaceIPv4(ifname)
	if err != nil || ip4 == nil {
		slog.Debug("no IPv4 address, skipping", "iface", ifname, "err", err)
		return
	}

	// Collect the questions this responder is authoritative for before building
	// a response, because the two response shapes differ in ID, Question
	// Section, class and TTL.
	matched, normalised, unicastRequested := matchQuestions(msg)
	if len(matched) == 0 {
		return
	}

	// A query from an ephemeral port is a one-shot legacy resolver and needs a
	// conventional unicast response (RFC 6762 section 6.7); anything from port
	// 5353 is a full mDNS participant and gets the multicast shape, unicast only
	// if it set the QU bit (section 5.4).
	legacy := src.Port != 5353
	resp := buildResponse(msg, matched, normalised, ip4, legacy)

	rawResp, err := resp.Pack()
	if err != nil {
		slog.Error("pack response failed", "iface", ifname, "err", err)
		return
	}
	to := dst
	if legacy || unicastRequested {
		slog.Debug("unicast reply", "iface", ifname, "to", src, "legacy", legacy,
			"answer", ip4, "answers", len(resp.Answer))
		to = src
	} else {
		slog.Debug("multicast reply", "iface", ifname, "to", dst,
			"answer", ip4, "answers", len(resp.Answer))
	}
	if _, err := conn.WriteToUDP(rawResp, to); err != nil {
		slog.Warn("write failed", "iface", ifname, "to", to, "err", err)
	}
}

// matchQuestions returns the questions this responder will answer, and
// whether any of them requested a unicast reply.
//
// A question matches when its name is in [vhosts] (compared lowercase), its
// class is IN or ANY, and its type is A, AAAA, or ANY. The returned questions
// are normalised: the QU bit cleared so class comparisons and answer generation
// see the real class. The caller's [dns.Question] values are never mutated.
//
// The normalised slice is what [buildResponse] uses to build answers. The
// original slice is what a legacy unicast response echoes, because RFC 6762
// section 6.7 requires that response to repeat the question exactly as it was
// received, including the querier's top qclass bit (section 5.4,
// section 18.12).
func matchQuestions(msg *dns.Msg) (original, normalised []dns.Question, unicast bool) {
	for _, q := range msg.Question {
		qname := strings.ToLower(q.Name)
		if _, ok := vhosts[qname]; !ok {
			slog.Debug("name not configured", "name", qname)
			continue
		}
		// Top bit of Qclass requests a unicast reply (RFC 6762 section 5.4).
		if q.Qclass&0x8000 != 0 {
			unicast = true
		}

		candidate := q
		// Strip the QU bit on a copy so class comparison sees the real class.
		if candidate.Qclass &= 0x7fff; candidate.Qclass != dns.ClassINET && candidate.Qclass != dns.ClassANY {
			continue
		}
		if candidate.Qtype == dns.TypeA || candidate.Qtype == dns.TypeAAAA ||
			candidate.Qtype == dns.TypeANY {
			original = append(original, q)
			normalised = append(normalised, candidate)
		}
	}

	return original, normalised, unicast
}

// buildResponse builds the reply for the matched questions.
//
// It produces one of the two shapes RFC 6762 requires:
//
//   - multicast shape: ID 0, no Question Section (section 18.1, section 6),
//     cache-flush bit set (section 10.2), TTL [ttl].
//   - legacy unicast shape: repeats the query ID and questions, clears the
//     cache-flush bit, and caps the TTL at 10 seconds (section 6.7).
//
// A QU question from a full mDNS participant is a unicast delivery of the
// multicast shape, not a legacy response: section 5.4 states that unicast
// replies follow the same packet generation rules as multicast replies,
// including the cache-flush bit.
//
// Each matched question contributes the records the name actually has: an A
// record for an A or ANY question, and an NSEC negative answer for an AAAA or
// ANY question (see [nsecNoIPv6]).
func buildResponse(query *dns.Msg, original, matched []dns.Question, ip4 net.IP, legacy bool) *dns.Msg {
	resp := new(dns.Msg)
	resp.Response = true
	resp.Opcode = query.Opcode
	resp.Rcode = dns.RcodeSuccess
	resp.Authoritative = true
	// RFC 6762 section 18.7: the Recursion Available bit MUST be zero on
	// transmission. It is deliberately not copied from the query, and
	// RecursionDesired is not copied either (section 18.6).

	class := uint16(dns.ClassINET | 0x8000)
	recordTTL := uint32(ttl)
	if legacy {
		resp.Id = query.Id
		// Echo the questions exactly as received (section 6.7); matched is
		// normalised and would drop the querier's QU bit.
		resp.Question = original
		class = dns.ClassINET
		recordTTL = min(recordTTL, legacyTTL)
	}
	// Multicast shape: ID 0 and no Question Section.

	// An A question yields one record; an AAAA question yields one NSEC and an
	// ANY question yields both (section 6.5: MUST respond with *ALL* of its
	// records that match the query). One slot per question covers the A and
	// AAAA cases; the ANY case grows by one.
	resp.Answer = make([]dns.RR, 0, len(matched))
	for _, q := range matched {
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

// main resolves [mcastAddr] and starts a [listenInterface] goroutine for each
// interface in [ifaces]. The -log-level flag sets the minimum log severity.
func main() {
	level := flag.String("log-level", "info", "minimum log level: debug, info, warn, or error")
	flag.Parse()

	if err := logLevel.UnmarshalText([]byte(*level)); err != nil {
		log.Fatalf("invalid -log-level %q: %v", *level, err)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: logLevel,
	})))

	dst, err := net.ResolveUDPAddr("udp4", mcastAddr)
	if err != nil {
		log.Fatalf("resolve multicast addr: %v", err)
	}

	var wg sync.WaitGroup
	for _, iface := range ifaces {
		wg.Add(1)
		go listenInterface(iface, dst, &wg)
	}
	wg.Wait()
}
