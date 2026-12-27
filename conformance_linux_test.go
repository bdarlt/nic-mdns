//go:build linux

package main

import (
	"fmt"
	"nic-mdns/internal/rfctest"
	"os"
	"testing"

	"go.uber.org/goleak"
)

// TestMain runs the whole package's tests, then checks the conformance index
// once and fails the run if it does not meet the harness contract.
//
// m.Run first, because [rfctest.Check] validates only the static index. A
// citation a table actually uses is checked by [rfctest.Require] inside the
// case that uses it, which is where a wrong citation is most readable.
func TestMain(m *testing.M) {
	code := m.Run()

	var err error
	if code == 0 {
		err = rfctest.Check()
	}

	goleak.VerifyTestMain(m)

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}
