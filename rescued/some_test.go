//go:build linux

package main

import (
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// firstIPv4Interface returns the name of the first non-loopback interface with
// an IPv4 address, and skips the test if none exists. The multicast socket
// tests need a real NIC the kernel will join a group on.
func firstIPv4Interface(t *testing.T) string {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatalf("list interfaces: %v", err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				return iface.Name
			}
		}
	}
	t.Skip("no non-loopback interface with IPv4")
	return ""
}

// skipIfNoBindDevice reports whether the process can use SO_BINDTODEVICE. On a
// non-root, non-CAP_NET_RAW run it returns EPERM; that is the only condition
// under which the multicast socket tests skip. A missing interface is a test
// failure, not a skip.
func skipIfNoBindDevice(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
		t.Skipf("SO_BINDTODEVICE requires CAP_NET_RAW: %v", err)
	}
}

// TestOpenMcastSocket_UnknownInterface expects an error and no socket.
func TestOpenMcastSocket_UnknownInterface(t *testing.T) {
	conn, err := openMcastSocket("nosuchif0")
	if err == nil {
		_ = conn.Close()
		t.Fatal("openMcastSocket on unknown interface returned nil error")
	}
	if conn != nil {
		t.Fatalf("openMcastSocket returned a socket on error: %v", conn)
	}
	if !strings.Contains(err.Error(), "no such device") && !errors.Is(err, unix.ENODEV) {
		t.Logf("err = %v (want ENODEV)", err)
	}
}

// TestOpenMcastSocket_RealInterface checks the kernel state of a socket opened
// on a real NIC.
func TestOpenMcastSocket_RealInterface(t *testing.T) {
	ifname := firstIPv4Interface(t)

	conn, err := openMcastSocket(ifname)
	skipIfNoBindDevice(t, err)
	if err != nil {
		t.Fatalf("openMcastSocket(%s): %v", ifname, err)
	}
	defer conn.Close() //nolint:errcheck // test cleanup

	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatalf("syscall conn: %v", err)
	}
	var bindErr, ttlErr error
	var bound string
	var ttl int
	if err := raw.Control(func(fd uintptr) {
		bound, bindErr = unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE)
		ttl, ttlErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_TTL)
	}); err != nil {
		t.Fatalf("control: %v", err)
	}
	if bindErr != nil {
		t.Fatalf("get SO_BINDTODEVICE: %v", bindErr)
	}
	if bound != ifname {
		t.Errorf("SO_BINDTODEVICE = %q, want %q", bound, ifname)
	}
	if ttlErr != nil {
		t.Fatalf("get IP_MULTICAST_TTL: %v", ttlErr)
	}
	if ttl != 255 {
		t.Errorf("IP_MULTICAST_TTL = %d, want 255", ttl)
	}
	// Membership is proven by the successful join in openMcastSocket; the
	// kernel's IP_MULTICAST_IF getsockopt returns only the 4-byte address form
	// (zero here for the ifindex form), so the ifindex is not readable back.
}

// TestOpenMcastSocket_TwoSocketsOnSameNIC proves SO_REUSEADDR+SO_REUSEPORT.
func TestOpenMcastSocket_TwoSocketsOnSameNIC(t *testing.T) {
	ifname := firstIPv4Interface(t)

	first, err := openMcastSocket(ifname)
	skipIfNoBindDevice(t, err)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	defer first.Close() //nolint:errcheck // test cleanup

	second, err := openMcastSocket(ifname)
	if err != nil {
		t.Fatalf("second open on same NIC: %v", err)
	}
	defer second.Close() //nolint:errcheck // test cleanup
}
