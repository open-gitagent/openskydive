// The driver's end of the link: the socket the host connects to, the
// calls the driver makes to the extension, and the events it hears.

package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Link is the driver's end of the link to the extension: it listens on a
// socket only the same user can open, and takes each host that connects
// as a browser of its own, as each browser, and each profile of one, runs
// a host for its extension.
type Link struct {
	ln net.Listener

	mu       sync.Mutex
	handlers []func(*Browser, json.RawMessage) // each is given every event an extension sends
	browsers []*Browser                        // those connected, the first to connect first
	conns    map[net.Conn]bool                 // every connection open, a browser's or not yet
	closed   bool                              // Close has run: a connection accepted after is closed at once
}

// Browser is one browser's extension, connected through its host: the
// driver calls it, and hears what it sends of its own.
type Browser struct {
	conn net.Conn

	mu      sync.Mutex
	next    int64
	waiting map[int64]chan reply
	gone    bool // its connection closed
}

// reply is the extension's answer to one call.
type reply struct {
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

// Listen listens at path, in a folder only this user may open, and
// passes each event an extension sends to onEvent, with the browser it
// came from, one at a time for each browser.
func Listen(path string, onEvent func(*Browser, json.RawMessage)) (*Link, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make the folder of the browser socket: %w", err)
	}
	// A socket another driver listens on is left to it: taking it would
	// cut that driver off from its browser for good. One left by a driver
	// that stopped answers no dial, and is removed.
	if conn, err := net.Dial("unix", path); err == nil {
		conn.Close()
		return nil, fmt.Errorf("%w at %s", ErrInUse, path)
	}
	os.Remove(path) // none is fine
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen for the browser extension: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("keep the browser socket to this user: %w", err)
	}
	return newLink(ln, onEvent), nil
}

// newLink is the link taking each connection ln accepts, as Listen gives
// it.
func newLink(ln net.Listener, onEvent func(*Browser, json.RawMessage)) *Link {
	l := &Link{ln: ln, handlers: []func(*Browser, json.RawMessage){onEvent}, conns: map[net.Conn]bool{}}
	go l.accept()
	return l
}

// Close stops listening, and closes every connection, so each host
// learns the driver is gone.
func (l *Link) Close() error {
	err := l.ln.Close()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for conn := range l.conns {
		conn.Close()
	}
	return err
}

// Handle gives each event an extension sends to h too. h must not call
// the extension itself, as the answer would wait behind it.
func (l *Link) Handle(h func(*Browser, json.RawMessage)) {
	l.mu.Lock()
	l.handlers = append(l.handlers, h)
	l.mu.Unlock()
}

// Browsers are the browsers connected now, the first to connect first.
func (l *Link) Browsers() []*Browser {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.browsers)
}

// Connected reports whether any browser's extension is connected now.
func (l *Link) Connected() bool {
	return len(l.Browsers()) > 0
}

// acceptRetry is how long accept waits after a failure before it tries
// again.
const acceptRetry = 100 * time.Millisecond

// accept takes each connection made as this user, until the listener is
// closed. Any other failure passes, as running out of file handles for a
// moment: it waits a little and accepts again.
func (l *Link) accept() {
	for {
		conn, err := l.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(acceptRetry)
			continue
		}
		if err := sameUser(conn); err != nil {
			conn.Close()
			continue
		}
		// Kept before it is read, so a Close from now on closes it; one
		// accepted as the link closes is closed at once.
		l.mu.Lock()
		closed := l.closed
		if !closed {
			l.conns[conn] = true
		}
		l.mu.Unlock()
		if closed {
			conn.Close()
			return
		}
		go l.read(conn)
	}
}

// read reads conn's messages until it closes: each answer goes to the call
// waiting for it, each event to the handlers. The connection is a browser
// from its first message on, so one that only tries the socket, as a
// second driver does to learn whether one listens, never counts as one.
// Once it closes, the browser is gone, and the calls still waiting fail.
func (l *Link) read(conn net.Conn) {
	defer conn.Close()
	b := &Browser{conn: conn, waiting: map[int64]chan reply{}}
	known := false
	for {
		msg, err := ReadFrame(conn)
		if err != nil {
			break
		}
		if !known {
			known = true
			l.mu.Lock()
			l.browsers = append(l.browsers, b)
			l.mu.Unlock()
		}
		var m struct {
			ID    *int64 `json:"id"`
			Event string `json:"event"`
			reply
		}
		if json.Unmarshal(msg, &m) != nil {
			continue // a message that is no JSON object says nothing
		}
		if m.Event != "" || m.ID == nil {
			l.mu.Lock()
			handlers := slices.Clone(l.handlers)
			l.mu.Unlock()
			for _, h := range handlers {
				h(b, msg)
			}
			continue
		}
		b.mu.Lock()
		ch := b.waiting[*m.ID]
		delete(b.waiting, *m.ID)
		b.mu.Unlock()
		if ch != nil {
			ch <- m.reply
		}
	}
	// The browser is gone before it leaves the list, so whoever no longer
	// finds it there finds its calls failing as gone too.
	b.mu.Lock()
	b.gone = true
	for id, ch := range b.waiting {
		ch <- reply{Error: ErrNoExtension.Error()}
		delete(b.waiting, id)
	}
	b.mu.Unlock()
	l.mu.Lock()
	delete(l.conns, conn)
	l.browsers = slices.DeleteFunc(l.browsers, func(o *Browser) bool { return o == b })
	l.mu.Unlock()
}

// Call calls the extension's call with params, and returns its result. It
// fails at once with ErrNoExtension when the browser is gone, and with
// the extension's own words when it could not do the call. A call over
// the 1 MB a browser takes is refused before it is sent.
func (b *Browser) Call(ctx context.Context, call string, params any) (json.RawMessage, error) {
	b.mu.Lock()
	if b.gone {
		b.mu.Unlock()
		return nil, ErrNoExtension
	}
	b.next++
	id := b.next
	msg, err := json.Marshal(map[string]any{"id": id, "call": call, "params": params})
	if err == nil && len(msg) > maxToBrowser {
		err = fmt.Errorf("the call is %d bytes, over the 1 MB a browser takes", len(msg))
	}
	if err != nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("the extension's %s: %w", call, err)
	}
	ch := make(chan reply, 1)
	b.waiting[id] = ch
	// Under the lock, so two calls never interleave; by ctx's deadline,
	// as a host whose browser hangs stops reading.
	deadline, _ := ctx.Deadline()
	err = b.conn.SetWriteDeadline(deadline)
	if err == nil {
		err = WriteFrame(b.conn, msg)
	}
	b.mu.Unlock()
	if err != nil {
		// The connection broke, or took only part of the call: the
		// browser is gone all the same, and closing it says so to its
		// reader and its host.
		b.conn.Close()
		b.forget(id)
		return nil, fmt.Errorf("%w: send %s: %v", ErrNoExtension, call, err)
	}
	select {
	case r := <-ch:
		if r.Error == ErrNoExtension.Error() {
			return nil, ErrNoExtension
		}
		if r.Error != "" {
			return nil, fmt.Errorf("the extension's %s: %s", call, r.Error)
		}
		return r.Result, nil
	case <-ctx.Done():
		b.forget(id)
		return nil, fmt.Errorf("the extension's %s: %w", call, context.Cause(ctx))
	}
}

// forget drops call id, which no one waits for any more.
func (b *Browser) forget(id int64) {
	b.mu.Lock()
	delete(b.waiting, id)
	b.mu.Unlock()
}
