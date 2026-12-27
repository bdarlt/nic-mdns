//go:build linux

package main

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// loopbackPair returns a responder socket and a querying socket on
// 127.0.0.1, so the loop can be driven without a multicast interface.
func loopbackPair(t *testing.T) (*net.UDPConn, *net.UDPConn) {
	t.Helper()
	responder, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("listen responder: %v", err)
	}
	t.Cleanup(func() { _ = responder.Close() })

	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		_ = responder.Close()
		t.Fatalf("listen client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return responder, client
}

// sendQuery sends an A query for name to dst from client and returns the
// decoded reply, or an error if no reply arrives in time.
func sendQuery(t *testing.T, client *net.UDPConn, dst *net.UDPAddr, name string) (*dns.Msg, error) {
	t.Helper()
	q := new(dns.Msg)
	q.Id = 0x1234
	q.Question = []dns.Question{{Name: name, Qtype: dns.TypeA, Qclass: dns.ClassINET}}
	packet, err := q.Pack()
	if err != nil {
		return nil, err
	}
	if _, err = client.WriteToUDP(packet, dst); err != nil {
		return nil, err
	}

	buf := make([]byte, mdnsMaxMsgSize)
	if err = client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return nil, err
	}
	n, _, err := client.ReadFromUDP(buf)
	if err != nil {
		return nil, err
	}
	resp := new(dns.Msg)
	if err := resp.Unpack(buf[:n]); err != nil {
		return nil, err
	}
	return resp, nil
}

// loopListener builds a listener whose open returns the sockets from opens,
// with a sleep that returns immediately so retry backoffs do not block tests.
func loopListener(
	t *testing.T, cfg config, dst *net.UDPAddr, open socketOpener,
) *listener {
	t.Helper()
	return &listener{
		cfg:    cfg,
		ifname: "lo",
		dst:    dst,
		open:   open,
		ipOf:   func(string) (net.IP, error) { return net.IPv4(127, 0, 0, 1), nil },
		sleep:  func(context.Context, time.Duration) {},
	}
}

// TestListenerRun_SetupErrorThenSuccess: an open failure is retried and the
// next open succeeds and answers a query.
func TestListenerRun_SetupErrorThenSuccess(t *testing.T) {
	responder, client := loopbackPair(t)
	dst := responder.LocalAddr().(*net.UDPAddr)

	var opens atomic.Int32
	l := loopListener(t, handlerConfig(), dst, func(string) (*net.UDPConn, error) {
		if opens.Add(1) == 1 {
			return nil, errors.New("open boom")
		}
		return responder, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.run(ctx)
	}()

	resp, err := sendQuery(t, client, dst, "home.local.")
	if err != nil {
		cancel()
		<-done
		t.Fatalf("query after setup retry: %v", err)
	}
	if len(resp.Answer) == 0 {
		t.Fatalf("reply carried no answers")
	}
	if got := opens.Load(); got < 2 {
		t.Errorf("open called %d times, want at least 2 (one failure then success)", got)
	}

	cancel()
	<-done
}

// TestListenerRun_CancelWhileReading: cancelling the context returns run and
// leaves no goroutine behind (goleak proves the latter).
func TestListenerRun_CancelWhileReading(t *testing.T) {
	responder, _ := loopbackPair(t)
	dst := responder.LocalAddr().(*net.UDPAddr)

	opened := make(chan struct{})
	l := loopListener(t, handlerConfig(), dst, func(string) (*net.UDPConn, error) {
		close(opened)
		return responder, nil
	})

	// Mark the socket as opened before blocking on read.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.run(ctx)
	}()

	<-opened
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after cancel while reading")
	}

	// The socket must be closed: a further read fails immediately.
	if _, _, err := responder.ReadFromUDP(make([]byte, 1)); err == nil {
		t.Error("responder socket still open after cancel")
	}
}

// TestListenerRun_CancelWhileSleeping: cancelling during the retry backoff
// returns promptly even with the production sleep (nil sleep func).
func TestListenerRun_CancelWhileSleeping(t *testing.T) {
	l := &listener{
		cfg:    handlerConfig(),
		ifname: "lo",
		dst:    &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5353},
		open:   func(string) (*net.UDPConn, error) { return nil, errors.New("open boom") },
		ipOf:   func(string) (net.IP, error) { return nil, nil },
		// sleep nil means time.Sleep in production; wait honours ctx.
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.run(ctx)
	}()

	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case <-done:
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Errorf("cancel took %v, want < 200ms", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after cancel while sleeping")
	}
}

// TestListenerRun_ReadErrorReopens: a read error closes the socket, the loop
// reopens it, and the next query is answered.
func TestListenerRun_ReadErrorReopens(t *testing.T) {
	first, client := loopbackPair(t)
	second, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("listen second: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })

	// The client needs to send to whichever socket is current. Both share the
	// loopback interface, so the test drives the second socket's address once
	// it is the live one.
	var opens atomic.Int32
	firstAddr := first.LocalAddr().(*net.UDPAddr)
	secondAddr := second.LocalAddr().(*net.UDPAddr)

	l := loopListener(t, handlerConfig(), firstAddr, func(string) (*net.UDPConn, error) {
		if opens.Add(1) == 1 {
			return first, nil
		}
		return second, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.run(ctx)
	}()

	// Force a read error on the first socket by closing it under the loop.
	if err = first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}

	// Wait for the reopen, then query the second socket's address.
	deadline := time.Now().Add(2 * time.Second)
	for opens.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if opens.Load() < 2 {
		cancel()
		<-done
		t.Fatal("listener did not reopen after read error")
	}

	resp, err := sendQuery(t, client, secondAddr, "home.local.")
	if err != nil {
		cancel()
		<-done
		t.Fatalf("query after reopen: %v", err)
	}
	if len(resp.Answer) == 0 {
		t.Fatalf("reply after reopen carried no answers")
	}

	cancel()
	<-done
}

// TestListenInterface_CallsWgDone: the wrapper delegates to run and calls
// wg.Done when the context is cancelled.
func TestListenInterface_CallsWgDone(t *testing.T) {
	prev := listenContext
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	listenContext = ctx
	t.Cleanup(func() { listenContext = prev })

	// A cancelled context returns before open is called, so no socket is
	// needed and the real openMcastSocket is never reached.
	var wg sync.WaitGroup
	wg.Add(1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		listenInterface(handlerConfig(), "lo", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5353}, &wg)
	}()

	wgDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(wgDone)
	}()

	select {
	case <-wgDone:
	case <-time.After(2 * time.Second):
		t.Fatal("listenInterface did not call wg.Done")
	}
	<-done
}
