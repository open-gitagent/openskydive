// Tests for how each kind of step becomes calls to the driver: its tool
// and arguments, its expect and after checks, and waiting for a target.

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// formAndDialog is a form with a title field and a Go button, behind an
// Open dialog whose File name field has the focus.
func formAndDialog() *pretend {
	return newPretend(
		win(2, "notes", "Open",
			&item{Token: "*", Role: "textbox", Name: "Folder"},
			&item{Token: "*", Role: "textbox", Name: "File name", States: []string{"focused"}}),
		win(1, "notes", "Form",
			&item{Token: "*", Role: "textbox", Name: "Title"},
			&item{Token: "*", Role: "button", Name: "Go"}),
	)
}

// TestEachStepBecomesItsTool plays one step of each kind that acts and
// checks the tool and arguments each becomes: open_app; a set by value,
// keys (over the field's text, selected first) or path (into the
// dialog's focused field); a left double click,
// a right click and a triple click; one key on an element, and a shortcut
// on a window.
func TestEachStepBecomesItsTool(t *testing.T) {
	f := formAndDialog()
	s := run(t, f, workflow(`
  - {id: open, action: Open notes., open: {app: Notes, urls: ["https://example.com"]}}
  - {id: by-value, action: Set the title., set: {window: Form, role: textbox, name: Title, value: Report}}
  - {id: by-keys, action: Type more., set: {window: Form, name: Title, value: More, by: keys}}
  - {id: by-path, action: Pick the file., set: {window: Open, value: 'C:\files\a.txt', by: path}}
  - {id: double, action: Double click Go., click: {window: Form, role: button, name: Go, count: 2}}
  - {id: right, action: Right click Go., click: {window: Form, name: Go, button: right}}
  - {id: triple, action: Triple click Go., click: {window: Form, name: Go, count: 3}}
  - {id: key, action: Press enter., press: {window: Form, role: textbox, name: Title, keys: enter}}
  - {id: shortcut, action: Save., press: {window: Form, keys: ctrl+s}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{
		"open_app name=Notes urls=[https://example.com]",
		`fill_field "Title" value=Report`,
		`send_shortcut "Title" keys=[ctrl+a]`,
		`type_keys "Title" text=More`,
		`fill_file_path "File name" path=C:\files\a.txt`,
		`double_click_element "Go"`,
		`click_element "Go" button=right`,
		`click_element "Go" count=3`,
		`send_key "Title" key=enter`,
		`send_shortcut window "Form" keys=[ctrl+s]`,
	})
}

// submitForm is a form whose Submit button saves what it holds; its Status
// shows Saved once it has.
func submitForm() *pretend {
	return newPretend(win(1, "app", "Form",
		&item{Role: "heading", Name: "Payment"},
		&item{Token: "*", Role: "textbox", Name: "Payee"},
		&item{Token: "*", Role: "checkbox", Name: "Agree"},
		&item{Token: "*", Role: "button", Name: "Submit"},
		&item{Role: "text", Name: "Status"}))
}

// submitStep is a click on Submit, expecting the payee Ada and the box
// ticked, with an after check that the status shows Saved.
const submitStep = `
  - id: submit
    action: Submit the payment.
    click: {window: Form, role: button, name: Submit}
    expect:
      - {role: heading, name: Payment}
      - {role: textbox, name: Payee, value: Ada}
      - {name: Agree, checked: true}
    after:
      - {role: text, name: Status, value: Saved}
    timeout: 200ms
`

// TestExpectGoesWithTheAction checks that a click's expect checks are
// judged first, then sent with it for the driver to read again: each by
// the token of the read it was judged on, a label without one by its name
// and role. Its after check is then waited for until the screen shows it.
func TestExpectGoesWithTheAction(t *testing.T) {
	f := submitForm()
	f.element("Form", "Payee").Value = "Ada"
	f.element("Form", "Agree").States = []string{"checked"}
	reads := 0
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "read_window" && len(f.acts) == 1 { // the status shows Saved on the third read after the click
			if reads++; reads == 3 {
				f.element("Form", "Status").Value = "Saved"
			}
		}
		return nil, nil
	}
	s := run(t, f, workflow(submitStep), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`click_element "Submit" expect[Payment; Payee=Ada; Agree checked=true]`})
}

// TestAnExpectedTextHoldsWhateverItsLineBreaks checks that a field holding
// two lines passes a check of the same two lines, though the field reads
// its line break as "\r", as Windows' Notepad does, and the check was
// recorded with "\n".
func TestAnExpectedTextHoldsWhateverItsLineBreaks(t *testing.T) {
	f := newPretend(win(1, "app", "Notes",
		&item{Token: "*", Role: "document", Name: "Text editor", Value: "line 1\rline 2"},
		&item{Token: "*", Role: "button", Name: "Done"},
	))
	s := run(t, f, workflow(`
  - id: done
    action: Finish the note.
    click: {window: Notes, role: button, name: Done}
    expect:
      - {role: document, name: Text editor, value: "line 1\nline 2"}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
}

// TestAnExpectWithAnIDIsNotSentByName checks that an expect check on an
// element with no token, which has an id, goes to the driver by neither:
// the driver would find the look-alikes by name and refuse the action,
// while the runner has already judged the one with the id itself.
func TestAnExpectWithAnIDIsNotSentByName(t *testing.T) {
	f := newPretend(win(1, "app", "Form",
		&item{Role: "text", Name: "Total", ID: "net", Value: "10"},
		&item{Role: "text", Name: "Total", ID: "gross", Value: "12"},
		&item{Token: "*", Role: "button", Name: "Next"},
	))
	run(t, f, workflow(`
  - id: next
    action: Go on.
    click: {window: Form, name: Next}
    expect:
      - {role: text, name: Total, id: gross, value: "12"}
`), nil, nil)
	same(t, "actions", f.done(), []string{`click_element "Next"`})
}

// TestAnExpectThatDoesNotHoldFailsTheStepUnsent checks that a click whose
// expect check does not hold is read again, five more times, then fails
// its step, saying which check and why, with nothing clicked; the screen is
// looked at once more for what it showed then.
func TestAnExpectThatDoesNotHoldFailsTheStepUnsent(t *testing.T) {
	f := submitForm()
	f.element("Form", "Agree").States = []string{"checked"}
	s := run(t, f, workflow(submitStep), nil, nil)
	same(t, "events", s.lines(), []string{"step_started submit", `step_failed submit: expect 2: textbox "Payee" in window "Form" holds "", not "Ada"`})
	if n := f.count("click_element"); n != 0 {
		t.Errorf("clicked %d times", n)
	}
	if n := f.count("find_windows"); n != 1+rereads+1 {
		t.Errorf("the screen was looked at %d times; want %d", n, 1+rereads+1)
	}
}

// TestTheDriversCheckRefusingAnActionFailsTheStep checks that when a field
// changes between the runner's read and the click, the driver's own check
// refuses the click, and the step fails with the driver's words, the click
// never sent again.
func TestTheDriversCheckRefusingAnActionFailsTheStep(t *testing.T) {
	f := submitForm()
	f.element("Form", "Payee").Value = "Ada"
	f.element("Form", "Agree").States = []string{"checked"}
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			f.element("Form", "Payee").Value = "Eve"
		}
		return nil, nil
	}
	s := run(t, f, workflow(submitStep), nil, nil)
	same(t, "events", s.lines(), []string{"step_started submit", `step_failed submit: click_element: refused, nothing done: Payee holds "Eve", not "Ada"`})
	if n := f.count("click_element"); n != 1 || len(f.done()) != 0 {
		t.Errorf("sent the click %d times, done %v; want once, refused", n, f.done())
	}
}

// TestAnAfterCheckThatNeverHoldsFailsTheStep checks that a step whose
// after check does not hold within its timeout fails, saying what the
// screen showed, once it has acted.
func TestAnAfterCheckThatNeverHoldsFailsTheStep(t *testing.T) {
	f := submitForm()
	f.element("Form", "Payee").Value = "Ada"
	f.element("Form", "Agree").States = []string{"checked"}
	s := run(t, f, workflow(submitStep), nil, nil)
	same(t, "events", s.lines(), []string{"step_started submit", `step_failed submit: waited 200ms: after 1: text "Status" in window "Form" holds "", not "Saved"`})
	if len(f.done()) != 1 {
		t.Errorf("actions %v; want the click once", f.done())
	}
}

// TestARetryLooksAgainForATargetNotYetShown checks that a step whose
// target is not on the screen looks again as its retry says, and plays
// once the target shows, where without a retry it fails; and that a step
// that acted is never played again, even when its after check fails.
func TestARetryLooksAgainForATargetNotYetShown(t *testing.T) {
	slow := func() *pretend {
		f := newPretend(win(1, "app", "Form"))
		looks := 0
		f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
			if tool == "find_windows" {
				if looks++; looks == 10 {
					f.windows[0].items = append(f.windows[0].items, &item{Token: "*", Role: "button", Name: "Save", Parent: -1})
				}
			}
			return nil, nil
		}
		return f
	}
	click := "  - id: save\n    action: Save.\n    click: {window: Form, role: button, name: Save}\n"
	if s := run(t, slow(), workflow(click), nil, nil); s.outcome != protocol.OutcomeFailed {
		t.Errorf("with no retry: ended %s, %q; want failed, as the button shows late", s.outcome, s.why)
	}
	f := slow()
	if s := run(t, f, workflow(click+"    retry: {times: 3, every: 10ms}\n"), nil, nil); s.outcome != protocol.OutcomeDone {
		t.Errorf("with a retry: ended %s, %q", s.outcome, s.why)
	}
	same(t, "with a retry, the actions", f.done(), []string{`click_element "Save"`})

	g := newPretend(win(1, "app", "Form", &item{Token: "*", Role: "button", Name: "Save"}))
	s := run(t, g, workflow(click+"    after: [{role: text, name: Saved}]\n    timeout: 50ms\n    retry: {times: 3, every: 10ms}\n"), nil, nil)
	if s.outcome != protocol.OutcomeFailed {
		t.Errorf("an after check that fails: ended %s", s.outcome)
	}
	same(t, "an after check that fails, the actions", g.done(), []string{`click_element "Save"`})
}

// TestATargetIsFoundWithinItsContainers checks that a target naming the
// containers it sits in, outermost first, is found only within them: of
// two "Select" radios, one in each popup, the one in the popup named, a
// popup recorded as a window found as the page's dialog, and none when no
// such container shows.
func TestATargetIsFoundWithinItsContainers(t *testing.T) {
	screen := func() *pretend {
		return newPretend(win(1, "browser", "Create Bank Account",
			&item{Role: "dialog", Name: "Search and Select: Country", Depth: 0},
			&item{Role: "table", Name: "Results", Depth: 1},
			&item{Token: "*", Role: "radio", Name: "Select", Depth: 2},
			&item{Role: "dialog", Name: "Search and Select: Bank Name", Depth: 0},
			&item{Role: "table", Name: "Results", Depth: 1},
			&item{Token: "*", Role: "radio", Name: "Select", Value: "bank", Depth: 2}))
	}
	pickIn := func(in string) string {
		return workflow(`
  - id: pick
    action: Pick the bank.
    click: {window: Create Bank Account, in: ` + in + `, role: radio, name: Select}
`)
	}
	f := screen()
	var clicked *item
	f.acted = func(_ string, el *item) { clicked = el }
	if s := run(t, f, pickIn(`[{role: dialog, name: "Search and Select: Bank Name"}, {role: table, name: Results}]`), nil, nil); s.outcome != protocol.OutcomeDone {
		t.Errorf("within the Bank Name popup: ended %s, %q", s.outcome, s.why)
	}
	if clicked == nil || clicked.Value != "bank" {
		t.Errorf("clicked %+v, not the radio in the Bank Name popup", clicked)
	}
	// Recorded through accessibility, a popup is a window and a labelled
	// part a group, where the page's own read says dialog and region:
	// each is found as the other.
	clicked = nil
	f = screen()
	f.acted = func(_ string, el *item) { clicked = el }
	if s := run(t, f, pickIn(`[{role: window, name: "Search and Select: Bank Name"}, {role: table, name: Results}]`), nil, nil); s.outcome != protocol.OutcomeDone || clicked == nil || clicked.Value != "bank" {
		t.Errorf("within the popup named as a window: ended %s, %q, clicked %+v", s.outcome, s.why, clicked)
	}
	s := run(t, screen(), pickIn(`[{role: dialog, name: "Search and Select: Branch"}]`), nil, nil)
	if lines := strings.Join(s.lines(), "\n"); s.outcome != protocol.OutcomeFailed || !strings.Contains(lines, `no radio "Select" in dialog "Search and Select: Branch"`) {
		t.Errorf("within a popup not shown: ended %s:\n%s", s.outcome, lines)
	}
}

// TestAnIfOnTheScreenPlaysByWhatTheScreenShows checks that an if whose
// condition is an element on the screen plays its then when the element
// shows, once or more, its else when it does not within the step's
// timeout, and the other way round with gone.
func TestAnIfOnTheScreenPlaysByWhatTheScreenShows(t *testing.T) {
	cases := []struct {
		name   string
		listed bool
		gone   string
		want   string
	}{
		{"shown", true, "", `click_element "Yes"`},
		{"not shown", false, "", `click_element "No"`},
		{"gone, not shown", false, ", gone: true", `click_element "Yes"`},
		{"gone, shown", true, ", gone: true", `click_element "No"`},
		{"shown twice", true, "", `click_element "Yes"`},
		{"gone, shown twice", true, ", gone: true", `click_element "No"`},
	}
	for _, tc := range cases {
		items := []*item{{Token: "*", Role: "button", Name: "Yes"}, {Token: "*", Role: "button", Name: "No"}}
		if tc.listed {
			items = append(items, &item{Role: "text", Name: "Operating USD"})
		}
		if strings.HasSuffix(tc.name, "twice") {
			items = append(items, &item{Role: "text", Name: "Operating USD"})
		}
		f := newPretend(win(1, "app", "Accounts", items...))
		s := run(t, f, workflow(`
  - id: listed
    action: Answer by whether the list shows the account.
    if:
      shows: {window: Accounts, role: text, name: Operating USD`+tc.gone+`}
      then:
        - {id: "yes", action: "Yes.", click: {window: Accounts, role: button, name: "Yes"}}
      else:
        - {id: "no", action: "No.", click: {window: Accounts, role: button, name: "No"}}
    timeout: 300ms
`), nil, nil)
		if s.outcome != protocol.OutcomeDone {
			t.Errorf("%s: ended %s, %q", tc.name, s.outcome, s.why)
		}
		same(t, tc.name, f.done(), []string{tc.want})
	}
}

// TestWaitForWaitsForItsTargetToShowOrGo checks wait_for on an element and
// on a window, showing and going: it waits until the screen changes,
// letting the driver wait within its read for an element. A target that
// never comes fails the step once its timeout has passed.
func TestWaitForWaitsForItsTargetToShowOrGo(t *testing.T) {
	cases := []struct {
		name, target string
		change       func(f *pretend)
	}{
		{"an element shows", "{window: Form, role: text, name: Done}", func(f *pretend) {
			f.windows[0].items = append(f.windows[0].items, &item{Role: "text", Name: "Done", Parent: -1})
		}},
		{"an element goes", "{window: Form, name: Busy, gone: true}", func(f *pretend) { f.windows[0].items = nil }},
		{"a window shows", "{window: Report}", func(f *pretend) { f.windows = append(f.windows, win(2, "app", "Report")) }},
		{"a window goes", "{app: app, gone: true}", func(f *pretend) { f.windows = nil }},
		{"nothing changes", "{window: Form, name: Done}", func(*pretend) {}},
	}
	for _, tc := range cases {
		f := newPretend(win(1, "app", "Form", &item{Role: "text", Name: "Busy"}))
		looks := 0
		var waits []string
		f.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
			switch {
			case tool == "find_windows":
				if looks++; looks == 3 {
					tc.change(f)
				}
			case tool == "read_window" && a["wait"] != nil:
				waits = append(waits, fmt.Sprintf("%v %v %v", a["query"], a["wait"], a["gone"]))
			}
			return nil, nil
		}
		s := run(t, f, workflow("  - id: wait\n    action: Wait.\n    wait_for: "+tc.target+"\n    timeout: 300ms\n"), nil, nil)
		switch {
		case tc.name == "nothing changes":
			same(t, tc.name, s.lines(), []string{"step_started wait", `step_failed wait: waited 300ms: no element "Done" in window "Form"`})
		case s.outcome != protocol.OutcomeDone || looks < 3:
			t.Errorf("%s: ended %s, %q after looking %d times", tc.name, s.outcome, s.why, looks)
		}
		if tc.name == "an element goes" && (len(waits) == 0 || waits[0] != "Busy 1 true") {
			t.Errorf("%s: the driver was asked to wait with %v; want query Busy, 1 second, gone", tc.name, waits)
		}
	}
}

// TestAFindKeepsWhatAnElementShows checks that a find keeps a field's
// value, and a text's or a cell's own words, which it shows as its name.
func TestAFindKeepsWhatAnElementShows(t *testing.T) {
	f := newPretend(win(1, "app", "Form",
		&item{Token: "*", Role: "textbox", Name: "Code"},
		&item{Role: "text", Name: "Reference", Value: "REQ-1"},
		&item{Role: "cell", Name: "REQ-2"}))
	run(t, f, workflow(`
  - {id: ref, action: Keep the reference., find: {window: Form, role: text, name: Reference, capture: ref}}
  - {id: cell, action: Keep the cell., find: {window: Form, role: cell, name: REQ-2, capture: cell}}
  - {id: type, action: Type both., set: {window: Form, name: Code, value: "${{ captured.ref }}/${{ captured.cell }}"}}
`), nil, nil)
	same(t, "actions", f.done(), []string{`fill_field "Code" value=REQ-1/REQ-2`})
}

// TestAClickNamedByARowsValueClicksEachRowsOwn checks that a click whose
// element is named by a row's column clicks, in each row, the element
// named by that row's value.
func TestAClickNamedByARowsValueClicksEachRowsOwn(t *testing.T) {
	f := newPretend(win(1, "msedge", "demosite",
		&item{Token: "*", Role: "radio", Name: "Male"},
		&item{Token: "*", Role: "radio", Name: "Female"},
		&item{Token: "*", Role: "radio", Name: "Other"}))
	s := run(t, f, `name: Test
system: windows
inputs:
  - {name: rows, type: rows, columns: [gender]}
steps:
  - id: each
    action: For each row.
    for_each:
      rows: rows
      steps:
        - {id: gender, action: Click the row's gender., click: {window: demosite, role: radio, name: "${{ row.gender }}"}}
`, nil, []map[string]string{{"gender": "Female"}, {"gender": "Other"}, {"gender": "Male"}})
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`click_element "Female"`, `click_element "Other"`, `click_element "Male"`})
}

// TestAClickWaitsForItsElementToTakeItsPlace checks that a click the
// driver refused because its element has no place on the screen yet, as
// a button a page shrinks to nothing for a few seconds, is sent again
// once the element has one, nothing pressed meanwhile; and that one which
// never takes a place fails the step with the driver's word.
func TestAClickWaitsForItsElementToTakeItsPlace(t *testing.T) {
	refusals := 3
	f := formAndDialog()
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" && refusals > 0 {
			refusals--
			return answer(`element s1:2 is out of view: scroll it into view and read the window again`, nil, true), nil
		}
		return nil, nil
	}
	goStep := workflow(`
  - {id: go, action: Press Go., click: {window: Form, role: button, name: Go}}
`)
	s := run(t, f, goStep, nil, nil)
	if s.outcome != protocol.OutcomeDone || refusals != 0 {
		t.Fatalf("ended %s, %q, with %d refusals left", s.outcome, s.why, refusals)
	}
	same(t, "actions", f.done(), []string{`click_element "Go"`})

	refusals = 1 << 30
	f = formAndDialog()
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			return answer(`element s1:2 is out of view: scroll it into view and read the window again`, nil, true), nil
		}
		return nil, nil
	}
	if s := run(t, f, goStep, nil, nil); s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "out of view") {
		t.Errorf("an element never placed: ended %s, %q", s.outcome, s.why)
	}
}

// TestAStepLooksThroughALongPageForItsRow checks that a step whose element
// sits in a row past where the driver's usual read stops, as a grid low on
// a long page of documentation, is found by reading the whole window once
// more, asking for as many lines as a page gives.
func TestAStepLooksThroughALongPageForItsRow(t *testing.T) {
	items := []*item{{Role: "heading", Name: "Data grid"}}
	for _, name := range []string{"Jon", "Cersei", "Arya"} {
		items = append(items, &item{Role: "row", Depth: 1},
			&item{Token: "*", Role: "checkbox", Name: "Select row", Depth: 2},
			&item{Role: "cell", Name: name, Depth: 2})
	}
	f := newPretend(win(1, "browser", "Grid", items...))
	f.limit = 5
	var ticked *item
	f.acted = func(_ string, el *item) { ticked = el }
	s := run(t, f, workflow(`
  - {id: tick, action: Tick Arya's row., click: {window: Grid, role: checkbox, name: Select row, row: [Arya]}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`click_element "Select row"`})
	if ticked != items[8] {
		t.Errorf("ticked %+v, want Arya's box", ticked)
	}
}

// TestASearchBoxIsFoundWhateverRoleItHasYet checks that a step recorded
// on a search box that read as a combo box, once its page had turned it
// into one with suggestions, finds the box while it still reads as a plain
// search box, as a page does before the box is first entered; and that a
// plain text box named alike is not taken for it.
func TestASearchBoxIsFoundWhateverRoleItHasYet(t *testing.T) {
	f := newPretend(win(1, "browser", "Wikipedia", &item{Token: "*", Role: "searchbox", Name: "Search Wikipedia", States: []string{"editable"}}))
	f.acted = func(tool string, el *item) {
		if tool == "send_shortcut" {
			el.Value = ""
		}
	}
	s := run(t, f, workflow(`
  - {id: search, action: Search., set: {window: Wikipedia, role: combobox, name: Search Wikipedia, value: Alan Turing}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	// Typed too, as a combo box's suggestions show only for keys.
	same(t, "actions", f.done(), []string{`fill_field "Search Wikipedia" value=Alan Turing`, `send_shortcut "Search Wikipedia" keys=[ctrl+a]`,
		`type_keys "Search Wikipedia" text=Alan Turing`})

	// A plain text box named alike, as a header's search button, is not
	// taken for the combo box not shown yet.
	f = newPretend(win(1, "browser", "React", &item{Token: "*", Role: "textbox", Name: "Search"}))
	if s := run(t, f, workflow(`
  - {id: search, action: Search., set: {window: React, role: combobox, name: Search, value: useState}}
`), nil, nil); s.outcome != protocol.OutcomeFailed || len(f.done()) != 0 {
		t.Errorf("a text box was taken for the combo box: ended %s, did %v", s.outcome, f.done())
	}
}

// TestAFieldThePageReplacesIsFoundAgain checks that a set whose field the
// page swaps for another once it is entered, as a search box for the
// input of the overlay it opens, carries on in the field now in its
// place: the one of the same role and name that has the focus. A field
// gone with nothing in its place still fails the step.
func TestAFieldThePageReplacesIsFoundAgain(t *testing.T) {
	box := &item{Token: "*", Role: "combobox", Name: "Search Wikipedia", Placeholder: "Search Wikipedia", States: []string{"editable"}}
	page := win(1, "browser", "Wikipedia", &item{Role: "heading", Name: "Main Page"}, box)
	f := newPretend(page)
	f.acted = func(tool string, el *item) {
		switch {
		case el == box:
			// Entered, the box is swapped for the overlay's, empty.
			page.items[1] = &item{Token: "*", Role: "combobox", Name: "Search Wikipedia", Placeholder: "Search Wikipedia",
				States: []string{"editable", "focused"}, Parent: -1}
		case tool == "type_keys":
			page.items = append(page.items, &item{Token: "*", Role: "option", Name: "Alan Turing English mathematician", Parent: -1})
		}
	}
	s := run(t, f, workflow(`
  - {id: search, action: Search., set: {window: Wikipedia, role: combobox, name: Search Wikipedia, value: Alan Turing}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q; did %v", s.outcome, s.why, f.done())
	}
	same(t, "actions", f.done(), []string{`fill_field "Search Wikipedia" value=Alan Turing`, `send_shortcut "Search Wikipedia" keys=[ctrl+a]`,
		`type_keys "Search Wikipedia" text=Alan Turing`, `click_element "Alan Turing English mathematician"`})
	if page.items[1] == box {
		t.Error("the page kept the box it swaps")
	}

	// Gone, with no field like it in its place: the step fails.
	box = &item{Token: "*", Role: "combobox", Name: "Search Wikipedia", States: []string{"editable"}}
	page = win(1, "browser", "Wikipedia", &item{Role: "heading", Name: "Main Page"}, box)
	f = newPretend(page)
	f.acted = func(_ string, el *item) {
		if el == box {
			page.items = page.items[:1]
		}
	}
	if s := run(t, f, workflow(`
  - {id: search, action: Search., set: {window: Wikipedia, role: combobox, name: Search Wikipedia, value: Alan Turing}}
`), nil, nil); s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "gone") {
		t.Errorf("a field gone for good: ended %s, %q", s.outcome, s.why)
	}
}

// TestATimeIsPutAsItsFieldWritesIt checks that a 24-hour time a row gives,
// as "14:30", is put in a field that shows 12-hour time as 12-hour time,
// "2:30 PM", and never as "14:30 AM" when the step wrote the sample's AM
// after it; and that a field showing 24-hour time takes it as it is.
func TestATimeIsPutAsItsFieldWritesIt(t *testing.T) {
	for _, c := range []struct{ shows, value, want string }{
		{"November 30, 2026 3:05 PM", "November 30, 2026 ${{ row.time }} AM", "November 30, 2026 2:30 PM"},
		{"3:05 PM", "${{ row.time }}", "2:30 PM"},
		{"", "${{ row.time }} AM", "2:30 PM"},
		{"15:05", "${{ row.time }}", "14:30"},
	} {
		f := newPretend(win(1, "browser", "Picker", &item{Token: "*", Role: "textbox", Name: "Time", Value: c.shows, States: []string{"editable"}}))
		s := run(t, f, workflow(`
  - id: each
    action: For each row.
    for_each:
      rows: rows
      steps:
      - {id: time, action: Put the time., set: {window: Picker, role: textbox, name: Time, value: "`+c.value+`"}}
`)+"inputs:\n- {name: rows, type: rows, columns: [time]}\n", nil, []map[string]string{{"time": "14:30"}})
		if s.outcome != protocol.OutcomeDone {
			t.Errorf("%q in a field showing %q: ended %s, %q", c.value, c.shows, s.outcome, s.why)
			continue
		}
		same(t, "actions", f.done(), []string{`fill_field "Time" value=` + c.want})
	}
}

// virtualList is a window of a list that keeps in the page only the rows
// in its view, five, and one either side, read offscreen: each row is
// named with its place ("20 of 40") and has a Pick button. A notch of the
// wheel over it, down or up, moves its view by a row.
func virtualList() (*pretend, *screen) {
	page := win(1, "browser", "People")
	f := newPretend(page)
	top := 0
	draw := func() {
		page.items = []*item{{Role: "list", Name: "People", Parent: -1}}
		for i := max(top-1, 0); i <= min(top+5, 39); i++ {
			at := len(page.items)
			row := &item{Token: "*", Role: "listitem", Name: fmt.Sprintf("Person %04d %d of 40", i+1, i+1), Depth: 1, Parent: 0}
			if i < top || i >= top+5 {
				row.States = []string{"offscreen"}
			}
			page.items = append(page.items, row,
				&item{Role: "text", Name: fmt.Sprintf("Person %04d", i+1), Depth: 2, Parent: at},
				&item{Role: "text", Name: fmt.Sprintf("%d of 40", i+1), Depth: 2, Parent: at},
				&item{Token: "*", Role: "button", Name: "Pick", Depth: 2, Parent: at})
		}
	}
	draw()
	way := ""
	f.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
		way, _ = a["direction"].(string)
		return nil, nil
	}
	f.scrolled = func() {
		if way == "down" {
			top = min(top+1, 35)
		} else {
			top = max(top-1, 0)
		}
		draw()
	}
	return f, page
}

// TestAListIsScrolledToFindItsRow checks that a step whose row is not in
// the page, as a virtualized list keeps only the rows in its view, turns
// the wheel over the list a notch at a time until the row shows in its
// view, down then up; that a row named with its place ("20 of 40") is
// found by its name without it; and that a row the list never shows
// fails the step once the list has gone both ways.
func TestAListIsScrolledToFindItsRow(t *testing.T) {
	f, page := virtualList()
	picked := ""
	f.acted = func(tool string, el *item) {
		if tool == "click_element" {
			picked = page.items[el.Parent].Name
		}
	}
	s := run(t, f, workflow(`
  - {id: pick, action: Pick the person., click: {window: People, role: button, name: Pick, row: [Person 0020]}}
  - {id: shows, action: The person shows., wait_for: {window: People, role: listitem, name: Person 0012}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	if got := f.count("scroll_view"); got < 15 {
		t.Errorf("scrolled %d notches, want the wheel to have turned to the row", got)
	}
	if picked != "Person 0020 20 of 40" {
		t.Errorf("picked in the row %q", picked)
	}

	f, _ = virtualList()
	if s := run(t, f, workflow(`
  - {id: pick, action: Pick the person., click: {window: People, role: button, name: Pick, row: [Person 0099]}}
`), nil, nil); s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "Person 0099") {
		t.Errorf("a row never shown: ended %s, %q", s.outcome, s.why)
	}
}

// TestADateOfSectionsIsTypedASectionAtATime checks that a set on a field
// made of sections, a group of spin buttons for month, day and year as a
// design system's date picker draws one, types each part of the value in
// its own section, in order, never filling the group, and reads the
// group back as the whole date.
func TestADateOfSectionsIsTypedASectionAtATime(t *testing.T) {
	group := &item{Token: "*", Role: "group", Name: "Date of birth", States: []string{"editable"}}
	parts := []*item{
		{Token: "*", Role: "spinbutton", Name: "Month", Depth: 1, States: []string{"editable"}},
		{Token: "*", Role: "spinbutton", Name: "Day", Depth: 1, States: []string{"editable"}},
		{Token: "*", Role: "spinbutton", Name: "Year", Depth: 1, States: []string{"editable"}},
	}
	f := newPretend(win(1, "browser", "Details", &item{Role: "heading", Name: "Your details"}, group, parts[0], parts[1], parts[2],
		&item{Token: "*", Role: "button", Name: "Save"}))
	f.acted = func(tool string, el *item) {
		if tool == "type_keys" {
			group.Value = parts[0].Value + "/" + parts[1].Value + "/" + parts[2].Value
		}
	}
	s := run(t, f, workflow(`
  - {id: dob, action: Put the date., set: {window: Details, role: group, name: Date of birth, value: 02/03/2001}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q; did %v", s.outcome, s.why, f.done())
	}
	same(t, "actions", f.done(), []string{`type_keys "Month" text=02`, `type_keys "Day" text=03`, `type_keys "Year" text=2001`})
}

// TestASetByEndTypesAtTheEnd checks that a set by end, text added to a
// rich-text editor, is typed into the field as it is, a line break a new
// line, with nothing selected first, so the field's text and formatting
// stay.
func TestASetByEndTypesAtTheEnd(t *testing.T) {
	f := newPretend(win(1, "browser", "Notes", &item{Token: "*", Role: "textbox", Name: "Notes", Value: "To do:", States: []string{"editable"}}))
	s := run(t, f, workflow(`
  - {id: add, action: Add a line., set: {window: Notes, role: textbox, name: Notes, value: "\nCall the bank", by: end}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{"type_keys \"Notes\" text=\nCall the bank"})
}

// TestAProgressCheckHoldsOnceItsValueIsReached checks that a check on a
// progress bar's value holds once the bar has reached it, as a bar that
// moves faster than the screen is read may never be read at the value
// itself (60, then 80, for 75); and that it does not hold before.
func TestAProgressCheckHoldsOnceItsValueIsReached(t *testing.T) {
	bar := &item{Role: "progressbar", Name: "Upload", Value: "0"}
	f := newPretend(win(1, "app", "Upload", &item{Token: "*", Role: "button", Name: "Start"}, bar, &item{Token: "*", Role: "button", Name: "Stop"}))
	reads := 0
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "read_window" {
			reads++
			bar.Value = strconv.Itoa(min(reads*20, 100))
		}
		return nil, nil
	}
	var stoppedAt string
	f.acted = func(_ string, el *item) {
		if el.Name == "Stop" {
			stoppedAt = bar.Value
		}
	}
	s := run(t, f, workflow(`
  - {id: start, action: Start., click: {window: Upload, role: button, name: Start}, after: [{role: progressbar, name: Upload, value: "75"}], timeout: 5s}
  - {id: stop, action: Stop., click: {window: Upload, role: button, name: Stop}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	if n, _ := strconv.Atoi(stoppedAt); n < 75 {
		t.Errorf("stopped at %s, before the bar reached 75", stoppedAt)
	}
}
