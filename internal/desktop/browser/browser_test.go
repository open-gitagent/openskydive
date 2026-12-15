// Tests for the browser link: the messages' frames, the host that passes
// them between the browser and the driver, and the driver's calls to the
// extension.

package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestAFrameIsItsLengthThenItsJSON checks that a message goes as its
// length, four bytes in the machine's order as browsers send it, then its
// JSON, and reads back the same; and that one past the limit is refused
// before it is read.
func TestAFrameIsItsLengthThenItsJSON(t *testing.T) {
	var b bytes.Buffer
	if err := WriteFrame(&b, []byte(`{"id":1}`)); err != nil {
		t.Fatal(err)
	}
	if got := b.Bytes(); len(got) != 12 || string(got[4:]) != `{"id":1}` {
		t.Fatalf("framed as %q", got)
	}
	msg, err := ReadFrame(&b)
	if err != nil || string(msg) != `{"id":1}` {
		t.Fatalf("read back %q, %v", msg, err)
	}
	big := []byte{0, 0, 0, 0x7f} // about 2 GB, little-endian
	if _, err := ReadFrame(bytes.NewReader(big)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a frame past the limit: %v", err)
	}
	if _, err := ReadFrame(bytes.NewReader(nil)); !errors.Is(err, io.EOF) {
		t.Errorf("no frame at all: %v", err)
	}
}

// extension is a pretend extension at the far end of a connection: it
// says hello first, when hello is set, and again each time its host says
// the driver is there, and answers each call with the call's name and
// params.
func extension(t *testing.T, conn io.ReadWriter, hello string) {
	t.Helper()
	if hello != "" {
		WriteFrame(conn, []byte(hello))
	}
	for {
		msg, err := ReadFrame(conn)
		if err != nil {
			return
		}
		var c struct {
			Event  string          `json:"event"`
			ID     int64           `json:"id"`
			Call   string          `json:"call"`
			Params json.RawMessage `json:"params"`
		}
		json.Unmarshal(msg, &c)
		if c.Event != "" {
			if c.Event == "driver" {
				WriteFrame(conn, []byte(`{"event":"hello","browser":"chrome"}`))
			}
			continue
		}
		if c.Call == "fail" {
			WriteFrame(conn, []byte(`{"id":`+itoa(c.ID)+`,"error":"no such element"}`))
			continue
		}
		reply, _ := json.Marshal(map[string]any{"id": c.ID, "result": map[string]any{"call": c.Call, "params": c.Params}})
		WriteFrame(conn, reply)
	}
}

// sockPath is a socket path in a short folder of its own, removed when the
// test ends: macOS takes a socket path of 104 bytes at most, which a
// test's own temporary folder can pass.
func sockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "osd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "b.sock")
}

// browsers waits for n browsers to be connected to l, and returns them.
func browsers(t *testing.T, l *Link, n int) []*Browser {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if bs := l.Browsers(); len(bs) == n {
			return bs
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d browsers connected, want %d", len(l.Browsers()), n)
		}
	}
}

// itoa writes n in decimal.
func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// TestTheDriverCallsTheExtensionAndHearsItsEvents checks that a call goes
// to the extension with an id and comes back as its result, an error as an
// error, and that what the extension sends of its own reaches the
// driver's events.
func TestTheDriverCallsTheExtensionAndHearsItsEvents(t *testing.T) {
	path := sockPath(t)
	events := make(chan json.RawMessage, 4)
	l, err := Listen(path, func(_ *Browser, e json.RawMessage) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go extension(t, conn, `{"event":"hello","browser":"chrome"}`)
	select {
	case e := <-events:
		if !strings.Contains(string(e), `"hello"`) {
			t.Errorf("the first event is %s", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event came")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b := browsers(t, l, 1)[0]
	got, err := b.Call(ctx, "read", map[string]any{"tab": 7})
	if err != nil || !strings.Contains(string(got), `"call":"read"`) || !strings.Contains(string(got), `"tab":7`) {
		t.Errorf("the call came back %s, %v", got, err)
	}
	if _, err := b.Call(ctx, "fail", nil); err == nil || !strings.Contains(err.Error(), "no such element") {
		t.Errorf("a call the extension fails: %v", err)
	}
}

// TestACallToABrowserGoneFailsAtOnce checks that a browser that closed is
// no longer among those connected, and a call to it fails at once, saying
// so, for the driver to read the window through accessibility instead.
func TestACallToABrowserGoneFailsAtOnce(t *testing.T) {
	path := sockPath(t)
	l, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	go extension(t, conn, `{"event":"hello","browser":"chrome"}`)
	b := browsers(t, l, 1)[0]
	conn.Close()
	browsers(t, l, 0)
	if l.Connected() {
		t.Error("the link says a browser is connected")
	}
	if _, err := b.Call(context.Background(), "read", nil); !errors.Is(err, ErrNoExtension) {
		t.Errorf("a call to a browser gone: %v", err)
	}
}

// TestACallLargerThanABrowserTakesIsRefused checks that a call over the
// 1 MB a browser takes from its host is refused before it is sent, as a
// browser closes a host that sends more, and that the browser stays
// connected and answers the next call.
func TestACallLargerThanABrowserTakesIsRefused(t *testing.T) {
	path := sockPath(t)
	l, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go extension(t, conn, `{"event":"hello","browser":"chrome"}`)
	b := browsers(t, l, 1)[0]
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got, err := b.Call(ctx, "set", map[string]any{"value": strings.Repeat("x", 1<<20)}); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Errorf("a call of over 1 MB: %.40s, %v", got, err)
	}
	if got, err := b.Call(ctx, "read", nil); err != nil || !strings.Contains(string(got), `"call":"read"`) {
		t.Errorf("the next call: %s, %v", got, err)
	}
}

// TestACallTheHostDoesNotTakeEndsAtItsDeadline checks that a call to a
// host that stops reading, as one whose browser hangs, fails once its
// context's deadline passes, rather than waiting on the write for good,
// and that the browser is then gone, as part of the call may have been
// sent.
//
// How much a host that never reads still takes depends on the system:
// Windows keeps a whole 900 KB call in the socket, Linux and macOS do
// not. So calls are made until one cannot be written, each ending by its
// deadline.
func TestACallTheHostDoesNotTakeEndsAtItsDeadline(t *testing.T) {
	path := sockPath(t)
	l, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	WriteFrame(conn, []byte(`{"event":"hello","browser":"chrome"}`)) // and never reads
	b := browsers(t, l, 1)[0]
	for calls := 1; ; calls++ {
		if calls > 100 {
			t.Fatal("the host took 100 calls of 900 KB it never read")
		}
		failed := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			_, err := b.Call(ctx, "set", map[string]any{"value": strings.Repeat("x", 900<<10)})
			failed <- err
		}()
		var err error
		select {
		case err = <-failed:
		case <-time.After(5 * time.Second):
			t.Fatalf("call %d, which the host never took, is still waiting past its deadline", calls)
		}
		if err == nil {
			t.Fatalf("call %d, which the host never read, succeeded", calls)
		}
		if strings.Contains(err.Error(), "send set") {
			break
		}
	}
	browsers(t, l, 0)
}

// failingOnce is a listener whose first accept fails, as one does when the
// driver has run out of file handles for a moment.
type failingOnce struct {
	net.Listener
	failed atomic.Bool
}

// Accept fails the first time, then accepts as its listener does.
func (f *failingOnce) Accept() (net.Conn, error) {
	if !f.failed.Swap(true) {
		return nil, errors.New("accept: too many open files")
	}
	return f.Listener.Accept()
}

// TestTheLinkAcceptsAgainAfterAFailure checks that a failure to accept
// one connection, which passes, does not stop the link taking the next:
// the browser that connects after it is linked.
func TestTheLinkAcceptsAgainAfterAFailure(t *testing.T) {
	path := sockPath(t)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l := newLink(&failingOnce{Listener: ln}, func(*Browser, json.RawMessage) {})
	t.Cleanup(func() { l.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go extension(t, conn, `{"event":"hello","browser":"chrome"}`)
	browsers(t, l, 1)
}

// TestTwoBrowsersStayConnectedAtOnce checks that a second browser's host
// takes nothing from the first: both stay connected, as two browsers, or
// two profiles of one, each run a host, and each answers its own calls.
func TestTwoBrowsersStayConnectedAtOnce(t *testing.T) {
	path := sockPath(t)
	l, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	for _, name := range []string{"chrome", "edge"} {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		go extension(t, conn, `{"event":"hello","browser":"`+name+`"}`)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i, b := range browsers(t, l, 2) {
		if got, err := b.Call(ctx, "ping", map[string]any{"n": i}); err != nil || !strings.Contains(string(got), `"n":`+itoa(int64(i))) {
			t.Errorf("browser %d answered %s, %v", i, got, err)
		}
	}
}

// TestTheHostPassesMessagesBothWaysAndWaitsForTheDriver checks that the
// host passes the browser's messages to the driver and the driver's to
// the browser, that it waits for a driver that is not listening yet, and
// reaches it again once it has restarted.
func TestTheHostPassesMessagesBothWaysAndWaitsForTheDriver(t *testing.T) {
	path := sockPath(t)
	fromBrowser, toHost := io.Pipe()
	fromHost, toBrowser := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Host(ctx, fromBrowser, toBrowser, path, 20*time.Millisecond)
	// The extension answers whatever the driver asks.
	go extension(t, struct {
		io.Reader
		io.Writer
	}{fromHost, toHost}, "")
	for range 2 { // the driver, then the driver once restarted
		l, err := Listen(path, func(*Browser, json.RawMessage) {})
		if err != nil {
			t.Fatal(err)
		}
		c, cancelCall := context.WithTimeout(ctx, 5*time.Second)
		got, err := browsers(t, l, 1)[0].Call(c, "ping", nil)
		cancelCall()
		if err != nil || !strings.Contains(string(got), `"call":"ping"`) {
			t.Fatalf("a call through the host: %s, %v", got, err)
		}
		l.Close()
	}
}

// TestTheHostSaysWhenTheDriverComesAndGoes checks that the host tells the
// extension when it reaches the driver, and when the driver is gone, so
// the extension stops what it did for it, as a recording.
func TestTheHostSaysWhenTheDriverComesAndGoes(t *testing.T) {
	path := sockPath(t)
	fromBrowser, toHost := io.Pipe()
	fromHost, toBrowser := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer toHost.Close()
	go Host(ctx, fromBrowser, toBrowser, path, 20*time.Millisecond)
	said := make(chan string, 8)
	go func() {
		for {
			msg, err := ReadFrame(fromHost)
			if err != nil {
				return
			}
			said <- string(msg)
		}
	}()
	next := func() string {
		select {
		case s := <-said:
			return s
		case <-time.After(5 * time.Second):
			return "nothing"
		}
	}
	l, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	if got := next(); got != `{"event":"driver"}` {
		t.Fatalf("with the driver there, the host said %s", got)
	}
	l.Close()
	if got := next(); got != `{"event":"driver_gone"}` {
		t.Errorf("with the driver gone, the host said %s", got)
	}
}

// TestASecondDriverLeavesTheFirstItsSocket checks that a driver starting
// while another listens at the socket takes nothing from it: it is told
// one listens already, and the first keeps its socket and the browser
// connected to it, whose calls go on.
func TestASecondDriverLeavesTheFirstItsSocket(t *testing.T) {
	path := sockPath(t)
	first, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go extension(t, conn, `{"event":"hello","browser":"chrome"}`)
	b := browsers(t, first, 1)[0]
	if second, err := Listen(path, func(*Browser, json.RawMessage) {}); !errors.Is(err, ErrInUse) {
		second.Close()
		t.Fatalf("a second driver at the socket: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if got := first.Browsers(); len(got) != 1 || got[0] != b {
		t.Fatalf("the first driver's browsers are now %v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got, err := b.Call(ctx, "ping", nil); err != nil || !strings.Contains(string(got), "ping") {
		t.Errorf("the first driver's call: %s, %v", got, err)
	}
	if _, err := net.Dial("unix", path); err != nil {
		t.Errorf("the first driver's socket is gone: %v", err)
	}
}

// TestAClosedLinkLeavesNoConnectionOpen checks that closing the driver's
// end closes every host's connection, one accepted just as it closes
// too, so each host hears the driver is gone. The moment cannot be chosen
// from outside, so it is tried many times, a little later each time.
func TestAClosedLinkLeavesNoConnectionOpen(t *testing.T) {
	for i := range 200 {
		path := sockPath(t)
		l, err := Listen(path, func(*Browser, json.RawMessage) {})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(i%20) * 50 * time.Microsecond)
		l.Close()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = conn.Read(make([]byte, 1))
		conn.Close()
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("try %d: the connection stayed open after the link closed", i)
		}
	}
}
