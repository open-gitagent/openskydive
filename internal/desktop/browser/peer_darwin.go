// The same-user check of a connection to the browser socket, on macOS.

package browser

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// sameUser checks that the process at the other end of conn runs as this
// user, by the credentials the kernel keeps for a local socket.
func sameUser(conn net.Conn) error {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Xucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if int(cred.Uid) != os.Getuid() {
		return errOtherUser
	}
	return nil
}

// userDir is this user's folder for programs' own files.
func userDir() (string, error) {
	return os.UserConfigDir()
}
