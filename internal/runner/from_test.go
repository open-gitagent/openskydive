// Tests for a play that starts at a step: the steps before it are left
// out, for a person trying one part of a workflow again.

package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// lettersWorkflow is a workflow that presses A, then for each row X, and,
// only when the screen shows Ready, Y, otherwise N, and last Z.
const lettersWorkflow = `name: Letters
system: windows
inputs:
  - {name: people, type: rows, columns: [name]}
steps:
  - {id: a, action: Press A., click: {window: Form, role: button, name: A}}
  - id: each
    action: For each person.
    for_each:
      rows: people
      steps:
        - {id: x, action: Press X., click: {window: Form, role: button, name: X}}
        - id: ready
          action: Only when ready.
          if:
            shows: {window: Form, role: text, name: Ready}
            then:
              - {id: y, action: Press Y., click: {window: Form, role: button, name: Y}}
            else:
              - {id: n, action: Press N., click: {window: Form, role: button, name: N}}
              - {id: m, action: Press M., click: {window: Form, role: button, name: M}}
  - {id: z, action: Press Z., click: {window: Form, role: button, name: Z}}
`

// letters is a Form window with a button for each letter, showing Ready.
func letters() *pretend {
	items := []*item{{Role: "text", Name: "Ready"}}
	for _, name := range []string{"A", "X", "Y", "N", "M", "Z"} {
		items = append(items, &item{Token: "*", Role: "button", Name: name})
	}
	return newPretend(win(1, "app", "Form", items...))
}

// playFrom plays lettersWorkflow for two rows on f, starting at the step
// from.
func playFrom(t *testing.T, f *pretend, from string) session {
	t.Helper()
	w, err := workflows.Parse([]byte(lettersWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Bind(nil, []map[string]string{{"name": "Ada"}, {"name": "Alan"}})
	if err != nil {
		t.Fatal(err)
	}
	var s session
	s.outcome, s.why = play(context.Background(), f, nil, w, b, from, func(e protocol.Event) (protocol.Event, error) {
		s.events = append(s.events, e)
		return e, nil
	}, nil, quick)
	return s
}

// TestAPlayStartsAtTheStepNamed checks that a play told where to start
// leaves out the steps before that one, writing nothing of them: the
// first row begins there, and the rows after it play whole; that a start
// inside an if's branch plays that branch from there, whatever the screen
// shows; and that a step the workflow has not fails the session before
// anything is done.
func TestAPlayStartsAtTheStepNamed(t *testing.T) {
	f := letters()
	s := playFrom(t, f, "ready")
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q; events:\n%s", s.outcome, s.why, strings.Join(s.lines(), "\n"))
	}
	same(t, "actions from ready", f.done(), []string{`click_element "Y"`, `click_element "X"`, `click_element "Y"`, `click_element "Z"`})
	same(t, "events from ready", s.lines(), []string{
		"step_started each",
		"step_started row 1 ready", "step_started row 1 y", "step_done row 1 y", "step_done row 1 ready", "row_done row 1 done",
		"step_started row 2 x", "step_done row 2 x",
		"step_started row 2 ready", "step_started row 2 y", "step_done row 2 y", "step_done row 2 ready", "row_done row 2 done",
		"step_done each",
		"step_started z", "step_done z",
	})

	f = letters()
	if s := playFrom(t, f, "m"); s.outcome != protocol.OutcomeDone {
		t.Fatalf("from m: ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions from m", f.done(), []string{`click_element "M"`, `click_element "X"`, `click_element "Y"`, `click_element "Z"`})

	f = letters()
	if s := playFrom(t, f, "z"); s.outcome != protocol.OutcomeDone {
		t.Fatalf("from z: ended %s, %q", s.outcome, s.why)
	}
	same(t, "actions from z", f.done(), []string{`click_element "Z"`})

	f = letters()
	if s := playFrom(t, f, "q"); s.outcome != protocol.OutcomeFailed || !strings.Contains(s.why, `no step "q"`) || len(f.done()) != 0 {
		t.Errorf("from a step it has not: ended %s, %q, actions %q", s.outcome, s.why, f.done())
	}
}
