// Tests for turning a person's actions into workflow steps as they are
// captured, and a recording into a workflow.

package recordings

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// columns, sealed and sample are the bank rows file's columns, those whose
// cells are sealed, and the row the person types while recording.
var (
	columns = []string{"country", "bank", "bank_number", "account_name", "account_number"}
	sealed  = []string{"account_number"}
	sample  = map[string]string{"country": "United States", "bank": "XB National", "bank_number": "021000018",
		"account_name": "Payroll USD", "account_number": "4410003"}
)

// in is a target in the Create Bank Account page, inside containers.
func in(role, name string, containers ...protocol.Container) protocol.Target {
	return protocol.Target{Window: "Create Bank Account", App: "msedge", In: containers, Role: role, Name: name}
}

// one is a captured action whose target matched one element.
func one(kind string, t protocol.Target, value string) protocol.Captured {
	return protocol.Captured{Kind: kind, Target: t, Value: value, Matches: 1, Button: "left", Count: 1}
}

// lines writes each step as one line: its action, then its block.
func lines(steps []Step) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Action)
	}
	return out
}

// TestEachActionBecomesAStep checks that a click, a field left, a choice
// in a dropdown and a key each become one step, in the person's order,
// with a value equal to the sample's cell bound to its column.
func TestEachActionBecomesAStep(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	r.Add(one(protocol.CapturedChoose, in("combobox", "Search By"), "Bank Number"))
	r.Add(one(protocol.CapturedPress, in("textbox", "Account Name"), "enter"))
	steps := r.Steps()
	want := []string{
		`Click "Create".`,
		`Put the row's account_name in "Account Name".`,
		`Choose "Bank Number" in "Search By".`,
		`Press enter in "Account Name".`,
	}
	if got := lines(steps); !slices.Equal(got, want) {
		t.Fatalf("steps:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if v := steps[1].Set.Value; v != "${{ row.account_name }}" {
		t.Errorf("the set's value is %q, want it bound to account_name", v)
	}
	if v := steps[2].Set; v.Value != "Bank Number" || v.Role != "combobox" {
		t.Errorf("the choice is %+v, want a set of the combobox to its option", v)
	}
}

// TestAFieldTypedAgainKeepsItsLastValue checks that a field left twice in a
// row is one step, with what it held the second time.
func TestAFieldTypedAgainKeepsItsLastValue(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("textbox", "Search"), "Unted"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Search"), "United States"))
	steps := r.Steps()
	if len(steps) != 1 || steps[0].Set.Value != "${{ row.country }}" {
		t.Errorf("steps %v, want one set to the row's country", lines(steps))
	}
}

// TestALineBreakInAValueIsANewLine checks that a value read with a lone
// "\r" between its lines, as Notepad on Windows gives one, is written with
// "\n": the draft reads back, and its set types the two lines.
func TestALineBreakInAValueIsANewLine(t *testing.T) {
	editor := protocol.Target{Window: "Untitled - Notepad", App: "Notepad", Role: "document", Name: "Text editor"}
	r := New(nil, nil, nil)
	r.Add(one(protocol.CapturedSet, editor, "test One\rtest two"))
	d, err := r.Finish("Notes", "windows")
	if err != nil {
		t.Fatalf("the draft: %v", err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("the draft does not read back: %v\n%s", err, d.Text)
	}
	if v := w.Steps[0].Set.Value; v != "test One\ntest two" {
		t.Errorf("the set's value is %q, want the two lines split by \\n", v)
	}
}

// TestADraftNotWrittenNamesTheStep checks that when a step's value cannot
// be written into the file, as a lone "\r" given in the panel, the error
// names that step by its number and id, not the lines of a file the person
// never sees.
func TestADraftNotWrittenNamesTheStep(t *testing.T) {
	editor := protocol.Target{Window: "Untitled - Notepad", App: "Notepad", Role: "document", Name: "Text editor"}
	r := New(nil, nil, nil)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, editor, "Hello"))
	if err := r.Mark(Mark{Kind: MarkValue, Step: 1, Value: "test One\rtest two"}); err != nil {
		t.Fatal(err)
	}
	_, err := r.Finish("Notes", "windows")
	if err == nil {
		t.Fatal("the draft was written")
	}
	if msg := err.Error(); !strings.Contains(msg, "step 2 (set-text-editor)") || strings.Contains(msg, "|") {
		t.Errorf("the error %q does not name step 2, set-text-editor, alone", msg)
	}
}

// TestAPickKeepsItsRowAndItsContainers checks that a click in a list keeps
// the texts of its row bound to the columns whose sample cells they equal,
// leaving out the rest, which another row shows otherwise; a pick none of
// whose texts a column holds keeps them as they show; and the containers
// it sits in.
func TestAPickKeepsItsRowAndItsContainers(t *testing.T) {
	popup := protocol.Container{Role: "dialog", Name: "Search and Select: Bank Name"}
	results := protocol.Container{Role: "table", Name: "Results"}
	pick := in("radio", "Select", popup, results)
	pick.Row = []string{"XB National", "021000018", "United States", "021000018-001"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, pick, ""))
	s := r.Steps()[0]
	// The branch number no column holds is this row's own: another row's
	// differs, so it is left out.
	if want := []string{"${{ row.bank }}", "${{ row.bank_number }}", "${{ row.country }}"}; !slices.Equal(s.Click.Row, want) {
		t.Errorf("the pick's row is %q, want %q", s.Click.Row, want)
	}
	gl := in("radio", "Select", popup, results)
	gl.Row = []string{"01", "Example Holdings"}
	r.Add(one(protocol.CapturedClick, gl, ""))
	if got := r.Steps()[1].Click.Row; !slices.Equal(got, gl.Row) {
		t.Errorf("a pick no column names keeps its row's texts as they show: %q", got)
	}
	if want := []workflows.Container{{Role: "dialog", Name: "Search and Select: Bank Name"}, {Role: "table", Name: "Results"}}; !slices.Equal(s.Click.In, want) {
		t.Errorf("the pick's containers are %+v", s.Click.In)
	}
}

// TestAPickWhoseColumnsShowOnSeveralRowsKeepsItsOtherTexts checks that a
// pick whose bound texts each showed on several rows as it was recorded,
// as a bank's number on each of its branches, keeps its other texts too,
// the branch's name, so the step names one row, but not one made from a
// bound text, as the branch's own number, which changes with the row; and
// one whose bound text showed on its row alone keeps that alone.
func TestAPickWhoseColumnsShowOnSeveralRowsKeepsItsOtherTexts(t *testing.T) {
	popup := protocol.Container{Role: "dialog", Name: "Search and Select: Branch Name"}
	branch := in("radio", "Select", popup)
	branch.Row = []string{"Main Branch", "021000018-001", "021000018"}
	r := New(columns, sealed, sample)
	c := one(protocol.CapturedClick, branch, "")
	c.RowCounts = []int{1, 1, 9}
	r.Add(c)
	if want := []string{"Main Branch", "${{ row.bank_number }}"}; !slices.Equal(r.Steps()[0].Click.Row, want) {
		t.Errorf("the branch's pick keys on %q, want %q", r.Steps()[0].Click.Row, want)
	}
	bank := in("radio", "Select", protocol.Container{Role: "dialog", Name: "Search and Select: Bank Name"})
	bank.Row = []string{"XB National Union NA", "021000018"}
	c = one(protocol.CapturedClick, bank, "")
	c.RowCounts = []int{2, 1}
	r.Add(c)
	if want := []string{"${{ row.bank_number }}"}; !slices.Equal(r.Steps()[1].Click.Row, want) {
		t.Errorf("the bank's pick keys on %q, want %q", r.Steps()[1].Click.Row, want)
	}
}

// TestAStepKeepsItsElementsID checks that a captured element's id, as a
// web page's HTML id, goes into its step's target as it is.
func TestAStepKeepsItsElementsID(t *testing.T) {
	goButton := in("button", "Go", protocol.Container{Role: "dialog", Name: "Search and Select: Company"})
	goButton.ID = "company-go"
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, goButton, ""))
	if got := r.Steps()[0].Click.ID; got != "company-go" {
		t.Errorf("the step's target id is %q, want company-go", got)
	}
}

// TestALauncherClickBecomesOpen checks that a click in the system's
// launcher, followed by an action in an app's window, becomes a step that
// opens that app.
func TestALauncherClickBecomesOpen(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(protocol.Captured{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Taskbar", Role: "button", Name: "Microsoft Edge"},
		Matches: 1, Launcher: true})
	r.Add(one(protocol.CapturedClick, protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "button", Name: "Search"}, ""))
	steps := r.Steps()
	if len(steps) != 2 || steps[0].Open == nil || steps[0].Open.App != "msedge" {
		t.Errorf("steps %v, want the launcher's click to open msedge", lines(steps))
	}
}

// TestALauncherClickOpensTheAppOfTheFirstActionWithOne checks that a
// launcher's click opens the app of the first action after it that names
// one, though a press with no app came between, as a key pressed while
// the app was still starting; and that a launcher click never followed
// by an app's action keeps the app's own name, without what the taskbar
// adds to its label ("- 1 running window pinned").
func TestALauncherClickOpensTheAppOfTheFirstActionWithOne(t *testing.T) {
	edge := protocol.Captured{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Taskbar", Role: "button",
		Name: "Microsoft Edge - 1 running window pinned"}, Matches: 1, Launcher: true}
	r := New(columns, sealed, sample)
	r.Add(edge)
	r.Add(protocol.Captured{Kind: protocol.CapturedPress, Target: protocol.Target{Window: "New tab"}, Matches: 1, Value: "enter"})
	r.Add(one(protocol.CapturedClick, protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "button", Name: "Search"}, ""))
	if steps := r.Steps(); steps[0].Open == nil || steps[0].Open.App != "msedge" {
		t.Errorf("steps %v, want the launcher's click to open msedge", lines(steps))
	}
	alone := New(columns, sealed, sample)
	alone.Add(edge)
	if steps := alone.Steps(); steps[0].Open == nil || steps[0].Open.App != "Microsoft Edge" || steps[0].Action != "Open Microsoft Edge." {
		t.Errorf("steps %v, want it to open Microsoft Edge", lines(steps))
	}
}

// TestAnAppStartedFromStartOrRunOpensIt checks that what starts an app
// from the Start menu's search (its name typed, Enter) or the Run box
// (Windows+R, an address typed, Enter or OK) becomes one step opening the
// app the next action is in, on the page it shows, as a taskbar click does.
func TestAnAppStartedFromStartOrRunOpensIt(t *testing.T) {
	search := protocol.Target{Window: "Search", App: "SearchHost", Role: "textbox", Name: "Search box"}
	run := protocol.Target{Window: "Run", App: "explorer", Role: "textbox", Name: "Open:"}
	for name, launch := range map[string][]protocol.Captured{
		"start": {
			{Kind: protocol.CapturedPress, Target: protocol.Target{Window: "Taskbar", App: "explorer"}, Matches: 1, Value: "super", Launcher: true},
			{Kind: protocol.CapturedSet, Target: search, Matches: 1, Value: "edge", Launcher: true},
			{Kind: protocol.CapturedPress, Target: search, Matches: 1, Value: "enter", Launcher: true},
		},
		"run": {
			{Kind: protocol.CapturedPress, Target: protocol.Target{Window: "Desktop", App: "explorer"}, Matches: 1, Value: "super+r", Launcher: true},
			{Kind: protocol.CapturedSet, Target: run, Matches: 1, Value: "ht", Launcher: true},
			{Kind: protocol.CapturedPress, Target: run, Matches: 1, Value: "enter", Launcher: true},
		},
		"run, then OK": {
			{Kind: protocol.CapturedSet, Target: run, Matches: 1, Value: "ht", Launcher: true},
			{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Run", App: "explorer", Role: "button", Name: "OK"}, Matches: 1, Launcher: true},
		},
	} {
		r := New(columns, sealed, sample)
		for _, c := range launch {
			r.Add(c)
		}
		first := one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD")
		first.Page = "http://192.168.64.1:8788/bank/"
		r.Add(first)
		steps := r.Steps()
		if len(steps) != 2 || steps[0].Open == nil || steps[0].Open.App != "msedge" || !slices.Equal(steps[0].Open.URLs, []string{"${{ inputs.start_page }}"}) {
			t.Errorf("%s: steps %v, want msedge opened on the page, then the first action", name, lines(steps))
		}
	}
}

// TestAPasswordFieldIsNeverRead checks that a password field's step takes
// a sealed input of its own, never a value, and that the person can make
// it a vault secret instead.
func TestAPasswordFieldIsNeverRead(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(protocol.Captured{Kind: protocol.CapturedSet, Target: in("textbox", "Password"), Matches: 1, Protected: true})
	if v := r.Steps()[0].Set.Value; v != "${{ inputs.password }}" {
		t.Errorf("the password's value is %q, want a sealed input", v)
	}
	if err := r.Mark(Mark{Kind: MarkValue, Step: 0, Value: "⟪ebs-password⟫"}); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Text, "⟪ebs-password⟫") || strings.Contains(d.Text, "inputs.password") {
		t.Errorf("the workflow:\n%s", d.Text)
	}
}

// TestASealedSetInAPageNamesItsSite checks that a set of a sealed value
// in a browser page, a sealed column's or a password's, names the page's
// site, as the start page input when the page is on the start page's site
// so a run given another address follows it; and that a set of a plain
// value names none.
func TestASealedSetInAPageNamesItsSite(t *testing.T) {
	at := func(c protocol.Captured, page string) protocol.Captured {
		c.Page = page
		return c
	}
	r := New(columns, sealed, sample)
	r.Add(at(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"), "https://bank.example.com/accounts"))
	r.Add(at(one(protocol.CapturedSet, in("textbox", "Account Number"), "4410003"), "https://bank.example.com/accounts"))
	r.Add(at(protocol.Captured{Kind: protocol.CapturedSet, Target: in("textbox", "Password"), Matches: 1, Protected: true}, "https://sso.example.org/auth"))
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("the workflow does not parse: %v\n%s", err, d.Text)
	}
	sites := map[string]string{}
	var walk func([]workflows.Step)
	walk = func(steps []workflows.Step) {
		for _, s := range steps {
			if s.Set != nil {
				sites[s.Set.Name] = s.Set.Site
			}
			if s.ForEach != nil {
				walk(s.ForEach.Steps)
			}
		}
	}
	walk(w.Steps)
	want := map[string]string{"Account Name": "", "Account Number": "${{ inputs.start_page }}", "Password": "https://sso.example.org"}
	if !maps.Equal(sites, want) {
		t.Errorf("the sets' sites are %q, want %q:\n%s", sites, want, d.Text)
	}
}

// TestAPasswordFieldWithALongLabelTakesAShortInput checks that the sealed
// input a password field takes is named within the format's 40
// characters, however long the field's label, so the draft is made.
func TestAPasswordFieldWithALongLabelTakesAShortInput(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(protocol.Captured{Kind: protocol.CapturedSet, Matches: 1, Protected: true,
		Target: in("textbox", "Enter the one-time password sent to your registered device")})
	v := r.Steps()[0].Set.Value
	if name := strings.TrimSuffix(strings.TrimPrefix(v, "${{ inputs."), " }}"); len(name) > 40 || name == "" {
		t.Errorf("the input is %q", v)
	}
	if _, err := r.Finish("Sign in", "windows"); err != nil {
		t.Error(err)
	}
}

// TestASubmitChecksAPasswordFieldIsThereNotItsValue checks that a submit
// after a password field expects the field to be there, never its value,
// which no read gives; and that the field made a vault secret leaves a
// draft that is made, with no input left over.
func TestASubmitChecksAPasswordFieldIsThereNotItsValue(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("textbox", "User"), "ada"))
	r.Add(protocol.Captured{Kind: protocol.CapturedSet, Target: in("textbox", "Password"), Matches: 1, Protected: true})
	signIn := one(protocol.CapturedClick, in("button", "Sign in"), "")
	signIn.Submits = true
	r.Add(signIn)
	got := r.Steps()[2].Expect
	if len(got) != 2 || got[1].Name != "Password" || got[1].Value != nil || got[0].Value == nil || *got[0].Value != "ada" {
		t.Errorf("the sign-in expects %+v, want User with its value and Password with none", got)
	}
	if err := r.Mark(Mark{Kind: MarkValue, Step: 1, Value: "⟪ebs-password⟫"}); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Sign in", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Text, "inputs.password") || strings.Count(d.Text, "value: ⟪ebs-password⟫") != 1 {
		t.Errorf("the workflow:\n%s", d.Text)
	}
}

// TestASignInTriedAgainKeepsTheTryThatWorked checks that a sign-in
// submitted again at once, its fields, or some of them, given the same
// values again, a password among them, keeps only the later try: the
// first failed, as a
// password mistyped, which no read can tell from the right one, and a run
// would type the one sealed input twice. Every other second submit stays:
// another user's name, a step between the tries, a form with no password,
// a first try that went to another page.
func TestASignInTriedAgainKeepsTheTryThatWorked(t *testing.T) {
	user := func(name string) protocol.Captured { return one(protocol.CapturedSet, in("textbox", "Username"), name) }
	password := protocol.Captured{Kind: protocol.CapturedSet, Target: in("textbox", "Password"), Matches: 1, Protected: true}
	submit := func(changes ...string) protocol.Captured {
		c := did(protocol.CapturedClick, in("button", "Submit"), "", changes...)
		c.Submits = true
		return c
	}
	failed, worked := submit(`+ text "Your password is invalid!"`), submit(`+ page https://bank.example.com/home`)
	for name, c := range map[string]struct {
		actions []protocol.Captured
		steps   int
	}{
		"a password tried again": {[]protocol.Captured{user("student"), password, failed, user("student"), password, worked}, 3},
		"the password alone":     {[]protocol.Captured{user("student"), password, failed, password, worked}, 3},
		"a field filled twice":   {[]protocol.Captured{user("student"), password, failed, password, user("student"), password, worked}, 4},
		"another user":           {[]protocol.Captured{user("student"), password, failed, user("teacher"), password, worked}, 6},
		"a step between": {[]protocol.Captured{user("student"), password, failed,
			one(protocol.CapturedClick, in("button", "OK"), ""), user("student"), password, worked}, 7},
		"no password":            {[]protocol.Captured{user("student"), failed, user("student"), worked}, 4},
		"a first try that moved": {[]protocol.Captured{user("student"), password, worked, user("student"), password, worked}, 6},
	} {
		r := New(nil, nil, nil)
		for _, a := range c.actions {
			r.Add(a)
		}
		if got := r.Steps(); len(got) != c.steps {
			t.Errorf("%s: steps %q, want %d", name, lines(got), c.steps)
		}
	}
	r := New(nil, nil, nil)
	for _, a := range []protocol.Captured{user("student"), password, failed, user("student"), password, worked} {
		r.Add(a)
	}
	steps := r.Steps()
	if got := steps[2].behind; len(got) != 1 || got[0].Evidence.Changes[0] != worked.Evidence.Changes[0] {
		t.Errorf("the submit kept is %+v, want the try that worked", got)
	}
	if d, err := r.Finish("Sign in", "windows"); err != nil || strings.Count(d.Text, "value: ${{ inputs.password }}") != 1 {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
}

// TestAStepInANewWindowLooksAgain checks that a step in a window or popup
// a click opened gets a retry, as a popup is slow to open.
func TestAStepInANewWindowLooksAgain(t *testing.T) {
	popup := protocol.Container{Role: "dialog", Name: "Search and Select: Country"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Search: Country"), ""))
	r.Add(one(protocol.CapturedSet, in("textbox", "Search", popup), "United States"))
	r.Add(one(protocol.CapturedClick, in("button", "Go", popup), ""))
	steps := r.Steps()
	if steps[1].Retry == nil || steps[2].Retry != nil {
		t.Errorf("retries %v, %v: want one on the first step in the popup only", steps[1].Retry, steps[2].Retry)
	}
}

// bankActions are the bank flow's actions: open the app, look the account
// up, create it, pick its bank in a popup, type its name, save.
func bankActions() []protocol.Captured {
	page := protocol.Target{Window: "Manage Bank Accounts", App: "msedge"}
	at := func(role, name string) protocol.Target { t := page; t.Role, t.Name = role, name; return t }
	popup := protocol.Container{Role: "dialog", Name: "Search and Select: Bank Name"}
	pick := in("radio", "Select", popup)
	pick.Row = []string{"XB National", "021000018"}
	return []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Taskbar", Role: "button", Name: "Microsoft Edge"}, Matches: 1, Launcher: true},
		one(protocol.CapturedSet, at("textbox", "Account Name"), "Payroll USD"),
		one(protocol.CapturedClick, at("button", "Search"), ""),
		one(protocol.CapturedClick, at("button", "Create"), ""),
		one(protocol.CapturedClick, in("button", "Search: Bank Name"), ""),
		one(protocol.CapturedSet, in("textbox", "Search", popup), "021000018"),
		one(protocol.CapturedClick, in("button", "Go", popup), ""),
		{Kind: protocol.CapturedClick, Target: pick, Matches: 1, Button: "left", Count: 1},
		one(protocol.CapturedSet, in("textbox", "Account Number"), "4410003"),
		{Kind: protocol.CapturedClick, Target: in("button", "Save"), Matches: 2, Button: "left", Count: 1},
	}
}

// TestFinishWrapsTheRowsStepsInAForEach checks that the steps from the
// first to the last that use a row's value play for each row, the steps
// before stay outside, and the text is a workflow the format reads.
func TestFinishWrapsTheRowsStepsInAForEach(t *testing.T) {
	r := New(columns, sealed, sample)
	for _, c := range bankActions() {
		r.Add(c)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("the workflow does not parse: %v\n%s", err, d.Text)
	}
	if len(w.Steps) != 2 || w.Steps[0].Open == nil || w.Steps[1].ForEach == nil {
		t.Fatalf("top steps: want open then a for_each:\n%s", d.Text)
	}
	inner := w.Steps[1].ForEach.Steps
	if first, last := inner[0].Action, inner[len(inner)-1].Action; first != `Put the row's account_name in "Account Name".` || last != `Click "Save".` {
		t.Errorf("the for_each runs from %q to %q", first, last)
	}
	if rows := w.Inputs[0]; rows.Type != workflows.TypeRows || !slices.Equal(rows.Columns, columns) || !slices.Contains(rows.SealedColumns, "account_number") {
		t.Errorf("the rows input is %+v, want its columns with account_number sealed", rows)
	}
}

// TestFinishListsATargetThatMatchedSeveral checks that a step whose target
// matched several elements, or none, when captured is a problem to fix
// before saving.
func TestFinishListsATargetThatMatchedSeveral(t *testing.T) {
	r := New(columns, sealed, sample)
	for _, c := range bankActions() {
		r.Add(c)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Problems) != 1 || !strings.Contains(d.Problems[0].Text, `matched 2 elements`) || d.Problems[0].Step == "" {
		t.Errorf("problems %+v, want the Save button that matched 2", d.Problems)
	}
}

// TestFinishSuggestsFindingItFirst checks that a search on a row's value
// before the steps that create the record is offered as find it first.
func TestFinishSuggestsFindingItFirst(t *testing.T) {
	r := New(columns, sealed, sample)
	for _, c := range bankActions() {
		r.Add(c)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Suggestions) != 1 || d.Suggestions[0].Kind != SuggestFindFirst || !strings.Contains(d.Suggestions[0].Text, "account_name") {
		t.Errorf("suggestions %+v, want find it first on account_name", d.Suggestions)
	}
}

// TestASubmitChecksTheFieldsFilledBeforeIt checks that a click that may
// submit, as the driver marks one, expects each field filled since the
// last submit to hold its value, so the driver checks them just before it
// acts; and one with no field filled before it expects its own button.
func TestASubmitChecksTheFieldsFilledBeforeIt(t *testing.T) {
	r := New(columns, sealed, sample)
	save := one(protocol.CapturedClick, in("button", "Save and Next"), "")
	save.Submits = true
	r.Add(one(protocol.CapturedClick, in("checkbox", "Payables"), ""))
	r.Add(save)
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Number"), "4410003"))
	r.Add(save)
	steps := r.Steps()
	first, second := steps[1].Expect, steps[4].Expect
	if len(first) != 1 || first[0].Name != "Save and Next" || first[0].Value != nil {
		t.Errorf("the first save expects %+v, want its own button", first)
	}
	if len(second) != 2 || second[0].Name != "Account Name" || *second[0].Value != "${{ row.account_name }}" ||
		second[1].Name != "Account Number" || *second[1].Value != "${{ row.account_number }}" {
		t.Errorf("the second save expects %+v, want the two fields with their row's values", second)
	}
	if _, err := r.Finish("Bank accounts", "windows"); err != nil {
		t.Errorf("the workflow breaks a rule: %v", err)
	}
}

// TestAKeyThatMaySubmitChecksTheFieldsFilledBeforeIt checks that a press
// the driver takes as one that may send or submit (Enter, Ctrl+S, Cmd+S,
// a key that closes a window, Space on a button) expects the fields filled
// before it, or its own element, as a click that may submit does; that a
// key that submits nothing (Tab, Escape) expects nothing; and that such a
// press in a window, with nothing to check, is a problem to fix.
func TestAKeyThatMaySubmitChecksTheFieldsFilledBeforeIt(t *testing.T) {
	expects := func(keys string, t protocol.Target, filled bool) []workflows.Check {
		r := New(columns, sealed, sample)
		if filled {
			r.Add(one(protocol.CapturedSet, in("textbox", "Search"), "XB National"))
		}
		r.Add(one(protocol.CapturedPress, t, keys))
		steps := r.Steps()
		return steps[len(steps)-1].Expect
	}
	field := in("textbox", "Search")
	for _, keys := range []string{"enter", "ctrl+s", "super+s", "cmd+s", "alt+f4", "shift+enter"} {
		if got := expects(keys, field, true); len(got) != 1 || got[0].Name != "Search" || *got[0].Value != "${{ row.bank }}" {
			t.Errorf("%s expects %+v, want the search field with the row's bank", keys, got)
		}
	}
	if got := expects("space", in("button", "Pay"), false); len(got) != 1 || got[0].Name != "Pay" || got[0].Value != nil {
		t.Errorf("space on a button expects %+v, want the button", got)
	}
	for _, keys := range []string{"tab", "escape", "ctrl+c", "space"} {
		if got := expects(keys, field, true); got != nil {
			t.Errorf("%s expects %+v, want nothing", keys, got)
		}
	}
	window := protocol.Target{Window: "Create Bank Account", App: "msedge"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedPress, window, "ctrl+s"))
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil || len(d.Problems) != 1 || !strings.Contains(d.Problems[0].Text, "may submit") {
		t.Errorf("ctrl+s in a window with nothing to check: %v %+v", err, d.Problems)
	}
}

// TestASubmitChecksTheFieldsAsTheyStand checks that what a submit expects
// follows the panel's changes to the steps before it: a value changed to a
// row's column is checked as that column, a field whose step is deleted is
// no longer checked, and a field set from a copy whose step is deleted is
// checked for the value it was given, so the draft is still made.
func TestASubmitChecksTheFieldsAsTheyStand(t *testing.T) {
	save := one(protocol.CapturedClick, in("button", "Save"), "")
	save.Submits = true
	expects := func(r *Recording) []workflows.Check {
		steps := r.Steps()
		return steps[len(steps)-1].Expect
	}

	changed := New(columns, sealed, sample)
	changed.Add(one(protocol.CapturedSet, in("textbox", "Supplier"), "Acme"))
	changed.Add(save)
	if err := changed.Mark(Mark{Kind: MarkValue, Step: 0, Value: "${{ row.bank }}"}); err != nil {
		t.Fatal(err)
	}
	if got := expects(changed); len(got) != 1 || *got[0].Value != "${{ row.bank }}" {
		t.Errorf("after a value changed, the save expects %+v, want the row's bank", got)
	}
	if d, err := changed.Finish("Bank accounts", "windows"); err != nil || strings.Contains(d.Text, "Acme") {
		t.Errorf("the draft still checks the value before the change: %v\n%s", err, d.Text)
	}

	deleted := New(columns, sealed, sample)
	deleted.Add(one(protocol.CapturedSet, in("textbox", "Supplier"), "Acme"))
	deleted.Add(save)
	if err := deleted.Mark(Mark{Kind: MarkDelete, Step: 0}); err != nil {
		t.Fatal(err)
	}
	if got := expects(deleted); len(got) != 1 || got[0].Name != "Save" || got[0].Value != nil {
		t.Errorf("after the field's step was deleted, the save expects %+v, want its own button", got)
	}

	copied := New(columns, sealed, sample)
	copied.Add(one(protocol.CapturedCopy, in("text", "Reference"), "REF-77"))
	copied.Add(one(protocol.CapturedSet, in("textbox", "Ref"), "REF-77"))
	copied.Add(save)
	if err := copied.Mark(Mark{Kind: MarkDelete, Step: 0}); err != nil {
		t.Fatal(err)
	}
	if got := expects(copied); len(got) != 1 || *got[0].Value != "REF-77" {
		t.Errorf("after the copy was deleted, the save expects %+v, want the value given", got)
	}
	if _, err := copied.Finish("Bank accounts", "windows"); err != nil {
		t.Errorf("the draft after the copy was deleted: %v", err)
	}
}

// TestASubmitChecksOnlyFieldsOnItsOwnPage checks that a submit leaves out
// the fields filled in another window, or in a popup it is not in, which
// are no longer on the screen when it goes.
func TestASubmitChecksOnlyFieldsOnItsOwnPage(t *testing.T) {
	popup := protocol.Container{Role: "window", Name: "Search and Select: Country"}
	r := New(columns, sealed, sample)
	other := in("textbox", "Account Name")
	other.Window = "Manage Bank Accounts"
	r.Add(one(protocol.CapturedSet, other, "Payroll USD"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Search", popup), "United States"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), "11/12/26"))
	save := one(protocol.CapturedClick, in("button", "Save and Next"), "")
	save.Submits = true
	r.Add(save)
	got := r.Steps()[3].Expect
	if len(got) != 1 || got[0].Name != "Start Date" {
		t.Errorf("the save expects %+v, want the Start Date alone", got)
	}
}

// TestASubmitChecksWhatAFieldHoldsOnceAPickFilledIt checks that a field
// typed into and then filled by a suggestion picked from its list, as
// "Bou" then "Boulder", is not checked for what was typed, which it no
// longer holds; and that a submit in a dialog checks only the dialog's
// fields, not those of the page it covers.
func TestASubmitChecksWhatAFieldHoldsOnceAPickFilledIt(t *testing.T) {
	dialog := protocol.Container{Role: "dialog", Name: "New contact"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("textbox", "Paste here"), "CUST-7781"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Name", dialog), "Ada"))
	r.Add(one(protocol.CapturedSet, in("combobox", "City", dialog), "Bou"))
	r.Add(one(protocol.CapturedClick, in("option", "Boulder", dialog), ""))
	save := one(protocol.CapturedClick, in("button", "Save Contact", dialog), "")
	save.Submits = true
	r.Add(save)
	steps := r.Steps()
	got := steps[len(steps)-1].Expect
	if len(got) != 1 || got[0].Name != "Name" {
		t.Errorf("the save expects %+v, want the dialog's Name alone", got)
	}
}

// TestAPickClickedTwiceIsOneStep checks that the same radio clicked twice
// in a row is one step, as picking it again changes nothing.
func TestAPickClickedTwiceIsOneStep(t *testing.T) {
	pick := in("radio", "Select")
	pick.Row = []string{"XB National", "021000018"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, pick, ""))
	r.Add(one(protocol.CapturedClick, pick, ""))
	r.Add(one(protocol.CapturedClick, in("button", "Select"), ""))
	r.Add(one(protocol.CapturedClick, in("button", "Select"), ""))
	if got := len(r.Steps()); got != 3 {
		t.Errorf("%d steps: %q, want the pick once and the button twice", got, lines(r.Steps()))
	}
}

// TestFindingItFirstIsAccepted checks that accepting find it first plays
// the steps after the search only when the search does not show the row's
// value, and that it is then no longer suggested.
func TestFindingItFirstIsAccepted(t *testing.T) {
	r := New(columns, sealed, sample)
	for _, c := range bankActions() {
		r.Add(c)
	}
	if err := r.Accept(SuggestFindFirst); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	inner := w.Steps[1].ForEach.Steps
	last := inner[len(inner)-1]
	if len(inner) != 3 || last.If == nil || last.If.Shows == nil || !last.If.Shows.Gone ||
		last.If.Shows.Name != "${{ row.account_name }}" || last.If.Then[0].Action != `Click "Create".` || last.Timeout != "5s" {
		t.Errorf("want the account looked up, then an if around the rest:\n%s", d.Text)
	}
	if len(d.Suggestions) != 0 {
		t.Errorf("still suggested: %+v", d.Suggestions)
	}
	if err := r.Accept("fly"); err == nil {
		t.Error("a suggestion that does not exist was accepted")
	}
}

// TestFindingItFirstIsOnlyForTheRecordsOwnSearch checks that find it first
// is offered for a search on the page that a create button follows, not
// for a search in a picker's popup, nor for one inside the if a find it
// first made, nor because a later click on a section names "create": so
// once accepted it does not come back for the bank picker after it. Words
// the page takes a press on, with no role, may create, as a link does.
func TestFindingItFirstIsOnlyForTheRecordsOwnSearch(t *testing.T) {
	r := New(columns, sealed, sample)
	for _, c := range bankActions() {
		r.Add(c)
	}
	r.Add(one(protocol.CapturedClick, in("group", "Create Bank Account steps"), ""))
	if err := r.Accept(SuggestFindFirst); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Suggestions) != 0 {
		t.Errorf("suggested again after accepting: %+v", d.Suggestions)
	}
	popup := protocol.Container{Role: "dialog", Name: "Search and Select: Bank Name"}
	picker := New(columns, sealed, sample)
	picker.Add(one(protocol.CapturedSet, in("textbox", "Search", popup), "021000018"))
	picker.Add(one(protocol.CapturedClick, in("button", "Go", popup), ""))
	picker.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	if d, err := picker.Finish("Bank accounts", "windows"); err != nil || len(d.Suggestions) != 0 {
		t.Errorf("a picker's search was suggested: %v %+v", err, d.Suggestions)
	}
	words := New(columns, sealed, sample)
	words.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	words.Add(one(protocol.CapturedClick, in("button", "Search"), ""))
	words.Add(one(protocol.CapturedClick, in("text", "Create account"), ""))
	if d, err := words.Finish("Bank accounts", "windows"); err != nil || len(d.Suggestions) != 1 {
		t.Errorf("a create the page takes presses on, with no role, was not suggested: %v %+v", err, d.Suggestions)
	}
}

// TestMarksChangeTheSteps checks the recording panel's controls: a step
// deleted, a note on the next step, and marks that set where each row
// starts and ends.
func TestMarksChangeTheSteps(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedClick, in("button", "Oops"), ""))
	if err := r.Mark(Mark{Kind: MarkDelete, Step: 1}); err != nil {
		t.Fatal(err)
	}
	r.Mark(Mark{Kind: MarkEachStart})
	r.Mark(Mark{Kind: MarkNote, Value: "Check the name before typing it."})
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	r.Mark(Mark{Kind: MarkEachEnd})
	r.Add(one(protocol.CapturedClick, in("button", "Done"), ""))
	if got := lines(r.Steps()); !slices.Equal(got, []string{`Click "Create".`, `Put the row's account_name in "Account Name".`, `Click "Done".`}) {
		t.Fatalf("steps %q", got)
	}
	if g := r.Steps()[1].Guide; g != "Check the name before typing it." {
		t.Errorf("the note became guide %q", g)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	if len(w.Steps) != 3 || w.Steps[1].ForEach == nil || len(w.Steps[1].ForEach.Steps) != 1 {
		t.Errorf("want create, a for_each of one step, done:\n%s", d.Text)
	}
	if err := r.Mark(Mark{Kind: MarkDelete, Step: 9}); err == nil {
		t.Error("deleting a step that does not exist was taken")
	}
}

// TestAnIfMarkWrapsTheStepsUntilItsEnd checks that the steps recorded
// between an if mark and its end play only when its condition holds.
func TestAnIfMarkWrapsTheStepsUntilItsEnd(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Mark(Mark{Kind: MarkIfStart, If: &workflows.If{Shows: &workflows.Shown{
		Target: workflows.Target{Window: "Manage Bank Accounts", Role: "text", Name: "No results found"}}}})
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Mark(Mark{Kind: MarkIfEnd})
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	if len(w.Steps) != 1 || w.Steps[0].If == nil || w.Steps[0].If.Shows == nil || len(w.Steps[0].If.Then) != 1 {
		t.Errorf("want one if holding the click:\n%s", d.Text)
	}
}

// TestWrapPutsStepsAlreadyRecordedInABlock checks that steps already
// recorded can be put in an if, or in each row's steps, by their numbers,
// and that a range cutting through another block is refused.
func TestWrapPutsStepsAlreadyRecordedInABlock(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Search"), ""))
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, in("edit", "Account Name"), "Payroll USD"))
	r.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	shown := &workflows.If{Shows: &workflows.Shown{Gone: true,
		Target: workflows.Target{Window: "Manage Bank Accounts", Name: "${{ row.account_name }}"}}}
	if err := r.Mark(Mark{Kind: MarkWrapIf, Step: 1, Last: 3, If: shown}); err != nil {
		t.Fatal(err)
	}
	if err := r.Mark(Mark{Kind: MarkWrapEach, Step: 0, Last: 3}); err != nil {
		t.Fatal(err)
	}
	if err := r.Mark(Mark{Kind: MarkWrapIf, Step: 0, Last: 1, If: shown}); err == nil {
		t.Error("a wrap cutting through the if was taken")
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	if len(w.Steps) != 1 || w.Steps[0].ForEach == nil {
		t.Fatalf("want one for_each:\n%s", d.Text)
	}
	each := w.Steps[0].ForEach.Steps
	if len(each) != 2 || each[0].Click == nil || each[1].If == nil || len(each[1].If.Then) != 3 {
		t.Errorf("want the search, then an if holding create, the name and save:\n%s", d.Text)
	}
}

// TestEachRowHoldsAnIfAroundItsFirstValue checks that, with no marks for
// each row's steps, an if holding the first step that types a row's value
// goes inside the row's steps whole, not cut in two by their start.
func TestEachRowHoldsAnIfAroundItsFirstValue(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, in("edit", "Account Name"), "Payroll USD"))
	r.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	err := r.Mark(Mark{Kind: MarkWrapIf, Step: 0, Last: 2, If: &workflows.If{When: "${{ row.bank_number != '' }}"}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	if len(w.Steps) != 1 || w.Steps[0].ForEach == nil || len(w.Steps[0].ForEach.Steps) != 1 || w.Steps[0].ForEach.Steps[0].If == nil {
		t.Errorf("want each row's steps holding the if:\n%s", d.Text)
	}
}

// TestAnIfOnARowsValueIsInsideEachRow checks that, with no marks for each
// row's steps, an if whose condition reads the row starts them, though
// its own steps type no row's value.
func TestAnIfOnARowsValueIsInsideEachRow(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, in("edit", "Account Name"), "Payroll USD"))
	if err := r.Mark(Mark{Kind: MarkWrapIf, Step: 0, Last: 0, If: &workflows.If{When: "${{ row.bank_number != '' }}"}}); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	if len(w.Steps) != 1 || w.Steps[0].ForEach == nil || len(w.Steps[0].ForEach.Steps) != 2 || w.Steps[0].ForEach.Steps[0].If == nil {
		t.Errorf("want each row's steps holding the if, then the set:\n%s", d.Text)
	}
}

// TestEachRowStartsAtAnyTextThatReadsTheRow checks that, with no marks for
// each row's steps, they start at the first step any of whose texts reads
// the row: a check after a click, a copy in the row's line, an if on the
// screen looking for the row's value, not only a field's value or a click.
func TestEachRowStartsAtAnyTextThatReadsTheRow(t *testing.T) {
	keyed := in("cell", "Reference")
	keyed.Row = []string{"021000018"}
	copied := one(protocol.CapturedCopy, keyed, "R-1")
	copied.RowCounts = []int{1}
	shown := &workflows.If{Shows: &workflows.Shown{Target: workflows.Target{Window: "Create Bank Account", Name: "${{ row.bank }}"}}}
	for name, record := range map[string]func(r *Recording){
		"a check after a click": func(r *Recording) {
			r.Add(one(protocol.CapturedClick, in("button", "Accounts"), ""))
			r.Add(one(protocol.CapturedCheck, in("text", "Bank"), "XB National"))
		},
		"a copy in the row's line": func(r *Recording) {
			r.Add(copied)
		},
		"an if looking for the row's value": func(r *Recording) {
			if err := r.Mark(Mark{Kind: MarkIfStart, If: shown}); err != nil {
				t.Fatal(err)
			}
			r.Add(one(protocol.CapturedClick, in("button", "Dismiss"), ""))
			if err := r.Mark(Mark{Kind: MarkIfEnd}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		r := New(columns, sealed, sample)
		r.Add(one(protocol.CapturedClick, in("button", "Home"), ""))
		record(r)
		r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
		d, err := r.Finish("Bank accounts", "windows")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		w, err := workflows.Parse([]byte(d.Text))
		if err != nil || len(w.Steps) != 2 || w.Steps[1].ForEach == nil || len(w.Steps[1].ForEach.Steps) != 2 {
			t.Errorf("%s: want Home, then each row's steps from the step that reads the row:\n%s", name, d.Text)
		}
	}
}

// TestACopyTakesAChangeAlone checks that a change made to a copy of a
// recording, a step deleted or a value changed, leaves the recording as it
// was, so a change can be tried before it is kept.
func TestACopyTakesAChangeAlone(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, in("edit", "Account Name"), "Payroll USD"))
	c := r.Copy()
	if err := c.Mark(Mark{Kind: MarkValue, Step: 1, Value: "Fixed name"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Mark(Mark{Kind: MarkDelete, Step: 0}); err != nil {
		t.Fatal(err)
	}
	steps := r.Steps()
	if len(steps) != 2 || steps[1].Set.Value != "${{ row.account_name }}" || len(c.Steps()) != 1 {
		t.Errorf("the recording %+v, its copy %+v", lines(steps), lines(c.Steps()))
	}
}

// TestARecordingInABrowserOpensItsPageFirst checks that a recording whose
// first action is in a browser's page starts with opening that browser on
// the page, before the steps for each row, the address an input whose
// default is the page, so a run on a computer nobody prepared opens it,
// and the same workflow can be pointed at another address.
func TestARecordingInABrowserOpensItsPageFirst(t *testing.T) {
	r := New(columns, sealed, sample)
	first := one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD")
	first.Page = "http://bank.example.com:8788/bank/"
	r.Add(first)
	r.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("the workflow does not parse: %v\n%s", err, d.Text)
	}
	if len(w.Steps) != 2 || w.Steps[0].Open == nil || w.Steps[1].ForEach == nil {
		t.Fatalf("top steps: want the page opened, then the steps for each row:\n%s", d.Text)
	}
	if o := w.Steps[0].Open; o.App != "msedge" || !slices.Equal(o.URLs, []string{"${{ inputs.start_page }}"}) {
		t.Errorf("the open step is %+v", o)
	}
	i := slices.IndexFunc(w.Inputs, func(in workflows.Input) bool { return in.Name == "start_page" })
	if i < 0 || w.Inputs[i].Type != workflows.TypeText || w.Inputs[i].Default == nil || *w.Inputs[i].Default != "http://bank.example.com:8788/bank/" {
		t.Errorf("the inputs are %+v, want start_page with the page as its default", w.Inputs)
	}
	later := New(columns, sealed, sample)
	later.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	later.Add(first)
	if steps := later.Steps(); slices.ContainsFunc(steps, func(s Step) bool { return s.Open != nil }) {
		t.Errorf("a page seen after the first action opened it: %v", lines(steps))
	}
	marked := New(columns, sealed, sample)
	if err := marked.Mark(Mark{Kind: MarkEachStart}); err != nil {
		t.Fatal(err)
	}
	marked.Add(first)
	if err := marked.Mark(Mark{Kind: MarkEachEnd}); err != nil {
		t.Fatal(err)
	}
	d, err = marked.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if w, err := workflows.Parse([]byte(d.Text)); err != nil || len(w.Steps) != 2 || w.Steps[0].Open == nil || w.Steps[1].ForEach == nil {
		t.Errorf("with the each-row mark first, the page is not opened before the rows' steps: %v\n%s", err, d.Text)
	}
}

// TestALauncherOpenOfABrowserOpensItsPage checks that when the person
// opened the browser from the launcher first, that step opens the page the
// first action was in.
func TestALauncherOpenOfABrowserOpensItsPage(t *testing.T) {
	r := New(columns, sealed, sample)
	launch := one(protocol.CapturedClick, protocol.Target{Window: "Taskbar", App: "explorer", Role: "button", Name: "Microsoft Edge"}, "")
	launch.Launcher = true
	r.Add(launch)
	first := one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD")
	first.Page = "http://bank.example.com:8788/bank/"
	r.Add(first)
	steps := r.Steps()
	if len(steps) != 2 || steps[0].Open == nil || steps[0].Open.App != "msedge" || !slices.Equal(steps[0].Open.URLs, []string{"${{ inputs.start_page }}"}) {
		t.Errorf("steps %v, want the launcher's open to open the page", lines(steps))
	}
}

// TestAnAddressTypedInTheBrowserBecomesItsPageOpened checks that the steps
// in the browser's own parts before its first page, as the address typed
// into its address bar and the Enter after it, give way to opening the
// browser on that page: the open plays on any computer, while typing
// into the bar depends on the browser's own names for it.
func TestAnAddressTypedInTheBrowserBecomesItsPageOpened(t *testing.T) {
	r := New(columns, sealed, sample)
	launch := one(protocol.CapturedClick, protocol.Target{Window: "Taskbar", App: "explorer", Role: "button", Name: "Microsoft Edge - 1 running window pinned"}, "")
	launch.Launcher = true
	r.Add(launch)
	bar := protocol.Target{Window: "New tab", App: "msedge", Role: "textbox", Name: "Address and search bar"}
	r.Add(one(protocol.CapturedSet, bar, "192.168.64.1:8788/bank/"))
	r.Add(protocol.Captured{Kind: protocol.CapturedPress, Target: bar, Matches: 1, Value: "enter"})
	first := one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD")
	first.Page = "http://192.168.64.1:8788/bank/"
	r.Add(first)
	steps := r.Steps()
	if len(steps) != 2 || steps[0].Open == nil || steps[0].Open.App != "msedge" || !slices.Equal(steps[0].Open.URLs, []string{"${{ inputs.start_page }}"}) {
		t.Errorf("steps %v, want the browser opened on the page, then the first action", lines(steps))
	}
}

// TestMarksShowWhereTheyAreAndCanBeRemoved checks that the each-row and if
// marks are listed with the number of steps before each and in words, so
// the panel can show them between the steps, and that removing one takes
// its block's other mark with it, the steps kept.
func TestMarksShowWhereTheyAreAndCanBeRemoved(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	if err := r.Mark(Mark{Kind: MarkEachStart}); err != nil {
		t.Fatal(err)
	}
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	if err := r.Mark(Mark{Kind: MarkEachEnd}); err != nil {
		t.Fatal(err)
	}
	got := r.Marks()
	if len(got) != 2 || got[0].Kind != MarkEachStart || got[0].At != 1 || got[1].Kind != MarkEachEnd || got[1].At != 2 ||
		got[0].Text != "Each row's steps start here." {
		t.Fatalf("marks %+v, want each row's start after step 1 and its end after step 2", got)
	}
	if err := r.Mark(Mark{Kind: MarkRemove, Step: 1}); err != nil {
		t.Fatal(err)
	}
	if got := r.Marks(); len(got) != 0 || len(r.Steps()) != 2 {
		t.Errorf("after removing the end, marks %+v and %d steps, want none and both steps", got, len(r.Steps()))
	}
	if err := r.Mark(Mark{Kind: MarkRemove, Step: 5}); err == nil {
		t.Error("removing a mark that is not there was taken")
	}
}

// TestTheDraftsOwnLoopCanBeRemovedAndPutBack checks that each row's steps
// the draft marks by itself, from the first step that uses a row's value,
// are listed among the marks, as the draft's own; that removing them, or
// a person's own each-row marks, leaves no loop, the steps played once
// with the row's values as the run's inputs and a note saying so (BUG-013);
// and that turning each row on again puts the draft's loop back.
func TestTheDraftsOwnLoopCanBeRemovedAndPutBack(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Number"), "4410003"))
	got := r.Marks()
	if len(got) != 2 || got[0].Kind != MarkEachStart || !got[0].Auto || got[0].At != 1 || got[1].Kind != MarkEachEnd || got[1].At != 3 {
		t.Fatalf("marks %+v, want the draft's own each-row start after step 1 and end after step 3", got)
	}
	if err := r.Mark(Mark{Kind: MarkRemove, Step: 0}); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("the draft with no loop: %v\n%s", err, d.Text)
	}
	if usesRows(w.Steps) || len(r.Marks()) != 0 || !strings.Contains(d.Text, "${{ inputs.account_name }}") ||
		!slices.ContainsFunc(w.Inputs, func(in workflows.Input) bool { return in.Name == "account_number" && in.Type == workflows.TypeSealed }) ||
		!slices.ContainsFunc(d.Notes, func(n Note) bool { return n.Kind == NoteEachOff }) {
		t.Errorf("after removing the draft's loop, marks %+v, notes %+v:\n%s", r.Marks(), d.Notes, d.Text)
	}
	if err := r.Mark(Mark{Kind: MarkEachRows, Value: "on"}); err != nil {
		t.Fatal(err)
	}
	if d, err := r.Finish("Bank accounts", "windows"); err != nil || !strings.Contains(d.Text, "for_each") || len(r.Marks()) != 2 {
		t.Errorf("each row turned on again: %v, marks %+v:\n%s", err, r.Marks(), d.Text)
	}

	mine := New(columns, sealed, sample)
	mine.Mark(Mark{Kind: MarkEachStart})
	mine.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	mine.Mark(Mark{Kind: MarkEachEnd})
	if err := mine.Mark(Mark{Kind: MarkRemove, Step: 0}); err != nil {
		t.Fatal(err)
	}
	if d, err := mine.Finish("Bank accounts", "windows"); err != nil || strings.Contains(d.Text, "for_each") {
		t.Errorf("a person's loop removed came back as the draft's own: %v\n%s", err, d.Text)
	}
}

// TestALoneEndIsRefusedWhenClicked checks that an end with no start open,
// an each-row start inside another, and an end of each row while an if in
// it is open are refused as they are clicked, not at Stop; and that a
// start left open at Stop runs to the end of the steps instead of losing
// the draft.
func TestALoneEndIsRefusedWhenClicked(t *testing.T) {
	r := New(columns, sealed, sample)
	for _, kind := range []string{MarkIfEnd, MarkEachEnd} {
		if err := r.Mark(Mark{Kind: kind}); err == nil {
			t.Errorf("a lone %s was taken", kind)
		}
	}
	if err := r.Mark(Mark{Kind: MarkEachStart}); err != nil {
		t.Fatal(err)
	}
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	if err := r.Mark(Mark{Kind: MarkEachStart}); err == nil {
		t.Error("each row's start inside another was taken")
	}
	shows := &workflows.If{Shows: &workflows.Shown{Target: workflows.Target{Window: "Manage Bank Accounts", Name: "${{ row.account_name }}"}, Gone: true}}
	if err := r.Mark(Mark{Kind: MarkIfStart, If: shows}); err != nil {
		t.Fatal(err)
	}
	if err := r.Mark(Mark{Kind: MarkEachEnd}); err == nil {
		t.Error("each row's end with an if in it open was taken")
	}
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatalf("a start left open at Stop lost the draft: %v", err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatal(err)
	}
	if each := w.Steps[0].ForEach; len(w.Steps) != 1 || each == nil || len(each.Steps) != 2 || each.Steps[1].If == nil || len(each.Steps[1].If.Then) != 1 {
		t.Errorf("the open each row and if do not run to the end:\n%s", d.Text)
	}
}

// TestACopyThenAPasteBecomesAFindAndItsValue checks that a copy becomes a
// find that keeps the value under a name, and a later field set to that
// value is set from it, so a run moves each row's own value, never the
// clipboard's; a copy of a text that names itself is a problem to fix.
func TestACopyThenAPasteBecomesAFindAndItsValue(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedCopy, protocol.Target{Window: "Requests", App: "msedge", Role: "textbox", Name: "Reference"}, "REQ-1234"))
	r.Add(one(protocol.CapturedSet, protocol.Target{Window: "Bank Account", App: "java", Role: "textbox", Name: "Reference"}, "REQ-1234"))
	steps := r.Steps()
	if len(steps) != 2 || steps[0].Find == nil || steps[0].Find.Capture != "reference" || steps[1].Set == nil || steps[1].Set.Value != "${{ captured.reference }}" {
		t.Fatalf("steps %v, want a find keeping the reference, then a set of it", lines(steps))
	}
	d, err := r.Finish("Copy a reference", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflows.Parse([]byte(d.Text)); err != nil {
		t.Errorf("the workflow does not parse: %v\n%s", err, d.Text)
	}
	text := New(columns, sealed, sample)
	text.Add(one(protocol.CapturedCopy, protocol.Target{Window: "Requests", App: "msedge", Role: "text", Name: "REQ-1234"}, "REQ-1234"))
	d, err = text.Finish("Copy a text", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Problems) != 1 || !strings.Contains(d.Problems[0].Text, "label") {
		t.Errorf("problems %+v, want one saying the copied text names itself", d.Problems)
	}
}

// TestAnIfLeftOpenAtStopEndsWithEachRowsSteps checks that an if whose
// end was never marked runs to the end of the steps inside each row's,
// which start at it, so the draft is still made.
func TestAnIfLeftOpenAtStopEndsWithEachRowsSteps(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Home"), ""))
	if err := r.Mark(Mark{Kind: MarkIfStart, If: &workflows.If{When: "row.bank_number != ''"}}); err != nil {
		t.Fatal(err)
	}
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil || len(w.Steps) != 2 || w.Steps[1].ForEach == nil || len(w.Steps[1].ForEach.Steps) != 1 ||
		w.Steps[1].ForEach.Steps[0].If == nil || len(w.Steps[1].ForEach.Steps[0].If.Then) != 1 {
		t.Errorf("want Home, then each row's steps holding the if and its set: %v\n%s", err, d.Text)
	}
}

// TestEachStepsIDSaysWhatItDoes checks that a copy's step, each row's
// steps and an if take ids from what they do, as every other step does,
// never one word shared by all of them; and that each draft gives a
// block the same id.
func TestEachStepsIDSaysWhatItDoes(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedCopy, in("text", "Reference"), "REQ-1234"))
	if err := r.Mark(Mark{Kind: MarkIfStart, If: &workflows.If{When: "row.bank_number != ''"}}); err != nil {
		t.Fatal(err)
	}
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	if err := r.Mark(Mark{Kind: MarkIfEnd}); err != nil {
		t.Fatal(err)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Steps) != 2 || w.Steps[0].ID != "keep-reference" || w.Steps[1].ID != "each-row" ||
		w.Steps[1].ForEach.Steps[0].ID != "only-when" {
		t.Errorf("ids:\n%s", d.Text)
	}
	if again, err := r.Finish("Bank accounts", "windows"); err != nil || again.Text != d.Text {
		t.Errorf("a second draft names its steps otherwise: %v\n%s", err, again.Text)
	}
}

// TestDeletingACopyPutsItsPastesBack checks that deleting a copy's step
// puts each field set from it back to the value it was given, so the
// draft is still made.
func TestDeletingACopyPutsItsPastesBack(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedCopy, protocol.Target{Window: "Requests", App: "msedge", Role: "textbox", Name: "Reference"}, "REQ-1234"))
	r.Add(one(protocol.CapturedSet, protocol.Target{Window: "Bank Account", App: "java", Role: "textbox", Name: "Reference"}, "REQ-1234"))
	if err := r.Mark(Mark{Kind: MarkDelete, Step: 0}); err != nil {
		t.Fatal(err)
	}
	if steps := r.Steps(); len(steps) != 1 || steps[0].Set == nil || steps[0].Set.Value != "REQ-1234" {
		t.Fatalf("steps %v", lines(steps))
	}
	if _, err := r.Finish("Copy a reference", "windows"); err != nil {
		t.Errorf("no draft: %v", err)
	}
}

// TestAResetDropsEveryStepAndMarkSoFar checks that a reset leaves the
// recording as it began, its columns and sample kept: no step, mark,
// note, input or copy, and the next action is its first step.
func TestAResetDropsEveryStepAndMarkSoFar(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Mark(Mark{Kind: MarkEachStart})
	r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
	r.Mark(Mark{Kind: MarkNote, Value: "Here the person checks the name."})
	if err := r.Mark(Mark{Kind: MarkReset}); err != nil {
		t.Fatal(err)
	}
	if len(r.Steps()) != 0 || len(r.Marks()) != 0 {
		t.Fatalf("after a reset: %d steps, %d marks", len(r.Steps()), len(r.Marks()))
	}
	r.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	steps := r.Steps()
	if len(steps) != 1 || steps[0].Guide != "" || steps[0].ID != "click-save" {
		t.Errorf("the first step after a reset: %+v", steps)
	}
	if r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD")); r.Steps()[1].Set.Value != "${{ row.account_name }}" {
		t.Errorf("the sample is not kept: %+v", r.Steps()[1].Set)
	}
}

// TestAMarkMadeOnTheComputerBecomesACheckAWaitOrAnIf checks the marks a
// person makes on an element while recording: "check this shows" becomes
// an after check of the step before it, with the value the element held,
// or of what it shows when it holds none; "wait for this" a wait_for
// step; and "only when this shows" the start of an if on the screen, the
// steps recorded until its end going inside.
func TestAMarkMadeOnTheComputerBecomesACheckAWaitOrAnIf(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	r.Add(one(protocol.CapturedCheck, in("text", "Record saved."), ""))
	r.Add(one(protocol.CapturedCheck, in("textbox", "Status"), "Active"))
	r.Add(one(protocol.CapturedWait, in("button", "Create"), ""))
	r.Add(one(protocol.CapturedOnlyWhen, in("text", "No results found"), ""))
	r.Add(one(protocol.CapturedClick, in("button", "Create"), ""))
	if err := r.Mark(Mark{Kind: MarkIfEnd}); err != nil {
		t.Fatal(err)
	}
	want := []string{`Click "Save".`, `Wait for "Create".`, `Click "Create".`}
	if got := lines(r.Steps()); !slices.Equal(got, want) {
		t.Fatalf("steps:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	steps := w.Steps[len(w.Steps)-3:]
	save, wait, when := steps[0], steps[1], steps[2]
	if len(save.After) != 2 || save.After[0].Role != "text" || save.After[0].Name != "Record saved." || save.After[0].Value != nil ||
		save.After[1].Name != "Status" || save.After[1].Value == nil || *save.After[1].Value != "Active" {
		t.Errorf("the save's after checks: %+v\n%s", save.After, d.Text)
	}
	if wait.WaitFor == nil || wait.WaitFor.Name != "Create" || wait.WaitFor.Role != "button" || wait.ID != "wait-create" {
		t.Errorf("the wait: %+v", wait)
	}
	if when.If == nil || when.If.Shows == nil || when.If.Shows.Name != "No results found" || len(when.If.Then) != 1 {
		t.Errorf("the if: %+v\n%s", when, d.Text)
	}
}

// TestACheckAfterAStepThatCannotCarryItWaitsForTheElement checks that a
// check made after a step that acts on nothing a check could follow (a
// field typed into, a copy, a wait, an open) becomes a wait for the
// element, as a check with no step before it does; and that a wait made
// in a window the click before opened waits on its own, with no retry,
// which only a step that acts takes. Each draft is made.
func TestACheckAfterAStepThatCannotCarryItWaitsForTheElement(t *testing.T) {
	for _, first := range []protocol.Captured{
		one(protocol.CapturedSet, in("textbox", "Amount"), "100"),
		one(protocol.CapturedCopy, in("text", "Reference"), "R1"),
		one(protocol.CapturedWait, in("text", "Loaded"), ""),
		{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Taskbar", App: "explorer", Role: "button", Name: "Microsoft Edge"},
			Matches: 1, Launcher: true},
	} {
		r := New(columns, sealed, sample)
		r.Add(first)
		r.Add(one(protocol.CapturedCheck, in("text", "Total"), "100"))
		steps := r.Steps()
		if last := steps[len(steps)-1]; len(steps) != 2 || last.WaitFor == nil || last.WaitFor.Name != "Total" || len(steps[0].After) != 0 {
			t.Errorf("a check after a %s: steps %v", first.Kind, lines(steps))
		}
		if _, err := r.Finish("Bank accounts", "windows"); err != nil {
			t.Errorf("a check after a %s: %v", first.Kind, err)
		}
	}
	popup := protocol.Container{Role: "dialog", Name: "Search and Select: Country"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Search: Country"), ""))
	r.Add(one(protocol.CapturedWait, in("textbox", "Search", popup), ""))
	if wait := r.Steps()[1]; wait.WaitFor == nil || wait.Retry != nil {
		t.Errorf("the wait in the popup: %+v", wait)
	}
	if _, err := r.Finish("Bank accounts", "windows"); err != nil {
		t.Errorf("a wait in a popup: %v", err)
	}
}

// TestACheckWithNoStepBeforeItWaitsForTheElement checks that "check this
// shows" made before any step, with no step to check after, becomes a
// wait for the element.
func TestACheckWithNoStepBeforeItWaitsForTheElement(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedCheck, in("heading", "Manage Bank Accounts"), ""))
	if got, want := lines(r.Steps()), []string{`Wait for "Manage Bank Accounts".`}; !slices.Equal(got, want) {
		t.Errorf("steps %q, want %q", got, want)
	}
}

// TestAnIfOnTheScreenIsPutInPlainWords checks that an if on an element
// named by a row's value reads as a person would say it, and that one on
// a fixed name keeps the name.
func TestAnIfOnTheScreenIsPutInPlainWords(t *testing.T) {
	for _, c := range []struct {
		cond workflows.If
		want string
	}{
		{workflows.If{Shows: &workflows.Shown{Target: workflows.Target{Name: "${{ row.account_name }}"}, Gone: true}}, `Only when the row's account_name does not show.`},
		{workflows.If{Shows: &workflows.Shown{Target: workflows.Target{Name: "No results found"}}}, `Only when "No results found" shows.`},
		{workflows.If{When: "${{ row.amount > 10000 }}"}, `Only when the row's amount > 10000.`},
	} {
		if got := ifWords(c.cond); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// TestAStepThatLooksWrongIsAProblem checks that the draft names as a
// problem a step that puts nothing in a field, as a value picked from a
// calendar the recording did not see, saying what to do.
func TestAStepThatLooksWrongIsAProblem(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), ""))
	r.Add(one(protocol.CapturedClick, in("button", "Save and Next"), ""))
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range d.Problems {
		got = append(got, p.Step+": "+p.Text)
	}
	if len(got) != 1 || !strings.Contains(got[0], "set-start-date: it puts nothing") {
		t.Errorf("problems %q", got)
	}
}

// TestAFieldReadEmptyRightAfterItsValueKeepsIt checks that a field whose
// set with a value is followed at once by one leaving it empty, as a late
// read of a field something covered gives, keeps its value, and that the
// draft names the step so a person checks it.
func TestAFieldReadEmptyRightAfterItsValueKeepsIt(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), "11/19/26"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), ""))
	if steps := r.Steps(); len(steps) != 1 || steps[0].Set.Value != "11/19/26" {
		t.Fatalf("steps %v, want the date kept", lines(steps))
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Problems) != 1 || !strings.Contains(d.Problems[0].Text, "read empty right after") {
		t.Errorf("problems %+v", d.Problems)
	}
}

// TestASwitchFromTheTaskbarAfterAClickMakesAWorkflow checks that a click
// on a running app's taskbar button right after a click that may have
// opened a window is an open with no retry, which the format gives only
// to a step that acts on an element, so the draft is still a workflow.
func TestASwitchFromTheTaskbarAfterAClickMakesAWorkflow(t *testing.T) {
	r := New(columns, sealed, sample)
	date := one(protocol.CapturedSet, in("textbox", "Start Date"), "11/19/26")
	date.Page = "http://192.168.64.1:8788/bank/create"
	r.Add(date)
	r.Add(one(protocol.CapturedClick, in("button", "Save and Next"), ""))
	r.Add(protocol.Captured{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Taskbar", App: "explorer", Role: "button",
		Name: "Bank Account Controls - 1 running window"}, Matches: 1, Launcher: true})
	if _, err := r.Finish("Bank accounts", "windows"); err != nil {
		t.Errorf("the draft: %v\n%v", err, lines(r.Steps()))
	}
}

// TestAFieldsLastValueIsTheOneASubmitChecks checks the edges of what a
// submit checks and how a field read empty is named: a field a suggestion
// filled is not checked by an earlier value either; a field read empty,
// then given a value, is no problem; and a taskbar click while a launch
// from Start is still open is an open of its own.
func TestAFieldsLastValueIsTheOneASubmitChecks(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("combobox", "City"), "Boulder"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Name"), "Ada"))
	r.Add(one(protocol.CapturedSet, in("combobox", "City"), "Den"))
	r.Add(one(protocol.CapturedClick, in("option", "Denver"), ""))
	save := one(protocol.CapturedClick, in("button", "Save"), "")
	save.Submits = true
	r.Add(save)
	steps := r.Steps()
	if got := steps[len(steps)-1].Expect; len(got) != 1 || got[0].Name != "Name" {
		t.Errorf("the save expects %+v, want Name alone", got)
	}

	empty := New(columns, sealed, sample)
	empty.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), "abc"))
	empty.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), ""))
	empty.Add(one(protocol.CapturedSet, in("textbox", "Start Date"), "11/19/26"))
	if d, err := empty.Finish("Bank accounts", "windows"); err != nil || len(d.Problems) != 0 {
		t.Errorf("a field given a value after it read empty: %v %+v", err, d.Problems)
	}

	launches := New(columns, sealed, sample)
	launches.Add(protocol.Captured{Kind: protocol.CapturedSet, Target: protocol.Target{Window: "Search", App: "SearchHost", Role: "textbox", Name: "Search box"},
		Matches: 1, Value: "notepad", Launcher: true})
	launches.Add(protocol.Captured{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Taskbar", App: "explorer", Role: "button", Name: "Microsoft Edge"},
		Matches: 1, Launcher: true})
	if steps := launches.Steps(); len(steps) != 2 || steps[0].Open.App != "notepad" || steps[1].Open.App != "Microsoft Edge" {
		t.Errorf("steps %v, want notepad opened, then Edge", lines(steps))
	}
}

// TestANavigationInTheBrowsersBarOpensItsAddress checks that a page the
// person reached through the browser's own bar is an open of the browser
// at that address, the text typed into the bar and its Enter no steps; as
// the first action, the recording's start page; and that a new tab or a
// switch of tabs is no step, as the next steps find their page themselves.
func TestANavigationInTheBrowsersBarOpensItsAddress(t *testing.T) {
	bar := protocol.Target{Window: "New tab", App: "msedge", Role: "textbox", Name: "Address and search bar"}
	edge := protocol.Target{Window: "New tab", App: "msedge"}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, bar, "demoqa.com"))
	r.Add(one(protocol.CapturedPress, bar, "enter"))
	r.Add(protocol.Captured{Kind: protocol.CapturedNavigate, Target: edge, Value: "https://demoqa.com/"})
	page := in("button", "Practice Form")
	r.Add(protocol.Captured{Kind: protocol.CapturedClick, Target: page, Matches: 1, Page: "https://demoqa.com/"})
	r.Add(protocol.Captured{Kind: protocol.CapturedNewTab, Target: edge})
	r.Add(one(protocol.CapturedSet, bar, "chatgpt.com"))
	r.Add(one(protocol.CapturedPress, bar, "enter"))
	r.Add(protocol.Captured{Kind: protocol.CapturedNavigate, Target: edge, Value: "https://chatgpt.com/"})
	r.Add(protocol.Captured{Kind: protocol.CapturedSwitchTab, Target: protocol.Target{Window: "demosite", App: "msedge"}, Value: "https://demoqa.com/"})
	steps := r.Steps()
	if len(steps) != 3 || steps[0].Open == nil || !slices.Equal(steps[0].Open.URLs, []string{"${{ inputs.start_page }}"}) ||
		steps[1].Click == nil || steps[2].Open == nil || steps[2].Open.App != "msedge" || !slices.Equal(steps[2].Open.URLs, []string{"https://chatgpt.com/"}) {
		t.Fatalf("steps %v, want the start page opened, the click, then chatgpt.com opened", lines(steps))
	}
	d, err := r.Finish("Two sites", "windows")
	if err != nil || !strings.Contains(d.Text, "default: https://demoqa.com/") {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
}

// TestAPickFromSuggestionsIsChosenAndCheckedAsShown checks that an option
// picked from a box's suggestions is a choice of that value in the box,
// the text typed to find it no step; that a submit after it checks the box
// is there and not a value, as a box may show the pick otherwise or clear
// once it is made; and that a box with no name is named by its role, or
// its id, never by "".
func TestAPickFromSuggestionsIsChosenAndCheckedAsShown(t *testing.T) {
	box := in("combobox", "")
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedChoose, box, "Computer Science"))
	submit := one(protocol.CapturedClick, in("button", "Submit"), "")
	submit.Submits = true
	r.Add(submit)
	steps := r.Steps()
	if len(steps) != 2 || steps[0].Set == nil || steps[0].Set.Value != "Computer Science" {
		t.Fatalf("steps %v, want the choice then the submit", lines(steps))
	}
	if got := steps[1].Expect; len(got) != 1 || got[0].Role != "combobox" || got[0].Value != nil {
		t.Errorf("the submit expects %+v, want the box there with no value", got)
	}
	if got := steps[0].Action; strings.Contains(got, `""`) || got != `Choose "Computer Science" in the combobox.` {
		t.Errorf("the choice says %q", got)
	}
	box.ID = "subjectsInput"
	named := New(columns, sealed, sample)
	named.Add(one(protocol.CapturedChoose, box, "Computer Science"))
	if got := named.Steps()[0].Action; got != `Choose "Computer Science" in the combobox "subjectsInput".` {
		t.Errorf("the choice in a box with an id says %q", got)
	}
}

// TestADraftNamesStepsThatCannotPlayAlike checks that the draft lists as
// problems a step whose element has no name or id, a click on one day of
// a calendar, and a step on an advertisement, whose content changes from
// one visit to the next.
func TestADraftNamesStepsThatCannotPlayAlike(t *testing.T) {
	calendar := protocol.Container{Role: "dialog", Name: "Choose Date"}
	ad := protocol.Container{Role: "document", Name: "Advertisement"}
	sponsored := in("image", "Diversify Smart")
	sponsored.In = []protocol.Container{{Role: "region", Name: "Sponsored"}}
	for name, c := range map[string]struct {
		action protocol.Captured
		says   string
	}{
		"no name":       {one(protocol.CapturedClick, in("button", ""), ""), "no name"},
		"a day":         {one(protocol.CapturedClick, in("gridcell", "Choose Monday, November 23rd, 2026", calendar), ""), "calendar"},
		"an ad frame":   {one(protocol.CapturedClick, in("link", "Learn more", ad), ""), "advertisement"},
		"a sponsored":   {one(protocol.CapturedClick, sponsored, ""), "advertisement"},
		"an ad host id": {one(protocol.CapturedClick, protocol.Target{Window: "News", App: "msedge", Role: "link", Name: "Shop", ID: "google_ads_iframe_doubleclick"}, ""), "advertisement"},
	} {
		r := New(columns, sealed, sample)
		r.Add(c.action)
		d, err := r.Finish("Draft", "windows")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(d.Problems) != 1 || !strings.Contains(d.Problems[0].Text, c.says) {
			t.Errorf("%s: problems %+v, want one about %s", name, d.Problems, c.says)
		}
	}
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	if d, err := r.Finish("Draft", "windows"); err != nil || len(d.Problems) != 0 {
		t.Errorf("a plain click: %v %+v", err, d.Problems)
	}
}

// TestOneNavigationToldTwiceIsOneOpen checks that a navigation the driver
// tells from the bar's text and the extension tells again from the page's
// address, to the same host in the same browser, is one open, of the
// page's full address: as the start page, and later in the recording.
func TestOneNavigationToldTwiceIsOneOpen(t *testing.T) {
	edge := protocol.Target{Window: "New tab", App: "msedge"}
	told := func(r *Recording, bar, page string) {
		r.Add(protocol.Captured{Kind: protocol.CapturedNavigate, Target: edge, Value: bar})
		r.Add(protocol.Captured{Kind: protocol.CapturedNavigate, Target: protocol.Target{Window: "ChatGPT", App: "msedge"}, Value: page})
	}
	first := New(columns, sealed, sample)
	told(first, "chatgpt.com", "https://chatgpt.com/")
	if steps := first.Steps(); len(steps) != 1 || steps[0].Open == nil {
		t.Fatalf("steps %v, want one open", lines(steps))
	}
	if d, err := first.Finish("Chat", "windows"); err != nil || !strings.Contains(d.Text, "default: https://chatgpt.com/") {
		t.Errorf("the start page: %v\n%s", err, d.Text)
	}
	later := New(columns, sealed, sample)
	later.Add(one(protocol.CapturedClick, in("button", "New Tab"), ""))
	told(later, "chatgpt.com", "https://chatgpt.com/")
	later.Add(one(protocol.CapturedClick, in("button", "New chat"), ""))
	told(later, "demoqa.com", "https://demoqa.com/")
	steps := later.Steps()
	if len(steps) != 4 || !slices.Equal(steps[1].Open.URLs, []string{"https://chatgpt.com/"}) || !slices.Equal(steps[3].Open.URLs, []string{"https://demoqa.com/"}) {
		t.Errorf("steps %v, want the click, then one open of each site, a click between", lines(steps))
	}
}

// TestAnAddressCorrectedAtOnceIsOneOpen checks that a navigation right
// after an open of the same browser, nothing between, as a mistyped
// address corrected, takes that open's place: later in the recording, and
// as the start page. An open of another app before it is kept.
func TestAnAddressCorrectedAtOnceIsOneOpen(t *testing.T) {
	navigate := func(r *Recording, app, address string) {
		r.Add(protocol.Captured{Kind: protocol.CapturedNavigate, Target: protocol.Target{Window: "New tab", App: app}, Value: address})
	}
	later := New(columns, sealed, sample)
	later.Add(one(protocol.CapturedClick, in("button", "New Tab"), ""))
	navigate(later, "msedge", "bnak.example.com")
	navigate(later, "msedge", "bank.example.com")
	navigate(later, "msedge", "https://bank.example.com/")
	if steps := later.Steps(); len(steps) != 2 || steps[1].Open == nil || !slices.Equal(steps[1].Open.URLs, []string{"https://bank.example.com/"}) {
		t.Errorf("steps %v, want the click, then one open of the address corrected", lines(steps))
	}
	first := New(columns, sealed, sample)
	navigate(first, "msedge", "bnak.example.com")
	navigate(first, "msedge", "https://bank.example.com/")
	d, err := first.Finish("Bank", "windows")
	if err != nil || len(first.Steps()) != 1 || !strings.Contains(d.Text, "default: https://bank.example.com/") || strings.Contains(d.Text, "bnak") {
		t.Errorf("the start page: %v %v\n%s", err, lines(first.Steps()), d.Text)
	}
	two := New(columns, sealed, sample)
	two.Add(one(protocol.CapturedClick, in("button", "New Tab"), ""))
	navigate(two, "msedge", "https://bank.example.com/")
	navigate(two, "chrome", "https://demoqa.com/")
	if steps := two.Steps(); len(steps) != 3 {
		t.Errorf("steps %v, want an open in each browser", lines(steps))
	}
}

// TestAValueYAMLWouldReadOtherwiseIsKeptAsTyped checks that a value typed
// that YAML reads as another (.inf, .NaN, null) still makes a draft, and
// keeps it as typed.
func TestAValueYAMLWouldReadOtherwiseIsKeptAsTyped(t *testing.T) {
	for _, v := range []string{".inf", ".NaN", "null", "~"} {
		r := New(columns, sealed, sample)
		r.Add(one(protocol.CapturedSet, in("textbox", "Note"), v))
		d, err := r.Finish("Note", "windows")
		if err != nil {
			t.Errorf("%s: %v", v, err)
			continue
		}
		w, err := workflows.Parse([]byte(d.Text))
		if err != nil || w.Steps[0].Set.Value != v {
			t.Errorf("%s: read back %v\n%s", v, err, d.Text)
		}
	}
}

// TestARowsFilesHeaderBecomesColumnNames checks that a rows file's header
// cells, as a person writes them, become the columns' names when the
// recording starts (workflows.ColumnName), its sealed columns and its
// sample named alike, so a value is bound and the draft is made; that the
// sample leaves a sealed column out; and that a header the names refuse,
// or a sealed column it has not, is refused, naming it.
func TestARowsFilesHeaderBecomesColumnNames(t *testing.T) {
	header := []string{"Name", "E-mail Address", "Mobile  Number", " Account--No. "}
	r, err := Start(header, []string{"Mobile  Number"},
		map[string]string{"Name": "Ravi", "E-mail Address": "ravi@example.com", "Mobile  Number": "9876543210"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"name", "e_mail_address", "mobile_number", "account_no"}
	if got := r.Columns(); !slices.Equal(got, want) {
		t.Errorf("columns %q, want %q", got, want)
	}
	if got := r.Sealed(); !slices.Equal(got, []string{"mobile_number"}) {
		t.Errorf("sealed %q", got)
	}
	sample := r.Sample()
	if _, ok := sample["mobile_number"]; ok || sample["name"] != "Ravi" || sample["e_mail_address"] != "ravi@example.com" || len(sample) != 3 {
		t.Errorf("sample %q", sample)
	}
	r.Add(one(protocol.CapturedSet, in("textbox", "Full Name"), "Ravi"))
	r.Add(one(protocol.CapturedSet, in("textbox", "Mobile"), "9876543210"))
	d, err := r.Finish("Contacts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Text, "${{ row.name }}") || !strings.Contains(d.Text, "${{ row.mobile_number }}") ||
		!strings.Contains(d.Text, "- mobile_number") || strings.Contains(d.Text, "9876543210") {
		t.Errorf("the draft:\n%s", d.Text)
	}
	if _, err := Start([]string{"Name", "name "}, nil, nil); err == nil || !strings.Contains(err.Error(), `"Name" and "name "`) {
		t.Errorf("two cells alike: %v", err)
	}
	if _, err := Start([]string{"Name"}, []string{"Email"}, nil); err == nil || !strings.Contains(err.Error(), `"Email"`) {
		t.Errorf("a sealed column not in the header: %v", err)
	}
}

// TestAClickOnARowsValueIsNamedByItsColumn checks that a click on an
// element whose whole name is one of the sample row's plain cells, as a
// radio "Male" for a gender, names it by that column, so each row clicks
// its own, its words saying so; and that a cell sealed, one of a single
// character, an empty one, or one two columns share binds nothing.
func TestAClickOnARowsValueIsNamedByItsColumn(t *testing.T) {
	r, err := Start([]string{"Name", "Gender", "PIN", "Grade", "Initial", "Note", "Remark"}, []string{"PIN"},
		map[string]string{"Name": "Ravi", "Gender": " Male ", "PIN": "4410", "Grade": "A", "Initial": "R", "Note": "Done", "Remark": "Done"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Male", "4410", "A", "Done", ""} {
		r.Add(one(protocol.CapturedClick, in("radio", name), ""))
	}
	steps := r.Steps()
	if got := steps[0]; got.Click.Name != "${{ row.gender }}" || got.Action != "Click the row's gender." {
		t.Errorf("the click on Male: %q, %q", got.Click.Name, got.Action)
	}
	for _, s := range steps[1:] {
		if strings.Contains(s.Click.Name, "${{") {
			t.Errorf("a click bound to a column it should not be: %q", s.Click.Name)
		}
	}
	d, err := r.Finish("Practice form", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil || w.Steps[0].ForEach == nil || w.Steps[0].ForEach.Steps[0].Click.Name != "${{ row.gender }}" {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
}

// TestAStepKeepsTheOtherWaysToFindItsElement checks that a step's target
// keeps its element's label, placeholder, own words and nearest
// neighbours as they were captured, so a run can find it when its name
// or id has changed; and that a way holding one of the sample row's
// values, or what looks like a secret, is left out, as it would find the
// sample's element in every row, or put a secret in the file.
func TestAStepKeepsTheOtherWaysToFindItsElement(t *testing.T) {
	r := New(columns, sealed, sample)
	field := in("textbox", "")
	field.ID, field.Label, field.Placeholder, field.Text = "dateOfBirthInput", "Date of Birth", "dd MMM yyyy", "Pick a date"
	field.Near = []string{"Mobile", "XB National branch", "Subjects"}
	r.Add(one(protocol.CapturedSet, field, "23 Nov 2026"))
	link := in("link", "Open")
	link.Text, link.Label = "Open Payroll USD", "sk-live-4f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c"
	r.Add(one(protocol.CapturedClick, link, ""))
	steps := r.Steps()
	if got := steps[0].Set.Target; got.Label != "Date of Birth" || got.Placeholder != "dd MMM yyyy" || got.Text != "Pick a date" ||
		!slices.Equal(got.Near, []string{"Mobile", "Subjects"}) {
		t.Errorf("the field's target %+v", got)
	}
	if got := steps[1].Click.Target; got.Text != "" || got.Label != "" {
		t.Errorf("the link's target keeps a row's value or a secret: %+v", got)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil || !strings.Contains(d.Text, "label: Date of Birth") || !strings.Contains(d.Text, "near:") {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
}

// TestARecordingKeepsTheEvidenceBehindEachStep checks that a recording
// keeps, for each step, the actions it came from with what the screen
// showed around them, an action merged into a step kept with it; that a
// sealed sample value shows there as its column's reference and what
// looks like a secret as hidden; and that none of it reaches the file.
func TestARecordingKeepsTheEvidenceBehindEachStep(t *testing.T) {
	r := New(columns, sealed, sample)
	seen := func(c protocol.Captured, around string, changes ...string) protocol.Captured {
		c.Evidence = &protocol.Evidence{Around: around, Changes: changes}
		return c
	}
	r.Add(seen(one(protocol.CapturedSet, in("textbox", "Account Name"), "Pay"), `form "Create"`, `~ textbox "Account Name": "" → "Pay"`))
	r.Add(seen(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"), `form "Create"`, `~ textbox "Account Name": "Pay" → "Payroll USD"`))
	r.Add(seen(one(protocol.CapturedSet, in("textbox", "Account Number"), "4410003"),
		`textbox "Account Number" = "4410003" token sk-live-4f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c`, `~ textbox "Account Number": "" → "4410003"`))
	r.Add(one(protocol.CapturedNewTab, protocol.Target{App: "msedge"}, ""))
	ev := r.Evidence()
	if len(ev) != 2 || ev[0].Step != "set-account-name" || len(ev[0].Actions) != 2 || len(ev[1].Actions) != 1 {
		t.Fatalf("evidence %+v", ev)
	}
	if got := ev[0].Actions[1].Evidence.Changes[0]; got != `~ textbox "Account Name": "Pay" → "Payroll USD"` {
		t.Errorf("the second action's change %q", got)
	}
	number := ev[1].Actions[0]
	if number.Value != "⟪account_number⟫" || strings.Contains(number.Evidence.Around, "4410003") || strings.Contains(number.Evidence.Around, "sk-live") ||
		!strings.Contains(number.Evidence.Around, "⟪hidden⟫") || number.Evidence.Changes[0] != `~ textbox "Account Number": "" → "⟪account_number⟫"` {
		t.Errorf("the sealed step's evidence %+v %+v", number, number.Evidence)
	}
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil || strings.Contains(d.Text, "form \"Create\"") || strings.Contains(d.Text, "→") {
		t.Errorf("the draft holds evidence: %v\n%s", err, d.Text)
	}
	c := r.Copy()
	c.Add(seen(one(protocol.CapturedSet, in("textbox", "Account Number"), "4410003"), "x"))
	if len(r.Evidence()[1].Actions) != 1 {
		t.Error("a copy's action reached the recording's evidence")
	}
}

// TestARowThatMayEndOnAnotherScreenIsOfferedARestart checks that when the
// screen the last action of each row's steps was done on did not show the
// first row step's element, the draft suggests starting each row from the
// start page, which, accepted, sets the for_each's restart; that an
// action that brought the element back, or a row ending where it starts,
// gets no such suggestion; and that a checkbox clicked in each row's
// steps, with no evidence of what it became, makes each row restart.
func TestARowThatMayEndOnAnotherScreenIsOfferedARestart(t *testing.T) {
	record := func(box bool, lastAround string, changes ...string) *Recording {
		r := New(columns, sealed, sample)
		r.Add(one(protocol.CapturedSet, in("textbox", "Account Name"), "Payroll USD"))
		if box {
			r.Add(one(protocol.CapturedClick, in("checkbox", "Sports"), ""))
		}
		submit := one(protocol.CapturedClick, in("button", "Submit"), "")
		submit.Submits = true
		submit.Evidence = &protocol.Evidence{Around: lastAround, Changes: changes}
		r.Add(submit)
		return r
	}
	form := `form "Create"` + "\n" + `  textbox "Account Name"` + "\n" + `  button "Submit"`
	confirm := `dialog "Confirm"` + "\n" + `  button "Submit"`
	r := record(false, confirm)
	d, err := r.Finish("Bank accounts", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Suggestions) != 1 || d.Suggestions[0].Kind != SuggestRestart || !strings.Contains(d.Suggestions[0].Text, "start each row from the start page") ||
		strings.Contains(d.Text, "restart:") {
		t.Errorf("the first element gone: suggestions %+v\n%s", d.Suggestions, d.Text)
	}
	if err := r.Accept(SuggestRestart); err != nil {
		t.Fatal(err)
	}
	if d, err = r.Finish("Bank accounts", "windows"); err != nil || !strings.Contains(d.Text, "restart: each_row") || len(d.Suggestions) != 0 || len(d.Notes) != 0 {
		t.Errorf("accepted: %v %+v %+v\n%s", err, d.Suggestions, d.Notes, d.Text)
	}
	for name, r := range map[string]*Recording{
		"a row ending where it starts":   record(false, form, `~ text "Status": "" → "Saved"`),
		"an action that brought it back": record(false, confirm, `+ textbox "Account Name"`),
	} {
		if d, err := r.Finish("Bank accounts", "windows"); err != nil || len(d.Suggestions) != 0 || strings.Contains(d.Text, "restart:") {
			t.Errorf("%s: %v %+v", name, err, d.Suggestions)
		}
		if err := r.Accept(SuggestRestart); err == nil {
			t.Errorf("%s: a restart nothing suggested was accepted", name)
		}
	}
	boxed := record(true, form)
	if d, err := boxed.Finish("Bank accounts", "windows"); err != nil || !strings.Contains(d.Text, "restart: each_row") || len(d.Notes) != 1 || len(d.Problems) != 0 {
		t.Errorf("rows that click a box: %v %+v %+v", err, d.Notes, d.Problems)
	}
	if err := boxed.Mark(Mark{Kind: MarkRestart, Value: "off"}); err != nil {
		t.Fatal(err)
	}
	if d, err := boxed.Finish("Bank accounts", "windows"); err != nil || strings.Contains(d.Text, "restart:") ||
		!slices.ContainsFunc(d.Problems, func(p Problem) bool { return p.Step == "click-sports" && strings.Contains(p.Text, "ticks") }) {
		t.Errorf("rows that click a box, restart turned off: %v %+v", err, d.Problems)
	}
}

// TestAHiddenValueIsNeverAStepsValue checks that a value Comm Head hid as
// one that looks like a secret never becomes a step's value: its field
// takes a sealed input, as a password field does; and that an element
// named by a hidden value is a problem, as a run could not find it.
func TestAHiddenValueIsNeverAStepsValue(t *testing.T) {
	r := New(columns, sealed, sample)
	r.Add(one(protocol.CapturedSet, in("textbox", "API key"), protocol.Hidden))
	r.Add(one(protocol.CapturedClick, in("link", "Token "+protocol.Hidden), ""))
	steps := r.Steps()
	if v := steps[0].Set.Value; v != "${{ inputs.api_key }}" {
		t.Errorf("the hidden value became %q", v)
	}
	d, err := r.Finish("Keys", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Text, "value: "+protocol.Hidden) || !slices.ContainsFunc(d.Problems, func(p Problem) bool {
		return p.Step == steps[1].ID && strings.Contains(p.Text, "hidden")
	}) {
		t.Errorf("problems %+v\n%s", d.Problems, d.Text)
	}
}

// practiced is a recording of a practice page: columns and sample, then
// its actions, each a captured action with the lines of what it changed.
func practiced(t *testing.T, cols []string, row map[string]string, actions ...protocol.Captured) *Recording {
	t.Helper()
	r := New(cols, nil, row)
	for _, a := range actions {
		r.Add(a)
	}
	return r
}

// did is a captured action on target with the changes its evidence shows.
func did(kind string, target protocol.Target, value string, changes ...string) protocol.Captured {
	c := one(kind, target, value)
	c.Evidence = &protocol.Evidence{Changes: changes}
	return c
}

// rowsOf parses a draft and gives the steps played for each row, and the
// for_each holding them.
func rowsOf(t *testing.T, r *Recording) (*workflows.ForEach, Draft) {
	t.Helper()
	d, err := r.Finish("Practice", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Text)
	}
	for i := range w.Steps {
		if w.Steps[i].ForEach != nil {
			return w.Steps[i].ForEach, d
		}
	}
	t.Fatalf("the draft plays no rows:\n%s", d.Text)
	return nil, d
}

// TestThePressThatOpensWhatARowStepActsInIsTheRows checks that each row's
// steps start at the press that opens what the first step reading the row
// acts in, so a later row finds it open too: a press on the very field
// the row's value goes in, as one that opens a calendar, and a press
// whose evidence shows the row step's element appearing, as one that
// opens a list of options; a press on anything else stays before them.
func TestThePressThatOpensWhatARowStepActsInIsTheRows(t *testing.T) {
	calendar := practiced(t, []string{"dob"}, map[string]string{"dob": "15 Aug 1995"},
		did(protocol.CapturedClick, in("button", "Start"), ""),
		did(protocol.CapturedClick, in("textbox", "Date of Birth"), "", `+ option "1"`, `+ option "2"`),
		did(protocol.CapturedSet, in("textbox", "Date of Birth"), "15 Aug 1995", `~ textbox "Date of Birth": "" → "15 Aug 1995"`),
		did(protocol.CapturedClick, in("button", "Save"), ""))
	each, d := rowsOf(t, calendar)
	if len(each.Steps) != 3 || each.Steps[0].Click == nil || each.Steps[0].Click.Name != "Date of Birth" || each.Steps[1].Set == nil {
		t.Errorf("the calendar's rows:\n%s", d.Text)
	}
	list := practiced(t, []string{"state"}, map[string]string{"state": "Uttar Pradesh"},
		did(protocol.CapturedClick, in("button", "Start"), ""),
		did(protocol.CapturedClick, in("textbox", "State"), "", `+ option "Uttar Pradesh"`, `+ option "Kerala"`),
		did(protocol.CapturedClick, in("option", "Uttar Pradesh"), "", `+ text "Uttar Pradesh"`),
		did(protocol.CapturedClick, in("button", "Save"), ""))
	each, d = rowsOf(t, list)
	if len(each.Steps) != 3 || each.Steps[0].Click.Name != "State" || each.Steps[1].Click.Name != "${{ row.state }}" {
		t.Errorf("the list's rows:\n%s", d.Text)
	}
}

// TestTwoChoicesInOneBoxThatKeepsBothAreTwoSteps checks that a second
// choice in a box is its own step when the evidence shows the box did not
// take it as its value, as a box of several subjects clears once each is
// picked; and stays one step, of the last, when the box holds the choice,
// or nothing shows which.
func TestTwoChoicesInOneBoxThatKeepsBothAreTwoSteps(t *testing.T) {
	box := in("combobox", "Subjects")
	several := practiced(t, []string{"first", "second"}, map[string]string{"first": "Maths", "second": "Physics"},
		did(protocol.CapturedClick, box, "", `+ option "Maths"`),
		did(protocol.CapturedChoose, box, "Maths", `~ combobox "Subjects": "Ma" → "Ph"`, `+ text "Maths"`),
		did(protocol.CapturedChoose, box, "Physics", `~ combobox "Subjects": "Ph" → ""`, `+ text "Maths, Physics"`),
		did(protocol.CapturedClick, in("button", "Save"), ""))
	each, d := rowsOf(t, several)
	if len(each.Steps) != 4 || each.Steps[1].Set.Value != "${{ row.first }}" || each.Steps[2].Set.Value != "${{ row.second }}" || each.Steps[1].ID == each.Steps[2].ID {
		t.Errorf("a box of several:\n%s", d.Text)
	}
	one := practiced(t, []string{"first", "second"}, map[string]string{"first": "Maths", "second": "Physics"},
		did(protocol.CapturedChoose, box, "Maths", `~ combobox "Subjects": "" → "Maths"`),
		did(protocol.CapturedChoose, box, "Physics", `~ combobox "Subjects": "Maths" → "Physics"`),
		did(protocol.CapturedChoose, box, "Physics"))
	if steps := one.Steps(); len(steps) != 1 || steps[0].Set.Value != "${{ row.second }}" {
		t.Errorf("a box of one: steps %v", lines(steps))
	}
}

// TestASubmitChecksOnlyFieldsStillOnTheScreen checks that a submit leaves
// out a field the evidence shows gone from the screen by the time it
// goes, as one on a tab left for another, and keeps one that came back.
func TestASubmitChecksOnlyFieldsStillOnTheScreen(t *testing.T) {
	name, city := in("textbox", "Name"), in("textbox", "City")
	save := did(protocol.CapturedClick, in("button", "Save"), "")
	save.Submits = true
	r := practiced(t, []string{"name", "city"}, map[string]string{"name": "Asha Rao", "city": "Pune"},
		did(protocol.CapturedSet, name, "Asha Rao", `~ textbox "Name": "" → "Asha Rao"`),
		did(protocol.CapturedClick, in("tab", "Address"), "", `+ textbox "City"`, `- textbox "Name"`),
		did(protocol.CapturedSet, city, "Pune", `~ textbox "City": "" → "Pune"`),
		save)
	if got := r.Steps()[3].Expect; len(got) != 1 || got[0].Name != "City" {
		t.Errorf("the save expects %+v, want City alone", got)
	}
	back := practiced(t, []string{"name", "city"}, map[string]string{"name": "Asha Rao", "city": "Pune"},
		did(protocol.CapturedSet, name, "Asha Rao"),
		did(protocol.CapturedClick, in("tab", "Address"), "", `- textbox "Name"`),
		did(protocol.CapturedClick, in("tab", "Personal"), "", `+ textbox "Name"`),
		save)
	if got := back.Steps()[3].Expect; len(got) != 1 || got[0].Name != "Name" {
		t.Errorf("the save expects %+v, want Name, which came back", got)
	}
}

// TestADraftRestartsEachRowItselfWhenTheEvidenceIsClear checks that the
// draft sets restart: each_row by itself, and says so in a note, when the
// last action of each row's steps shows a dialog or a page appearing, and
// when each row's steps tick a box; that a person turns it off and on;
// and that a box the evidence shows ticked is a step that makes it
// ticked, never a blind click.
func TestADraftRestartsEachRowItselfWhenTheEvidenceIsClear(t *testing.T) {
	submit := did(protocol.CapturedClick, in("button", "Submit"), "", `+ dialog "Thanks for submitting the form"`)
	submit.Submits = true
	thanks := practiced(t, []string{"first_name"}, map[string]string{"first_name": "Asha"},
		did(protocol.CapturedSet, in("textbox", "First Name"), "Asha"), submit)
	each, d := rowsOf(t, thanks)
	if each.Restart != workflows.RestartEachRow || len(d.Notes) != 1 || d.Notes[0].Kind != SuggestRestart || len(d.Suggestions) != 0 {
		t.Errorf("a row ending on a dialog: restart %q, notes %+v, suggestions %+v", each.Restart, d.Notes, d.Suggestions)
	}
	if err := thanks.Mark(Mark{Kind: MarkRestart, Value: "off"}); err != nil {
		t.Fatal(err)
	}
	if each, d := rowsOf(t, thanks); each.Restart != "" || len(d.Notes) != 0 {
		t.Errorf("turned off: restart %q, notes %+v", each.Restart, d.Notes)
	}
	if err := thanks.Mark(Mark{Kind: MarkRestart, Value: "on"}); err != nil {
		t.Fatal(err)
	}
	if each, _ := rowsOf(t, thanks); each.Restart != workflows.RestartEachRow {
		t.Error("turned on again, the rows do not restart")
	}

	boxes := practiced(t, []string{"hobby"}, map[string]string{"hobby": "Sports"},
		did(protocol.CapturedClick, in("checkbox", "Sports"), "", `~ checkbox "Sports": "" → "checked"`),
		did(protocol.CapturedClick, in("button", "Save"), ""))
	each, d = rowsOf(t, boxes)
	tick := each.Steps[0]
	if each.Restart != workflows.RestartEachRow || len(d.Notes) != 1 || len(d.Problems) != 0 {
		t.Errorf("rows that tick a box: restart %q, notes %+v, problems %+v", each.Restart, d.Notes, d.Problems)
	}
	if tick.Set == nil || tick.Set.Role != "checkbox" || tick.Set.Name != "${{ row.hobby }}" || tick.Set.Value != "checked" || tick.Action != "Tick the row's hobby." {
		t.Errorf("the tick: %+v, %q", tick.Set, tick.Action)
	}
}

// TestAStepKeepsTheElementThePersonPressedForIt checks that a press the
// person made on a label, for the box or radio it names, is a step on the
// box or radio that keeps the label as via, with no window of its own and
// its name bound to the row's column as the step's is; and that a step
// pressed on its element itself has none.
func TestAStepKeepsTheElementThePersonPressedForIt(t *testing.T) {
	labelled := func(role, name, label string) protocol.Target {
		target := in(role, name, protocol.Container{Role: "group", Name: "Student"})
		via := in("text", label, protocol.Container{Role: "group", Name: "Student"})
		via.ID = "gender-label"
		target.Via = &via
		return target
	}
	r := practiced(t, []string{"hobby", "gender"}, map[string]string{"hobby": "Sports", "gender": "Male"},
		did(protocol.CapturedClick, labelled("checkbox", "Sports", "Sports"), "", `~ checkbox "Sports": "" → "checked"`),
		did(protocol.CapturedClick, labelled("radio", "Male", "Male"), "", `~ radio "Male": "" → "checked"`),
		did(protocol.CapturedClick, in("button", "Save"), ""))
	each, _ := rowsOf(t, r)
	want := &workflows.Target{In: []workflows.Container{{Role: "group", Name: "Student"}}, Role: "text", Name: "${{ row.gender }}", ID: "gender-label"}
	if tick := each.Steps[0].Set; tick == nil || tick.Via == nil || tick.Via.Name != "${{ row.hobby }}" || tick.Via.Window != "" {
		t.Errorf("the box's tick kept %+v", tick)
	}
	if radio := each.Steps[1].Click; radio == nil || !reflect.DeepEqual(radio.Via, want) {
		t.Errorf("the radio's click kept %+v, want via %+v", radio, want)
	}
	if save := each.Steps[2].Click; save == nil || save.Via != nil {
		t.Errorf("Save's click kept %+v", save)
	}
}

// TestAHoverIsAStepWhenWhatCameNextShowedUnderIt checks that the pointer
// resting on an element is a step, "Point at", before the next action,
// when what that action pressed appeared after it (its evidence says so,
// or the screen around the hover did not show it); and no step when the
// next action's element was there all along, or when another hover came
// first.
func TestAHoverIsAStepWhenWhatCameNextShowedUnderIt(t *testing.T) {
	hover := func(name string, around string, changes ...string) protocol.Captured {
		c := did(protocol.CapturedHover, in("img", name), "", changes...)
		c.Evidence.Around = around
		return c
	}
	view := one(protocol.CapturedClick, in("link", "View profile"), "")
	for name, c := range map[string]struct {
		actions []protocol.Captured
		want    []string
	}{
		"a link that appeared":      {[]protocol.Captured{hover("User 1", `<img alt="User 1">`, `+ link "View profile"`), view}, []string{`Point at "User 1".`, `Click "View profile".`}},
		"a link absent from around": {[]protocol.Captured{hover("User 1", `<img alt="User 1">`), view}, []string{`Point at "User 1".`, `Click "View profile".`}},
		"a link there all along":    {[]protocol.Captured{hover("User 1", `<img alt="User 1"> <a>View profile</a>`), view}, []string{`Click "View profile".`}},
		"a hover with no evidence":  {[]protocol.Captured{one(protocol.CapturedHover, in("img", "User 1"), ""), view}, []string{`Click "View profile".`}},
		"another hover after it":    {[]protocol.Captured{hover("User 1", "", `+ link "View profile"`), hover("User 2", `<img alt="User 2">`), view}, []string{`Point at "User 2".`, `Click "View profile".`}},
	} {
		r := New(nil, nil, nil)
		for _, a := range c.actions {
			r.Add(a)
		}
		if got := lines(r.Steps()); !slices.Equal(got, c.want) {
			t.Errorf("%s: steps %q, want %q", name, got, c.want)
		}
	}
	r := New(nil, nil, nil)
	r.Add(hover("User 1", "", `+ link "View profile"`))
	r.Add(view)
	if d, err := r.Finish("Hovers", "windows"); err != nil || !strings.Contains(d.Text, "hover:") {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
}

// TestAHoverAfterAPressThatShowedTheNextIsNoStep checks that a hover is no
// step when what the next action acts on appeared with the press before
// the hover, as a day of the calendar that a press on a date field opened,
// a row's Select that Go's search showed, or a field the page Save and
// Next went to: the hover's own evidence, measured from before that press,
// says it appeared, but the press made it show, not the pointer.
func TestAHoverAfterAPressThatShowedTheNextIsNoStep(t *testing.T) {
	hover := func(name string, changes ...string) protocol.Captured {
		return did(protocol.CapturedHover, in("button", name), "", changes...)
	}
	for name, c := range map[string]struct {
		actions []protocol.Captured
		want    []string
	}{
		"a calendar's day": {[]protocol.Captured{
			did(protocol.CapturedClick, in("button", "Start Date"), "", `+ dialog "Choose Date"`, `+ button "10"`, `+ button "29"`),
			hover("29", `+ button "10"`),
			one(protocol.CapturedClick, in("button", "10"), ""),
		}, []string{`Click "Start Date".`, `Click "10".`}},
		"a row of the results": {[]protocol.Captured{
			did(protocol.CapturedClick, in("button", "Go"), "", `+ table "Results"`, `+ radio "Select"`),
			hover("021000020", `+ radio "Select"`),
			one(protocol.CapturedClick, in("radio", "Select"), ""),
		}, []string{`Click "Go".`, `Click "Select".`}},
		"a field the next page showed": {[]protocol.Captured{
			did(protocol.CapturedClick, in("button", "Save and Next"), "", `+ textbox "Currency"`),
			hover("Save and Next", `+ textbox "Currency"`),
			one(protocol.CapturedClick, in("textbox", "Currency"), ""),
		}, []string{`Click "Save and Next".`, `Click "Currency".`}},
		"a menu the hover opened": {[]protocol.Captured{
			did(protocol.CapturedClick, in("button", "File"), "", `+ menuitem "Recent"`),
			hover("Recent", `+ menuitem "notes.txt"`),
			one(protocol.CapturedClick, in("menuitem", "notes.txt"), ""),
		}, []string{`Click "File".`, `Point at "Recent".`, `Click "notes.txt".`}},
	} {
		r := New(nil, nil, nil)
		for _, a := range c.actions {
			r.Add(a)
		}
		if got := lines(r.Steps()); !slices.Equal(got, c.want) {
			t.Errorf("%s: steps %q, want %q", name, got, c.want)
		}
	}
}

// TestAStepKeepsItsPositionAmongLookAlikes checks that a step keeps the
// position its capture gave among elements alike, as the second of two
// Delete buttons, and that such a step is no problem of several matches.
func TestAStepKeepsItsPositionAmongLookAlikes(t *testing.T) {
	second := in("button", "Delete")
	second.Nth = 2
	c := one(protocol.CapturedClick, second, "")
	c.Matches = 2
	r := New(nil, nil, nil)
	r.Add(c)
	if got := r.Steps()[0].Click.Nth; got != 2 {
		t.Errorf("nth %d, want 2", got)
	}
	if d, err := r.Finish("Elements", "windows"); err != nil || len(d.Problems) != 0 || !strings.Contains(d.Text, "nth: 2") {
		t.Errorf("the draft: %v %+v\n%s", err, d.Problems, d.Text)
	}
}

// TestTwoFieldsAlikeTypedInTurnAreTwoSteps checks that a field left and
// then another alike but at another position are two steps, not one
// field typed again.
func TestTwoFieldsAlikeTypedInTurnAreTwoSteps(t *testing.T) {
	first, second := in("textbox", ""), in("textbox", "")
	first.Nth, second.Nth = 1, 2
	r := New(nil, nil, nil)
	r.Add(one(protocol.CapturedSet, first, "a"))
	r.Add(one(protocol.CapturedSet, second, "b"))
	if steps := r.Steps(); len(steps) != 2 {
		t.Errorf("steps %v, want two", lines(steps))
	}
}

// TestASetThePageTookKeyByKeyIsTyped checks that a set the capture says
// the page took key by key, its key handler reacting to each, is a step
// that types its value, by keys, and a plain set is not.
func TestASetThePageTookKeyByKeyIsTyped(t *testing.T) {
	typed := one(protocol.CapturedSet, in("textbox", "Target"), "Hello")
	typed.Typed = true
	r := New(nil, nil, nil)
	r.Add(typed)
	r.Add(one(protocol.CapturedSet, in("textbox", "Name"), "Ada"))
	steps := r.Steps()
	if steps[0].Set.By != workflows.ByKeys || steps[1].Set.By != "" {
		t.Errorf("by %q and %q, want keys and the default", steps[0].Set.By, steps[1].Set.By)
	}
}

// TestARowsValueIsBoundWhereverItShows checks that a sample cell of three
// characters or more, one column's alone, found inside a longer text is
// bound to its column there: in a target's name, a container's name, a
// row's text and a check's value; that an id holding it, as an id made
// from an item's name, is left out; that a short cell or one two columns
// share binds nothing; and that a check in each row's steps showing a
// number no column gave, as a total made from the row, is dropped from
// the draft with a note.
func TestARowsValueIsBoundWhereverItShows(t *testing.T) {
	row := map[string]string{"leaf": "Public", "item": "Sauce Labs Backpack", "name": "Ravi", "grade": "A", "city": "Pune", "town": "Pune"}
	cols := []string{"leaf", "item", "name", "grade", "city", "town"}
	leaf := one(protocol.CapturedClick, in("checkbox", "Select Public"), "")
	card := in("button", "Add to cart", protocol.Container{Role: "group", Name: "Sauce Labs Backpack card"})
	card.ID = "add-to-cart-sauce-labs-backpack"
	card.Row = []string{"Sauce Labs Backpack $29.99"}
	add := one(protocol.CapturedClick, card, "")
	welcome := one(protocol.CapturedCheck, in("text", "Greeting"), "Welcome Ravi")
	total := one(protocol.CapturedCheck, in("text", "Total"), "$ 29.99")
	grade := one(protocol.CapturedClick, in("button", "Grade A"), "")
	city := one(protocol.CapturedClick, in("button", "Ship to Pune"), "")
	r := practiced(t, cols, row, leaf, add, welcome, total, grade, city)
	steps := r.Steps()
	if got := steps[0].Click.Name; got != "Select ${{ row.leaf }}" {
		t.Errorf("the leaf's name %q", got)
	}
	c := steps[1].Click
	if c.ID != "" || c.In[0].Name != "${{ row.item }} card" || len(c.Row) != 1 || c.Row[0] != "${{ row.item }} $29.99" {
		t.Errorf("the card's button %+v", c.Target)
	}
	if got := *steps[1].After[0].Value; got != "Welcome ${{ row.name }}" {
		t.Errorf("the check %q", got)
	}
	if steps[2].Click.Name != "Grade A" || steps[3].Click.Name != "Ship to Pune" {
		t.Errorf("a short cell or a shared one was bound: %q, %q", steps[2].Click.Name, steps[3].Click.Name)
	}
	each, d := rowsOf(t, r)
	for _, s := range each.Steps {
		for _, check := range s.After {
			if check.Value != nil && strings.Contains(*check.Value, "29.99") {
				t.Errorf("the total is still checked: %+v", check)
			}
		}
	}
	if !slices.ContainsFunc(d.Notes, func(n Note) bool { return n.Kind == NoteDroppedCheck && strings.Contains(n.Text, "$ 29.99") }) {
		t.Errorf("notes %+v", d.Notes)
	}
}

// TestARowsValueInsideAFieldsValueIsBound checks that a field's value
// holding a sample cell among other words, as an editor that held "Your
// content goes here." before the row's words were typed after it, is
// set with that part bound to its column and the rest kept; and that a
// value holding two columns' cells, or a short cell, is kept as it is.
func TestARowsValueInsideAFieldsValueIsBound(t *testing.T) {
	cols := []string{"text", "first", "last", "grade"}
	row := map[string]string{"text": "Hello one", "first": "Asha", "last": "Rao", "grade": "A"}
	editor := one(protocol.CapturedSet, in("textbox", "Rich Text Area"), "Your content goes here.Hello one")
	name := one(protocol.CapturedSet, in("textbox", "Full name"), "Asha Rao")
	grade := one(protocol.CapturedSet, in("textbox", "Note"), "Grade A")
	steps := practiced(t, cols, row, editor, name, grade).Steps()
	for i, want := range []string{"Your content goes here.${{ row.text }}", "Asha Rao", "Grade A"} {
		if got := steps[i].Set.Value; got != want {
			t.Errorf("step %d sets %q, want %q", i+1, got, want)
		}
	}
}

// TestAChoiceOfASuggestionWithItsDescriptionIsBound checks that a choice
// of a suggestion whose words are a sample cell and then a description,
// as a search's "Ada Lovelace English mathematician (1815–1852)", is the
// column alone, as each row's suggestion has its own description; and
// that a choice whose words only hold the cell further in is kept.
func TestAChoiceOfASuggestionWithItsDescriptionIsBound(t *testing.T) {
	row := map[string]string{"article": "Ada Lovelace"}
	search := in("combobox", "Search Wikipedia")
	steps := practiced(t, []string{"article"}, row, one(protocol.CapturedChoose, search, "Ada Lovelace English mathematician (1815–1852)"),
		one(protocol.CapturedChoose, in("combobox", "Related"), "About Ada Lovelace")).Steps()
	if got := steps[0].Set.Value; got != "${{ row.article }}" {
		t.Errorf("the suggestion chosen is %q, want the row's article", got)
	}
	if got := steps[1].Set.Value; got != "About Ada Lovelace" {
		t.Errorf("a choice holding the cell further in is %q", got)
	}
}

// TestAResultNamedByTheRowIsKeyedOnItsNameAlone checks that a link named
// by a sample cell, in a result whose texts hold that cell among other
// words (a crate's heading with its version) and the result's own data
// (its description, its downloads), is found in the row showing the
// row's value alone: the rest is row one's result, which no other row
// shows.
func TestAResultNamedByTheRowIsKeyedOnItsNameAlone(t *testing.T) {
	link := in("link", "serde")
	link.Row = []string{"serde v1.0.229", "v1.0.229", "A generic serialization/deserialization framework", "All-Time Downloads : 1,811,280,515"}
	c := one(protocol.CapturedClick, link, "")
	c.RowCounts = []int{1, 1, 1, 1}
	steps := practiced(t, []string{"crate"}, map[string]string{"crate": "serde"}, c).Steps()
	if got := steps[0].Click; got.Name != "${{ row.crate }}" || !slices.Equal(got.Row, []string{"${{ row.crate }}"}) {
		t.Errorf("the link is %q in the row showing %q", got.Name, got.Row)
	}
}

// TestARowNamedWithItsPlaceIsNamedWithout checks that a list's row named
// with its place in the list, as a virtualized list's "Harrison 408 of
// 1000", is named without it, so the name binds to the row's column and
// each row's own is found wherever it sits; other elements keep theirs.
func TestARowNamedWithItsPlaceIsNamedWithout(t *testing.T) {
	steps := practiced(t, []string{"name"}, map[string]string{"name": "Harrison"},
		one(protocol.CapturedWait, in("listitem", "Harrison 408 of 1000"), ""),
		one(protocol.CapturedClick, in("button", "Page 2 of 9"), "")).Steps()
	if got := steps[0].WaitFor; got.Name != "${{ row.name }}" {
		t.Errorf("the row is named %q", got.Name)
	}
	if got := steps[1].Click; got.Name != "Page 2 of 9" {
		t.Errorf("the button is named %q", got.Name)
	}
}

// TestTextAddedToARichEditorIsTypedAtItsEnd checks that text typed at the
// end of a rich-text editor, told as what was added, is a set by end: each
// addition its own step, between the keys that bold, a row's value bound
// in it with the line breaks and spaces around it kept, but for those the
// row's value holds itself ("Note for " ends with its space); and that a
// save after it expects the editor with no value.
func TestTextAddedToARichEditorIsTypedAtItsEnd(t *testing.T) {
	editor := in("textbox", "Notes")
	added := func(value string) protocol.Captured {
		c := one(protocol.CapturedSet, editor, value)
		c.Appended = true
		return c
	}
	save := one(protocol.CapturedClick, in("button", "Save"), "")
	save.Submits = true
	steps := practiced(t, []string{"line", "name", "task"}, map[string]string{"line": "Note for ", "name": "Asha", "task": "Call the bank"},
		added("\nNote for "), one(protocol.CapturedPress, editor, "super+b"), added("Asha"),
		one(protocol.CapturedPress, editor, "super+b"), added("\nCall the bank"), save).Steps()
	var got []string
	for _, s := range steps {
		if s.Set != nil {
			got = append(got, s.Set.By+" "+strconv.Quote(s.Set.Value))
		}
	}
	want := []string{`end "\n${{ row.line }}"`, `end "${{ row.name }}"`, `end "\n${{ row.task }}"`}
	if !slices.Equal(got, want) {
		t.Errorf("the sets are %q, want %q", got, want)
	}
	// The save expects the editor there, but not a value: what it holds
	// whole is its text before and what was added.
	if expect := steps[len(steps)-1].Expect; len(expect) != 1 || expect[0].Name != "Notes" || expect[0].Value != nil {
		t.Errorf("the save expects %+v", expect)
	}
}

// TestAFieldIsNotKeyedOnTheValueItIsGiven checks that a field set in a
// row, or in a card, that shows the field's own value among its texts,
// as a docs example around a field shows what was typed, is not keyed on
// that value, the next row's field showing its value only once it is
// set, but on the row's other texts.
func TestAFieldIsNotKeyedOnTheValueItIsGiven(t *testing.T) {
	field := in("textbox", "What is your name?")
	field.Row = []string{"Asha Rao", "Show code"}
	c := one(protocol.CapturedSet, field, "Asha Rao")
	c.RowCounts = []int{1, 3}
	steps := practiced(t, []string{"name"}, map[string]string{"name": "Asha Rao"}, c).Steps()
	if got := steps[0].Set; got.Value != "${{ row.name }}" || !slices.Equal(got.Row, []string{"Show code"}) {
		t.Errorf("the field is set to %q in the row showing %q", got.Value, got.Row)
	}
}

// TestARowsValueInAWindowsTitleIsBound checks that a window's title that
// holds a sample cell, as a page of search results titled by what was
// searched for, names its window by the column there, so each row finds
// the page its own search opened.
func TestARowsValueInAWindowsTitleIsBound(t *testing.T) {
	link := in("link", "serde")
	link.Window = "Search Results for 'serde'"
	steps := practiced(t, []string{"crate"}, map[string]string{"crate": "serde"}, one(protocol.CapturedClick, link, "")).Steps()
	if got := steps[0].Click; got.Window != "Search Results for '${{ row.crate }}'" || got.Name != "${{ row.crate }}" {
		t.Errorf("the link is in window %q, named %q", got.Window, got.Name)
	}
}

// TestAPersonsWaitIsKept checks that when a person waited long, over two
// seconds, before acting on an element that the action before showed
// appearing, becoming enabled or no longer busy, or that the screen did
// not show then, the draft waits for it first, for at least half as long
// again as the person did, ten seconds to two minutes; that a check made
// after a long wait waits as long; and that a short wait, an element that
// was there all along, or a wait the person marked, adds nothing.
func TestAPersonsWaitIsKept(t *testing.T) {
	at := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	act := func(c protocol.Captured, after time.Duration, around string, changes ...string) protocol.Captured {
		c.At = at.Add(after)
		c.Evidence = &protocol.Evidence{Around: around, Changes: changes}
		return c
	}
	start := one(protocol.CapturedClick, in("button", "Start"), "")
	stop := one(protocol.CapturedClick, in("button", "Stop"), "")
	for name, c := range map[string]struct {
		actions []protocol.Captured
		wait    string
	}{
		"enabled after a long wait": {[]protocol.Captured{act(start, 0, `<button>Start</button> <button disabled>Stop</button>`, `~ button "Stop": "disabled" → ""`), act(stop, 8*time.Second, "")}, "12s"},
		"no longer busy":            {[]protocol.Captured{act(start, 0, `Start Stop`, `~ button "Stop": "busy" → ""`), act(stop, 30*time.Second, "")}, "45s"},
		"absent then":               {[]protocol.Captured{act(start, 0, `<button>Start</button>`), act(stop, 3*time.Second, "")}, "10s"},
		"long, at most two minutes": {[]protocol.Captured{act(start, 0, `Start`, `+ button "Stop"`), act(stop, 5*time.Minute, "")}, "2m0s"},
		"a short wait":              {[]protocol.Captured{act(start, 0, `<button>Start</button>`), act(stop, time.Second, "")}, ""},
		"there all along":           {[]protocol.Captured{act(start, 0, `<button>Start</button> <button>Stop</button>`), act(stop, 8*time.Second, "")}, ""},
		"a wait the person marked": {[]protocol.Captured{act(start, 0, `Start`, `+ button "Stop"`), act(one(protocol.CapturedWait, in("button", "Stop"), ""), 5*time.Second, ""),
			act(stop, 8*time.Second, "")}, ""},
	} {
		r := New(nil, nil, nil)
		for _, a := range c.actions {
			r.Add(a)
		}
		steps := r.Steps()
		var waits []Step
		for _, s := range steps {
			if s.WaitFor != nil && s.Timeout != "" {
				waits = append(waits, s)
			}
		}
		switch {
		case c.wait == "" && len(waits) != 0:
			t.Errorf("%s: steps %v, want no wait added", name, lines(steps))
		case c.wait != "" && (len(waits) != 1 || waits[0].Timeout != c.wait || waits[0].WaitFor.Name != "Stop" || steps[len(steps)-1].Click == nil):
			t.Errorf("%s: steps %v, want a wait of %s for Stop before it", name, lines(steps), c.wait)
		}
		if _, err := r.Finish("Waits", "windows"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	r := New(nil, nil, nil)
	r.Add(act(one(protocol.CapturedClick, in("button", "Load"), ""), 0, ""))
	r.Add(act(one(protocol.CapturedCheck, in("text", "Data loaded"), ""), 15*time.Second, ""))
	if s := r.Steps()[0]; len(s.After) != 1 || s.Timeout != "23s" {
		t.Errorf("a check after a long wait: after %+v, timeout %q", s.After, s.Timeout)
	}
}

// TestAProgressThePersonWaitedForIsWaitedFor checks that a press a
// person made a while after the action before it, while a progress bar
// moved (the bar's value differs from before that action, or that
// action's evidence shows it changing), waits after that action for the
// bar to reach the value it showed at the press, up to two minutes, as a
// task's speed differs from run to run; and that a press with no bar
// moving, or right after, adds no check.
func TestAProgressThePersonWaitedForIsWaitedFor(t *testing.T) {
	at := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	act := func(c protocol.Captured, after time.Duration, around string, changes ...string) protocol.Captured {
		c.At = at.Add(after)
		c.Evidence = &protocol.Evidence{Around: around, Changes: changes}
		return c
	}
	start := one(protocol.CapturedClick, in("button", "Start"), "")
	stop := one(protocol.CapturedClick, in("button", "Stop"), "")
	bar := func(value string) string {
		return `<button>Start</button>` + "\n" + `<div id="progressBar" role="progressbar" aria-valuenow="` + value + `" class="bar">` + "\n" + `"` + value + `%"`
	}
	for name, c := range map[string]struct {
		actions []protocol.Captured
		waits   bool
	}{
		"moved between": {[]protocol.Captured{act(start, 0, bar("25")), act(stop, 8*time.Second, bar("75"))}, true},
		"set going":     {[]protocol.Captured{act(start, 0, `<button>Start</button>`, `~ progressbar "": "0" → "5"`), act(stop, 8*time.Second, bar("75"))}, true},
		"no bar moving": {[]protocol.Captured{act(start, 0, bar("75")), act(stop, 8*time.Second, bar("75"))}, false},
		"right after":   {[]protocol.Captured{act(start, 0, bar("25")), act(stop, time.Second, bar("75"))}, false},
		"no bar at all": {[]protocol.Captured{act(start, 0, `<button>Start</button>`), act(stop, 8*time.Second, `<button>Stop</button>`)}, false},
	} {
		r := New(nil, nil, nil)
		for _, a := range c.actions {
			r.Add(a)
		}
		s := r.Steps()[0]
		switch {
		case !c.waits && len(s.After) != 0:
			t.Errorf("%s: after %+v", name, s.After)
		case c.waits && (len(s.After) != 1 || s.After[0].Role != "progressbar" || s.After[0].ID != "progressBar" || s.After[0].Value == nil ||
			*s.After[0].Value != "75" || s.Timeout != "2m0s"):
			t.Errorf("%s: after %+v, timeout %q", name, s.After, s.Timeout)
		}
	}
}

// TestAContainerNamedByARowsValueIsBound checks that a container whose
// name is a sample cell whole, as a card named for the row's person, is
// bound to its column, as a target's own name is, so each row acts in its
// own card; and not for a short cell, a sealed one, or one two columns
// share.
func TestAContainerNamedByARowsValueIsBound(t *testing.T) {
	row := map[string]string{"name": "Asha", "grade": "AB", "pin": "4410", "city": "Pune", "town": "Pune"}
	r := New([]string{"name", "grade", "pin", "city", "town"}, []string{"pin"}, row)
	for _, card := range []string{"Asha", "AB", "4410", "Pune"} {
		r.Add(one(protocol.CapturedClick, in("button", "Edit", protocol.Container{Role: "group", Name: card}), ""))
	}
	var got []string
	for _, s := range r.Steps() {
		name := "<left out>" // a sealed value is never named
		if len(s.Click.In) > 0 {
			name = s.Click.In[0].Name
		}
		got = append(got, name)
	}
	if want := []string{"${{ row.name }}", "AB", "<left out>", "Pune"}; !slices.Equal(got, want) {
		t.Errorf("the cards %q, want %q", got, want)
	}
}

// TestARecordingWithNoRowsFileTakesTheColumnsItsValuesAreBoundTo checks
// that a recording made with no rows file, as one from a chat, whose
// values a person binds to columns, has a draft whose rows input names
// those columns, in the order first used, and plays them for each row.
func TestARecordingWithNoRowsFileTakesTheColumnsItsValuesAreBoundTo(t *testing.T) {
	r := New(nil, nil, nil)
	for _, field := range []string{"Bank", "Amount"} {
		r.Add(protocol.Captured{Kind: protocol.CapturedSet, Target: protocol.Target{Window: "Pay", App: "Bank", Role: "textbox", Name: field},
			Matches: 1, Value: "XB"})
	}
	for step, column := range []string{"bank", "amount"} {
		if err := r.Mark(Mark{Kind: MarkValue, Step: step, Value: "${{ row." + column + " }}"}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := r.Finish("Pay", "linux")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatal(err)
	}
	if in := w.RowsInput(); in == nil || !slices.Equal(in.Columns, []string{"bank", "amount"}) {
		t.Errorf("the rows input %+v, want the columns bank and amount:\n%s", in, d.Text)
	}
	if len(r.Columns()) != 0 {
		t.Errorf("the recording's columns %q, want none: it had no rows file", r.Columns())
	}
}
