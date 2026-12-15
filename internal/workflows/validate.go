// The rules a workflow file keeps, checked once it has been read.

package workflows

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxChecks is the most checks a click or press may carry in expect.
	// Each is a read of the screen, and the driver keeps only its last 16
	// reads, the action's own among them.
	maxChecks = 15
	// maxWait is the longest a step may wait.
	maxWait = 10 * time.Minute
	// maxRetries is the most times a step may look for its target again.
	maxRetries = 10
	// maxGuide is the most characters a step's guide may have.
	maxGuide = 1000
)

var (
	// idRule is the rule for a step's id.
	idRule = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	// columnRule is the rule for a column's name. It is 10 characters
	// shorter than a name, so a sealed cell's reference, the column, "_"
	// and the row's number, stays within a name's 40.
	columnRule = regexp.MustCompile(`^[a-z][a-z0-9_]{0,29}$`)
)

// validation gathers a workflow's problems as its rules are checked.
type validation struct {
	w     *Workflow
	found problems
	// ids maps each step id to the path of the first step that has it.
	ids map[string]string
	// captures maps each name a find step captures a value under to every
	// step that captures it.
	captures map[string][]capture
}

// capture is a find step that captures a value: its path, and the path of
// the for_each it is inside, "" outside one.
type capture struct {
	at, forEach string
}

// validate checks w against every rule and returns its problems, without
// their lines.
func validate(w *Workflow) problems {
	v := &validation{w: w, ids: map[string]string{}, captures: map[string][]capture{}}
	v.top()
	v.inputs()
	walk(w.Steps, "steps", "", func(path string, s *Step, forEach string) {
		if s.Find != nil && s.Find.Capture != "" {
			v.captures[s.Find.Capture] = append(v.captures[s.Find.Capture], capture{path, forEach})
		}
	})
	walk(w.Steps, "steps", "", v.step)
	return v.found
}

// bad notes a problem at path, in the step with id.
func (v *validation) bad(path, id, format string, args ...any) {
	v.found = append(v.found, Problem{Path: path, ID: id, Message: fmt.Sprintf(format, args...)})
}

// top checks the fields at the top of the file.
func (v *validation) top() {
	w := v.w
	if blank(w.Name) {
		v.bad("name", "", "the workflow has no name")
	}
	switch w.System {
	case "windows", "darwin", "linux":
	case "":
		v.bad("system", "", "no system: a workflow plays only on the system it was recorded on: windows, darwin or linux")
	default:
		v.bad("system", "", "system %q: use windows, darwin or linux", w.System)
	}
	if f := w.ErrorHandling.OnStepFailure; f != "" && f != "abort" && f != "skip" {
		v.bad("error_handling.on_step_failure", "", "%q: use abort or skip", f)
	}
	if w.Limits.MaxSteps < 0 {
		v.bad("limits.max_steps", "", "max_steps cannot be below 0")
	}
	if w.Limits.MaxMinutes < 0 {
		v.bad("limits.max_minutes", "", "max_minutes cannot be below 0")
	}
	if len(w.Steps) == 0 {
		v.bad("steps", "", "no steps")
	}
}

// inputs checks each input: its name, its type, and what only some types
// may have.
func (v *validation) inputs() {
	rows := 0
	for i, in := range v.w.Inputs {
		at := fmt.Sprintf("inputs[%d]", i)
		switch {
		case in.Name == "":
			v.bad(at+".name", "", "no name")
		case !nameRule.MatchString(in.Name):
			v.bad(at+".name", "", "name %q: use lower-case letters, digits and _, starting with a letter, at most 40", in.Name)
		case slices.IndexFunc(v.w.Inputs, func(other Input) bool { return other.Name == in.Name }) < i:
			v.bad(at+".name", "", "the input %q is declared twice", in.Name)
		}
		switch in.Type {
		case TypeText:
		case TypeSealed:
			if in.Default != nil {
				v.bad(at+".default", "", "a sealed input has no default: its value would sit in the file")
			}
			if column := v.cellNamed(in.Name); column != "" {
				v.bad(at+".name", "", "⟪%s⟫ also names a cell of the sealed column %s: rename the input", in.Name, column)
			}
		case TypeRows:
			if rows++; rows > 1 {
				v.bad(at, "", "a workflow has at most one rows input")
			}
			if in.Default != nil {
				v.bad(at+".default", "", "a rows input has no default")
			}
			v.columns(at, in)
		case "":
			v.bad(at+".type", "", "no type: use text, sealed or rows")
		default:
			v.bad(at+".type", "", "type %q: use text, sealed or rows", in.Type)
		}
		if in.Type != TypeRows && (len(in.Columns) > 0 || len(in.SealedColumns) > 0) {
			v.bad(at, "", "only a rows input has columns")
		}
	}
}

// columns checks a rows input's columns, and that its sealed columns are
// among them.
func (v *validation) columns(at string, in Input) {
	if len(in.Columns) == 0 {
		v.bad(at+".columns", "", "no columns: name the columns each row has")
	}
	for i, c := range in.Columns {
		where := fmt.Sprintf("%s.columns[%d]", at, i)
		switch {
		case !columnRule.MatchString(c):
			v.bad(where, "", "column %q: use lower-case letters, digits and _, starting with a letter, at most 30", c)
		case slices.Index(in.Columns, c) < i:
			v.bad(where, "", "the column %q is named twice", c)
		}
	}
	for i, c := range in.SealedColumns {
		where := fmt.Sprintf("%s.sealed_columns[%d]", at, i)
		switch {
		case !slices.Contains(in.Columns, c):
			v.bad(where, "", "%q is not one of the columns", c)
		case slices.Index(in.SealedColumns, c) < i:
			v.bad(where, "", "%q is named twice", c)
		}
	}
}

// cellNamed returns the sealed column one of whose cells' references
// would be ⟪name⟫, such as account_number for account_number_2; "" when
// none would. A sealed input of that name would be mistaken for the cell.
func (v *validation) cellNamed(name string) string {
	in := v.w.RowsInput()
	if in == nil {
		return ""
	}
	for _, c := range in.SealedColumns {
		n, ok := strings.CutPrefix(name, c+"_")
		if ok && n != "" && n[0] != '0' && strings.Trim(n, "0123456789") == "" {
			return c
		}
	}
	return ""
}

// step checks one step at path, inside the for_each at forEach, or outside
// one when forEach is "".
func (v *validation) step(path string, s *Step, forEach string) {
	id := s.ID
	bad := func(at, format string, args ...any) { v.bad(path+at, id, format, args...) }
	switch first, taken := v.ids[s.ID]; {
	case s.ID == "":
		bad(".id", "no id")
	case !idRule.MatchString(s.ID):
		bad(".id", "id %q: use lower-case letters, digits, - and _, starting with a letter, at most 64", s.ID)
	case taken:
		bad(".id", "the id %q is also the id of %s", s.ID, first)
	default:
		v.ids[s.ID] = path
	}
	if blank(s.Action) {
		bad(".action", "no action: say what the step does")
	}
	if utf8.RuneCountInString(s.Guide) > maxGuide {
		bad(".guide", "at most %d characters", maxGuide)
	}
	switch blocks := s.blocks(); len(blocks) {
	case 0:
		bad("", "the step does nothing: give it one of open, find, set, click, press, wait_for, hover, excel, for_each or if")
	case 1:
	default:
		bad("", "a step does one thing, not %s", strings.Join(blocks, " and "))
	}
	v.blocks(path, s, forEach)
	v.checksAround(path, s)
	for _, t := range s.texts() {
		v.expressions(path+t.at, id, t.text, forEach)
		known := len(v.found)
		v.references(path+t.at, id, t.text)
		if len(v.found) == known && !sealedGoes(s, t.at) && v.w.NamesSealed(t.text) {
			bad(t.at, "a sealed value goes only into a field, as a set's value not by path, or into a check's value")
		}
	}
	if s.If != nil && !blank(s.If.When) {
		v.expressions(path+".if.when", id, "${{ "+bare(s.If.When)+" }}", forEach)
	}
}

// blocks checks what each of a step's blocks needs.
func (v *validation) blocks(path string, s *Step, forEach string) {
	id := s.ID
	bad := func(at, format string, args ...any) { v.bad(path+at, id, format, args...) }
	if o := s.Open; o != nil && blank(o.App) && blank(o.Path) {
		bad(".open", "name the app or its path")
	}
	if f := s.Find; f != nil {
		v.target(path+".find", id, f.Target, true)
		if f.Capture != "" && !nameRule.MatchString(f.Capture) {
			bad(".find.capture", "capture %q: use lower-case letters, digits and _, starting with a letter, at most 40", f.Capture)
		}
	}
	if set := s.Set; set != nil {
		// By path names the dialog's window, not an element in it.
		v.target(path+".set", id, set.Target, set.By != ByPath)
		switch set.By {
		case "", ByValue:
		case ByKeys, ByPath, ByEnd:
			if set.Value == "" {
				bad(".set.value", "by %s needs a value", set.By)
			}
		default:
			bad(".set.by", "by %q: use value, keys, end or path", set.By)
		}
		if v.mixesSealed(set.Value) {
			bad(".set.value", "a sealed value goes in a field alone, never beside other text")
		}
	}
	if c := s.Click; c != nil {
		v.target(path+".click", id, c.Target, true)
		if c.Button != "" && c.Button != "left" && c.Button != "right" && c.Button != "middle" {
			bad(".click.button", "button %q: use left, right or middle", c.Button)
		}
		if c.Count < 0 || c.Count > 3 {
			bad(".click.count", "count is 1, 2 or 3")
		}
	}
	if p := s.Press; p != nil {
		v.target(path+".press", id, p.Target, false)
		if blank(p.Keys) {
			bad(".press.keys", "no keys: name the keys to press, such as enter or ctrl+s")
		}
	}
	if wf := s.WaitFor; wf != nil {
		v.target(path+".wait_for", id, wf.Target, false)
	}
	if s.Hover != nil {
		v.target(path+".hover", id, *s.Hover, true)
	}
	if s.Excel != nil {
		v.excel(path, id, s.Excel)
	}
	if fe := s.ForEach; fe != nil {
		if forEach != "" {
			bad(".for_each", "a for_each may not hold another")
		}
		switch rows := v.w.RowsInput(); {
		case rows == nil:
			bad(".for_each.rows", "the workflow has no rows input")
		case fe.Rows != rows.Name:
			bad(".for_each.rows", "%q is not the rows input, %s", fe.Rows, rows.Name)
		}
		if len(fe.Steps) == 0 {
			bad(".for_each.steps", "no steps")
		}
		if fe.Restart != "" && fe.Restart != RestartEachRow {
			bad(".for_each.restart", "restart %q: use %s, or leave it out", fe.Restart, RestartEachRow)
		}
	}
	if c := s.If; c != nil {
		switch {
		case blank(c.When) && c.Shows == nil:
			bad(".if", "no condition: give when, on the session's values, or shows, on the screen")
		case !blank(c.When) && c.Shows != nil:
			bad(".if", "one condition: when, on the session's values, or shows, on the screen, not both")
		case c.Shows != nil:
			v.target(path+".if.shows", id, c.Shows.Target, true)
		}
		if len(c.Then) == 0 {
			bad(".if.then", "no steps")
		}
	}
}

// checksAround checks a step's expect, after and timeout, and that each
// belongs to the step.
func (v *validation) checksAround(path string, s *Step) {
	id := s.ID
	bad := func(at, format string, args ...any) { v.bad(path+at, id, format, args...) }
	mayAct := s.Click != nil || s.Press != nil
	if len(s.Expect) > 0 && !mayAct {
		bad(".expect", "expect belongs to a click or a press")
	}
	if len(s.Expect) > maxChecks {
		bad(".expect", "at most %d checks: each is a read of the screen, and the driver keeps only its last 16", maxChecks)
	}
	if len(s.After) > 0 && !mayAct && (s.Set == nil || s.Set.By != ByPath) {
		bad(".after", "after belongs to a click, a press or a set by path")
	}
	v.checks(path+".expect", id, s.Expect)
	v.checks(path+".after", id, s.After)
	if r := s.Retry; r != nil {
		if d, err := time.ParseDuration(r.Every); r.Times < 1 || r.Times > maxRetries || err != nil || d <= 0 || d > time.Minute {
			bad(".retry", "retry: times from 1 to %d, every a duration such as 2s, at most 1m: not %d and %q", maxRetries, r.Times, r.Every)
		}
		if s.Find == nil && s.Set == nil && s.Click == nil && s.Press == nil && s.Hover == nil {
			bad(".retry", "retry belongs to a find, a set, a click, a press or a hover")
		}
	}
	if s.Timeout != "" {
		if d, err := time.ParseDuration(s.Timeout); err != nil || d <= 0 || d > maxWait {
			bad(".timeout", "timeout %q: a duration such as 30s, at most 10 minutes", s.Timeout)
		}
		if s.WaitFor == nil && len(s.After) == 0 && (s.If == nil || s.If.Shows == nil) && (s.Excel == nil || s.Excel.Do != ExcelWaitLoaded) {
			bad(".timeout", "timeout belongs to a wait_for, an if on the screen, an excel wait_loaded, or a step with after checks")
		}
	}
}

// target checks a block's target at path: it names its window or app, and,
// when it is an element, the element by its role or name.
func (v *validation) target(at, id string, t Target, element bool) {
	if blank(t.Window) && blank(t.App) {
		v.bad(at, id, "name the window (part of its title) or its app")
	}
	if element && blank(t.Role) && blank(t.Name) {
		v.bad(at, id, "name the element by its role, its name or both")
	}
	if t.Site != "" && !strings.Contains(t.Site, "${{") && SiteOf(t.Site) != strings.ToLower(strings.TrimSpace(t.Site)) {
		v.bad(at+".site", id, "site %q: a site is a page's scheme, host and port, such as https://pay.example.com", t.Site)
	}
	for i, c := range t.In {
		if blank(c.Role) && blank(c.Name) {
			v.bad(fmt.Sprintf("%s.in[%d]", at, i), id, "a container is named by its role, its name or both")
		}
	}
	if !element && len(t.Row) > 0 && blank(t.Role) && blank(t.Name) {
		v.bad(at+".row", id, "a row keeps to an element in it: name the element by its role, its name or both")
	}
	if t.Via != nil && blank(t.Via.Role) && blank(t.Via.Name) {
		v.bad(at+".via", id, "name the element pressed for it by its role, its name or both")
	}
	v.rowAndNth(at, id, t)
}

// checks checks each check of a list at path. A check may leave out its
// window and app, which are then its step's.
func (v *validation) checks(at, id string, list []Check) {
	for i, c := range list {
		where := fmt.Sprintf("%s[%d]", at, i)
		if blank(c.Role) && blank(c.Name) {
			v.bad(where, id, "name the element by its role, its name or both")
		}
		v.rowAndNth(where, id, c.Target)
	}
}

// rowAndNth checks a target's row and nth.
func (v *validation) rowAndNth(at, id string, t Target) {
	for i, text := range t.Row {
		if blank(text) {
			v.bad(fmt.Sprintf("%s.row[%d]", at, i), id, "blank: each is a text the row shows")
		}
	}
	if t.Nth < 0 {
		v.bad(at+".nth", id, "nth counts from 1")
	}
}

// expressions checks each ${{ }} in text: closed, and naming only values a
// session has where the step is, inside the for_each at forEach or outside
// one. It notes the first problem alone.
func (v *validation) expressions(at, id, text, forEach string) {
	inners, closed := expressionsIn(text)
	if !closed {
		v.bad(at, id, "an expression's ${{ is not closed with }}")
		return
	}
	for _, inner := range inners {
		sides := []string{inner}
		lhs, _, rhs, compared := splitComparison(inner)
		if compared {
			sides = []string{lhs, rhs}
		}
		for _, side := range sides {
			if msg := v.side(strings.TrimSpace(side), forEach, compared); msg != "" {
				v.bad(at, id, "%s", msg)
				return
			}
		}
	}
}

// side says what is wrong with one side of an expression, or "": a literal,
// or a path to an input, a row's column inside a for_each, or a value a
// step captures. A sealed value is never compared: the runner holds only
// its reference, so the comparison would judge the reference.
//
// A value captured inside a for_each is read only inside that for_each.
// The runner gives each row its own copy of the captured values, so once
// the for_each is done the row's are gone: a step after it would fail as
// it plays.
func (v *validation) side(side, forEach string, compared bool) string {
	if side == "" {
		return "an expression names nothing"
	}
	if _, ok := literal(side); ok {
		return ""
	}
	root, name, _ := strings.Cut(side, ".")
	switch root {
	case "inputs":
		switch in := v.w.input(name); {
		case in == nil:
			return fmt.Sprintf("%q: there is no input %q", side, name)
		case in.Type == TypeRows:
			return fmt.Sprintf("%q: a rows input is played by a for_each, not read as a value", side)
		}
	case "row":
		rows := v.w.RowsInput()
		switch {
		case forEach == "":
			return fmt.Sprintf("%q: row is only inside a for_each", side)
		case rows == nil || !slices.Contains(rows.Columns, name):
			return fmt.Sprintf("%q: the rows input has no column %q", side, name)
		}
	case "captured":
		list := v.captures[name]
		switch {
		case len(list) == 0:
			return fmt.Sprintf("%q: no step captures %s", side, name)
		case !slices.ContainsFunc(list, func(c capture) bool { return c.forEach == "" || c.forEach == forEach }):
			return fmt.Sprintf("%q: %s is captured inside a for_each, at %s, and has no value outside it", side, name, list[0].at)
		}
	default:
		return fmt.Sprintf("%q: name a value as inputs.<name>, row.<column> or captured.<name>", side)
	}
	if compared && v.w.sealedPath(side) {
		return fmt.Sprintf("%q: a sealed value cannot be compared, as the runner holds only its reference", side)
	}
	return ""
}

// ModelKey is the name of the vault's secret that holds the key of the
// model service connector, such as "openai-api-key" for "openai", which
// Comm Head reads for the agent.
func ModelKey(connector string) string {
	return connector + "-api-key"
}

// modelKeyRule matches a name ModelKey gives. No workflow may name such a
// secret, so no step can type a model's key where a page or a person
// could read it; a workflow that types some other service's key names its
// secret another way, such as "erp-key".
var modelKeyRule = regexp.MustCompile(`^[a-z0-9]{1,32}-api-key$`)

// checkValue matches where a check's value sits in a step, as texts gives
// it: ".expect[0].value", ".after[2].value".
var checkValue = regexp.MustCompile(`^\.(expect|after)\[[0-9]+\]\.value$`)

// sealedGoes reports whether a sealed value may sit at at, a text's place
// in step s: a set's value, which the runner types into the field, unless
// the set puts a file's path; and a check's value, which is only compared.
// Anywhere else, as a page to open, a program to start or an element's
// name, the value would go where the step's author chose, not into a
// field.
func sealedGoes(s *Step, at string) bool {
	if at == ".set.value" {
		return s.Set.By != ByPath
	}
	return checkValue.MatchString(at)
}

// NamesSealed reports whether text names a sealed value: a vault secret's
// reference, or an expression naming a sealed input or a sealed column's
// cell.
func (w *Workflow) NamesSealed(text string) bool {
	if len(referencesIn(text)) > 0 {
		return true
	}
	inners, _ := expressionsIn(text)
	for _, inner := range inners {
		lhs, _, rhs, compared := splitComparison(inner)
		if !compared {
			lhs, rhs = inner, ""
		}
		if w.sealedPath(lhs) || w.sealedPath(rhs) {
			return true
		}
	}
	return false
}

// references checks the references in text: each well formed, and each a
// secret's, as a sealed input is written ${{ inputs.name }}. A secret's
// name holds no _, which the vault refuses, so it can never be mistaken for
// a sealed cell's reference either (⟪account_number_2⟫).
func (v *validation) references(at, id, text string) {
	if strings.ContainsAny(referenceRule.ReplaceAllString(text, ""), "⟪⟫") {
		v.bad(at, id, "%q: a reference is ⟪name⟫, the name lower-case letters, digits, _ and -, starting with a letter, at most 40", text)
		return
	}
	for _, name := range referencesIn(text) {
		switch in := v.w.input(name); {
		case modelKeyRule.MatchString(name):
			v.bad(at, id, "⟪%s⟫ is named as the key of the agent's model, which no workflow may name", name)
		case in != nil && in.Type == TypeSealed:
			v.bad(at, id, "⟪%s⟫ is the sealed input %s: write ${{ inputs.%s }}", name, name, name)
		case strings.Contains(name, "_"):
			v.bad(at, id, "⟪%s⟫ names a secret in the vault, whose names hold letters, digits and - only: write ⟪%s⟫",
				name, strings.ReplaceAll(name, "_", "-"))
		}
	}
}

// mixesSealed reports whether a set's value puts a sealed value beside
// other text. The runner holds a sealed value only as its reference, so it
// can read a field back and judge it only when the field holds that value
// alone.
func (v *validation) mixesSealed(value string) bool {
	t := strings.TrimSpace(value)
	if isReference(t) {
		return false
	}
	inners, _ := expressionsIn(t)
	if len(inners) == 1 && strings.HasPrefix(t, "${{") && strings.HasSuffix(t, "}}") {
		return false
	}
	if len(referencesIn(t)) > 0 {
		return true
	}
	return slices.ContainsFunc(inners, v.w.sealedPath)
}

// sealedPath reports whether an expression's path names a sealed value: a
// sealed input, or a cell of a sealed column.
func (w *Workflow) sealedPath(path string) bool {
	root, name, _ := strings.Cut(strings.TrimSpace(path), ".")
	switch root {
	case "inputs":
		in := w.input(name)
		return in != nil && in.Type == TypeSealed
	case "row":
		in := w.RowsInput()
		return in != nil && slices.Contains(in.SealedColumns, name)
	}
	return false
}

// blank reports whether s holds nothing but spaces.
func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}
