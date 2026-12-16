// Tests for the check before an action that may send or submit.

package desktop

import (
	"slices"
	"strings"
	"testing"
)

// TestASubmitGoesWithANoteByDefault checks the default mode: a click on a
// Save button goes, with a note asking for expect, and its data marks it
// as outward and unchecked, so Comm Head's guard can see it.
func TestASubmitGoesWithANoteByDefault(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("click_element", map[string]any{"element_token": "s1:1"})
	if r.IsError || !strings.Contains(r.text(), "may send or submit: give expect") {
		t.Errorf("click on Save answered %q", r.text())
	}
	if r.Structured["outward"] != true || r.Structured["unchecked"] != float64(1) {
		t.Errorf("marks: %v", r.Structured)
	}
	plain := c.tool("click_element", map[string]any{"element_token": "s1:2"})
	if strings.Contains(plain.text(), "may send") || plain.Structured["outward"] != nil {
		t.Errorf("a click on a text field was judged outward: %q %v", plain.text(), plain.Structured)
	}
}

// TestRequiredRefusesASubmitWithoutExpect checks the strict mode: a submit
// without expect is refused before anything is touched, and the refusal
// says how to call again. Comm Head can ask for the strict mode on one call
// with _verify, but never for a looser one.
func TestRequiredRefusesASubmitWithoutExpect(t *testing.T) {
	f := newFake()
	c := serveFakeWith(t, f, Options{Verify: VerifyRequired})
	c.read()
	r := c.tool("click_element", map[string]any{"element_token": "s1:1"})
	if !r.IsError || !strings.Contains(r.text(), "refused, nothing done") || !strings.Contains(r.text(), `"expect"`) {
		t.Errorf("a strict click on Save answered %q", r.text())
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("a refused click still did %v", got)
	}

	lax := newFake()
	c = serveFake(t, lax)
	c.read()
	if r := c.tool("click_element", map[string]any{"element_token": "s1:1", "_verify": "required"}); !r.IsError {
		t.Errorf("_verify required did not refuse: %q", r.text())
	}
	if r := c.tool("click_element", map[string]any{"element_token": "s1:1", "_verify": "off"}); !r.IsError || !strings.Contains(r.text(), "only to \"required\"") {
		t.Errorf("_verify off answered %q", r.text())
	}
}

// TestExpectIsCheckedJustBeforeActing checks that each field in expect is
// read again just before the action, by token or by name and role, and that
// any difference refuses the action with nothing done.
func TestExpectIsCheckedJustBeforeActing(t *testing.T) {
	f := newFake()
	c := serveFakeWith(t, f, Options{Verify: VerifyRequired})
	c.read()
	ok := c.tool("click_element", map[string]any{"element_token": "s1:1", "expect": []map[string]any{
		{"element_token": "s1:2", "value": "draft"},
		{"name": "bold", "role": "checkbox", "checked": true},
	}})
	if ok.IsError || !strings.HasPrefix(ok.text(), "checked 2 fields, then clicked") || ok.Structured["checked"] != float64(2) {
		t.Errorf("a click whose fields hold answered %q %v", ok.text(), ok.Structured)
	}
	if !slices.Equal(f.done(), []string{"press save"}) {
		t.Errorf("the backend did %v", f.done())
	}

	bad := c.tool("click_element", map[string]any{"element_token": "s1:1", "expect": []map[string]any{
		{"element_token": "s1:2", "value": "final"},
		{"name": "Bold", "checked": false},
		{"name": "Italic"},
	}})
	for _, want := range []string{"refused, nothing done: 3 of 3 fields", `holds "draft", not "final"`, `checkbox "Bold" is checked`, `no element "Italic"`} {
		if !bad.IsError || !strings.Contains(bad.text(), want) {
			t.Errorf("a click whose fields differ answered\n%s\nwant it to say %q", bad.text(), want)
		}
	}
	if len(f.done()) != 1 {
		t.Errorf("a refused click still did %v", f.done())
	}
}

// TestAFieldNamedOnceIsFoundWhateverTheRoleGiven checks that a field in
// expect named by a name only one element has is found even when the role
// given is another word for it, as "text field" for a textbox read from a
// picture of the screen; the role still picks one of several.
func TestAFieldNamedOnceIsFoundWhateverTheRoleGiven(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Verify: VerifyRequired})
	c.read()
	ok := c.tool("click_element", map[string]any{"element_token": "s1:1", "expect": []map[string]any{
		{"name": "bold", "role": "check box", "checked": true},
	}})
	if ok.IsError {
		t.Errorf("a click expecting a field by its one name and another word for its role answered %q", ok.text())
	}
}

// TestAnExpectedTextHoldsWhateverItsLineBreaks checks that a field read
// with its line break as "\r", as Windows' Notepad gives it, holds an
// expect of the same lines written with "\n".
func TestAnExpectedTextHoldsWhateverItsLineBreaks(t *testing.T) {
	f := newFake()
	f.tree.Children[1].Value = "line 1\rline 2"
	c := serveFakeWith(t, f, Options{Verify: VerifyRequired})
	c.read()
	r := c.tool("click_element", map[string]any{"element_token": "s1:1", "expect": []map[string]any{
		{"element_token": "s1:2", "value": "line 1\nline 2"},
	}})
	if r.IsError {
		t.Errorf("a click whose field holds the lines answered %q", r.text())
	}
}

// TestKeysThatMaySubmitAreJudged checks the keys judged outward: Enter in a
// field (it may submit the form), Ctrl+S anywhere, and a line break typed
// into a field. A plain Tab is not.
func TestKeysThatMaySubmitAreJudged(t *testing.T) {
	c := serveFake(t, newFake())
	c.read()
	for _, call := range []struct {
		tool    string
		args    map[string]any
		outward bool
	}{
		{"send_key", map[string]any{"element_token": "s1:2", "key": "enter"}, true},
		{"send_shortcut", map[string]any{"pid": 100, "keys": []string{"ctrl", "s"}}, true},
		{"type_keys", map[string]any{"element_token": "s1:2", "text": "one\ntwo"}, true},
		{"send_key", map[string]any{"element_token": "s1:2", "key": "tab"}, false},
		{"type_keys", map[string]any{"element_token": "s1:2", "text": "plain"}, false},
	} {
		r := c.tool(call.tool, call.args)
		if got := r.Structured["outward"] == true; got != call.outward {
			t.Errorf("%s %v: outward %v, want %v (%q)", call.tool, call.args, got, call.outward, r.text())
		}
	}
}

// TestUnknownCountsAsMaySubmit checks that a click at a bare point, where
// the driver cannot tell what it lands on, is judged as if it may submit:
// a missing judgment is never taken as safe.
func TestUnknownCountsAsMaySubmit(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Verify: VerifyRequired})
	if r := c.tool("click_element", map[string]any{"x": 5, "y": 5}); !r.IsError || !strings.Contains(r.text(), "refused") {
		t.Errorf("a strict click at a point answered %q", r.text())
	}
}

// TestClosingAWindowIsJudged checks that closing a window, which may save or
// discard what it holds, is judged outward.
func TestClosingAWindowIsJudged(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Verify: VerifyRequired})
	if r := c.tool("manage_window", map[string]any{"window_id": 12, "action": "close"}); !r.IsError {
		t.Errorf("a strict close answered %q", r.text())
	}
}

// TestOffJudgesNothingButSaysSo checks the off mode: nothing is held back,
// and an action that would have been judged outward is marked unjudged, so
// a reader of the record knows the check was off.
func TestOffJudgesNothingButSaysSo(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Verify: VerifyOff})
	c.read()
	r := c.tool("click_element", map[string]any{"element_token": "s1:1"})
	if r.IsError || strings.Contains(r.text(), "may send") || r.Structured["unjudged"] != true || r.Structured["outward"] != nil {
		t.Errorf("a click on Save with the check off answered %q %v", r.text(), r.Structured)
	}
}

// TestKeysAimedAtASubmitControlAreJudged checks that keys, typing or a paste
// aimed at a control that may submit are judged before anything is touched:
// when the control cannot take the focus through accessibility, the driver
// clicks it to give it the focus, and that click could send.
func TestKeysAimedAtASubmitControlAreJudged(t *testing.T) {
	f := newFake()
	f.noFocus = true
	c := serveFakeWith(t, f, Options{Verify: VerifyRequired})
	c.read()
	for tool, args := range map[string]map[string]any{
		"send_key":   {"element_token": "s1:1", "key": "tab"},
		"type_keys":  {"element_token": "s1:1", "text": "hi"},
		"paste_into": {"element_token": "s1:1", "text": "hi"},
	} {
		if r := c.tool(tool, args); !r.IsError || !strings.Contains(r.text(), "refused, nothing done") {
			t.Errorf("%s aimed at Save answered %q", tool, r.text())
		}
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("refused keys still did %v", got)
	}
}

// TestEnterWithAnyModifierAndClosingKeysAreJudged checks that an Enter in a
// field is judged whatever is held with it (Shift+Enter submits a web form
// too), as are Ctrl+J and Ctrl+M, which a terminal and many fields read as
// an Enter; and that the keys that close a window are judged as closing
// it is.
func TestEnterWithAnyModifierAndClosingKeysAreJudged(t *testing.T) {
	c := serveFake(t, newFake())
	c.read()
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"send_key", map[string]any{"element_token": "s1:2", "key": "enter", "modifiers": []string{"shift"}}},
		{"send_key", map[string]any{"element_token": "s1:2", "key": "enter", "modifiers": []string{"alt"}}},
		{"send_shortcut", map[string]any{"pid": 100, "keys": []string{"alt", "f4"}}},
		{"send_shortcut", map[string]any{"pid": 100, "keys": []string{"ctrl", "w"}}},
		{"send_shortcut", map[string]any{"pid": 100, "keys": []string{"cmd", "q"}}},
		{"send_shortcut", map[string]any{"element_token": "s1:2", "keys": []string{"ctrl", "j"}}},
		{"send_shortcut", map[string]any{"element_token": "s1:2", "keys": []string{"ctrl", "m"}}},
	} {
		if r := c.tool(call.tool, call.args); r.Structured["outward"] != true {
			t.Errorf("%s %v was not judged outward: %q", call.tool, call.args, r.text())
		}
	}
}

// TestEveryActionTakesExpect checks that the actions that are never judged
// outward still check the fields an agent gives in expect, rather than
// dropping them without a word.
func TestEveryActionTakesExpect(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	wrong := []map[string]any{{"element_token": "s1:2", "value": "final"}}
	for tool, args := range map[string]map[string]any{
		"scroll_view":    {"element_token": "s1:2", "direction": "down", "expect": wrong},
		"highlight_text": {"element_token": "s1:2", "text": "dra", "expect": wrong},
		"open_app":       {"name": "Files", "expect": wrong},
	} {
		if r := c.tool(tool, args); !r.IsError || !strings.Contains(r.text(), "refused, nothing done") {
			t.Errorf("%s with a field that differs answered %q", tool, r.text())
		}
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("refused actions still did %v", got)
	}
}

// TestMarksSurviveAFailureAfterTheAppWasTouched checks that an action that
// touched the app and then failed still gives its marks, and that a batch
// counts the marks of the step that failed: what happened must reach Comm
// Head even when the call ends in an error.
func TestMarksSurviveAFailureAfterTheAppWasTouched(t *testing.T) {
	f := newFake()
	f.noPaste = true
	c := serveFake(t, f)
	c.read()
	r := c.tool("paste_into", map[string]any{"element_token": "s1:2", "text": "lost"})
	if !r.IsError || r.Structured["route"] != "keyboard" {
		t.Errorf("a paste the field did not show answered %q %v", r.text(), r.Structured)
	}
	batch := c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{
		{"tool": "click_element", "args": map[string]any{"element_token": "s1:3"}},
		{"tool": "paste_into", "args": map[string]any{"element_token": "s1:2", "text": "lost"}},
	}})
	if !batch.IsError || batch.Structured["route"] != "keyboard" || batch.Structured["steps"] != float64(2) {
		t.Errorf("a batch whose paste failed answered %v", batch.Structured)
	}
}

// TestEnterInASpreadsheetsCellIsNoSubmit checks that Enter, pressed or
// typed as a line break, in a field that is a grid's cell, as a
// spreadsheet's, is not judged outward: it moves to the next cell. Enter
// with Ctrl held, and a field in a plain table, are still judged, as Ctrl
// with Enter may send and pages lay forms out in tables; and so is a cell
// another window lies over, whose read at its middle is not the cell.
func TestEnterInASpreadsheetsCellIsNoSubmit(t *testing.T) {
	f := newFake()
	f.tree.Children = append(f.tree.Children,
		&Element{Role: "grid", Name: "Sheet1", Children: []*Element{{Role: "textbox", Name: "A1", Settable: true, Ref: "a1"}}},
		&Element{Role: "table", Name: "Layout", Children: []*Element{{Role: "textbox", Name: "Amount", Settable: true, Ref: "amount"}}})
	f.bounds["a1"] = Rect{X: 120, Y: 400, W: 80, H: 20}
	f.bounds["amount"] = Rect{X: 120, Y: 440, W: 80, H: 20}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	tokens := map[string]string{}
	items, _ := r.Structured["items"].([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["name"] == "A1" || m["name"] == "Amount" {
			tokens[m["name"].(string)], _ = m["token"].(string)
		}
	}
	for _, call := range []struct {
		tool    string
		args    map[string]any
		outward bool
	}{
		{"send_key", map[string]any{"element_token": tokens["A1"], "key": "enter"}, false},
		{"type_keys", map[string]any{"element_token": tokens["A1"], "text": "Month\nJan"}, false},
		{"send_key", map[string]any{"element_token": tokens["A1"], "key": "enter", "modifiers": []string{"ctrl"}}, true},
		{"send_key", map[string]any{"element_token": tokens["Amount"], "key": "enter"}, true},
	} {
		r := c.tool(call.tool, call.args)
		if got := r.Structured["outward"] == true; got != call.outward {
			t.Errorf("%s %v: outward %v, want %v (%q)", call.tool, call.args, got, call.outward, r.text())
		}
	}
}

// TestALineBreakInAMultiLineEditorIsTyping checks that Enter, pressed or
// typed as a line break, in an app's multi-line editor (an editable
// document, as Notepad's, or a multi-line text box) is not judged outward:
// it starts a new line. Enter with Ctrl held, a single-line field, a box
// named for a message, and any field in a browser's window (a page's form)
// are still judged.
func TestALineBreakInAMultiLineEditorIsTyping(t *testing.T) {
	f := newFake()
	f.tree.Children = append(f.tree.Children,
		&Element{Role: "document", Name: "Text editor", States: []string{"editable"}, Settable: true, Ref: "editor"},
		&Element{Role: "textbox", Name: "Notes", States: []string{"editable", "multiline"}, Settable: true, Ref: "notes"},
		&Element{Role: "textbox", Name: "Reply", States: []string{"editable", "multiline"}, Settable: true, Ref: "reply"})
	f.browser.Children = append(f.browser.Children,
		&Element{Role: "textbox", Name: "Comments", States: []string{"editable", "multiline"}, Settable: true, Ref: "comments"})
	c := serveFake(t, f)
	tokens := map[string]string{}
	for _, pid := range []int{100, 200} {
		items, _ := c.tool("read_window", map[string]any{"pid": pid}).Structured["items"].([]any)
		for _, it := range items {
			m, _ := it.(map[string]any)
			name, _ := m["name"].(string)
			tokens[name], _ = m["token"].(string)
		}
	}
	for _, call := range []struct {
		tool    string
		args    map[string]any
		outward bool
	}{
		{"type_keys", map[string]any{"element_token": tokens["Text editor"], "text": "Dear Ada,\nThank you."}, false},
		{"send_key", map[string]any{"element_token": tokens["Text editor"], "key": "enter"}, false},
		{"type_keys", map[string]any{"element_token": tokens["Notes"], "text": "one\ntwo"}, false},
		{"send_key", map[string]any{"element_token": tokens["Text editor"], "key": "enter", "modifiers": []string{"ctrl"}}, true},
		{"type_keys", map[string]any{"element_token": tokens["Title"], "text": "one\ntwo"}, true},
		{"type_keys", map[string]any{"element_token": tokens["Reply"], "text": "one\ntwo"}, true},
		{"type_keys", map[string]any{"element_token": tokens["Comments"], "text": "one\ntwo"}, true},
	} {
		r := c.tool(call.tool, call.args)
		if got := r.Structured["outward"] == true; got != call.outward {
			t.Errorf("%s %v: outward %v, want %v (%q)", call.tool, call.args, got, call.outward, r.text())
		}
	}
}

// TestACellUnderAnotherWindowIsJudged checks that Enter in a grid's cell
// is judged when what lies at the cell's middle is another element, as a
// window over it: its grid cannot be told.
func TestACellUnderAnotherWindowIsJudged(t *testing.T) {
	f := newFake()
	cell := &Element{Role: "textbox", Name: "A1", Settable: true, Ref: "a1"}
	f.tree.Children = append(f.tree.Children, &Element{Role: "grid", Name: "Sheet1", Children: []*Element{cell}})
	f.bounds["a1"] = Rect{X: 120, Y: 400, W: 80, H: 20}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	token := ""
	items, _ := r.Structured["items"].([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["name"] == "A1" {
			token, _ = m["token"].(string)
		}
	}
	f.mu.Lock()
	f.at = func(x, y int) (Window, []*Element) {
		return f.windows[1], []*Element{{Role: "window", Name: "Other"}, {Role: "grid", Name: "Report"}, {Role: "textbox", Name: "Total"}}
	}
	f.mu.Unlock()
	if r := c.tool("send_key", map[string]any{"element_token": token, "key": "enter"}); r.Structured["outward"] != true {
		t.Errorf("Enter in a cell another window lies over: %q, want it judged", r.text())
	}
}

// TestARefusedActionLeavesTheWindowsAsTheyWere checks that an action the
// check refuses touches nothing: a browser window behind another is not
// brought to the front for an Enter the strict check refuses.
func TestARefusedActionLeavesTheWindowsAsTheyWere(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	r := c.tool("send_key", map[string]any{"window_id": 12, "key": "enter", "_verify": "required"})
	if !r.IsError || !strings.Contains(r.text(), "refused, nothing done") {
		t.Fatalf("a strict Enter with no expect answered %q", r.text())
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("a refused action still did %v", got)
	}
}

// TestAnActionThatMayFinishIsRefusedWhereCommHeadSaysSo checks _outward,
// which Comm Head sets on an agent's action that is not on its own step:
// an action the driver judges may send or submit is refused, with nothing
// done, even with expect given and whatever the mode; any other action
// goes, a turn of the wheel among them; and _outward takes no word but
// refuse.
func TestAnActionThatMayFinishIsRefusedWhereCommHeadSaysSo(t *testing.T) {
	f := newFake()
	c := serveFakeWith(t, f, Options{Verify: VerifyOff})
	c.read()
	saved := []map[string]any{{"element_token": "s1:2", "value": "draft"}}
	r := c.tool("click_element", map[string]any{"element_token": "s1:1", "_outward": "refuse", "expect": saved})
	if !r.IsError || !strings.Contains(r.text(), "refused, nothing done") || !strings.Contains(r.text(), "its own step") {
		t.Errorf("a click on Save with _outward refuse answered %q", r.text())
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("a refused click still did %v", got)
	}
	if r := c.tool("click_element", map[string]any{"element_token": "s1:3", "_outward": "refuse"}); r.IsError {
		t.Errorf("a click on Bold with _outward refuse answered %q", r.text())
	}
	if r := c.tool("scroll_view", map[string]any{"element_token": "s1:2", "direction": "down", "_outward": "refuse", "_verify": "required"}); r.IsError {
		t.Errorf("a turn of the wheel with _outward refuse answered %q", r.text())
	}
	if r := c.tool("click_element", map[string]any{"element_token": "s1:3", "_outward": "allow"}); !r.IsError || !strings.Contains(r.text(), `only to "refuse" or "hold"`) {
		t.Errorf("_outward allow answered %q", r.text())
	}
}

// TestAnActionThatMayFinishIsHeldForAPerson checks _outward "hold", which
// Comm Head sets on a chat's agent's action that a person approves first:
// an action the driver judges may send or submit is checked as any other,
// expect required and its fields read again, and then held with nothing
// done, its answer naming what it is, so Comm Head can ask the person
// about the action the driver would let go. Any other action goes.
func TestAnActionThatMayFinishIsHeldForAPerson(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	// A person approves a held action, seeing the screen, so it needs no
	// expect: an agent reading a picture cannot always name the fields.
	r := c.tool("click_element", map[string]any{"element_token": "s1:1", "_outward": "hold", "_verify": "required"})
	if held, _ := r.Structured["held"].(string); !r.IsError || !strings.Contains(held, `"Save"`) {
		t.Errorf("a held click on Save with no expect answered %q %v, want it held for the person", r.text(), r.Structured)
	}
	wrong := []map[string]any{{"element_token": "s1:2", "value": "final"}}
	r = c.tool("click_element", map[string]any{"element_token": "s1:1", "_outward": "hold", "_verify": "required", "expect": wrong})
	if !r.IsError || !strings.Contains(r.text(), `not "final"`) || r.Structured["held"] != nil {
		t.Errorf("a held click whose fields differ answered %q %v", r.text(), r.Structured)
	}
	saved := []map[string]any{{"element_token": "s1:2", "value": "draft"}}
	r = c.tool("click_element", map[string]any{"element_token": "s1:1", "_outward": "hold", "_verify": "required", "expect": saved})
	held, _ := r.Structured["held"].(string)
	if !r.IsError || !strings.Contains(r.text(), "held, nothing done") || !strings.Contains(held, `"Save"`) || r.Structured["outward"] != true {
		t.Errorf("a held click on Save answered %q %v", r.text(), r.Structured)
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("a held click still did %v", got)
	}
	if r := c.tool("click_element", map[string]any{"element_token": "s1:3", "_outward": "hold"}); r.IsError {
		t.Errorf("a click on Bold with _outward hold answered %q", r.text())
	}
}

// TestEnterInASearchBoxIsNoSubmit checks that a plain Enter in a search
// box, or in a browser's address bar, is not judged outward: it looks
// something up, and sends nothing to anyone. Enter in another field is
// still judged.
func TestEnterInASearchBoxIsNoSubmit(t *testing.T) {
	f := newFake()
	f.tree.Children = append(f.tree.Children,
		&Element{Role: "textbox", Name: "Search", States: []string{"editable"}, Settable: true, Ref: "search"},
		&Element{Role: "textbox", Name: "Address and search bar", States: []string{"editable"}, Settable: true, Ref: "address"})
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"window_id": 11})
	items, _ := r.Structured["items"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		name, _ := m["name"].(string)
		if name != "Search" && name != "Address and search bar" && name != "Title" {
			continue
		}
		pressed := c.tool("send_key", map[string]any{"element_token": m["token"], "key": "enter"})
		if got := pressed.Structured["outward"] == true; got != (name == "Title") {
			t.Errorf("Enter in %q judged outward %v: %q", name, got, pressed.text())
		}
	}
}

// TestAClickAtAPointIsJudgedByWhatIsThere checks that a click at a bare
// point is judged by the element the screen has there, as a click on that
// element is: a point on Save may submit, a point on a checkbox does not,
// so an agent that works from a picture of the screen can click.
func TestAClickAtAPointIsJudgedByWhatIsThere(t *testing.T) {
	c := serveFakeWith(t, newFake(), Options{Verify: VerifyRequired})
	if r := c.tool("click_element", map[string]any{"x": 130, "y": 65}); !r.IsError || !strings.Contains(r.text(), `button "Save"`) {
		t.Errorf("a strict click at a point on Save answered %q", r.text())
	}
	if r := c.tool("click_element", map[string]any{"x": 125, "y": 145}); r.IsError || r.Structured["outward"] == true {
		t.Errorf("a click at a point on a checkbox answered %q %v", r.text(), r.Structured)
	}
}

// TestEnterInAWindowIsJudgedByTheFieldTheKeyboardIsIn checks that Enter
// aimed at a window alone is judged by the field with the keyboard focus
// there, as an agent that works from a picture names no element: Enter
// in a search box looks something up, Enter in another field may submit.
func TestEnterInAWindowIsJudgedByTheFieldTheKeyboardIsIn(t *testing.T) {
	f := newFake()
	f.tree.Children = append(f.tree.Children,
		&Element{Role: "textbox", Name: "Search", States: []string{"editable", "focused"}, Settable: true, Ref: "search"})
	f.bounds["search"] = Rect{X: 120, Y: 200, W: 200, H: 20}
	f.focused = "search"
	c := serveFake(t, f)
	if r := c.tool("send_key", map[string]any{"window_id": 11, "key": "enter"}); r.IsError || r.Structured["outward"] == true {
		t.Errorf("Enter in a window whose search box has the keyboard answered %q %v", r.text(), r.Structured)
	}
	f.mu.Lock()
	f.focused = "title"
	f.mu.Unlock()
	if r := c.tool("send_key", map[string]any{"window_id": 11, "key": "enter"}); r.Structured["outward"] != true {
		t.Errorf("Enter in a window whose Title field has the keyboard was not judged outward: %q", r.text())
	}
}

// TestEnterUnderAnotherWindowIsJudgedByTheFocusedField checks that Enter
// aimed at a window is judged by its focused field even when another
// window lies over that field, as OpenSkydive's own island over a
// browser's address bar: a read at the field's place finds the island,
// and the window's own read still says which field has the keyboard.
func TestEnterUnderAnotherWindowIsJudgedByTheFocusedField(t *testing.T) {
	f := newFake()
	f.tree.Children = append(f.tree.Children,
		&Element{Role: "textbox", Name: "Address and search bar", States: []string{"editable", "focused"}, Settable: true, Ref: "bar"})
	f.bounds["bar"] = Rect{X: 120, Y: 200, W: 200, H: 20}
	f.focused = "bar"
	f.at = func(x, y int) (Window, []*Element) {
		island := Window{ID: 99, Title: "OpenSkydive", App: "OpenSkydive"}
		return island, []*Element{{Role: "window", Name: "OpenSkydive"}, {Role: "document", Name: "OpenSkydive"}}
	}
	c := serveFakeWith(t, f, Options{Verify: VerifyRequired})
	if r := c.tool("send_key", map[string]any{"window_id": 11, "key": "enter"}); r.IsError || r.Structured["outward"] == true {
		t.Errorf("Enter in a window whose address bar has the keyboard, under another window, answered %q %v", r.text(), r.Structured)
	}
}
