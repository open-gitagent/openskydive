// Tests for the tools that act: clicking, scrolling, typing, keys and filling
// a field, and that calls run one at a time.

package desktop

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// read reads the Notes window once, so its tokens s1:1 to s1:3 work.
func (c *client) read() {
	c.t.Helper()
	if r := c.tool("read_window", map[string]any{"pid": 100}); r.IsError {
		c.t.Fatalf("read_window: %s", r.text())
	}
}

// TestClickUsesTheElementsOwnAction checks that a plain click on a control
// runs its accessibility action rather than moving the pointer. That works
// even when the window is behind another one, and needs no screen position.
func TestClickUsesTheElementsOwnAction(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("click_element", map[string]any{"element_token": "s1:3"})
	if r.IsError || r.text() != `clicked s1:3 (checkbox "Bold") by accessibility` || r.Structured["route"] != "accessibility" {
		t.Errorf("click on Bold answered %q %v", r.text(), r.Structured)
	}
	if got := f.done(); !slices.Equal(got, []string{"press bold"}) {
		t.Errorf("the backend did %v, want only a press of bold", got)
	}
}

// TestClickFallsBackToThePointer checks that an element with no action of
// its own, like a text field, is clicked with the pointer at its middle.
func TestClickFallsBackToThePointer(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("click_element", map[string]any{"element_token": "s1:2"})
	if r.IsError || r.Structured["route"] != "pointer" {
		t.Errorf("click on Title answered %q %v", r.text(), r.Structured)
	}
	if got := f.done(); !slices.Equal(got, []string{"click 220,110 left 1"}) {
		t.Errorf("the backend did %v, want a pointer click at the field's middle", got)
	}
}

// TestAPointerClickWaitsForItsElementToHoldStill checks that a pointer
// click on an element still moving, as a button a page animates across
// it, lands where the element comes to rest, read twice in the same place,
// not where it passed when first read.
func TestAPointerClickWaitsForItsElementToHoldStill(t *testing.T) {
	f := newFake()
	f.moving = map[any][]Rect{"title": {{X: 20, Y: 300, W: 200, H: 20}, {X: 60, Y: 260, W: 200, H: 20}, {X: 100, Y: 140, W: 200, H: 20}}}
	c := serveFake(t, f)
	c.read()
	if r := c.tool("click_element", map[string]any{"element_token": "s1:2"}); r.IsError {
		t.Fatalf("click on Title answered %q", r.text())
	}
	if got := f.done(); !slices.Equal(got, []string{"click 220,110 left 1"}) {
		t.Errorf("the backend did %v, want a pointer click where the field rests", got)
	}
}

// TestAPointerClickBringsItsWindowToTheFront checks that before a pointer
// click the driver brings the window to the front, so the click lands on
// it; and refuses when another app's window still covers the point, like a
// notification that always stays on top.
func TestAPointerClickBringsItsWindowToTheFront(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	r := c.tool("click_element", map[string]any{"window_id": 12, "x": 10, "y": 20})
	if r.IsError || !slices.Equal(f.done(), []string{"activate 12", "click 1010,520 left 1"}) {
		t.Errorf("a click in the Browser window answered %q; the backend did %v", r.text(), f.done())
	}

	f.windows = append([]Window{{ID: 13, PID: 300, App: "toast", Title: "New mail", Bounds: Rect{X: 1000, Y: 500, W: 300, H: 100}}}, f.windows...)
	f.topmost[13] = true
	covered := c.tool("click_element", map[string]any{"window_id": 12, "x": 10, "y": 20})
	if !covered.IsError || !strings.Contains(covered.text(), `covered by window 13 "New mail" (toast)`) {
		t.Errorf("a click under a notification answered %q", covered.text())
	}
}

// TestAPointReadOffTheScreenIsAScreenPointInItsWindow checks a point
// given with _points "screen", as Comm Head marks the actions of a chat
// that is shown the whole screen: x and y are a point on the screen even
// when the window is named. The window is brought forward and the click
// lands there; a point outside that window is refused, and a batch passes
// the mark to its steps. A model shown the whole screen named Chrome's
// window with a point read off the screen, and the click landed a
// window's offset away.
func TestAPointReadOffTheScreenIsAScreenPointInItsWindow(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	r := c.tool("click_element", map[string]any{"window_id": 12, "x": 1010, "y": 520, "_points": "screen"})
	if r.IsError || !slices.Equal(f.done(), []string{"activate 12", "click 1010,520 left 1"}) {
		t.Errorf("a click at a screen point in the Browser window answered %q; the backend did %v", r.text(), f.done())
	}
	if r := c.tool("click_element", map[string]any{"window_id": 12, "x": 10, "y": 20, "_points": "screen"}); !r.IsError || !strings.Contains(r.text(), "outside window 12") {
		t.Errorf("a screen point outside the window answered %q", r.text())
	}
	c.tool("run_batch", map[string]any{"delay_ms": 0, "_points": "screen", "steps": []map[string]any{
		{"tool": "click_element", "args": map[string]any{"window_id": 12, "x": 1020, "y": 530}},
	}})
	if got := f.done(); !slices.Contains(got, "click 1020,530 left 1") {
		t.Errorf("a batch's click at a screen point did %v, want a click at 1020,530", got)
	}
}

// TestAClickNeedsATargetItCanUse checks the refusals before anything moves:
// no target, a point off the window, a bad button or count.
func TestAClickNeedsATargetItCanUse(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	for args, want := range map[string]string{
		`{}`:                                  "give element_token, or x and y",
		`{"window_id":12,"x":900,"y":20}`:     "outside window 12",
		`{"x":5000,"y":20}`:                   "outside the screen",
		`{"x":5,"y":5,"button":"fourth"}`:     `button "fourth"`,
		`{"x":5,"y":5,"count":4}`:             "count is 1, 2 or 3",
		`{"x":5,"y":5,"modifiers":["hyper"]}`: `unknown modifier "hyper"`,
	} {
		r := c.tool("click_element", rawJSON(args))
		if !r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("click_element %s answered %q, want an error saying %q", args, r.text(), want)
		}
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("refused clicks still did %v", got)
	}
}

// TestAStaleTokenIsRefused checks that a token is refused, with a reason,
// when it is malformed, when its read is too old, or when its element has
// gone from the window, so nothing acts on a screen that changed. Only an
// element gone says so in the answer's structured part ("gone"), whichever
// action it was for, so a runner can find the element that took its place.
func TestAStaleTokenIsRefused(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	for range maxSnapshots + 1 {
		c.read()
	}
	f.gone["save"] = true
	for token, want := range map[string]string{
		"save":  `element_token "save" is not a token like s4:12`,
		"s1:1":  "snapshot s1 is unknown or too old",
		"s17:9": "snapshot s17 has no element 9",
		"s17:1": "element s17:1 is gone: read the window again",
	} {
		r := c.tool("click_element", map[string]any{"element_token": token})
		if !r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("click on %s answered %q, want an error saying %q", token, r.text(), want)
		}
		if gone := r.Structured["gone"] == true; gone != (token == "s17:1") {
			t.Errorf("click on %s answered gone %v", token, gone)
		}
	}
	for tool, args := range map[string]map[string]any{
		"fill_field":    {"element_token": "s17:1", "value": "x"},
		"send_shortcut": {"element_token": "s17:1", "keys": []string{"ctrl+a"}},
		"type_keys":     {"element_token": "s17:1", "text": "x"},
	} {
		if r := c.tool(tool, args); !r.IsError || r.Structured["gone"] != true {
			t.Errorf("%s on a gone element answered %q, %v; want gone", tool, r.text(), r.Structured)
		}
	}
}

// TestDoubleClickAndScrollUseThePointer checks that a double click and the
// wheel go to the element's middle.
func TestDoubleClickAndScrollUseThePointer(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	c.tool("double_click_element", map[string]any{"element_token": "s1:2"})
	c.tool("scroll_view", map[string]any{"element_token": "s1:2", "direction": "down"})
	want := []string{"click 220,110 left 2", "scroll 220,110 down 3"}
	if got := f.done(); !slices.Equal(got, want) {
		t.Errorf("the backend did %v, want %v", got, want)
	}
	if r := c.tool("scroll_view", map[string]any{"element_token": "s1:2", "direction": "sideways"}); !r.IsError {
		t.Error("a scroll sideways was not refused")
	}
}

// TestKeysGoWhereTheyAreAimed checks typing and keys. Aimed at an element,
// the driver focuses it first; aimed at an app, it brings the app's window
// to the front. A line break in typed text is an Enter. A shortcut can be
// given as a list or as "ctrl+l".
func TestKeysGoWhereTheyAreAimed(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	c.tool("type_keys", map[string]any{"element_token": "s1:2", "text": "first\nsecond"})
	c.tool("send_key", map[string]any{"pid": 200, "key": "Return"})
	c.tool("send_shortcut", map[string]any{"pid": 200, "keys": []string{"ctrl", "l"}})
	c.tool("send_shortcut", map[string]any{"pid": 200, "keys": []string{"Control+Shift+T"}})
	want := []string{
		"focus title", "type first", "key enter", "type second",
		"activate 12", "key enter",
		"key l with ctrl",
		"key t with ctrl+shift",
	}
	if got := f.done(); !slices.Equal(got, want) {
		t.Errorf("the backend did\n%v\nwant\n%v", got, want)
	}
	for args, want := range map[string]string{
		`{"pid":100,"key":"hyperspace"}`: `unknown key "hyperspace"`,
		`{"key":"a"}`:                    "give element_token, pid or window_id",
	} {
		if r := c.tool("send_key", rawJSON(args)); !r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("send_key %s answered %q, want an error saying %q", args, r.text(), want)
		}
	}
}

// TestTypingClicksAFieldItCannotFocus checks that when a field cannot be
// focused through accessibility, the driver clicks it to give it the
// focus, then types.
func TestTypingClicksAFieldItCannotFocus(t *testing.T) {
	f := newFake()
	f.noFocus = true
	c := serveFake(t, f)
	c.read()
	c.tool("type_keys", map[string]any{"element_token": "s1:2", "text": "x"})
	if got := f.done(); !slices.Equal(got, []string{"click 220,110 left 1", "type x"}) {
		t.Errorf("the backend did %v", got)
	}
}

// TestFillFieldSetsAValueWithoutTyping checks that fill_field sets a field's
// value through accessibility, and refuses an element whose value cannot be
// set, pointing to type_keys instead.
func TestFillFieldSetsAValueWithoutTyping(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:2", "value": "final"})
	if r.IsError || !slices.Equal(f.done(), []string{"set title = final"}) {
		t.Errorf("fill_field answered %q; the backend did %v", r.text(), f.done())
	}
	if r := c.tool("fill_field", map[string]any{"element_token": "s1:1", "value": "x"}); !r.IsError || !strings.Contains(r.text(), "use type_keys") {
		t.Errorf("fill_field on a button answered %q", r.text())
	}
}

// TestFillFieldReadsTheValueBack checks that fill_field reads a field again
// after setting it, and fails, saying what the field reads, when it kept
// its old value, as a web dropdown whose set does not take; and that its
// answer shows the value as it was given, a space at its end kept.
func TestFillFieldReadsTheValueBack(t *testing.T) {
	f := newFake()
	f.keeps = map[any]bool{"title": true}
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:2", "value": "final"})
	if want := `set s1:2 (textbox "Title") to "final", but it reads "draft"`; !r.IsError || !strings.Contains(r.text(), want) {
		t.Errorf("fill_field on a field that keeps its value answered %q, want an error saying %q", r.text(), want)
	}
	if r.Structured["held"] != false {
		t.Errorf("the answer's structured part is %v, want held false, so a runner can tell the set did not take", r.Structured)
	}
	c.read()
	r = c.tool("fill_field", map[string]any{"element_token": "s2:2", "value": "final "})
	if want := `to "final ", but`; !strings.Contains(r.text(), want) {
		t.Errorf("fill_field of a value with a space at its end answered %q, want it to say %q", r.text(), want)
	}
}

// TestFillFieldWaitsForTheValueToShow checks that a value the app shows a
// moment after it is set counts as set.
func TestFillFieldWaitsForTheValueToShow(t *testing.T) {
	f := newFake()
	f.late = 3
	c := serveFake(t, f)
	c.read()
	if r := c.tool("fill_field", map[string]any{"element_token": "s1:2", "value": "final"}); r.IsError {
		t.Errorf("fill_field on a field that shows its value late answered %q", r.text())
	}
}

// TestFillFieldLeavesAPasswordFieldUnread checks that a password field,
// whose value no read gives, is set but not read back, and the answer says
// so.
func TestFillFieldLeavesAPasswordFieldUnread(t *testing.T) {
	f := newFake()
	f.tree.Children = append(f.tree.Children, &Element{Role: "textbox", Name: "PIN", States: []string{"protected"}, Settable: true, Ref: "pin"})
	f.keeps = map[any]bool{"pin": true}
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "1234"})
	if r.IsError || !strings.Contains(r.text(), "a password field: its value is never read, so the set is not checked") {
		t.Errorf("fill_field on a password field answered %q", r.text())
	}
}

// TestCallsRunOneAtATime sends two clicks without waiting for the first to
// finish, and checks they ran one after the other, answered in order: a
// desktop has one pointer, so two clicks must never mix.
func TestCallsRunOneAtATime(t *testing.T) {
	f := newFake()
	f.slow = 100 * time.Millisecond
	c := serveFake(t, f)
	first := c.send("tools/call", map[string]any{"name": "click_element", "arguments": map[string]any{"x": 5, "y": 5}})
	second := c.send("tools/call", map[string]any{"name": "click_element", "arguments": map[string]any{"x": 6, "y": 6}})
	for _, id := range []int{first, second} {
		if r := c.reply(); string(r.ID) != strconv.Itoa(id) {
			t.Errorf("reply for id %s came when %d was due", r.ID, id)
		}
	}
	if f.most != 1 {
		t.Errorf("%d clicks ran at once, want 1", f.most)
	}
}

// TestACancelStopsARunningCall checks that a cancellation stops a call that
// is still running, and that its answer says so.
func TestACancelStopsARunningCall(t *testing.T) {
	f := newFake()
	f.slow = time.Minute
	f.clicking = make(chan struct{}, 1)
	c := serveFake(t, f)
	id := c.send("tools/call", map[string]any{"name": "click_element", "arguments": map[string]any{"x": 5, "y": 5}})
	<-f.clicking // the click is running, no longer waiting its turn
	c.notify("notifications/cancelled", map[string]any{"requestId": id})
	r := c.result(c.reply())
	if !r.IsError || !strings.Contains(r.text(), "canceled") {
		t.Errorf("a cancelled click answered %q", r.text())
	}
}

// TestAnActionInABrowserBehindBringsItForward checks that an action in a
// browser's window behind another brings it to the front first, as a
// browser lets a page behind sleep, where a value set does not take and a
// read gives the value before; one in front is acted in at once.
func TestAnActionInABrowserBehindBringsItForward(t *testing.T) {
	f := newFake()
	page := f.browser.Children[1]
	page.Children = append(page.Children, &Element{Role: "textbox", Name: "Search", Settable: true, Ref: "search"})
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"window_id": 12})
	token := ""
	items, _ := r.Structured["items"].([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["name"] == "Search" {
			token, _ = m["token"].(string)
		}
	}
	if token == "" {
		t.Fatalf("the read has no Search field: %s", r.text())
	}
	for range 2 {
		if r := c.tool("fill_field", map[string]any{"element_token": token, "value": "Payroll"}); r.IsError {
			t.Fatalf("fill_field: %s", r.text())
		}
	}
	if got := f.done(); !slices.Equal(got, []string{"activate 12", "set search = Payroll", "set search = Payroll"}) {
		t.Errorf("actions %v, want the browser brought forward once, before its first set", got)
	}
}

// TestABrowsersOwnButtonIsClickedWithThePointer checks that a button of
// the browser's own, outside its page, as Back, is clicked with the
// pointer: Edge answers an accessibility press on its Back button and
// does nothing. A button in the page is still pressed through
// accessibility.
func TestABrowsersOwnButtonIsClickedWithThePointer(t *testing.T) {
	f := newFake()
	f.browser.Children = append(f.browser.Children, &Element{Role: "button", Name: "Back", Press: true, Ref: "back"})
	page := f.browser.Children[1]
	page.Children = append(page.Children, &Element{Role: "button", Name: "Search", Press: true, Ref: "search"})
	f.bounds["back"] = Rect{X: 1010, Y: 530, W: 20, H: 20}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"window_id": 12})
	tokens := map[string]string{}
	items, _ := r.Structured["items"].([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["token"] != nil && m["name"] != nil {
			tokens[m["name"].(string)], _ = m["token"].(string)
		}
	}
	if back := c.tool("click_element", map[string]any{"element_token": tokens["Back"]}); back.IsError || back.Structured["route"] != "pointer" {
		t.Errorf("Back answered %q %v", back.text(), back.Structured)
	}
	if search := c.tool("click_element", map[string]any{"element_token": tokens["Search"]}); search.IsError || search.Structured["route"] != "accessibility" {
		t.Errorf("Search answered %q %v", search.text(), search.Structured)
	}
	if got := f.done(); !slices.Contains(got, "click 1020,540 left 1") || !slices.Contains(got, "press search") || slices.Contains(got, "press back") {
		t.Errorf("the backend did %v", got)
	}
}

// TestHoverPutsThePointerOnAnElement checks that hover_element moves the
// pointer to the middle of an element and leaves it there, pressing
// nothing, its window brought to the front first, so what shows only
// under the pointer, as a menu or a caption, shows; that an element out
// of view is refused with nothing done; and that a token is needed.
func TestHoverPutsThePointerOnAnElement(t *testing.T) {
	f := newFake()
	f.windows[0].Focused, f.windows[1].Focused = false, true // Notes behind
	c := serveFake(t, f)
	c.read()
	r := c.tool("hover_element", map[string]any{"element_token": "s1:1"})
	if r.IsError || r.Structured["route"] != "pointer" || !strings.Contains(r.text(), `pointing at s1:1 (button "Save")`) {
		t.Fatalf("hover_element answered %q %v", r.text(), r.Structured)
	}
	if got, want := f.done(), []string{"activate 11", "move 140,70"}; !slices.Equal(got, want) {
		t.Errorf("the backend did %v, want %v", got, want)
	}
	f.bounds["save"] = Rect{}
	if r := c.tool("hover_element", map[string]any{"element_token": "s1:1"}); !r.IsError || !strings.Contains(r.text(), "out of view") {
		t.Errorf("an element out of view answered %q", r.text())
	}
	if r := c.tool("hover_element", map[string]any{}); !r.IsError || !strings.Contains(r.text(), "element_token") {
		t.Errorf("no token answered %q", r.text())
	}
	if got := len(f.done()); got != 2 {
		t.Errorf("the backend did %v, want nothing more", f.done())
	}
}

// TestTypedKeysAreReadBack checks that type_keys reads the field it typed
// into back. In an empty field that lost keys sent fast, it selects what
// is there and types again, one key at a time, and says so; in a field
// that still does not hold what was typed, as one that cuts it, it fails
// saying what the field holds, never that it typed the text.
func TestTypedKeysAreReadBack(t *testing.T) {
	f := newFake()
	f.change("title", func(e *Element) { e.Value = "" })
	f.dropsFast = true
	c := serveFake(t, f)
	c.read()
	r := c.tool("type_keys", map[string]any{"element_token": "s1:2", "text": "edge ask test"})
	if r.IsError || !strings.Contains(r.text(), "again") {
		t.Errorf("type_keys answered %q", r.text())
	}
	if n := f.element("title"); n.Value != "edge ask test" {
		t.Errorf("the field holds %q", n.Value)
	}
	if done := f.done(); !slices.Contains(done, "key a with "+strings.Join(commandMods(), "+")) || !slices.Contains(done, "type k") {
		t.Errorf("the backend did %v, want what the field held selected and the text typed key by key", done)
	}

	f = newFake()
	f.change("title", func(e *Element) { e.Value = "" })
	f.maxLen = 8
	c = serveFake(t, f)
	c.read()
	r = c.tool("type_keys", map[string]any{"element_token": "s1:2", "text": "edge ask test"})
	if !r.IsError || !strings.Contains(r.text(), `holds "edge ask"`) {
		t.Errorf("type_keys into a field that cuts the text answered %q", r.text())
	}
}
