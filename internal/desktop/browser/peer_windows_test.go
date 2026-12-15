// The same-user check on Windows, against a connection of the test's own.

package browser

import (
	"net"
	"os"
	"testing"
)

// TestTheCheckFindsWhoConnectedOnWindows checks that the Windows check
// learns which process is at the other end of a connection, this test's
// own, and lets it in as this user's.
func TestTheCheckFindsWhoConnectedOnWindows(t *testing.T) {
	path := sockPath(t)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if pid, err := peerProcess(conn); err != nil || pid != uint32(os.Getpid()) {
		t.Fatalf("the peer's process is %d, %v, want %d", pid, err, os.Getpid())
	}
	if err := sameUser(conn); err != nil {
		t.Errorf("a connection of this user's: %v", err)
	}
}
