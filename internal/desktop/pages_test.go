// Tests for reading and acting through a browser's page, when its
// extension answers for the window, and through accessibility when not.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// pageRef is a pretend page's element handle.
type pageRef string

// pretendPages is a pretend browser extension: it answers for the Browser
// window (id 12) with a page of its own, unless off, and keeps what it was
// asked to do and the value its field was given. While it captures, seen
// takes what a person does in the page, and pending is what a flush still
// gives.
type pretendPages struct {
	mu      sync.Mutex
	off     bool
	noPlace bool // the page's place on the screen is not known
	done    []string
	value   string
	seen    func(PageAction)
	pending []PageAction
	tabs    []Tab // the Browser window's tabs
	// uncaptured says the shown page is not the extension's to capture,
	// as a browser's own new tab page, which takes no recorder.
	uncaptured bool
	// untitled says the extension cannot name the window's tabs, as for
	// a new tab page it may not read, though its browser is connected.
	untitled bool
	shows    func(id int64) // runs as a tab is shown, as the browser retitles its window
	// reach says, for each press the page is asked to watch for in turn,
	// whether it saw it on its element; true once they run out. noWatch
	// says the page cannot watch, and pressFails that its own press fails.
	reach      []bool
	noWatch    bool
	pressFails bool
	// leavesAt is the watch, counted from 1, whose press leads to another
	// page, as a button that opens one: once it has answered, the element
	// is gone. 0 is never.
	leavesAt int
	watched  int
	left     bool
}

// WatchPress has the pretend page watch for a press, answering as reach
// says.
func (p *pretendPages) WatchPress(_ context.Context, ref any) (func(context.Context) bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.noWatch {
		return nil, errors.New("the page cannot watch for a press")
	}
	reached := true
	if len(p.reach) > 0 {
		reached, p.reach = p.reach[0], p.reach[1:]
	}
	p.watched++
	leaves := p.watched == p.leavesAt
	return func(context.Context) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.left = p.left || leaves
		return reached
	}, nil
}

// Tabs lists the Browser window's tabs, unless off.
func (p *pretendPages) Tabs(_ context.Context, w Window) ([]Tab, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.off || p.untitled || w.ID != 12 {
		return nil, false, nil
	}
	return slices.Clone(p.tabs), true, nil
}

// ShowTab keeps that a tab was shown, and makes it the active one.
func (p *pretendPages) ShowTab(_ context.Context, w Window, id int64) error {
	p.mu.Lock()
	for i := range p.tabs {
		p.tabs[i].Active = p.tabs[i].ID == id
	}
	shows := p.shows
	p.mu.Unlock()
	if shows != nil {
		shows(id)
	}
	return p.keep(fmt.Sprintf("show %d", id))
}

// Capture keeps seen until ctx ends; its flush gives what is pending.
func (p *pretendPages) Capture(ctx context.Context, seen func(PageAction)) (func(context.Context), error) {
	p.mu.Lock()
	p.seen = seen
	p.mu.Unlock()
	go func() {
		<-ctx.Done()
		p.mu.Lock()
		p.seen = nil
		p.mu.Unlock()
	}()
	return func(context.Context) {
		p.mu.Lock()
		pending := p.pending
		p.pending = nil
		p.mu.Unlock()
		for _, a := range pending {
			seen(a)
		}
	}, nil
}

// Browsers names the one browser the pretend extension is in, unless off.
func (p *pretendPages) Browsers(context.Context) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.off {
		return nil
	}
	return []string{"edge"}
}

// Capturing reports whether the Browser window's page is being captured.
func (p *pretendPages) Capturing(_ context.Context, w Window) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen != nil && w.ID == 12 && !p.uncaptured
}

// did is a person doing a in the page.
func (p *pretendPages) did(a PageAction) {
	p.mu.Lock()
	seen := p.seen
	p.mu.Unlock()
	seen(a)
}

// Tree is the Bank Accounts page, for the Browser window alone.
func (p *pretendPages) Tree(_ context.Context, w Window) (*Element, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.off || w.ID != 12 {
		return nil, false, nil
	}
	return &Element{Role: "window", Name: "Browser", Children: []*Element{
		{Role: "document", Name: "Bank Accounts", Children: []*Element{
			{Role: "textbox", Name: "Account Name", Value: p.value, Settable: true, States: []string{"editable"}, Ref: pageRef("name")},
			{Role: "button", Name: "Search", Press: true, Ref: pageRef("search")},
		}},
	}}, true, nil
}

// Owns reports whether ref is one of the page's elements.
func (p *pretendPages) Owns(ref any) bool {
	_, ok := ref.(pageRef)
	return ok
}

// Press keeps a press, unless pressFails, or the page has left.
func (p *pretendPages) Press(_ context.Context, ref any) error {
	p.mu.Lock()
	fails, left := p.pressFails, p.left
	p.mu.Unlock()
	if left {
		return ErrGone
	}
	if fails {
		return errors.New("the page could not press it")
	}
	return p.keep("press " + string(ref.(pageRef)))
}

// Focus keeps a focus.
func (p *pretendPages) Focus(_ context.Context, ref any) error {
	return p.keep("focus " + string(ref.(pageRef)))
}

// SetValue keeps a value set.
func (p *pretendPages) SetValue(_ context.Context, ref any, v string) error {
	p.mu.Lock()
	p.value = v
	p.mu.Unlock()
	return p.keep("set " + string(ref.(pageRef)) + " " + v)
}

// Bounds puts every element at one place in the Browser window, unless
// noPlace says the page's place on the screen is not known; none is
// anywhere once the page has left.
func (p *pretendPages) Bounds(context.Context, any) (Rect, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.left {
		return Rect{}, ErrGone
	}
	if p.noPlace {
		return Rect{}, ErrNoAction
	}
	return Rect{X: 1100, Y: 600, W: 100, H: 20}, nil
}

// SelectText has nothing to select.
func (p *pretendPages) SelectText(context.Context, any, func(string) (int, int, error)) error {
	return ErrNoAction
}

// Outline is the page's outline, for the Browser window alone.
func (p *pretendPages) Outline(_ context.Context, w Window) (string, bool, error) {
	if p.off || w.ID != 12 {
		return "", false, nil
	}
	return `<input id="name" type="text">`, true, nil
}

// Options has no dropdown.
func (p *pretendPages) Options(context.Context, any) ([]string, error) { return nil, ErrNoAction }

// keep notes one thing done.
func (p *pretendPages) keep(what string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done = append(p.done, what)
	return nil
}

// TestABrowserWindowIsReadThroughItsPage checks that a window the
// extension answers for is read as its page shows, and any other through
// accessibility.
func TestABrowserWindowIsReadThroughItsPage(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Pages: &pretendPages{}})
	if r := c.tool("read_window", map[string]any{"window_id": 12}); !strings.Contains(r.text(), `textbox "Account Name"`) || strings.Contains(r.text(), `tab "Inbox"`) {
		t.Errorf("the browser's read:\n%s", r.text())
	}
	if r := c.tool("read_window", map[string]any{"window_id": 11}); !strings.Contains(r.text(), `textbox "Title"`) {
		t.Errorf("the notes app's read:\n%s", r.text())
	}
}

// TestAPageIsActedOnThroughThePage checks that a field of a page is set,
// and its button pressed, through the page.
func TestAPageIsActedOnThroughThePage(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	read := c.tool("read_window", map[string]any{"window_id": 12})
	snap := read.Structured["snapshot"].(string)
	if r := c.tool("fill_field", map[string]any{"element_token": snap + ":1", "value": "Payroll USD"}); r.IsError {
		t.Fatalf("fill_field: %s", r.text())
	}
	if r := c.tool("click_element", map[string]any{"element_token": snap + ":2"}); r.IsError {
		t.Fatalf("click_element: %s", r.text())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Contains(p.done, "set name Payroll USD") || slices.Contains(p.done, "press search") {
		t.Errorf("the page was asked: %q", p.done)
	}
}

// TestAPagesButtonIsClickedWithThePointer checks that a click on a page's
// element goes with the pointer at its place, which the page gives: a
// press from the page's own script carries no person's gesture, and a
// browser then skips the history it makes and refuses the windows it
// opens. Where the page cannot say its place, it is pressed in the page.
func TestAPagesButtonIsClickedWithThePointer(t *testing.T) {
	p := &pretendPages{}
	f := newFake()
	c := serveFakeWith(t, f, Options{Pages: p})
	read := c.tool("read_window", map[string]any{"window_id": 12})
	snap := read.Structured["snapshot"].(string)
	if r := c.tool("click_element", map[string]any{"element_token": snap + ":2"}); r.IsError || r.Structured["route"] != "pointer" {
		t.Fatalf("click_element: %s %v", r.text(), r.Structured)
	}
	if got := f.done(); !slices.Contains(got, "click 1150,610 left 1") {
		t.Errorf("the backend did %v, want a click at the button's middle", got)
	}
	p.mu.Lock()
	p.noPlace = true
	p.mu.Unlock()
	if r := c.tool("click_element", map[string]any{"element_token": snap + ":2"}); r.IsError || r.Structured["route"] != "accessibility" {
		t.Fatalf("with no place: %s %v", r.text(), r.Structured)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Contains(p.done, "press search") {
		t.Errorf("with no place, the page was asked: %q", p.done)
	}
}

// TestAPagesOutlineIsGivenWhereTheExtensionReadsIt checks that a browser
// window's page is outlined through the extension, and that a window it
// does not read is refused, saying to read it instead.
func TestAPagesOutlineIsGivenWhereTheExtensionReadsIt(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Pages: &pretendPages{}})
	if r := c.tool("outline_page", map[string]any{"window_id": 12}); r.IsError || !strings.Contains(r.text(), `<input id="name" type="text">`) {
		t.Errorf("the browser's outline:\n%s", r.text())
	}
	if r := c.tool("outline_page", map[string]any{"window_id": 11}); !r.IsError || !strings.Contains(r.text(), "read_window") {
		t.Errorf("the notes app's outline:\n%s", r.text())
	}
}

// TestAPageTheExtensionDoesNotAnswerForIsReadThroughAccessibility checks
// that with no extension answering, the browser's window is read as
// accessibility shows it, its tabs and all.
func TestAPageTheExtensionDoesNotAnswerForIsReadThroughAccessibility(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Pages: &pretendPages{off: true}})
	if r := c.tool("read_window", map[string]any{"window_id": 12}); !strings.Contains(r.text(), `tab "Inbox"`) {
		t.Errorf("the browser's read:\n%s", r.text())
	}
}

// TestTheBrowsersWithTheExtensionAreNamed checks that find_browsers names
// each browser whose extension is connected, says so in words when none
// is, and when the computer has no extension at all.
func TestTheBrowsersWithTheExtensionAreNamed(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	r := c.tool("find_browsers", map[string]any{})
	if got, _ := json.Marshal(r.Structured["browsers"]); string(got) != `["edge"]` || !strings.Contains(r.text(), "edge") {
		t.Errorf("with one connected: %s, %q", got, r.text())
	}
	p.mu.Lock()
	p.off = true
	p.mu.Unlock()
	r = c.tool("find_browsers", map[string]any{})
	if got, _ := json.Marshal(r.Structured["browsers"]); string(got) != `[]` || !strings.Contains(r.text(), "accessibility") {
		t.Errorf("with none connected: %s, %q", got, r.text())
	}
	r = serveFake(t, newFake()).tool("find_browsers", map[string]any{})
	if got, _ := json.Marshal(r.Structured["browsers"]); string(got) != `[]` {
		t.Errorf("with no extension on the computer: %s", got)
	}
}

// pageChain is the Browser window, its page, and el in it.
func pageChain(page string, el ...*Element) []*Element {
	return append([]*Element{{Role: "window", Name: "Browser"},
		{Role: "document", Name: page, Value: "https://bank.example.com/manage"}}, el...)
}

// TestWhatAPersonDoesInAPageIsCapturedByThePage checks that while a page
// is captured by its extension, what it reports becomes the recording's
// actions: a field's value as a set, a button as a click that says it may
// submit and its page; that the driver's own capture of a press in that
// page is left out, so nothing is captured twice; that a press in a
// window of no page first has the page give what it still holds, in
// order; and that stopping gives it too.
func TestWhatAPersonDoesInAPageIsCapturedByThePage(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			return Window{}, nil // the Notes window, as the fake reads it
		}
		return browser, pageChain("Bank Accounts", &Element{Role: "button", Name: "Search", Press: true})
	}
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	name := &Element{Role: "textbox", Name: "Account Name", Settable: true}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Bank Accounts", name), Value: "Payroll USD"})
	f.person(Input{X: 1100, Y: 600, Button: "left"}) // the driver's own hook sees the press too
	p.did(PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("Bank Accounts", &Element{Role: "button", Name: "Save", Press: true}), Button: "left"})
	p.mu.Lock()
	p.pending = []PageAction{{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Bank Accounts", name), Value: "Payroll EUR"}}
	p.mu.Unlock()
	f.person(Input{X: 130, Y: 65, Button: "left"}) // Save, in the Notes window
	p.mu.Lock()
	p.pending = []PageAction{{Window: browser, Kind: protocol.CapturedChoose, Chain: pageChain("Bank Accounts", &Element{Role: "combobox", Name: "Search By"}), Value: "Bank Number"}}
	p.mu.Unlock()
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	var lines []string
	for _, a := range got {
		lines = append(lines, a.Kind+" "+a.Target.Name+" "+a.Value)
	}
	want := []string{"set Account Name Payroll USD", "click Save ", "set Account Name Payroll EUR", "click Save ", "choose Search By Bank Number"}
	if !slices.Equal(lines, want) {
		t.Fatalf("captured %q, want %q", lines, want)
	}
	if save := got[1]; !save.Submits || save.Page != "https://bank.example.com/manage" || save.Target.Window != "Browser" || save.Target.App != "browser" {
		t.Errorf("the page's Save was captured as %+v", save)
	}
}

// TestAPressInAFrameIsCapturedByTheDriver checks that a press inside a
// frame of a captured page, which the page's extension does not see, is
// captured by the driver itself.
func TestAPressInAFrameIsCapturedByTheDriver(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			return Window{}, nil
		}
		return browser, pageChain("Bank Accounts", &Element{Role: "document", Name: "Payment"}, &Element{Role: "button", Name: "Pay", Press: true})
	}
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 1100, Y: 600, Button: "left"})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedClick || got[0].Target.Name != "Pay" {
		t.Errorf("captured %+v, want the click on Pay", got)
	}
}

// TestKeysAreTakenByWhoeverHasTheFocus checks that keys typed in a page
// with no press there, as into a field the page put the cursor in, are
// left to the page's extension, so nothing is captured twice; and that
// once the person presses in a desktop app, its keys are the driver's
// again, though the page then gives the field it still held.
func TestKeysAreTakenByWhoeverHasTheFocus(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	name := &Element{Role: "textbox", Name: "Account Name", Settable: true}
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			return Window{}, nil // the Notes window, as the fake reads it
		}
		return browser, pageChain("Bank Accounts", name)
	}
	f.mu.Lock()
	f.focused = "page-name"
	f.bounds["page-name"] = Rect{X: 1100, Y: 600, W: 200, H: 20}
	f.mu.Unlock()
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	// The cursor is in the page's field already: the keys are the page's.
	f.person(Input{Key: "a"})
	f.person(Input{Key: "enter"})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Bank Accounts", name), Value: "a"})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedPress, Chain: pageChain("Bank Accounts", name), Value: "enter", PageFocused: true})
	// A press in Notes: the page gives what it still held, and the keys
	// after it are Notes' own.
	p.mu.Lock()
	p.pending = []PageAction{{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Bank Accounts", name), Value: "ab"}}
	p.mu.Unlock()
	f.person(Input{X: 130, Y: 65, Button: "left"}) // Save, in the Notes window
	f.mu.Lock()
	f.focused = "save" // the press moved the focus to it
	f.mu.Unlock()
	f.person(Input{Key: "enter"})
	f.person(Input{Key: "s", Mods: []string{"ctrl"}})
	c.tool("stop_recording", map[string]any{})
	var lines []string
	for _, a := range c.captured(0) {
		lines = append(lines, strings.Join(strings.Fields(a.Kind+" "+a.Target.Name+" "+a.Value), " "))
	}
	want := []string{"set Account Name a", "press Account Name enter", "set Account Name ab", "click Save", "press Save enter", "press Save ctrl+s"}
	if !slices.Equal(lines, want) {
		t.Fatalf("captured %q, want %q", lines, want)
	}
}

// TestAMarkIsCapturedOnTheElementItIsMadeOn checks the marks a person
// makes while recording: one a page's extension tells, as from its
// right-click menu, is captured on the page's element with what it holds;
// and Ctrl+Alt+Shift with C, W or O marks the element the pointer rests
// on, in any app, as a check, a wait or an only-when, the keys themselves
// being no step.
func TestAMarkIsCapturedOnTheElementItIsMadeOn(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	status := &Element{Role: "textbox", Name: "Status", Value: "Active"}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedCheck, Chain: pageChain("Bank Accounts", status), Value: "Active"})
	marks := []string{"ctrl", "alt", "shift"}
	f.person(Input{X: 130, Y: 65, Rest: true}) // the pointer rests on Save, in the Notes window
	for _, key := range []string{"c", "w", "o"} {
		f.person(Input{Key: key, Mods: marks})
	}
	c.tool("stop_recording", map[string]any{})
	var lines []string
	for _, a := range c.captured(0) {
		lines = append(lines, strings.Join(strings.Fields(a.Kind+" "+a.Target.Name+" "+a.Value), " "))
	}
	want := []string{"check Status Active", "check Save", "wait Save", "only_when Save"}
	if !slices.Equal(lines, want) {
		t.Fatalf("captured %q, want %q", lines, want)
	}
}

// TestAPressInAPagesOwnPopupIsLeftToThePage checks that while a person
// works in a captured page, a press in a window of the browser's with no
// title, as the list a dropdown opens or the right-click menu, is no
// step of the driver's: the page tells what was chosen. Accessibility
// there may read what lies under the popup, as a table's cell. The keys
// stay the page's after it.
func TestAPressInAPagesOwnPopupIsLeftToThePage(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	by := &Element{Role: "combobox", Name: "Search By"}
	f.at = func(x, y int) (Window, []*Element) {
		switch {
		case x < 1000:
			return Window{}, nil // the Notes window, as the fake reads it
		case y > 700: // the dropdown's list, in a window of its own
			return Window{ID: 77, PID: 200, App: "browser"}, []*Element{{Role: "window"}, {Role: "table", Name: "Results"}, {Role: "gridcell", Name: "No search conducted."}}
		}
		return browser, pageChain("Bank Accounts", by)
	}
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 1100, Y: 600, Button: "left"}) // into the dropdown, in the page
	f.person(Input{X: 1100, Y: 720, Button: "left"}) // an option, in the list's own window
	p.did(PageAction{Window: browser, Kind: protocol.CapturedChoose, Chain: pageChain("Bank Accounts", by), Value: "Bank Number"})
	f.person(Input{Key: "enter"}) // still the page's to tell
	c.tool("stop_recording", map[string]any{})
	var lines []string
	for _, a := range c.captured(0) {
		lines = append(lines, strings.Join(strings.Fields(a.Kind+" "+a.Target.Name+" "+a.Value), " "))
	}
	if want := []string{"choose Search By Bank Number"}; !slices.Equal(lines, want) {
		t.Fatalf("captured %q, want %q", lines, want)
	}
}

// queuedPages is a pretend extension whose word of what a person did is
// taken on a goroutine of its own, in the order it came, and whose flush
// waits for the word queued before it, up to 5 s, as the real extension's
// link does.
type queuedPages struct {
	*pretendPages
	events chan func()
}

// newQueuedPages starts a pretend extension's queue, which ends with the
// test.
func newQueuedPages(t *testing.T) *queuedPages {
	q := &queuedPages{pretendPages: &pretendPages{}, events: make(chan func(), 16)}
	go func() {
		for give := range q.events {
			give()
		}
	}()
	t.Cleanup(func() { close(q.events) })
	return q
}

// Capture keeps seen as the pretend extension does; its flush returns once
// the word queued before it is taken, or after 5 s.
func (q *queuedPages) Capture(ctx context.Context, seen func(PageAction)) (func(context.Context), error) {
	if _, err := q.pretendPages.Capture(ctx, seen); err != nil {
		return nil, err
	}
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		done := make(chan struct{})
		q.events <- func() { close(done) }
		select {
		case <-done:
		case <-ctx.Done():
		}
	}, nil
}

// tell queues the extension's word of what a person did in the page.
func (q *queuedPages) tell(a PageAction) {
	q.events <- func() { q.did(a) }
}

// TestActionsAreKeptInTheOrderTheyHappened checks that a press outside
// the page, still being read when the page tells of a press that came
// after it, is kept first: reading what is under the pointer takes a
// moment, and the page's word can arrive before it is done. The press
// outside has the page give what it still holds, which must not wait for
// the page's press held behind it.
func TestActionsAreKeptInTheOrderTheyHappened(t *testing.T) {
	f := newFake()
	q := newQueuedPages(t)
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	reading := make(chan struct{})
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			close(reading)
			time.Sleep(300 * time.Millisecond) // a slow read of the toolbar
			return Window{}, nil
		}
		return browser, pageChain("Bank Accounts", &Element{Role: "button", Name: "Search", Press: true})
	}
	c := serveFakeWith(t, f, Options{Pages: q})
	c.tool("start_recording", map[string]any{})
	pressed := time.Now()
	done := make(chan struct{})
	go func() {
		f.person(Input{X: 130, Y: 65, Button: "left", At: pressed}) // Save, in the Notes window
		close(done)
	}()
	<-reading
	q.tell(PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("Bank Accounts", &Element{Role: "button", Name: "Search", Press: true}),
		Button: "left", At: pressed.Add(50 * time.Millisecond)})
	<-done
	took := time.Since(pressed)
	c.tool("stop_recording", map[string]any{})
	if got, want := capturedKinds(c.captured(0)), []string{"click Save", "click Search"}; !slices.Equal(got, want) {
		t.Errorf("captured %q, want %q", got, want)
	}
	if took > 2*time.Second {
		t.Errorf("the press outside the page took %s to capture: its flush waited for the page's press", took)
	}
}

// TestAFieldLeftForAnotherAppIsKeptBeforeThePressThatLeftIt checks that
// a page's field the person leaves by pressing in another app, which the
// page tells only as it loses the focus, a moment after that press, is
// kept before the press, and that the press does not wait for it.
func TestAFieldLeftForAnotherAppIsKeptBeforeThePressThatLeftIt(t *testing.T) {
	f := newFake()
	q := newQueuedPages(t)
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	name := &Element{Role: "textbox", Name: "Account Name", Settable: true}
	left := false
	f.at = func(x, y int) (Window, []*Element) {
		if x >= 1000 {
			return browser, pageChain("Bank Accounts", name)
		}
		if !left {
			left = true // the browser's window loses the focus: the page tells the field
			q.tell(PageAction{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Bank Accounts", name), Value: "Payroll", At: time.Now()})
		}
		return Window{}, nil
	}
	c := serveFakeWith(t, f, Options{Pages: q})
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 1100, Y: 600, Button: "left"}) // into the page's field
	pressed := time.Now()
	f.person(Input{X: 130, Y: 65, Button: "left", At: pressed}) // Save, in the Notes window
	took := time.Since(pressed)
	c.tool("stop_recording", map[string]any{})
	if got, want := capturedKinds(c.captured(0)), []string{"set Account Name", "click Save"}; !slices.Equal(got, want) {
		t.Errorf("captured %q, want %q", got, want)
	}
	if took > time.Second {
		t.Errorf("the press took %s to capture: it waited for the page's field", took)
	}
}

// TestAPressCapturedByBothIsKeptOnce checks that a press in a page the
// driver could not tell was captured, as when the extension is slow to
// answer at a browser's start, is kept once though the extension tells it
// too, whichever of the two comes first; a second press soon after, told
// by one of them alone, is a step of its own.
func TestAPressCapturedByBothIsKeptOnce(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	slow := Window{ID: 13, PID: 200, App: "browser", Title: "Manage Bank Accounts"} // Capturing says no for it
	create := &Element{Role: "button", Name: "Create", Press: true}
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			return Window{}, nil
		}
		return slow, pageChain("Manage Bank Accounts", create)
	}
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	now := time.Now()
	f.person(Input{X: 1100, Y: 600, Button: "left", At: now})
	p.did(PageAction{Window: slow, Kind: protocol.CapturedClick, Chain: pageChain("Manage Bank Accounts", create), Button: "left", At: now})
	// A second press 600 ms on, which the page alone tells: a step too.
	p.did(PageAction{Window: slow, Kind: protocol.CapturedClick, Chain: pageChain("Manage Bank Accounts", create), Button: "left", At: now.Add(600 * time.Millisecond)})
	p.did(PageAction{Window: slow, Kind: protocol.CapturedClick, Chain: pageChain("Manage Bank Accounts", create), Button: "left", At: now.Add(3 * time.Second)})
	f.person(Input{X: 1100, Y: 600, Button: "left", At: now.Add(3 * time.Second)})
	c.tool("stop_recording", map[string]any{})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Create", "click Create", "click Create"}) {
		t.Errorf("captured %v, want each press once", got)
	}
}

// browserTabs is the pretend Browser window's two tabs, the second in
// front.
func browserTabs() []Tab {
	return []Tab{
		{ID: 1, Title: "Inbox", Address: "https://mail.example.com/inbox"},
		{ID: 2, Title: "Bank Accounts", Address: "https://bank.example.com/manage", Active: true},
	}
}

// TestABrowserWindowListsItsTabs checks that find_windows gives, for a
// browser window the extension answers for, each of its tabs with its id,
// title and address, and which is in front, so a step can find its page
// in a tab that is not; a window of no browser lists none.
func TestABrowserWindowListsItsTabs(t *testing.T) {
	p := &pretendPages{tabs: browserTabs()}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	r := c.tool("find_windows", map[string]any{})
	if !strings.Contains(r.text(), "\n  tab 1 \"Inbox\" https://mail.example.com/inbox\n  tab 2 \"Bank Accounts\" https://bank.example.com/manage (active)") {
		t.Errorf("find_windows answered\n%s", r.text())
	}
	var got struct {
		Windows []struct {
			ID   int64 `json:"window_id"`
			Tabs []Tab `json:"tabs"`
		} `json:"windows"`
	}
	b, _ := json.Marshal(r.Structured)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 2 || got.Windows[0].Tabs != nil || !slices.Equal(got.Windows[1].Tabs, browserTabs()) {
		t.Errorf("structured windows %+v", got.Windows)
	}
}

// TestShowTabBringsATabToTheFront checks that show_tab brings a browser
// window's tab to the front and answers the window as it now is, titled
// by that tab; a tab the window does not have, or a window no extension
// answers for, is refused with nothing done.
func TestShowTabBringsATabToTheFront(t *testing.T) {
	f := newFake()
	p := &pretendPages{tabs: browserTabs()}
	p.shows = func(id int64) {
		f.mu.Lock()
		defer f.mu.Unlock()
		i := slices.IndexFunc(f.windows, func(w Window) bool { return w.ID == 12 })
		f.windows[i].Title = "Inbox - Browser"
	}
	c := serveFakeWith(t, f, Options{Pages: p})
	r := c.tool("show_tab", map[string]any{"window_id": 12, "tab_id": 1})
	if r.IsError || !strings.Contains(r.text(), `"Inbox - Browser"`) || !slices.Contains(p.done, "show 1") {
		t.Fatalf("show_tab answered %q, did %v", r.text(), p.done)
	}
	if w, _ := r.Structured["window"].(map[string]any); w["title"] != "Inbox - Browser" {
		t.Errorf("show_tab gave the window %v", r.Structured["window"])
	}
	if r := c.tool("show_tab", map[string]any{"window_id": 12, "tab_id": 9}); !r.IsError || !strings.Contains(r.text(), `tab 2 "Bank Accounts"`) {
		t.Errorf("a tab the window does not have answered %q", r.text())
	}
	if r := c.tool("show_tab", map[string]any{"window_id": 11, "tab_id": 1}); !r.IsError {
		t.Errorf("a window no extension answers for answered %q", r.text())
	}
	if got := len(p.done); got != 1 {
		t.Errorf("did %v, want the one tab shown", p.done)
	}
}

// browserBar is the Browser window with its own address bar, outside any
// page, holding bar, and a page whose element ad is under the pointer.
func browserBar(f *fake, bar, ad *Element) {
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "New tab"}
	f.bounds["bar"] = Rect{X: 1010, Y: 520, W: 300, H: 20}
	f.bounds["ad"] = Rect{X: 1100, Y: 700, W: 200, H: 100}
	f.at = func(x, y int) (Window, []*Element) {
		if y < 600 {
			return browser, []*Element{{Role: "window", Name: "New tab"}, {Role: "toolbar", Name: "App bar"}, bar}
		}
		return browser, pageChain("New tab", ad)
	}
}

// TestAnAddressTypedInTheBarIsANavigation checks that, with no browser
// extension, an address typed into the browser's own bar and Enter are
// captured as a navigation to the bar's text, not a set of the bar nor a
// press on the page.
func TestAnAddressTypedInTheBarIsANavigation(t *testing.T) {
	f := newFake()
	bar := &Element{Role: "textbox", Name: "Address and search bar", Settable: true, Ref: "bar"}
	browserBar(f, bar, &Element{Role: "image", Name: "Diversify Smart", Ref: "ad"})
	f.focused = "bar"
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	for _, key := range []string{"c", "h", "a"} {
		f.person(Input{Key: key})
	}
	f.mu.Lock()
	bar.Value = "chatgpt.com"
	f.mu.Unlock()
	f.person(Input{Key: "enter"})
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedNavigate || got[0].Value != "https://chatgpt.com/" || got[0].Target.App != "browser" || got[0].Target.Name != "" {
		t.Errorf("captured %+v, want a navigation to chatgpt.com", got)
	}
}

// TestAKeyInTheBrowserIsNeverPinnedToAPageItCannotSee checks that, with
// the browser extension connected, Enter typed where the driver reads the
// focus on a page the extension does not capture, as an ad on a new tab
// page while the person types in the bar, is no step: the extension tells
// the navigation it makes.
func TestAKeyInTheBrowserIsNeverPinnedToAPageItCannotSee(t *testing.T) {
	f := newFake()
	p := &pretendPages{uncaptured: true}
	browserBar(f, &Element{Role: "textbox", Name: "Address and search bar", Settable: true, Ref: "bar"}, &Element{Role: "image", Name: "Diversify Smart", Ref: "ad"})
	f.focused = "ad"
	c := serveFakeWith(t, f, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	for _, key := range []string{"c", "h", "a", "enter"} {
		f.person(Input{Key: key})
	}
	if got := c.captured(0); len(got) != 0 {
		t.Errorf("captured %+v, want nothing pinned to the page", got)
	}
}

// TestWhatIsDoneToTheBrowserItselfIsCaptured checks that what the browser
// extension tells of the browser itself, with no element of a page, is
// captured: a page opened from its bar as a navigation to the address, a
// new tab on its window, and a tab brought to the front by the tab's title
// and address.
func TestWhatIsDoneToTheBrowserItselfIsCaptured(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "ChatGPT - Browser"}
	page := func(title, address string) []*Element {
		return []*Element{{Role: "window", Name: browser.Title}, {Role: "document", Name: title, Value: address}}
	}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedNewTab, Chain: page("New tab", "")})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedNavigate, Chain: page("ChatGPT", "https://chatgpt.com/"), Value: "https://chatgpt.com/"})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedSwitchTab, Chain: page("Bank Accounts", "https://bank.example.com/manage"), Value: "https://bank.example.com/manage"})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	var lines []string
	for _, a := range got {
		lines = append(lines, strings.Join(strings.Fields(a.Kind+" "+a.Target.Window+" "+a.Target.App+" "+a.Target.Role+" "+a.Value), " "))
	}
	want := []string{"new_tab ChatGPT browser", "navigate ChatGPT browser https://chatgpt.com/", "switch_tab Bank Accounts browser https://bank.example.com/manage"}
	if !slices.Equal(lines, want) {
		t.Errorf("captured %q, want %q", lines, want)
	}
}

// TestAPagesKeyIsAStepOnlyWithTheFocus checks that a key a page tells is a
// press on its element only when the page had the keyboard focus; one
// done while the browser's own part had it is no step of the page's.
func TestAPagesKeyIsAStepOnlyWithTheFocus(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	ad := &Element{Role: "image", Name: "Diversify Smart"}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedPress, Chain: pageChain("New tab", ad), Value: "enter"})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedPress, Chain: pageChain("Bank Accounts", &Element{Role: "button", Name: "Search"}), Value: "enter", PageFocused: true})
	c.tool("stop_recording", map[string]any{})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"press Search"}) {
		t.Errorf("captured %v, want only the key the page had the focus for", got)
	}
}

// TestAKeyOnThePageItselfIsAPressInItsWindow checks that a key a page
// tells with no element of it focused, as Ctrl+K that opens a docs site's
// search, is a press in the browser's window, not on the page's element:
// the page's whole text names nothing a run could find.
func TestAKeyOnThePageItselfIsAPressInItsWindow(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "React - Browser"}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedPress, Chain: pageChain("React"), Value: "ctrl+k", PageFocused: true})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 1 {
		t.Fatalf("captured %+v, want one press", got)
	}
	if want := (protocol.Target{Window: "React", App: "browser"}); got[0].Kind != protocol.CapturedPress || got[0].Value != "ctrl+k" || !reflect.DeepEqual(got[0].Target, want) {
		t.Errorf("captured %s %+v = %q, want a press of ctrl+k in %+v", got[0].Kind, got[0].Target, got[0].Value, want)
	}
}

// inEdge has the Browser window read at a point be Edge's, whose
// extension says it is "edge".
func inEdge(f *fake) {
	at := f.at
	f.at = func(x, y int) (Window, []*Element) {
		w, chain := at(x, y)
		w.App = "msedge"
		return w, chain
	}
}

// barNavigation types bar's value into the bar of a browser window and
// presses Enter, and gives what the recording captured.
func barNavigation(t *testing.T, value string, o Options, edge bool) []protocol.Captured {
	t.Helper()
	f := newFake()
	bar := &Element{Role: "textbox", Name: "Address and search bar", Settable: true, Ref: "bar"}
	browserBar(f, bar, &Element{Role: "image", Name: "Diversify Smart", Ref: "ad"})
	if edge {
		inEdge(f)
	}
	f.focused = "bar"
	c := serveFakeWith(t, f, o)
	c.tool("start_recording", map[string]any{})
	f.person(Input{Key: "a"})
	f.mu.Lock()
	bar.Value = value
	f.mu.Unlock()
	f.person(Input{Key: "enter"})
	return c.captured(0)
}

// TestABarNavigationIsTheExtensionsInABrowserItIsIn checks that, in a
// browser whose extension is connected, Enter in the bar is no step of
// the driver's though the extension cannot name the window's tab, as a
// new tab page's: the extension tells the navigation, and two would open
// two windows on a run.
func TestABarNavigationIsTheExtensionsInABrowserItIsIn(t *testing.T) {
	if got := barNavigation(t, "chatgpt.com", Options{Pages: &pretendPages{untitled: true}}, true); len(got) != 0 {
		t.Errorf("captured %+v, want nothing: the extension tells it", got)
	}
}

// TestABarNavigationIsAnAddressOnly checks that the navigation the bar's
// text makes is an address cut to its scheme, host and path, as the
// extension cuts one, and that words searched for are no navigation.
func TestABarNavigationIsAnAddressOnly(t *testing.T) {
	for text, want := range map[string]string{
		"https://bank.example.com/manage?session=9#top": "https://bank.example.com/manage",
		"bank.example.com/manage":                       "https://bank.example.com/manage",
		"bank pricing":                                  "",
	} {
		got := barNavigation(t, text, Options{}, false)
		switch {
		case want == "" && len(got) != 0:
			t.Errorf("%q was captured as %+v, want nothing", text, got)
		case want != "" && (len(got) != 1 || got[0].Value != want):
			t.Errorf("%q was captured as %+v, want a navigation to %s", text, got, want)
		}
	}
}

// TestAPressOnTheBrowsersOwnPartsIsNoStepWithItsExtension checks that a
// press on the browser's own parts outside its page, as its New Tab
// button, is no step where the browser's extension is connected, as what
// it tells of the new tab replaces it; with no extension it is a click.
func TestAPressOnTheBrowsersOwnPartsIsNoStepWithItsExtension(t *testing.T) {
	for _, o := range []Options{{Pages: &pretendPages{untitled: true}}, {}} {
		f := newFake()
		f.at = func(x, y int) (Window, []*Element) {
			if x < 1000 {
				return Window{}, nil
			}
			return Window{ID: 12, PID: 200, App: "msedge", Title: "demosite - Edge"},
				[]*Element{{Role: "window", Name: "demosite - Edge"}, {Role: "tablist", Name: "Tabs"}, {Role: "button", Name: "New Tab", Press: true}}
		}
		c := serveFakeWith(t, f, o)
		c.tool("start_recording", map[string]any{})
		f.person(Input{X: 1100, Y: 510, Button: "left"})
		got := capturedKinds(c.captured(0))
		if o.Pages != nil && len(got) != 0 || o.Pages == nil && !slices.Equal(got, []string{"click New Tab"}) {
			t.Errorf("with extension %v, captured %v", o.Pages != nil, got)
		}
	}
}

// TestTheBrowsersBarGivesNoCopyNorMark checks that the browser's own
// address bar never gives a step but its Enter's navigation: a copy in
// the bar pressed into, or with the keyboard focus there, and a mark
// made over it, are none.
func TestTheBrowsersBarGivesNoCopyNorMark(t *testing.T) {
	f := newFake()
	bar := &Element{Role: "textbox", Name: "Address and search bar", Value: "https://demoqa.com/automation-practice-form", Settable: true, Ref: "bar"}
	browserBar(f, bar, &Element{Role: "image", Name: "Diversify Smart", Ref: "ad"})
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 1100, Y: 525, Button: "left"}) // into the bar
	f.person(Input{Key: "c", Mods: commandMods()})
	f.person(Input{Key: "tab"})
	f.mu.Lock()
	f.focused = "bar"
	f.mu.Unlock()
	f.person(Input{Key: "c", Mods: commandMods()})
	f.person(Input{Key: "c", Mods: []string{"ctrl", "alt", "shift"}, X: 1100, Y: 525})
	if got := c.captured(0); len(got) != 0 {
		t.Errorf("captured %+v, want no step from the bar", got)
	}
}

// TestAnOpeningPressToldByBothIsOneStep checks that a press on a date
// field that opens its calendar, told by the driver at once and by the
// page's extension only once the calendar shows, is one click, whichever
// tells it first: the two are matched by when the person pressed, though
// the page's word comes later than a second after it.
func TestAnOpeningPressToldByBothIsOneStep(t *testing.T) {
	for _, pageFirst := range []bool{false, true} {
		f := newFake()
		p := &pretendPages{uncaptured: true} // the driver cannot tell yet that the page is captured
		browser := Window{ID: 12, PID: 200, App: "browser", Title: "demosite - Browser"}
		date := &Element{Role: "textbox", ID: "dateOfBirthInput", Class: "react-datepicker-ignore-onclickoutside", Value: "22 Nov 2026",
			States: []string{"editable"}, Settable: true}
		f.at = func(x, y int) (Window, []*Element) {
			if x < 1000 {
				return Window{}, nil
			}
			return browser, pageChain("demosite", date)
		}
		c := serveFakeWith(t, f, Options{Pages: p})
		c.tool("start_recording", map[string]any{})
		pressed := time.Now()
		told := PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("demosite", &Element{Role: "textbox", ID: "dateOfBirthInput"}),
			Button: "left", At: pressed}
		if pageFirst {
			p.did(told)
		}
		f.person(Input{X: 1100, Y: 600, Button: "left", At: pressed})
		if !pageFirst {
			time.Sleep(1200 * time.Millisecond) // the page tells it once its calendar shows
			p.did(told)
		}
		c.tool("stop_recording", map[string]any{})
		var clicks int
		for _, a := range c.captured(0) {
			if a.Kind == protocol.CapturedClick {
				clicks++
			}
		}
		if clicks != 1 {
			t.Errorf("page first %v: %d clicks captured, want 1", pageFirst, clicks)
		}
	}
}

// TestAPagesEvidenceAndOtherWaysAreKept checks that what a page's
// extension tells with an action, the screen around it and what it
// changed, and its element's label, placeholder, own words and
// neighbours, reach the captured action as they were told.
func TestAPagesEvidenceAndOtherWaysAreKept(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	field := &Element{Role: "textbox", Label: "First Name", Placeholder: "Your first name"}
	button := &Element{Role: "button", Name: "Submit", Press: true}
	set := &protocol.Evidence{Around: "form \"Student\"\n  textbox \"First Name\"", Changes: []string{`~ textbox "First Name": "" → "Asha"`}}
	click := &protocol.Evidence{Around: "form \"Student\"", Changes: []string{`+ dialog "Thanks"`}}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Bank Accounts", field), Value: "Asha", Evidence: set,
		Near: []string{"Last Name", "Email"}})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("Bank Accounts", button), Button: "left", Evidence: click,
		Text: "Submit the form"})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedNavigate, Chain: pageChain("Bank Accounts"), Value: "https://bank.example.com/manage",
		Evidence: &protocol.Evidence{Changes: []string{"+ page https://bank.example.com/manage"}}})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 3 {
		t.Fatalf("captured %+v", got)
	}
	if tg := got[0].Target; tg.Label != "First Name" || tg.Placeholder != "Your first name" || !slices.Equal(tg.Near, []string{"Last Name", "Email"}) ||
		!reflect.DeepEqual(got[0].Evidence, set) {
		t.Errorf("the set was captured as %+v with %+v", tg, got[0].Evidence)
	}
	if got[1].Target.Text != "Submit the form" || !reflect.DeepEqual(got[1].Evidence, click) {
		t.Errorf("the click was captured as %+v with %+v", got[1].Target, got[1].Evidence)
	}
	if got[2].Evidence == nil || !slices.Equal(got[2].Evidence.Changes, []string{"+ page https://bank.example.com/manage"}) {
		t.Errorf("the navigation was captured with %+v", got[2].Evidence)
	}
}

// TestAPressOnALabelKeepsWhatWasPressed checks that a press the page
// told as acting on a box, though the person pressed the box's label,
// names the box, and keeps the label, in its own containers, as the
// element the person pressed (Via); and that a press on the element
// itself keeps none.
func TestAPressOnALabelKeepsWhatWasPressed(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	hobbies := &Element{Role: "group", Name: "Hobbies"}
	box := &Element{Role: "checkbox", Name: "Sports", ID: "hobbies-checkbox-1"}
	label := &Element{Role: "text", Name: "Sports", ID: "sports-label", Press: true}
	save := &Element{Role: "button", Name: "Save", Press: true}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("Student", hobbies, box), Button: "left",
		Via: pageChain("Student", hobbies, label)})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("Student", save), Button: "left"})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 2 {
		t.Fatalf("captured %+v", got)
	}
	want := &protocol.Target{Window: "Browser", App: "browser", In: []protocol.Container{{Role: "group", Name: "Hobbies"}}, Role: "text", Name: "Sports", ID: "sports-label"}
	if tg := got[0].Target; tg.Role != "checkbox" || tg.Name != "Sports" || !reflect.DeepEqual(tg.Via, want) {
		t.Errorf("the press on the label was captured as %+v, via %+v", tg, tg.Via)
	}
	if got[1].Target.Via != nil {
		t.Errorf("a press on the element itself kept %+v as pressed", got[1].Target.Via)
	}
}

// TestAPagesHoverPositionAndTypingAreKept checks that a hover the page
// told reaches the recording as a hover on its element, that an element's
// place among look-alikes reaches its target, and that a set the page
// took key by key says so.
func TestAPagesHoverPositionAndTypingAreKept(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	card := &Element{Role: "group", Name: "Asha"}
	del := &Element{Role: "button", Name: "Delete", Press: true}
	code := &Element{Role: "textbox", Name: "Code", Settable: true}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedHover, Chain: pageChain("Team", card)})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedClick, Chain: pageChain("Team", del), Button: "left", Nth: 2})
	p.did(PageAction{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Team", code), Value: "abc", Typed: true})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 3 {
		t.Fatalf("captured %+v", got)
	}
	if got[0].Kind != protocol.CapturedHover || got[0].Target.Name != "Asha" {
		t.Errorf("the hover was captured as %+v", got[0])
	}
	if got[1].Target.Nth != 2 {
		t.Errorf("the second Delete was captured as %+v", got[1].Target)
	}
	if !got[2].Typed || got[2].Value != "abc" {
		t.Errorf("the typed set was captured as %+v", got[2])
	}
}

// TestAnElementInAPagesFrameNamesItsFrame checks that an element of a
// frame of the page's own site, which the page reads into, is captured in
// that frame, named as a container, as an element in a dialog is.
func TestAnElementInAPagesFrameNamesItsFrame(t *testing.T) {
	p := &pretendPages{}
	c := serveFakeWith(t, newFake(), Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	frame := &Element{Role: "frame", Name: "Note editor"}
	note := &Element{Role: "textbox", Name: "Note", Settable: true}
	p.did(PageAction{Window: browser, Kind: protocol.CapturedSet, Chain: pageChain("Notes", frame, note), Value: "Buy milk"})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 1 || !slices.Equal(got[0].Target.In, []protocol.Container{{Role: "frame", Name: "Note editor"}}) {
		t.Errorf("captured %+v", got)
	}
}

// TestAClickByThePageIsThePagesOwnPress checks that click_element with by
// "page" has the page press its element itself, never the pointer, as a
// hidden box under a styled label takes a press only that way; that an
// element no extension answers for is refused with nothing done; and that
// "by" takes no other value.
func TestAClickByThePageIsThePagesOwnPress(t *testing.T) {
	p := &pretendPages{}
	f := newFake()
	c := serveFakeWith(t, f, Options{Pages: p})
	read := c.tool("read_window", map[string]any{"window_id": 12})
	snap := read.Structured["snapshot"].(string)
	r := c.tool("click_element", map[string]any{"element_token": snap + ":2", "by": "page"})
	if r.IsError || r.Structured["route"] != "page" || !strings.Contains(r.text(), "by the page") {
		t.Fatalf("click_element by the page: %s %v", r.text(), r.Structured)
	}
	if slices.ContainsFunc(f.done(), func(a string) bool { return strings.HasPrefix(a, "click ") }) {
		t.Errorf("the backend did %v, want no pointer click", f.done())
	}
	p.mu.Lock()
	pressed := slices.Contains(p.done, "press search")
	p.mu.Unlock()
	if !pressed {
		t.Errorf("the page was asked %q, want its press of Search", p.done)
	}

	notes := c.tool("read_window", map[string]any{"pid": 100})
	token := notes.Structured["snapshot"].(string) + ":1"
	if r := c.tool("click_element", map[string]any{"element_token": token, "by": "page"}); !r.IsError || !strings.Contains(r.text(), "no browser extension") {
		t.Errorf("an element of no page answered %q", r.text())
	}
	if r := c.tool("click_element", map[string]any{"element_token": snap + ":2", "by": "pointer"}); !r.IsError || !strings.Contains(r.text(), `by "pointer"`) {
		t.Errorf("by pointer answered %q", r.text())
	}
	if got := f.done(); slices.ContainsFunc(got, func(a string) bool { return strings.HasPrefix(a, "click ") || strings.HasPrefix(a, "press ") }) {
		t.Errorf("the backend did %v, want nothing", got)
	}
}

// pageDialog has window 12 show a dialog its page opened, as alert,
// confirm and prompt are drawn by the browser itself outside the page:
// its field at y 550 and its OK button below it; the page elsewhere.
func pageDialog(f *fake, field *Element) {
	browser := Window{ID: 12, PID: 200, App: "msedge", Title: "demosite - Edge"}
	f.bounds["prompt"] = Rect{X: 1100, Y: 540, W: 200, H: 20}
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			return Window{}, nil
		}
		dialog := []*Element{{Role: "window", Name: browser.Title}, {Role: "dialog", Name: "demoqa.com says"}}
		switch {
		case y < 560:
			return browser, append(dialog, field)
		case y < 600:
			return browser, append(dialog, &Element{Role: "button", Name: "OK", Press: true})
		}
		return browser, pageChain("demosite", &Element{Role: "button", Name: "Click me", Press: true})
	}
}

// TestADialogThePageOpenedIsRecorded checks that a dialog a page opens
// with alert, confirm or prompt, which the browser draws outside the
// page where its extension cannot see it, is recorded through
// accessibility, with or without the extension: the text typed into its
// field as a set, and the press of its button as a click on the dialog,
// unlike a press on the browser's own parts.
func TestADialogThePageOpenedIsRecorded(t *testing.T) {
	for _, o := range []Options{{Pages: &pretendPages{untitled: true}}, {}} {
		f := newFake()
		field := &Element{Role: "textbox", Name: "Your name", Settable: true, States: []string{"editable"}, Ref: "prompt"}
		pageDialog(f, field)
		f.focused = "prompt"
		c := serveFakeWith(t, f, o)
		c.tool("start_recording", map[string]any{})
		f.person(Input{X: 1150, Y: 545, Button: "left"})
		f.person(Input{Key: "a"})
		f.mu.Lock()
		field.Value = "Asha"
		f.mu.Unlock()
		f.person(Input{X: 1150, Y: 580, Button: "left"})
		c.tool("stop_recording", map[string]any{})
		got := c.captured(0)
		if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Your name", "click OK"}) || got[0].Value != "Asha" ||
			len(got[1].Target.In) != 1 || got[1].Target.In[0].Name != "demoqa.com says" {
			t.Errorf("with extension %v: captured %+v", o.Pages != nil, got)
		}
	}
}

// TestAClickThatMissesIsTriedAgainThenByThePage checks that a click on a
// page's element says whether the page saw it on that element; one that
// missed, as on a button half covered or scrolled in its box, is tried
// once more at another visible point of it, then by the page's own press;
// that a click none of these reaches is an error, never "clicked"; and
// that where the page cannot tell, or outside a page, reached is left out.
func TestAClickThatMissesIsTriedAgainThenByThePage(t *testing.T) {
	for _, c := range []struct {
		name    string
		p       *pretendPages
		clicks  int
		pressed bool
		route   string
		failed  bool
	}{
		{"reached at once", &pretendPages{}, 1, false, "pointer", false},
		{"reached at another point", &pretendPages{reach: []bool{false, true}}, 2, false, "pointer", false},
		{"reached by the page", &pretendPages{reach: []bool{false, false}}, 2, true, "page", false},
		{"reached by none", &pretendPages{reach: []bool{false, false}, pressFails: true}, 2, false, "", true},
	} {
		f := newFake()
		cl := serveFakeWith(t, f, Options{Pages: c.p})
		snap := cl.tool("read_window", map[string]any{"window_id": 12}).Structured["snapshot"].(string)
		r := cl.tool("click_element", map[string]any{"element_token": snap + ":2"})
		var clicks []string
		for _, a := range f.done() {
			if strings.HasPrefix(a, "click ") {
				clicks = append(clicks, a)
			}
		}
		c.p.mu.Lock()
		pressed := slices.Contains(c.p.done, "press search")
		c.p.mu.Unlock()
		switch {
		case r.IsError != c.failed:
			t.Errorf("%s: answered %q", c.name, r.text())
		case c.failed && (r.Structured["reached"] != false || !strings.Contains(r.text(), "did not reach")):
			t.Errorf("%s: answered %q %v, want an error saying it did not reach", c.name, r.text(), r.Structured)
		case !c.failed && (r.Structured["reached"] != true || r.Structured["route"] != c.route):
			t.Errorf("%s: answered %q %v", c.name, r.text(), r.Structured)
		case len(clicks) != c.clicks || len(clicks) == 2 && clicks[0] == clicks[1] || pressed != c.pressed:
			t.Errorf("%s: clicks %v, pressed by the page %v", c.name, clicks, pressed)
		}
	}

	f := newFake()
	cl := serveFakeWith(t, f, Options{Pages: &pretendPages{noWatch: true}})
	snap := cl.tool("read_window", map[string]any{"window_id": 12}).Structured["snapshot"].(string)
	if r := cl.tool("click_element", map[string]any{"element_token": snap + ":2"}); r.IsError || r.Structured["reached"] != nil {
		t.Errorf("a page that cannot watch: answered %q %v", r.text(), r.Structured)
	}
	cl.read()
	if r := cl.tool("click_element", map[string]any{"element_token": "s2:1", "button": "right"}); r.IsError || r.Structured["reached"] != nil {
		t.Errorf("outside a page: answered %q %v", r.text(), r.Structured)
	}
}

// TestAClickThatLeadsToAnotherPageIsDone checks that a click whose page
// moves on at once, as a button that opens another page, is done though
// the page could not see the press land: its element gone right after
// the click means the click acted, so it is not pressed again, by the
// pointer or by the page, which on a slow page would press it twice.
// The answer says so, and leaves reached out, as the page could not tell.
func TestAClickThatLeadsToAnotherPageIsDone(t *testing.T) {
	for _, c := range []struct {
		name   string
		p      *pretendPages
		clicks int
	}{
		{"at its middle", &pretendPages{reach: []bool{false}, leavesAt: 1}, 1},
		{"at another point", &pretendPages{reach: []bool{false, false}, leavesAt: 2}, 2},
	} {
		f := newFake()
		cl := serveFakeWith(t, f, Options{Pages: c.p})
		snap := cl.tool("read_window", map[string]any{"window_id": 12}).Structured["snapshot"].(string)
		r := cl.tool("click_element", map[string]any{"element_token": snap + ":2"})
		clicks := 0
		for _, a := range f.done() {
			if strings.HasPrefix(a, "click ") {
				clicks++
			}
		}
		c.p.mu.Lock()
		pressed := slices.Contains(c.p.done, "press search")
		c.p.mu.Unlock()
		if r.IsError || r.Structured["reached"] != nil || !strings.Contains(r.text(), "moved on") {
			t.Errorf("%s: answered %q %v, want done, saying the page moved on", c.name, r.text(), r.Structured)
		}
		if clicks != c.clicks || pressed {
			t.Errorf("%s: %d clicks, pressed by the page %v; want %d clicks and no press", c.name, clicks, pressed, c.clicks)
		}
	}
}

// Load loads addresses into the Browser window, unless off: the first in
// its tab in front.
func (p *pretendPages) Load(_ context.Context, w Window, urls []string) error {
	p.mu.Lock()
	off := p.off
	p.mu.Unlock()
	if off || w.ID != 12 {
		return errors.New("no browser extension answers for the window")
	}
	return p.keep("load " + strings.Join(urls, " "))
}

// TestOpeningPagesInABrowsersWindowLoadsThemThere checks that open_app
// given a browser's window, one its extension answers for, loads the
// pages into its tab in front and answers that window, starting nothing;
// without the extension, the browser is started as ever.
func TestOpeningPagesInABrowsersWindowLoadsThemThere(t *testing.T) {
	p := &pretendPages{tabs: []Tab{{ID: 1, Title: "Inbox", Active: true}}}
	f := newFake()
	c := serveFakeWith(t, f, Options{Pages: p})
	r := c.tool("open_app", map[string]any{"name": "Browser", "urls": []string{"https://bank.example.com/"}, "window_id": 12})
	if r.IsError || r.Structured["window_id"] != float64(12) || !strings.Contains(r.text(), "window 12") {
		t.Errorf("open_app answered %q, %v", r.text(), r.Structured)
	}
	if !slices.Contains(p.done, "load https://bank.example.com/") || slices.ContainsFunc(f.done(), func(a string) bool { return strings.HasPrefix(a, "launch") }) {
		t.Errorf("the page did %v and the backend %v, want the page loaded and nothing started", p.done, f.done())
	}

	off := &pretendPages{off: true}
	f = newFake()
	c = serveFakeWith(t, f, Options{Pages: off})
	c.tool("open_app", map[string]any{"name": "Browser", "urls": []string{"https://bank.example.com/"}, "window_id": 12})
	if !slices.Contains(f.done(), "launch Browser") {
		t.Errorf("without the extension the backend did %v, want the browser started", f.done())
	}
}
