// Where the browser socket is, in this user's own folder for the agent,
// and who may open it.

package browser

import (
	"errors"
	"fmt"
	"path/filepath"
)

// errOtherUser is a connection from a process another user runs, which
// the link closes at once (sameUser, each system's own).
var errOtherUser = errors.New("the browser socket was opened by another user")

// socketName is the browser socket's file name in its folder.
const socketName = "browser.sock"

// SocketPath is where the driver listens for the host, in a folder of this
// user's that other users cannot open.
func SocketPath() (string, error) {
	dir, err := userDir()
	if err != nil {
		return "", fmt.Errorf("find this user's folder for the browser socket: %w", err)
	}
	return filepath.Join(dir, "OpenSkydive", socketName), nil
}
