// Tests for finding a step's target on the screen: its window, its
// element by role and name, within a row, among several alike, and read
// again while it does not show yet.

package runner

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// TestATargetIsFoundAsAPersonReadsIt checks that a window is found by part
// of its title or of its app's name, case, runs of spaces and invisible
// characters aside, the front one first when no step has acted in one of
// them; and an element by its role and
// name, likewise, a name the read cut with "…" standing for the whole
// name it starts. A button named "…" alone stands for no other name.
func TestATargetIsFoundAsAPersonReadsIt(t *testing.T) {
	long := "Pay the invoice for the quarter's office supplies from the main account " + strings.Repeat("now ", 10)
	f := newPretend(
		win(1, "mail", "Inbox", &item{Token: "*", Role: "button", Name: "Send"}),
		win(2, "finance", "New\u200b Bank  Account — Finance",
			&item{Token: "*", Role: "button", Name: "…"},
			&item{Token: "*", Role: "textbox", Name: "Account   Number"},
			&item{Token: "*", Role: "link", Name: long}),
		win(3, "finance", "Bank Accounts", &item{Token: "*", Role: "button", Name: "Send"}),
	)
	s := run(t, f, workflow(`
  - {id: front, action: Browse in the front window., click: {window: bank, role: button, name: "…"}}
  - {id: field, action: Set the number., set: {window: "new bank account", role: TextBox, name: account number, value: "1"}}
  - {id: link, action: Follow the link., click: {window: New Bank, name: "`+long+`"}}
  - {id: send, action: Send., click: {app: FINANCE, window: ACCOUNTS, name: send}}
  - {id: browse, action: Browse., click: {window: New Bank, name: Browse}}
`), nil, nil)
	same(t, "actions", f.done(), []string{
		`click_element "…"`,
		`fill_field "Account   Number" value=1`,
		`click_element "` + long + `"`,
		`click_element "Send"`,
	})
	if want := `step browse: no element "Browse" in window ` + strconv.Quote(f.windows[1].title); s.why != want {
		t.Errorf("ended %q; want %q", s.why, want)
	}
}

// TestARowKeyPicksTheElementInThatRow checks that a target with a row is
// found only in the row that shows every one of its texts, a row of rows
// counting as one row, as Windows reads a web table's cells; and that two
// rows showing them fail the step, as it cannot tell which one it means.
func TestARowKeyPicksTheElementInThatRow(t *testing.T) {
	f := newPretend(win(1, "bank", "Branches",
		&item{Role: "table", Name: "Branches"},
		&item{Role: "row", Depth: 1},
		&item{Role: "row", Name: "Harbor", Depth: 2},
		&item{Role: "row", Name: "Leeds", Depth: 2},
		&item{Token: "*", Role: "cell", Name: "Pick", Value: "leeds", Depth: 3},
		&item{Role: "row", Depth: 1},
		&item{Role: "row", Name: "Harbor", Depth: 2},
		&item{Role: "row", Name: "York", Depth: 2},
		&item{Token: "*", Role: "cell", Name: "Pick", Value: "york", Depth: 3},
	))
	var picked []string
	f.acted = func(_ string, el *item) { picked = append(picked, el.Value) }
	s := run(t, f, workflow(`
  - {id: york, action: Pick York., click: {window: Branches, role: cell, name: Pick, row: [harbor, YORK]}}
  - {id: harbor, action: Pick Harbor., click: {window: Branches, role: cell, name: Pick, row: [Harbor]}}
`), nil, nil)
	same(t, "picked", picked, []string{"york"})
	same(t, "events", s.lines(), []string{
		"step_started york", "step_done york",
		"step_started harbor", `step_failed harbor: 2 rows show "Harbor": the step cannot tell which one it means`,
	})
}

// TestAmongAlikeFieldsTheFocusedOneWins checks that of several fields
// alike, the one with the focus is set, as that is where a person types;
// that several buttons alike fail the step, saying so; and that nth picks
// one of them.
func TestAmongAlikeFieldsTheFocusedOneWins(t *testing.T) {
	f := newPretend(win(1, "app", "Form",
		&item{Token: "*", Role: "textbox", Name: "Amount"},
		&item{Token: "*", Role: "textbox", Name: "Amount", States: []string{"focused"}},
		&item{Token: "*", Role: "button", Name: "OK", Value: "first"},
		&item{Token: "*", Role: "button", Name: "OK", Value: "second", States: []string{"focused"}},
	))
	var clicked []string
	f.acted = func(tool string, el *item) {
		if tool == "click_element" {
			clicked = append(clicked, el.Value)
		}
	}
	s := run(t, f, workflow(`
  - {id: amount, action: Type the amount., set: {window: Form, name: Amount, value: "12"}}
  - {id: second, action: Press the second OK., click: {window: Form, name: OK, nth: 2}}
  - {id: ok, action: Press OK., click: {window: Form, name: OK}}
`), nil, nil)
	if a, b := f.windows[0].items[0].Value, f.windows[0].items[1].Value; a != "" || b != "12" {
		t.Errorf("the amounts hold %q and %q; want the focused one set", a, b)
	}
	same(t, "clicked", clicked, []string{"second"})
	if want := `step ok: 2 elements are element "OK" in window "Form": give nth to choose one`; s.why != want {
		t.Errorf("ended %q; want %q", s.why, want)
	}
}

// TestAmongWindowsAlikeTheOneLastActedInWins checks that of several
// windows with the same title, a step acts in the one the steps before it
// acted in, even once another of them has come to the front, as a person
// carries on in the window they were working in (a browser window left
// open from an earlier run must not take a click); the front one when no
// step has acted in any yet, and again after an open step, as it brings up
// the window the next steps mean.
func TestAmongWindowsAlikeTheOneLastActedInWins(t *testing.T) {
	form := func(id int64, which string) *screen {
		return win(id, "edge", "Bank Accounts",
			&item{Token: "*", Role: "button", Name: "Edit", Value: which},
			&item{Token: "*", Role: "button", Name: "Next", Value: which})
	}
	ours, left := form(1, "ours"), form(2, "left open")
	f := newPretend(ours, left)
	var actedIn []string
	f.acted = func(tool string, el *item) {
		if tool == "open_app" {
			f.windows = append([]*screen{form(3, "opened")}, f.windows...)
			actedIn = append(actedIn, "open")
			return
		}
		actedIn = append(actedIn, el.Value)
		if len(actedIn) == 1 {
			f.windows = []*screen{left, ours} // the one left open comes to the front
		}
	}
	run(t, f, workflow(`
  - {id: edit, action: Edit., click: {window: Bank Accounts, name: Edit}}
  - {id: next, action: Next., click: {window: Bank Accounts, name: Next}}
  - {id: open, action: Open a new one., open: {app: Edge}}
  - {id: again, action: Edit the new one., click: {window: Bank Accounts, name: Edit}}
`), nil, nil)
	same(t, "acted in", actedIn, []string{"ours", "ours", "open", "opened"})
}

// TestAnIDPicksAmongLookAlikes checks that of several elements alike by
// role and name, a target with an id acts on the one with that id; that an
// id none has, as after the page changed, is left aside, so one element
// alike is still found; and that look-alikes none of which has the id
// fail the step as before.
func TestAnIDPicksAmongLookAlikes(t *testing.T) {
	f := newPretend(win(1, "edge", "Cash Account",
		&item{Token: "*", Role: "button", Name: "Go", ID: "account-go", Value: "account"},
		&item{Token: "*", Role: "button", Name: "Go", ID: "company-go", Value: "company"},
		&item{Token: "*", Role: "button", Name: "OK", ID: "ok-old", Value: "ok"},
	))
	var clicked []string
	f.acted = func(_ string, el *item) { clicked = append(clicked, el.Value) }
	s := run(t, f, workflow(`
  - {id: company, action: Search the companies., click: {window: Cash Account, name: Go, id: company-go}}
  - {id: ok, action: OK., click: {window: Cash Account, name: OK, id: ok-new}}
  - {id: gone, action: Search., click: {window: Cash Account, name: Go, id: unit-go}}
`), nil, nil)
	same(t, "clicked", clicked, []string{"company", "ok"})
	if want := `step gone: 2 elements are element "Go" in window "Cash Account": give nth to choose one`; s.why != want {
		t.Errorf("ended %q; want %q", s.why, want)
	}
}

// TestTheScreenIsReadAgainUntilTheTargetShows checks that a step reads the
// screen again, a pause apart, while its target is not there or not
// enabled yet, acts once it is, and fails, having read it five more times,
// when it never is, then once more for what the screen showed.
func TestTheScreenIsReadAgainUntilTheTargetShows(t *testing.T) {
	go1 := &item{Token: "*", Role: "button", Name: "Go", States: []string{"disabled"}}
	f := newPretend(win(1, "app", "Form"))
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool != "read_window" {
			return nil, nil
		}
		switch f.reads {
		case 1: // the second read shows Go, disabled; the fourth, enabled
			f.windows[0].items = []*item{go1}
		case 3:
			go1.States = nil
		}
		return nil, nil
	}
	s := run(t, f, workflow(`
  - {id: go, action: Go., click: {window: Form, role: button, name: Go}}
  - {id: stop, action: Stop., click: {window: Form, role: button, name: Stop}}
`), nil, nil)
	same(t, "actions", f.done(), []string{`click_element "Go"`})
	same(t, "events", s.lines(), []string{"step_started go", "step_done go", "step_started stop", `step_failed stop: no button "Stop" in window "Form"`})
	if n := f.count("read_window"); n != 4+1+rereads+1 {
		t.Errorf("read the window %d times; want 4 for Go and %d for Stop", n, 1+rereads+1)
	}
	if s.outcome != protocol.OutcomeFailed {
		t.Errorf("ended %s", s.outcome)
	}
}

// TestAGridCellIsACell checks that a target recorded as a grid's cell is
// found as a table's, and the other way round, as one reader names a
// cell a gridcell and the other a cell.
func TestAGridCellIsACell(t *testing.T) {
	f := newPretend(win(1, "edge", "Search and Select", &item{Token: "*", Role: "cell", Name: "No search conducted."}),
		win(2, "edge", "Report", &item{Token: "*", Role: "gridcell", Name: "Totals"}))
	s := run(t, f, workflow(`
  - {id: empty, action: Click the empty result., click: {window: Search and Select, role: gridcell, name: "No search conducted."}}
  - {id: totals, action: Click the totals., click: {window: Report, role: cell, name: Totals}}
`), nil, nil)
	if s.outcome != "done" {
		t.Errorf("ended %s: %s", s.outcome, s.why)
	}
}

// TestAHeadingIsTheTextAPersonReads checks that a target recorded as text
// is found as a heading, and one recorded as a heading as text: the page's
// own read names a heading so, while accessibility gives it as text, and a
// step recorded through one reader plays through the other.
func TestAHeadingIsTheTextAPersonReads(t *testing.T) {
	f := newPretend(win(1, "edge", "Swag Labs", &item{Role: "heading", Name: "Thank you for your order!"}),
		win(2, "edge", "Report", &item{Role: "text", Name: "Totals"}))
	s := run(t, f, workflow(`
  - {id: thanks, action: Wait for the thanks., wait_for: {window: Swag Labs, role: text, name: "Thank you for your order!"}}
  - {id: totals, action: Wait for the totals., wait_for: {window: Report, role: heading, name: Totals}}
`), nil, nil)
	if s.outcome != "done" {
		t.Errorf("ended %s: %s", s.outcome, s.why)
	}
}
