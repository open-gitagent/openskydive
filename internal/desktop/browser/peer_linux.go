// The same-user check of a connection to the browser socket, on Linux.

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
	var cred *unix.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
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

// userDir is this user's folder for programs' own files: the session's
// runtime folder, which only this user may open, or else their config
// folder.
func userDir() (string, error) {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return dir, nil
	}
	return os.UserConfigDir()
}
