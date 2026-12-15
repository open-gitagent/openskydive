// Tests for reading a workflow file: the format, its rules, and where each
// problem is.

package workflows

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// parseFile parses a file of testdata.
func parseFile(t *testing.T, name string) (*Workflow, error) {
	t.Helper()
	text, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return Parse(text)
}

// TestParseReadsTheBankAccountWorkflow parses a realistic workflow and
// checks the parts the runner reads: the system, the inputs, the limits,
// the steps inside a for_each and an if, a row named by several values,
// and the checks around a click.
func TestParseReadsTheBankAccountWorkflow(t *testing.T) {
	w, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if w.Name != "Add supplier bank accounts" || w.System != "windows" {
		t.Errorf("name %q, system %q", w.Name, w.System)
	}
	if w.ErrorHandling.OnStepFailure != "skip" || w.Limits != (Limits{MaxSteps: 400, MaxMinutes: 60}) {
		t.Errorf("error handling %+v, limits %+v", w.ErrorHandling, w.Limits)
	}
	if len(w.Inputs) != 3 || w.Inputs[1].Type != TypeSealed || w.Inputs[2].Type != TypeRows ||
		!slices.Equal(w.Inputs[2].SealedColumns, []string{"account_number"}) {
		t.Errorf("inputs %+v", w.Inputs)
	}
	if len(w.Steps) != 4 || w.Steps[3].ForEach == nil || len(w.Steps[3].ForEach.Steps) != 9 {
		t.Fatalf("steps %+v", w.Steps)
	}
	each := w.Steps[3].ForEach.Steps
	lookup := each[2].Find
	if lookup == nil || !slices.Equal(lookup.Row, []string{"${{ row.bank }}", "${{ row.branch }}"}) || lookup.Capture != "sort_code" {
		t.Errorf("branch lookup %+v", lookup)
	}
	if pin := each[5].If; pin == nil || pin.When != "${{ row.amount > 10000 }}" || len(pin.Then) != 1 || pin.Then[0].ID != "approver-pin" {
		t.Errorf("large amount %+v", pin)
	}
	submit := each[7]
	if submit.Click == nil || submit.Click.Name != "Submit" || len(submit.Expect) != 3 || len(submit.After) != 1 || submit.Timeout != "20s" {
		t.Errorf("submit %+v", submit)
	}
	if active := submit.Expect[2]; active.Checked == nil || !*active.Checked || active.Value != nil {
		t.Errorf("the Active check %+v", active)
	}
	if got := w.Secrets(); !slices.Equal(got, []string{"finance-password"}) {
		t.Errorf("secrets %q", got)
	}
}

// TestParseRefusesBrokenFiles parses small files that each break one rule
// and expects that one problem, at its place and line.
func TestParseRefusesBrokenFiles(t *testing.T) {
	cases := []struct {
		file string
		want Problem
	}{
		{"unknown-field.yaml", Problem{Line: 7, Message: `unknown field "tool"`}},
		{"anchors.yaml", Problem{Line: 6, Message: "anchors and aliases (& and *) are not taken: write each target out"}},
		{"two-documents.yaml", Problem{Line: 7, Message: "the file holds more than one document"}},
		{"field-twice.yaml", Problem{Line: 7, Message: `mapping key "system" already defined`}},
		{"row-as-text.yaml", Problem{Line: 10, Message: "string was used where sequence is expected"}},
		{"number-as-text.yaml", Problem{Path: "steps[0].set.value", ID: "sort-code", Line: 6,
			Message: `012345 is read as 5349, not as written: put it in quotes, "012345"`}},
		{"unknown-system.yaml", Problem{Path: "system", Line: 2,
			Message: `system "win11": use windows, darwin or linux`}},
		{"two-blocks.yaml", Problem{Path: "steps[0]", ID: "save", Line: 4,
			Message: "a step does one thing, not click and press"}},
		{"for-each-in-for-each.yaml", Problem{Path: "steps[0].for_each.steps[0].for_each", ID: "again", Line: 13,
			Message: "a for_each may not hold another"}},
		{"row-outside-for-each.yaml", Problem{Path: "steps[0].set.value", ID: "supplier", Line: 12,
			Message: `"row.supplier": row is only inside a for_each`}},
		{"no-such-column.yaml", Problem{Path: "steps[0].for_each.steps[0].set.value", ID: "iban", Line: 17,
			Message: `"row.iban": the rows input has no column "iban"`}},
		{"sealed-column-not-a-column.yaml", Problem{Path: "inputs[0].sealed_columns[0]", Line: 7,
			Message: `"iban" is not one of the columns`}},
		{"sealed-beside-text.yaml", Problem{Path: "steps[0].for_each.steps[0].set.value", ID: "reference", Line: 17,
			Message: "a sealed value goes in a field alone, never beside other text"}},
		{"secret-names-a-cell.yaml", Problem{Path: "steps[0].for_each.steps[0].set.value", ID: "pin", Line: 17,
			Message: "⟪account_number_1⟫ names a secret in the vault, whose names hold letters, digits and - only: write ⟪account-number-1⟫"}},
		{"secret-with-underscore.yaml", Problem{Path: "steps[0].set.value", ID: "password", Line: 10,
			Message: "⟪finance_password⟫ names a secret in the vault, whose names hold letters, digits and - only: write ⟪finance-password⟫"}},
		{"secret-in-a-url.yaml", Problem{Path: "steps[0].open.urls[0]", ID: "portal", Line: 8,
			Message: "a sealed value goes only into a field, as a set's value not by path, or into a check's value"}},
		{"sealed-in-a-target.yaml", Problem{Path: "steps[0].click.name", ID: "go", Line: 11,
			Message: "a sealed value goes only into a field, as a set's value not by path, or into a check's value"}},
		{"sealed-in-a-path.yaml", Problem{Path: "steps[0].set.value", ID: "file", Line: 11,
			Message: "a sealed value goes only into a field, as a set's value not by path, or into a check's value"}},
		{"model-key-named.yaml", Problem{Path: "steps[0].set.value", ID: "key", Line: 10,
			Message: "⟪openai-api-key⟫ is named as the key of the agent's model, which no workflow may name"}},
		{"sealed-compared.yaml", Problem{Path: "steps[0].if.when", ID: "default-pin", Line: 9,
			Message: `"inputs.approver_pin": a sealed value cannot be compared, as the runner holds only its reference`}},
		{"broken-reference.yaml", Problem{Path: "steps[0].set.value", ID: "password", Line: 10,
			Message: `"⟪Finance Password⟫": a reference is ⟪name⟫, the name lower-case letters, digits, _ and -, starting with a letter, at most 40`}},
		{"id-twice.yaml", Problem{Path: "steps[1].id", ID: "save", Line: 7,
			Message: `the id "save" is also the id of steps[0]`}},
		{"expect-on-set.yaml", Problem{Path: "steps[0].expect", ID: "supplier", Line: 7,
			Message: "expect belongs to a click or a press"}},
		{"timeout-too-long.yaml", Problem{Path: "steps[0].timeout", ID: "report", Line: 7,
			Message: `timeout "11m": a duration such as 30s, at most 10 minutes`}},
		{"on-step-failure-unknown.yaml", Problem{Path: "error_handling.on_step_failure", Line: 4,
			Message: `"retry": use abort or skip`}},
		{"max-steps-below-zero.yaml", Problem{Path: "limits.max_steps", Line: 4,
			Message: "max_steps cannot be below 0"}},
		{"max-minutes-below-zero.yaml", Problem{Path: "limits.max_minutes", Line: 4,
			Message: "max_minutes cannot be below 0"}},
		{"no-steps.yaml", Problem{Path: "steps", Line: 3, Message: "no steps"}},
		{"input-without-name.yaml", Problem{Path: "inputs[0].name", Line: 4, Message: "no name"}},
		{"input-twice.yaml", Problem{Path: "inputs[1].name", Line: 5,
			Message: `the input "company" is declared twice`}},
		{"sealed-default.yaml", Problem{Path: "inputs[0].default", Line: 4,
			Message: "a sealed input has no default: its value would sit in the file"}},
		{"sealed-input-names-a-cell.yaml", Problem{Path: "inputs[1].name", Line: 5,
			Message: "⟪account_number_1⟫ also names a cell of the sealed column account_number: rename the input"}},
		{"rows-default.yaml", Problem{Path: "inputs[0].default", Line: 7, Message: "a rows input has no default"}},
		{"input-without-type.yaml", Problem{Path: "inputs[0].type", Line: 4,
			Message: "no type: use text, sealed or rows"}},
		{"unknown-input-type.yaml", Problem{Path: "inputs[0].type", Line: 4,
			Message: `type "number": use text, sealed or rows`}},
		{"columns-on-text.yaml", Problem{Path: "inputs[0]", Line: 4, Message: "only a rows input has columns"}},
		{"rows-without-columns.yaml", Problem{Path: "inputs[0].columns", Line: 4,
			Message: "no columns: name the columns each row has"}},
		{"bad-column-name.yaml", Problem{Path: "inputs[0].columns[0]", Line: 4,
			Message: `column "Account Number": use lower-case letters, digits and _, starting with a letter, at most 30`}},
		{"column-twice.yaml", Problem{Path: "inputs[0].columns[1]", Line: 4,
			Message: `the column "supplier" is named twice`}},
		{"sealed-column-twice.yaml", Problem{Path: "inputs[0].sealed_columns[1]", Line: 4,
			Message: `"account_number" is named twice`}},
		{"bad-id.yaml", Problem{Path: "steps[0].id", ID: "Save Form", Line: 4,
			Message: `id "Save Form": use lower-case letters, digits, - and _, starting with a letter, at most 64`}},
		{"guide-too-long.yaml", Problem{Path: "steps[0].guide", ID: "submit", Line: 6,
			Message: "at most 1000 characters"}},
		{"step-does-nothing.yaml", Problem{Path: "steps[0]", ID: "think", Line: 4,
			Message: "the step does nothing: give it one of open, find, set, click, press, wait_for, hover, excel, for_each or if"}},
		{"open-without-app.yaml", Problem{Path: "steps[0].open", ID: "open", Line: 6,
			Message: "name the app or its path"}},
		{"bad-capture-name.yaml", Problem{Path: "steps[0].find.capture", ID: "sort-code", Line: 10,
			Message: `capture "Sort Code": use lower-case letters, digits and _, starting with a letter, at most 40`}},
		{"keys-without-value.yaml", Problem{Path: "steps[0].set.value", ID: "note", Line: 6,
			Message: "by keys needs a value"}},
		{"end-without-value.yaml", Problem{Path: "steps[0].set.value", ID: "note", Line: 6,
			Message: "by end needs a value"}},
		{"unknown-by.yaml", Problem{Path: "steps[0].set.by", ID: "note", Line: 6,
			Message: `by "paste": use value, keys, end or path`}},
		{"unknown-button.yaml", Problem{Path: "steps[0].click.button", ID: "back", Line: 6,
			Message: `button "back": use left, right or middle`}},
		{"count-too-high.yaml", Problem{Path: "steps[0].click.count", ID: "select-line", Line: 6,
			Message: "count is 1, 2 or 3"}},
		{"press-without-keys.yaml", Problem{Path: "steps[0].press.keys", ID: "save", Line: 6,
			Message: "no keys: name the keys to press, such as enter or ctrl+s"}},
		{"for-each-without-rows-input.yaml", Problem{Path: "steps[0].for_each.rows", ID: "each", Line: 7,
			Message: "the workflow has no rows input"}},
		{"for-each-other-rows.yaml", Problem{Path: "steps[0].for_each.rows", ID: "each", Line: 9,
			Message: `"payees" is not the rows input, accounts`}},
		{"for-each-without-steps.yaml", Problem{Path: "steps[0].for_each.steps", ID: "each", Line: 10,
			Message: "no steps"}},
		{"if-without-condition.yaml", Problem{Path: "steps[0].if", ID: "large-amount", Line: 6,
			Message: "no condition: give when, on the session's values, or shows, on the screen"}},
		{"container-without-name.yaml", Problem{Path: "steps[0].click.in[1]", ID: "pick", Line: 8,
			Message: "a container is named by its role, its name or both"}},
		{"retry-out-of-range.yaml", Problem{Path: "steps[0].retry", ID: "pick", Line: 7,
			Message: `retry: times from 1 to 10, every a duration such as 2s, at most 1m: not 50 and "soon"`}},
		{"retry-on-if.yaml", Problem{Path: "steps[0].retry", ID: "large", Line: 14,
			Message: "retry belongs to a find, a set, a click, a press or a hover"}},
		{"if-with-two-conditions.yaml", Problem{Path: "steps[0].if", ID: "listed", Line: 8,
			Message: "one condition: when, on the session's values, or shows, on the screen, not both"}},
		{"if-shows-without-element.yaml", Problem{Path: "steps[0].if.shows", ID: "listed", Line: 7,
			Message: "name the element by its role, its name or both"}},
		{"too-many-checks.yaml", Problem{Path: "steps[0].expect", ID: "submit", Line: 7,
			Message: "at most 15 checks: each is a read of the screen, and the driver keeps only its last 16"}},
		{"after-on-set.yaml", Problem{Path: "steps[0].after", ID: "supplier", Line: 7,
			Message: "after belongs to a click, a press or a set by path"}},
		{"timeout-on-click.yaml", Problem{Path: "steps[0].timeout", ID: "save", Line: 7,
			Message: "timeout belongs to a wait_for, an if on the screen, an excel wait_loaded, or a step with after checks"}},
		{"target-without-window.yaml", Problem{Path: "steps[0].click", ID: "save", Line: 6,
			Message: "name the window (part of its title) or its app"}},
		{"target-without-element.yaml", Problem{Path: "steps[0].click", ID: "save", Line: 6,
			Message: "name the element by its role, its name or both"}},
		{"row-without-element.yaml", Problem{Path: "steps[0].wait_for.row", ID: "supplier-shown", Line: 8,
			Message: "a row keeps to an element in it: name the element by its role, its name or both"}},
		{"blank-row-text.yaml", Problem{Path: "steps[0].click.row[1]", ID: "pick", Line: 10,
			Message: "blank: each is a text the row shows"}},
		{"negative-nth.yaml", Problem{Path: "steps[0].click.nth", ID: "pick", Line: 6,
			Message: "nth counts from 1"}},
		{"check-without-element.yaml", Problem{Path: "steps[0].expect[0]", ID: "save", Line: 8,
			Message: "name the element by its role, its name or both"}},
		{"unclosed-expression.yaml", Problem{Path: "steps[0].set.value", ID: "company", Line: 12,
			Message: "an expression's ${{ is not closed with }}"}},
		{"empty-expression.yaml", Problem{Path: "steps[0].set.value", ID: "company", Line: 10,
			Message: "an expression names nothing"}},
		{"no-such-input.yaml", Problem{Path: "steps[0].set.value", ID: "region", Line: 12,
			Message: `"inputs.region": there is no input "region"`}},
		{"rows-input-as-value.yaml", Problem{Path: "steps[0].set.value", ID: "supplier", Line: 12,
			Message: `"inputs.accounts": a rows input is played by a for_each, not read as a value`}},
		{"unknown-value-root.yaml", Problem{Path: "steps[0].set.value", ID: "company", Line: 12,
			Message: `"company": name a value as inputs.<name>, row.<column> or captured.<name>`}},
		{"sealed-input-referenced.yaml", Problem{Path: "steps[0].set.value", ID: "pin", Line: 12,
			Message: "⟪approver_pin⟫ is the sealed input approver_pin: write ${{ inputs.approver_pin }}"}},
		{"captured-outside-for-each.yaml", Problem{Path: "steps[1].set.value", ID: "report", Line: 20,
			Message: `"captured.account_id": account_id is captured inside a for_each, at steps[0].for_each.steps[0], and has no value outside it`}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			w, err := parseFile(t, c.file)
			if w != nil || err == nil {
				t.Fatalf("parsed a broken file: %+v", w)
			}
			got := Problems(err)
			if len(got) != 1 {
				t.Fatalf("problems %+v, want one", got)
			}
			p := got[0]
			if p.Path != c.want.Path || p.ID != c.want.ID || p.Line != c.want.Line || !strings.Contains(p.Message, c.want.Message) {
				t.Errorf("problem %+v\nwant %+v", p, c.want)
			}
		})
	}
}

// TestATextIsReadAsWritten checks that a text left out of quotes is taken
// when YAML reads it as it is written (100, 08, true, a date), and
// refused, at its place, when YAML would read it as another number or
// word: 1.50 as 1.5, +44 as 44, True as true. A text never reaches a field
// other than as written.
func TestATextIsReadAsWritten(t *testing.T) {
	file := func(value, row string) string {
		return "name: Pay\nsystem: windows\nsteps:\n" +
			"  - id: amount\n    action: Type the amount.\n" +
			"    set: {window: Payment, role: textbox, name: Amount, value: " + value + "}\n" +
			"  - id: pick\n    action: Pick the row.\n" +
			"    click: {window: Payment, role: cell, name: Pick, row: [" + row + "], nth: 1}\n" +
			"limits: {max_steps: 40, max_minutes: 5}\n"
	}
	for _, v := range []string{"100", "08", "true", "2024-01-01", "1e3", "-7"} {
		w, err := Parse([]byte(file(v, v)))
		if err != nil {
			t.Errorf("%s: %v", v, err)
			continue
		}
		if w.Steps[0].Set.Value != v || w.Steps[1].Click.Row[0] != v {
			t.Errorf("%s read as %q and %q", v, w.Steps[0].Set.Value, w.Steps[1].Click.Row[0])
		}
	}
	for v, as := range map[string]string{"1.50": "1.5", "+44": "44", "True": "true", "0x1F": "31", "1_000": "1000"} {
		_, err := Parse([]byte(file(v, "Leeds")))
		want := []Problem{{Path: "steps[0].set.value", ID: "amount", Line: 6,
			Message: fmt.Sprintf("%s is read as %s, not as written: put it in quotes, %q", v, as, v)}}
		if got := Problems(err); !slices.Equal(got, want) {
			t.Errorf("%s: problems %+v", v, got)
		}
		_, err = Parse([]byte(file("x", v)))
		if got := Problems(err); len(got) != 1 || got[0].Path != "steps[1].click.row[0]" || got[0].ID != "pick" {
			t.Errorf("%s in a row: problems %+v", v, got)
		}
	}
}

// TestParseListsEveryProblem parses a file with several problems and
// expects all of them, in the order of the file, those of something
// missing at the top first; the error's text gives each on its own line.
func TestParseListsEveryProblem(t *testing.T) {
	_, err := parseFile(t, "several-problems.yaml")
	want := []Problem{
		{Path: "name", Message: "the workflow has no name"},
		{Path: "system", Message: "no system: a workflow plays only on the system it was recorded on: windows, darwin or linux"},
		{Path: "inputs[1]", Line: 4, Message: "a workflow has at most one rows input"},
		{Path: "inputs[2].name", Line: 5, Message: `name "Pin": use lower-case letters, digits and _, starting with a letter, at most 40`},
		{Path: "steps[0].id", Line: 7, Message: "no id"},
		{Path: "steps[1].action", ID: "no-sort-code", Line: 10, Message: "no action: say what the step does"},
		{Path: "steps[1].if.when", ID: "no-sort-code", Line: 12, Message: `"captured.sort_code": no step captures sort_code`},
		{Path: "steps[1].if.then", ID: "no-sort-code", Line: 13, Message: "no steps"},
	}
	if got := Problems(err); !slices.Equal(got, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", listed(got), listed(want))
	}
	for _, line := range []string{
		"name: the workflow has no name",
		"line 4: inputs[1]: a workflow has at most one rows input",
		"line 10: steps[1].action (no-sort-code): no action: say what the step does",
	} {
		if !strings.Contains(err.Error()+"\n", line+"\n") {
			t.Errorf("the error does not say %q:\n%s", line, err)
		}
	}
}

// TestProblemsFindsParsesProblemsOnly expects Problems to find Parse's
// problems inside an error that wraps them, and none in another error.
func TestProblemsFindsParsesProblemsOnly(t *testing.T) {
	_, err := parseFile(t, "unknown-system.yaml")
	if got := Problems(fmt.Errorf("workflow wf_1: %w", err)); len(got) != 1 || got[0].Path != "system" {
		t.Errorf("problems of a wrapped error %+v", got)
	}
	if got := Problems(errors.New("disk full")); got != nil {
		t.Errorf("problems of another error %+v", got)
	}
	if got := Problems(nil); got != nil {
		t.Errorf("problems of no error %+v", got)
	}
}

// listed writes problems one to a line, for a failing test's message.
func listed(ps []Problem) string {
	var b strings.Builder
	for _, p := range ps {
		fmt.Fprintf(&b, "  %+v\n", p)
	}
	return b.String()
}

// TestACapturedValueIsReadWhereItHasOne checks that a value captured
// outside a for_each may be read inside it and after it, and one a row
// captures may be read in an if of the same for_each.
func TestACapturedValueIsReadWhereItHasOne(t *testing.T) {
	_, err := Parse([]byte(`name: Pay each supplier
system: windows
inputs:
  - {name: accounts, type: rows, columns: [supplier]}
steps:
  - id: batch
    action: Keep the batch number.
    find: {window: Finance, role: text, name: Batch, capture: batch}
  - id: each
    action: Go through the accounts.
    for_each:
      rows: accounts
      steps:
        - id: batch-field
          action: Type the batch number.
          set: {window: Payment, role: textbox, name: Batch, value: "${{ captured.batch }}"}
        - id: status
          action: Keep the payment's status.
          find: {window: Payment, role: text, name: Status, capture: status}
        - id: on-hold
          action: Release a payment on hold.
          if:
            when: captured.status == 'On hold'
            then:
              - id: release
                action: Release the payment.
                click: {window: Payment, role: button, name: Release}
  - id: close-batch
    action: Close the batch.
    set: {window: Finance, role: textbox, name: Close batch, value: "${{ captured.batch }}"}
`))
	if err != nil {
		t.Fatal(err)
	}
}

// TestASecretNamedWithADashIsReadAsOne checks that a step may name a vault
// secret whose name holds "-", as the vault names them, and that the
// workflow lists it among the secrets the session must hold.
func TestASecretNamedWithADashIsReadAsOne(t *testing.T) {
	w, err := Parse([]byte(`name: sign-in
system: windows
steps:
  - id: password
    action: Type the password.
    set: {window: Sign in, role: textbox, name: Password, value: "⟪ebs-password⟫"}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Secrets(); !slices.Equal(got, []string{"ebs-password"}) {
		t.Errorf("secrets %v; want [ebs-password]", got)
	}
}

// TestAroundGivesTheRecordedStepsBesideAStep checks that the steps around
// one are those that act, in the order they play, a for_each left out and
// its steps taken in, an if beside it given as itself: the ones before it,
// nearest last, and after.
func TestAroundGivesTheRecordedStepsBesideAStep(t *testing.T) {
	w, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	before, after := w.Around("account-number", 2)
	ids := func(steps []Step) []string {
		var out []string
		for _, s := range steps {
			out = append(out, s.ID)
		}
		return out
	}
	if got := ids(before); !slices.Equal(got, []string{"branch-lookup", "sort-code"}) {
		t.Errorf("before %v", got)
	}
	if got := ids(after); !slices.Equal(got, []string{"large-amount", "leave-field"}) {
		t.Errorf("after %v", got)
	}
	if before, after := w.Around("no-such-step", 2); before != nil || after != nil {
		t.Errorf("a step not there: %v %v", before, after)
	}
}

// TestAroundLeavesOutTheOtherBranch checks that the steps around a step in
// one branch of an if leave out the other branch's, which a run that
// played this branch never plays.
func TestAroundLeavesOutTheOtherBranch(t *testing.T) {
	w, err := Parse([]byte("name: Pay\nsystem: windows\nsteps:\n" +
		"- {id: open, action: Open Pay., open: {app: Pay}}\n" +
		"- id: big\n  action: Only when large.\n  if:\n    shows: {window: Pay, role: text, name: Large}\n" +
		"    then:\n    - {id: approve, action: Approve., click: {window: Pay, role: button, name: Approve}}\n" +
		"    else:\n    - {id: skip, action: Skip., click: {window: Pay, role: button, name: Skip}}\n" +
		"- {id: save, action: Save., click: {window: Pay, role: button, name: Save}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	before, after := w.Around("approve", 4)
	if len(before) != 1 || before[0].ID != "open" || len(after) != 1 || after[0].ID != "save" {
		t.Errorf("before %v, after %v", before, after)
	}
}

// TestAroundGivesAnIfBesideTheStepAsItself checks that an if the step is
// not in is given as the if, its action, and none of its steps: either
// branch may have played, or be played, so neither is said to.
func TestAroundGivesAnIfBesideTheStepAsItself(t *testing.T) {
	w, err := Parse([]byte("name: Pay\nsystem: windows\nsteps:\n" +
		"- id: existing\n  action: Only when the record exists.\n  if:\n    shows: {window: Pay, role: text, name: Existing}\n" +
		"    then:\n    - {id: edit, action: Edit., click: {window: Pay, role: button, name: Edit}}\n" +
		"    else:\n    - {id: create, action: Create., click: {window: Pay, role: button, name: Create}}\n" +
		"- {id: name, action: Put the name., set: {window: Pay, role: textbox, name: Name, value: x}}\n" +
		"- id: large\n  action: Only when large.\n  if:\n    when: \"1 > 0\"\n" +
		"    then:\n    - {id: approve, action: Approve., click: {window: Pay, role: button, name: Approve}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	before, after := w.Around("name", 4)
	if len(before) != 1 || before[0].ID != "existing" || len(after) != 1 || after[0].ID != "large" {
		t.Errorf("before %v, after %v; want the ifs themselves", before, after)
	}
}

// TestAStepReadsARowWhereverItsTextsDo checks that a step reads a row
// through any of its own texts or its if's condition, and not through the
// steps inside its blocks.
func TestAStepReadsARowWhereverItsTextsDo(t *testing.T) {
	value := "${{ row.bank }}"
	target := Target{Window: "Pay", Name: "Bank"}
	for name, s := range map[string]Step{
		"a find's row":    {Find: &Find{Target: Target{Window: "Pay", Name: "Ref", Row: []string{value}}}},
		"a wait's name":   {WaitFor: &WaitFor{Target: Target{Window: "Pay", Name: value}}},
		"a check's value": {Click: &Click{Target: target}, After: []Check{{Target: target, Value: &value}}},
		"an if's shows":   {If: &If{Shows: &Shown{Target: Target{Window: value}}}},
		"an if's when":    {If: &If{When: "row.amount > 10"}},
		"a compared side": {If: &If{When: "${{ 10 < row.amount }}"}},
		"a container":     {Click: &Click{Target: Target{Window: "Pay", Name: "Go", In: []Container{{Name: value}}}}},
	} {
		if !s.ReadsRow() {
			t.Errorf("%s: not read", name)
		}
	}
	for name, s := range map[string]Step{
		"an input":        {Set: &Set{Target: target, Value: "${{ inputs.company }}"}},
		"words with row.": {Set: &Set{Target: target, Value: "the row.bank"}},
		"a step inside":   {If: &If{When: "true", Then: []Step{{Set: &Set{Target: target, Value: value}}}}},
	} {
		if s.ReadsRow() {
			t.Errorf("%s: read", name)
		}
	}
}

// TestTheColumnsStepsReadAreNamedOnceInOrder checks that the columns the
// steps read are each named once, in the order first read, those read
// inside a block and by an if's condition among them, and words that only
// look like a column not.
func TestTheColumnsStepsReadAreNamedOnceInOrder(t *testing.T) {
	target := Target{Window: "Pay", Name: "Bank"}
	steps := []Step{
		{Set: &Set{Target: target, Value: "${{ row.iban }}"}},
		{Set: &Set{Target: target, Value: "the row.words"}},
		{If: &If{When: "row.amount > 10", Then: []Step{{Set: &Set{Target: Target{Window: "Pay", Name: "${{ row.bank }}"}, Value: "${{ row.iban }}"}}}}},
		{ForEach: &ForEach{Rows: "${{ inputs.rows }}", Steps: []Step{{Click: &Click{Target: Target{Window: "Pay", Name: "${{ row.payee }}"}}}}}},
	}
	if got, want := RowColumns(steps), []string{"iban", "amount", "bank", "payee"}; !slices.Equal(got, want) {
		t.Errorf("columns %q, want %q", got, want)
	}
}

// TestATextIsReadAsWrittenEvenTaggedOrNull checks that a text the reader
// would change despite a !!str tag, which it does not keep (!!str 012 read
// as 10), and a text written as null or ~, read as nothing, are refused
// at their place; and that an empty block, as an if's else left empty, is
// still taken.
func TestATextIsReadAsWrittenEvenTaggedOrNull(t *testing.T) {
	file := func(value string) string {
		return "name: Pay\nsystem: windows\nsteps:\n" +
			"  - id: amount\n    action: Type the amount.\n" +
			"    set: {window: Payment, role: textbox, name: Amount, value: " + value + "}\n" +
			"  - id: big\n    action: Only when big.\n    if:\n      when: \"1 > 0\"\n" +
			"      then:\n        - {id: ok, action: OK., click: {window: Payment, role: button, name: OK}}\n      else:\n"
	}
	for _, v := range []string{"!!str 012", "null", "~", "NULL"} {
		_, err := Parse([]byte(file(v)))
		if got := Problems(err); len(got) != 1 || got[0].Path != "steps[0].set.value" || got[0].ID != "amount" || !strings.Contains(got[0].Message, "put it in quotes") {
			t.Errorf("%s: problems %+v", v, got)
		}
	}
	if _, err := Parse([]byte(file(`"null"`))); err != nil {
		t.Errorf("a quoted null: %v", err)
	}
}

// TestMarshalWritesATextSoItIsReadAsWritten checks that a workflow written
// by Marshal reads back with every text as it was, those YAML would read
// otherwise among them (.inf, .NaN, null, ~, 012, True), which the YAML
// writer leaves out of quotes.
func TestMarshalWritesATextSoItIsReadAsWritten(t *testing.T) {
	for _, v := range []string{".inf", "-.inf", "+.inf", ".NaN", ".nan", ".Inf", "null", "~", "012", "True", "1.50", "plain"} {
		w := &Workflow{Name: v, System: "windows", Steps: []Step{{ID: "s", Action: "a",
			Set: &Set{Target: Target{Window: "w", Name: v, Row: []string{v}}, Value: v}}}}
		b, err := Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Parse(b)
		if err != nil {
			t.Errorf("%s: %v\n%s", v, err, b)
			continue
		}
		if s := back.Steps[0].Set; back.Name != v || s.Value != v || s.Name != v || s.Row[0] != v {
			t.Errorf("%s read back as %q, %+v", v, back.Name, s)
		}
	}
}

// TestATargetNamesOtherWaysToFindIt checks that a target may give its
// element's label, placeholder, own words and nearest neighbours, read
// with the file, and that each is checked as a text: an expression left
// open in one is refused at its place.
func TestATargetNamesOtherWaysToFindIt(t *testing.T) {
	file := func(label string) string {
		return "name: Pay\nsystem: windows\nsteps:\n" +
			"  - id: birth\n    action: Put the date.\n    set:\n      window: Form\n      role: textbox\n      id: dateOfBirthInput\n" +
			"      label: " + label + "\n      placeholder: dd MMM yyyy\n      text: Pick a date\n      near: [Mobile, Subjects]\n      value: 23 Nov 2026\n"
	}
	w, err := Parse([]byte(file("Date of Birth")))
	if err != nil {
		t.Fatal(err)
	}
	if s := w.Steps[0].Set; s.Label != "Date of Birth" || s.Placeholder != "dd MMM yyyy" || s.Text != "Pick a date" || !slices.Equal(s.Near, []string{"Mobile", "Subjects"}) {
		t.Errorf("the target %+v", s.Target)
	}
	_, err = Parse([]byte(file(`"${{ inputs.x"`)))
	if got := Problems(err); len(got) != 1 || got[0].Path != "steps[0].set.label" {
		t.Errorf("problems %+v", got)
	}
}

// TestATargetMayNameItsSite checks that a target may name the site of its
// page, as a scheme, host and port or as an input whose address is on it,
// and that a site with a path, of another scheme, or naming no input the
// workflow has is refused.
func TestATargetMayNameItsSite(t *testing.T) {
	file := func(site string) string {
		return "name: Pay\nsystem: windows\ninputs:\n  - {name: start_page, type: text, default: \"https://pay.example.com/home\"}\nsteps:\n" +
			"  - id: password\n    action: Put the password.\n    set:\n      window: Sign in\n      role: textbox\n      name: Password\n" +
			"      site: " + site + "\n      value: \"⟪pay-password⟫\"\n"
	}
	for _, site := range []string{"https://pay.example.com", "http://192.168.64.1:8787", `"${{ inputs.start_page }}"`} {
		w, err := Parse([]byte(file(site)))
		if err != nil {
			t.Fatalf("site %s: %v", site, err)
		}
		if got := w.Steps[0].Set.Site; got != strings.Trim(site, `"`) {
			t.Errorf("site %s read as %q", site, got)
		}
	}
	for _, site := range []string{"https://pay.example.com/login", "pay.example.com", "ftp://pay.example.com", `"${{ inputs.home }}"`} {
		_, err := Parse([]byte(file(site)))
		if got := Problems(err); len(got) != 1 || got[0].Path != "steps[0].set.site" {
			t.Errorf("site %s: problems %+v, want one at steps[0].set.site", site, got)
		}
	}
}

// TestSiteOfIsAnAddressesSchemeHostAndPort checks that an address's site
// is its scheme, host and port, in lower case, and that an address with
// no host, or not of a web page, has none.
func TestSiteOfIsAnAddressesSchemeHostAndPort(t *testing.T) {
	for address, want := range map[string]string{
		"https://Pay.Example.com/login":  "https://pay.example.com",
		"http://192.168.64.1:8787/bank/": "http://192.168.64.1:8787",
		"https://pay.example.com":        "https://pay.example.com",
		"pay.example.com/login":          "",
		"about:blank":                    "",
		"file:///C:/Users/report.html":   "",
		"chrome://newtab/":               "",
	} {
		if got := SiteOf(address); got != want {
			t.Errorf("SiteOf(%q) = %q, want %q", address, got, want)
		}
	}
}

// TestATargetNamesTheElementAPersonPressedForIt checks that a target may
// name, as via, the element a person pressed for it, as the label of a
// box hidden under it: its own role and name, whose expressions are
// checked as the target's are, and which must name the element.
func TestATargetNamesTheElementAPersonPressedForIt(t *testing.T) {
	file := func(via string) string {
		return "name: Pay\nsystem: windows\ninputs:\n  - name: rows\n    type: rows\n    columns: [gender]\nsteps:\n" +
			"  - id: each\n    action: Each row.\n    for_each:\n      rows: rows\n      steps:\n" +
			"        - id: gender\n          action: Choose the row's gender.\n          click:\n            window: Form\n            role: radio\n" +
			"            name: ${{ row.gender }}\n            via: " + via + "\n"
	}
	w, err := Parse([]byte(file(`{role: text, name: "${{ row.gender }}", id: gender-label}`)))
	if err != nil {
		t.Fatal(err)
	}
	if v := w.Steps[0].ForEach.Steps[0].Click.Via; v == nil || v.Role != "text" || v.Name != "${{ row.gender }}" || v.ID != "gender-label" {
		t.Errorf("the element pressed for it is %+v", v)
	}
	for via, path := range map[string]string{
		`{role: text, name: "${{ row.age }}"}`: "steps[0].for_each.steps[0].click.via.name",
		`{id: gender-label}`:                   "steps[0].for_each.steps[0].click.via",
	} {
		_, err := Parse([]byte(file(via)))
		if got := Problems(err); len(got) != 1 || got[0].Path != path {
			t.Errorf("via %s: problems %+v, want one at %s", via, got, path)
		}
	}
}

// TestAForEachMayRestartEachRow checks that a for_each takes restart:
// each_row, and refuses any other word there.
func TestAForEachMayRestartEachRow(t *testing.T) {
	file := func(restart string) string {
		return "name: Pay\nsystem: windows\ninputs:\n  - {name: rows, type: rows, columns: [name]}\nsteps:\n" +
			"  - id: each\n    action: For each row.\n    for_each:\n      rows: rows\n      restart: " + restart + "\n      steps:\n" +
			"        - {id: name, action: Put the name., set: {window: Form, name: Name, value: \"${{ row.name }}\"}}\n"
	}
	w, err := Parse([]byte(file("each_row")))
	if err != nil || w.Steps[0].ForEach.Restart != RestartEachRow {
		t.Errorf("each_row: %v", err)
	}
	_, err = Parse([]byte(file("always")))
	if got := Problems(err); len(got) != 1 || got[0].Path != "steps[0].for_each.restart" {
		t.Errorf("another word: problems %+v", got)
	}
}

// TestAStepMayPointAtAnElement checks that a step may point at an element,
// as a person rests the pointer on a menu to make its items show: a hover
// with a target that names its element, refused without one.
func TestAStepMayPointAtAnElement(t *testing.T) {
	file := func(target string) string {
		return "name: Menu\nsystem: windows\nsteps:\n  - id: point\n    action: Point at the menu.\n    hover: " + target + "\n"
	}
	w, err := Parse([]byte(file("{window: Shop, role: menuitem, name: Products}")))
	if err != nil || w.Steps[0].Hover == nil || w.Steps[0].Hover.Name != "Products" {
		t.Fatalf("a hover: %v", err)
	}
	if got := Problems(mustFail(Parse([]byte(file("{window: Shop}"))))); len(got) != 1 || got[0].Path != "steps[0].hover" {
		t.Errorf("a hover naming no element: %+v", got)
	}
}

// mustFail is the error of a call that returned a value and one.
func mustFail(_ *Workflow, err error) error { return err }
