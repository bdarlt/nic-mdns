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
// Only A and ANY queries for names in [vhosts] are answered; other queries and
// response packets are ignored.
package main

import (
	"context"
	"fmt"
	"log"
	"net"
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
)

// ifaces lists the network interfaces that listen for mDNS queries and answer
// with their own local IPv4 address.
var ifaces = []string{"eth0", "wlan0"}

// vhosts defines the lowercase fully-qualified .local hostnames (including a
// trailing dot) answered by this responder.
var vhosts = map[string]struct{}{
	"home.local.":      {},
	"plex.local.":      {},
	"nextcloud.local.": {},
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

	listenConfig := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			err := c.Control(func(fd uintptr) {
				// Allow coexisting on port 5353 with avahi-daemon or other mDNS listeners.
				if e := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); e != nil {
					sockErr = e
					return
				}
				if e := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1); e != nil {
					sockErr = e
					return
				}
				// Pin traffic on this socket to a single NIC so replies stay local to that link.
				if e := unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, ifname); e != nil {
					sockErr = e
					return
				}
			})
			if err != nil {
				return err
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
		udpConnection.Close()
		return nil, err
	}
	var joinErr error
	err = rawConn.Control(func(fd uintptr) {
		var ifaceIP [4]byte
		if ip4, e := getInterfaceIPv4(ifname); e == nil {
			copy(ifaceIP[:], ip4)
		}
		var grp [4]byte
		copy(grp[:], group.To4())
		req := &unix.IPMreq{
			Multiaddr: grp,
			Interface: ifaceIP,
		}
		// Prefer interface index when available so joining works even before an IP is assigned.
		if iface.Index > 0 {
			mreqn := &unix.IPMreqn{
				Multiaddr: grp,
				Address:   ifaceIP,
				Ifindex:   int32(iface.Index),
			}
			joinErr = unix.SetsockoptIPMreqn(int(fd), unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mreqn)
		} else {
			joinErr = unix.SetsockoptIPMreq(int(fd), unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, req)
		}
	})
	if err != nil {
		udpConnection.Close()
		return nil, err
	}
	if joinErr != nil {
		udpConnection.Close()
		return nil, joinErr
	}

	return udpConnection, nil
}

// listenInterface runs a receive-and-reply loop for ifname until wg is done
// or the process exits.
//
// For each incoming mDNS query, it resolves ifname's current IPv4 address via
// [getInterfaceIPv4] so DHCP changes take effect without restarting the service,
// builds an authoritative A record response with [ttl], and sends it to dst.
// Socket read errors reopen the socket via [openMcastSocket].
func listenInterface(ifname string, dst *net.UDPAddr, wg *sync.WaitGroup) {
	defer wg.Done()

	for {
		conn, err := openMcastSocket(ifname)
		if err != nil {
			log.Printf("[%s] socket setup failed: %v (retrying in 5s)", ifname, err)
			time.Sleep(5 * time.Second)
			continue
		}

		if curIP, err := getInterfaceIPv4(ifname); err == nil {
			log.Printf("[%s] listening on %s (current IP: %s)", ifname, mcastAddr, curIP)
		} else {
			log.Printf("[%s] listening on %s (no IPv4 yet)", ifname, mcastAddr)
		}

		buf := make([]byte, 4096)
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if err != nil {
				log.Printf("[%s] read error: %v (reopening socket)", ifname, err)
				conn.Close()
				time.Sleep(2 * time.Second)
				break
			}

			msg := new(dns.Msg)
			if err := msg.Unpack(buf[:n]); err != nil {
				continue
			}
			// Ignore mDNS response packets so we only answer incoming queries.
			if msg.Response {
				continue
			}

			// Re-read the IPv4 address per query so DHCP changes on eth0 take effect immediately.
			ip4, err := getInterfaceIPv4(ifname)
			if err != nil || ip4 == nil {
				continue
			}

			resp := new(dns.Msg)
			resp.SetReply(msg)
			resp.Authoritative = true
			resp.Question = nil

			answered := false
			for _, q := range msg.Question {
				qname := strings.ToLower(q.Name)
				if _, ok := vhosts[qname]; !ok {
					continue
				}
				if q.Qtype == dns.TypeA || q.Qtype == dns.TypeANY {
					resp.Answer = append(resp.Answer, &dns.A{
						Hdr: dns.RR_Header{
							Name:   q.Name,
							Rrtype: dns.TypeA,
							Class:  dns.ClassINET,
							Ttl:    ttl,
						},
						A: ip4,
					})
					answered = true
				}
			}

			if answered {
				rawResp, err := resp.Pack()
				if err == nil {
					_, _ = conn.WriteToUDP(rawResp, dst)
				}
			}
		}
	}
}

// main resolves [mcastAddr] and starts a [listenInterface] goroutine for each
// interface in [ifaces].
func main() {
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
