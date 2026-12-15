// A backend that keeps a pretend desktop in memory, so the tools can be tested
// on any computer without a real screen. It writes down every action it is
// asked to do, so a test can check what the driver did.

package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"sync"
	"time"
)

// fake is a pretend desktop: windows front to back, and the elements of the
// Notes window.
type fake struct {
	mu       sync.Mutex
	windows  []Window
	topmost  map[int64]bool // windows that stay in front, like a notification
	tree     *Element
	reads    int                                             // how many times a window was read
	treeAt   func(reads int) *Element                        // when set, what the window shows at each read
	released []any                                           // element handles given back, in order
	actions  []string                                        // what the driver asked it to do, in order
	bounds   map[any]Rect                                    // where each element is on the screen
	moving   map[any][]Rect                                  // where an element still moving is at each read of its place, before it rests at bounds
	gone     map[any]bool                                    // elements that no longer exist
	noFocus  bool                                            // elements cannot be focused through accessibility
	slow     time.Duration                                   // how long a pointer click takes
	clicking chan struct{}                                   // when set, told as each pointer click starts
	active   int                                             // clicks running now
	most     int                                             // the most clicks that ever ran at once
	browser  *Element                                        // the Browser window's elements
	asks     bool                                            // closing Notes opens a "Save changes?" window instead
	onClick  func(x, y int)                                  // runs, with the lock held, after each pointer click
	dialog   *Element                                        // the elements of an Open dialog, window 15, once one is shown
	focused  any                                             // the element with the keyboard focus
	clip     string                                          // what is on the clipboard
	noPaste  bool                                            // a paste does nothing, as in a field that refuses it
	density  int                                             // pixels per screen pixel in a picture, as a high-density screen gives (1 unless set)
	table    func(t *Element, start, max int) (Table, error) // when set, the system's own table interface
	gapAfter int                                             // window lists without the Notes window after it is restored, as one animating back from the Dock
	unlisted int                                             // window lists still to come without it
	keeps    map[any]bool                                    // fields that take a set but keep their value, as a web dropdown whose set does not take
	late     int                                             // reads of a window after a set before the field shows its new value
	shows    func()                                          // a set waiting to show, until the read numbered showAt
	showAt   int
	dropdown *fakeDropdown                       // a dropdown in the Notes window, when a test adds one
	at       func(x, y int) (Window, []*Element) // when set and it gives a chain, what ElementAt answers
	inputs   chan Input                          // the person's presses and keys, for Watch
	acks     chan struct{}                       // one when the recording has taken an input
	refuses  error                               // when set, Watch fails at once with it, as a system that will not be watched
	breaks   chan error                          // a Watch already running ends with what comes on it
	// dropsFast loses one key of several typed at once, as an app on a slow
	// computer does; maxLen, when set, is the most characters a field
	// keeps; allSelected says select all was pressed, so typing replaces.
	dropsFast   bool
	maxLen      int
	allSelected bool
}

// fakeDropdown is a dropdown whose options show, as its children, only
// while it is open; pressing one chooses it and closes the list.
type fakeDropdown struct {
	box        *Element
	options    []string
	open       bool
	pressKeeps bool // pressing an option leaves the dropdown as it was
	typeKeeps  bool // typing an option's name leaves it as it was
	// pointerOnly makes it a dropdown as a Java combo box is: nothing of it
	// can be pressed, the pointer opens it and chooses, and the backend
	// names its options while it is closed (Options).
	pointerOnly bool
	// rows is how many options its open list shows, from the first; 0 for
	// all of them.
	rows int
	// unlisted makes Options fail, as a Java list too long to name does.
	unlisted bool
}

// toggle opens the dropdown, its options shown as its children, or closes
// it.
func (dd *fakeDropdown) toggle() {
	dd.open = !dd.open
	dd.box.Children = nil
	if !dd.open {
		return
	}
	shown := dd.options
	if dd.rows > 0 {
		shown = shown[:dd.rows]
	}
	for _, o := range shown {
		dd.box.Children = append(dd.box.Children, &Element{Role: "option", Name: o, Press: !dd.pointerOnly, Ref: "option " + o})
	}
}

// Options names the dropdown's options while it is closed, as a Java combo
// box's are read from its popup's list; ErrNoAction for any other
// element, whose options show only in its open list.
func (f *fake) Options(_ context.Context, ref any) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if dd := f.dropdown; dd != nil && dd.pointerOnly && ref == dd.box.Ref {
		if dd.unlisted {
			return nil, errors.New("its options could not be named")
		}
		return slices.Clone(dd.options), nil
	}
	return nil, ErrNoAction
}

// Table answers through f.table, or ErrNoAction when the pretend system has
// no table interface.
func (f *fake) Table(_ context.Context, t *Element, start, max int) (Table, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.table == nil {
		return Table{}, ErrNoAction
	}
	return f.table(t, start, max)
}

// node finds the element with handle ref in the windows' elements.
func (f *fake) element(ref any) *Element {
	var found *Element
	var visit func(n *Element)
	visit = func(n *Element) {
		if n == nil || found != nil {
			return
		}
		if n.Ref == ref {
			found = n
			return
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	for _, root := range []*Element{f.tree, f.browser, f.dialog} {
		visit(root)
	}
	return found
}

// showOpenDialog opens an Open dialog in front of Notes: window 15, with a
// File name field and an Open button.
func (f *fake) showOpenDialog() {
	f.dialog = &Element{Role: "window", Name: "Open", Children: []*Element{
		{Role: "textbox", Name: "File name", Settable: true, Ref: "filename"},
		{Role: "button", Name: "Open", Press: true, Ref: "open"},
	}}
	f.windows = append([]Window{{ID: 15, PID: 100, App: "notes", Title: "Open", Bounds: Rect{X: 200, Y: 200, W: 400, H: 300}, Focused: true}}, f.windows...)
	f.bounds["filename"] = Rect{X: 220, Y: 220, W: 200, H: 20}
}

// SetClipboard puts text on the clipboard.
func (f *fake) SetClipboard(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("clipboard %q", text)
	f.clip = text
	return nil
}

// SelectText selects the span of an element's text that span picks.
func (f *fake) SelectText(_ context.Context, ref any, span func(text string) (int, int, error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.element(ref)
	if n == nil {
		return ErrGone
	}
	text := n.Value
	if text == "" {
		text = n.Name
	}
	start, end, err := span(text)
	if err != nil {
		return err
	}
	f.did("select %v %d-%d", ref, start, end)
	return nil
}

// Drag presses the left button at the path's first point, moves along it,
// and lets go at its last point.
func (f *fake) Drag(_ context.Context, path [][2]int, _, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	from, to := path[0], path[len(path)-1]
	f.did("drag %d,%d to %d,%d", from[0], from[1], to[0], to[1])
	return nil
}

// Apps lists Notes and Browser as running, and Files as installed.
func (f *fake) Apps(context.Context) ([]App, error) {
	return []App{{Name: "Notes", PID: 100}, {Name: "Browser", PID: 200}, {Name: "Files", LaunchPath: `C:\Apps\files.exe`}}, nil
}

// Launch starts an app. Files opens its window a moment later. Notes is
// running already, so it opens nothing. Browser hands its pages to the
// running browser, which brings its own window to the front. Notes's
// program given a file hands it to the running Notes, whose window then
// shows the file's name, as Excel does.
func (f *fake) Launch(_ context.Context, name, launchPath string, urls []string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("launch %s%s", name, launchPath)
	if strings.HasPrefix(launchPath, `"C:\Apps\notes.exe" `) {
		go func() {
			time.Sleep(100 * time.Millisecond)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.windows[0].Title = "plan - Notes"
		}()
		return 555, nil
	}
	switch name {
	case "Files":
		go func() {
			time.Sleep(100 * time.Millisecond)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.windows = append([]Window{{ID: 20, PID: 300, App: "files", Title: "Files", Bounds: Rect{X: 50, Y: 50, W: 600, H: 400}, Focused: true}}, f.windows...)
		}()
		return 300, nil
	case "Notes":
		return 100, nil
	case "Browser":
		for i := range f.windows {
			f.windows[i].Focused = f.windows[i].ID == 12
		}
		return 999, nil
	}
	return 0, errors.New("no such app")
}

// SetWindowState minimises, maximises or restores a window.
func (f *fake) SetWindowState(_ context.Context, w Window, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("%s %d", state, w.ID)
	i := slices.IndexFunc(f.windows, func(x Window) bool { return x.ID == w.ID })
	switch state {
	case "minimize":
		f.windows[i].Minimized, f.windows[i].Focused = true, false
	case "maximize":
		f.windows[i].Maximized, f.windows[i].Bounds = true, Rect{W: 1920, H: 1200}
	case "restore":
		f.windows[i].Minimized, f.windows[i].Maximized = false, false
		f.unlisted = f.gapAfter
	}
	return nil
}

// PlaceWindow moves and sizes a window.
func (f *fake) PlaceWindow(_ context.Context, w Window, r Rect) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("place %d at %d,%d %dx%d", w.ID, r.X, r.Y, r.W, r.H)
	i := slices.IndexFunc(f.windows, func(x Window) bool { return x.ID == w.ID })
	f.windows[i].Bounds = r
	return nil
}

// CloseWindow closes a window, unless it asks first.
func (f *fake) CloseWindow(_ context.Context, w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("close %d", w.ID)
	if f.asks && w.ID == 11 {
		f.windows = append([]Window{{ID: 14, PID: 100, App: "notes", Title: "Save changes?", Focused: true}}, f.windows...)
		return nil
	}
	f.windows = slices.DeleteFunc(f.windows, func(x Window) bool { return x.ID == w.ID })
	return nil
}

// browserTree is the Browser window: a tab strip with two tabs, and a page
// that has tabs of its own, which are not the browser's.
func browserTree() *Element {
	return &Element{Role: "window", Name: "Browser", Children: []*Element{
		{Role: "tablist", Children: []*Element{
			{Role: "tab", Name: "Inbox", States: []string{"selected"}, Ref: "tab-inbox"},
			{Role: "tab", Name: "Bank Accounts", Ref: "tab-bank"},
		}},
		{Role: "document", Name: "Inbox", Children: []*Element{{Role: "tab", Name: "Unread", Ref: "page-tab"}}},
	}}
}

// newFake returns a desktop with a Notes window in front of a Browser window.
// Notes holds a Save button, a Title field, a Bold checkbox inside a group,
// and a line of text.
func newFake() *fake {
	return &fake{
		windows: []Window{
			{ID: 11, PID: 100, App: "notes", Title: "Notes", Bounds: Rect{X: 100, Y: 50, W: 800, H: 600}, Focused: true},
			{ID: 12, PID: 200, App: "browser", Title: "Browser", Bounds: Rect{X: 1000, Y: 500, W: 800, H: 600}},
		},
		topmost: map[int64]bool{},
		tree:    notesTree(),
		bounds: map[any]Rect{
			"save":  {X: 120, Y: 60, W: 40, H: 20},
			"title": {X: 120, Y: 100, W: 200, H: 20},
			"bold":  {X: 120, Y: 140, W: 20, H: 20},
			// the Browser's tabs, along the top of its window
			"tab-inbox": {X: 1010, Y: 505, W: 100, H: 20},
			"tab-bank":  {X: 1120, Y: 505, W: 100, H: 20},
		},
		gone:    map[any]bool{},
		browser: browserTree(),
		inputs:  make(chan Input),
		acks:    make(chan struct{}),
	}
}

// notesTree is the Notes window's elements, each with a handle named after it.
func notesTree() *Element {
	return &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "button", Name: "Save", Press: true, Ref: "save", Children: []*Element{{Role: "text", Name: "Save", Ref: "save-label"}}},
		{Role: "textbox", Name: "Title", Value: "draft", States: []string{"editable"}, Settable: true, Ref: "title"},
		{Role: "group", Ref: "group", Children: []*Element{{Role: "checkbox", Name: "Bold", States: []string{"checked"}, Press: true, Ref: "bold"}}},
		{Role: "text", Name: "Ready", Ref: "ready"},
	}}
}

// did writes down one action.
func (f *fake) did(format string, args ...any) {
	f.actions = append(f.actions, fmt.Sprintf(format, args...))
}

// done is every action so far, in order.
func (f *fake) done() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.actions)
}

// Windows returns the pretend windows, front to back.
func (f *fake) Windows(context.Context) ([]Window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unlisted > 0 {
		f.unlisted--
		return slices.DeleteFunc(slices.Clone(f.windows), func(w Window) bool { return w.ID == 11 }), nil
	}
	return slices.Clone(f.windows), nil
}

// Tree reads the Notes window, as elements of the read's own; the other
// windows have no elements.
func (f *fake) Tree(_ context.Context, w Window) (*Element, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.shows != nil && f.reads >= f.showAt {
		f.shows()
		f.shows = nil
	}
	switch {
	case w.ID == 12:
		return copyOf(f.browser), nil
	case w.ID == 15 && f.dialog == nil:
		return nil, errors.New("the window is closed")
	case w.ID == 15:
		return copyOf(f.dialog), nil
	case w.ID != 11:
		return &Element{Role: "window", Name: w.Title}, nil
	case f.treeAt != nil:
		return copyOf(f.treeAt(f.reads)), nil
	case f.tree == nil:
		return nil, errors.New("the window cannot be read")
	}
	return copyOf(f.tree), nil
}

// copyOf is a read of n: elements of its own, as each read of a real
// window gives, so one read is never changed under another.
func copyOf(n *Element) *Element {
	if n == nil {
		return nil
	}
	c := *n
	c.States = slices.Clone(n.States)
	c.Children = make([]*Element, len(n.Children))
	for i, k := range n.Children {
		c.Children[i] = copyOf(k)
	}
	return &c
}

// change changes the element with handle ref as a test says, as its app
// would, under the lock a read takes.
func (f *fake) change(ref any, how func(e *Element)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	how(f.element(ref))
}

// Release records the handles the driver gives back.
func (f *fake) Release(refs []any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, refs...)
}

// releasedRefs is every handle given back so far.
func (f *fake) releasedRefs() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.released)
}

// Activate brings a window to the front, behind any topmost window, and
// gives it the focus.
func (f *fake) Activate(_ context.Context, w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("activate %d", w.ID)
	i := slices.IndexFunc(f.windows, func(x Window) bool { return x.ID == w.ID })
	if i < 0 {
		return errors.New("no such window")
	}
	moved := f.windows[i]
	f.windows = slices.Delete(f.windows, i, i+1)
	at := 0
	for at < len(f.windows) && f.topmost[f.windows[at].ID] {
		at++
	}
	f.windows = slices.Insert(f.windows, at, moved)
	for j := range f.windows {
		f.windows[j].Focused = f.windows[j].ID == w.ID
	}
	return nil
}

// Press runs an element's action.
func (f *fake) Press(_ context.Context, ref any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone[ref] {
		return ErrGone
	}
	f.did("press %v", ref)
	if dd := f.dropdown; dd != nil {
		name, isOption := strings.CutPrefix(fmt.Sprint(ref), "option ")
		switch {
		case dd.pointerOnly && (ref == dd.box.Ref || isOption):
			return ErrNoAction
		case ref == dd.box.Ref:
			dd.toggle()
		case isOption && dd.open:
			if !dd.pressKeeps {
				dd.box.Value = name
			}
			dd.toggle()
		}
	}
	return nil
}

// Focus gives an element the keyboard focus.
func (f *fake) Focus(_ context.Context, ref any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.gone[ref]:
		return ErrGone
	case f.noFocus:
		return ErrNoAction
	}
	f.did("focus %v", ref)
	f.focused = ref
	return nil
}

// SetValue sets the value of a field that can be set.
func (f *fake) SetValue(_ context.Context, ref any, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.element(ref)
	switch {
	case f.gone[ref]:
		return ErrGone
	case n == nil || !n.Settable:
		return ErrNoAction
	}
	f.did("set %v = %s", ref, value)
	switch {
	case f.keeps[ref]:
	case f.late > 0:
		f.shows, f.showAt = func() { n.Value = value }, f.reads+f.late
	default:
		n.Value = value
	}
	return nil
}

// Watch hands seen each of the person's presses and keys a test gives
// through person, one at a time, until ctx ends; it fails at once with
// f.refuses when set, and later with what comes on f.breaks.
func (f *fake) Watch(ctx context.Context, seen func(Input)) error {
	if f.refuses != nil {
		return f.refuses
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-f.breaks:
			return err
		case in := <-f.inputs:
			seen(in)
			f.acks <- struct{}{}
		}
	}
}

// person is the person pressing a button or a key; it returns once the
// recording has taken it.
func (f *fake) person(in Input) {
	f.inputs <- in
	<-f.acks
}

// ElementAt is the deepest element of the Notes window whose place holds
// the point, after its ancestors; the window alone when none does.
func (f *fake) ElementAt(_ context.Context, x, y int) (Window, []*Element, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.at != nil {
		if w, chain := f.at(x, y); chain != nil {
			return w, chain, nil
		}
	}
	var chain []*Element
	var visit func(n *Element, up []*Element) bool
	visit = func(n *Element, up []*Element) bool {
		path := append(slices.Clone(up), n)
		for _, c := range n.Children {
			if visit(c, path) {
				return true
			}
		}
		if b, ok := f.bounds[n.Ref]; ok && x >= b.X && x < b.X+b.W && y >= b.Y && y < b.Y+b.H {
			chain = path
			return true
		}
		return false
	}
	if !visit(f.tree, nil) {
		chain = []*Element{f.tree}
	}
	return f.windows[slices.IndexFunc(f.windows, func(w Window) bool { return w.ID == 11 })], chain, nil
}

// Focused is where the element with the keyboard focus is.
func (f *fake) Focused(context.Context) (Rect, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bounds[f.focused]
	if f.focused == nil || !ok {
		return Rect{}, errors.New("no element has the keyboard focus")
	}
	return b, nil
}

// Bounds is where an element is on the screen.
func (f *fake) Bounds(_ context.Context, ref any) (Rect, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone[ref] {
		return Rect{}, ErrGone
	}
	if m := f.moving[ref]; len(m) > 0 {
		f.moving[ref] = m[1:]
		return m[0], nil
	}
	return f.bounds[ref], nil
}

// Click clicks at a point, taking f.slow, and keeps count of how many
// clicks run at once; it tells f.clicking, when set, as it starts.
func (f *fake) Click(ctx context.Context, x, y int, button string, count int, mods []string) error {
	f.mu.Lock()
	f.active++
	f.most = max(f.most, f.active)
	slow, clicking := f.slow, f.clicking
	f.mu.Unlock()
	if clicking != nil {
		clicking <- struct{}{}
	}
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(slow):
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("click %d,%d %s %d%s", x, y, button, count, held(mods))
	if f.onClick != nil {
		f.onClick(x, y)
	}
	return nil
}

// Scroll turns the wheel over a point.
func (f *fake) Scroll(_ context.Context, x, y int, direction string, amount int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("scroll %d,%d %s %d", x, y, direction, amount)
	return nil
}

// Move puts the pointer at a point.
func (f *fake) Move(_ context.Context, x, y int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("move %d,%d", x, y)
	return nil
}

// Type types text into whatever has the focus: a dropdown chooses the
// option typed, any other element takes the text after what it holds, or
// in its place when all was selected.
func (f *fake) Type(_ context.Context, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("type %s", text)
	if dd := f.dropdown; dd != nil && f.focused == dd.box.Ref {
		if !dd.typeKeeps && slices.Contains(dd.options, text) {
			dd.box.Value = text
		}
		return nil
	}
	n := f.element(f.focused)
	if n == nil {
		return nil
	}
	typed := []rune(text)
	if f.dropsFast && len(typed) > 1 {
		typed = slices.Delete(typed, len(typed)/2, len(typed)/2+1)
	}
	if f.allSelected {
		n.Value, f.allSelected = "", false
	}
	value := []rune(n.Value + string(typed))
	if f.maxLen > 0 && len(value) > f.maxLen {
		value = value[:f.maxLen]
	}
	n.Value = string(value)
	return nil
}

// Key presses one key with modifiers held.
func (f *fake) Key(_ context.Context, key string, mods []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("key %s%s", key, held(mods))
	switch {
	case key == "v" && slices.Equal(mods, commandMods()) && f.focused != nil && !f.noPaste:
		if n := f.element(f.focused); n != nil {
			n.Value += f.clip
		}
	case key == "escape" && f.dropdown != nil && f.dropdown.open:
		f.dropdown.toggle()
	case key == "a" && slices.Equal(mods, commandMods()):
		f.allSelected = true
	case key == "enter" && f.focused == "filename":
		f.windows = slices.DeleteFunc(f.windows, func(w Window) bool { return w.ID == 15 })
	}
	return nil
}

// Capture takes a picture of a rectangle of the screen.
func (f *fake) Capture(_ context.Context, r Rect) (image.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("capture %d,%d %dx%d", r.X, r.Y, r.W, r.H)
	d := max(1, f.density)
	return image.NewRGBA(image.Rect(0, 0, r.W*d, r.H*d)), nil
}

// Screen is the whole screen.
func (f *fake) Screen(context.Context) (Rect, error) {
	return Rect{W: 1920, H: 1200}, nil
}
