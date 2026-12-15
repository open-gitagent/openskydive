// Recording on Linux: the person's presses and keys through the X server's
// RECORD extension, and the element under a point through AT-SPI.

package linux

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb/record"
	"github.com/jezek/xgb/xproto"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

var _ desktop.Capturer = (*Backend)(nil)

// buttonNames are the buttons a recording reports; the wheel's (4 to 7)
// are not presses a step is made of.
var buttonNames = map[byte]string{1: "left", 2: "middle", 3: "right"}

// Watch calls seen with each of the person's button and key presses,
// until ctx ends; the data ending before that is an error, said then, and
// a server that cannot record is one at once. RECORD hands a connection
// every device event the server delivers, whichever window takes it. The
// context is made on the driver's own connection; its data comes on a
// second one, dialled and read raw, as the X library matches one reply to
// a request and RECORD answers its one request with a reply for every
// event.
func (b *Backend) Watch(ctx context.Context, seen func(desktop.Input)) error {
	c := b.x.c
	if err := record.Init(c); err != nil {
		return fmt.Errorf("the X server has no RECORD extension, which recording needs: %w", err)
	}
	km, err := b.x.keymap()
	if err != nil {
		return err
	}
	id, err := record.NewContextId(c)
	if err != nil {
		return fmt.Errorf("make the recording's context: %w", err)
	}
	ranges := []record.Range{{DeviceEvents: record.Range8{First: xproto.KeyPress, Last: xproto.ButtonPress}}}
	if err := record.CreateContextChecked(c, id, 0, 1, 1, []record.ClientSpec{record.CsAllClients}, ranges).Check(); err != nil {
		return fmt.Errorf("make the recording's context: %w", err)
	}
	defer record.FreeContext(c, id)
	c.ExtLock.RLock()
	major := c.Extensions["RECORD"]
	c.ExtLock.RUnlock()
	data, err := dialRaw(os.Getenv("DISPLAY"))
	if err != nil {
		return fmt.Errorf("connect to the X display again, for the recording's data: %w", err)
	}
	if err := data.enable(major, uint32(id)); err != nil {
		data.Close()
		return fmt.Errorf("start the recording's data: %w", err)
	}
	presses := make(chan press, 256)
	go func() {
		defer close(presses)
		data.read(presses)
	}()
	over, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
		case <-over:
		}
		// The server ends the data with the context disabled; the
		// connection closed ends the reader whatever it waits on.
		record.DisableContext(c, id)
		data.Close()
	}()
	for p := range presses {
		if in, ok := input(p, km); ok {
			seen(in)
		}
	}
	close(over)
	<-stopped
	if ctx.Err() == nil {
		return errors.New("the X server stopped sending the person's presses and keys")
	}
	return nil
}

// input is the press as the recorder takes it: a button at its point, or
// a key by the driver's name for it with the modifiers held; false for a
// wheel's notch or a key with no name, such as a modifier's own press.
func input(p press, km *keymap) (desktop.Input, bool) {
	if p.key {
		name := keyName(km.sym(xproto.Keycode(p.detail)))
		return desktop.Input{X: p.x, Y: p.y, Key: name, Mods: modifiers(p.state)}, name != ""
	}
	button, ok := buttonNames[p.detail]
	return desktop.Input{X: p.x, Y: p.y, Button: button, Mods: modifiers(p.state)}, ok
}

// ElementAt is the element at a point on the screen, in the front window
// there, after its ancestors from the window's root. AT-SPI is asked down
// from the window's frame for the element at the point, then the deepest
// one's parents are followed back up, as a browser answers with its
// deepest element at once and so skips the rows and containers between.
//
// A popup on top there, as a dropdown's open list, is in no listed
// window, and its elements lie under no element at the point on its
// window's frame, so the window it belongs to is given alone: the core
// then reads that window whole and finds the element by its place.
func (b *Backend) ElementAt(ctx context.Context, x, y int) (desktop.Window, []*desktop.Element, error) {
	ws, err := b.x.windows()
	if err != nil {
		return desktop.Window{}, nil, err
	}
	if popup, transient, pid := b.x.popupAt(x, y); popup != 0 {
		if w, ok := popupOwner(ws, transient, pid); ok {
			f, err := b.a.frame(ctx, w)
			if err != nil {
				return w, nil, err
			}
			return w, []*desktop.Element{{Role: "window", Name: w.Title, Ref: f}}, nil
		}
	}
	var w desktop.Window
	found := false
	for _, c := range ws {
		r := c.Bounds
		if !c.Minimized && x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H {
			w, found = c, true
			break
		}
	}
	if !found {
		return desktop.Window{}, nil, fmt.Errorf("no window at %d,%d", x, y)
	}
	f, err := b.a.frame(ctx, w)
	if err != nil {
		return w, nil, err
	}
	at := f
	for range maxDepth {
		var child ref
		if err := b.a.call(ctx, at, ifComponent+".GetAccessibleAtPoint", []any{&child}, int32(x), int32(y), uint32(0)); err != nil ||
			child.Bus == "" || child.Path == nullPath || child == at {
			break
		}
		at = child
	}
	var up []ref
	for r := at; r != f && len(up) < maxDepth; {
		up = append(up, r)
		p, err := b.a.parent(ctx, r)
		if err != nil || p.Path == nullPath || p.Bus == "" {
			break
		}
		r = p
	}
	chain := []*desktop.Element{{Role: "window", Name: w.Title, Ref: f}}
	for i := len(up) - 1; i >= 0; i-- {
		n, _, err := b.a.fetch(ctx, up[i], false)
		if err != nil {
			return w, nil, err
		}
		chain = append(chain, element(n))
	}
	return w, chain, nil
}

// parent is an element's parent.
func (a *atspi) parent(ctx context.Context, r ref) (ref, error) {
	var v dbus.Variant
	if err := a.call(ctx, r, ifProps+".Get", []any{&v}, ifAccessible, "Parent"); err != nil {
		return ref{}, err
	}
	var p ref
	if err := v.Store(&p); err != nil {
		return ref{}, fmt.Errorf("read an element's parent: %w", err)
	}
	return p, nil
}

// rawX is a plain X connection the driver reads itself, for RECORD's data.
type rawX struct {
	net.Conn
}

// dialRaw connects to the display, such as ":99", and sets the connection
// up with the cookie the display's authority file gives, if any.
func dialRaw(display string) (*rawX, error) {
	host, num, ok := strings.Cut(display, ":")
	if !ok {
		return nil, fmt.Errorf("no display in %q", display)
	}
	num, _, _ = strings.Cut(num, ".")
	n, err := strconv.Atoi(num)
	if err != nil {
		return nil, fmt.Errorf("no display number in %q", display)
	}
	var conn net.Conn
	switch {
	case strings.HasPrefix(host, "/"):
		conn, err = net.Dial("unix", host)
	case host == "" || host == "unix":
		conn, err = net.Dial("unix", "/tmp/.X11-unix/X"+num)
	default:
		conn, err = net.Dial("tcp", net.JoinHostPort(strings.TrimPrefix(host, "tcp/"), strconv.Itoa(6000+n)))
	}
	if err != nil {
		return nil, err
	}
	x := &rawX{conn}
	name, cookie := authority(num)
	if err := x.setup(name, cookie); err != nil {
		conn.Close()
		return nil, err
	}
	return x, nil
}

// authority is the display's cookie from $XAUTHORITY, else ~/.Xauthority;
// none for a server that asks for none.
func authority(display string) (string, []byte) {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", nil
		}
		path = home + "/.Xauthority"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil
	}
	host, _ := os.Hostname()
	return cookieIn(raw, host, display)
}

// setup sends the connection's setup, in this machine's byte order
// (little-endian, as every computer the driver runs on is), and reads the
// server's answer.
func (x *rawX) setup(name string, cookie []byte) error {
	pad := func(n int) int { return (4 - n%4) % 4 }
	req := []byte{'l', 0, 11, 0, 0, 0}
	req = binary.LittleEndian.AppendUint16(req, uint16(len(name)))
	req = binary.LittleEndian.AppendUint16(req, uint16(len(cookie)))
	req = append(req, 0, 0)
	req = append(req, name...)
	req = append(req, make([]byte, pad(len(name)))...)
	req = append(req, cookie...)
	req = append(req, make([]byte, pad(len(cookie)))...)
	if _, err := x.Write(req); err != nil {
		return err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(x, head); err != nil {
		return err
	}
	rest := make([]byte, int(binary.LittleEndian.Uint16(head[6:]))*4)
	if _, err := io.ReadFull(x, rest); err != nil {
		return err
	}
	if head[0] != 1 {
		reason := ""
		if n := int(head[1]); n <= len(rest) {
			reason = string(rest[:n])
		}
		return fmt.Errorf("the X server refused the connection: %s", strings.TrimSpace(reason))
	}
	return nil
}

// enable asks the server to send the context's data on this connection.
func (x *rawX) enable(major byte, ctx uint32) error {
	req := []byte{major, 5, 2, 0} // RECORD's EnableContext, 2 words long
	req = binary.LittleEndian.AppendUint32(req, ctx)
	_, err := x.Write(req)
	return err
}

// read hands each key and button press of the data replies to presses,
// until the server ends the data or the connection goes; a press that
// finds the queue full is dropped. An event the server sends every
// client, such as a keyboard map changed by the driver's own typing,
// comes here too and is passed over.
func (x *rawX) read(presses chan<- press) {
	head := make([]byte, 32)
	for {
		if _, err := io.ReadFull(x, head); err != nil {
			return
		}
		switch {
		case head[0] == 0: // an error: nothing more comes
			return
		case head[0] != 1: // an event, not a reply
			if head[0]&0x7f == 35 { // a generic event carries more
				if _, err := io.ReadFull(x, make([]byte, int(binary.LittleEndian.Uint32(head[4:]))*4)); err != nil {
					return
				}
			}
			continue
		}
		body := make([]byte, int(binary.LittleEndian.Uint32(head[4:]))*4)
		if _, err := io.ReadFull(x, body); err != nil {
			return
		}
		switch head[1] { // the reply's category
		case 0: // events from the server
			for _, p := range pressesIn(body) {
				select {
				case presses <- p:
				default:
				}
			}
		case 5: // the end of the data
			return
		}
	}
}

// Focused is where the element with the keyboard focus in the front
// window is, in pixels as ElementAt takes them. AT-SPI has no call that
// names it, so the window's tree is read for the element whose states say
// it has the focus.
func (b *Backend) Focused(ctx context.Context) (desktop.Rect, error) {
	ws, err := b.x.windows()
	if err != nil {
		return desktop.Rect{}, err
	}
	i := slices.IndexFunc(ws, func(w desktop.Window) bool { return w.Focused })
	if i < 0 {
		return desktop.Rect{}, errors.New("no window has the keyboard focus")
	}
	root, err := b.a.tree(ctx, ws[i])
	if err != nil {
		return desktop.Rect{}, err
	}
	el := focusedIn(root)
	if el == nil {
		return desktop.Rect{}, fmt.Errorf("no element of window %d has the keyboard focus", ws[i].ID)
	}
	return b.a.extents(ctx, el.Ref.(ref))
}

// focusedIn is the first element under el, depth first, that says it has
// the keyboard focus, or nil.
func focusedIn(el *desktop.Element) *desktop.Element {
	for _, c := range el.Children {
		if slices.Contains(c.States, "focused") {
			return c
		}
		if f := focusedIn(c); f != nil {
			return f
		}
	}
	return nil
}
