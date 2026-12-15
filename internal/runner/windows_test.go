// Tests for the window a run plays in: the one an open step opened, once
// its page has loaded, before one left open from before the session; and a
// browser's tab brought to the front when it, not the tab in front, shows
// the step's page.

package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// demoForm is a demo site's form window, its First Name field holding
// value.
func demoForm(id int64, title, value string) *screen {
	return win(id, "msedge", title, &item{Token: "*", Role: "textbox", Name: "First Name", Value: value})
}

// TestAStepPlaysInTheWindowTheOpenStepOpened checks that an open step's
// window is waited for until its page has loaded, its title no longer
// "Untitled", and that the next step plays in it, not in a window alike
// left open from the recording; and that a step that finds only a window
// open before the session plays there and says so, once.
func TestAStepPlaysInTheWindowTheOpenStepOpened(t *testing.T) {
	left := demoForm(328356, "demosite and 3 more pages", "Rahul")
	f := newPretend(left)
	var opened *screen
	lists := 0
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		switch {
		case tool == "open_app":
			opened = demoForm(722214, "Untitled", "")
			f.windows = []*screen{opened, left}
			return answer("started", map[string]any{"window_id": 722214}, false), nil
		case tool == "find_windows" && opened != nil:
			if lists++; lists == 3 {
				opened.title = "demosite"
			}
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: open, action: Open the site., open: {app: msedge, urls: ["https://demoqa.com/automation-practice-form"]}}
  - {id: first, action: Put Rahul in First Name., set: {window: demosite, role: textbox, name: First Name, value: Rahul}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	if opened.items[0].Value != "Rahul" || lists < 3 {
		t.Errorf("the opened window's field holds %q after %d lists; want Rahul, once its page loaded", opened.items[0].Value, lists)
	}

	only := newPretend(demoForm(5, "demosite", ""))
	s = run(t, only, workflow(`
  - {id: first, action: Put Rahul in First Name., set: {window: demosite, role: textbox, name: First Name, value: Rahul}}
  - {id: again, action: Put Ravi in First Name., set: {window: demosite, role: textbox, name: First Name, value: Ravi}}
`), nil, nil)
	var said []string
	for _, e := range s.events {
		if e.Kind == protocol.KindStepDone && e.Text != "" {
			said = append(said, e.Step+": "+e.Text)
		}
	}
	same(t, "notes", said, []string{`first: played in window "demosite", which was open before the session started`})
}

// TestAnOpenWhosePageNeverLoadsFails checks that an open whose own window
// never shows the page the next step looks for fails, saying what its
// window shows, rather than let the next step play in a window alike left
// open from before the session; and that once an open has made a window
// of its own, a later step never plays in a browser window that was open
// before the session, even one titled as it wants.
func TestAnOpenWhosePageNeverLoadsFails(t *testing.T) {
	stale := demoForm(1180928, "Manage Bank Accounts", "")
	f := newPretend(stale)
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "open_app" {
			f.windows = []*screen{demoForm(328742, "192.168.64.1", ""), stale}
			return answer("started", map[string]any{"window_id": 328742}, false), nil
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: open, action: Open the bank., open: {app: msedge, urls: ["http://192.168.64.1:8787/bank/"]}}
  - {id: find, action: Put the account., set: {window: Manage Bank Accounts, role: textbox, name: First Name, value: Operating USD}}
`), nil, nil)
	want := `step open: the window it opened shows "192.168.64.1", not "Manage Bank Accounts"`
	if s.outcome != protocol.OutcomeFailed || !strings.HasPrefix(s.why, want) || len(f.done()) != 0 {
		t.Errorf("ended %s, %q; want failed, %q; acted %v", s.outcome, s.why, want, f.done())
	}

	stale = win(1180928, "msedge", "Create Bank Account", &item{Token: "*", Role: "button", Name: "Create"})
	ours := win(328742, "msedge", "Manage Bank Accounts", &item{Token: "*", Role: "button", Name: "Search"})
	g := newPretend(stale)
	g.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "open_app" {
			g.windows = []*screen{ours, stale}
			return answer("started", map[string]any{"window_id": 328742}, false), nil
		}
		return nil, nil
	}
	s = run(t, g, workflow(`
  - {id: open, action: Open the bank., open: {app: msedge, urls: ["http://192.168.64.1:8787/bank/"]}}
  - {id: search, action: Search., click: {window: Manage Bank Accounts, role: button, name: Search}}
  - {id: create, action: Create., click: {window: Create Bank Account, role: button, name: Create}}
`), nil, nil)
	if s.outcome != protocol.OutcomeFailed || !slices.Equal(g.done(), []string{`click_element "Search"`}) || !strings.Contains(s.why, `no window whose title has "Create Bank Account"`) {
		t.Errorf("a window open before the session: ended %s, %q; acted %v", s.outcome, s.why, g.done())
	}
}

// TestAStepBringsItsPagesTabToTheFront checks that when no window's title
// holds a step's window text, but a tab of a browser window does, the tab
// is brought to the front and the step plays in it.
func TestAStepBringsItsPagesTabToTheFront(t *testing.T) {
	edge := win(9, "msedge", "ChatGPT", &item{Token: "*", Role: "button", Name: "New chat"})
	edge.tabs = []map[string]any{
		{"id": 1, "title": "ChatGPT", "address": "https://chatgpt.com/", "active": true},
		{"id": 2, "title": "demosite", "address": "https://demoqa.com/", "active": false},
	}
	f := newPretend(edge)
	f.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
		if tool != "show_tab" {
			return nil, nil
		}
		f.acts = append(f.acts, "show_tab")
		if a["window_id"] != float64(9) || a["tab_id"] != float64(2) {
			return answer("no such tab", nil, true), nil
		}
		edge.title, edge.items = "demosite", []*item{{Token: "*", Role: "button", Name: "New Tab"}}
		return answer("tab 2 in front", map[string]any{"window_id": 9, "title": "demosite"}, false), nil
	}
	s := run(t, f, workflow(`
  - {id: tab, action: Open a new tab., click: {window: demosite, role: button, name: New Tab}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{"show_tab", `click_element "New Tab"`})
}

// TestAStepPlaysInTheOneWindowOfItsAppThatHoldsItsElement checks that a
// step whose window title is on no window, as Notepad's "Untitled -
// Notepad" once a line is typed, plays in the one window of its app that
// holds its element, and says so; and that with two such windows it fails
// as before, nothing done.
func TestAStepPlaysInTheOneWindowOfItsAppThatHoldsItsElement(t *testing.T) {
	editor := func(id int64, title string) *screen {
		return win(id, "Notepad", title, &item{Token: "*", Role: "document", Name: "Text editor"})
	}
	taskbar := win(1, "explorer", "Taskbar", &item{Token: "*", Role: "button", Name: "Start"})
	saveAs := win(3, "Notepad", "Save as", &item{Token: "*", Role: "button", Name: "Save"})
	steps := workflow(`
  - {id: new, action: Press ctrl+n., press: {window: Untitled - Notepad, app: Notepad, role: document, name: Text editor, keys: ctrl+n}}
`)
	f := newPretend(taskbar, editor(2, "*Edge line one - Notepad"), saveAs)
	s := run(t, f, steps, nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`send_shortcut "Text editor" keys=[ctrl+n]`})
	var said []string
	for _, e := range s.events {
		if e.Kind == protocol.KindStepDone {
			said = append(said, e.Text)
		}
	}
	same(t, "step_done", said, []string{`found in window "*Edge line one - Notepad", as its title changed`})

	g := newPretend(taskbar, editor(2, "*Edge line one - Notepad"), editor(4, "*Café - Notepad"))
	s = run(t, g, steps, nil, nil)
	want := `step new: no window whose title has "Untitled - Notepad" in the app "Notepad"`
	if s.outcome != protocol.OutcomeFailed || !strings.HasPrefix(s.why, want) || len(g.done()) != 0 {
		t.Errorf("two windows hold it: ended %s, %q; want failed, %q; acted %v", s.outcome, s.why, want, g.done())
	}
}

// setCase is one way a field takes, or does not take, a value set into it.
type setCase struct {
	name, role, value string
	states            []string
	fillTakes         bool   // the field holds a value set through accessibility
	typeTakes         bool   // the field holds a value typed into it
	listOn            string // the action after which a list of options shows: "fill_field", "type_keys" or ""
	want              []string
	ends              string
	// options are the list's options, when not Computer Science and
	// Commerce.
	options []string
}

// TestASetIsReadBackAndPutAnotherWayUntilItHolds checks the ways a set by
// value puts its value, each read back: it is set through accessibility;
// when the field then reads otherwise it is typed over the field's text,
// once; when a list of options shows, the option that is the value, or the
// one that starts with it, or of several the first that starts with it as
// whole words (a suggestion's title, then its description), is chosen;
// letters several options start with choose none; and when none of these
// leaves the
// value, the step fails with what the field reads. A type-ahead is typed
// into even when it holds the text set, as only typing opens its list. A
// date written as a native date input holds one is never typed.
func TestASetIsReadBackAndPutAnotherWayUntilItHolds(t *testing.T) {
	const fill, all, typed = `fill_field "Field" value=`, `send_shortcut "Field" keys=[ctrl+a]`, `type_keys "Field" text=`
	cases := []setCase{
		{name: "a field that takes a set", role: "textbox", value: "Ravi", fillTakes: true,
			want: []string{fill + "Ravi"}, ends: protocol.OutcomeDone},
		{name: "a field that takes only keys", role: "textbox", value: "Ravi", typeTakes: true,
			want: []string{fill + "Ravi", all, typed + "Ravi"}, ends: protocol.OutcomeDone},
		{name: "a field that takes neither", role: "textbox", value: "Ravi",
			want: []string{fill + "Ravi", all, typed + "Ravi"}, ends: protocol.OutcomeFailed},
		{name: "a date picker's field", role: "textbox", value: "23 Nov 2026", typeTakes: true, listOn: "calendar",
			want: []string{fill + "23 Nov 2026", all, typed + "23 Nov 2026", `send_key "Field" key=escape`}, ends: protocol.OutcomeDone},
		{name: "a native date input that does not take", role: "textbox", value: "2026-11-23", typeTakes: true,
			want: []string{fill + "2026-11-23"}, ends: protocol.OutcomeFailed},
		{name: "a type-ahead whose list opens as it is typed in", role: "combobox", states: []string{"editable"}, value: "Computer Science",
			fillTakes: true, typeTakes: true, listOn: "type_keys",
			want: []string{fill + "Computer Science", all, typed + "Computer Science", `click_element "Computer Science"`}, ends: protocol.OutcomeDone},
		{name: "a type-ahead whose list opens once set", role: "combobox", states: []string{"editable"}, value: "Comp",
			fillTakes: true, listOn: "fill_field",
			want: []string{fill + "Comp", `click_element "Computer Science"`}, ends: protocol.OutcomeDone},
		{name: "a field whose list offers the value typed", role: "textbox", value: "Computer Science", listOn: "type_keys",
			want: []string{fill + "Computer Science", all, typed + "Computer Science", `click_element "Computer Science"`}, ends: protocol.OutcomeDone},
		{name: "a search whose suggestions are titles with descriptions", role: "combobox", states: []string{"editable"}, value: "Computer",
			fillTakes: true, listOn: "fill_field", options: []string{"Computer Science (the study of computation)", "Computer Science (a degree)"},
			want: []string{fill + "Computer", `click_element "Computer Science (the study of computation)"`}, ends: protocol.OutcomeDone},
		{name: "a type-ahead whose options only start with the letters", role: "combobox", states: []string{"editable"}, value: "Com",
			fillTakes: true, listOn: "fill_field", options: []string{"Computer Science", "Commerce"},
			want: []string{fill + "Com", all, typed + "Com"}, ends: protocol.OutcomeFailed},
	}
	for _, c := range cases {
		field := &item{Token: "*", Role: c.role, Name: "Field", Value: "old", States: append([]string{"editable"}, c.states...)}
		form := win(1, "msedge", "demosite", field)
		f := newPretend(form)
		f.acted = func(tool string, el *item) {
			switch {
			case tool == "fill_field" && !c.fillTakes:
				field.Value = "old"
			case tool == "send_shortcut":
				field.Value = ""
			case tool == "type_keys" && !c.typeTakes:
				field.Value = "old"
			case tool == "send_key":
				form.items = form.items[:1]
			}
			switch {
			case tool == c.listOn && len(form.items) == 1:
				options := c.options
				if options == nil {
					options = []string{"Computer Science", "Commerce"}
				}
				for _, name := range options {
					form.items = append(form.items, &item{Token: "*", Role: "option", Name: name})
				}
			case tool == "type_keys" && c.listOn == "calendar":
				form.items = append(form.items, &item{Role: "dialog", Name: "Choose Date"})
			}
		}
		s := run(t, f, workflow(`
  - {id: put, action: Put it., set: {window: demosite, role: `+c.role+`, name: Field, value: "`+c.value+`"}}
`), nil, nil)
		if s.outcome != c.ends {
			t.Errorf("%s: ended %s: %s", c.name, s.outcome, s.why)
		}
		same(t, c.name, f.done(), c.want)
	}
}

// TestASetKeepsTheSpacesOfItsValue checks that a set's value keeps its
// spaces: a field that reads "Hello there, its QA" after a set of "Hello
// there, its QA " has not taken it, and the value is typed; and that a
// field that loses them however it is given the value, as one that trims
// what it holds, is done, its step_done saying what it reads.
func TestASetKeepsTheSpacesOfItsValue(t *testing.T) {
	const value = "Hello there, its QA "
	for _, c := range []struct {
		name      string
		typeTrims bool
		want      []string
		note      string
	}{
		{"a field that keeps typed spaces", false,
			[]string{`fill_field "Text editor" value=` + value, `send_shortcut "Text editor" keys=[ctrl+a]`, `type_keys "Text editor" text=` + value}, ""},
		{"a field that trims", true,
			[]string{`fill_field "Text editor" value=` + value, `send_shortcut "Text editor" keys=[ctrl+a]`, `type_keys "Text editor" text=` + value},
			`the field trims the spaces of its value: it reads "Hello there, its QA"`},
	} {
		editor := &item{Token: "*", Role: "document", Name: "Text editor", States: []string{"editable"}}
		f := newPretend(win(1, "Notepad", "Untitled - Notepad", editor))
		f.acted = func(tool string, el *item) {
			switch {
			case tool == "fill_field", tool == "type_keys" && c.typeTrims:
				el.Value = strings.TrimSpace(el.Value)
			case tool == "send_shortcut":
				el.Value = ""
			}
		}
		s := run(t, f, workflow(`
  - {id: put, action: Put the note., set: {window: Notepad, role: document, name: Text editor, value: "`+value+`"}}
`), nil, nil)
		if s.outcome != protocol.OutcomeDone {
			t.Errorf("%s: ended %s: %s", c.name, s.outcome, s.why)
		}
		same(t, c.name, f.done(), c.want)
		if c.note == "" && editor.Value != value {
			t.Errorf("%s: the field holds %q, want %q", c.name, editor.Value, value)
		}
		i := slices.IndexFunc(s.events, func(e protocol.Event) bool { return e.Kind == protocol.KindStepDone })
		if i < 0 || strings.Contains(s.events[i].Text, "trims") != (c.note != "") || !strings.Contains(s.events[i].Text, c.note) {
			t.Errorf("%s: step_done %+v, want it to say %q", c.name, s.events, c.note)
		}
	}
}

// TestAnOpenWaitsUntilItsWindowShowsTheNextStepsPage checks that an open
// step's window counts as loaded only once its title holds the window
// text the next step looks for, not while a browser titles it with the
// address it loads; and that of windows that match a step, the one the
// last action was in is taken, though another alike is in front.
func TestAnOpenWaitsUntilItsWindowShowsTheNextStepsPage(t *testing.T) {
	left := demoForm(328356, "demosite and 3 more pages", "Rahul")
	f := newPretend(left)
	var opened *screen
	lists := 0
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		switch {
		case tool == "open_app":
			opened = demoForm(722214, "demoqa.com/automation-practice-form", "")
			f.windows = []*screen{opened, left}
			return answer("started", map[string]any{"window_id": 722214}, false), nil
		case tool == "find_windows" && opened != nil:
			if lists++; lists == 4 {
				opened.title = "demosite"
			}
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: open, action: Open the site., open: {app: msedge, urls: ["https://demoqa.com/automation-practice-form"]}}
  - {id: first, action: Put Ravi in First Name., set: {window: demosite, role: textbox, name: First Name, value: Ravi}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || opened.items[0].Value != "Ravi" || left.items[0].Value != "Rahul" {
		t.Errorf("ended %s: %s; opened holds %q, the one left %q", s.outcome, s.why, opened.items[0].Value, left.items[0].Value)
	}

	edit := win(1, "erp", "Bank Accounts — Edit", &item{Token: "*", Role: "button", Name: "Next", Value: "edit"})
	list := win(2, "erp", "Bank Accounts", &item{Token: "*", Role: "button", Name: "Next", Value: "list"})
	g := newPretend(edit, list)
	var actedIn []string
	g.acted = func(_ string, el *item) {
		actedIn = append(actedIn, el.Value)
		g.windows = []*screen{list, edit}
	}
	run(t, g, workflow(`
  - {id: one, action: Next., click: {window: Bank Accounts, name: Next}}
  - {id: two, action: Next again., click: {window: Bank Accounts, name: Next}}
`), nil, nil)
	same(t, "acted in", actedIn, []string{"edit", "edit"})
}

// TestASetOfABoxMakesItTickedOrLeavesItSo checks that a set of a checkbox
// clicks it only when it is not as the step wants it: ticked for
// "checked", not ticked for "unchecked"; that a box already so is left
// alone; and that a box neither the click nor its page's press turned
// fails the step.
func TestASetOfABoxMakesItTickedOrLeavesItSo(t *testing.T) {
	for _, c := range []struct {
		name, value string
		ticked      bool
		turns       bool
		want        []string
		ends        string
	}{
		{"a box not ticked", "checked", false, true, []string{`click_element "Sports"`}, protocol.OutcomeDone},
		{"a box ticked already", "checked", true, true, nil, protocol.OutcomeDone},
		{"a box to untick", "unchecked", true, true, []string{`click_element "Sports"`}, protocol.OutcomeDone},
		{"a box that does not turn", "checked", false, false, []string{`click_element "Sports"`, `click_element "Sports" by=page`}, protocol.OutcomeFailed},
		{"another word", "maybe", false, true, nil, protocol.OutcomeFailed},
	} {
		box := &item{Token: "*", Role: "checkbox", Name: "Sports"}
		if c.ticked {
			box.States = []string{"checked"}
		}
		f := newPretend(win(1, "msedge", "Hobbies", box))
		f.acted = func(_ string, el *item) {
			if !c.turns {
				return
			}
			if slices.Contains(el.States, "checked") {
				el.States = nil
			} else {
				el.States = []string{"checked"}
			}
		}
		s := run(t, f, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: `+c.value+`}}
`), nil, nil)
		if s.outcome != c.ends {
			t.Errorf("%s: ended %s: %s", c.name, s.outcome, s.why)
		}
		same(t, c.name, f.done(), c.want)
	}
}

// TestADateThatHoldsClosesTheCalendarLeftOpen checks that a date set into
// a field whose calendar is open, as the press before opened it, closes
// the calendar with Escape once the field holds the date, so it does not
// lie over what the next step acts on; a calendar is known by its days,
// 1 to 28 and on, whatever it is named.
func TestADateThatHoldsClosesTheCalendarLeftOpen(t *testing.T) {
	field := &item{Token: "*", Role: "textbox", Name: "Date of Birth", States: []string{"editable"}}
	items := []*item{field}
	for d := 1; d <= 31; d++ {
		items = append(items, &item{Token: "*", Role: "option", Name: strconv.Itoa(d)})
	}
	form := win(1, "msedge", "Birth", items...)
	f := newPretend(form)
	f.acted = func(tool string, _ *item) {
		if tool == "send_key" {
			form.items = form.items[:1]
		}
	}
	s := run(t, f, workflow(`
  - {id: birth, action: Put the date., set: {window: Birth, role: textbox, name: Date of Birth, value: 3 Feb 2001}}
  - {id: name, action: Put a name., set: {window: Birth, role: textbox, name: Date of Birth, value: Asha}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`fill_field "Date of Birth" value=3 Feb 2001`, `send_key "Date of Birth" key=escape`,
		`fill_field "Date of Birth" value=Asha`})
}

// TestABoxIsReadAgainAndTickedByItsLabel checks that a box a click ticked
// is read again a few times before the step decides, as a browser's
// accessibility may show the box's state a moment late; that a box a
// click on it does not turn, as a hidden input under a styled label, is
// ticked by a click on its label, once; that one neither turns is pressed
// by its page itself, through the browser extension, once; and that the
// pointer never clicks the box twice, which would turn it back.
func TestABoxIsReadAgainAndTickedByItsLabel(t *testing.T) {
	late := &item{Token: "*", Role: "checkbox", Name: "Sports"}
	f := newPretend(win(1, "msedge", "Hobbies", late))
	reads := -1 // reads since the click, -1 before it
	f.acted = func(tool string, el *item) {
		if el == late {
			reads = 0
		}
	}
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "read_window" && reads >= 0 {
			if reads++; reads == 3 {
				late.States = []string{"checked"}
			}
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: checked}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Errorf("a box shown ticked late: ended %s: %s", s.outcome, s.why)
	}
	same(t, "a box shown ticked late", f.done(), []string{`click_element "Sports"`})

	hidden := &item{Token: "*", Role: "checkbox", Name: "Sports"}
	label := &item{Token: "*", Role: "text", Name: "Sports"}
	g := newPretend(win(1, "msedge", "Hobbies", hidden, label, &item{Token: "*", Role: "text", Name: "Reading"}))
	g.acted = func(_ string, el *item) {
		if el == label {
			hidden.States = []string{"checked"}
		}
	}
	s = run(t, g, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: checked}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || !slices.Contains(hidden.States, "checked") {
		t.Errorf("a box ticked by its label: ended %s: %s", s.outcome, s.why)
	}
	same(t, "a box ticked by its label", g.done(), []string{`click_element "Sports"`, `click_element "Sports"`})

	stuck := &item{Token: "*", Role: "checkbox", Name: "Sports"}
	h := newPretend(win(1, "msedge", "Hobbies", stuck, &item{Token: "*", Role: "text", Name: "Sports"}))
	var clicked []*item
	h.acted = func(_ string, el *item) { clicked = append(clicked, el) }
	s = run(t, h, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: checked}}
`), nil, nil)
	if s.outcome != protocol.OutcomeFailed || len(clicked) != 3 || clicked[0] != stuck || clicked[1] == stuck || clicked[2] != stuck {
		t.Errorf("a box that turns by none: ended %s: %s; clicked %d times, the box, its label, then the box by its page", s.outcome, s.why, len(clicked))
	}
	same(t, "a box that turns by none", h.done(), []string{`click_element "Sports"`, `click_element "Sports"`, `click_element "Sports" by=page`})

	// A hidden box that neither a click at it nor one at its label turns,
	// as Edge's practice form's: its page presses it itself.
	pageOnly := &item{Token: "*", Role: "checkbox", Name: "Sports"}
	k := newPretend(win(1, "msedge", "Hobbies", pageOnly, &item{Token: "*", Role: "text", Name: "Sports"}))
	boxClicks := 0
	k.acted = func(_ string, el *item) {
		if el == pageOnly {
			if boxClicks++; boxClicks == 2 {
				pageOnly.States = []string{"checked"}
			}
		}
	}
	s = run(t, k, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: checked}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Errorf("a box ticked by its page: ended %s: %s", s.outcome, s.why)
	}
	same(t, "a box ticked by its page", k.done(), []string{`click_element "Sports"`, `click_element "Sports"`, `click_element "Sports" by=page`})

	// With no extension to press it, the driver refuses: the box is not
	// ticked, and the step says why.
	none := newPretend(win(1, "notes", "Hobbies", &item{Token: "*", Role: "checkbox", Name: "Sports"}, &item{Token: "*", Role: "text", Name: "Sports"}))
	none.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
		if tool == "click_element" && a["by"] == "page" {
			return answer(`no browser extension answers for s3:1 (checkbox "Sports"), so its page cannot click it`, nil, true), nil
		}
		return nil, nil
	}
	s = run(t, none, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: checked}}
`), nil, nil)
	if s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "its page could not press it: no browser extension answers") {
		t.Errorf("a box no page can press: ended %s: %s", s.outcome, s.why)
	}
}

// TestAListThatDidNotOpenIsOpenedOnceMore checks that when a step's target
// is not found and the step before it clicked what opens it, a combo box
// or a field, that opener is clicked once more and the target looked for
// again, as a press that did not open a list the first time; that it is
// clicked once more at most, and only while the target is still absent;
// and that a step after any other click is lost as before.
func TestAListThatDidNotOpenIsOpenedOnceMore(t *testing.T) {
	state := func(opensOn int) (*pretend, *int) {
		box := &item{Token: "*", Role: "combobox", Name: "State"}
		form := win(1, "msedge", "Address", box, &item{Token: "*", Role: "button", Name: "Help"})
		f := newPretend(form)
		presses := 0
		f.acted = func(_ string, el *item) {
			if el == box {
				if presses++; presses == opensOn {
					form.items = append(form.items, &item{Token: "*", Role: "option", Name: "Uttar Pradesh"})
				}
			}
		}
		return f, &presses
	}
	pick := func(opener string) string {
		return workflow(`
  - {id: open, action: Open the list., click: {window: Address, role: ` + opener + `}}
  - {id: pick, action: Pick the state., click: {window: Address, role: option, name: Uttar Pradesh}}
`)
	}
	f, presses := state(2)
	s := run(t, f, pick("combobox, name: State"), nil, nil)
	if s.outcome != protocol.OutcomeDone || *presses != 2 {
		t.Errorf("a list that opens on the second press: ended %s: %s; pressed %d times", s.outcome, s.why, *presses)
	}
	same(t, "actions", f.done(), []string{`click_element "State"`, `click_element "State"`, `click_element "Uttar Pradesh"`})

	f, presses = state(0)
	if s := run(t, f, pick("combobox, name: State"), nil, nil); s.outcome != protocol.OutcomeFailed || *presses != 2 {
		t.Errorf("a list that never opens: ended %s; pressed %d times, want 2", s.outcome, *presses)
	}
	f, presses = state(1)
	if s := run(t, f, pick("combobox, name: State"), nil, nil); s.outcome != protocol.OutcomeDone || *presses != 1 {
		t.Errorf("a list that opened: ended %s; pressed %d times, want 1", s.outcome, *presses)
	}
	f, _ = state(0)
	if s := run(t, f, pick("button, name: Help"), nil, nil); s.outcome != protocol.OutcomeFailed || len(f.done()) != 1 {
		t.Errorf("after a button: ended %s; actions %v", s.outcome, f.done())
	}
}

// TestABoxOrRadioIsPressedThroughWhatThePersonPressed checks that a radio
// a click on it does not choose, and a box a click on it does not tick,
// as inputs a styled form hides under their labels, are pressed through
// the element the person pressed for them (via), once, before any other
// way, and read again after; that one the via does not turn either is
// pressed by its page, once, last; and that a radio a click chose presses
// nothing more.
func TestABoxOrRadioIsPressedThroughWhatThePersonPressed(t *testing.T) {
	radio := &item{Token: "*", Role: "radio", Name: "Female"}
	label := &item{Token: "*", Role: "text", Name: "Female", ID: "gender-radio-2-label"}
	other := &item{Token: "*", Role: "text", Name: "Female"} // a second text alike, which only the id tells apart
	f := newPretend(win(1, "msedge", "Student", radio, other, label))
	f.acted = func(_ string, el *item) {
		if el == label {
			radio.States = []string{"checked"}
		}
	}
	s := run(t, f, workflow(`
  - {id: gender, action: Choose Female., click: {window: Student, role: radio, name: Female, via: {role: text, name: Female, id: gender-radio-2-label}}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || !slices.Contains(radio.States, "checked") {
		t.Errorf("a radio chosen through its label: ended %s: %s", s.outcome, s.why)
	}
	same(t, "a radio chosen through its label", f.done(), []string{`click_element "Female"`, `click_element "Female"`})

	box := &item{Token: "*", Role: "checkbox", Name: "Sports"}
	boxLabel := &item{Token: "*", Role: "text", Name: "Sports", ID: "sports-label"}
	g := newPretend(win(1, "msedge", "Student", box, boxLabel))
	var clicked []*item
	g.acted = func(_ string, el *item) {
		clicked = append(clicked, el)
		if el == boxLabel {
			box.States = []string{"checked"}
		}
	}
	s = run(t, g, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Student, role: checkbox, name: Sports, value: checked, via: {role: text, id: sports-label}}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || len(clicked) != 2 || clicked[0] != box || clicked[1] != boxLabel {
		t.Errorf("a box ticked through its label: ended %s: %s; clicked %d times, the box then its label", s.outcome, s.why, len(clicked))
	}

	// One neither the click nor its via turns is pressed by its page,
	// once, after them.
	byPage := &item{Token: "*", Role: "radio", Name: "Other"}
	k := newPretend(win(1, "msedge", "Student", byPage, &item{Token: "*", Role: "text", Name: "Other"}))
	k.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
		if tool == "click_element" && a["by"] == "page" {
			byPage.States = []string{"checked"}
		}
		return nil, nil
	}
	s = run(t, k, workflow(`
  - {id: gender, action: Choose Other., click: {window: Student, role: radio, name: Other, via: {role: text, name: Other}}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Errorf("a radio chosen by its page: ended %s: %s", s.outcome, s.why)
	}
	same(t, "a radio chosen by its page", k.done(), []string{`click_element "Other"`, `click_element "Other"`, `click_element "Other" by=page`})

	chosen := &item{Token: "*", Role: "radio", Name: "Male"}
	h := newPretend(win(1, "msedge", "Student", chosen, &item{Token: "*", Role: "text", Name: "Male"}))
	h.acted = func(_ string, el *item) {
		if el == chosen {
			chosen.States = []string{"checked"}
		}
	}
	s = run(t, h, workflow(`
  - {id: gender, action: Choose Male., click: {window: Student, role: radio, name: Male, via: {role: text, name: Male}}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Errorf("a radio a click chose: ended %s: %s", s.outcome, s.why)
	}
	same(t, "a radio a click chose", h.done(), []string{`click_element "Male"`})
}

// TestASetClosesWhatTheClickBeforeItOpened checks that a set into a field
// the step before clicked, as one whose press opens a calendar, sends
// Escape to the field once it holds the value, whether or not a read shows
// the calendar, so nothing open lies under the next click; that a value
// Escape changed is put again, once; that a field still expanded after a
// set is closed the same way; and that a set with neither sends nothing.
func TestASetClosesWhatTheClickBeforeItOpened(t *testing.T) {
	cases := []struct {
		name, steps string
		expanded    bool
		escapeTo    string
		want        []string
		ends        string
	}{
		{"after a click on the field", `
  - {id: open, action: Open the calendar., click: {window: Form, role: textbox, name: Date of Birth}}
  - {id: birth, action: Put the date., set: {window: Form, role: textbox, name: Date of Birth, value: 15 Aug 1995}}
`, false, "", []string{`click_element "Date of Birth"`, `fill_field "Date of Birth" value=15 Aug 1995`, `send_key "Date of Birth" key=escape`}, protocol.OutcomeDone},
		{"Escape changes the value", `
  - {id: open, action: Open the calendar., click: {window: Form, role: textbox, name: Date of Birth}}
  - {id: birth, action: Put the date., set: {window: Form, role: textbox, name: Date of Birth, value: 15 Aug 1995}}
`, false, "06 Aug 1995", []string{`click_element "Date of Birth"`, `fill_field "Date of Birth" value=15 Aug 1995`, `send_key "Date of Birth" key=escape`,
			`fill_field "Date of Birth" value=15 Aug 1995`}, protocol.OutcomeDone},
		{"a field left expanded", `
  - {id: birth, action: Put the date., set: {window: Form, role: textbox, name: Date of Birth, value: 15 Aug 1995}}
`, true, "", []string{`fill_field "Date of Birth" value=15 Aug 1995`, `send_key "Date of Birth" key=escape`}, protocol.OutcomeDone},
		{"after a click on another element", `
  - {id: open, action: Open the help., click: {window: Form, role: button, name: Help}}
  - {id: birth, action: Put the date., set: {window: Form, role: textbox, name: Date of Birth, value: 15 Aug 1995}}
`, false, "", []string{`click_element "Help"`, `fill_field "Date of Birth" value=15 Aug 1995`}, protocol.OutcomeDone},
	}
	for _, c := range cases {
		field := &item{Token: "*", Role: "textbox", Name: "Date of Birth", States: []string{"editable"}}
		f := newPretend(win(1, "msedge", "Form", field, &item{Token: "*", Role: "button", Name: "Help"}))
		escaped := false
		f.acted = func(tool string, el *item) {
			switch {
			case tool == "fill_field" && c.expanded && !escaped:
				el.States = []string{"editable", "expanded"}
			case tool == "send_key":
				el.States = []string{"editable"}
				if c.escapeTo != "" && !escaped {
					el.Value = c.escapeTo
				}
				escaped = true
			}
		}
		s := run(t, f, workflow(c.steps), nil, nil)
		if s.outcome != c.ends || field.Value != "15 Aug 1995" {
			t.Errorf("%s: ended %s: %s; the field holds %q", c.name, s.outcome, s.why, field.Value)
		}
		same(t, c.name, f.done(), c.want)
	}
}

// TestASubmitPutsAgainAFieldThatChangedSinceItsSet checks that when a
// submit's check finds a field holding another value than its step put,
// as a later click landing on the open calendar changed the date, the set
// step that put it plays again, once, and the submit goes, its step_done
// saying what was put again; that a repair that does not hold fails the
// submit, naming the field; and that a field no step set is never put.
func TestASubmitPutsAgainAFieldThatChangedSinceItsSet(t *testing.T) {
	steps := `
  - {id: birth, action: Put the date., set: {window: Form, role: textbox, name: Date of Birth, value: 15 Aug 1995}}
  - {id: subjects, action: Open subjects., click: {window: Form, role: combobox, name: Subjects}}
  - id: submit
    action: Submit.
    click: {window: Form, role: button, name: Submit}
    expect:
      - {role: textbox, name: Date of Birth, value: 15 Aug 1995}
`
	form := func(holds bool) (*pretend, *item) {
		dob := &item{Token: "*", Role: "textbox", Name: "Date of Birth", States: []string{"editable"}}
		f := newPretend(win(1, "msedge", "Form", dob,
			&item{Token: "*", Role: "combobox", Name: "Subjects"}, &item{Token: "*", Role: "button", Name: "Submit"}))
		fills := 0
		f.acted = func(tool string, el *item) {
			switch {
			case el != nil && el.Name == "Subjects":
				dob.Value = "06 Aug 1995" // the click landed on the calendar's day 6
			case tool == "fill_field" && el == dob:
				if fills++; fills > 1 && !holds {
					dob.Value = "06 Aug 1995"
				}
			case tool == "type_keys" && el == dob && !holds:
				dob.Value = "06 Aug 1995"
			}
		}
		return f, dob
	}
	f, dob := form(true)
	s := run(t, f, workflow(steps), nil, nil)
	if s.outcome != protocol.OutcomeDone || dob.Value != "15 Aug 1995" {
		t.Fatalf("repaired: ended %s: %s; the date is %q", s.outcome, s.why, dob.Value)
	}
	if got := s.events[len(s.events)-1].Text; !strings.Contains(got, `put again: "Date of Birth"`) {
		t.Errorf("the submit's step_done says %q", got)
	}
	if f.count("click_element") != 2 || f.count("fill_field") != 2 {
		t.Errorf("actions %v", f.done())
	}

	f, _ = form(false)
	s = run(t, f, workflow(steps), nil, nil)
	if s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "Date of Birth") || f.count("click_element") != 1 {
		t.Errorf("a repair that does not hold: ended %s: %s; actions %v", s.outcome, s.why, f.done())
	}

	g := newPretend(win(1, "msedge", "Form", &item{Token: "*", Role: "textbox", Name: "Date of Birth", Value: "06 Aug 1995"},
		&item{Token: "*", Role: "button", Name: "Submit"}))
	s = run(t, g, workflow(`
  - id: submit
    action: Submit.
    click: {window: Form, role: button, name: Submit}
    expect:
      - {role: textbox, name: Date of Birth, value: 15 Aug 1995}
`), nil, nil)
	if s.outcome != protocol.OutcomeFailed || len(g.done()) != 0 {
		t.Errorf("a field no step set: ended %s; actions %v", s.outcome, g.done())
	}
}

// TestAHoverStepPointsAtItsElement checks that a hover step points the
// pointer at its element (hover_element) and that the step after it
// finds what the hover made show.
func TestAHoverStepPointsAtItsElement(t *testing.T) {
	card := &item{Token: "*", Role: "img", Name: "User 1"}
	page := win(1, "msedge", "Hovers", card)
	f := newPretend(page)
	f.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
		if tool == "hover_element" {
			f.acts = append(f.acts, "hover_element")
			page.items = append(page.items, &item{Token: "*", Role: "link", Name: "View profile"})
			return answer("pointing", nil, false), nil
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: point, action: Point at User 1., hover: {window: Hovers, role: img, name: User 1}}
  - {id: view, action: View the profile., click: {window: Hovers, role: link, name: View profile}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{"hover_element", `click_element "View profile"`})
}

// TestASliderIsSetThenMovedByItsKeys checks that a set of a slider puts its
// value through accessibility and reads it back; that a slider that does
// not take it there is moved by its arrow keys, a key at a time, from the
// value it shows to the one wanted, never by a click; and that one whose
// keys do not move it fails the step.
func TestASliderIsSetThenMovedByItsKeys(t *testing.T) {
	for _, c := range []struct {
		name  string
		takes bool
		moves bool
		want  []string
		ends  string
	}{
		{"a slider that takes a set", true, true, []string{`fill_field "Volume" value=47`}, protocol.OutcomeDone},
		{"one moved by its keys", false, true, []string{`fill_field "Volume" value=47`, `send_key "Volume" key=left`, `send_key "Volume" key=left`,
			`send_key "Volume" key=left`}, protocol.OutcomeDone},
		{"one that does not move", false, false, []string{`fill_field "Volume" value=47`, `send_key "Volume" key=left`}, protocol.OutcomeFailed},
	} {
		slider := &item{Token: "*", Role: "slider", Name: "Volume", Value: "50"}
		f := newPretend(win(1, "msedge", "Mixer", slider))
		f.acted = func(tool string, el *item) {
			switch {
			case tool == "fill_field" && !c.takes:
				el.Value = "50"
			case tool == "send_key" && c.moves:
				n, _ := strconv.Atoi(el.Value)
				el.Value = strconv.Itoa(n - 1)
			}
		}
		s := run(t, f, workflow(`
  - {id: volume, action: Set the volume., set: {window: Mixer, role: slider, name: Volume, value: "47"}}
`), nil, nil)
		if s.outcome != c.ends {
			t.Errorf("%s: ended %s: %s", c.name, s.outcome, s.why)
		}
		same(t, c.name, f.done(), c.want)
	}
}

// TestAWaitWaitsForItsElementReady checks that a wait for an element
// waits until it shows enabled and not busy, as a button that spins or
// stays disabled until a task is done; and that a step with a timeout
// looks for its element that long, not only a few reads.
func TestAWaitWaitsForItsElementReady(t *testing.T) {
	stop := &item{Token: "*", Role: "button", Name: "Stop", States: []string{"disabled"}}
	f := newPretend(win(1, "msedge", "Progress", stop))
	reads := 0
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "read_window" {
			switch reads++; reads {
			case 4:
				stop.States = []string{"busy"}
			case 8:
				stop.States = nil
			}
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: wait, action: Wait for Stop., wait_for: {window: Progress, role: button, name: Stop}, timeout: 10s}
  - {id: stop, action: Stop., click: {window: Progress, role: button, name: Stop}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || reads < 8 {
		t.Errorf("ended %s: %s after %d reads", s.outcome, s.why, reads)
	}

	late := newPretend(win(1, "msedge", "Data"))
	lists := 0
	late.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "find_windows" {
			if lists++; lists == 12 {
				late.windows[0].items = []*item{{Token: "*", Role: "button", Name: "Load"}}
			}
		}
		return nil, nil
	}
	s = run(t, late, workflow(`
  - {id: load, action: Load., click: {window: Data, role: button, name: Load}, after: [{role: button, name: Load}], timeout: 20s}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Errorf("a step with a timeout whose element shows late: ended %s: %s", s.outcome, s.why)
	}
}

// TestTheStepAfterAnOpenWaitsForThePageToLoad checks that the first step
// after an open looks for its element as long as a wait does, as a page
// that takes seconds to load (a chat site) shows its box late; and that a
// step after anything else still fails after its few reads.
func TestTheStepAfterAnOpenWaitsForThePageToLoad(t *testing.T) {
	for _, c := range []struct {
		name, first string
		want        string
	}{
		{"after an open", `  - {id: open, action: Open the chat., open: {app: msedge, urls: ["https://chat.example"]}}`, protocol.OutcomeDone},
		{"after a click", `  - {id: other, action: Click Other., click: {window: Chat, role: button, name: Other}}`, protocol.OutcomeFailed},
	} {
		page := newPretend(win(1, "msedge", "Chat", &item{Token: "*", Role: "button", Name: "Other"}))
		lists := 0
		page.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
			if tool == "find_windows" {
				if lists++; lists == 12 {
					page.windows[0].items = append(page.windows[0].items, &item{Token: "*", Role: "textbox", Name: "Ask"})
				}
			}
			return nil, nil
		}
		s := run(t, page, workflow(c.first+`
  - {id: ask, action: Put the question., set: {window: Chat, role: textbox, name: Ask, value: Hello}}
`), nil, nil)
		if s.outcome != c.want {
			t.Errorf("%s: ended %s: %s, want %s", c.name, s.outcome, s.why, c.want)
		}
	}
}

// TestAHoverOnACardsOwnWordsPointsAtTheCard checks that a hover whose
// element is the words a card is named by, which a read shows as the card
// alone, points at the card: the container it sits in, named as it is.
func TestAHoverOnACardsOwnWordsPointsAtTheCard(t *testing.T) {
	page := win(1, "msedge", "Team",
		&item{Token: "*", Role: "group", Name: "Asha"},
		&item{Token: "*", Role: "group", Name: "Bilal"})
	f := newPretend(page)
	var pointed string
	f.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
		if tool == "hover_element" {
			pointed = f.tokens[a["element_token"].(string)].Name
			return answer("pointing", nil, false), nil
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: point, action: Point at Bilal., hover: {window: Team, in: [{role: group, name: Bilal}], role: text, name: Bilal}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || pointed != "Bilal" {
		t.Errorf("ended %s: %s; pointed at %q", s.outcome, s.why, pointed)
	}
}

// TestEachRowLoadsItsStartPageInTheWindowOpened checks that with restart:
// each_row a browser's open plays again before each row in the window the
// session's own open made, while it is listed, so three rows leave one
// window, loaded three times; and that once that window is gone the open
// starts the browser again.
func TestEachRowLoadsItsStartPageInTheWindowOpened(t *testing.T) {
	file := `name: Bank
system: windows
inputs:
  - {name: rows, type: rows, columns: [name]}
steps:
  - {id: open, action: Open the bank., open: {app: msedge, urls: ["http://bank.example.com/"]}}
  - id: each
    action: For each row.
    for_each:
      rows: rows
      restart: each_row
      steps:
        - {id: name, action: Put the name., set: {window: Bank, role: textbox, name: Name, value: "${{ row.name }}"}}
`
	rows := []map[string]string{{"name": "Ada"}, {"name": "Alan"}, {"name": "Grace"}}
	for _, closes := range []bool{false, true} {
		f := newPretend()
		var into []any // the window each open was given
		made := int64(0)
		f.before = func(_ context.Context, tool string, a map[string]any) (json.RawMessage, error) {
			if tool != "open_app" {
				return nil, nil
			}
			into = append(into, a["window_id"])
			if id, ok := a["window_id"].(float64); ok {
				return answer("loaded", map[string]any{"window_id": int64(id)}, false), nil
			}
			made++
			f.windows = append(f.windows, win(100+made, "msedge", "Bank", &item{Token: "*", Role: "textbox", Name: "Name"}))
			return answer("started", map[string]any{"window_id": 100 + made}, false), nil
		}
		if closes {
			f.acted = func(tool string, el *item) {
				if tool == "fill_field" {
					f.windows = nil // the person closed the window
				}
			}
		}
		s := run(t, f, file, nil, rows)
		if s.outcome != protocol.OutcomeDone {
			t.Fatalf("closes %v: ended %s: %s", closes, s.outcome, s.why)
		}
		want := []any{nil, float64(101), float64(101)}
		if closes {
			want = []any{nil, nil, nil}
		}
		if !slices.Equal(into, want) || int(made) != map[bool]int{false: 1, true: 3}[closes] {
			t.Errorf("closes %v: the opens were given windows %v and made %d, want %v", closes, into, made, want)
		}
	}
}

// signIn is a browser window titled "Sign in" whose tab in front shows a
// page at address, with an empty Password field; with address "" it has
// no tabs, as a browser the extension does not answer for.
func signIn(id int64, address string) *screen {
	w := win(id, "msedge", "Sign in", &item{Token: "*", Role: "textbox", Name: "Password"})
	if address != "" {
		w.tabs = []map[string]any{{"id": id * 10, "title": "Sign in", "address": address, "active": true}}
	}
	return w
}

// TestASealedSetPlaysOnlyOnItsSite checks that a set whose target names
// its page's site plays only in a window whose page is on that site,
// though a window of another site titled alike is in front; that it
// follows the start page's site when the site is that input; and that it
// is refused, nothing typed, when no window is on the site, when two are,
// and when the browser gives no page address to check.
func TestASealedSetPlaysOnlyOnItsSite(t *testing.T) {
	steps := func(site string) string {
		return "name: Test\nsystem: windows\ninputs:\n  - {name: start_page, type: text, default: \"https://pay.example.com/home\"}\nsteps:\n" +
			"  - {id: password, action: Put the password., set: {window: Sign in, app: msedge, role: textbox, name: Password, site: \"" +
			site + "\", value: \"⟪pay-password⟫\"}}\n"
	}
	lookalike, pay := signIn(1, "https://evil.example.net/login"), signIn(2, "https://pay.example.com/login")
	f := newPretend(lookalike, pay)
	if s := run(t, f, steps("https://pay.example.com"), nil, nil); s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s: %s", s.outcome, s.why)
	}
	if lookalike.items[0].Value != "" || pay.items[0].Value != "⟪pay-password⟫" {
		t.Errorf("the lookalike holds %q, the site's page %q", lookalike.items[0].Value, pay.items[0].Value)
	}

	lookalike, test := signIn(1, "https://evil.example.net/login"), signIn(2, "https://test.pay.example.com/login")
	f = newPretend(lookalike, test)
	s := run(t, f, steps("${{ inputs.start_page }}"), map[string]string{"start_page": "https://test.pay.example.com/home"}, nil)
	if s.outcome != protocol.OutcomeDone || test.items[0].Value != "⟪pay-password⟫" || lookalike.items[0].Value != "" {
		t.Errorf("the start page's site: ended %s, %q; the test site's page holds %q", s.outcome, s.why, test.items[0].Value)
	}

	for _, c := range []struct {
		name    string
		windows []*screen
		why     string
	}{
		{"another site alone", []*screen{signIn(1, "https://evil.example.net/login")}, `window "Sign in" shows a page of https://evil.example.net, not of https://pay.example.com`},
		{"two on the site", []*screen{signIn(1, "https://pay.example.com/login"), signIn(2, "https://pay.example.com/login")},
			`2 windows titled "Sign in" show a page of https://pay.example.com`},
		{"no address", []*screen{signIn(1, "")}, `window "Sign in" gives no page address`},
	} {
		f := newPretend(c.windows...)
		s := run(t, f, steps("https://pay.example.com"), nil, nil)
		if s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, c.why) || len(f.done()) != 0 {
			t.Errorf("%s: ended %s, %q, want failed with %q; acted %v", c.name, s.outcome, s.why, c.why, f.done())
		}
	}
}
