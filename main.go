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
// A, AAAA, and ANY queries for names in the configured host set are
// answered; other queries and response packets are ignored. The host is
// authoritative for IPv4 only, so an AAAA query is answered with an NSEC
// record asserting that no IPv6 address exists rather than with silence.
// The reply shaping lives in package internal/mdns.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"math"
	"net"
	"nic-mdns/internal/mdns"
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

	// mdnsMaxMsgSize is the largest mDNS message RFC 6762 section 17 permits.
	// A datagram larger than the receive buffer is truncated by the kernel and
	// reported as a zero-length remainder, so the buffer must cover the maximum.
	mdnsMaxMsgSize = 9000
)

// logLevel is the minimum severity emitted by the default [slog.Logger]. It is
// set from the -log-level flag at startup and re-read for every record.
var logLevel = new(slog.LevelVar)

// config is the whole static configuration of the responder, built once in
// main and passed by value to every listener.
type config struct {
	interfaces []string
	mdns       mdns.Config
}

// newConfig returns the default configuration: the interfaces to serve and
// the names/TTLs the reply shaping uses.
func newConfig() config {
	return config{
		interfaces: []string{"eth0", "wlan0"},
		mdns: mdns.Config{
			Hosts: map[string]struct{}{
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
			},
			TTL:       120,
			LegacyTTL: 10,
		},
	}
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

// socketOpener opens the multicast socket for an interface. It is a type so a
// test can substitute a loopback socket.
type socketOpener func(ifname string) (*net.UDPConn, error)

// interfaceIPFunc returns the first IPv4 address on an interface. It is a type
// so a test can substitute a fixed address or an error.
type interfaceIPFunc func(name string) (net.IP, error)

// udpWriter is the part of [*net.UDPConn] the handler uses: writing one reply
// to an address. A test can supply a recording fake.
type udpWriter interface {
	WriteToUDP(b []byte, addr *net.UDPAddr) (int, error)
}

// listener is one interface's receive-and-reply loop, with its kernel-facing
// dependencies injected so tests can run the loop and handler without a
// multicast socket.
type listener struct {
	cfg    config
	ifname string
	dst    *net.UDPAddr

	open  socketOpener
	ipOf  interfaceIPFunc
	sleep func(context.Context, time.Duration) // nil means time.Sleep
}

// listenContext is the context [listenInterface] runs with. It is a package
// variable so a test can substitute a cancelled context and observe the
// wrapper return; production leaves it as [context.Background]. ADR-010 will
// replace it with a signal-derived context.
var listenContext = context.Background()

// listenInterface runs a receive-and-reply loop for ifname until wg is done
// or the process exits.
//
// It is the production wrapper around [listener.run]: it wires the real
// socket opener and IPv4 lookup and runs with [listenContext]. Tests call run
// directly with fakes.
func listenInterface(cfg config, ifname string, dst *net.UDPAddr, wg *sync.WaitGroup) {
	defer wg.Done()

	l := &listener{
		cfg:    cfg,
		ifname: ifname,
		dst:    dst,
		open:   openMcastSocket,
		ipOf:   getInterfaceIPv4,
	}
	l.run(listenContext)
}

// wait sleeps for d unless ctx is cancelled first. A nil sleep function means
// [time.Sleep]; the production sleep honours cancellation so a shutdown during
// a retry backoff is prompt.
func (l *listener) wait(ctx context.Context, d time.Duration) {
	if l.sleep != nil {
		l.sleep(ctx, d)
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// run is the receive-and-reply loop. It returns when ctx is cancelled.
//
// Each datagram is handled by [listener.handle], which re-resolves the
// interface address per query so DHCP changes take effect without restarting
// the service. A socket setup error retries after 5s, a read error closes and
// reopens the socket after 2s; both delays honour ctx.
func (l *listener) run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}

		conn, err := l.open(l.ifname)
		if err != nil {
			slog.Warn("socket setup failed", "iface", l.ifname, "err", err, "retry_in", "5s")
			l.wait(ctx, 5*time.Second)
			continue
		}

		if curIP, err := l.ipOf(l.ifname); err == nil {
			slog.Info("listening", "iface", l.ifname, "addr", mcastAddr, "ip", curIP)
		} else {
			slog.Info("listening", "iface", l.ifname, "addr", mcastAddr, "ip", "none")
		}

		l.readLoop(ctx, conn)
	}
}

// readLoop reads datagrams from conn until a read error or ctx cancellation.
// On return it closes conn: a read error discards the socket, and a cancelled
// context closes it to unblock the read.
func (l *listener) readLoop(ctx context.Context, conn *net.UDPConn) {
	// Close the socket when ctx is cancelled so a blocked ReadMsgUDP returns.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	buf := make([]byte, mdnsMaxMsgSize)
	for {
		n, _, flags, src, err := conn.ReadMsgUDP(buf, nil)
		if err != nil {
			if ctx.Err() != nil {
				_ = conn.Close()
				return
			}
			slog.Warn("read error", "iface", l.ifname, "err", err, "retry_in", "2s")
			// The socket is being discarded for a read error; a failure to
			// close it is not what the operator needs to see.
			_ = conn.Close()
			l.wait(ctx, 2*time.Second)
			return
		}

		l.handle(conn, src, buf[:n], flags)
	}
}

// handle answers one received datagram. It is the method form tests use.
func (l *listener) handle(w udpWriter, src *net.UDPAddr, packet []byte, flags int) {
	handleDatagramWith(l.cfg, w, l.ifname, l.dst, src, packet, flags, l.ipOf)
}

// handleDatagram answers one received datagram, packet, which holds n bytes
// from src on ifname.
//
// It is the free-function form of [listener.handle] so the existing call
// shape survives; both share [handleDatagramWith].
func handleDatagram(cfg config, w udpWriter, ifname string, dst, src *net.UDPAddr, packet []byte, flags int) {
	handleDatagramWith(cfg, w, ifname, dst, src, packet, flags, getInterfaceIPv4)
}

// handleDatagramWith is the single body behind [handleDatagram] and
// [listener.handle].
func handleDatagramWith(
	cfg config, w udpWriter, ifname string, dst, src *net.UDPAddr,
	packet []byte, flags int, ipOf interfaceIPFunc,
) {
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
	ip4, err := ipOf(ifname)
	if err != nil || ip4 == nil {
		slog.Debug("no IPv4 address, skipping", "iface", ifname, "err", err)
		return
	}

	// Collect the questions this responder is authoritative for before building
	// a response, because the two response shapes differ in ID, Question
	// Section, class and TTL. The "name not configured" line moved out of the
	// pure package to here, where the question is still available.
	for _, q := range msg.Question {
		if _, ok := cfg.mdns.Hosts[strings.ToLower(q.Name)]; !ok {
			slog.Debug("name not configured", "name", strings.ToLower(q.Name))
		}
	}
	m := cfg.mdns.Match(msg)
	if len(m.Matched) == 0 {
		return
	}

	// A query from an ephemeral port is a one-shot legacy resolver and needs a
	// conventional unicast response (RFC 6762 section 6.7); anything from port
	// 5353 is a full mDNS participant and gets the multicast shape, unicast only
	// if it set the QU bit (section 5.4).
	legacy := src.Port != 5353
	resp := cfg.mdns.BuildResponse(msg, m, ip4, legacy)

	rawResp, err := resp.Pack()
	if err != nil {
		slog.Error("pack response failed", "iface", ifname, "err", err)
		return
	}
	to := dst
	if legacy || m.Unicast {
		slog.Debug("unicast reply", "iface", ifname, "to", src, "legacy", legacy,
			"answer", ip4, "answers", len(resp.Answer))
		to = src
	} else {
		slog.Debug("multicast reply", "iface", ifname, "to", dst,
			"answer", ip4, "answers", len(resp.Answer))
	}
	if _, err := w.WriteToUDP(rawResp, to); err != nil {
		slog.Warn("write failed", "iface", ifname, "to", to, "err", err)
	}
}

// main resolves [mcastAddr] and starts a [listenInterface] goroutine for each
// configured interface. The -log-level flag sets the minimum log severity.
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

	cfg := newConfig()
	var wg sync.WaitGroup
	for _, iface := range cfg.interfaces {
		wg.Add(1)
		go listenInterface(cfg, iface, dst, &wg)
	}
	wg.Wait()
}
