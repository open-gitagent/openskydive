// Tests for recording: the person's presses and keys on the pretend
// computer, captured as the actions a workflow's steps carry.

package desktop

import (
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// bankForm is a window with an account's fields, a password, a dropdown,
// a results table whose rows each have a Select radio, and a Save button,
// each at a place on the screen.
func bankForm(f *fake) {
	row := func(bank, number, ref string) *Element {
		return &Element{Role: "row", Children: []*Element{
			{Role: "cell", Name: bank}, {Role: "cell", Name: number},
			{Role: "radio", Name: "Select", Press: true, Ref: ref},
		}}
	}
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "textbox", Name: "Account Name", Value: "", Settable: true, Ref: "name"},
		{Role: "textbox", Name: "Password", States: []string{"protected"}, Settable: true, Ref: "pw"},
		{Role: "combobox", Name: "Search By", Value: "Bank Name", Press: true, Ref: "by"},
		{Role: "dialog", Name: "Search and Select: Bank Name", Children: []*Element{
			{Role: "table", Name: "Results", Children: []*Element{
				row("Example National Bank", "100000001", "pick-1"),
				row("Harbor Savings Bank", "200000002", "pick-2"),
			}},
		}},
		{Role: "button", Name: "Save", Press: true, Ref: "save"},
		{Role: "button", Name: "Save", Press: true, Ref: "save-2"},
	}}
	for ref, y := range map[any]int{"name": 100, "pw": 130, "by": 160, "pick-1": 200, "pick-2": 230, "save": 300, "save-2": 330} {
		f.bounds[ref] = Rect{X: 120, Y: y, W: 200, H: 20}
	}
}

// captured reads what the recording holds after after, waiting a moment
// for it.
func (c *client) captured(after int) []protocol.Captured {
	c.t.Helper()
	r := c.tool("read_recording", map[string]any{"after": after, "wait": 2})
	if r.IsError {
		c.t.Fatalf("read_recording: %s", r.text())
	}
	var got struct {
		Captured []protocol.Captured `json:"captured"`
	}
	b, _ := json.Marshal(r.Structured)
	if err := json.Unmarshal(b, &got); err != nil {
		c.t.Fatal(err)
	}
	return got.Captured
}

// capturedKinds writes each captured action as its kind and its target's name.
func capturedKinds(cs []protocol.Captured) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Kind+" "+c.Target.Name)
	}
	return out
}

// TestAClickIsCapturedWithItsTarget checks that a press on a button is
// captured as a click on it, in its window, matching one element.
func TestAClickIsCapturedWithItsTarget(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 65, Button: "left"}) // the Save button
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedClick || got[0].Target.Name != "Save" || got[0].Target.Window != "Notes" || got[0].Matches != 1 {
		t.Errorf("captured %+v", got)
	}
}

// TestAFieldIsCapturedWithWhatItHoldsWhenLeft checks that pressing into a
// field is no step, and leaving it is a set of what it then holds; a key
// typed is never captured, a capital with Shift held neither, and Tab,
// with or without Shift, only leaves the field.
func TestAFieldIsCapturedWithWhatItHoldsWhenLeft(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "p", Mods: []string{"shift"}}) // a capital, typed
	f.person(Input{Key: "a"})
	f.change("name", func(e *Element) { e.Value = "Payroll USD" }) // what the person typed
	f.person(Input{Key: "tab", Mods: []string{"shift"}})
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedSet || got[0].Target.Name != "Account Name" || got[0].Value != "Payroll USD" {
		t.Errorf("captured %+v", got)
	}
}

// TestAPasswordFieldIsCapturedWithoutItsValue checks that leaving a
// password field is a set with no value, marked a password field.
func TestAPasswordFieldIsCapturedWithoutItsValue(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 135, Button: "left"})
	f.change("pw", func(e *Element) { e.Value = "hunter2" })
	f.person(Input{Key: "enter"})
	got := c.captured(0)
	if want := []string{"set Password", "press Password"}; !slices.Equal(capturedKinds(got), want) {
		t.Fatalf("captured %v, want %v", capturedKinds(got), want)
	}
	if !got[0].Protected || got[0].Value != "" || got[1].Value != "enter" {
		t.Errorf("captured %+v", got)
	}
}

// TestADropdownIsCapturedAsTheOptionChosen checks that opening a dropdown
// and choosing in it is one choice of the option it then shows.
func TestADropdownIsCapturedAsTheOptionChosen(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 165, Button: "left"})
	f.change("by", func(e *Element) { e.Value = "Bank Number" })
	f.person(Input{X: 130, Y: 65, Button: "left"}) // elsewhere: the dropdown is left
	got := c.captured(0)
	if len(got) == 0 || got[0].Kind != protocol.CapturedChoose || got[0].Target.Name != "Search By" || got[0].Value != "Bank Number" {
		t.Errorf("captured %+v", got)
	}
}

// TestADropdownWhoseListIsAPopupIsCapturedAsTheChoice checks that a
// dropdown whose list opens in a popup window of its own, as Edge's does,
// is captured as the option chosen there: the press in the popup is no
// step, and the choice is read once the dropdown is left.
func TestADropdownWhoseListIsAPopupIsCapturedAsTheChoice(t *testing.T) {
	f := newFake()
	bankForm(f)
	popup := Window{ID: 16, PID: 100, App: "notes", Bounds: Rect{X: 120, Y: 180, W: 200, H: 60}}
	f.at = func(x, y int) (Window, []*Element) {
		if y >= 400 && y < 460 {
			return popup, []*Element{{Role: "window"}, {Role: "group"}}
		}
		return Window{}, nil
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 165, Button: "left"}) // the dropdown opens
	f.person(Input{X: 130, Y: 420, Button: "left"}) // its list, in a popup
	f.change("by", func(e *Element) { e.Value = "Bank Number" })
	f.person(Input{X: 130, Y: 105, Button: "left"}) // on to the next field
	if got := c.captured(0); len(got) != 1 || got[0].Kind != protocol.CapturedChoose || got[0].Value != "Bank Number" {
		t.Errorf("captured %+v, want only the choice of Bank Number", got)
	}
}

// TestAPressWhileTheDropdownIsOpenIsItsChoice checks that a press while
// the dropdown the person opened still shows expanded is a choice in its
// list, though the system reads it as the page under the list, as Edge's
// lists are drawn where Windows sees nothing: no step, and the choice is
// read once the dropdown is left.
func TestAPressWhileTheDropdownIsOpenIsItsChoice(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 165, Button: "left"}) // the dropdown opens
	f.change("by", func(e *Element) { e.States = []string{"expanded"} })
	f.person(Input{X: 130, Y: 205, Button: "left"}) // its list, over the results' first row
	f.change("by", func(e *Element) { e.States = []string{"collapsed"} })
	f.change("by", func(e *Element) { e.Value = "Bank Number" })
	f.person(Input{X: 130, Y: 105, Button: "left"}) // on to the next field
	if got := c.captured(0); len(got) != 1 || got[0].Kind != protocol.CapturedChoose || got[0].Value != "Bank Number" {
		t.Errorf("captured %+v, want only the choice of Bank Number", got)
	}
}

// TestAPressReadFirstAsThePageIsReadAgain checks that a press the system
// first answers with the page, as a browser does for a part it has not
// built yet, is read again after a read of the window, and a press that
// is still only the page is no step.
func TestAPressReadFirstAsThePageIsReadAgain(t *testing.T) {
	f := newFake()
	bankForm(f)
	asks := 0
	f.at = func(x, y int) (Window, []*Element) {
		if asks++; asks == 1 || y >= 600 {
			return f.windows[0], []*Element{f.tree, {Role: "document", Name: "Notes"}}
		}
		return Window{}, nil
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 205, Button: "left"}) // the first radio, read first as the page
	f.person(Input{X: 130, Y: 650, Button: "left"}) // the page itself
	got := c.captured(0)
	if len(got) != 1 || got[0].Target.Role != "radio" || !slices.Equal(got[0].Target.Row, []string{"Example National Bank", "100000001"}) {
		t.Errorf("captured %+v, want one click on the first row's radio", got)
	}
}

// TestAPickIsCapturedWithItsRowAndContainers checks that a press on a
// radio in a results table is a click keeping its row's texts and the
// named containers it sits in.
func TestAPickIsCapturedWithItsRowAndContainers(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 205, Button: "left"})
	got := c.captured(0)
	if len(got) != 1 {
		t.Fatalf("captured %+v", got)
	}
	tg := got[0].Target
	if !slices.Equal(tg.Row, []string{"Example National Bank", "100000001"}) || got[0].Matches != 1 {
		t.Errorf("the pick's row is %q and it matched %d", tg.Row, got[0].Matches)
	}
	want := []protocol.Container{{Role: "dialog", Name: "Search and Select: Bank Name"}, {Role: "table", Name: "Results"}}
	if !slices.Equal(tg.In, want) {
		t.Errorf("the pick's containers are %+v", tg.In)
	}
}

// TestARadioThatTakesAValueIsStillAClick checks that a radio a system
// marks as settable, as Edge's are, is captured as a click on it, with its
// row, in the popup window it sits in, not entered as a field.
func TestARadioThatTakesAValueIsStillAClick(t *testing.T) {
	f := newFake()
	popup := &Element{Role: "window", Name: "Search and Select: Country", Children: []*Element{
		{Role: "table", Name: "Results", Children: []*Element{
			{Role: "row", Children: []*Element{{Role: "cell", Name: "United States"}, {Role: "radio", Name: "Select", Settable: true, Ref: "us"}}},
		}},
	}}
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{popup}}
	f.bounds["us"] = Rect{X: 120, Y: 200, W: 20, H: 20}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 125, Y: 205, Button: "left"})
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedClick || !slices.Equal(got[0].Target.Row, []string{"United States"}) {
		t.Fatalf("captured %+v, want a click on the radio in its row", got)
	}
	if want := []protocol.Container{{Role: "window", Name: "Search and Select: Country"}, {Role: "table", Name: "Results"}}; !slices.Equal(got[0].Target.In, want) {
		t.Errorf("its containers are %+v, want the popup and its table", got[0].Target.In)
	}
}

// TestAPressUsesWhatWasUnderThePointerAtRest checks that a press where
// the pointer came to rest is captured as what was under it then, before
// the app reacted: a button whose click opens a popup over it is still
// the button, though a read after the press finds the popup.
func TestAPressUsesWhatWasUnderThePointerAtRest(t *testing.T) {
	f := newFake()
	opened := false
	button := &Element{Role: "button", Name: "Search: Country", Press: true}
	f.at = func(x, y int) (Window, []*Element) {
		if opened {
			return f.windows[0], []*Element{f.tree, {Role: "window", Name: "Search and Select: Country"}}
		}
		return f.windows[0], []*Element{f.tree, button}
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 400, Rest: true})
	// Read without waiting: a rest stands for a press for 3 s only.
	if r := c.tool("read_recording", map[string]any{"after": 0}); !strings.HasPrefix(r.text(), "0 actions captured") {
		t.Fatalf("a pointer at rest was captured: %s, want no step", r.text())
	}
	opened = true // the press reaches the app first, which opens its popup over the button
	f.person(Input{X: 130, Y: 400, Button: "left"})
	if got := c.captured(0); len(got) != 1 || got[0].Target.Name != "Search: Country" {
		t.Errorf("captured %+v, want the click on the button under the pointer at rest", got)
	}
}

// TestAPressAfterAKeyIsReadAtThePress checks that a key pressed since the
// pointer came to rest, which may have changed what is under it (a page
// scrolled with Page Down, a list a search filtered), has a press there
// read as it is, not as it was at rest.
func TestAPressAfterAKeyIsReadAtThePress(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 65, Rest: true}) // the pointer rests on Save
	f.person(Input{Key: "pagedown"})
	f.mu.Lock()
	f.tree.Children[0] = &Element{Role: "button", Name: "Publish", Press: true, Ref: "save"} // what the page shows there now
	f.mu.Unlock()
	f.person(Input{X: 130, Y: 65, Button: "left"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Publish"}) {
		t.Errorf("captured %v, want the click on what is under the pointer now", got)
	}
}

// TestABrowsersWindowIsNamedByItsPage checks that a click in a browser's
// window names the window by its page's title alone, without the
// browser's name, its profile or its count of other pages, which differ
// from one computer and one run to another, and keeps no container of the
// browser's own around the page.
func TestABrowsersWindowIsNamedByItsPage(t *testing.T) {
	for title, want := range map[string]string{
		"Create Bank Account - Personal - Microsoft\u200b Edge":                  "Create Bank Account",
		"Create Bank Account and 4 more pages - Personal - Microsoft\u200b Edge": "Create Bank Account",
		"Manage Bank Accounts - Google Chrome":                                   "Manage Bank Accounts",
	} {
		f := newFake()
		w := Window{ID: 11, PID: 100, App: "msedge", Title: title}
		f.at = func(x, y int) (Window, []*Element) {
			frame := &Element{Role: "group", Name: "Create Bank Account - Microsoft Edge"}
			page := &Element{Role: "document", Name: "Create Bank Account"}
			return w, []*Element{f.tree, frame, page, {Role: "button", Name: "Create", Press: true}}
		}
		c := serveFake(t, f)
		c.tool("start_recording", map[string]any{})
		f.person(Input{X: 130, Y: 400, Button: "left"})
		if got := c.captured(0); len(got) != 1 || got[0].Target.Window != want || len(got[0].Target.In) != 0 {
			t.Errorf("in %q captured %+v, want the window %q and no container of the browser's own", title, got, want)
		}
	}
}

// TestAnUnsavedDocumentsWindowIsNamedByItsApp checks that a window whose
// title marks its document unsaved with a leading "*" ("*m - Notepad") is
// named by its app's part alone: that document's name comes from text
// typed or restored, and changes as the person types. A saved document's
// title ("notes.txt - Notepad", "ebs-stand-in - Excel") is kept whole, as
// its name tells one workbook from another; so is a title that does not
// end with its app's name.
func TestAnUnsavedDocumentsWindowIsNamedByItsApp(t *testing.T) {
	for _, c := range []struct{ app, title, want string }{
		{"Notepad", "*m - Notepad", "Notepad"},
		{"Notepad", "*Geography - Notepad", "Notepad"},
		{"Notepad", "notes.txt - Notepad", "notes.txt - Notepad"},
		{"EXCEL", "ebs-stand-in - Excel", "ebs-stand-in - Excel"},
		{"TextEdit", "*Untitled", "Untitled"},
		{"javaw", "*Oracle Applications - Vision Operations", "Oracle Applications - Vision Operations"},
		{"CalculatorApp", "Calculator", "Calculator"},
	} {
		f := newFake()
		w := Window{ID: 11, PID: 100, App: c.app, Title: c.title}
		f.at = func(x, y int) (Window, []*Element) {
			return w, []*Element{f.tree, {Role: "button", Name: "Close Tab", Press: true}}
		}
		cl := serveFake(t, f)
		cl.tool("start_recording", map[string]any{})
		f.person(Input{X: 130, Y: 400, Button: "left"})
		if got := cl.captured(0); len(got) != 1 || got[0].Target.Window != c.want {
			t.Errorf("in %q of %s captured %+v, want the window %q", c.title, c.app, got, c.want)
		}
	}
}

// TestAClickThatClosesItsPopupMatchesOne checks that a click whose element
// is gone by the time the window is read again, as a popup's Select button
// closes the popup, counts as matching the one element it was.
func TestAClickThatClosesItsPopupMatchesOne(t *testing.T) {
	f := newFake()
	gone := &Element{Role: "button", Name: "Select", Press: true}
	f.at = func(x, y int) (Window, []*Element) {
		return f.windows[0], []*Element{f.tree, {Role: "window", Name: "Search and Select: Country"}, gone}
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 400, Button: "left"})
	if got := c.captured(0); len(got) != 1 || got[0].Matches != 1 {
		t.Errorf("captured %+v, want a click matching 1", got)
	}
}

// TestAClickThatMaySubmitSaysSo checks that a click on a control that
// may submit, such as Save, is captured as one, and another is not.
func TestAClickThatMaySubmitSaysSo(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 65, Button: "left"})  // Save
	f.person(Input{X: 125, Y: 145, Button: "left"}) // the Bold checkbox
	got := c.captured(0)
	if len(got) != 2 || !got[0].Submits || got[1].Submits {
		t.Errorf("captured %+v, want Save marked as a submit and Bold not", got)
	}
}

// TestATargetThatMatchesSeveralSaysHowMany checks that a click on one of
// two buttons named alike says its target matches two.
func TestATargetThatMatchesSeveralSaysHowMany(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 305, Button: "left"})
	if got := c.captured(0); len(got) != 1 || got[0].Matches != 2 {
		t.Errorf("captured %+v, want a click matching 2", got)
	}
}

// TestAnIDTellsLookAlikesApart checks that a click on one of two buttons
// alike by role and name keeps the button's id, and counts as matching one
// element, as the other button's id differs.
func TestAnIDTellsLookAlikesApart(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.change("save", func(e *Element) { e.ID = "save-draft" })
	f.change("save-2", func(e *Element) { e.ID = "save-final" })
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 305, Button: "left"})
	if got := c.captured(0); len(got) != 1 || got[0].Target.ID != "save-draft" || got[0].Matches != 1 {
		t.Errorf("captured %+v, want a click on save-draft matching 1", got)
	}
}

// TestStoppingCapturesTheFieldThePersonIsIn checks that stopping a
// recording captures the field the person was still in, and that no
// action is taken once stopped.
func TestStoppingCapturesTheFieldThePersonIsIn(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.change("name", func(e *Element) { e.Value = "Payroll USD" })
	r := c.tool("stop_recording", map[string]any{})
	if r.IsError {
		t.Fatalf("stop_recording: %s", r.text())
	}
	if got := c.captured(0); len(got) != 1 || got[0].Value != "Payroll USD" {
		t.Errorf("captured %+v, want the field left by stopping", got)
	}
	if r := c.tool("read_recording", map[string]any{"after": 0}); r.IsError {
		t.Errorf("reading a stopped recording answered %s", r.text())
	}
}

// TestARecordingTheSystemRefusesIsRefused checks that a recording whose
// capture the system refuses, as a Mac without Input Monitoring does, is
// refused with the system's reason, rather than started to capture
// nothing.
func TestARecordingTheSystemRefusesIsRefused(t *testing.T) {
	f := newFake()
	f.refuses = errors.New("this program may not watch the keyboard")
	c := serveFake(t, f)
	r := c.tool("start_recording", map[string]any{})
	if !r.IsError || !strings.Contains(r.text(), "this program may not watch the keyboard") {
		t.Errorf("start_recording answered %q, want a refusal with the system's reason", r.text())
	}
	if r := c.tool("read_recording", map[string]any{"after": 0}); !r.IsError {
		t.Errorf("read_recording after a refused start answered %q", r.text())
	}
}

// TestARecordingWhoseCaptureStopsSaysSo checks that a capture that stops
// by itself while recording still gives what it captured before, then
// says why it stopped, rather than wait for presses that never come.
func TestARecordingWhoseCaptureStopsSaysSo(t *testing.T) {
	f := newFake()
	f.breaks = make(chan error, 1)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 65, Button: "left"})
	f.breaks <- errors.New("the display went away")
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Save"}) {
		t.Errorf("captured %v, want the click before the capture stopped", got)
	}
	r := c.tool("read_recording", map[string]any{"after": 1, "wait": 5})
	if !r.IsError || !strings.Contains(r.text(), "the display went away") {
		t.Errorf("read_recording after the capture stopped answered %q", r.text())
	}
	if r := c.tool("stop_recording", map[string]any{}); r.IsError {
		t.Errorf("stop_recording after the capture stopped: %s", r.text())
	}
}

// TestAFieldTheCursorIsInIsCapturedWhenTypedInto checks that typing into
// a field the person never pressed on, as one a page puts the cursor in
// when it opens, enters that field, so leaving it is a set of its value.
func TestAFieldTheCursorIsInIsCapturedWhenTypedInto(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.focused = "name" // the page put the cursor there
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{Key: "u"})
	f.change("name", func(e *Element) { e.Value = "United States" })
	f.person(Input{X: 130, Y: 305, Button: "left"}) // Save
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"set Account Name", "click Save"}) {
		t.Errorf("captured %v", got)
	}
	if got := c.captured(0); got[0].Value != "United States" {
		t.Errorf("the set's value is %q", got[0].Value)
	}
}

// TestAPasteIsTyping checks that a paste stays in the field and its value
// is read when the field is left, even when the paste has landed before
// the field is read, so the value pasted is kept and no Ctrl+V step is.
func TestAPasteIsTyping(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.focused = "name"
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.change("name", func(e *Element) { e.Value = "http://bank.example.com/accounts" }) // the paste landed first
	f.person(Input{Key: "v", Mods: commandMods()})
	f.person(Input{Key: "enter"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name", "press Account Name"}) {
		t.Fatalf("captured %v", kinds)
	}
	if got[0].Value != "http://bank.example.com/accounts" || got[1].Value != "enter" {
		t.Errorf("captured %+v", got)
	}
}

// TestAKeyInNoFieldIsPressedWhereTheFocusIs checks that Enter pressed
// with no field entered is a press on the element with the keyboard
// focus, in its window, and that one pressed where no focus can be read
// is no step: a press with no window could never be played.
func TestAKeyInNoFieldIsPressedWhereTheFocusIs(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.focused = "save" // a button the page put the focus on
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{Key: "enter"})
	f.focused = nil
	f.person(Input{Key: "enter"})
	f.person(Input{X: 130, Y: 305, Button: "left"}) // Save, so the read below waits for it
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"press Save", "click Save"}) {
		t.Fatalf("captured %v", kinds)
	}
	if got[0].Target.Window != "Notes" || got[0].Value != "enter" {
		t.Errorf("the press is %+v", got[0])
	}
}

// TestTabEntersTheNextFieldTypedInto checks that after Tab leaves a field,
// typing into the one Tab moved the cursor to enters it, as a form filled
// from the keyboard is.
func TestTabEntersTheNextFieldTypedInto(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.change("name", func(e *Element) { e.Value = "Payroll USD" })
	f.person(Input{Key: "tab"})
	f.focused = "pw" // Tab moved the cursor on
	f.person(Input{Key: "s"})
	f.person(Input{Key: "tab"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name", "set Password"}) {
		t.Fatalf("captured %v", kinds)
	}
	if !got[1].Protected || got[1].Value != "" {
		t.Errorf("the password field's set is %+v", got[1])
	}
}

// TestAWindowThatGivesNothingAtAPointIsReadWhole checks that in a window
// whose read at a point gives only its root, as a Java window gives UI
// Automation on Windows, the recording reads the window whole: a press is
// captured as the deepest element whose place holds it, a field typed
// into with the value read the same way, and a field the cursor reached
// by Tab as the element the read marks focused.
func TestAWindowThatGivesNothingAtAPointIsReadWhole(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.at = func(int, int) (Window, []*Element) {
		return f.windows[slices.IndexFunc(f.windows, func(w Window) bool { return w.ID == 11 })], []*Element{f.tree}
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.change("name", func(e *Element) { e.Value = "Payroll USD" })
	f.person(Input{Key: "tab"})
	f.focused = "pw"
	f.change("pw", func(e *Element) { e.States = append(f.element("pw").States, "focused") })
	f.person(Input{Key: "s"})
	f.person(Input{Key: "tab"})
	f.person(Input{X: 130, Y: 205, Button: "left"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name", "set Password", "click Select"}) {
		t.Fatalf("captured %v", kinds)
	}
	if got[0].Value != "Payroll USD" || !got[1].Protected {
		t.Errorf("the fields' sets are %+v and %+v", got[0], got[1])
	}
	if !slices.Equal(got[2].Target.Row, []string{"Example National Bank", "100000001"}) {
		t.Errorf("the pick's row is %q", got[2].Target.Row)
	}
}

// TestAnActionInABrowserSaysItsPage checks that an action in a browser's
// page carries the page's address, its query and fragment left out, as
// they may hold a session's values; and one outside a browser none.
func TestAnActionInABrowserSaysItsPage(t *testing.T) {
	f := newFake()
	w := Window{ID: 11, PID: 100, App: "msedge", Title: "Manage Bank Accounts - Personal - Microsoft\u200b Edge"}
	f.at = func(x, y int) (Window, []*Element) {
		page := &Element{Role: "document", Name: "Manage Bank Accounts", Value: "http://bank.example.com:8788/bank/?created=Payroll#top"}
		return w, []*Element{f.tree, page, {Role: "button", Name: "Search", Press: true}}
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 400, Button: "left"})
	if got := c.captured(0); len(got) != 1 || got[0].Page != "http://bank.example.com:8788/bank/" {
		t.Errorf("captured %+v, want the page http://bank.example.com:8788/bank/", got)
	}

	g := newFake()
	bankForm(g)
	d := serveFake(t, g)
	d.tool("start_recording", map[string]any{})
	g.person(Input{X: 130, Y: 305, Button: "left"})
	if got := d.captured(0); len(got) != 1 || got[0].Page != "" {
		t.Errorf("outside a browser captured %+v, want no page", got)
	}
}

// TestACopyIsCapturedWithItsSourceAndValue checks that a copy (Ctrl+C, or
// Cmd+C on a Mac) in a field is captured as a copy of that field and what
// it holds, with no key step, and the field still the one the person is
// in; the clipboard itself is never read.
func TestACopyIsCapturedWithItsSourceAndValue(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.change("name", func(e *Element) { e.Value = "REQ-1234" })
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "c", Mods: commandMods()})
	f.person(Input{X: 130, Y: 305, Button: "left"}) // Save
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"copy Account Name", "click Save"}) {
		t.Fatalf("captured %v", kinds)
	}
	if got[0].Value != "REQ-1234" {
		t.Errorf("the copy's value is %q", got[0].Value)
	}
}

// TestACopyAfterTabIsOfTheFieldWithTheCursor checks that a copy made with
// no field entered is of the field with the keyboard focus, as one Tab
// reached, not of what was pressed before the Tab.
func TestACopyAfterTabIsOfTheFieldWithTheCursor(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.change("name", func(e *Element) { e.Value = "REQ-9" })
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 305, Button: "left"}) // Save
	f.person(Input{Key: "tab"})
	f.focused = "name"
	f.person(Input{Key: "c", Mods: commandMods()})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"click Save", "copy Account Name"}) || got[1].Value != "REQ-9" {
		t.Errorf("captured %v %+v", kinds, got)
	}
}

// TestAPickSaysHowManyRowsShowEachOfItsTexts checks that a press on a
// radio in a list says, for each of its row's texts, how many rows with
// such a radio show it: a bank's number shown on each of its branches, the
// branch's own name on its row alone.
func TestAPickSaysHowManyRowsShowEachOfItsTexts(t *testing.T) {
	f := newFake()
	row := func(branch, ref string) *Element {
		return &Element{Role: "row", Children: []*Element{
			{Role: "cell", Name: branch}, {Role: "cell", Name: "300000003"},
			{Role: "radio", Name: "Select", Press: true, Ref: ref},
		}}
	}
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "table", Name: "Branches", Children: []*Element{row("Main Branch", "main"), row("East Branch", "east"), row("West Branch", "west")}},
	}}
	for ref, y := range map[any]int{"main": 200, "east": 230, "west": 260} {
		f.bounds[ref] = Rect{X: 120, Y: y, W: 200, H: 20}
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 205, Button: "left"})
	got := c.captured(0)
	if len(got) != 1 || !slices.Equal(got[0].Target.Row, []string{"Main Branch", "300000003"}) || !slices.Equal(got[0].RowCounts, []int{1, 3}) {
		t.Fatalf("captured %+v", got)
	}
}

// TestAPressOnASectionIsNoStep checks that a press on a named part that
// holds other elements and takes no press itself, as a blank part of a
// form's section pressed to leave a field, is no step: a click on it
// could never play. The field left is still captured.
func TestAPressOnASectionIsNoStep(t *testing.T) {
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "group", Name: "Account Information", Ref: "section", Children: []*Element{
			{Role: "textbox", Name: "Start Date", Value: "", Settable: true, Ref: "date"},
		}},
	}}
	f.bounds["section"] = Rect{X: 100, Y: 100, W: 400, H: 200}
	f.bounds["date"] = Rect{X: 120, Y: 120, W: 100, H: 20}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 125, Button: "left"})
	f.change("date", func(e *Element) { e.Value = "11/19/26" })
	f.person(Input{X: 400, Y: 250, Button: "left"}) // the section's blank part
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"set Start Date"}) {
		t.Errorf("captured %v", got)
	}
}

// TestAnEditingShortcutInAFieldIsNoStep checks that Ctrl+A (select all),
// pressed in a field before typing over what it holds, and Ctrl+End,
// which moves the cursor in it, are no step and keep the person in the
// field: the value typed after them is captured, then the Enter that
// leaves it.
func TestAnEditingShortcutInAFieldIsNoStep(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"}) // into Account Name
	f.person(Input{Key: "a", Mods: commandMods()})
	f.person(Input{Key: "end", Mods: commandMods()})
	f.person(Input{Key: "p"})
	f.change("name", func(e *Element) { e.Value = "Payroll USD" })
	f.person(Input{Key: "enter"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name", "press Account Name"}) {
		t.Fatalf("captured %v", kinds)
	}
	if got[0].Value != "Payroll USD" || got[1].Value != "enter" {
		t.Errorf("captured %+v", got)
	}
}

// TestKeysThatTypeHereAreNoStep checks that in a field, a key held with
// the modifiers that type or edit on this system, not make a shortcut, is
// no step and keeps the person in the field: Option on a Mac (an accent,
// a word deleted, the cursor moved by a word), Ctrl with Alt on Windows,
// which is how AltGr types "@" on many keyboards.
func TestKeysThatTypeHereAreNoStep(t *testing.T) {
	held := map[string][]string{"darwin": {"alt"}, "windows": {"ctrl", "alt"}}[runtime.GOOS]
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"}) // into Account Name
	for _, key := range []string{"e", "backspace", "left", "q"} {
		f.person(Input{Key: key, Mods: held})
	}
	f.change("name", func(e *Element) { e.Value = "Café" })
	f.person(Input{Key: "tab"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name"}) || got[0].Value != "Café" {
		t.Errorf("captured %+v, want one set of the field", got)
	}
}

// TestWhatIsDoneInTheLauncherSaysSo checks that a value typed into the
// system's launcher and the key that starts what it found, as "edge" and
// Enter in the Start menu's search box, are captured as the launcher's,
// as a click on the taskbar is, and so is Windows+R, which opens the Run
// box; on a Mac, where "super" is Command, Cmd+R is a key like any other.
func TestWhatIsDoneInTheLauncherSaysSo(t *testing.T) {
	f := newFake()
	start := Window{ID: 30, PID: 300, App: "SearchHost", Title: "Search"}
	box := &Element{Role: "textbox", Name: "Search box", Settable: true}
	f.at = func(x, y int) (Window, []*Element) {
		if y >= 700 {
			return start, []*Element{{Role: "window", Name: "Search"}, box}
		}
		return Window{}, nil
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 705, Button: "left"})
	f.person(Input{Key: "e"})
	f.mu.Lock() // as the app changes it, while the recording may read it
	box.Value = "edge"
	f.mu.Unlock()
	f.person(Input{Key: "enter"})
	f.mu.Lock()
	f.focused = "save"
	f.mu.Unlock()
	f.person(Input{Key: "r", Mods: []string{"super"}})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Search box", "press Search box", "press Save"}) {
		t.Fatalf("captured %v", kinds)
	}
	for _, a := range got[:2] {
		if !a.Launcher {
			t.Errorf("%s %s is not the launcher's", a.Kind, a.Target.Name)
		}
	}
	if got[2].Launcher != (runtime.GOOS == "windows") {
		t.Errorf("super+r is the launcher's: %v, on %s", got[2].Launcher, runtime.GOOS)
	}
}

// TestASystemShortcutIsNoStep checks that on Windows a shortcut of the
// Windows key, as Windows+D showing the desktop, or a Mac's Cmd+A that a
// VM passes on as Windows+A, is no step: it acts on the system, never on
// an app a run plays in. Elsewhere "super" is a key like any other, as on
// a Mac, where it is Command.
func TestASystemShortcutIsNoStep(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.focused = "save"
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{Key: "d", Mods: []string{"super"}})
	f.person(Input{Key: "enter"})
	want := []string{"press Save", "press Save"}
	if runtime.GOOS == "windows" {
		want = []string{"press Save"}
	}
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, want) {
		t.Errorf("captured %v, want %v", got, want)
	}
}

// TestAFieldCoveredWhenLeftIsReadFromItsWindow checks that a field whose
// middle another element covers when the person leaves it, as Edge's
// list of saved entries opened over a field typed into, is still kept
// with what it holds, read from its window, and not as it was entered.
func TestAFieldCoveredWhenLeftIsReadFromItsWindow(t *testing.T) {
	f := newFake()
	bankForm(f)
	covered := false
	list := Window{ID: 40, PID: 100, App: "notes", Title: ""}
	f.at = func(x, y int) (Window, []*Element) {
		if covered && y >= 100 && y < 120 {
			return list, []*Element{{Role: "window"}, {Role: "listbox", Name: "Saved info"}}
		}
		return Window{}, nil
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"}) // into Account Name
	f.person(Input{Key: "p"})
	f.change("name", func(e *Element) { e.Value = "Payroll USD"; covered = true })
	f.person(Input{Key: "tab"})
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedSet || got[0].Value != "Payroll USD" {
		t.Errorf("captured %+v", got)
	}
}

// TestEnterThatClosesADropdownIsNoStep checks that Enter pressed in a
// dropdown whose list a press opened, as to close it on the option typed
// to, is part of the choice: the choice is captured, and no press, which
// a run would refuse as a possible submit. Once a pick in the list has
// closed it, Enter is a step of its own, as a dialog's default button
// takes it.
func TestEnterThatClosesADropdownIsNoStep(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 165, Button: "left"}) // its list opens, though the app does not say so, as Java's does not
	f.person(Input{Key: "n"})
	f.change("by", func(e *Element) { e.Value = "Bank Number" })
	f.person(Input{Key: "enter"})
	f.person(Input{X: 130, Y: 165, Button: "left"}) // open again
	f.change("by", func(e *Element) { e.States = []string{"expanded"} })
	f.person(Input{X: 130, Y: 205, Button: "left"}) // a pick in its list, which closes it
	f.change("by", func(e *Element) { e.States = []string{"collapsed"} })
	f.change("by", func(e *Element) { e.Value = "Bank Name" })
	f.person(Input{Key: "enter"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"choose Search By", "choose Search By", "press Search By"}) {
		t.Errorf("captured %v", got)
	}
}

// TestARowIsNamedByItsTextsNotItsButtons checks that a pick in a row is
// named by the texts the row shows, not the words of the row's own
// buttons, as each row has the same "Edit" and "Delete".
func TestARowIsNamedByItsTextsNotItsButtons(t *testing.T) {
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "table", Name: "Contacts", Children: []*Element{
			{Role: "row", Children: []*Element{
				{Role: "cell", Name: "Ada"}, {Role: "cell", Name: "Boulder"},
				{Role: "cell", Children: []*Element{{Role: "button", Name: "Edit", Press: true}, {Role: "button", Name: "Delete", Press: true}}},
				{Role: "radio", Name: "Select", Press: true, Ref: "pick"},
			}},
		}},
	}}
	f.bounds["pick"] = Rect{X: 120, Y: 200, W: 20, H: 20}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 125, Y: 205, Button: "left"})
	got := c.captured(0)
	if len(got) != 1 || !slices.Equal(got[0].Target.Row, []string{"Ada", "Boulder"}) {
		t.Errorf("captured %+v", got)
	}
}

// TestARowsTitleNamesItThoughALinkOrInAButton checks that a row's title
// names it when it is a link, or the words a button shows inside it, as a
// card whose title a page made a button labelled "View details for
// Onesie": only the row's own buttons' names are left out.
func TestARowsTitleNamesItThoughALinkOrInAButton(t *testing.T) {
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Shop", Ref: "window", Children: []*Element{
		{Role: "list", Name: "Products", Children: []*Element{
			{Role: "listitem", Children: []*Element{
				{Role: "button", Name: "View details for Onesie", Press: true, Children: []*Element{{Role: "text", Name: "Onesie"}}},
				{Role: "link", Name: "Baby wear", Press: true},
				{Role: "text", Name: "$7.99"},
				{Role: "button", Name: "Add to cart", Press: true, Ref: "add"},
			}},
		}},
	}}
	f.bounds["add"] = Rect{X: 120, Y: 200, W: 60, H: 20}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 125, Y: 205, Button: "left"})
	got := c.captured(0)
	if len(got) != 1 || !slices.Equal(got[0].Target.Row, []string{"Onesie", "Baby wear", "$7.99"}) {
		t.Errorf("captured %+v", got)
	}
}

// TestSelectingAllToCopyIsNoSet checks that a field selected whole and
// copied, Ctrl+A then Ctrl+C, is a copy alone: selecting changes nothing
// in the field, so leaving it is no step, which on a read-only field a
// run could not play.
func TestSelectingAllToCopyIsNoSet(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.change("name", func(e *Element) { e.Value = "CUST-7781" })
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "a", Mods: commandMods()})
	f.person(Input{Key: "c", Mods: commandMods()})
	f.person(Input{X: 130, Y: 305, Button: "left"}) // Save
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"copy Account Name", "click Save"}) {
		t.Errorf("captured %v", got)
	}
}

// TestAPickInAListDrawnInItsWindowIsNoStep checks that a press just below
// a dropdown whose list a press opened, as Java draws its list inside the
// window, over what lies beneath, and does not say so, is a pick in the
// list: no click on what the list covers. The Enter after it, the list
// closed, is a step.
func TestAPickInAListDrawnInItsWindowIsNoStep(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.bounds["by"] = Rect{X: 120, Y: 160, W: 200, H: 20}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 165, Button: "left"}) // the list opens
	f.person(Input{X: 130, Y: 205, Button: "left"}) // a pick in it, over the first row's radio
	f.change("by", func(e *Element) { e.Value = "Bank Number" })
	f.person(Input{Key: "enter"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"choose Search By", "press Search By"}) {
		t.Errorf("captured %v", got)
	}

	// The same in a window that gives nothing at a point, as a Java
	// window gives UI Automation, read whole.
	j := newFake()
	bankForm(j)
	j.bounds["by"] = Rect{X: 120, Y: 160, W: 200, H: 20}
	j.at = func(int, int) (Window, []*Element) {
		return j.windows[slices.IndexFunc(j.windows, func(w Window) bool { return w.ID == 11 })], []*Element{j.tree}
	}
	jc := serveFake(t, j)
	jc.tool("start_recording", map[string]any{})
	j.person(Input{X: 130, Y: 165, Button: "left"})
	j.person(Input{X: 130, Y: 205, Button: "left"})
	j.change("by", func(e *Element) { e.Value = "Bank Number" })
	j.person(Input{Key: "enter"})
	if got := capturedKinds(jc.captured(0)); !slices.Equal(got, []string{"choose Search By", "press Search By"}) {
		t.Errorf("in a window read whole, captured %v", got)
	}
}

// TestAMarkReadsTheElementAsItIsNow checks that a mark reads the element
// under the pointer as it is when the keys are pressed, not as it was
// when the pointer came to rest: a status the person waited for has
// changed since.
func TestAMarkReadsTheElementAsItIsNow(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Rest: true}) // the pointer rests on Title, which holds "draft"
	f.mu.Lock()
	f.tree.Children[1] = &Element{Role: "textbox", Name: "Title", Value: "final", States: []string{"editable"}, Settable: true, Ref: "title"}
	f.mu.Unlock()
	f.person(Input{Key: "c", Mods: []string{"ctrl", "alt", "shift"}})
	if got := c.captured(0); len(got) != 1 || got[0].Kind != protocol.CapturedCheck || got[0].Value != "final" {
		t.Errorf("captured %+v, want a check of Title holding final", got)
	}
}

// TestAMarkIsMadeWhereTheKeysSayThePointerIs checks that on a system whose
// capture tells where the pointer is with each key, and no rest, as a
// Mac's and Linux's, a mark is made on the element there.
func TestAMarkIsMadeWhereTheKeysSayThePointerIs(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{Key: "w", Mods: []string{"ctrl", "alt", "shift"}, X: 130, Y: 105})
	if got := c.captured(0); len(got) != 1 || got[0].Kind != protocol.CapturedWait || got[0].Target.Name != "Title" {
		t.Errorf("captured %+v, want a wait for Title", got)
	}
}

// TestAPanicWhileRecordingLosesOneInputAlone checks that an input whose
// reading panics, as on an odd tree a backend gives, is lost alone: the
// recording goes on and captures the next.
func TestAPanicWhileRecordingLosesOneInputAlone(t *testing.T) {
	f := newFake()
	f.at = func(x, y int) (Window, []*Element) {
		if x == 5 {
			panic("an odd tree")
		}
		return Window{}, nil
	}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 5, Y: 5, Button: "left"})
	f.person(Input{X: 130, Y: 65, Button: "left"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Save"}) {
		t.Errorf("captured %v, want the click after the input that panicked", got)
	}
}

// TestADropdownPressedAgainIsClosed checks that a second press on a
// dropdown whose app never says its list is open, as Java's, closes the
// list: a press under it after that is a click on what is there, not a
// pick in a list that is no longer open.
func TestADropdownPressedAgainIsClosed(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 165, Button: "left"}) // the list opens
	f.person(Input{X: 130, Y: 165, Button: "left"}) // and closes again
	f.person(Input{X: 130, Y: 305, Button: "left"}) // Save, under where the list was
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Save"}) {
		t.Errorf("captured %v, want the click on Save", got)
	}
}

// TestAListOpenedAboveItsDropdownIsPickedIn checks that a dropdown near
// the screen's bottom, whose list opens above it for want of room below,
// has a press above it, within the list's reach, taken as a pick in the
// list, as one below is.
func TestAListOpenedAboveItsDropdownIsPickedIn(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.bounds["by"] = Rect{X: 120, Y: 1100, W: 200, H: 20}
	f.bounds["save"] = Rect{X: 120, Y: 1000, W: 200, H: 20} // under the list, which Java draws in the window
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 1105, Button: "left"}) // the list opens, above
	f.person(Input{X: 130, Y: 1005, Button: "left"}) // a pick in it
	f.change("by", func(e *Element) { e.Value = "Bank Number" })
	f.person(Input{Key: "tab"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"choose Search By"}) {
		t.Errorf("captured %v, want the choice alone", got)
	}
}

// TestEnterInAFieldOfSeveralLinesIsANewLine checks that Enter in a field
// of several lines, as a note's body, starts a new line there, as typing
// does, rather than leave the field and make a press: the field is one
// set of all its lines once left.
func TestEnterInAFieldOfSeveralLinesIsANewLine(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.change("name", func(e *Element) { e.States = []string{"editable", "multiline"} })
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	for _, key := range []string{"a", "enter", "b"} {
		f.person(Input{Key: key})
	}
	f.change("name", func(e *Element) { e.Value = "a\nb" })
	f.person(Input{Key: "tab"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name"}) || got[0].Value != "a\nb" {
		t.Errorf("captured %+v, want one set of both lines", got)
	}
}

// TestEnterInAnAppsEditorIsANewLine checks that Enter typed into an app's
// editable document, as Notepad's "Text editor", which Windows does not
// mark as of several lines, is a new line: one set of both lines, no
// press. The same document in a browser's window, as a page's, and a
// field of one line still leave on Enter: a set, then a press.
func TestEnterInAnAppsEditorIsANewLine(t *testing.T) {
	for _, c := range []struct {
		app, role string
		want      []string
	}{
		{"Notepad", "document", []string{"set Text editor"}},
		{"msedge", "document", []string{"set Text editor", "press Text editor"}},
		{"Notepad", "textbox", []string{"set Text editor", "press Text editor"}},
	} {
		f := newFake()
		f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
			{Role: c.role, Name: "Text editor", States: []string{"editable"}, Settable: true, Ref: "doc"},
		}}
		w := Window{ID: 11, PID: 100, App: c.app, Title: "Untitled - " + c.app}
		page := &Element{Role: "document", Name: "Notes online"} // a browser's page, which the editor sits in
		f.at = func(x, y int) (Window, []*Element) {
			if IsBrowser(c.app) {
				return w, []*Element{f.tree, page, f.tree.Children[0]}
			}
			return w, []*Element{f.tree, f.tree.Children[0]}
		}
		f.bounds["doc"] = Rect{X: 120, Y: 100, W: 600, H: 400}
		f.focused = "doc" // the cursor is in the editor, as when the app opens
		cl := serveFake(t, f)
		cl.tool("start_recording", map[string]any{})
		for _, key := range []string{"t", "e", "s", "t", "enter", "x"} {
			f.person(Input{Key: key})
		}
		f.change("doc", func(e *Element) { e.Value = "test\nx" })
		f.person(Input{Key: "tab"})
		got := cl.captured(0)
		kinds := capturedKinds(got)
		if len(kinds) < len(c.want) || !slices.Equal(kinds[:len(c.want)], c.want) || len(c.want) == 1 && len(kinds) != 1 {
			t.Errorf("a %s in %s: captured %v, want %v first", c.role, c.app, kinds, c.want)
			continue
		}
		if len(c.want) == 1 && got[0].Value != "test\nx" {
			t.Errorf("the set in %s's editor is %q, want both lines", c.app, got[0].Value)
		}
	}
}

// dateForm is a window with a date field and a Save button; calendar is
// the grid a press on the field may open under it, with its 23rd.
func dateForm(f *fake, states ...string) (field, calendar *Element) {
	field = &Element{Role: "textbox", Name: "Date of Birth", Value: "01 Jan 2000", States: append([]string{"editable"}, states...), Settable: true, Ref: "dob"}
	calendar = &Element{Role: "grid", Name: "Choose Date", Ref: "cal", Children: []*Element{
		{Role: "gridcell", Name: "Choose Monday, November 23rd, 2026", Press: true, Ref: "d23"},
	}}
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		field,
		{Role: "button", Name: "Save", Press: true, Ref: "save"},
	}}
	f.bounds["dob"] = Rect{X: 120, Y: 100, W: 200, H: 20}
	f.bounds["cal"] = Rect{X: 120, Y: 125, W: 200, H: 150}
	f.bounds["d23"] = Rect{X: 130, Y: 200, W: 20, H: 20}
	f.bounds["save"] = Rect{X: 120, Y: 400, W: 60, H: 20}
	return field, calendar
}

// opensOnPress has a press on the date field open calendar under it, as
// the app does a moment after the press.
func opensOnPress(f *fake, calendar *Element) {
	opened := false
	f.at = func(x, y int) (Window, []*Element) {
		if y >= 100 && y < 120 && !opened {
			opened = true
			go func() {
				time.Sleep(150 * time.Millisecond) // the app opens it a moment after the press
				f.mu.Lock()
				defer f.mu.Unlock()
				f.tree.Children = append(f.tree.Children, calendar)
			}()
		}
		return Window{}, nil
	}
}

// TestAPressOnAFieldThatSaysItOpensIsAClick checks that a press on a
// field that says it opens something, as one whose list or calendar can
// be expanded, is a click step, which a run needs to open it, as well as
// the field entered.
func TestAPressOnAFieldThatSaysItOpensIsAClick(t *testing.T) {
	f := newFake()
	dateForm(f, "collapsed")
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "tab"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Date of Birth"}) {
		t.Errorf("captured %v, want the click that opens the field", got)
	}
}

// TestAPressOnAFieldThatOpensAPopupIsAClick checks that a press on a
// field after which a calendar, a list or a menu shows next to it is a
// click step, though the field never said it opens one; a field that
// opens nothing is only entered, as before.
func TestAPressOnAFieldThatOpensAPopupIsAClick(t *testing.T) {
	f := newFake()
	_, calendar := dateForm(f)
	opensOnPress(f, calendar)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "tab"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Date of Birth"}) {
		t.Errorf("captured %v, want the click that opened the calendar", got)
	}

	plain := newFake()
	dateForm(plain)
	pc := serveFake(t, plain)
	pc.tool("start_recording", map[string]any{})
	plain.person(Input{X: 130, Y: 105, Button: "left"})
	plain.person(Input{Key: "tab"})
	if got := capturedKinds(pc.captured(0)); len(got) != 0 {
		t.Errorf("a field that opens nothing captured %v", got)
	}
}

// TestADatePickedInACalendarIsTheFieldsValue checks that a date picked
// in the calendar a field opened is captured as a set of the field to
// the value it then holds, not as a click on one of the calendar's
// days, which a run could not find in another month.
func TestADatePickedInACalendarIsTheFieldsValue(t *testing.T) {
	f := newFake()
	field, calendar := dateForm(f)
	opensOnPress(f, calendar)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"}) // the calendar opens
	f.person(Input{X: 135, Y: 205, Button: "left"}) // the 23rd
	f.mu.Lock()
	field.Value = "23 Nov 2026"
	f.mu.Unlock()
	f.person(Input{X: 130, Y: 405, Button: "left"}) // Save
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"click Date of Birth", "set Date of Birth", "click Save"}) || got[1].Value != "23 Nov 2026" {
		t.Errorf("captured %+v, want the date set as the field's value", got)
	}
}

// TestAPressInAPopupThatSetsNothingIsAClick checks that a press in what a
// field opened that leaves the field's value as it was, as a calendar's
// "next month", is kept as the click it was.
func TestAPressInAPopupThatSetsNothingIsAClick(t *testing.T) {
	f := newFake()
	_, calendar := dateForm(f)
	opensOnPress(f, calendar)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{X: 135, Y: 205, Button: "left"})
	f.person(Input{X: 130, Y: 405, Button: "left"})
	if got := capturedKinds(c.captured(0)); !slices.Equal(got, []string{"click Date of Birth", "click Choose Monday, November 23rd, 2026", "click Save"}) {
		t.Errorf("captured %v", got)
	}
}

// typeAhead is a window with a box that suggests as it is typed into, the
// list it opens under it with option, and a Save button.
func typeAhead(f *fake, option *Element) (box, list *Element) {
	box = &Element{Role: "combobox", Name: "Subjects", States: []string{"editable"}, Settable: true, Ref: "subjects"}
	list = &Element{Role: "listbox", Name: "Subjects options", Ref: "options", Children: []*Element{option}}
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		box, list,
		{Role: "button", Name: "Save", Press: true, Ref: "save"},
	}}
	f.bounds["subjects"] = Rect{X: 120, Y: 100, W: 200, H: 20}
	f.bounds["options"] = Rect{X: 120, Y: 125, W: 200, H: 100}
	f.bounds["cs"] = Rect{X: 125, Y: 130, W: 190, H: 20}
	f.bounds["save"] = Rect{X: 120, Y: 400, W: 60, H: 20}
	return box, list
}

// TestAPickFromSuggestionsIsAChoice checks that a box typed into, then
// one of the suggestions it shows clicked, is captured as a choice of
// that suggestion in the box, not a set of what was typed, though the
// box shows nothing once it has chosen, as a page's tag picker does.
func TestAPickFromSuggestionsIsAChoice(t *testing.T) {
	f := newFake()
	typeAhead(f, &Element{Role: "option", Name: "Computer Science", Press: true, Ref: "cs"})
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "c"})
	f.person(Input{Key: "o"})
	f.person(Input{X: 130, Y: 135, Button: "left"}) // Computer Science
	f.person(Input{X: 130, Y: 405, Button: "left"}) // Save
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"click Subjects", "choose Subjects", "click Save"}) || got[1].Value != "Computer Science" {
		t.Errorf("captured %+v, want the suggestion chosen in the box", got)
	}
}

// TestASuggestionPickedWithEnterIsAChoice checks that Enter in a box that
// suggests as it is typed into chooses the suggestion its list has
// selected, captured as that choice, with no press of Enter.
func TestASuggestionPickedWithEnterIsAChoice(t *testing.T) {
	f := newFake()
	typeAhead(f, &Element{Role: "option", Name: "Computer Science", States: []string{"selected"}, Press: true, Ref: "cs"})
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "c"})
	f.person(Input{Key: "o"})
	f.person(Input{Key: "enter"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"click Subjects", "choose Subjects"}) || got[1].Value != "Computer Science" {
		t.Errorf("captured %+v, want the selected suggestion chosen", got)
	}
}

// TestAPressOnAPlainFieldIsOnlyEntered checks that a press on a field
// with nothing about it that might open something, as an account's name,
// is only entered, at once: nothing waits to see whether it opened one.
func TestAPressOnAPlainFieldIsOnlyEntered(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	start := time.Now()
	f.person(Input{X: 130, Y: 105, Button: "left"})
	if took := time.Since(start); took >= opensWithin {
		t.Errorf("a press on a plain field took %s to take", took)
	}
	f.person(Input{Key: "tab"})
	if got := c.captured(0); len(got) != 0 {
		t.Errorf("captured %+v", got)
	}
}

// TestOnlyWhatAFieldOpensCounts checks that a calendar already beside a
// date field before its press, or a window its app opens elsewhere, as an
// autofill popup, does not make the press a step: only a list or a
// calendar that shows beside it after the press counts.
func TestOnlyWhatAFieldOpensCounts(t *testing.T) {
	f := newFake()
	_, calendar := dateForm(f)
	f.tree.Children = append(f.tree.Children, calendar) // shown all along
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "tab"})
	if got := capturedKinds(c.captured(0)); len(got) != 0 {
		t.Errorf("a calendar there before the press captured %v", got)
	}

	a := newFake()
	dateForm(a)
	a.at = func(x, y int) (Window, []*Element) {
		if y >= 100 && y < 120 && len(a.windows) == 2 {
			a.windows = append(a.windows, Window{ID: 30, PID: 100, App: "notes", Title: "Autofill", Bounds: Rect{X: 800, Y: 800, W: 100, H: 50}})
		}
		return Window{}, nil
	}
	ac := serveFake(t, a)
	ac.tool("start_recording", map[string]any{})
	a.person(Input{X: 130, Y: 105, Button: "left"})
	a.person(Input{Key: "tab"})
	if got := capturedKinds(ac.captured(0)); len(got) != 0 {
		t.Errorf("a window of the app opened elsewhere captured %v", got)
	}
}

// TestEnterInASuggestingBoxWithNothingSelectedIsAPress checks that Enter
// in a box that suggests, whose list has nothing selected, as a search
// box, is what it was: the box left with what it holds, and a press of
// Enter, which may search.
func TestEnterInASuggestingBoxWithNothingSelectedIsAPress(t *testing.T) {
	f := newFake()
	box, _ := typeAhead(f, &Element{Role: "option", Name: "Computer Science", Press: true, Ref: "cs"})
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "c"})
	f.mu.Lock()
	box.Value = "co"
	f.mu.Unlock()
	f.person(Input{Key: "enter"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"click Subjects", "set Subjects", "press Subjects"}) || got[1].Value != "co" {
		t.Errorf("captured %+v, want the box set and Enter pressed", got)
	}
}

// saveAsDialog shows a Save As dialog in front of Notes, window 15, whose
// File name field holds the name of the file open now, "plan.txt", and
// answers a read at a point in that field while the dialog is open. It
// returns what closes the dialog, as Enter in its field does.
func saveAsDialog(f *fake) (closeIt func()) {
	f.showOpenDialog()
	f.dialog.Name = "Save As"
	f.dialog.Children[0].Value = "plan.txt"
	f.at = func(x, y int) (Window, []*Element) {
		if f.dialog == nil || x < 220 || x >= 420 || y < 220 || y >= 240 {
			return Window{}, nil
		}
		return f.windows[0], []*Element{f.dialog, f.dialog.Children[0]}
	}
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.dialog = nil
		f.windows = slices.DeleteFunc(f.windows, func(w Window) bool { return w.ID == 15 })
	}
}

// TestAFieldWhoseWindowClosesOnEnterKeepsWhatWasTyped checks that a field
// whose window the key that leaves it closes, as Enter in a Save As
// dialog's File name, is kept with the value read while the person typed,
// not with what it held when entered; and that when no read came after
// the last key, its set holds no value, which the draft shows as a
// problem, rather than the old name, which would save over the old file.
func TestAFieldWhoseWindowClosesOnEnterKeepsWhatWasTyped(t *testing.T) {
	for _, paused := range []bool{true, false} {
		f := newFake()
		closeIt := saveAsDialog(f)
		c := serveFake(t, f)
		c.tool("start_recording", map[string]any{})
		f.person(Input{X: 225, Y: 225, Button: "left"}) // into File name
		f.person(Input{Key: "a", Mods: commandMods()})
		f.person(Input{Key: "c"})
		f.change("filename", func(e *Element) { e.Value = "copy.txt" }) // the app took the keys
		if paused {
			time.Sleep(3 * keyTaken) // the person paused before Enter
		}
		closeIt()
		f.person(Input{Key: "enter"})
		got := c.captured(0)
		if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set File name", "press File name"}) {
			t.Fatalf("paused %v: captured %v", paused, kinds)
		}
		want := map[bool]string{true: "copy.txt", false: ""}[paused]
		if got[0].Value != want {
			t.Errorf("paused %v: the file name is kept as %q, want %q", paused, got[0].Value, want)
		}
	}
}

// TestKeysInNoFieldArePresses checks that a key pressed while the person
// is in no field is a press where the keyboard focus is, whatever it is:
// Shift+Space and Shift+Delete, which type in a field but select or
// delete outside one, as a sheet's row; the keys that move the cursor,
// which move among cells or items there; a function key and Insert, held
// with Shift or not; and a shortcut of a punctuation key.
func TestKeysInNoFieldArePresses(t *testing.T) {
	f := newFake()
	bankForm(f)
	f.focused = "save" // no field has the focus
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	keys := []Input{
		{Key: "space", Mods: []string{"shift"}}, {Key: "delete", Mods: []string{"shift"}},
		{Key: "home"}, {Key: "down", Mods: []string{"shift"}}, {Key: "pagedown"},
		{Key: "f12"}, {Key: "f10", Mods: []string{"shift"}}, {Key: "insert"},
		{Key: "=", Mods: []string{"ctrl", "shift"}},
	}
	var want []string
	for _, in := range keys {
		f.person(in)
		want = append(want, strings.Join(append(slices.Clone(in.Mods), in.Key), "+"))
	}
	var got []string
	for _, a := range c.captured(0) {
		if a.Kind != protocol.CapturedPress || a.Target.Name != "Save" {
			t.Errorf("captured %s %s, want a press on Save", a.Kind, a.Target.Name)
		}
		got = append(got, a.Value)
	}
	if !slices.Equal(got, want) {
		t.Errorf("pressed %q, want %q", got, want)
	}
}

// TestKeysThatMoveInAFieldAreNoStep checks that in a field the keys that
// move the cursor, Shift held or not, are no step and keep the person in
// it, while a function key there leaves it, its value captured, and is a
// press of its own.
func TestKeysThatMoveInAFieldAreNoStep(t *testing.T) {
	f := newFake()
	bankForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"}) // into Account Name
	f.person(Input{Key: "p"})
	for _, key := range []string{"home", "end", "left", "pageup"} {
		f.person(Input{Key: key, Mods: []string{"shift"}})
		f.person(Input{Key: key})
	}
	f.change("name", func(e *Element) { e.Value = "Payroll USD" })
	f.person(Input{Key: "f12"})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"set Account Name", "press Account Name"}) {
		t.Fatalf("captured %v", kinds)
	}
	if got[0].Value != "Payroll USD" || got[1].Value != "f12" {
		t.Errorf("captured %+v", got)
	}
}
