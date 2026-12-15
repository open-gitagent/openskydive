// Tests of playing a workflow through the real guard, as Comm Head plays
// it: the runner compares its own texts with what a read gave in the form
// the guard lets a result leave in, the driver is sent the values, and no
// event the runner writes shows one.

package runner

import (
	"context"
	"errors"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// playGuarded parses the workflow in text, binds values and rows to it, and
// plays it quickly on d through a guard that holds the bound sealed values
// and the vault's secrets given. The runner writes its events through the
// guard's Emit, as Comm Head has it; the session keeps every event, the
// guard's and the runner's, in order.
func playGuarded(t *testing.T, d *pretend, text string, values map[string]string, rows []map[string]string, secrets map[string]string) session {
	t.Helper()
	w, err := workflows.Parse([]byte(text))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	b, err := w.Bind(values, rows)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	sealed := maps.Clone(b.Sealed)
	maps.Copy(sealed, secrets)
	var s session
	emit := func(e protocol.Event) (protocol.Event, error) {
		s.events = append(s.events, e)
		return e, nil
	}
	ask := func(context.Context, string, string) (protocol.Approval, error) {
		return protocol.Approval{}, errors.New("no approval is asked for in these tests")
	}
	g, err := guard.New(d, guard.Rules{Sealed: sealed}, ask, emit)
	if err != nil {
		t.Fatal(err)
	}
	s.outcome, s.why = play(context.Background(), g, nil, w, b, "", g.Emit, nil, quick)
	return s
}

// noValueIn fails the test when the text of an event the runner wrote
// shows any of values.
func noValueIn(t *testing.T, s session, values ...string) {
	t.Helper()
	for _, e := range s.events {
		switch e.Kind {
		case protocol.KindStepStarted, protocol.KindStepDone, protocol.KindStepFailed, protocol.KindRowDone:
		default:
			continue
		}
		for _, v := range values {
			if strings.Contains(e.Text, v) {
				t.Errorf("%s of step %s shows %q: %s", e.Kind, e.Step, v, e.Text)
			}
		}
	}
}

// TestTheExampleWorkflowPlaysThroughTheGuard plays the example workflow for
// two rows through the guard: both rows seal one account number, the form's
// window id holds the digits of the approver's PIN, and the sort codes the
// lookup shows are found by their label. Each row ends done, the driver is
// sent each value in place of its reference, and no event the runner
// writes shows one.
func TestTheExampleWorkflowPlaysThroughTheGuard(t *testing.T) {
	text, err := os.ReadFile("../workflows/testdata/bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	f := bankScreen(264412)
	s := playGuarded(t, f, string(text), map[string]string{"approver_pin": "4412"}, []map[string]string{
		{"supplier": "Acme Supplies", "bank": "Harbor", "branch": "Leeds", "account_number": "11112222", "amount": "500"},
		{"supplier": "Bolt Ltd", "bank": "Harbor", "branch": "York", "account_number": "11112222", "amount": "25000"},
	}, map[string]string{"finance-password": "Tr0ub4dor&3x"})
	if s.outcome != protocol.OutcomeDone || s.why != "every row done" {
		t.Fatalf("ended %s, %q; events:\n%s", s.outcome, s.why, strings.Join(s.lines(), "\n"))
	}
	same(t, "actions", f.done(), []string{
		"open_app name=Finance",
		`fill_field "Password" value=Tr0ub4dor&3x`,
		`click_element "Sign In" expect[Company=Acme Ltd]`,
		`click_element "New"`,
		`fill_field "Supplier" value=Acme Supplies`,
		`send_shortcut "Sort Code" keys=[ctrl+a]`,
		`type_keys "Sort Code" text=20-00-00`,
		`fill_field "Account Number" value=11112222`,
		`send_key "Account Number" key=tab`,
		`click_element "Submit" expect[Supplier=Acme Supplies; Account Number=11112222; Active checked=true]`,
		`click_element "New"`,
		`fill_field "Supplier" value=Bolt Ltd`,
		`send_shortcut "Sort Code" keys=[ctrl+a]`,
		`type_keys "Sort Code" text=20-11-11`,
		`fill_field "Account Number" value=11112222`,
		`fill_field "Approver PIN" value=4412`,
		`send_key "Account Number" key=tab`,
		`click_element "Submit" expect[Supplier=Bolt Ltd; Account Number=11112222; Active checked=true]`,
	})
	noValueIn(t, s, "Tr0ub4dor", "11112222", "4412", "20-00-00", "20-11-11")
}

// payeesWorkflow types each payee's IBAN, from a cell nobody sealed, and
// sort code into a form whose title holds the year, types the sealed PIN,
// and saves the payee once the form shows all three; then clicks a button
// the form does not have.
const payeesWorkflow = `name: Payees
system: windows
inputs:
  - {name: pin, type: sealed}
  - {name: missing, type: text}
  - {name: payees, type: rows, columns: [iban, sort_code]}
steps:
  - id: each
    action: Add each payee.
    for_each:
      rows: payees
      steps:
        - id: iban
          action: Type the IBAN.
          set: {window: Payees 2026, role: textbox, name: IBAN, value: "${{ row.iban }}"}
        - id: sort-code
          action: Type the sort code.
          set: {window: Payees 2026, role: textbox, name: Sort Code, value: "${{ row.sort_code }}", by: keys}
        - id: pin
          action: Type the PIN.
          set: {window: Payees 2026, role: textbox, name: PIN, value: "${{ inputs.pin }}"}
        - id: save
          action: Save the payee.
          click: {window: Payees 2026, role: button, name: Save}
          expect:
            - {role: textbox, name: IBAN, value: "${{ row.iban }}"}
            - {role: textbox, name: Sort Code, value: "${{ row.sort_code }}"}
            - {role: textbox, name: PIN, value: "${{ inputs.pin }}"}
  - id: missing
    action: Click Pay 2026, which the form does not have.
    click: {window: Payees 2026, name: "${{ inputs.missing }}"}
`

// TestTheRunnerComparesInTheGuardsForm checks, through the guard, the
// texts the runner compares with a read that the guard shows otherwise
// than the runner wrote them: a window title that holds the sealed PIN
// 2026; an IBAN from a cell nobody sealed, found as the call types it; a
// sort code typed as it is and found only as a read shows it in a field
// labelled Sort Code; and the sealed PIN itself. The save goes, with each
// value sent; the step after it fails, and no event the runner writes,
// its own messages among them, shows a value.
func TestTheRunnerComparesInTheGuardsForm(t *testing.T) {
	const iban = "GB29 NWBK 6016 1331 9268 19"
	f := newPretend(win(7, "bank", "Payees 2026",
		&item{Token: "*", Role: "textbox", Name: "IBAN"},
		&item{Token: "*", Role: "textbox", Name: "Sort Code"},
		&item{Token: "*", Role: "textbox", Name: "PIN"},
		&item{Token: "*", Role: "button", Name: "Save"}))
	s := playGuarded(t, f, payeesWorkflow, map[string]string{"pin": "2026", "missing": "Pay 2026"},
		[]map[string]string{{"iban": iban, "sort_code": "20-00-00"}}, nil)
	same(t, "actions", f.done(), []string{
		`fill_field "IBAN" value=` + iban,
		`send_shortcut "Sort Code" keys=[ctrl+a]`,
		`type_keys "Sort Code" text=20-00-00`,
		`fill_field "PIN" value=2026`,
		`click_element "Save" expect[IBAN=` + iban + `; Sort Code=20-00-00; PIN=2026]`,
	})
	want := `step missing: no element "Pay ⟪pin⟫" in window "Payees ⟪pin⟫"`
	if s.outcome != protocol.OutcomeFailed || s.why != want {
		t.Errorf("ended %s, %q; want failed, %q", s.outcome, s.why, want)
	}
	var started string
	for _, e := range s.events {
		if e.Kind == protocol.KindStepStarted && e.Step == "missing" {
			started = e.Text
		}
	}
	if started != "Click Pay ⟪pin⟫, which the form does not have." {
		t.Errorf("the last step started saying %q", started)
	}
	noValueIn(t, s, "2026", "GB29", "NWBK", "20-00-00")
}

// TestAnActionThatMaySubmitNeedsExpect checks that through the guard, a
// click on a control named Save sent without expect is refused by the
// driver, as the guard sends every action with _verify "required", and
// that its step fails at once with the driver's reason, the click sent
// once.
func TestAnActionThatMaySubmitNeedsExpect(t *testing.T) {
	f := newPretend(win(1, "app", "Form", &item{Token: "*", Role: "button", Name: "Save"}))
	s := playGuarded(t, f, workflow("  - {id: save, action: Save., click: {window: Form, role: button, name: Save}}\n"), nil, nil, nil)
	want := `step save: click_element: refused, nothing done: clicking "Save" may send or submit: call again with expect`
	if s.outcome != protocol.OutcomeFailed || s.why != want {
		t.Errorf("ended %s, %q; want failed, %q", s.outcome, s.why, want)
	}
	if n := f.count("click_element"); n != 1 || len(f.done()) != 0 {
		t.Errorf("sent the click %d times, done %v; want once, refused", n, f.done())
	}
}
