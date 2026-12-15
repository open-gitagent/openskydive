// Tests of connecting to a D-Bus bus within a time limit.

package linux

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestABusThatNeverAnswersIsGivenUpOn checks that connecting to a bus that
// takes the connection but never answers its handshake fails once the
// limit has passed, rather than holding every AT-SPI call behind it.
func TestABusThatNeverAnswersIsGivenUpOn(t *testing.T) {
	dir, err := os.MkdirTemp("", "bus") // short: a socket's path has a small limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "bus")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() }) // held open, never answered
		}
	}()
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		c, err := connect("unix:path="+path, 200*time.Millisecond)
		if err == nil {
			c.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a bus that never answered was connected to")
		}
		t.Logf("after %v: %v", time.Since(start).Round(time.Millisecond), err)
	case <-time.After(10 * time.Second):
		t.Fatal("connecting to a bus that never answers did not give up")
	}
}
