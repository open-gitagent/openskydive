// Reading and acting on elements through AT-SPI: its bus, a window's read,
// and the actions on one element.

package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

const (
	registry = "org.a11y.atspi.Registry"
	rootPath = dbus.ObjectPath("/org/a11y/atspi/accessible/root")

	maxNodes   = 5000 // a window's read walks at most this many elements
	maxDepth   = 64
	walkers    = 12 // a window's read asks this many elements at a time
	embedDepth = 4  // levels of a rich editor's embedded objects read for its text
	// focusWait is how long Focus waits for an element to say it has the
	// focus.
	focusWait = 500 * time.Millisecond
)

// atspi is the connection to the accessibility bus, AT-SPI's own D-Bus
// bus, made on the first element read and again after it breaks, so a
// desktop without one still takes input.
type atspi struct {
	x    *x11
	mu   sync.Mutex
	conn *dbus.Conn
	pids map[string]uint32 // each app's bus name's process
}

// bus is the accessibility bus, connected to now if it is not already.
func (a *atspi) bus() (*dbus.Conn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn != nil && a.conn.Connected() {
		return a.conn, nil
	}
	addr, err := a.address()
	if err != nil {
		return nil, err
	}
	c, err := connect(addr, busWait)
	if err != nil {
		return nil, fmt.Errorf("connect to the accessibility bus: %w", err)
	}
	a.conn, a.pids = c, map[string]uint32{}
	return c, nil
}

// busWait bounds connecting to a bus and each call that finds the
// accessibility bus. It is longer than one AT-SPI call's limit, as the
// session bus may start at-spi's launcher on the first ask.
const busWait = 10 * time.Second

// sessionAddress is the session bus's address: $DBUS_SESSION_BUS_ADDRESS,
// else the socket systemd keeps for the person; "" when neither is there.
// No bus is started: one started now would be new and empty.
func sessionAddress() string {
	if addr := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); addr != "" && addr != "autolaunch:" {
		return addr
	}
	if p := filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "bus"); exists(p) {
		return "unix:path=" + dbus.EscapeBusAddressValue(p)
	}
	return ""
}

// exists reports whether there is a file at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// address asks the session bus for the accessibility bus's address,
// starting it if need be, and switches accessibility on, which toolkits
// wait for before they publish their apps' elements. Without a session
// bus, the address at-spi left on the X root window is used. Each step
// waits at most busWait, as a bus that stops answering would otherwise
// hold every AT-SPI call behind it.
func (a *atspi) address() (string, error) {
	// With no session bus named, the root window is read first.
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		if addr := a.x.text(a.x.root, "AT_SPI_BUS"); addr != "" {
			return addr, nil
		}
	}
	err := errors.New("no session bus is running")
	if session := sessionAddress(); session != "" {
		var addr string
		if addr, err = a.ask(session); err == nil {
			return addr, nil
		}
	}
	if addr := a.x.text(a.x.root, "AT_SPI_BUS"); addr != "" {
		return addr, nil
	}
	return "", fmt.Errorf("no accessibility bus (start a D-Bus session with at-spi2-core installed): %w", err)
}

// ask asks the session bus at session for the accessibility bus's
// address, and switches accessibility on.
func (a *atspi) ask(session string) (string, error) {
	sess, err := connect(session, busWait)
	if err != nil {
		return "", err
	}
	defer sess.Close()
	ctx, cancel := context.WithTimeout(context.Background(), busWait)
	defer cancel()
	obj := sess.Object("org.a11y.Bus", "/org/a11y/bus")
	var addr string
	if err := obj.CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&addr); err != nil {
		return "", err
	}
	if addr == "" {
		return "", errors.New("the session bus gave no address for it")
	}
	obj.CallWithContext(ctx, ifProps+".Set", 0, "org.a11y.Status", "IsEnabled", dbus.MakeVariant(true))
	return addr, nil
}

// close drops the connection to the accessibility bus.
func (a *atspi) close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn == nil {
		return nil
	}
	return a.conn.Close()
}

// call makes one AT-SPI call on an element, waiting at most callTimeout,
// and stores its answer in out.
func (a *atspi) call(ctx context.Context, r ref, method string, out []any, args ...any) error {
	c, err := a.bus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return callErr(c.Object(r.Bus, r.Path).CallWithContext(ctx, method, 0, args...).Store(out...))
}

// children are an element's children.
func (a *atspi) children(ctx context.Context, r ref) ([]ref, error) {
	var out []ref
	err := a.call(ctx, r, ifAccessible+".GetChildren", []any{&out})
	return out, err
}

// chosen is the name of the option a dropdown shows: its selected child,
// through AT-SPI's Selection, or that of a list within it (Chromium gives
// a menu holding the options); "" when neither says.
func (a *atspi) chosen(ctx context.Context, r ref) string {
	if name := a.selectedName(ctx, r); name != "" {
		return name
	}
	kids, err := a.children(ctx, r)
	if err != nil {
		return ""
	}
	for _, k := range kids {
		if name := a.selectedName(ctx, k); name != "" {
			return name
		}
	}
	return ""
}

// selectedName is the name of an element's first selected child, through
// AT-SPI's Selection, or "" when it has none.
func (a *atspi) selectedName(ctx context.Context, r ref) string {
	var c ref
	if a.call(ctx, r, ifSelection+".GetSelectedChild", []any{&c}, int32(0)) != nil || c.Path == "" || c.Path == nullPath {
		return ""
	}
	name, _ := a.name(ctx, c)
	return name
}

// name is an element's name.
func (a *atspi) name(ctx context.Context, r ref) (string, error) {
	var v dbus.Variant
	if err := a.call(ctx, r, ifProps+".Get", []any{&v}, ifAccessible, "Name"); err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	return s, nil
}

// extents is where an element is on the screen.
func (a *atspi) extents(ctx context.Context, r ref) (desktop.Rect, error) {
	var e struct{ X, Y, W, H int32 }
	if err := a.call(ctx, r, ifComponent+".GetExtents", []any{&e}, uint32(0)); err != nil { // 0: screen coordinates
		return desktop.Rect{}, err
	}
	return desktop.Rect{X: int(e.X), Y: int(e.Y), W: int(e.W), H: int(e.H)}, nil
}

// pid is the process behind an app's bus name, asked of the bus once.
func (a *atspi) pid(ctx context.Context, c *dbus.Conn, bus string) (uint32, error) {
	a.mu.Lock()
	p, ok := a.pids[bus]
	a.mu.Unlock()
	if ok {
		return p, nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := c.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, bus).Store(&p); err != nil {
		return 0, callErr(err)
	}
	a.mu.Lock()
	a.pids[bus] = p
	a.mu.Unlock()
	return p, nil
}

// frame finds a window's element, its frame: among the frames of the apps
// with the window's pid, the one with the window's title, else the one
// that overlaps the window most.
func (a *atspi) frame(ctx context.Context, w desktop.Window) (ref, error) {
	c, err := a.bus()
	if err != nil {
		return ref{}, err
	}
	apps, err := a.children(ctx, ref{Bus: registry, Path: rootPath})
	if err != nil {
		return ref{}, fmt.Errorf("list the apps on the accessibility bus: %w", err)
	}
	var frames []ref
	for _, app := range apps {
		if p, err := a.pid(ctx, c, app.Bus); err != nil || int(p) != w.PID {
			continue
		}
		if fs, err := a.children(ctx, app); err == nil {
			frames = append(frames, fs...)
		}
	}
	if len(frames) == 0 {
		return ref{}, fmt.Errorf("the app of window %d (pid %d) publishes no elements: start it with accessibility on, as open_app does", w.ID, w.PID)
	}
	best, bestArea := ref{}, -1
	for _, f := range frames {
		if n, err := a.name(ctx, f); err == nil && n == w.Title && w.Title != "" {
			return f, nil
		}
		if e, err := a.extents(ctx, f); err == nil {
			if area := overlap(e, w.Bounds); area > bestArea {
				best, bestArea = f, area
			}
		}
	}
	if bestArea > 0 {
		return best, nil
	}
	if len(frames) == 1 {
		return frames[0], nil
	}
	return ref{}, fmt.Errorf("cannot tell which of the app's %d windows on the accessibility bus is window %d", len(frames), w.ID)
}

// fetch asks one element for what a window's read shows of it, and for the
// handles of its children when wantChildren is set. A hidden element's
// value and children are not read.
func (a *atspi) fetch(ctx context.Context, r ref, wantChildren bool) (*accessible, []ref, error) {
	n := &accessible{ref: r, ifaces: map[string]bool{}}
	if err := a.call(ctx, r, ifAccessible+".GetRoleName", []any{&n.role}); err != nil {
		return nil, nil, err
	}
	var st []uint32
	if err := a.call(ctx, r, ifAccessible+".GetState", []any{&st}); err != nil {
		return nil, nil, err
	}
	copy(n.st[:], st)
	var ifaces []string
	if err := a.call(ctx, r, ifAccessible+".GetInterfaces", []any{&ifaces}); err != nil {
		return nil, nil, err
	}
	for _, i := range ifaces {
		n.ifaces[i] = true
	}
	var props map[string]dbus.Variant
	if err := a.call(ctx, r, ifProps+".GetAll", []any{&props}, ifAccessible); err != nil {
		return nil, nil, err
	}
	n.name, _ = props["Name"].Value().(string)
	count, _ := props["ChildCount"].Value().(int32)
	if n.st.hidden() {
		return n, nil, nil
	}
	switch {
	case n.ifaces[ifText] && n.role != "password text" && (n.st.has(stEditable) || n.st.has(stReadOnly) && n.role == "entry"):
		// A field's text, editable or read-only: a grid's cell shown as a
		// read-only entry holds its value as text. A password field's text
		// is never read.
		var text string
		if a.call(ctx, r, ifText+".GetText", []any{&text}, int32(0), int32(desktop.MaxTextRunes)) == nil {
			n.value = a.embedded(ctx, r, text, embedDepth)
		}
	case n.ifaces[ifValue]:
		var v dbus.Variant
		if a.call(ctx, r, ifProps+".Get", []any{&v}, ifValue, "CurrentValue") == nil {
			if f, ok := v.Value().(float64); ok {
				n.value = strconv.FormatFloat(f, 'g', -1, 64)
			}
		}
	case n.role == "combo box":
		// A dropdown has no text: what it shows is its chosen option.
		n.value = a.chosen(ctx, r)
	}
	if !wantChildren || count == 0 {
		return n, nil, nil
	}
	kids, err := a.children(ctx, r)
	if err != nil && !errors.Is(err, desktop.ErrGone) {
		return nil, nil, err
	}
	return n, kids, nil
}

// objectMark is the character a text holds for each object embedded in
// it: an element of its own, such as a rich editor's line or a link.
const objectMark = '\uFFFC'

// inlineRoles are AT-SPI's roles of an object embedded within a line of
// text; any other, such as a paragraph or a list item, is a line or lines
// of its own.
var inlineRoles = map[string]bool{"link": true, "image": true, "icon": true, "static": true, "text": true, "label": true,
	"superscript": true, "subscript": true, "mark": true, "content deletion": true, "content insertion": true}

// embedded is text with each object embedded in it replaced by that
// object's own text, on a line of its own unless the object is an inline
// one, down to depth levels. A page's rich editor holds one object mark
// for each of its lines, so its text read alone is a row of marks. It is
// cut at desktop.MaxTextRunes characters.
func (a *atspi) embedded(ctx context.Context, r ref, text string, depth int) string {
	if depth == 0 || !strings.ContainsRune(text, objectMark) {
		return text
	}
	kids, err := a.children(ctx, r)
	if err != nil {
		return text
	}
	var b strings.Builder
	k, inLine := 0, true
	for _, c := range text {
		if c != objectMark {
			if !inLine && c != '\n' {
				b.WriteByte('\n')
			}
			b.WriteRune(c)
			inLine = true
			continue
		}
		if k == len(kids) { // a mark the children do not hold
			continue
		}
		kid := kids[k]
		k++
		var role, own string
		a.call(ctx, kid, ifAccessible+".GetRoleName", []any{&role})
		if a.call(ctx, kid, ifText+".GetText", []any{&own}, int32(0), int32(desktop.MaxTextRunes)) != nil {
			own, _ = a.name(ctx, kid)
		}
		own = a.embedded(ctx, kid, own, depth-1)
		block := !inlineRoles[role]
		if at := b.String(); block && at != "" && !strings.HasSuffix(at, "\n") || !inLine && !block {
			b.WriteByte('\n')
		}
		b.WriteString(own)
		inLine = !block
	}
	if rs := []rune(b.String()); len(rs) > desktop.MaxTextRunes {
		return string(rs[:desktop.MaxTextRunes])
	}
	return b.String()
}

// tree reads a window's elements, the window's frame at the root, level by
// level with a few calls in flight at once: each call waits on the app,
// and a large window has thousands of elements.
func (a *atspi) tree(ctx context.Context, w desktop.Window) (*desktop.Element, error) {
	f, err := a.frame(ctx, w)
	if err != nil {
		return nil, err
	}
	type job struct {
		r     ref
		into  *desktop.Element
		depth int
	}
	root := &desktop.Element{Role: "window", Name: w.Title, Ref: f}
	level := []job{{f, root, 0}}
	walked, unanswered := 0, 0
	for len(level) > 0 {
		results := make([]*accessible, len(level))
		kids := make([][]ref, len(level))
		errs := make([]error, len(level))
		var wg sync.WaitGroup
		sem := make(chan struct{}, walkers)
		for i, j := range level {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				results[i], kids[i], errs[i] = a.fetch(ctx, j.r, j.depth < maxDepth)
			}()
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var next []job
		for i, j := range level {
			n := results[i]
			if errs[i] != nil {
				if j.depth == 0 {
					return nil, fmt.Errorf("read window %d: %w", w.ID, errs[i])
				}
				// Gone while the window was read, or not answered in time,
				// which the read's end owns up to.
				if errors.Is(errs[i], errNoAnswer) {
					unanswered++
				}
				continue
			}
			el := j.into
			if j.depth > 0 {
				if n.st.hidden() {
					continue
				}
				el = element(n)
				j.into.Children = append(j.into.Children, el)
			}
			for _, c := range kids[i] {
				if walked++; walked > maxNodes {
					break
				}
				next = append(next, job{c, el, j.depth + 1})
			}
		}
		level = next
	}
	if walked > maxNodes {
		root.Children = append(root.Children, &desktop.Element{Role: "note",
			Name: fmt.Sprintf("the window has more than %d elements and only the first %d are listed: narrow with query", maxNodes, maxNodes)})
	}
	if unanswered > 0 {
		root.Children = append(root.Children, &desktop.Element{Role: "note",
			Name: fmt.Sprintf("the app did not answer for %d elements within %v each (it may be busy), so they and what they hold are missing: read the window again", unanswered, callTimeout)})
	}
	return root, nil
}

// pressNames are the actions tried, in order, for a press; an element
// with none of them has its first action run.
var pressNames = []string{"click", "press", "activate", "jump", "toggle", "open", "select", "switch"}

// press runs an element's action that a click would.
func (a *atspi) press(ctx context.Context, r ref) error {
	var acts []struct{ Name, Description, KeyBinding string }
	if err := a.call(ctx, r, ifAction+".GetActions", []any{&acts}); err != nil {
		return err
	}
	if len(acts) == 0 {
		return desktop.ErrNoAction
	}
	idx := 0
	for _, want := range pressNames {
		if i := actionIndex(acts, want); i >= 0 {
			idx = i
			break
		}
	}
	var ok bool
	if err := a.call(ctx, r, ifAction+".DoAction", []any{&ok}, int32(idx)); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the app refused its %q action", acts[idx].Name)
	}
	return nil
}

// actionIndex is the place of the action named name, in any case, or
// -1.
func actionIndex(acts []struct{ Name, Description, KeyBinding string }, name string) int {
	for i, act := range acts {
		if strings.EqualFold(act.Name, name) {
			return i
		}
	}
	return -1
}

// focus gives an element the keyboard focus, and waits up to focusWait
// until it says it has it: a browser's page moves its focus a moment after
// the call returns, and keys typed meanwhile would go to the element that
// had it. One that never says so, like a combo box whose entry takes the
// focus, is left as it is.
//
// An element that has the focus already is not focused again, as GTK's
// entry selects all its text each time it takes the focus, which would
// undo a selection made in it.
func (a *atspi) focus(ctx context.Context, r ref) error {
	if has, err := a.focused(ctx, r); has || err != nil {
		return err
	}
	var ok bool
	if err := a.call(ctx, r, ifComponent+".GrabFocus", []any{&ok}); err != nil {
		return err
	}
	if !ok {
		return desktop.ErrNoAction
	}
	for deadline := time.Now().Add(focusWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if has, err := a.focused(ctx, r); has || err != nil {
			return err
		}
	}
	return nil
}

// focused reports whether an element says it has the keyboard focus.
func (a *atspi) focused(ctx context.Context, r ref) (bool, error) {
	var st []uint32
	if err := a.call(ctx, r, ifAccessible+".GetState", []any{&st}); err != nil {
		return false, err
	}
	var s states
	copy(s[:], st)
	return s.has(stFocused), nil
}

// selectText selects the characters span picks of an element's text,
// through AT-SPI's Text, whose offsets count characters as the core does.
// The element gets the focus first, as a drag over its text would give it,
// so keys typed next replace the selection; GTK's entry selects all of
// itself as it takes the focus, so the selection is made after. Its
// selection is moved where it has one, or one is added: GTK's entry only
// moves one it has. A password field's text is never read.
func (a *atspi) selectText(ctx context.Context, r ref, span func(string) (int, int, error)) error {
	var role string
	if err := a.call(ctx, r, ifAccessible+".GetRoleName", []any{&role}); err != nil {
		return err
	}
	if role == "password text" {
		return errors.New("a password field's text is never read, so none of it is selected")
	}
	if err := a.focus(ctx, r); err != nil && !errors.Is(err, desktop.ErrNoAction) {
		return err
	}
	var text string
	if err := a.call(ctx, r, ifText+".GetText", []any{&text}, int32(0), int32(desktop.MaxTextRunes)); err != nil {
		return err
	}
	start, end, err := span(text)
	if err != nil && strings.ContainsRune(text, objectMark) {
		// A rich editor's lines are elements of their own, and its own text
		// holds only a mark for each, so a part of a line is not found.
		return fmt.Errorf("%w (its text is held by elements inside it, such as a rich editor's lines, where highlight_text cannot select: select with the keyboard or drag_element)", err)
	}
	if err != nil {
		return err
	}
	var n int32
	if err := a.call(ctx, r, ifText+".GetNSelections", []any{&n}); err != nil {
		return err
	}
	var ok bool
	if n > 0 {
		err = a.call(ctx, r, ifText+".SetSelection", []any{&ok}, int32(0), int32(start), int32(end))
	} else {
		err = a.call(ctx, r, ifText+".AddSelection", []any{&ok}, int32(start), int32(end))
	}
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("the app refused the selection")
	}
	return nil
}

// setValue replaces an element's text, or sets its number for an element
// with a value, such as a slider.
func (a *atspi) setValue(ctx context.Context, r ref, v string) error {
	var ifaces []string
	if err := a.call(ctx, r, ifAccessible+".GetInterfaces", []any{&ifaces}); err != nil {
		return err
	}
	has := map[string]bool{}
	for _, i := range ifaces {
		has[i] = true
	}
	switch {
	case has[ifEditable]:
		var ok bool
		if err := a.call(ctx, r, ifEditable+".SetTextContents", []any{&ok}, v); err != nil {
			return err
		}
		if !ok {
			return errors.New("the app refused the new text (the field may be read-only)")
		}
		return nil
	case has[ifValue]:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return fmt.Errorf("this element takes a number, not %q", v)
		}
		return a.call(ctx, r, ifProps+".Set", nil, ifValue, "CurrentValue", dbus.MakeVariant(f))
	}
	return desktop.ErrNoAction
}
