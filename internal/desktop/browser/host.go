// The native messaging host: the browser starts the driver's program as
// it, and it passes each message between the extension and the driver.

package browser

import (
	"context"
	"io"
	"net"
	"sync"
	"time"
)

// driverHere is the event the host gives the extension each time it
// reaches the driver, so the extension says hello to it again; driverGone
// the one it gives when the driver's connection closes, so the extension
// stops what it did for that driver, as a recording.
var (
	driverHere = []byte(`{"event":"driver"}`)
	driverGone = []byte(`{"event":"driver_gone"}`)
)

// Host passes messages between the browser (in, out: the host's standard
// input and output) and the driver listening at path, until the browser
// closes in or ctx ends. A driver not listening yet, or gone as Comm Head
// restarts it, is dialled again every retry; what the extension sends
// meanwhile is dropped, as no one is there to hear it.
func Host(ctx context.Context, in io.Reader, out io.Writer, path string, retry time.Duration) error {
	var mu sync.Mutex
	var driver net.Conn // the driver's connection now, nil while there is none
	ended := make(chan error, 1)
	go func() {
		for {
			msg, err := ReadFrame(in)
			if err != nil {
				// The browser is gone: the driver's connection is closed,
				// so a read waiting on it ends too.
				mu.Lock()
				if driver != nil {
					driver.Close()
				}
				mu.Unlock()
				ended <- err
				return
			}
			mu.Lock()
			d := driver
			mu.Unlock()
			if d != nil {
				WriteFrame(d, msg) // a driver gone drops it; the dialler sees it go
			}
		}
	}()
	for {
		conn, err := net.Dial("unix", path)
		if err == nil {
			mu.Lock()
			driver = conn
			mu.Unlock()
			// Only this loop writes to the browser: its writes need no
			// lock.
			WriteFrame(out, driverHere)
			for {
				msg, err := ReadFrame(conn)
				if err != nil {
					break
				}
				if err := WriteFrame(out, msg); err != nil {
					conn.Close()
					return err // the browser is gone
				}
			}
			mu.Lock()
			driver = nil
			mu.Unlock()
			conn.Close()
			WriteFrame(out, driverGone)
		}
		select {
		case err := <-ended:
			if err == io.EOF {
				return nil // the browser closed the extension's port
			}
			return err
		case <-ctx.Done():
			return nil
		case <-time.After(retry):
		}
	}
}
