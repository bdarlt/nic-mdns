//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/sys/unix"
)

// equivManifest is the pre-refactor wire capture: for each input packet, the
// target address and reply bytes the responder answered with.
type equivManifest struct {
	SourceCommit string              `json:"source_commit"`
	Cases        []equivManifestCase `json:"cases"`
}

type equivManifestCase struct {
	Case      string `json:"case"`
	Desc      string `json:"desc"`
	SrcPort   int    `json:"src_port"`
	PacketHex string `json:"packet_hex"`
	Target    string `json:"target,omitempty"`
	ReplyHex  string `json:"reply_hex,omitempty"`
	NoReply   bool   `json:"no_reply"`
}

// equivInput is one query the equivalence harness sends.
type equivInput struct {
	name   string
	desc   string
	srcP53 bool // true: send from port 5353; false: from an ephemeral port
	packet []byte
}

func equivInputs() []equivInput {
	homeA := dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}
	homeAAAA := dns.Question{Name: "home.local.", Qtype: dns.TypeAAAA, Qclass: dns.ClassINET}
	homeANY := dns.Question{Name: "home.local.", Qtype: dns.TypeANY, Qclass: dns.ClassINET}
	homeQU := dns.Question{Name: "home.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET | 0x8000}
	other := dns.Question{Name: "other.local.", Qtype: dns.TypeA, Qclass: dns.ClassINET}

	q := func(qs ...dns.Question) []byte {
		m := new(dns.Msg)
		m.Id = 0x1234
		m.Question = qs
		b, err := m.Pack()
		if err != nil {
			panic(err)
		}
		return b
	}
	resp := new(dns.Msg)
	resp.Response = true
	resp.Question = []dns.Question{homeA}
	respPkt, err := resp.Pack()
	if err != nil {
		panic(err)
	}

	return []equivInput{
		{"a-multicast", "A query from port 5353", true, q(homeA)},
		{"a-legacy", "A query from an ephemeral port", false, q(homeA)},
		{"aaaa-multicast", "AAAA query from port 5353", true, q(homeAAAA)},
		{"aaaa-legacy", "AAAA query from an ephemeral port", false, q(homeAAAA)},
		{"any-multicast", "ANY query from port 5353", true, q(homeANY)},
		{"any-legacy", "ANY query from an ephemeral port", false, q(homeANY)},
		{"qu-multicast", "QU query from port 5353", true, q(homeQU)},
		{"qu-legacy", "QU query from an ephemeral port", false, q(homeQU)},
		{"unknown-name", "unknown name, no reply", false, q(other)},
		{"response-packet", "response packet, no reply", true, respPkt},
		{"malformed", "malformed bytes, no reply", false, []byte{0x00, 0x01, 0xff, 0x7f, 0x80, 0x02}},
	}
}

// TestEquivalence replays the committed pre-refactor capture against a binary
// built from the current tree.
//
// It needs a real interface with an IPv4 address and CAP_NET_RAW to bind
// 224.0.0.251:5353 and join the group, so it skips where those are absent.
// The manifest's source_commit must be an ancestor of HEAD: the captured bytes
// are only a contract if they come from before the refactor being checked.
//
// Set EQUIV_CAPTURE_BIN to a binary path to write a new manifest instead of
// comparing.
func TestEquivalence(t *testing.T) {
	ifname := firstIPv4Interface(t)
	ip4, err := getInterfaceIPv4(ifname)
	if err != nil {
		t.Fatalf("getInterfaceIPv4(%s): %v", ifname, err)
	}

	manifestPath := filepath.Join("testdata", "equiv", "manifest.json")

	if captureBin := os.Getenv("EQUIV_CAPTURE_BIN"); captureBin != "" {
		writeEquivManifest(t, captureBin, ifname, ip4, manifestPath)
		return
	}

	raw, err := os.ReadFile(manifestPath) //nolint:gosec // manifest is repo test data
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m equivManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	// The manifest path and args are fixed test data, not tainted input.
	if out, err := exec.CommandContext(t.Context(), "git", "merge-base", "--is-ancestor", m.SourceCommit, "HEAD").CombinedOutput(); err != nil { //nolint:gosec // fixed commands, manifest is repo-owned
		t.Fatalf("manifest source_commit %s is not an ancestor of HEAD: %v\n%s", m.SourceCommit, err, out)
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "nic-mdns")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".") //nolint:gosec // build is a TempDir path, not tainted
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	stop := startResponder(t, bin)
	defer stop()

	results := driveInputs(t, ifname, ip4)
	if len(results) != len(m.Cases) {
		t.Fatalf("ran %d inputs, manifest has %d cases", len(results), len(m.Cases))
	}
	for i, want := range m.Cases {
		got := results[i]
		if got.name != want.Case {
			t.Errorf("case %d: ran %q, manifest has %q", i, got.name, want.Case)
			continue
		}
		if err := compareEquiv(want, got, ip4); err != nil {
			t.Errorf("%s: %v", want.Case, err)
		}
	}
}

type equivResult struct {
	name    string
	noReply bool
	target  string
	reply   []byte
}

// compareEquiv compares one manifest row against the observed result.
// The interface address is masked to a placeholder on both sides, because the
// reply embeds it and the capture may have been taken on a different host.
func compareEquiv(want equivManifestCase, got equivResult, ip4 net.IP) error {
	if want.NoReply != got.noReply {
		return fmt.Errorf("no_reply = %v, want %v (target=%s reply=%s)", got.noReply, want.NoReply, got.target, hex.EncodeToString(got.reply))
	}
	if want.NoReply {
		return nil
	}
	if err := compareTarget(want.Target, got.target); err != nil {
		return err
	}
	wantReply, err := hex.DecodeString(want.ReplyHex)
	if err != nil {
		return fmt.Errorf("decode manifest reply: %w", err)
	}
	if !bytes.Equal(maskIPv4(wantReply, ip4), maskIPv4(got.reply, ip4)) {
		return fmt.Errorf("reply bytes differ:\n got %s\nwant %s", hex.EncodeToString(got.reply), want.ReplyHex)
	}
	return nil
}

// compareTarget compares reply targets. A legacy unicast reply lands on the
// querier's ephemeral port, which differs every run; only its address is
// stable. Ports 5353 (the group and the mDNS port) are compared exactly.
func compareTarget(want, got string) error {
	if want == got {
		return nil
	}
	wantHost, wantPort, wantErr := net.SplitHostPort(want)
	gotHost, gotPort, gotErr := net.SplitHostPort(got)
	if wantErr == nil && gotErr == nil && wantHost == gotHost && wantPort != "5353" && gotPort != "5353" {
		return nil
	}
	return fmt.Errorf("target = %q, want %q", got, want)
}

// maskIPv4 replaces every on-wire occurrence of ip with a fixed marker, so a
// capture taken with one interface address compares on another host.
func maskIPv4(b []byte, ip net.IP) []byte {
	if len(ip) != 4 {
		return b
	}
	marker := []byte{0xFE, 0xFE, 0xFE, 0xFE}
	return bytes.ReplaceAll(b, ip.To4(), marker)
}

// driveInputs sends every equivalence input and records the reply.
func driveInputs(t *testing.T, ifname string, ip4 net.IP) []equivResult {
	t.Helper()
	group := &net.UDPAddr{IP: net.ParseIP(mcastIP), Port: 5353}
	inputs := equivInputs()
	out := make([]equivResult, 0, len(inputs))
	for _, in := range inputs {
		res := sendEquivInput(t, ifname, ip4, group, in)
		out = append(out, res)
	}
	return out
}

// sendEquivInput sends one input and records what comes back. The socket is
// closed at the end of the row, not via t.Cleanup: two port-5353 rows sharing
// SO_REUSEPORT would otherwise steal each other's reply.
func sendEquivInput(t *testing.T, ifname string, ip4 net.IP, group *net.UDPAddr, in equivInput) equivResult {
	t.Helper()
	local := &net.UDPAddr{IP: ip4}
	if in.srcP53 {
		// A multicast-shape reply goes to the group, so the sender must bind
		// the wildcard address to receive it. A QU reply is unicast to the
		// query source, so binding the interface address lets the sender win
		// the port over the responder's wildcard SO_REUSEPORT socket.
		if isQU(in.packet) {
			local = &net.UDPAddr{IP: ip4, Port: 5353}
		} else {
			local = &net.UDPAddr{IP: net.IPv4zero, Port: 5353}
		}
	}
	conn, err := openEquivSender(ifname, local)
	if err != nil {
		t.Skipf("open sender on %s: %v", ifname, err)
	}
	defer func() { _ = conn.Close() }()

	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		t.Fatalf("clear read deadline: %v", err)
	}
	if _, err := conn.WriteToUDP(in.packet, group); err != nil {
		t.Fatalf("%s: write: %v", in.name, err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(750 * time.Millisecond))

	buf := make([]byte, mdnsMaxMsgSize)
	for {
		n, _, flags, _, err := conn.ReadMsgUDP(buf, nil)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return equivResult{name: in.name, noReply: true}
			}
			t.Fatalf("%s: read: %v", in.name, err)
		}
		if flags&unix.MSG_TRUNC != 0 {
			continue
		}
		reply := append([]byte(nil), buf[:n]...)
		if bytes.Equal(reply, in.packet) {
			continue // our own multicast echo
		}
		target := group.String()
		if isUnicastReply(in, reply) {
			target = senderAddr(conn, in, ip4)
		}
		return equivResult{name: in.name, target: target, reply: reply}
	}
}

// isUnicastReply reports whether the reply was addressed to the sender rather
// than to the multicast group. A legacy query (source port != 5353) is always
// answered unicast (RFC 6762 §6.7); a QU question asks for a unicast reply of
// the multicast shape (§5.4); everything else goes to the group.
func isUnicastReply(in equivInput, reply []byte) bool {
	if !in.srcP53 {
		return true
	}
	m := new(dns.Msg)
	if err := m.Unpack(reply); err != nil {
		return false
	}
	if len(m.Question) > 0 {
		return true
	}
	return isQU(in.packet)
}

// isQU reports whether the packed query carries the QU bit on any question
// (RFC 6762 §5.4: the top bit of qclass requests a unicast reply).
func isQU(packet []byte) bool {
	q := new(dns.Msg)
	if err := q.Unpack(packet); err != nil {
		return false
	}
	for _, question := range q.Question {
		if question.Qclass&0x8000 != 0 {
			return true
		}
	}
	return false
}

// senderAddr is the address a unicast reply is delivered to: the sender's own
// address as the responder sees it (the query's source). A wildcard-bound
// port-5353 socket reports 0.0.0.0, so the interface address is used instead.
func senderAddr(conn *net.UDPConn, in equivInput, ip4 net.IP) string {
	if in.srcP53 {
		return net.JoinHostPort(ip4.String(), "5353")
	}
	return conn.LocalAddr().String()
}

// startResponder launches a responder and returns a stop function that
// terminates it and waits for exit.
func startResponder(t *testing.T, bin string) func() {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, "-log-level=debug") //nolint:gosec // bin is a path this test just built
	ready := make(chan struct{})
	var once sync.Once
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		t.Fatalf("start responder: %v", err)
	}
	_ = pw.Close()

	go func() {
		defer func() { _ = pr.Close() }()
		buf := make([]byte, 4096)
		var seen []byte
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				seen = append(seen, buf[:n]...)
				if bytes.Contains(seen, []byte("listening")) {
					once.Do(func() { close(ready) })
				}
			}
			if err != nil {
				return
			}
		}
	}()

	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Log("responder did not log listening within 3s")
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}

// openEquivSender opens a UDP socket bound to local on ifname, joining the
// mDNS group so replies arrive.
func openEquivSender(ifname string, local *net.UDPAddr) (*net.UDPConn, error) {
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			ctrlErr := c.Control(func(fd uintptr) {
				if e := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); e != nil {
					sockErr = e
					return
				}
				if e := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1); e != nil {
					sockErr = e
					return
				}
				sockErr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, ifname)
			})
			if ctrlErr != nil {
				return ctrlErr
			}
			return sockErr
		},
	}
	fdConn, err := lc.ListenPacket(context.Background(), "udp4", local.String())
	if err != nil {
		return nil, err
	}
	conn := fdConn.(*net.UDPConn)

	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	var joinErr error
	if err := raw.Control(func(fd uintptr) {
		joinErr = joinMcastGroup(int(fd), ifname, net.ParseIP(mcastIP), int32(iface.Index))
	}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if joinErr != nil {
		_ = conn.Close()
		return nil, joinErr
	}
	return conn, nil
}

// writeEquivManifest captures a manifest from an existing binary, for
// regenerating testdata/equiv/manifest.json from the pre-refactor build.
func writeEquivManifest(t *testing.T, bin, ifname string, ip4 net.IP, path string) {
	t.Helper()
	stop := startResponder(t, bin)
	defer stop()

	results := driveInputs(t, ifname, ip4)
	m := equivManifest{}
	commitOut, err := exec.CommandContext(t.Context(), "git", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("git rev-parse HEAD: %v", err)
	}
	m.SourceCommit = string(bytes.TrimSpace(commitOut))
	inputs := equivInputs()
	for i, r := range results {
		c := equivManifestCase{
			Case:      r.name,
			Desc:      inputs[i].desc,
			PacketHex: hex.EncodeToString(inputs[i].packet),
			NoReply:   r.noReply,
		}
		if inputs[i].srcP53 {
			c.SrcPort = 5353
		}
		if !r.noReply {
			c.Target = r.target
			c.ReplyHex = hex.EncodeToString(r.reply)
		}
		m.Cases = append(m.Cases, c)
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil { //nolint:gosec // manifest is repo test data
		t.Fatalf("write manifest: %v", err)
	}
	fmt.Printf("wrote %s (%d cases)\n", path, len(m.Cases))
}
