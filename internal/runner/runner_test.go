// Tests for playing a workflow: a step's events, rows under skip and
// abort, the session's limits, and calls the driver failed.

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// TestOneStepIsPlayedBetweenItsEvents plays a workflow of one open step and
// checks it becomes one open_app call, written between step_started, which
// says what the step does, and step_done; and that the session ends done.
func TestOneStepIsPlayedBetweenItsEvents(t *testing.T) {
	f := newPretend()
	s := run(t, f, workflow(`
  - id: open-notes
    action: Open the notes app.
    open: {app: Notes}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || s.why != "every step done" {
		t.Errorf("ended %s, %q; want done", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{"open_app name=Notes"})
	same(t, "events", s.lines(), []string{"step_started open-notes", "step_done open-notes"})
	if s.events[0].Text != "Open the notes app." {
		t.Errorf("step_started says %q, not the step's action", s.events[0].Text)
	}
}

// bankScreen is the finance app the bank account workflow plays on: its
// sign-in window, showing the company it signs in to, its main window, and
// its list of bank accounts, whose New button opens the New Bank Account
// form, window formID, which Submit saves and closes.
func bankScreen(formID int64) *pretend {
	f := newPretend(
		win(1, "finance", "Sign In",
			&item{Token: "*", Role: "combobox", Name: "Company", Value: "Acme Ltd"},
			&item{Token: "*", Role: "textbox", Name: "Password"},
			&item{Token: "*", Role: "button", Name: "Sign In"}),
		win(2, "finance", "Finance", &item{Role: "text", Name: "Company"}),
		win(3, "finance", "Bank Accounts",
			&item{Token: "*", Role: "button", Name: "New"},
			&item{Role: "text", Name: "Status"}),
	)
	f.acted = func(tool string, el *item) {
		switch {
		case el == nil:
		case el.Name == "Sign In":
			f.element("Finance", "Company").Value = "Acme Ltd"
		case el.Name == "New":
			f.element("Bank Accounts", "Status").Value = ""
			f.windows = append([]*screen{newAccountForm(formID)}, f.windows...)
		case el.Name == "Submit":
			f.windows = f.windows[1:]
			f.element("Bank Accounts", "Status").Value = "Saved"
		}
	}
	return f
}

// newAccountForm is a new, blank New Bank Account form, window id, with its
// lookup of bank branches and their sort codes.
func newAccountForm(id int64) *screen {
	return win(id, "finance", "New Bank Account",
		&item{Token: "*", Role: "textbox", Name: "Supplier"},
		&item{Role: "table", Name: "Branches"},
		&item{Role: "row", Depth: 1},
		&item{Token: "*", Role: "cell", Name: "Harbor", Depth: 2},
		&item{Token: "*", Role: "cell", Name: "Leeds", Depth: 2},
		&item{Token: "*", Role: "cell", Name: "Sort Code", Value: "20-00-00", Depth: 2},
		&item{Role: "row", Depth: 1},
		&item{Token: "*", Role: "cell", Name: "Harbor", Depth: 2},
		&item{Token: "*", Role: "cell", Name: "York", Depth: 2},
		&item{Token: "*", Role: "cell", Name: "Sort Code", Value: "20-11-11", Depth: 2},
		&item{Token: "*", Role: "textbox", Name: "Sort Code"},
		&item{Token: "*", Role: "textbox", Name: "Account Number"},
		&item{Token: "*", Role: "textbox", Name: "Approver PIN"},
		&item{Token: "*", Role: "checkbox", Name: "Active", States: []string{"checked"}},
		&item{Token: "*", Role: "button", Name: "Submit"},
	)
}

// TestTheBankAccountWorkflowPlaysEveryRow plays the full example workflow
// for two rows and checks every action it takes: a sealed value goes to
// the driver as its reference; the sort code captured from the lookup row
// that shows the row's bank and branch is typed; the approver's PIN is
// typed only for the large amount; the sign-in and the submit carry their
// expect checks; and each row ends done, as does the session.
func TestTheBankAccountWorkflowPlaysEveryRow(t *testing.T) {
	text, err := os.ReadFile("../workflows/testdata/bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	f := bankScreen(4)
	s := run(t, f, string(text), map[string]string{"approver_pin": "4321"}, []map[string]string{
		{"supplier": "Acme Supplies", "bank": "Harbor", "branch": "Leeds", "account_number": "11112222", "amount": "500"},
		{"supplier": "Bolt Ltd", "bank": "Harbor", "branch": "York", "account_number": "33334444", "amount": "25000"},
	})
	if s.outcome != protocol.OutcomeDone || s.why != "every row done" {
		t.Fatalf("ended %s, %q; events:\n%s", s.outcome, s.why, strings.Join(s.lines(), "\n"))
	}
	same(t, "actions", f.done(), []string{
		"open_app name=Finance",
		`fill_field "Password" value=⟪finance-password⟫`,
		`click_element "Sign In" expect[Company=Acme Ltd]`,
		`click_element "New"`,
		`fill_field "Supplier" value=Acme Supplies`,
		`send_shortcut "Sort Code" keys=[ctrl+a]`,
		`type_keys "Sort Code" text=20-00-00`,
		`fill_field "Account Number" value=⟪account_number_1⟫`,
		`send_key "Account Number" key=tab`,
		`click_element "Submit" expect[Supplier=Acme Supplies; Account Number=⟪account_number_1⟫; Active checked=true]`,
		`click_element "New"`,
		`fill_field "Supplier" value=Bolt Ltd`,
		`send_shortcut "Sort Code" keys=[ctrl+a]`,
		`type_keys "Sort Code" text=20-11-11`,
		`fill_field "Account Number" value=⟪account_number_2⟫`,
		`fill_field "Approver PIN" value=⟪approver_pin⟫`,
		`send_key "Account Number" key=tab`,
		`click_element "Submit" expect[Supplier=Bolt Ltd; Account Number=⟪account_number_2⟫; Active checked=true]`,
	})
	var rows []string
	for _, line := range s.lines() {
		if strings.HasPrefix(line, "row_done") || strings.Contains(line, "approver-pin") {
			rows = append(rows, line)
		}
	}
	same(t, "row events", rows, []string{
		"row_done row 1 done",
		"step_started row 2 approver-pin", "step_done row 2 approver-pin",
		"row_done row 2 done",
	})
}

// rowsWorkflow is a workflow that types each row's name in a form, then
// closes the form, under on_step_failure given.
func rowsWorkflow(onFailure string) string {
	return `name: Rows
system: windows
inputs:
  - {name: people, type: rows, columns: [name]}
error_handling: {on_step_failure: ` + onFailure + `}
steps:
  - id: each
    action: Pick each person.
    for_each:
      rows: people
      steps:
        - id: pick
          action: Pick the person.
          click: {window: Form, role: button, name: "${{ row.name }}"}
  - id: close
    action: Close the form.
    press: {window: Form, keys: escape}
`
}

// people are the rows rowsWorkflow plays, the second of whom the form
// does not show.
var people = []map[string]string{{"name": "Ada"}, {"name": "Grace"}, {"name": "Alan"}}

// formWithAdaAndAlan is the form rowsWorkflow plays on.
func formWithAdaAndAlan() *pretend {
	return newPretend(win(1, "app", "Form",
		&item{Token: "*", Role: "button", Name: "Ada"},
		&item{Token: "*", Role: "button", Name: "Alan"}))
}

// TestASkippedRowFailsAloneAndTheNextOnePlays checks on_step_failure skip:
// the row whose step fails ends failed, the next row plays, the steps
// after the for_each play too, and the session ends failed, counting the
// failed rows.
func TestASkippedRowFailsAloneAndTheNextOnePlays(t *testing.T) {
	f := formWithAdaAndAlan()
	s := run(t, f, rowsWorkflow("skip"), nil, people)
	if s.outcome != protocol.OutcomeFailed || s.why != "1 of 3 rows failed" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`click_element "Ada"`, `click_element "Alan"`, `send_key window "Form" key=escape`})
	same(t, "events", s.lines(), []string{
		"step_started each",
		"step_started row 1 pick", "step_done row 1 pick", "row_done row 1 done",
		`step_started row 2 pick`, `step_failed row 2 pick: no button "Grace" in window "Form"`, "row_done row 2 failed",
		"step_started row 3 pick", "step_done row 3 pick", "row_done row 3 done",
		"step_done each",
		"step_started close", "step_done close",
	})
}

// TestAbortEndsTheSessionAtTheFirstFailedStep checks on_step_failure
// abort: the row whose step fails ends failed, no later row or step plays,
// and the session ends failed, saying which step failed and why.
func TestAbortEndsTheSessionAtTheFirstFailedStep(t *testing.T) {
	f := formWithAdaAndAlan()
	s := run(t, f, rowsWorkflow("abort"), nil, people)
	want := `step pick: no button "Grace" in window "Form"`
	if s.outcome != protocol.OutcomeFailed || s.why != want {
		t.Errorf("ended %s, %q; want failed, %q", s.outcome, s.why, want)
	}
	same(t, "actions", f.done(), []string{`click_element "Ada"`})
	same(t, "events", s.lines(), []string{
		"step_started each",
		"step_started row 1 pick", "step_done row 1 pick", "row_done row 1 done",
		`step_started row 2 pick`, `step_failed row 2 pick: no button "Grace" in window "Form"`, "row_done row 2 failed",
		`step_failed each: step pick: no button "Grace" in window "Form"`,
	})
}

// TestARowReadsOnlyWhatItCaptured checks that a value a row captured is
// that row's alone: the next row, whose find fails, cannot type the value
// the row before it captured.
func TestARowReadsOnlyWhatItCaptured(t *testing.T) {
	f := newPretend(win(1, "app", "Form",
		&item{Token: "*", Role: "textbox", Name: "Code"},
		&item{Role: "text", Name: "Ada", Value: "A-1"}))
	s := run(t, f, `name: Codes
system: windows
inputs:
  - {name: people, type: rows, columns: [name]}
error_handling: {on_step_failure: skip}
steps:
  - id: each
    action: Type each person's code.
    for_each:
      rows: people
      steps:
        - id: code
          action: Find the person's code.
          find: {window: Form, role: text, name: "${{ row.name }}", capture: code}
        - id: type
          action: Type the code.
          set: {window: Form, name: Code, value: "${{ captured.code }}"}
`, nil, []map[string]string{{"name": "Ada"}, {"name": "Grace"}})
	same(t, "actions", f.done(), []string{`fill_field "Code" value=A-1`})
	if s.outcome != protocol.OutcomeFailed || s.why != "1 of 2 rows failed" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
}

// threeSteps is a workflow of three clicks on the Go button.
var threeSteps = `name: Three
system: windows
limits: {max_steps: 2}
steps:
  - {id: one, action: Go once., click: {window: Form, name: Go}}
  - {id: two, action: Go twice., click: {window: Form, name: Go}}
  - {id: three, action: Go thrice., click: {window: Form, name: Go}}
`

// goForm is a form with a Go button.
func goForm() *pretend {
	return newPretend(win(1, "app", "Form", &item{Token: "*", Role: "button", Name: "Go"}))
}

// TestMaxStepsEndsTheSession checks that limits.max_steps ends the session
// failed, saying so, before the step past the limit starts.
func TestMaxStepsEndsTheSession(t *testing.T) {
	f := goForm()
	s := run(t, f, threeSteps, nil, nil)
	if s.outcome != protocol.OutcomeFailed || s.why != "the session reached limits.max_steps (2)" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "events", s.lines(), []string{"step_started one", "step_done one", "step_started two", "step_done two"})
}

// TestMaxMinutesEndsTheSession checks that limits.max_minutes ends the
// session failed, saying so, and fails the step it cut short.
func TestMaxMinutesEndsTheSession(t *testing.T) {
	s := playText(t, context.Background(), goForm(), nil, workflow(`
  - id: wait
    action: Wait for a window that never comes.
    wait_for: {window: Never}
    timeout: 10m
`)+"limits: {max_minutes: 1}\n", nil, nil, timing{pause: time.Millisecond, minute: 50 * time.Millisecond})
	want := "step wait: the session ran past limits.max_minutes (1)"
	if s.outcome != protocol.OutcomeFailed || s.why != want {
		t.Errorf("ended %s, %q; want failed, %q", s.outcome, s.why, want)
	}
	same(t, "events", s.lines(), []string{"step_started wait", "step_failed wait: the session ran past limits.max_minutes (1)"})
}

// TestACallThatNeverReachedTheDriverFailsItsStep checks that a call that
// failed with ErrNotSent fails its step with that error, and is never sent
// again by the runner: Comm Head's driver has resent it while it could.
func TestACallThatNeverReachedTheDriverFailsItsStep(t *testing.T) {
	f := goForm()
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			return nil, fmt.Errorf("call click_element: %w: Comm Head stopped the driver", ErrNotSent)
		}
		return nil, nil
	}
	s := run(t, f, workflow("  - {id: go, action: Go., click: {window: Form, name: Go}}\n"), nil, nil)
	if s.outcome != protocol.OutcomeFailed || s.why != "step go: call click_element: the call never reached the driver: Comm Head stopped the driver" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	if n := f.count("click_element"); n != 1 {
		t.Errorf("the click was sent %d times; want once", n)
	}
}

// TestADriverThatStoppedMidActionEndsTheSession checks that an action the
// driver had when it stopped is never sent again and ends the session
// failed, though the workflow skips failed rows, since the action may have
// happened.
func TestADriverThatStoppedMidActionEndsTheSession(t *testing.T) {
	f := formWithAdaAndAlan()
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			return nil, fmt.Errorf("call click_element: %w: it crashed", ErrDriverStopped)
		}
		return nil, nil
	}
	s := run(t, f, rowsWorkflow("skip"), nil, people)
	if s.outcome != protocol.OutcomeFailed || !strings.HasSuffix(s.why, "it may have acted, so the session ends") {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	if n := f.count("click_element"); n != 1 {
		t.Errorf("the click was sent %d times; want once", n)
	}
	same(t, "events", s.lines()[1:], []string{
		"step_started row 1 pick",
		"step_failed row 1 pick: call click_element: the driver stopped before it answered: it crashed: it may have acted, so the session ends",
		"row_done row 1 failed",
		"step_failed each: step pick: call click_element: the driver stopped before it answered: it crashed: it may have acted, so the session ends",
	})
}

// TestAStopEndsTheSessionStopped checks that a session whose context ends
// while a step acts ends stopped, its row stopped, and no step failed: a
// person's stop is no failure of the step it cut short.
func TestAStopEndsTheSessionStopped(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	f := formWithAdaAndAlan()
	f.before = func(ctx context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			stop()
			return nil, ctx.Err()
		}
		return nil, nil
	}
	s := playText(t, ctx, f, nil, rowsWorkflow("skip"), nil, people, quick)
	if s.outcome != protocol.OutcomeStopped {
		t.Errorf("ended %s, %q; want stopped", s.outcome, s.why)
	}
	same(t, "events", s.lines()[1:], []string{"step_started row 1 pick", "row_done row 1 stopped"})
}

// stopWhilePaused is a person who pauses the session before the step
// numbered at (from 1), then stops it while it waits.
type stopWhilePaused struct {
	at, asked int
	stop      context.CancelFunc
}

// Before waits, as a pause does, until the stop ends ctx, when asked for
// the step at.
func (p *stopWhilePaused) Before(ctx context.Context, _ string) (int, error) {
	p.asked++
	if p.asked == p.at {
		p.stop()
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return 0, nil
}

// TestAStopWhilePausedFailsNoStep checks that stopping a session paused
// before a step of a row ends it stopped, the row stopped, with no
// step_failed for the for_each that holds the row: nothing failed.
func TestAStopWhilePausedFailsNoStep(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	s := playSteered(t, ctx, formWithAdaAndAlan(), nil, rowsWorkflow("skip"), nil, people, quick, &stopWhilePaused{at: 2, stop: stop})
	if s.outcome != protocol.OutcomeStopped {
		t.Errorf("ended %s, %q; want stopped", s.outcome, s.why)
	}
	same(t, "events", s.lines(), []string{"step_started each", "step_started row 1 pick", "step_done row 1 pick", "row_done row 1 done", "row_done row 2 stopped"})
}

// TestAToolsOwnFailureFailsTheStepWithWhatItSaid checks that a tool that
// ran and failed fails its step with the tool's own words.
func TestAToolsOwnFailureFailsTheStepWithWhatItSaid(t *testing.T) {
	f := newPretend()
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		return answer("no app named Notes: find_apps lists them", nil, true), nil
	}
	s := run(t, f, workflow("  - {id: open, action: Open Notes., open: {app: Notes}}\n"), nil, nil)
	same(t, "events", s.lines(), []string{"step_started open", "step_failed open: open_app: no app named Notes: find_apps lists them"})
	if s.outcome != protocol.OutcomeFailed || s.why != "step open: open_app: no app named Notes: find_apps lists them" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
}

// TestACallTheGuardRefusedFailsItsStepOnly checks that a call refused
// before the driver, by the guard, fails its step, never tried again,
// and under skip only its row.
func TestACallTheGuardRefusedFailsItsStepOnly(t *testing.T) {
	f := formWithAdaAndAlan()
	refused := false
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" && !refused {
			refused = true
			return nil, errors.New("refused: the session does not allow click_element")
		}
		return nil, nil
	}
	s := run(t, f, rowsWorkflow("skip"), nil, []map[string]string{{"name": "Ada"}, {"name": "Alan"}})
	if s.outcome != protocol.OutcomeFailed || s.why != "1 of 2 rows failed" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "row 1's step", s.lines()[1:4], []string{
		"step_started row 1 pick", "step_failed row 1 pick: refused: the session does not allow click_element", "row_done row 1 failed",
	})
	same(t, "actions", f.done(), []string{`click_element "Alan"`, `send_key window "Form" key=escape`})
}

// TestAnEventNotWrittenEndsTheSession checks that the session ends failed,
// before the step acts, when its step_started cannot be written.
func TestAnEventNotWrittenEndsTheSession(t *testing.T) {
	f := goForm()
	w, err := workflows.Parse([]byte(workflow("  - {id: go, action: Go., click: {window: Form, name: Go}}\n")))
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Bind(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	outcome, why := play(context.Background(), f, nil, w, b, "", func(protocol.Event) (protocol.Event, error) {
		return protocol.Event{}, errors.New("disk full")
	}, nil, quick)
	if outcome != protocol.OutcomeFailed || why != "write the step_started event: disk full" || len(f.done()) > 0 {
		t.Errorf("ended %s, %q, actions %v", outcome, why, f.done())
	}
}

// leaveRow is a person who asks, before the step numbered at (from 1), to
// leave row.
type leaveRow struct {
	at, row, asked int
}

// Before gives row to leave when it is asked for the step at.
func (l *leaveRow) Before(context.Context, string) (int, error) {
	l.asked++
	if l.asked == l.at {
		return l.row, nil
	}
	return 0, nil
}

// TestARowAPersonLeavesEndsSkippedAndTheNextOnePlays checks that a row a
// person tells the session to leave ends skipped before its next step
// starts, that it fails nothing, even under abort, and that the session
// ends done, saying how many rows a person left.
func TestARowAPersonLeavesEndsSkippedAndTheNextOnePlays(t *testing.T) {
	f := formWithAdaAndAlan()
	s := playSteered(t, context.Background(), f, nil, rowsWorkflow("abort"), nil, people, quick, &leaveRow{at: 2, row: 2})
	if s.outcome != protocol.OutcomeDone || s.why != "2 of 3 rows done, 1 left by a person" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`click_element "Ada"`, `click_element "Alan"`, `send_key window "Form" key=escape`})
	same(t, "events", s.lines(), []string{
		"step_started each",
		"step_started row 1 pick", "step_done row 1 pick", "row_done row 1 done",
		"row_done row 2 skipped",
		"step_started row 3 pick", "step_done row 3 pick", "row_done row 3 done",
		"step_done each",
		"step_started close", "step_done close",
	})
}

// TestASkipOfARowThatEndedLeavesNoOther checks that a skip of a row that
// ended already, asked as its last step played, is let go: the next row
// plays whole.
func TestASkipOfARowThatEndedLeavesNoOther(t *testing.T) {
	f := formWithAdaAndAlan()
	s := playSteered(t, context.Background(), f, nil, rowsWorkflow("skip"), nil, people, quick, &leaveRow{at: 3, row: 1})
	same(t, "actions", f.done(), []string{`click_element "Ada"`, `click_element "Alan"`, `send_key window "Form" key=escape`})
	if s.outcome != protocol.OutcomeFailed || s.why != "1 of 3 rows failed" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
}

// TestAFailedRowBringsTheAppBackToWhereARowStarts checks that after a row
// fails, the open steps before the for_each play again before the next
// row, so it starts where the recording did, not on the screen the failed
// row left; a row that is done goes on where it is.
func TestAFailedRowBringsTheAppBackToWhereARowStarts(t *testing.T) {
	f := newPretend(win(1, "app", "Form",
		&item{Token: "*", Role: "button", Name: "Ada"},
		&item{Token: "*", Role: "button", Name: "Linus"}))
	s := run(t, f, `name: Picks
system: windows
inputs:
  - {name: people, type: rows, columns: [name]}
error_handling: {on_step_failure: skip}
steps:
  - {id: open, action: Open the app., open: {app: app}}
  - id: each
    action: Pick each person.
    for_each:
      rows: people
      steps:
        - {id: pick, action: Pick the person., click: {window: Form, name: "${{ row.name }}"}}
`, nil, []map[string]string{{"name": "Ada"}, {"name": "Grace"}, {"name": "Linus"}})
	same(t, "actions", f.done(), []string{"open_app name=app", `click_element "Ada"`, "open_app name=app", `click_element "Linus"`})
	if s.outcome != protocol.OutcomeFailed || s.why != "1 of 3 rows failed" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
}

// TestAFailedStepSaysWhatTheScreenShowed checks that a step that fails
// carries what the front window showed then, its elements a line each,
// for a person to see why; and that a step done carries nothing.
func TestAFailedStepSaysWhatTheScreenShowed(t *testing.T) {
	f := formWithAdaAndAlan()
	s := run(t, f, rowsWorkflow("skip"), nil, people)
	for _, e := range s.events {
		switch {
		case e.Kind == protocol.KindStepFailed && e.Row == 2:
			if !strings.Contains(e.Seen, `button "Ada"`) || !strings.Contains(e.Seen, `button "Alan"`) || !strings.Contains(e.Seen, `window "Form"`) {
				t.Errorf("the failed step saw %q", e.Seen)
			}
		case e.Seen != "":
			t.Errorf("%s of row %d saw %q", e.Kind, e.Row, e.Seen)
		}
	}
}

// TestAFailedStepShowsTheWindowTheRunWasIn checks that what a failed step
// saw is the window the run last acted in, not whichever is in front, as a
// taskbar always is on Windows.
func TestAFailedStepShowsTheWindowTheRunWasIn(t *testing.T) {
	f := newPretend(
		win(9, "explorer", "Taskbar", &item{Token: "*", Role: "button", Name: "Start"}),
		win(1, "app", "Form", &item{Token: "*", Role: "button", Name: "Ada"}))
	s := run(t, f, workflow(`
  - {id: ada, action: Pick Ada., click: {window: Form, role: button, name: Ada}}
  - {id: grace, action: Pick Grace., click: {window: Form, role: button, name: Grace}}
`), nil, nil)
	for _, e := range s.events {
		if e.Kind == protocol.KindStepFailed && (!strings.Contains(e.Seen, `window "Form"`) || strings.Contains(e.Seen, "Start")) {
			t.Errorf("the failed step saw %q", e.Seen)
		}
	}
}

// TestAFirstStepThatFailsShowsItsOwnWindow checks that a step failing
// before the run acted anywhere shows the window it names, not the front
// one, which on Windows is the taskbar.
func TestAFirstStepThatFailsShowsItsOwnWindow(t *testing.T) {
	f := newPretend(
		win(9, "explorer", "Taskbar", &item{Token: "*", Role: "button", Name: "Start"}),
		win(1, "app", "Form", &item{Token: "*", Role: "button", Name: "Ada"}))
	s := run(t, f, workflow(`
  - {id: grace, action: Pick Grace., click: {window: Form, role: button, name: Grace}}
`), nil, nil)
	failed := false
	for _, e := range s.events {
		if e.Kind == protocol.KindStepFailed {
			failed = true
			if !strings.Contains(e.Seen, `window "Form"`) || strings.Contains(e.Seen, "Start") {
				t.Errorf("the failed first step saw %q", e.Seen)
			}
		}
	}
	if !failed {
		t.Error("the step did not fail")
	}
}

// TestEachRowStartsWhereTheFirstDid checks that a for_each with restart:
// each_row plays the workflow's open steps before it again before every
// row after the first, though no row failed, and that one without plays
// them once.
func TestEachRowStartsWhereTheFirstDid(t *testing.T) {
	file := func(restart string) string {
		return `name: Test
system: windows
inputs:
  - {name: rows, type: rows, columns: [name]}
steps:
  - {id: open, action: Open the form., open: {app: Forms}}
  - id: each
    action: For each row.
    for_each:
      rows: rows` + restart + `
      steps:
        - {id: name, action: Put the name., set: {window: Form, name: Name, value: "${{ row.name }}"}}
`
	}
	rows := []map[string]string{{"name": "Ada"}, {"name": "Alan"}, {"name": "Grace"}}
	for restart, opens := range map[string]int{"\n      restart: each_row": 3, "": 1} {
		f := newPretend(win(1, "forms", "Form", &item{Token: "*", Role: "textbox", Name: "Name"}))
		s := run(t, f, file(restart), nil, rows)
		if s.outcome != protocol.OutcomeDone || f.count("open_app") != opens {
			t.Errorf("restart %q: ended %s: %s; opened %d times, want %d", restart, s.outcome, s.why, f.count("open_app"), opens)
		}
	}
}

// TestEachRowSignsInAgainWhenItsScreenAsksForIt checks that with restart:
// each_row, the steps before the rows that are not opens, as a sign-in,
// play again before a row whose first element the start page does not
// show, as an app that signed out; and not when it does, as an app that
// kept the session.
func TestEachRowSignsInAgainWhenItsScreenAsksForIt(t *testing.T) {
	file := `name: Shop
system: windows
inputs:
  - {name: rows, type: rows, columns: [item]}
steps:
  - {id: open, action: Open the shop., open: {app: Shop}}
  - {id: user, action: Put the user., set: {window: Shop, role: textbox, name: User, value: standard}}
  - {id: login, action: Sign in., click: {window: Shop, role: button, name: Sign in}}
  - id: each
    action: For each row.
    for_each:
      rows: rows
      restart: each_row
      steps:
        - {id: add, action: Add the item., click: {window: Shop, role: button, name: "Add ${{ row.item }}"}}
`
	rows := []map[string]string{{"item": "Backpack"}, {"item": "Light"}}
	for _, keeps := range []bool{false, true} {
		shop := win(1, "shop", "Shop")
		signIn := []*item{{Token: "*", Role: "textbox", Name: "User"}, {Token: "*", Role: "button", Name: "Sign in"}}
		items := []*item{{Token: "*", Role: "button", Name: "Add Backpack"}, {Token: "*", Role: "button", Name: "Add Light"}}
		shop.items = signIn
		f := newPretend(shop)
		signedIn := false
		f.acted = func(tool string, el *item) {
			switch {
			case tool == "open_app" && (!keeps || !signedIn):
				shop.items, signedIn = signIn, false
			case el != nil && el.Name == "Sign in":
				shop.items, signedIn = items, true
			}
		}
		s := run(t, f, file, nil, rows)
		if s.outcome != protocol.OutcomeDone {
			t.Errorf("keeps the session %v: ended %s: %s", keeps, s.outcome, s.why)
		}
		want := 2
		if keeps {
			want = 1
		}
		if got := f.count("fill_field"); got != want {
			t.Errorf("keeps the session %v: signed in %d times, want %d", keeps, got, want)
		}
	}
}
