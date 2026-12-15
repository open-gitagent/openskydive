// The same-user check of a connection to the browser socket, on Windows.

package browser

import (
	"fmt"
	"net"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// getPeerPID is the socket control that gives the process at the other end
// of a local socket (SIO_AF_UNIX_GETPEERPID in Windows' afunix.h).
const getPeerPID = 0x58000100

// sameUser checks that the process at the other end of conn runs as this
// user: the socket gives the process's id, and the process's token its
// user. A process that cannot be asked, as one already gone, is refused.
func sameUser(conn net.Conn) error {
	pid, err := peerProcess(conn)
	if err != nil {
		return err
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Errorf("open process %d at the browser socket: %w", pid, err)
	}
	defer windows.CloseHandle(p)
	var token windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY, &token); err != nil {
		return fmt.Errorf("read the user of process %d: %w", pid, err)
	}
	defer token.Close()
	peer, err := token.GetTokenUser()
	if err != nil {
		return fmt.Errorf("read the user of process %d: %w", pid, err)
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("read this process's user: %w", err)
	}
	if !peer.User.Sid.Equals(me.User.Sid) {
		return errOtherUser
	}
	return nil
}

// peerProcess is the id of the process at the other end of conn, a local
// socket.
func peerProcess(conn net.Conn) (uint32, error) {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid, n uint32
	var ierr error
	if err := raw.Control(func(fd uintptr) {
		ierr = windows.WSAIoctl(windows.Handle(fd), getPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	}); err != nil {
		return 0, err
	}
	if ierr != nil {
		return 0, fmt.Errorf("ask the browser socket which process connected: %w", ierr)
	}
	return pid, nil
}

// userDir is this user's local application data folder.
func userDir() (string, error) {
	return os.UserCacheDir()
}
