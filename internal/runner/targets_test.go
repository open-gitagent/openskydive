// Tests for the target check: a workflow's targets looked for on the
// screen as it is, with nothing acted on.

package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// TestEachStepsTargetIsLookedForOnTheScreen checks that a target check
// says, for each step that names a target, whether the screen shows one
// such element, several, or none, or not its window; that a step in each
// row's steps is looked for with the first row's values, an if's own
// element and both its branches too; that a step with no target is left
// out; that nothing is acted on; and that two steps looking for the same
// text in the same window share one read.
func TestEachStepsTargetIsLookedForOnTheScreen(t *testing.T) {
	f := newPretend(win(1, "app", "Form",
		&item{Token: "*", Role: "button", Name: "Ada"},
		&item{Token: "*", Role: "button", Name: "Save"},
		&item{Token: "*", Role: "button", Name: "Save"},
		&item{Role: "text", Name: "Ready"}))
	w, err := workflows.Parse([]byte(`name: Picks
system: windows
inputs:
  - {name: people, type: rows, columns: [name]}
steps:
  - {id: open, action: Open the app., open: {app: app}}
  - id: each
    action: Pick each person.
    for_each:
      rows: people
      steps:
        - {id: pick, action: Pick the person., click: {window: Form, role: button, name: "${{ row.name }}"}}
        - id: ready
          action: Only when ready.
          if:
            shows: {window: Form, role: text, name: Ready}
            then:
              - {id: save, action: Save., click: {window: Form, role: button, name: Save}}
              - {id: again, action: Save again., click: {window: Form, role: button, name: Save}}
            else:
              - {id: grace, action: Pick Grace., click: {window: Form, role: button, name: Grace}}
  - {id: report, action: Open the report., click: {window: Report, role: button, name: Open}}
`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Bind(nil, []map[string]string{{"name": "Ada"}, {"name": "Linus"}})
	if err != nil {
		t.Fatal(err)
	}
	found, err := CheckTargets(context.Background(), f, w, b)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range found {
		got = append(got, c.Step+" "+c.State)
		if c.State != protocol.TargetOne && c.Text == "" {
			t.Errorf("step %s is %s with no words", c.Step, c.State)
		}
	}
	want := "pick one, ready one, save several, again several, grace none, report no_window"
	if strings.Join(got, ", ") != want {
		t.Errorf("checked: %s\nwant:    %s", strings.Join(got, ", "), want)
	}
	if done := f.done(); len(done) != 0 {
		t.Errorf("the check acted: %q", done)
	}
	if n := f.count("read_window"); n != 4 {
		t.Errorf("%d reads, want 4: save and again look for the same text in the same window", n)
	}
}
