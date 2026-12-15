// The X side of the desktop: windows through the window manager's EWMH
// properties and messages, the pointer and keyboard through XTEST, and
// pictures of the screen through GetImage.

package linux

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// x11 is one connection to the X server named by $DISPLAY.
type x11 struct {
	c     *xgb.Conn
	setup *xproto.SetupInfo
	scr   *xproto.ScreenInfo
	root  xproto.Window

	amu   sync.Mutex
	atoms map[string]xproto.Atom

	in sync.Mutex // one input sequence at a time, so two never interleave
}

// The core protocol's event codes, as XTEST takes them.
const (
	keyPress      = 2
	keyRelease    = 3
	buttonPress   = 4
	buttonRelease = 5
	motionNotify  = 6
)

// dialX connects to the X server and checks it has XTEST, without which no
// input can be sent.
func dialX() (*x11, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("connect to the X display %q (Wayland is not supported): %w", os.Getenv("DISPLAY"), err)
	}
	if err := xtest.Init(c); err != nil {
		c.Close()
		return nil, fmt.Errorf("the X server has no XTEST extension, so no input can be sent: %w", err)
	}
	setup := xproto.Setup(c)
	scr := setup.DefaultScreen(c)
	go dropEvents(c)
	return &x11{c: c, setup: setup, scr: scr, root: scr.Root, atoms: map[string]xproto.Atom{}}, nil
}

// dropEvents reads and drops the events and the errors X sends a
// connection unasked, until the connection closes. X tells every client
// of each change to the keyboard map, the driver's own typing among them,
// and the X library stops reading replies once 5,000 of these wait
// unread, which would hang every call after.
func dropEvents(c *xgb.Conn) {
	for {
		if ev, err := c.WaitForEvent(); ev == nil && err == nil {
			return
		}
	}
}

// atom is the atom of a name, asked of the server once and then kept.
func (x *x11) atom(name string) xproto.Atom {
	x.amu.Lock()
	defer x.amu.Unlock()
	if a, ok := x.atoms[name]; ok {
		return a
	}
	r, err := xproto.InternAtom(x.c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return xproto.AtomNone
	}
	x.atoms[name] = r.Atom
	return r.Atom
}

// prop reads a window's property, whatever its type.
func (x *x11) prop(w xproto.Window, name string) (*xproto.GetPropertyReply, error) {
	return xproto.GetProperty(x.c, false, w, x.atom(name), xproto.GetPropertyTypeAny, 0, 1<<20).Reply()
}

// windowList reads a property that holds a list of windows or atoms.
func (x *x11) windowList(w xproto.Window, name string) []xproto.Window {
	r, err := x.prop(w, name)
	if err != nil || r.Format != 32 {
		return nil
	}
	out := make([]xproto.Window, 0, r.ValueLen)
	for i := 0; i+4 <= len(r.Value) && len(out) < int(r.ValueLen); i += 4 {
		out = append(out, xproto.Window(xgb.Get32(r.Value[i:])))
	}
	return out
}

// cardinal reads a property that holds one number.
func (x *x11) cardinal(w xproto.Window, name string) (uint32, bool) {
	r, err := x.prop(w, name)
	if err != nil || r.Format != 32 || r.ValueLen == 0 || len(r.Value) < 4 {
		return 0, false
	}
	return xgb.Get32(r.Value), true
}

// text reads a property that holds a string: UTF8_STRING as it is, and
// STRING, which is Latin-1, turned into UTF-8.
func (x *x11) text(w xproto.Window, name string) string {
	r, err := x.prop(w, name)
	if err != nil || r.Format != 8 || len(r.Value) == 0 {
		return ""
	}
	v := r.Value[:min(int(r.ValueLen), len(r.Value))]
	if r.Type == x.atom("UTF8_STRING") || utf8.Valid(v) {
		return strings.TrimRight(string(v), "\x00")
	}
	rs := make([]rune, len(v))
	for i, b := range v {
		rs[i] = rune(b)
	}
	return strings.TrimRight(string(rs), "\x00")
}

// managed reports whether a window manager that follows EWMH runs. An app
// takes keys only once a window manager has made its window active, so
// without one, input goes nowhere useful.
func (x *x11) managed() bool {
	ws := x.windowList(x.root, "_NET_SUPPORTING_WM_CHECK")
	return len(ws) == 1 && ws[0] != 0
}

// active is the window with the keyboard focus: the window manager's
// active window, else the X server's input focus.
func (x *x11) active() xproto.Window {
	if ws := x.windowList(x.root, "_NET_ACTIVE_WINDOW"); len(ws) > 0 {
		return ws[0]
	}
	if r, err := xproto.GetInputFocus(x.c).Reply(); err == nil {
		return r.Focus
	}
	return 0
}

// Window states and requests, as ICCCM and EWMH spell them.
const (
	iconicState = 3 // WM_STATE's, and WM_CHANGE_STATE's, for a minimised window
	stateRemove = 0 // _NET_WM_STATE's actions
	stateAdd    = 1
	sourcePager = 2 // a request from a tool acting for a person, not from the app
)

// wmState reads a window's _NET_WM_STATE: whether the window manager has
// hidden it (minimised), and whether it is maximised both ways.
func (x *x11) wmState(w xproto.Window) (hidden, maximized bool) {
	vert, horz := false, false
	for _, a := range x.windowList(w, "_NET_WM_STATE") {
		switch xproto.Atom(a) {
		case x.atom("_NET_WM_STATE_HIDDEN"):
			hidden = true
		case x.atom("_NET_WM_STATE_MAXIMIZED_VERT"):
			vert = true
		case x.atom("_NET_WM_STATE_MAXIMIZED_HORZ"):
			horz = true
		}
	}
	return hidden, vert && horz
}

// iconic reports a window its window manager has minimised, as ICCCM's
// WM_STATE or EWMH's hidden state says.
func (x *x11) iconic(w xproto.Window) bool {
	if s, ok := x.cardinal(w, "WM_STATE"); ok && s == iconicState {
		return true
	}
	hidden, _ := x.wmState(w)
	return hidden
}

// windows lists the top-level windows front to back: those on the screen,
// and the minimised ones without bounds. Panels and the desktop itself are
// left out, and so is a window that is unmapped but not minimised, which
// its app has hidden.
func (x *x11) windows() ([]desktop.Window, error) {
	stack := x.windowList(x.root, "_NET_CLIENT_LIST_STACKING") // bottom to top
	if len(stack) == 0 {
		stack = x.windowList(x.root, "_NET_CLIENT_LIST")
	}
	if len(stack) == 0 && !x.managed() {
		r, err := xproto.QueryTree(x.c, x.root).Reply()
		if err != nil {
			return nil, fmt.Errorf("list windows: %w", err)
		}
		stack = r.Children
	}
	active := x.active()
	skip := map[xproto.Atom]bool{x.atom("_NET_WM_WINDOW_TYPE_DOCK"): true, x.atom("_NET_WM_WINDOW_TYPE_DESKTOP"): true}
	out := []desktop.Window{}
	for i := len(stack) - 1; i >= 0; i-- {
		w := stack[i]
		attrs, err := xproto.GetWindowAttributes(x.c, w).Reply()
		if err != nil || attrs.Class == xproto.WindowClassInputOnly {
			continue // closed since the list was read
		}
		minimized := attrs.MapState != xproto.MapStateViewable
		if minimized && !x.iconic(w) {
			continue
		}
		if types := x.windowList(w, "_NET_WM_WINDOW_TYPE"); len(types) > 0 && skip[xproto.Atom(types[0])] {
			continue
		}
		var b desktop.Rect
		if !minimized {
			if b, err = x.bounds(w); err != nil || b.W <= 0 || b.H <= 0 {
				continue
			}
		}
		title := x.text(w, "_NET_WM_NAME")
		if title == "" {
			title = x.text(w, "WM_NAME")
		}
		pid, _ := x.cardinal(w, "_NET_WM_PID")
		_, maximized := x.wmState(w)
		out = append(out, desktop.Window{ID: int64(w), PID: int(pid), App: x.appName(w, int(pid)), Title: title, Bounds: b,
			Focused: w == active && !minimized, Minimized: minimized, Maximized: maximized && !minimized})
	}
	return out, nil
}

// bounds is a window's client area, the frame the window manager draws
// around it left out, in screen pixels.
func (x *x11) bounds(w xproto.Window) (desktop.Rect, error) {
	g, err := xproto.GetGeometry(x.c, xproto.Drawable(w)).Reply()
	if err != nil {
		return desktop.Rect{}, err
	}
	t, err := xproto.TranslateCoordinates(x.c, w, x.root, 0, 0).Reply()
	if err != nil {
		return desktop.Rect{}, err
	}
	return desktop.Rect{X: int(t.DstX), Y: int(t.DstY), W: int(g.Width), H: int(g.Height)}, nil
}

// popupAt is the popup on top at a point, such as a menu or a dropdown's
// open list: a window the window manager does not manage
// (override-redirect), which the window list leaves out, with the window
// it is transient for and its process; 0 when a managed window, or
// nothing, is on top there.
func (x *x11) popupAt(px, py int) (popup, transient xproto.Window, pid int) {
	tree, err := xproto.QueryTree(x.c, x.root).Reply()
	if err != nil {
		return 0, 0, 0
	}
	for i := len(tree.Children) - 1; i >= 0; i-- { // the top first
		w := tree.Children[i]
		attrs, err := xproto.GetWindowAttributes(x.c, w).Reply()
		if err != nil || attrs.MapState != xproto.MapStateViewable || attrs.Class == xproto.WindowClassInputOnly {
			continue
		}
		r, err := x.bounds(w)
		if err != nil || px < r.X || py < r.Y || px >= r.X+r.W || py >= r.Y+r.H {
			continue
		}
		if !attrs.OverrideRedirect {
			return 0, 0, 0
		}
		var owner xproto.Window
		if ws := x.windowList(w, "WM_TRANSIENT_FOR"); len(ws) > 0 {
			owner = ws[0]
		}
		p, _ := x.cardinal(w, "_NET_WM_PID")
		return w, owner, int(p)
	}
	return 0, 0, 0
}

// appName is the app a window belongs to, by its class (WM_CLASS's second
// part names the app), else by its process's name.
func (x *x11) appName(w xproto.Window, pid int) string {
	r, err := x.prop(w, "WM_CLASS")
	if err == nil && r.Format == 8 {
		parts := strings.Split(strings.TrimRight(string(r.Value), "\x00"), "\x00")
		if len(parts) == 2 && parts[1] != "" {
			return parts[1]
		}
	}
	if pid > 0 {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

// activate brings a window to the front and gives it the focus, through
// the window manager when one runs, and waits until it has.
func (x *x11) activate(ctx context.Context, w xproto.Window) error {
	if x.managed() {
		if err := x.message(w, "_NET_ACTIVE_WINDOW", sourcePager, xproto.TimeCurrentTime, uint32(x.active())); err != nil {
			return fmt.Errorf("ask the window manager to activate window %d: %w", w, err)
		}
	} else {
		if err := xproto.ConfigureWindowChecked(x.c, w, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove}).Check(); err != nil {
			return fmt.Errorf("raise window %d: %w", w, err)
		}
		if err := xproto.SetInputFocusChecked(x.c, xproto.InputFocusParent, w, xproto.TimeCurrentTime).Check(); err != nil {
			return fmt.Errorf("focus window %d: %w", w, err)
		}
	}
	for x.active() != w {
		select {
		case <-ctx.Done():
			return fmt.Errorf("window %d did not come to the front", w)
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}

// message asks the window manager something about window w: a client
// message sent to the root window, as EWMH and ICCCM have it.
func (x *x11) message(w xproto.Window, typ string, data ...uint32) error {
	d := make([]uint32, 5)
	copy(d, data)
	ev := xproto.ClientMessageEvent{Format: 32, Window: w, Type: x.atom(typ), Data: xproto.ClientMessageDataUnionData32New(d)}
	mask := uint32(xproto.EventMaskSubstructureRedirect | xproto.EventMaskSubstructureNotify)
	return xproto.SendEventChecked(x.c, false, x.root, mask, string(ev.Bytes())).Check()
}

// supports reports whether a window manager runs that says it takes an
// EWMH hint (_NET_SUPPORTED).
func (x *x11) supports(hint string) bool {
	return x.managed() && slices.Contains(x.windowList(x.root, "_NET_SUPPORTED"), xproto.Window(x.atom(hint)))
}

// setState minimises a window (ICCCM's WM_CHANGE_STATE), or maximises or
// restores it (EWMH's _NET_WM_STATE), through the window manager. A
// minimised window is brought back by activating it, as its taskbar button
// does.
func (x *x11) setState(ctx context.Context, w xproto.Window, state string) error {
	if !x.managed() {
		return fmt.Errorf("no window manager runs to %s window %d", state, w)
	}
	if state == "minimize" {
		return x.message(w, "WM_CHANGE_STATE", iconicState)
	}
	if !x.supports("_NET_WM_STATE_MAXIMIZED_VERT") {
		return errors.New("the window manager does not maximise or restore windows")
	}
	if x.iconic(w) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := x.activate(ctx, w); err != nil {
			return err
		}
	}
	action := uint32(stateAdd)
	switch _, maximized := x.wmState(w); {
	case state == "restore" && !maximized:
		return nil
	case state == "restore":
		action = stateRemove
	}
	// One request for each direction: some window managers take only a
	// request's first state.
	for _, way := range []string{"_NET_WM_STATE_MAXIMIZED_VERT", "_NET_WM_STATE_MAXIMIZED_HORZ"} {
		if err := x.message(w, "_NET_WM_STATE", action, uint32(x.atom(way)), 0, sourcePager); err != nil {
			return err
		}
	}
	return nil
}

// place moves and sizes a window's client area to r, as bounds reads it:
// through the window manager's _NET_MOVERESIZE_WINDOW with static gravity
// (r is the client area, not the frame around it) where it takes it, else
// as a configure request. A maximised window is restored first.
func (x *x11) place(ctx context.Context, w xproto.Window, r desktop.Rect) error {
	if _, maximized := x.wmState(w); maximized {
		if err := x.setState(ctx, w, "restore"); err != nil {
			return err
		}
		for i := 0; i < 40; i++ {
			if _, maximized := x.wmState(w); !maximized {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	at := []uint32{uint32(int32(r.X)), uint32(int32(r.Y)), uint32(r.W), uint32(r.H)}
	if x.supports("_NET_MOVERESIZE_WINDOW") {
		const flags = 10 | 0xf<<8 | sourcePager<<12 // static gravity; x, y, width and height given
		return x.message(w, "_NET_MOVERESIZE_WINDOW", append([]uint32{flags}, at...)...)
	}
	return xproto.ConfigureWindowChecked(x.c, w, xproto.ConfigWindowX|xproto.ConfigWindowY|xproto.ConfigWindowWidth|xproto.ConfigWindowHeight, at).Check()
}

// closeWindow asks a window to close, as its close button does: through
// the window manager's _NET_CLOSE_WINDOW, else ICCCM's WM_DELETE_WINDOW
// sent to a window that takes it. Its client is never killed, which would
// lose what it holds.
func (x *x11) closeWindow(w xproto.Window) error {
	if x.supports("_NET_CLOSE_WINDOW") {
		return x.message(w, "_NET_CLOSE_WINDOW", xproto.TimeCurrentTime, sourcePager)
	}
	del := x.atom("WM_DELETE_WINDOW")
	if !slices.Contains(x.windowList(w, "WM_PROTOCOLS"), xproto.Window(del)) {
		return fmt.Errorf("window %d takes no request to close: close it from its own menu or button", w)
	}
	ev := xproto.ClientMessageEvent{Format: 32, Window: w, Type: x.atom("WM_PROTOCOLS"),
		Data: xproto.ClientMessageDataUnionData32New([]uint32{uint32(del), xproto.TimeCurrentTime, 0, 0, 0})}
	return xproto.SendEventChecked(x.c, false, w, xproto.EventMaskNoEvent, string(ev.Bytes())).Check()
}

// screen is the root window's rectangle, read again each time, one round
// trip to the X server: a display resized since the connection opened
// resizes the root window, while the size the connection was given at
// its start stays as it was. That size stands in only if the read fails.
func (x *x11) screen() desktop.Rect {
	if g, err := xproto.GetGeometry(x.c, xproto.Drawable(x.root)).Reply(); err == nil {
		return desktop.Rect{W: int(g.Width), H: int(g.Height)}
	}
	return desktop.Rect{W: int(x.scr.WidthInPixels), H: int(x.scr.HeightInPixels)}
}

// fake sends one input event through XTEST: a key or button by its detail,
// or the pointer moved to a point on the screen.
func (x *x11) fake(typ, detail byte, px, py int) error {
	return xtest.FakeInputChecked(x.c, typ, detail, xproto.TimeCurrentTime, x.root, int16(px), int16(py), 0).Check()
}

// move puts the pointer on a point of the screen.
func (x *x11) move(px, py int) error {
	if s := x.screen(); px < 0 || py < 0 || px >= s.W || py >= s.H {
		return fmt.Errorf("point %d,%d is off the screen", px, py)
	}
	return x.fake(motionNotify, 0, px, py)
}

// buttons are the X buttons of the core's mouse buttons.
var buttons = map[string]byte{"left": 1, "middle": 2, "right": 3}

// wheel are the X buttons that turn the wheel one notch each way.
var wheel = map[string]byte{"up": 4, "down": 5, "left": 6, "right": 7}

// click clicks count times with a button at a point, with modifiers held.
func (x *x11) click(px, py int, button string, count int, mods []string) error {
	btn, ok := buttons[button]
	if !ok {
		return fmt.Errorf("unknown button %q", button)
	}
	x.in.Lock()
	defer x.in.Unlock()
	if err := x.move(px, py); err != nil {
		return err
	}
	km, err := x.keymap()
	if err != nil {
		return err
	}
	release, err := x.hold(km, mods)
	defer release()
	if err != nil {
		return err
	}
	for i := range count {
		if i > 0 {
			time.Sleep(40 * time.Millisecond) // well inside a double click's time
		}
		if err := x.fake(buttonPress, btn, 0, 0); err != nil {
			return err
		}
		if err := x.fake(buttonRelease, btn, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

// scroll turns the wheel amount notches over a point.
func (x *x11) scroll(px, py int, direction string, amount int) error {
	btn, ok := wheel[direction]
	if !ok {
		return fmt.Errorf("unknown direction %q", direction)
	}
	x.in.Lock()
	defer x.in.Unlock()
	if err := x.move(px, py); err != nil {
		return err
	}
	for range amount {
		if err := x.fake(buttonPress, btn, 0, 0); err != nil {
			return err
		}
		if err := x.fake(buttonRelease, btn, 0, 0); err != nil {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// drag presses the left button at the path's first point, holds, moves
// through the rest a step apart, holds, and lets go at the last. A drag
// stopped before its end goes back to its first point before the button
// goes up, so it drops nothing where it was not aimed.
func (x *x11) drag(ctx context.Context, path [][2]int, step, hold time.Duration) error {
	if len(path) < 2 {
		return errors.New("a drag needs two points")
	}
	x.in.Lock()
	defer x.in.Unlock()
	if err := x.move(path[0][0], path[0][1]); err != nil {
		return err
	}
	if err := x.fake(buttonPress, buttons["left"], 0, 0); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			x.move(path[0][0], path[0][1])
			x.fake(buttonRelease, buttons["left"], 0, 0)
		}
	}()
	wait := func(d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	if err := wait(hold); err != nil {
		return err
	}
	for _, p := range path[1:] {
		if err := x.move(p[0], p[1]); err != nil {
			return err
		}
		if err := wait(step); err != nil {
			return err
		}
	}
	if err := wait(hold); err != nil {
		return err
	}
	err := x.fake(buttonRelease, buttons["left"], 0, 0)
	done = err == nil
	return err
}

// keymap reads the X server's keyboard map now, as another program may
// have changed it since the last key.
func (x *x11) keymap() (*keymap, error) {
	first, last := x.setup.MinKeycode, x.setup.MaxKeycode
	r, err := xproto.GetKeyboardMapping(x.c, first, byte(last-first+1)).Reply()
	if err != nil {
		return nil, fmt.Errorf("read the keyboard map: %w", err)
	}
	return newKeymap(first, int(r.KeysymsPerKeycode), r.Keysyms), nil
}

// hold presses modifiers, and returns what lets them go again.
func (x *x11) hold(km *keymap, mods []string) (func(), error) {
	var down []xproto.Keycode
	release := func() {
		for i := len(down) - 1; i >= 0; i-- {
			x.fake(keyRelease, byte(down[i]), 0, 0)
		}
	}
	for _, m := range mods {
		code, ok := xproto.Keycode(0), false
		for _, s := range modSyms[m] {
			if k, found := km.where[s]; found {
				code, ok = k.code, true
				break
			}
		}
		if !ok {
			return release, fmt.Errorf("the keyboard has no %s key", m)
		}
		if err := x.fake(keyPress, byte(code), 0, 0); err != nil {
			return release, err
		}
		down = append(down, code)
	}
	return release, nil
}

// remapSettle is how long a borrowed keycode is given after its mapping
// changes: toolkits learn of a new mapping by an event, a moment later.
const remapSettle = 30 * time.Millisecond

// typer presses keysyms, borrowing a spare keycode for one the layout
// lacks. Spares are used in turn, so one is not remapped while an app may
// still be reading the last key from it.
type typer struct {
	x        *x11
	km       *keymap
	next     int
	borrowed map[xproto.Keycode]bool
}

// newTyper reads the keyboard map for a run of keys.
func (x *x11) newTyper() (*typer, error) {
	km, err := x.keymap()
	if err != nil {
		return nil, err
	}
	return &typer{x: x, km: km, borrowed: map[xproto.Keycode]bool{}}, nil
}

// press presses and lets go of the key for a keysym, with modifiers held,
// and Shift too where the keysym is on the key's shifted level.
func (t *typer) press(sym xproto.Keysym, mods []string) error {
	at, ok := t.km.where[sym]
	if !ok {
		if len(t.km.spares) == 0 {
			return fmt.Errorf("no keycode is free to type %U", rune(sym&0xffffff))
		}
		code := t.km.spares[t.next%len(t.km.spares)]
		t.next++
		syms := make([]xproto.Keysym, t.km.per)
		syms[0] = sym
		if len(syms) > 1 {
			syms[1] = sym
		}
		if err := xproto.ChangeKeyboardMappingChecked(t.x.c, 1, code, byte(t.km.per), syms).Check(); err != nil {
			return fmt.Errorf("map a key for %U: %w", rune(sym&0xffffff), err)
		}
		t.borrowed[code] = true
		time.Sleep(remapSettle)
		at = keyAt{code: code}
	}
	if at.shift && !slices.Contains(mods, "shift") {
		mods = append(slices.Clone(mods), "shift")
	}
	release, err := t.x.hold(t.km, mods)
	defer release()
	if err != nil {
		return err
	}
	if err := t.x.fake(keyPress, byte(at.code), 0, 0); err != nil {
		return err
	}
	return t.x.fake(keyRelease, byte(at.code), 0, 0)
}

// restore gives the borrowed keycodes back their empty mapping, once the
// last key typed on one has had time to be read.
func (t *typer) restore() {
	if len(t.borrowed) == 0 {
		return
	}
	time.Sleep(remapSettle)
	empty := make([]xproto.Keysym, t.km.per)
	for code := range t.borrowed {
		xproto.ChangeKeyboardMappingChecked(t.x.c, 1, code, byte(t.km.per), empty).Check()
	}
}

// typeText types text key by key, each line break an Enter.
func (x *x11) typeText(ctx context.Context, text string) error {
	x.in.Lock()
	defer x.in.Unlock()
	t, err := x.newTyper()
	if err != nil {
		return err
	}
	defer t.restore()
	for _, sym := range typedSyms(text) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := t.press(sym, nil); err != nil {
			return err
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil
}

// key presses one key with modifiers held.
func (x *x11) key(key string, mods []string) error {
	sym, err := keySym(key)
	if err != nil {
		return err
	}
	x.in.Lock()
	defer x.in.Unlock()
	t, err := x.newTyper()
	if err != nil {
		return err
	}
	defer t.restore()
	return t.press(sym, mods)
}

// capture takes a picture of a rectangle of the screen, the part off the
// screen black. The pixels' layout comes from the server's visual, never
// assumed.
func (x *x11) capture(r desktop.Rect) (*image.RGBA, error) {
	s := x.screen()
	x0, y0 := max(r.X, 0), max(r.Y, 0)
	x1, y1 := min(r.X+r.W, s.W), min(r.Y+r.H, s.H)
	if x1 <= x0 || y1 <= y0 {
		return nil, fmt.Errorf("rectangle %+v is off the screen", r)
	}
	w, h := x1-x0, y1-y0
	rep, err := xproto.GetImage(x.c, xproto.ImageFormatZPixmap, xproto.Drawable(x.root), int16(x0), int16(y0), uint16(w), uint16(h), 0xffffffff).Reply()
	if err != nil {
		return nil, fmt.Errorf("read the screen: %w", err)
	}
	var bpp, pad int
	for _, f := range x.setup.PixmapFormats {
		if f.Depth == rep.Depth {
			bpp, pad = int(f.BitsPerPixel), int(f.ScanlinePad)
		}
	}
	vis := x.visual(rep.Visual)
	if bpp != 32 || vis == nil {
		return nil, fmt.Errorf("a screen of depth %d at %d bits a pixel is not supported", rep.Depth, bpp)
	}
	img, err := toRGBA(rep.Data, w, h, pad, x.setup.ImageByteOrder == xproto.ImageOrderMSBFirst, vis.RedMask, vis.GreenMask, vis.BlueMask)
	if err != nil {
		return nil, err
	}
	return desktop.Pad(img, r, x0, y0), nil
}

// visual is the screen's visual with an id, which says where each colour
// sits in a pixel.
func (x *x11) visual(id xproto.Visualid) *xproto.VisualInfo {
	for _, d := range x.scr.AllowedDepths {
		for i := range d.Visuals {
			if d.Visuals[i].VisualId == id {
				return &d.Visuals[i]
			}
		}
	}
	return nil
}
