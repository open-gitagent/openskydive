// Connecting to a D-Bus bus, the session's or AT-SPI's, within a time
// limit. It calls no desktop, so it is tested on any computer.

package linux

import (
	"context"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// connect connects to the bus at address, such as
// "unix:path=/run/user/1000/bus", and has it say hello, within limit. A
// bus that takes the connection but never answers would otherwise hold
// the caller, and every AT-SPI call queued behind it, forever.
//
// The D-Bus library closes a connection once the context it was made with
// ends, and its handshake has no limit of its own: the context ends when
// the limit passes, which closes the connection under a handshake still
// waiting, and is never ended once the handshake is done.
func connect(address string, limit time.Duration) (*dbus.Conn, error) {
	life, end := context.WithCancel(context.Background())
	timer := time.AfterFunc(limit, end)
	c, err := dbus.Connect(address, dbus.WithContext(life))
	if !timer.Stop() {
		if err == nil {
			c.Close()
		}
		return nil, fmt.Errorf("connect to the bus at %s: no answer within %v", address, limit)
	}
	if err != nil {
		end()
		return nil, fmt.Errorf("connect to the bus at %s: %w", address, err)
	}
	return c, nil
}
