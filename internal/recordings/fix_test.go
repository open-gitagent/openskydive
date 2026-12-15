// Tests for a fix to a workflow from what the agent did for a step it took
// over: the steps it did before the step added there, and nothing of the
// workflow changed.

package recordings

import (
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// bankFile is a workflow whose rows fill Account Information and then
// search for the cash account, on the next page of the form.
const bankFile = `name: Bank accounts
system: windows
inputs:
- name: rows
  type: rows
  columns: [account_name]
steps:
- id: each
  action: For each row.
  for_each:
    rows: rows
    steps:
    - id: set-account-name
      action: Put the row's account_name in "Account Name".
      set: {window: Create Bank Account, role: textbox, name: Account Name, value: "${{ row.account_name }}"}
    - id: click-search-cash
      action: 'Click "Search: Cash".'
      click: {window: Create Bank Account, role: button, name: "Search: Cash"}
    - id: click-finish
      action: Click "Finish".
      click: {window: Create Bank Account, role: button, name: Finish}
`

// on is a target in the Create Bank Account page.
func on(role, name string) protocol.Target {
	return protocol.Target{Window: "Create Bank Account", App: "msedge", Role: role, Name: name}
}

// TestAFixAddsWhatTheAgentDidBeforeTheStep checks that what the agent did
// to get the screen ready for a step becomes steps just before it, in the
// same block, the step itself, done on the element it names, left as it
// is, the rest of the workflow too; that a value the row gave is the
// row's, one it did not is named as put for every row; and that an added
// click checks its own button is there before it acts.
func TestAFixAddsWhatTheAgentDidBeforeTheStep(t *testing.T) {
	did := []protocol.Captured{
		{Kind: protocol.CapturedSet, Target: on("textbox", "Start Date"), Matches: 1, Value: "11/19/26"},
		{Kind: protocol.CapturedSet, Target: on("textbox", "Nickname"), Matches: 1, Value: "Payroll USD"},
		{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1},
	}
	f, err := Heal(bankFile, "click-search-cash", did, 1, map[string]string{"account_name": "Payroll USD"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(f.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, f.Text)
	}
	inner := w.Steps[0].ForEach.Steps
	var got []string
	for _, s := range inner {
		got = append(got, s.Action)
	}
	want := []string{`Put the row's account_name in "Account Name".`, `Put "11/19/26" in "Start Date".`, `Put the row's account_name in "Nickname".`,
		`Click "Save and Next".`, `Click "Search: Cash".`, `Click "Finish".`}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("steps %q, want %q", got, want)
	}
	if len(f.Added) != 3 || len(f.Literal) != 1 || f.Literal[0] != "11/19/26" {
		t.Errorf("the fix %+v", f)
	}
	if next := inner[3]; len(next.Expect) == 0 {
		t.Errorf("the added click checks nothing before it acts: %+v", next)
	}
}

// TestAFixNeverChangesARecordedStep checks that a fix only adds steps: when
// the agent did the step's kind of action on another element than the
// one the step names, there is no fix, as the step may have been done
// elsewhere or the action was getting ready, and only a person can tell;
// and that a step naming its element by a row's value, done on that row's
// element, is the step itself and stays as recorded.
func TestAFixNeverChangesARecordedStep(t *testing.T) {
	elsewhere := []protocol.Captured{{Kind: protocol.CapturedClick, Target: on("button", "Find cash account"), Matches: 1}}
	if f, err := Heal(bankFile, "click-search-cash", elsewhere, 1, nil); err == nil {
		t.Errorf("a fix from a click on another element: %+v", f)
	}
	byRow := strings.Replace(bankFile, `name: "Search: Cash"`, `name: "${{ row.account_name }}"`, 1)
	did := []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Payroll USD"), Matches: 1},
	}
	f, err := Heal(byRow, "click-search-cash", did, 1, map[string]string{"account_name": "Payroll USD"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.Text, `name: ${{ row.account_name }}`) || len(f.Added) != 1 {
		t.Errorf("the step by its row's value changed, or the fix %+v:\n%s", f.Added, f.Text)
	}
}

// TestAFixIsMadeOnce checks that a fix whose steps are already just before
// the step, as once it was accepted, changes nothing and is no fix; nor is
// one for a step the workflow does not have.
func TestAFixIsMadeOnce(t *testing.T) {
	did := []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1},
	}
	f, err := Heal(bankFile, "click-search-cash", did, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Heal(f.Text, "click-search-cash", did, 1, nil); err == nil {
		t.Errorf("the fix was made twice: %+v", again.Added)
	}
	if _, err := Heal(bankFile, "no-such-step", did, 1, nil); err == nil {
		t.Error("a fix for a step not there was made")
	}
}

// TestAFixIsOnlyMadeWhenTheStepIsSurelyItsOwn checks that there is no fix
// unless the agent's last action is the step itself on the element it
// names, a row's value there filled with the row's: not when the last
// action is of another kind or element, as an Enter that did the click's
// work; not when a getting-ready action acts on the step's own element;
// not when the step names a row's value and the agent acted on another
// row's element.
func TestAFixIsOnlyMadeWhenTheStepIsSurelyItsOwn(t *testing.T) {
	byRow := strings.Replace(bankFile, `name: "Search: Cash"`, `name: "${{ row.account_name }}"`, 1)
	row := map[string]string{"account_name": "Payroll USD"}
	for name, c := range map[string]struct {
		file string
		did  []protocol.Captured
	}{
		"an Enter last": {bankFile, []protocol.Captured{
			{Kind: protocol.CapturedSet, Target: on("textbox", "Search"), Matches: 1, Value: "cash"},
			{Kind: protocol.CapturedPress, Target: on("textbox", "Search"), Matches: 1, Value: "enter"}}},
		"the step's element as a link": {bankFile, []protocol.Captured{
			{Kind: protocol.CapturedClick, Target: on("link", "Search: Cash"), Matches: 1},
			{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1}}},
		"another row's element": {byRow, []protocol.Captured{
			{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
			{Kind: protocol.CapturedClick, Target: on("button", "Ops EUR"), Matches: 1}}},
	} {
		if f, err := Heal(c.file, "click-search-cash", c.did, 1, row); err == nil {
			t.Errorf("%s: a fix was made: %v", name, f.Added)
		}
	}
}

// TestAFixIsOnlyMadeWhenTheLastActionIsTheStepAsWritten checks that the
// agent's last action is the step itself only when it does what the step
// says, as well as where: the same keys, the same value, the same button,
// in the step's window. A step done otherwise, or elsewhere, gives no fix;
// done as written, it does.
func TestAFixIsOnlyMadeWhenTheLastActionIsTheStepAsWritten(t *testing.T) {
	pressFile := strings.Replace(bankFile, `click: {window: Create Bank Account, role: button, name: "Search: Cash"}`,
		`press: {window: Create Bank Account, role: textbox, name: Cash, keys: enter}`, 1)
	rightFile := strings.Replace(bankFile, `name: "Search: Cash"}`, `name: "Search: Cash", button: right}`, 1)
	row := map[string]string{"account_name": "Payroll USD"}
	ready := protocol.Captured{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1}
	elsewhere := on("button", "Search: Cash")
	elsewhere.Window = "Warning"
	for name, c := range map[string]struct {
		file, step string
		last       protocol.Captured
		fixed      bool
	}{
		"other keys": {pressFile, "click-search-cash",
			protocol.Captured{Kind: protocol.CapturedPress, Target: on("textbox", "Cash"), Matches: 1, Value: "tab"}, false},
		"the step's keys, written otherwise": {pressFile, "click-search-cash",
			protocol.Captured{Kind: protocol.CapturedPress, Target: on("textbox", "Cash"), Matches: 1, Value: "Enter"}, true},
		"another value": {bankFile, "set-account-name",
			protocol.Captured{Kind: protocol.CapturedSet, Target: on("textbox", "Account Name"), Matches: 1, Value: "Ops EUR"}, false},
		"the row's value": {bankFile, "set-account-name",
			protocol.Captured{Kind: protocol.CapturedSet, Target: on("textbox", "Account Name"), Matches: 1, Value: "Payroll USD"}, true},
		"another window": {bankFile, "click-search-cash",
			protocol.Captured{Kind: protocol.CapturedClick, Target: elsewhere, Matches: 1}, false},
		"a left click for a right one": {rightFile, "click-search-cash",
			protocol.Captured{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1}, false},
	} {
		f, err := Heal(c.file, c.step, []protocol.Captured{ready, c.last}, 1, row)
		if (err == nil) != c.fixed {
			t.Errorf("%s: fix %v, %v; want a fix: %v", name, f.Added, err, c.fixed)
		}
	}
}

// TestAFixSaysWhyAStepNamedByAnInputHasNone checks that a step naming its
// element by an input's value, which a fix does not know, gives no fix,
// and says so.
func TestAFixSaysWhyAStepNamedByAnInputHasNone(t *testing.T) {
	file := strings.Replace(bankFile, "inputs:\n", "inputs:\n- {name: company, type: text, default: Acme}\n", 1)
	file = strings.Replace(file, `name: "Search: Cash"}`, `name: "${{ inputs.company }}"}`, 1)
	did := []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Acme"), Matches: 1},
	}
	_, err := Heal(file, "click-search-cash", did, 1, nil)
	if err == nil || !strings.Contains(err.Error(), "inputs.company") || !strings.Contains(err.Error(), "a fix cannot know") {
		t.Errorf("the error %v; want it to name the input a fix cannot know", err)
	}
}

// TestAFixThatRepeatsAStepBeforeItIsNone checks that a fix adding a step the
// workflow already does just before the step is no fix, as playing both
// would do it twice, a Next pressed twice skipping a page.
func TestAFixThatRepeatsAStepBeforeItIsNone(t *testing.T) {
	next := []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1},
	}
	f, err := Heal(bankFile, "click-search-cash", next, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	more := append([]protocol.Captured{{Kind: protocol.CapturedSet, Target: on("textbox", "Start Date"), Matches: 1, Value: "11/19/26"}}, next...)
	if again, err := Heal(f.Text, "click-search-cash", more, 1, nil); err == nil {
		t.Errorf("a fix repeating Save and Next was made: %v", again.Added)
	}
}

// TestAFixNamesARowsElementByTheRow checks that a step the fix adds on an
// element named by the row's value, as a link showing the account, names
// it by that column, so each row acts on its own.
func TestAFixNamesARowsElementByTheRow(t *testing.T) {
	did := []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: on("link", "Payroll USD"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1},
	}
	f, err := Heal(bankFile, "click-search-cash", did, 1, map[string]string{"account_name": "Payroll USD"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Added) != 1 || f.Added[0].Click == nil || f.Added[0].Click.Name != "${{ row.account_name }}" {
		t.Errorf("the added step %+v", f.Added)
	}
}

// sealedFile is a workflow whose rows have a sealed account number, and
// which takes a sealed approver PIN.
const sealedFile = `name: Bank accounts
system: windows
inputs:
- {name: approver_pin, type: sealed}
- name: rows
  type: rows
  columns: [account_name, account_number]
  sealed_columns: [account_number]
steps:
- id: each
  action: For each row.
  for_each:
    rows: rows
    steps:
    - id: set-account-name
      action: Put the row's account_name in "Account Name".
      set: {window: Create Bank Account, role: textbox, name: Account Name, value: "${{ row.account_name }}"}
    - id: click-finish
      action: Click "Finish".
      click: {window: Create Bank Account, role: button, name: Finish}
`

// TestAFixTypesEachRowsOwnSealedValue checks that a value the agent typed
// as this row's sealed cell, ⟪account_number_2⟫ in row 2, is that column
// in the fix, so each later row types its own, and a sealed input's
// reference is that input; and that a fix holding any other reference,
// another row's cell or a value the guard found on the screen, is none.
func TestAFixTypesEachRowsOwnSealedValue(t *testing.T) {
	row := map[string]string{"account_name": "Payroll USD"}
	typed := func(field, value string) []protocol.Captured {
		return []protocol.Captured{
			{Kind: protocol.CapturedSet, Target: on("textbox", field), Matches: 1, Value: value},
			{Kind: protocol.CapturedClick, Target: on("button", "Finish"), Matches: 1},
		}
	}
	f, err := Heal(sealedFile, "click-finish", typed("Confirm Number", "⟪account_number_2⟫"), 2, row)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.Text, "⟪") || !strings.Contains(f.Text, "value: ${{ row.account_number }}") || len(f.Literal) != 0 {
		t.Errorf("the fix %+v:\n%s", f, f.Text)
	}
	f, err = Heal(sealedFile, "click-finish", typed("PIN", "⟪approver_pin⟫"), 2, row)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.Text, "⟪") || !strings.Contains(f.Text, "value: ${{ inputs.approver_pin }}") {
		t.Errorf("the fix:\n%s", f.Text)
	}
	for name, did := range map[string][]protocol.Captured{
		"another row's cell": typed("Confirm Number", "⟪account_number_1⟫"),
		"a value found":      typed("IBAN", "⟪found_1⟫"),
		"a secret not named": typed("Password", "⟪ebs-password⟫"),
		"a name sealed":      {{Kind: protocol.CapturedClick, Target: on("link", "⟪account_number_2⟫"), Matches: 1}, typed("", "")[1]},
	} {
		if f, err := Heal(sealedFile, "click-finish", did, 2, row); err == nil {
			t.Errorf("%s: a fix was made:\n%s", name, f.Text)
		}
	}
}

// TestAFixThatRepeatsAStepPlayedJustBeforeABlockIsNone checks that the
// steps the workflow does just before a step are found across a block's
// edge: before the if whose branch the step starts, and, for the first
// step of each row's, at the end of the row before. A fix adding one of
// them is none; a fix adding another is made.
func TestAFixThatRepeatsAStepPlayedJustBeforeABlockIsNone(t *testing.T) {
	ifFile := strings.Replace(bankFile, `    - id: click-search-cash
      action: 'Click "Search: Cash".'
      click: {window: Create Bank Account, role: button, name: "Search: Cash"}`, `    - id: click-next
      action: Click "Next".
      click: {window: Create Bank Account, role: button, name: Next}
    - id: if-cash
      action: Only when Cash shows.
      if:
        shows: {window: Create Bank Account, role: text, name: Cash}
        then:
        - id: click-search-cash
          action: 'Click "Search: Cash".'
          click: {window: Create Bank Account, role: button, name: "Search: Cash"}`, 1)
	row := map[string]string{"account_name": "Payroll USD"}
	click := func(name string) protocol.Captured {
		return protocol.Captured{Kind: protocol.CapturedClick, Target: on("button", name), Matches: 1}
	}
	if f, err := Heal(ifFile, "click-search-cash", []protocol.Captured{click("Next"), click("Search: Cash")}, 1, row); err == nil {
		t.Errorf("a fix repeating the Next before the if: %v", f.Added)
	}
	if _, err := Heal(ifFile, "click-search-cash", []protocol.Captured{click("Expand"), click("Search: Cash")}, 1, row); err != nil {
		t.Errorf("a fix adding a step not done before: %v", err)
	}
	name := protocol.Captured{Kind: protocol.CapturedSet, Target: on("textbox", "Account Name"), Matches: 1, Value: "Payroll USD"}
	if f, err := Heal(bankFile, "set-account-name", []protocol.Captured{click("Finish"), name}, 1, row); err == nil {
		t.Errorf("a fix repeating the Finish that ends the row before: %v", f.Added)
	}
}

// TestAFixTellsElementsWithNoNameByTheirIDs checks that an element with no
// name is told from another by its id: the agent's last action on another
// nameless field is not the step, and an action before it on another
// nameless field is not one on the step's own element.
func TestAFixTellsElementsWithNoNameByTheirIDs(t *testing.T) {
	file := strings.Replace(bankFile, `click: {window: Create Bank Account, role: button, name: "Search: Cash"}`,
		`click: {window: Create Bank Account, role: textbox, id: dateOfBirthInput}`, 1)
	field := func(id string) protocol.Captured {
		return protocol.Captured{Kind: protocol.CapturedClick, Matches: 1,
			Target: protocol.Target{Window: "Create Bank Account", App: "msedge", Role: "textbox", ID: id}}
	}
	if _, err := Heal(file, "click-search-cash", []protocol.Captured{field("firstName"), field("dateOfBirthInput")}, 1, nil); err != nil {
		t.Errorf("a fix clicking another nameless field first: %v", err)
	}
	if f, err := Heal(file, "click-search-cash", []protocol.Captured{field("firstName"), field("lastName")}, 1, nil); err == nil {
		t.Errorf("a fix whose last action was on another nameless field: %v", f.Added)
	}
}

// TestAFixNamesAnElementByTheWayARunFoundIt checks the fix for a step
// whose element a run found another way than its name: the step is named
// by that way alone, the name and id that found nothing left out, and
// nothing else changed; and that there is none for a step with no such
// way, for the neighbours, which name no element by themselves, or for a
// step the workflow has not.
func TestAFixNamesAnElementByTheWayARunFoundIt(t *testing.T) {
	file := strings.Replace(bankFile, `click: {window: Create Bank Account, role: button, name: "Search: Cash"}`,
		`click: {window: Create Bank Account, role: button, name: "Search: Cash", id: old-id, label: Find cash, near: [Cash]}`, 1)
	f, err := FoundBy(file, "click-search-cash", protocol.WayLabel)
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(f.Text))
	if err != nil {
		t.Fatal(err)
	}
	if c := w.Steps[0].ForEach.Steps[1].Click; c.Name != "" || c.ID != "" || c.Label != "Find cash" || c.Role != "button" ||
		len(w.Steps[0].ForEach.Steps) != 3 || !strings.Contains(f.Renamed, "label") {
		t.Errorf("the step %+v; the fix says %q", c, f.Renamed)
	}
	for name, c := range map[string][2]string{
		"no such way":    {"click-search-cash", protocol.WayPlaceholder},
		"the neighbours": {"click-search-cash", protocol.WayNear},
		"no such step":   {"click-nothing", protocol.WayLabel},
		"a step unfound": {"click-finish", protocol.WayLabel},
	} {
		if f, err := FoundBy(file, c[0], c[1]); err == nil {
			t.Errorf("%s: a fix was made: %s", name, f.Renamed)
		}
	}
}

// TestARecordingIsMendedWithWhatTheAgentDidInATrial checks that what the
// agent did for a step while a recording's draft was tried goes into the
// recording, as steps just before that step, under Heal's rules: the
// draft then holds them where Heal puts them, a value the row gave as the
// row's; the same fix again is refused, as the draft already does it; and
// one Heal refuses changes nothing.
func TestARecordingIsMendedWithWhatTheAgentDidInATrial(t *testing.T) {
	r, err := Start([]string{"account_name"}, nil, map[string]string{"account_name": "Payroll USD"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []protocol.Captured{
		one(protocol.CapturedSet, on("textbox", "Account Name"), "Payroll USD"),
		one(protocol.CapturedClick, on("button", "Search: Cash"), ""),
		one(protocol.CapturedClick, on("button", "Finish"), ""),
	} {
		r.Add(c)
	}
	did := []protocol.Captured{
		{Kind: protocol.CapturedSet, Target: on("textbox", "Nickname"), Matches: 1, Value: "Savings EUR"},
		{Kind: protocol.CapturedClick, Target: on("button", "Save and Next"), Matches: 1},
		{Kind: protocol.CapturedClick, Target: on("button", "Search: Cash"), Matches: 1},
	}
	row := map[string]string{"account_name": "Savings EUR"} // the trial's second row
	before, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Mend("click-finish", did, 2, row); err == nil {
		t.Error("what the agent did for another step was put before this one")
	}
	if same, _ := r.Finish("Bank accounts", "windows"); same.Text != before.Text {
		t.Errorf("a fix refused changed the draft:\n%s", same.Text)
	}
	f, err := r.Mend("click-search-cash", did, 2, row)
	if err != nil || len(f.Added) != 2 {
		t.Fatalf("mend: %+v, %v", f, err)
	}
	want := []string{`Put the row's account_name in "Account Name".`, `Put the row's account_name in "Nickname".`, `Click "Save and Next".`, `Click "Search: Cash".`, `Click "Finish".`}
	if got := lines(r.Steps()); strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("steps %q, want %q", got, want)
	}
	after, err := r.Finish("Bank accounts", "windows")
	if err != nil || !strings.Contains(after.Text, "Save and Next") || strings.Contains(after.Text, "Savings EUR") {
		t.Errorf("the draft mended: %v\n%s", err, after.Text)
	}
	if _, err := r.Mend("click-search-cash", did, 2, row); err == nil {
		t.Error("the same fix was put in twice")
	}
}
