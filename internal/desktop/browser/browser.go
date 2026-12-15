// The messages between the browser extension and the driver: each one's
// frame, as browsers frame native messages, and the errors of the link.

// Package browser links the driver to the browser extension. The browser
// starts the driver's program as its native messaging host and talks to it
// over its standard input and output; the host passes each message on to
// the driver running in the person's session, over a socket only the same
// user can open. The driver then calls the extension, and hears what it
// sends of its own, such as what a person did in a page while recording.
package browser

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// maxFrame is the most bytes a message may hold: the browsers' own limit
// for a message from an extension to its host, which a page's read can
// come near.
const maxFrame = 64 << 20

// maxToBrowser is the most bytes a browser takes in one message from its
// host, far less than it sends: a browser closes a host that sends more.
const maxToBrowser = 1 << 20

var (
	// ErrTooLarge is a frame longer than maxFrame.
	ErrTooLarge = errors.New("the message is larger than 64 MB")
	// ErrNoExtension is a call with no extension connected: the driver then
	// reads the window through accessibility.
	ErrNoExtension = errors.New("no browser extension is connected")
	// ErrInUse is a browser socket another driver is listening on.
	ErrInUse = errors.New("another driver is listening for the browser extension")
)

// ReadFrame reads one message: its length in four bytes, in the
// machine's own order as browsers write it (little-endian on every
// system the driver runs on), then its JSON.
func ReadFrame(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	if n > maxFrame {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLarge, n)
	}
	msg := make([]byte, n)
	if _, err := io.ReadFull(r, msg); err != nil {
		return nil, fmt.Errorf("read a message of %d bytes: %w", n, err)
	}
	return msg, nil
}

// WriteFrame writes one message, framed as ReadFrame reads it, in one
// write, so two writers holding a lock in turn never interleave.
func WriteFrame(w io.Writer, msg []byte) error {
	if len(msg) > maxFrame {
		return fmt.Errorf("%w: %d bytes", ErrTooLarge, len(msg))
	}
	b := make([]byte, 4+len(msg))
	binary.LittleEndian.PutUint32(b, uint32(len(msg)))
	copy(b[4:], msg)
	_, err := w.Write(b)
	return err
}
