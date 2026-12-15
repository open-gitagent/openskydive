// The UI Automation reader: reading a window's elements through UI
// Automation, and acting on them through its control patterns.

package windows

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// uia is the UI Automation reader. Every call runs on one OS thread,
// locked and in the multithreaded apartment, as Microsoft advises clients
// to: the elements it hands out belong to that apartment, and are released
// there.
type uia struct {
	w     *worker
	auto  com // IUIAutomation, or IUIAutomation2 where Windows has it
	cache com // the cache request of a window's read
	one   com // the cache request of one element, for a read at a point
}

const (
	// uiaConnectionTimeout is how long an app has to answer UI Automation
	// at all, in milliseconds.
	uiaConnectionTimeout = 2000
	// uiaTransactionTimeout is how long one call into an app may take, in
	// milliseconds.
	uiaTransactionTimeout = 10000
)

// canPassDouble is false where a COM method that takes a double cannot be
// called: Go's arm64 system-call trampoline loads no floating-point
// registers, so the method would get garbage.
const canPassDouble = runtime.GOARCH == "amd64"

// hrMemberNotFound is what an MSAA object without a default action answers.
const hrMemberNotFound = 0x80020003

// startUIA starts the reader's thread and waits until UI Automation is
// ready on it.
func startUIA() (*uia, error) {
	queued := make(chan struct{}, 1)
	u := &uia{w: &worker{api: "UI Automation", wake: func() {
		select {
		case queued <- struct{}{}:
		default: // already told
		}
	}}}
	ready := make(chan error, 1)
	go u.loop(ready, queued)
	if err := <-ready; err != nil {
		return nil, err
	}
	return u, nil
}

// loop is the reader's thread: it starts COM and UI Automation on it, then
// runs the queued calls for the life of the process.
func (u *uia) loop(ready chan<- error, queued <-chan struct{}) {
	runtime.LockOSThread() // never unlocked: the apartment lives on this thread
	if err := sys.CoInitializeEx(0, sys.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(hrFalse)) {
		ready <- fmt.Errorf("start COM for UI Automation: %w", err)
		return
	}
	auto, hr := coCreate(&clsidCUIAutomation8, &iidIUIAutomation2)
	if failed(hr) || auto.isNil() {
		auto, hr = coCreate(&clsidCUIAutomation, &iidIUIAutomation)
		if failed(hr) || auto.isNil() {
			ready <- fmt.Errorf("start UI Automation: HRESULT %#x", hr)
			return
		}
	} else {
		// A hung app is given up on in bounded time, and acting on an
		// element leaves the focus where it is.
		auto.callVal(slotPutConnectionTimeout, uiaConnectionTimeout)
		auto.callVal(slotPutTransactionTimeout, uiaTransactionTimeout)
		auto.callVal(slotPutAutoSetFocus, 0)
	}
	cache, err := newCacheRequest(auto, treeScopeSubtree)
	if err != nil {
		auto.release()
		ready <- err
		return
	}
	one, err := newCacheRequest(auto, treeScopeElement)
	if err != nil {
		cache.release()
		auto.release()
		ready <- err
		return
	}
	u.auto, u.cache, u.one = auto, cache, one
	ready <- nil
	for range queued {
		u.w.drain()
	}
}

// newCacheRequest makes a cache request of the properties a read shows, of
// the elements in the control view that scope takes (a window's read
// takes the subtree, a read at a point one element), with the elements
// kept live for acting on later.
func newCacheRequest(auto com, scope uintptr) (com, error) {
	var cr, view com
	if hr := auto.callOut(slotCreateCacheRequest, unsafe.Pointer(&cr.p)); failed(hr) || cr.isNil() {
		return com{}, fmt.Errorf("create a UI Automation cache request: HRESULT %#x", hr)
	}
	for _, p := range readProperties {
		if hr := cr.callVal(slotAddProperty, uintptr(uint32(p))); failed(hr) {
			cr.release()
			return com{}, fmt.Errorf("cache property %d: HRESULT %#x", p, hr)
		}
	}
	if hr := auto.callOut(slotControlViewCondition, unsafe.Pointer(&view.p)); !failed(hr) && !view.isNil() {
		cr.callObj(slotPutTreeFilter, view)
		view.release()
	}
	cr.callVal(slotPutTreeScope, scope)
	cr.callVal(slotPutAutomationElementMode, automationElementModeFull)
	return cr, nil
}

// uiaRef is an element read through UI Automation: a live COM reference,
// given back through Release, and the role it was read with. A grid keeps
// its size, and a cell in one its place, as the read cached them, for
// reading the table later.
type uiaRef struct {
	u          *uia
	el         com
	role       string
	grid, cell bool
	rows, cols int // a grid's
	row, col   int // a cell's, from 0
}

// owner is the reader that read the element.
func (r *uiaRef) owner() reader { return r.u }

// reads takes every window: UI Automation reads any app, so it is the
// last reader a window is offered to.
func (u *uia) reads(context.Context, desktop.Window, string) (bool, string, error) {
	return true, "", nil
}

// close has nothing to hand back: UI Automation's elements go with the
// process.
func (u *uia) close() error { return nil }

// tree reads a window's elements. A read that comes back after its caller
// left is released.
func (u *uia) tree(ctx context.Context, w desktop.Window) (*desktop.Element, error) {
	return call(ctx, u.w, fmt.Sprintf("a read of window %d", w.ID), readLimit, func() (*desktop.Element, error) { return u.read(uintptr(w.ID), w.Title) }, releaseTree)
}

// press runs an element's own action. A classic button, known by its
// window's class, is pressed by a posted click (pressButton), as its UI
// Automation press can run the click inside the call: a WinForms button
// that opens a modal dialog would hold the thread until the dialog closed.
// Any other element is pressed through its control patterns.
func (u *uia) press(ctx context.Context, h handle) error {
	r := h.(*uiaRef)
	hwnd, err := call(ctx, u.w, "a read of an element's window", readLimit, r.window, nil)
	if err != nil {
		return err
	}
	if classic, toFront := buttonClass(className(hwnd)); classic {
		return pressButton(ctx, hwnd, toFront)
	}
	return act(ctx, u.w, "a click on an element", r.press)
}

// focus gives an element the keyboard focus.
func (u *uia) focus(ctx context.Context, h handle) error {
	return act(ctx, u.w, "a focus on an element", h.(*uiaRef).focus)
}

// setValue replaces a field's value. A classic dropdown list has its item
// chosen by its own messages instead (chooseListItem), as its app hears
// nothing of a set through UI Automation.
//
// A file dialog's name box answers ErrNoAction, so the core types the
// value instead. A set there shows in the box and reads back, but a dialog
// that offered a name keeps it: Notepad's Save As offering "line 1.txt"
// saves "line 1.txt" in its folder, whatever path was set.
func (u *uia) setValue(ctx context.Context, h handle, v string) error {
	r := h.(*uiaRef)
	hwnd, err := call(ctx, u.w, "a read of an element's window", readLimit, r.window, nil)
	if err != nil {
		return err
	}
	if dropdownList(hwnd) {
		return chooseListItem(hwnd, v)
	}
	if hwnd != 0 && fileDialogField(classesUp(hwnd)) {
		return desktop.ErrNoAction
	}
	return act(ctx, u.w, "a value set on an element", func() error { return r.setValue(v) })
}

// options answers ErrNoAction: a dropdown UI Automation reads shows its
// options in its open list, and a classic list nobody types in has its
// item chosen by its own messages (setValue).
func (u *uia) options(context.Context, handle) ([]string, error) {
	return nil, desktop.ErrNoAction
}

// selectText selects the characters span picks of an element's text.
func (u *uia) selectText(ctx context.Context, h handle, span func(string) (int, int, error)) error {
	r := h.(*uiaRef)
	return act(ctx, u.w, "a selection of text", func() error { return r.selectText(span) })
}

// bounds is where an element is on the screen.
func (u *uia) bounds(ctx context.Context, h handle) (desktop.Rect, error) {
	return call(ctx, u.w, "a read of where an element is", readLimit, h.(*uiaRef).bounds, nil)
}

// release gives elements back on the reader's thread.
func (u *uia) release(hs []handle) {
	u.w.run(fmt.Sprintf("a release of %d elements", len(hs)), func() {
		for _, h := range hs {
			h.(*uiaRef).el.release()
		}
	})
}

// table places the cells of a grid through UI Automation's Grid: its size
// and each cell's place, as the window's read cached them. It asks the app
// nothing, so it does not wait for the thread. A long grid makes only the
// rows in view, so the others come back as rows the read does not hold.
func (u *uia) table(_ context.Context, t *desktop.Element, start, max int) (desktop.Table, error) {
	r := t.Ref.(*uiaRef)
	if !r.grid {
		return desktop.Table{}, desktop.ErrNoAction
	}
	var cells []gridCell
	var walk func(*desktop.Element)
	walk = func(n *desktop.Element) {
		for _, c := range n.Children {
			cr, ok := c.Ref.(*uiaRef)
			switch {
			case ok && cr.grid: // a grid within holds cells of its own
			case ok && cr.cell:
				cells = append(cells, gridCell{c, cr.row, cr.col})
			default:
				walk(c)
			}
		}
	}
	walk(t)
	return gridTable(r.rows, r.cols, cells, start, max), nil
}

// How long a read waits for a window's elements to appear after asking for
// them, in steps; and the most elements a read of a bare frame holds.
const (
	pageWake     = 2 * time.Second
	pageWakeStep = 200 * time.Millisecond
	sparse       = 8
)

// read reads a window. It runs on the thread.
//
// A window of Chromium's engine (a browser, or an app built on WebView2 or
// Electron) builds its page's elements only once a reader asks for them,
// so a first read finds the frame alone. Its page windows are asked
// directly, and the window is read again until the page is there or
// pageWake has passed. A large window of any other app whose first read is
// a bare frame is read again the same way, since an app that hosts a web
// view without a window of its own looks just like that.
func (u *uia) read(hwnd uintptr, title string) (*desktop.Element, error) {
	root, err := u.fetch(hwnd, title)
	if err != nil || hasPage(root) {
		return root, err
	}
	var pages []sys.HWND
	chromium := strings.HasPrefix(className(sys.HWND(hwnd)), "Chrome_")
	for _, c := range descendants(sys.HWND(hwnd)) {
		switch cls := className(c); {
		case cls == "Chrome_RenderWidgetHostHWND":
			pages = append(pages, c)
			chromium = true
		case strings.HasPrefix(cls, "Chrome_"):
			chromium = true
		}
	}
	b, _ := frameBounds(sys.HWND(hwnd))
	if !chromium && (elements(root) > sparse || b.W < 300 || b.H < 200) {
		return root, nil
	}
	for _, p := range pages {
		var el com
		if hr := u.auto.callValOut(slotElementFromHandle, uintptr(p), unsafe.Pointer(&el.p)); !failed(hr) {
			el.release()
		}
	}
	for waited := time.Duration(0); waited < pageWake; waited += pageWakeStep {
		time.Sleep(pageWakeStep)
		again, err := u.fetch(hwnd, title)
		if err != nil {
			break
		}
		releaseTree(root)
		root = again
		if hasPage(root) || (!chromium && elements(root) > sparse) {
			return root, nil
		}
	}
	if chromium {
		root.Children = append(root.Children, note("the page inside has not listed its elements yet: read the window again in a moment"))
	}
	return root, nil
}

// elements counts a read's elements.
func elements(n *desktop.Element) int {
	c := 1
	for _, x := range n.Children {
		c += elements(x)
	}
	return c
}

// hasPage reports whether a read holds a page: a document with something
// in it.
func hasPage(n *desktop.Element) bool {
	if n.Role == "document" && len(n.Children) > 0 {
		return true
	}
	return slices.ContainsFunc(n.Children, hasPage)
}

// fetch reads the window's element, then its subtree into one cache. It
// does so in two calls, as the one-call form can hang where these do not,
// and tries again while the app rebuilds its tree. It runs on the thread.
func (u *uia) fetch(hwnd uintptr, title string) (*desktop.Element, error) {
	var win com
	if hr := u.auto.callValOut(slotElementFromHandle, hwnd, unsafe.Pointer(&win.p)); failed(hr) || win.isNil() {
		return nil, uiaErr(hr, "read the window")
	}
	defer win.release()
	var el com
	var hr uint32
	for try := 0; ; try++ {
		el = com{}
		if hr = win.callObjOut(slotBuildUpdatedCache, u.cache, unsafe.Pointer(&el.p)); hr != hrFail || try == 3 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if failed(hr) || el.isNil() {
		return nil, uiaErr(hr, "read the window")
	}
	kept := 0
	root := u.element(el, &kept, false)
	root.Name = title // the window's own title, as find_windows shows it
	if kept >= maxElements {
		root.Children = append(root.Children, note(fmt.Sprintf("the window has more than %d elements and only the first %d are listed: narrow with query", maxElements, maxElements)))
	}
	return root, nil
}

// releaseTree releases every element of a read. It runs on the thread.
func releaseTree(n *desktop.Element) {
	if r, ok := n.Ref.(*uiaRef); ok {
		r.el.release()
	}
	for _, c := range n.Children {
		releaseTree(c)
	}
}

// cachedBool reads a cached BOOL through its own getter's slot.
func cachedBool(el com, slot int) bool {
	var b int32
	return !failed(el.callOut(slot, unsafe.Pointer(&b))) && b != 0
}

// cachedInt reads a cached int through its own getter's slot, 0 when it
// has none.
func cachedInt(el com, slot int) int32 {
	var v int32
	if failed(el.callOut(slot, unsafe.Pointer(&v))) {
		return 0
	}
	return v
}

// cachedString reads a cached string through its own getter's slot.
func cachedString(el com, slot int) string {
	var p unsafe.Pointer
	if failed(el.callOut(slot, unsafe.Pointer(&p))) {
		return ""
	}
	return takeBSTR(p)
}

// cachedProp reads a cached property by its id into v, for the caller to
// clear.
func cachedProp(el com, id int32, v *variant) {
	*v = variant{}
	if failed(el.callValOut(slotGetCachedPropertyValue, uintptr(uint32(id)), unsafe.Pointer(v))) {
		*v = variant{}
	}
}

// cachedNumber reads a cached whole number by its property id, -1 when it
// has none.
func cachedNumber(el com, id int32) int {
	var v variant
	cachedProp(el, id, &v)
	defer v.clear()
	if n, ok := v.int32(); ok {
		return int(n)
	}
	return -1
}

// cachedText reads a cached string by its property id, "" when it has
// none.
func cachedText(el com, id int32) string {
	var v variant
	cachedProp(el, id, &v)
	defer v.clear()
	return v.string()
}

// cachedFlag reads a cached boolean by its property id.
func cachedFlag(el com, id int32) bool {
	var v variant
	cachedProp(el, id, &v)
	defer v.clear()
	return v.boolean()
}

// element builds the driver's view of a cached element and its cached
// children, taking ownership of el. It runs on the thread.
//
// inPage says the element sits inside a document, as a web page's
// elements do. Chromium draws the browser's own buttons and tabs too, with
// ids and classes of its own ("view_1001", "BackForwardButton"), so a
// Chromium element keeps its id and class only in a page, where they are
// the page's HTML id and class; other apps keep their id anywhere.
func (u *uia) element(el com, kept *int, inPage bool) *desktop.Element {
	*kept++
	controlType, aria, msaa := cachedInt(el, slotCachedControlType), cachedString(el, slotCachedAriaRole), int32(cachedNumber(el, propLegacyRole))
	role := elementRole(controlType, aria, msaa)
	ref := &uiaRef{u: u, el: el, role: role}
	if ref.grid = cachedFlag(el, propIsGrid); ref.grid {
		ref.rows, ref.cols = cachedNumber(el, propGridRowCount), cachedNumber(el, propGridColumnCount)
	}
	if ref.cell = cachedFlag(el, propIsGridItem); ref.cell {
		ref.row, ref.col = cachedNumber(el, propGridItemRow), cachedNumber(el, propGridItemColumn)
	}
	n := &desktop.Element{Role: role, Name: cachedString(el, slotCachedName), Ref: ref}
	switch chromium := cachedText(el, propFrameworkID) == "Chrome"; {
	case chromium && inPage:
		n.ID, n.Class = cachedText(el, propAutomationID), cachedText(el, propClassName)
	case !chromium:
		// The class is left out: outside a page it is the window class
		// Windows draws a control with ("Button"), not one the app chose.
		// An id of digits alone is left out too: a Windows Forms control
		// whose code gives it no name answers with a number made from its
		// window ("1377082"), new each time the app runs.
		if id := cachedText(el, propAutomationID); strings.Trim(id, "0123456789") != "" {
			n.ID = id
		}
	}
	password := cachedBool(el, slotCachedIsPassword)
	enabled := cachedBool(el, slotCachedIsEnabled)
	add := func(s string) { n.States = append(n.States, s) }
	if cachedBool(el, slotCachedHasKeyboardFocus) {
		add("focused")
	}
	if password {
		add("protected")
	}

	invoke, toggle := cachedFlag(el, propIsInvoke), cachedFlag(el, propIsToggle)
	sel, expand := cachedFlag(el, propIsSelectionItem), cachedFlag(el, propIsExpandCollapse)
	value, rng := cachedFlag(el, propIsValue), cachedFlag(el, propIsRangeValue)
	// Whether a data item is a cell or a row shows only once its own
	// elements are read, below, on whichever way this returns.
	defer func() {
		if r := tableRole(controlType, aria, msaa, value, len(n.Children)); r != n.Role {
			n.Role, ref.role = r, r
		}
	}()
	var legacyAction bool
	if cachedFlag(el, propIsLegacyIAccessible) {
		var v variant
		cachedProp(el, propLegacyDefaultAction, &v)
		legacyAction = v.string() != ""
		v.clear()
	}
	valueReadOnly, rangeReadOnly := true, true
	if value {
		valueReadOnly = cachedFlag(el, propValueIsReadOnly)
		if !password {
			var v variant
			cachedProp(el, propValueValue, &v)
			n.Value = clipValue(v.string())
			v.clear()
		}
	}
	if n.Value == "" && !password && (role == "textbox" || role == "combobox") && cachedFlag(el, propIsTextPattern) {
		// An editor built of a page's own elements, like a chat's or a
		// mail's composer, has no value through the Value pattern, so its
		// text is read through the Text pattern. An empty editor's text is
		// its placeholder, its label, or an object mark (U+FFFC) standing
		// for nothing, none of which is a value.
		text := documentText(el)
		if shown := strings.TrimSpace(strings.ReplaceAll(text, "￼", "")); shown != "" && !strings.EqualFold(shown, strings.TrimSpace(n.Name)) {
			n.Value = clipValue(text)
		}
	}
	if rng {
		rangeReadOnly = cachedFlag(el, propRangeValueIsReadOnly)
		var v variant
		cachedProp(el, propRangeValueValue, &v)
		if f, ok := v.float64(); ok && n.Value == "" {
			n.Value = strconv.FormatFloat(f, 'g', -1, 64)
		}
		v.clear()
	}
	if toggle {
		var v variant
		cachedProp(el, propToggleState, &v)
		switch s, _ := v.int32(); s {
		case toggleOn:
			add("checked")
		case toggleIndeterminate:
			add("mixed")
		}
		v.clear()
	}
	if sel && cachedFlag(el, propSelectionIsSelected) {
		add("selected")
	}
	if expand {
		var v variant
		cachedProp(el, propExpandCollapseState, &v)
		switch s, _ := v.int32(); s {
		case expandExpanded, expandPartially:
			add("expanded")
		case expandCollapsed:
			add("collapsed")
		}
		v.clear()
	}
	if !enabled && desktop.Interactive(role) {
		add("disabled")
	}
	// A combobox is typed in only when it has the Text pattern, or a text
	// box of its own (below): Edge's and Chrome's <select>, and a Windows
	// Forms list that is not typed in, report a value that can be written,
	// as a text field does, but nothing can be typed in them; they are
	// dropdowns whose option is chosen.
	if value && !valueReadOnly && (role == "textbox" || role == "document" || role == "combobox" && cachedFlag(el, propIsTextPattern)) {
		add("editable")
	}
	if cachedBool(el, slotCachedIsOffscreen) {
		add("offscreen")
	}
	n.Press = invoke || toggle || sel || expand || legacyAction
	n.Settable = (value && !valueReadOnly) || (rng && !rangeReadOnly)

	var arr com
	if hr := el.callOut(slotGetCachedChildren, unsafe.Pointer(&arr.p)); failed(hr) || arr.isNil() {
		return n
	}
	defer arr.release()
	var length int32
	if failed(arr.callOut(slotArrayLength, unsafe.Pointer(&length))) {
		return n
	}
	for i := int32(0); i < length && *kept < maxElements; i++ {
		var c com
		if hr := arr.callValOut(slotArrayElement, uintptr(uint32(i)), unsafe.Pointer(&c.p)); failed(hr) || c.isNil() {
			continue
		}
		n.Children = append(n.Children, u.element(c, kept, inPage || role == "document"))
	}
	// A desktop app's combobox typed in, as the Run dialog's, has the Text
	// pattern on the text box inside it, not on itself.
	typedIn := slices.ContainsFunc(n.Children, func(c *desktop.Element) bool { return c.Role == "textbox" })
	if role == "combobox" && value && !valueReadOnly && typedIn && !slices.Contains(n.States, "editable") {
		add("editable")
	}
	return n
}

// clipValue cuts a value to desktop.MaxTextRunes characters.
func clipValue(s string) string {
	if r := []rune(s); len(r) > desktop.MaxTextRunes {
		return string(r[:desktop.MaxTextRunes])
	}
	return s
}

// window is the native window an element is, or 0 for an element drawn
// inside another's window. It runs on the thread.
func (r *uiaRef) window() (sys.HWND, error) {
	var hwnd uintptr
	if hr := r.el.callOut(slotCurrentNativeWindowHandle, unsafe.Pointer(&hwnd)); failed(hr) {
		return 0, uiaErr(hr, "read its window")
	}
	return sys.HWND(hwnd), nil
}

// pattern asks a live element for a control pattern. It runs on the
// thread.
func (r *uiaRef) pattern(id int32, iid *guid) (com, error) {
	var p com
	hr := r.el.callValPtrOut(slotGetCurrentPatternAs, uintptr(uint32(id)), unsafe.Pointer(iid), unsafe.Pointer(&p.p))
	if failed(hr) {
		return com{}, uiaErr(hr, "get a control pattern")
	}
	if p.isNil() {
		return com{}, desktop.ErrNoAction
	}
	return p, nil
}

// run calls a control pattern's method that takes no argument. It runs on
// the thread.
func (r *uiaRef) run(id int32, iid *guid, slot int, what string) error {
	p, err := r.pattern(id, iid)
	if err != nil {
		return err
	}
	defer p.release()
	if hr := p.call0(slot); failed(hr) {
		if hr == hrMemberNotFound {
			return desktop.ErrNoAction
		}
		return uiaErr(hr, what)
	}
	return nil
}

// expandOrCollapse expands a collapsed element and collapses an expanded
// one. It runs on the thread.
func (r *uiaRef) expandOrCollapse() error {
	p, err := r.pattern(patternExpandCollapse, &iidExpandCollapsePattern)
	if err != nil {
		return err
	}
	defer p.release()
	var state int32
	if hr := p.callOut(slotExpandState, unsafe.Pointer(&state)); failed(hr) {
		return uiaErr(hr, "read whether it is expanded")
	}
	slot := slotExpand
	switch state {
	case expandExpanded, expandPartially:
		slot = slotCollapse
	case expandLeaf:
		return desktop.ErrNoAction
	}
	if hr := p.call0(slot); failed(hr) {
		return uiaErr(hr, "expand or collapse")
	}
	return nil
}

// press clicks an element through the pattern its role calls for first,
// then the others in turn. It runs on the thread.
func (r *uiaRef) press() error {
	invoke := func() error { return r.run(patternInvoke, &iidInvokePattern, slotInvoke, "invoke") }
	toggle := func() error { return r.run(patternToggle, &iidTogglePattern, slotToggle, "toggle") }
	sel := func() error { return r.run(patternSelectionItem, &iidSelectionItemPattern, slotSelect, "select") }
	legacy := func() error {
		return r.run(patternLegacyIAccessible, &iidLegacyIAccessiblePattern, slotLegacyDefaultAction, "do its default action")
	}
	order := []func() error{invoke, toggle, sel, r.expandOrCollapse, legacy}
	switch r.role {
	case "checkbox", "switch":
		order = []func() error{toggle, invoke, legacy}
	case "radio", "tab", "listitem", "treeitem", "option":
		order = []func() error{sel, invoke, toggle, r.expandOrCollapse, legacy}
	case "combobox":
		order = []func() error{r.expandOrCollapse, invoke, legacy}
	case "menuitem": // one with a submenu opens it, where Invoke may do nothing
		order = []func() error{r.expandOrCollapse, invoke, toggle, legacy}
	}
	for _, f := range order {
		if err := f(); !errors.Is(err, desktop.ErrNoAction) {
			return err
		}
	}
	return desktop.ErrNoAction
}

// setValue sets text through the Value pattern, a number through
// RangeValue, or else either through LegacyIAccessible. On arm64 an
// element with RangeValue, like a slider, answers ErrNoAction, as arm64
// cannot pass RangeValue the double it takes: keys move it there. It runs
// on the thread.
func (r *uiaRef) setValue(v string) error {
	if p, err := r.pattern(patternValue, &iidValuePattern); err == nil {
		defer p.release()
		b, err := newBSTR(v)
		if err != nil {
			return err
		}
		defer b.free()
		if hr := p.callVal(slotValueSetValue, uintptr(b.p)); failed(hr) {
			return uiaErr(hr, "set the value")
		}
		return nil
	} else if !errors.Is(err, desktop.ErrNoAction) {
		return err
	}
	if p, err := r.pattern(patternRangeValue, &iidRangeValuePattern); err == nil {
		defer p.release()
		if !canPassDouble {
			return desktop.ErrNoAction
		}
		f, perr := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if perr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("value %q is not a number, and this element takes one", v)
		}
		if hr := p.callVal(slotRangeSetValue, uintptr(math.Float64bits(f))); failed(hr) {
			return uiaErr(hr, "set the value")
		}
		return nil
	} else if !errors.Is(err, desktop.ErrNoAction) {
		return err
	}
	p, err := r.pattern(patternLegacyIAccessible, &iidLegacyIAccessiblePattern)
	if err != nil {
		return err
	}
	defer p.release()
	u16, err := sys.UTF16PtrFromString(v)
	if err != nil {
		return errors.New("text with a NUL character cannot be set")
	}
	if hr := p.callPtr(slotLegacySetValue, unsafe.Pointer(u16)); failed(hr) {
		if hr == hrMemberNotFound {
			return desktop.ErrNoAction
		}
		return uiaErr(hr, "set the value")
	}
	return nil
}

// focus gives an element the keyboard focus and waits until it has it,
// since an app may refuse SetFocus or take the focus back. Unless the
// element is gone it answers ErrNoAction when that fails, so the core
// clicks the element instead. It runs on the thread.
func (r *uiaRef) focus() error {
	if hr := r.el.call0(slotSetFocus); failed(hr) {
		if err := uiaErr(hr, "focus it"); errors.Is(err, desktop.ErrGone) {
			return err
		}
		return desktop.ErrNoAction
	}
	for range 35 {
		has, err := r.hasFocus()
		if err != nil {
			if errors.Is(err, desktop.ErrGone) {
				return err
			}
			return desktop.ErrNoAction
		}
		if has {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return desktop.ErrNoAction
}

// hasFocus reports whether the element has the keyboard focus now, as the
// app says at this moment rather than as a read cached it. It runs on the
// thread.
func (r *uiaRef) hasFocus() (bool, error) {
	var has int32
	if hr := r.el.callOut(slotCurrentHasKeyboardFocus, unsafe.Pointer(&has)); failed(hr) {
		return false, uiaErr(hr, "read where the keyboard is")
	}
	return has != 0, nil
}

// bounds is where the element is on the screen now. It runs on the
// thread.
func (r *uiaRef) bounds() (desktop.Rect, error) {
	var rc rect
	if hr := r.el.callOut(slotCurrentBoundingRect, unsafe.Pointer(&rc)); failed(hr) {
		return desktop.Rect{}, uiaErr(hr, "read where it is")
	}
	return rc.toRect(), nil
}

// documentText is an element's whole text through its Text pattern, at
// most desktop.MaxTextRunes characters, or "" when it has none or the pattern fails.
func documentText(el com) string {
	r := documentRange(el)
	if r.isNil() {
		return ""
	}
	defer r.release()
	text, _ := rangeText(r, desktop.MaxTextRunes)
	return text
}

// documentRange is the range of an element's whole text through its Text
// pattern, for the caller to release, or nil when it has none.
func documentRange(el com) com {
	var p, r com
	if failed(el.callValPtrOut(slotGetCurrentPatternAs, uintptr(uint32(patternText)), unsafe.Pointer(&iidTextPattern), unsafe.Pointer(&p.p))) || p.isNil() {
		return com{}
	}
	defer p.release()
	if failed(p.callOut(slotTextDocumentRange, unsafe.Pointer(&r.p))) {
		return com{}
	}
	return r
}

// rangeText is a text range's text, at most max characters, and the
// HRESULT when reading it failed.
func rangeText(r com, max int) (string, uint32) {
	var b unsafe.Pointer
	if hr := r.callValOut(slotRangeGetText, uintptr(max), unsafe.Pointer(&b)); failed(hr) {
		return "", hr
	}
	return takeBSTR(b), 0
}

// selectText selects the characters span picks of an element's text,
// through its Text pattern, or for a Win32 edit control without one
// through the control's own messages. The element gets the keyboard focus
// first, as a drag over its text would give it, so keys typed next replace
// the selection; one that takes no focus, like a page's text, is still
// selected. A password field's text is never read. It runs on the thread.
//
// A range of the whole text has its start moved to the first character and
// its end to the last. Apps count those moves in UTF-16 units as a rule,
// so the range's own text is checked against the characters picked, and
// nothing is selected when they differ: an app that counts otherwise is
// refused rather than having other text selected.
func (r *uiaRef) selectText(span func(string) (int, int, error)) error {
	var password int32
	if hr := r.el.callOut(slotCurrentIsPassword, unsafe.Pointer(&password)); failed(hr) {
		return uiaErr(hr, "read whether it is a password field")
	}
	if password != 0 {
		return errProtected
	}
	doc := documentRange(r.el)
	if doc.isNil() {
		return r.selectInEdit(span)
	}
	defer doc.release()
	text, hr := rangeText(doc, desktop.MaxTextRunes)
	if failed(hr) {
		return uiaErr(hr, "read its text")
	}
	start, end, err := span(text)
	if err != nil {
		return err
	}
	s16, e16 := desktop.UTF16Span(text, start, end)
	var sel, past com
	if hr := doc.callOut(slotRangeClone, unsafe.Pointer(&sel.p)); failed(hr) {
		return uiaErr(hr, "select the text")
	}
	defer sel.release()
	if hr := doc.callOut(slotRangeClone, unsafe.Pointer(&past.p)); failed(hr) {
		return uiaErr(hr, "select the text")
	}
	defer past.release()
	var moved, movedPast int32
	if hr := sel.callValValValOut(slotRangeMoveByUnit, endpointStart, unitCharacter, uintptr(s16), unsafe.Pointer(&moved)); failed(hr) {
		return uiaErr(hr, "select the text")
	}
	if hr := past.callValValValOut(slotRangeMoveByUnit, endpointStart, unitCharacter, uintptr(e16), unsafe.Pointer(&movedPast)); failed(hr) {
		return uiaErr(hr, "select the text")
	}
	if hr := sel.callValObjVal(slotRangeMoveByRange, endpointEnd, past, endpointStart); failed(hr) {
		return uiaErr(hr, "select the text")
	}
	if got, _ := rangeText(sel, e16-s16+1); int(moved) != s16 || int(movedPast) != e16 || got != string([]rune(text)[start:end]) {
		return errors.New("the app counts its text's characters otherwise, so nothing was selected: drag over the text with the pointer, or use keys")
	}
	if err := r.focus(); errors.Is(err, desktop.ErrGone) {
		return err
	}
	if hr := sel.call0(slotRangeSelect); failed(hr) {
		return uiaErr(hr, "select the text")
	}
	return nil
}

// selectInEdit selects the characters span picks of a Win32 edit
// control's text, for an element without the Text pattern, like a
// WinForms text box read through its older accessibility layer. Its text
// is read with WM_GETTEXT and the part selected with EM_SETSEL, both
// counted in the control's own UTF-16 units. Any other element answers
// ErrNoAction. It runs on the thread.
func (r *uiaRef) selectInEdit(span func(string) (int, int, error)) error {
	h, err := r.window()
	if err != nil {
		return err
	}
	if h == 0 || !editClass(className(h)) {
		return desktop.ErrNoAction
	}
	text, err := editText(h, desktop.MaxTextRunes)
	if err != nil {
		return err
	}
	start, end, err := span(text)
	if err != nil {
		return err
	}
	if err := r.focus(); errors.Is(err, desktop.ErrGone) {
		return err
	}
	s16, e16 := desktop.UTF16Span(text, start, end)
	return selectEdit(h, s16, e16)
}
