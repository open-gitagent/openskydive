// Tests for handing a step to the agent: only a step whose target is not on
// the screen goes to it, and the runner checks the step itself once the
// agent says it is done.

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// pretendAgent is a pretend agent: it keeps each step, task and value it
// is given, changes the pretend screen as the agent's own calls would (do),
// and answers taken, or err.
type pretendAgent struct {
	steps, tasks []string
	values       []string
	targets      []workflows.Target
	do           func()
	taken        Taken
	err          error
}

// Take keeps the step, its task and value, does what do does, and answers.
func (a *pretendAgent) Take(_ context.Context, t Task) (Taken, error) {
	a.steps = append(a.steps, t.Step)
	a.tasks = append(a.tasks, t.Text)
	a.values = append(a.values, t.Value)
	a.targets = append(a.targets, t.Target)
	if a.do != nil {
		a.do()
	}
	return a.taken, a.err
}

// notesApp is a notes window titled "Untitled - Notes", where the steps
// below look for "Report": its Save button, its Name field, and its Status
// line, which says "Not saved".
func notesApp() *pretend {
	return newPretend(win(1, "notes", "Untitled - Notes",
		&item{Token: "*", Role: "textbox", Name: "Name"},
		&item{Token: "*", Role: "button", Name: "Save"},
		&item{Role: "text", Name: "Status", Value: "Not saved"}))
}

// saveReport is a workflow whose one step saves the report, in a window
// titled Report, checking its Status says Saved after.
var saveReport = workflow(`
  - id: save
    action: Save the report.
    guide: The report window is the notes app's.
    click: {window: Report, role: button, name: Save}
    after:
      - {role: text, name: Status, value: Saved}
    timeout: 100ms
`)

// renamed is what the agent does in the notes app before it says it saved
// the report: the window is titled Report, and its Status says Saved.
func renamed(f *pretend) func() {
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.windows[0].title = "Report - Notes"
		f.element("Report - Notes", "Status").Value = "Saved"
	}
}

// TestAStepWhoseTargetIsNotOnTheScreenGoesToTheAgent checks that a step
// whose window is not open is handed to the agent with the step in words,
// why the runner could not do it, and its target, the one element Comm
// Head's guard lets the agent finish on; that the runner checks the step's
// after checks itself once the agent says it is done; and that the hand
// over is its own event and what the agent said a message.
func TestAStepWhoseTargetIsNotOnTheScreenGoesToTheAgent(t *testing.T) {
	f := notesApp()
	a := &pretendAgent{taken: Taken{Done: true}, do: renamed(f)}
	s := playText(t, context.Background(), f, a, saveReport, nil, nil, quick)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "events", s.lines(), []string{"step_started save", "step_handed save", "message save", "step_done save"})
	if len(a.tasks) != 1 {
		t.Fatalf("the agent was given %d tasks", len(a.tasks))
	}
	if want := (workflows.Target{Window: "Report", Role: "button", Name: "Save"}); !reflect.DeepEqual(a.targets[0], want) {
		t.Errorf("the agent was handed the target %+v, want %+v", a.targets[0], want)
	}
	for _, want := range []string{"Save the report.", "The report window is the notes app's.",
		`click the button "Save" in the window "Report"`, `the text "Status" holds "Saved"`, `no window whose title has "Report"`} {
		if !strings.Contains(a.tasks[0], want) {
			t.Errorf("the task does not say %q:\n%s", want, a.tasks[0])
		}
	}
}

// TestTheAgentReadsTheRecordedStepsAroundItsStep checks that a step handed
// to the agent comes with the workflow's recorded steps around it: those
// played before it and those still to come, so it does what the step
// needs and leaves the later steps to the workflow.
func TestTheAgentReadsTheRecordedStepsAroundItsStep(t *testing.T) {
	f := notesApp()
	a := &pretendAgent{taken: Taken{Done: true}, do: renamed(f)}
	w := workflow(`
  - id: name
    action: Put "Q3" in "Name".
    set: {window: Notes, role: textbox, name: Name, value: Q3}
  - id: save
    action: Save the report.
    click: {window: Report, role: button, name: Save}
    after:
      - {role: text, name: Status, value: Saved}
    timeout: 100ms
  - id: close
    action: Close the report.
    press: {window: Report, keys: ctrl+w}
`)
	playText(t, context.Background(), f, a, w, nil, nil, quick)
	if len(a.tasks) != 1 {
		t.Fatalf("the agent was given %d tasks", len(a.tasks))
	}
	for _, want := range []string{"Recorded before it", `name: Put "Q3" in "Name".`, "Still to come", "close: Close the report."} {
		if !strings.Contains(a.tasks[0], want) {
			t.Errorf("the task does not say %q:\n%s", want, a.tasks[0])
		}
	}
}

// TestWhatTheAgentDidIsWrittenOnceTheStepIsChecked checks that the actions
// the agent says it made for a step, as a recording's, are written as an
// agent_did event of the step once the runner has checked the step, so a
// person can make them the workflow's; and that a step the runner's check
// then fails writes none.
func TestWhatTheAgentDidIsWrittenOnceTheStepIsChecked(t *testing.T) {
	did := []protocol.Captured{{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Report", App: "notes", Role: "button", Name: "Save"}}}
	f := notesApp()
	a := &pretendAgent{taken: Taken{Done: true, Did: did}, do: renamed(f)}
	s := playText(t, context.Background(), f, a, saveReport, nil, nil, quick)
	same(t, "events", s.lines(), []string{"step_started save", "step_handed save", "message save", "agent_did save", "step_done save"})
	i := slices.IndexFunc(s.events, func(e protocol.Event) bool { return e.Kind == protocol.KindAgentDid })
	if i < 0 || len(s.events[i].Did) != 1 || s.events[i].Did[0].Target.Name != "Save" {
		t.Errorf("the agent_did event: %+v", s.events)
	}
	unchecked := &pretendAgent{taken: Taken{Done: true, Did: did}}
	s = playText(t, context.Background(), notesApp(), unchecked, saveReport, nil, nil, quick)
	if slices.ContainsFunc(s.events, func(e protocol.Event) bool { return e.Kind == protocol.KindAgentDid }) {
		t.Errorf("a step its check failed wrote what the agent did: %v", s.lines())
	}
}

// TestAfterTheAgentTheFrontWindowIsTakenAgain checks that once the agent
// has taken a step, a later step among windows titled alike acts in the
// front one, where the agent left the screen, not in the one the runner
// acted in before: the agent acts through calls of its own.
func TestAfterTheAgentTheFrontWindowIsTakenAgain(t *testing.T) {
	form := func(id int64, which string) *screen {
		return win(id, "edge", "Bank Accounts",
			&item{Token: "*", Role: "button", Name: "Edit", Value: which},
			&item{Token: "*", Role: "button", Name: "Next", Value: which})
	}
	ours, theirs := form(1, "ours"), form(2, "theirs")
	f := newPretend(ours, theirs)
	var actedIn []string
	f.acted = func(_ string, el *item) { actedIn = append(actedIn, el.Value) }
	a := &pretendAgent{taken: Taken{Done: true}, do: func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.windows = []*screen{theirs, ours} // the agent worked in the other window, now in front
	}}
	s := playText(t, context.Background(), f, a, workflow(`
  - {id: edit, action: Edit., click: {window: Bank Accounts, name: Edit}}
  - {id: approve, action: Approve., click: {window: Bank Accounts, name: Approve}}
  - {id: next, action: Next., click: {window: Bank Accounts, name: Next}}
`), nil, nil, quick)
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "acted in", actedIn, []string{"ours", "theirs"})
}

// TestWhatTheAgentDidIsChecked checks that a step the agent says it did
// fails when its checks do not hold, that one it says it could not do
// fails with its words, and one it could not be asked about with why; and
// that a set the agent did is checked by the field's value, in the front
// window when the step's own is still not there, as when the window was
// only titled otherwise.
func TestWhatTheAgentDidIsChecked(t *testing.T) {
	for _, c := range []struct {
		why   string
		steps string
		agent func(f *pretend) *pretendAgent
		want  string
	}{
		{"done, but the after check does not hold", saveReport,
			func(*pretend) *pretendAgent { return &pretendAgent{taken: Taken{Done: true}} },
			`step save: the agent says it did the step, but waited 100ms: after 1: text "Status" in window "Untitled - Notes" holds "Not saved", not "Saved"`},
		{"needs a person", saveReport,
			func(*pretend) *pretendAgent {
				return &pretendAgent{taken: Taken{Why: "a dialog asks whether to replace the old report"}}
			},
			"step save: the agent could not do the step: a dialog asks whether to replace the old report"},
		{"gitagent failed", saveReport,
			func(*pretend) *pretendAgent { return &pretendAgent{err: errors.New("gitagent stopped: exit status 1")} },
			"step save: the agent could not take the step: gitagent stopped: exit status 1"},
		{"a set done with another value", workflow(`
  - id: name
    action: Name the report.
    set: {window: Report, role: textbox, name: Name, value: Q3}
`),
			func(f *pretend) *pretendAgent {
				return &pretendAgent{taken: Taken{Done: true}, do: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.windows[0].title = "Report - Notes"
					f.element("Report - Notes", "Name").Value = "Q2"
				}}
			},
			`step name: the agent says it did the step, but textbox "Name" in window "Report - Notes" holds "Q2", not "Q3"`},
	} {
		f := notesApp()
		s := playText(t, context.Background(), f, c.agent(f), c.steps, nil, nil, quick)
		if s.outcome != protocol.OutcomeFailed || s.why != c.want {
			t.Errorf("%s: ended %s, %q\nwant failed, %q", c.why, s.outcome, s.why, c.want)
		}
	}

	f := notesApp()
	a := &pretendAgent{taken: Taken{Done: true}, do: func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.element("Untitled - Notes", "Name").Value = "Q3"
	}}
	s := playText(t, context.Background(), f, a, workflow(`
  - id: name
    action: Name the report.
    set: {window: Report, role: textbox, name: Name, value: Q3}
`), nil, nil, quick)
	if s.outcome != protocol.OutcomeDone || !strings.Contains(a.tasks[0], `put "Q3" in the textbox "Name" in the window "Report"`) {
		t.Errorf("a set the agent did in a window titled otherwise: ended %s, %q; task %q", s.outcome, s.why, a.tasks)
	}
}

// TestOnlyALostTargetGoesToTheAgent checks that a step is not handed to the
// agent when its target is there but not as a check wants it, when several
// elements match it, when an after check's element is not there once the
// step has acted (handing it over would act twice), or when the guard
// refused its call: the step fails as it would with no agent.
func TestOnlyALostTargetGoesToTheAgent(t *testing.T) {
	refuse := func(f *pretend) {
		f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
			if tool == "click_element" {
				return nil, errors.New("refused: the session does not allow click_element")
			}
			return nil, nil
		}
	}
	twoSaves := func(f *pretend) {
		f.windows[0].items = append(f.windows[0].items, &item{Token: "*", Role: "button", Name: "Save", Parent: -1})
	}
	for _, c := range []struct {
		why    string
		steps  string
		change func(f *pretend)
	}{
		{"a check that does not hold", workflow(`
  - id: save
    action: Save the report.
    click: {window: Notes, role: button, name: Save}
    expect:
      - {role: textbox, name: Name, value: Q3}
`), nil},
		{"several elements alike", workflow(`
  - {id: save, action: Save the report., click: {window: Notes, role: button, name: Save}}
`), twoSaves},
		{"an after check whose window is not there, once the step has acted", workflow(`
  - id: save
    action: Save the report.
    click: {window: Notes, role: button, name: Save}
    after:
      - {window: Report, role: text, name: Status, value: Saved}
    timeout: 100ms
`), nil},
		{"a call the guard refused", workflow(`
  - {id: save, action: Save the report., click: {window: Notes, role: button, name: Save}}
`), refuse},
	} {
		f := notesApp()
		if c.change != nil {
			c.change(f)
		}
		a := &pretendAgent{taken: Taken{Done: true}}
		s := playText(t, context.Background(), f, a, c.steps, nil, nil, quick)
		if s.outcome != protocol.OutcomeFailed || len(a.steps) > 0 {
			t.Errorf("%s: ended %s, %q; handed to the agent %v", c.why, s.outcome, s.why, a.steps)
		}
	}
}

// TestALookingStepTheAgentSaysIsDoneMustShowWhatItLooksFor checks that a
// wait_for or a find the agent says is done is done only when what it
// looks for is on the screen, in its own window: they act on nothing, so
// no other window can stand in for theirs.
func TestALookingStepTheAgentSaysIsDoneMustShowWhatItLooksFor(t *testing.T) {
	for _, steps := range []string{workflow(`
  - id: paid
    action: Wait for the payment to be confirmed.
    wait_for: {window: Payment confirmed}
    timeout: 100ms
`), workflow(`
  - id: status
    action: Read the report's status.
    find: {window: Report, role: text, name: Status, capture: status}
`)} {
		f := notesApp()
		s := playText(t, context.Background(), f, &pretendAgent{taken: Taken{Done: true}}, steps, nil, nil, quick)
		if s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "the agent says it did the step, but") {
			t.Errorf("ended %s, %q", s.outcome, s.why)
		}
	}
}

// TestASealedValueTheAgentTypedIsChecked checks that a sealed value the
// agent says it put in a field is checked once it is done: a field the
// screen reads shows it by its reference, as the guard scrubs the read; a
// password field, whose value is never read, must have had the value set
// by the agent's own fill (Taken.Did). A step whose field shows nothing of
// it, or a password field the agent left alone, fails, rather than end
// done with nothing typed.
func TestASealedValueTheAgentTypedIsChecked(t *testing.T) {
	setPIN := []protocol.Captured{{Kind: protocol.CapturedSet, Target: protocol.Target{Role: "textbox", Name: "Name"}, Value: "⟪pin⟫"}}
	for _, c := range []struct {
		why       string
		shows     string
		protected bool
		did       []protocol.Captured
		want      string
	}{
		{"a field that shows it", "⟪pin⟫", false, nil, protocol.OutcomeDone},
		{"a field left empty", "", false, nil, protocol.OutcomeFailed},
		{"a password field the agent filled", "", true, setPIN, protocol.OutcomeDone},
		{"a password field the agent left alone", "", true, nil, protocol.OutcomeFailed},
	} {
		f := notesApp()
		a := &pretendAgent{taken: Taken{Done: true, Did: c.did}, do: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			name := f.element("Untitled - Notes", "Name")
			name.Value = c.shows
			if c.protected {
				name.States = append(name.States, "protected")
			}
		}}
		s := playText(t, context.Background(), f, a, `name: Test
system: windows
inputs:
  - {name: pin, type: sealed}
steps:
  - id: pin
    action: Type the PIN.
    set: {window: Report, role: textbox, name: Name, value: "${{ inputs.pin }}"}
`, map[string]string{"pin": "4412-9"}, nil, quick)
		if s.outcome != c.want || !strings.Contains(a.tasks[0], `put "⟪pin⟫"`) {
			t.Errorf("%s: ended %s, %q; want %s", c.why, s.outcome, s.why, c.want)
		}
	}
}

// TestTheTaskIsInTheGuardsForm checks that the step goes to the agent as the
// guard lets text leave the computer: a value the guard holds, such as an
// account number it found on the screen, as its reference.
func TestTheTaskIsInTheGuardsForm(t *testing.T) {
	f := notesApp()
	f.scrub = func(text string) string { return strings.ReplaceAll(text, "GB82WEST12345698765432", "⟪found_1⟫") }
	a := &pretendAgent{taken: Taken{Why: "no Report window"}}
	playText(t, context.Background(), f, a, workflow(`
  - id: save
    action: Save the report for GB82WEST12345698765432.
    click: {window: Report, role: button, name: Save}
`), nil, nil, quick)
	if len(a.tasks) != 1 || strings.Contains(a.tasks[0], "GB82WEST") || !strings.Contains(a.tasks[0], "⟪found_1⟫") {
		t.Errorf("tasks %q", a.tasks)
	}
}

// TestTheTaskCarriesItsStepsOwnValue checks that a step goes to the agent
// with its own value in the guard's form, a sealed one and one the guard
// found among them as their references, which the guard lets the agent
// type; and a step with no value with none.
func TestTheTaskCarriesItsStepsOwnValue(t *testing.T) {
	for _, c := range []struct {
		steps  string
		inputs map[string]string
		want   string
	}{
		{`name: Test
system: windows
inputs:
  - {name: pin, type: sealed}
steps:
  - id: pin
    action: Type the PIN.
    set: {window: Report, role: textbox, name: Name, value: "${{ inputs.pin }}"}
`, map[string]string{"pin": "4412-9"}, "⟪pin⟫"},
		{workflow(`
  - id: account
    action: Put the account in.
    set: {window: Report, role: textbox, name: Name, value: GB82WEST12345698765432}
`), nil, "⟪found_1⟫"},
		{saveReport, nil, ""},
	} {
		f := notesApp()
		f.scrub = func(text string) string { return strings.ReplaceAll(text, "GB82WEST12345698765432", "⟪found_1⟫") }
		a := &pretendAgent{taken: Taken{Why: "no Report window"}}
		playText(t, context.Background(), f, a, c.steps, c.inputs, nil, quick)
		if !slices.Equal(a.values, []string{c.want}) {
			t.Errorf("values %q, want %q", a.values, c.want)
		}
	}
}

// TestASetThatDoesNotTakeGoesToTheAgent checks that a set the field does
// not hold, set through accessibility and then typed, once, goes to the
// agent, which may get the value in by another way, and is then checked.
func TestASetThatDoesNotTakeGoesToTheAgent(t *testing.T) {
	f := notesApp()
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "fill_field" {
			return answer(`set s1:1 (textbox "Name") to "Q3", but it reads ""`, map[string]any{"route": "accessibility", "held": false}, true), nil
		}
		return nil, nil
	}
	f.acted = func(tool string, el *item) {
		if tool == "type_keys" {
			el.Value = "" // typed into, it does not take the keys either
		}
	}
	a := &pretendAgent{taken: Taken{Done: true}, do: func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.element("Untitled - Notes", "Name").Value = "Q3"
	}}
	s := playText(t, context.Background(), f, a, workflow(`
  - {id: name, action: Name the report., set: {window: Notes, name: Name, value: Q3}}
`), nil, nil, quick)
	if s.outcome != protocol.OutcomeDone || len(a.steps) != 1 || !strings.Contains(a.tasks[0], "reads") || f.count("type_keys") != 1 {
		t.Errorf("ended %s, %q; handed %v with %q", s.outcome, s.why, a.steps, a.tasks)
	}
}

// TestAClickThatDidNotReachItsElementGoesToTheAgent checks that a click
// the driver says did not reach its element (its answer's "reached":
// false), as one that landed on something over the button, goes to the
// agent, which may get the button pressed another way, and that the
// runner then checks the step's after checks itself.
func TestAClickThatDidNotReachItsElementGoesToTheAgent(t *testing.T) {
	f := notesApp()
	f.windows[0].title = "Report - Notes"
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			return answer(`the click did not reach s1:2 (button "Save"): the pointer landed elsewhere, and its page could not press it`,
				map[string]any{"route": "pointer", "reached": false}, true), nil
		}
		return nil, nil
	}
	a := &pretendAgent{taken: Taken{Done: true}, do: renamed(f)}
	s := playText(t, context.Background(), f, a, saveReport, nil, nil, quick)
	if s.outcome != protocol.OutcomeDone || len(a.steps) != 1 || !strings.Contains(a.tasks[0], "did not reach") {
		t.Fatalf("ended %s, %q; handed %v with %q", s.outcome, s.why, a.steps, a.tasks)
	}
	same(t, "events", s.lines(), []string{"step_started save", "step_handed save", "message save", "step_done save"})

	unchecked := &pretendAgent{taken: Taken{Done: true}}
	f = notesApp()
	f.windows[0].title = "Report - Notes"
	f.before = func(_ context.Context, tool string, _ map[string]any) (json.RawMessage, error) {
		if tool == "click_element" {
			return answer("the click did not reach s1:2", map[string]any{"reached": false}, true), nil
		}
		return nil, nil
	}
	s = playText(t, context.Background(), f, unchecked, saveReport, nil, nil, quick)
	if s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, "the agent says it did the step, but") {
		t.Errorf("a click the agent says it did but did not: ended %s, %q", s.outcome, s.why)
	}
}

// TestARowThatNeedsAPersonWaitsAndTheNextOnePlays checks that a row whose
// step the agent says a person must decide is parked: it ends
// needs_person with the agent's question and the step it reached, the
// next row plays, even under abort, as nothing failed, and the session
// ends needs_person, counting the rows that wait.
func TestARowThatNeedsAPersonWaitsAndTheNextOnePlays(t *testing.T) {
	f := formWithAdaAndAlan()
	a := &pretendAgent{taken: Taken{Person: true, Why: "Two people are named Grace: which one?"}}
	s := playText(t, context.Background(), f, a, rowsWorkflow("abort"), nil, people, quick)
	if s.outcome != protocol.OutcomeNeedsPerson || s.why != "2 of 3 rows done, 1 waiting for a person" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions", f.done(), []string{`click_element "Ada"`, `click_element "Alan"`, `send_key window "Form" key=escape`})
	for _, e := range s.events {
		if e.Kind == protocol.KindRowDone && e.Row == 2 &&
			(e.Outcome != protocol.OutcomeNeedsPerson || e.Step != "pick" || e.Text != "Two people are named Grace: which one?") {
			t.Errorf("row 2 ended %s at step %q, saying %q", e.Outcome, e.Step, e.Text)
		}
	}
}

// TestAStepThatNeedsAPersonOutsideARowEndsTheSession checks that a step
// outside a for_each that the agent says a person must decide ends the
// session needs_person, with the agent's question as why.
func TestAStepThatNeedsAPersonOutsideARowEndsTheSession(t *testing.T) {
	a := &pretendAgent{taken: Taken{Person: true, Why: "Which report?"}}
	s := playText(t, context.Background(), notesApp(), a, saveReport, nil, nil, quick)
	if s.outcome != protocol.OutcomeNeedsPerson || s.why != "Which report?" {
		t.Errorf("ended %s, %q", s.outcome, s.why)
	}
}

// TestABoxTheAgentTickedIsCheckedByItsState checks that a set of a box
// the agent took over is put to it as making the box so, and checked by
// whether the box is ticked, never by a value it does not hold.
func TestABoxTheAgentTickedIsCheckedByItsState(t *testing.T) {
	box := &item{Token: "*", Role: "checkbox", Name: "Sports"}
	f := newPretend(win(1, "msedge", "Hobbies", box))
	a := &pretendAgent{taken: Taken{Done: true}, do: func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		box.Name, box.States = "Sports", []string{"checked"}
	}}
	box.Name = "Sport" // renamed on the screen, so the step's target is lost
	s := playText(t, context.Background(), f, a, workflow(`
  - {id: tick, action: Tick Sports., set: {window: Hobbies, role: checkbox, name: Sports, value: checked}}
`), nil, nil, quick)
	if s.outcome != protocol.OutcomeDone || len(a.tasks) != 1 || !strings.Contains(a.tasks[0], `make the checkbox "Sports" in the window "Hobbies" checked`) {
		t.Errorf("ended %s, %q; told %q", s.outcome, s.why, a.tasks)
	}
}
