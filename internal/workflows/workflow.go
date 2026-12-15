// The workflow file's model, and reading one.

// Package workflows reads a workflow file: the steps of a recorded business
// process, the inputs a session gives it, and the rules a file must keep
// before it is played. It binds a session's values and rows to a workflow,
// turning sealed values into references, and fills the expressions in a
// step's values. It knows nothing of HTTP, SQL or the driver.
package workflows

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// Workflow is one workflow file.
type Workflow struct {
	Name        string `yaml:"name,omitempty"`
	Description string `yaml:"description,omitempty"`
	// System is the system the workflow was recorded on, and the only one
	// it plays on: "windows", "darwin" or "linux". Apps, windows and keys
	// differ from one system to another.
	System        string        `yaml:"system,omitempty"`
	Inputs        []Input       `yaml:"inputs,omitempty"`
	ErrorHandling ErrorHandling `yaml:"error_handling,omitempty"`
	Limits        Limits        `yaml:"limits,omitempty"`
	Steps         []Step        `yaml:"steps,omitempty"`
}

// The types of input.
const (
	// TypeText is a value the model may see.
	TypeText = "text"
	// TypeSealed is a sealed value: given with the session, and seen
	// everywhere but on the computer only as its reference.
	TypeSealed = "sealed"
	// TypeRows is the rows a for_each plays, one at a time.
	TypeRows = "rows"
)

// Input is a value, or the rows, a session gives the workflow.
type Input struct {
	Name string `yaml:"name,omitempty"`
	Type string `yaml:"type,omitempty"`
	// Default is a text input's value when the session gives none; nil
	// when it has none, so the session must give one.
	Default *string `yaml:"default,omitempty"`
	// Columns are a rows input's columns; SealedColumns those among them
	// whose cells are sealed values.
	Columns       []string `yaml:"columns,omitempty"`
	SealedColumns []string `yaml:"sealed_columns,omitempty"`
}

// ErrorHandling says what a step that fails does to its row.
type ErrorHandling struct {
	// OnStepFailure is "abort" (the session stops, the default) or "skip"
	// (the row fails and the next one plays).
	OnStepFailure string `yaml:"on_step_failure,omitempty"`
}

// Limits bound a session. A limit left out, or 0, is left to the runner.
type Limits struct {
	MaxSteps   int `yaml:"max_steps,omitempty"`
	MaxMinutes int `yaml:"max_minutes,omitempty"`
}

// Step is one step: an id, what it does in words, and exactly one of its
// blocks (Open to If). Expect and After are what must hold before and after
// a step that may submit or send; Timeout is how long the step waits.
type Step struct {
	ID     string `yaml:"id,omitempty"`
	Action string `yaml:"action,omitempty"`
	// Guide is a short note for whoever takes the step: a person reading
	// the workflow, or the agent when the screen differs.
	Guide string `yaml:"guide,omitempty"`

	Open    *Open    `yaml:"open,omitempty"`
	Find    *Find    `yaml:"find,omitempty"`
	Set     *Set     `yaml:"set,omitempty"`
	Click   *Click   `yaml:"click,omitempty"`
	Press   *Press   `yaml:"press,omitempty"`
	WaitFor *WaitFor `yaml:"wait_for,omitempty"`
	// Hover points the pointer at an element and leaves it there, as a
	// person rests it on a menu or a card to make what is pressed next
	// show.
	Hover *Target `yaml:"hover,omitempty"`
	// Excel acts in a workbook open in Excel, through Excel's own
	// automation (ADR 0018).
	Excel   *Excel   `yaml:"excel,omitempty"`
	ForEach *ForEach `yaml:"for_each,omitempty"`
	If      *If      `yaml:"if,omitempty"`

	Expect []Check `yaml:"expect,omitempty"`
	After  []Check `yaml:"after,omitempty"`
	// Timeout is a duration such as "30s"; "" for the runner's own.
	Timeout string `yaml:"timeout,omitempty"`
	// Retry looks for the step's target again while it is not on the
	// screen, as a popup slow to open shows a moment later. Nothing is
	// done twice: a step that acted is never played again.
	Retry *Retry `yaml:"retry,omitempty"`
}

// Retry is how many more times a step looks for its target, and how long
// it waits between two looks, such as "2s".
type Retry struct {
	Times int    `yaml:"times,omitempty"`
	Every string `yaml:"every,omitempty"`
}

// Target is an element, or a window, by what a person sees, never by a
// point on the screen.
type Target struct {
	// Window is part of the window's title, App part of its app's name.
	Window string `yaml:"window,omitempty"`
	App    string `yaml:"app,omitempty"`
	// Site is the site of the browser page the target is in: its scheme,
	// host and port, "https://pay.example.com", or an input whose address
	// is on it, "${{ inputs.start_page }}", so a run on a test system's
	// address types there. A recording names it on a set of a sealed
	// value. The target is then played only in the one window whose page
	// is on that site: a page of another site titled alike, as a "Sign in"
	// page anywhere, never gets the value.
	Site string `yaml:"site,omitempty"`
	// In are the containers the element sits in, outermost first, each by
	// its role or name as a person would say it: the Results table in
	// the "Search and Select: Bank Name" popup, never a place on screen.
	In   []Container `yaml:"in,omitempty"`
	Role string      `yaml:"role,omitempty"`
	Name string      `yaml:"name,omitempty"`
	// Row keeps to the elements of the row (of a table, a list or a tree)
	// that shows every one of these texts, such as a record's key values.
	Row []string `yaml:"row,omitempty"`
	// Nth picks one of several elements that match, from 1.
	Nth int `yaml:"nth,omitempty"`
	// ID is the name the app's own code gives the element, as a web
	// page's HTML id. Among several elements alike by everything above,
	// the one with this id is meant; an id none has, as once the page
	// changed, is left aside.
	ID string `yaml:"id,omitempty"`
	// Label, Placeholder, Text and Near are other ways to find the
	// element when its role and name, with its id, find none or several:
	// the words of the label beside it, the hint it shows while empty, its
	// own words, and the words of the elements nearest to it, nearest
	// first. Each is tried in turn, and must find exactly one.
	Label       string   `yaml:"label,omitempty"`
	Placeholder string   `yaml:"placeholder,omitempty"`
	Text        string   `yaml:"text,omitempty"`
	Near        []string `yaml:"near,omitempty"`
	// Via is the element the person pressed for this one, in its window,
	// as the label of a box a styled form hides under it: a run presses
	// it when a click on the element itself does not take.
	Via *Target `yaml:"via,omitempty"`
}

// SiteOf is the site of a web page's address: its scheme, host and port,
// in lower case, as "https://pay.example.com" of
// "https://Pay.Example.com/login". An address that is not of a web page,
// or names no host, as "about:blank" or "pay.example.com/login", has
// none: "".
func SiteOf(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}

// Container is an element a target sits in, by its role, its name or both.
type Container struct {
	Role string `yaml:"role,omitempty"`
	Name string `yaml:"name,omitempty"`
}

// Open starts an app, or brings its window up, by its name or its launch
// path, with any URLs it should open.
type Open struct {
	App  string   `yaml:"app,omitempty"`
	Path string   `yaml:"path,omitempty"`
	URLs []string `yaml:"urls,omitempty"`
}

// Find finds an element and may keep its value under a name, which later
// steps read as captured.<name>.
type Find struct {
	Target  `yaml:",inline"`
	Capture string `yaml:"capture,omitempty"`
}

// The ways a set puts its value in.
const (
	// ByValue puts the value in through accessibility; the default.
	ByValue = "value"
	// ByKeys types the value as keystrokes.
	ByKeys = "keys"
	// ByEnd types the value as keystrokes at the end of what the field
	// holds, keeping it and its formatting, as text added to a rich-text
	// editor; a line break is a new line.
	ByEnd = "end"
	// ByPath puts a whole path in an Open or Save dialog, the window the
	// target names, and confirms it. A browser may send the file at once,
	// so it may carry after checks.
	ByPath = "path"
)

// Set puts a value in a field.
type Set struct {
	Target `yaml:",inline"`
	Value  string `yaml:"value,omitempty"`
	By     string `yaml:"by,omitempty"`
}

// Click clicks an element: once with the left button unless it says
// otherwise.
type Click struct {
	Target `yaml:",inline"`
	Button string `yaml:"button,omitempty"`
	Count  int    `yaml:"count,omitempty"`
}

// Press presses keys, such as "enter" or "ctrl+s", in a window, or in an
// element of it when the target names one.
type Press struct {
	Target `yaml:",inline"`
	Keys   string `yaml:"keys,omitempty"`
}

// WaitFor waits for a window or an element to show, or, with Gone, to be
// gone.
type WaitFor struct {
	Target `yaml:",inline"`
	Gone   bool `yaml:"gone,omitempty"`
}

// ForEach plays its steps once for each row of the rows input it names.
type ForEach struct {
	Rows string `yaml:"rows,omitempty"`
	// Restart is RestartEachRow when every row starts where the first
	// did: the workflow's open steps before the for_each play again before
	// each row after the first, as a row that ends on another screen than
	// it starts on needs. Left out, only a row that failed or was left is
	// followed by them.
	Restart string `yaml:"restart,omitempty"`
	Steps   []Step `yaml:"steps,omitempty"`
}

// RestartEachRow is a for_each's restart that starts every row where the
// first did.
const RestartEachRow = "each_row"

// If plays Then when its condition holds, and Else otherwise. Its
// condition is one of When and Shows.
type If struct {
	// When is a condition on the session's values, such as
	// "${{ row.amount > 10000 }}".
	When string `yaml:"when,omitempty"`
	// Shows is a condition on the screen, such as a search's results
	// showing the row's account: it holds when the element shows within
	// the step's timeout, or, with Gone, when it does not.
	Shows *Shown `yaml:"shows,omitempty"`
	Then  []Step `yaml:"then,omitempty"`
	Else  []Step `yaml:"else,omitempty"`
}

// Shown is an element an if looks for on the screen.
type Shown struct {
	Target `yaml:",inline"`
	Gone   bool `yaml:"gone,omitempty"`
}

// Check is an element that must be there, showing Value when it is given,
// and ticked or not when Checked is given. A check that names no window and
// no app is in its step's.
type Check struct {
	Target  `yaml:",inline"`
	Value   *string `yaml:"value,omitempty"`
	Checked *bool   `yaml:"checked,omitempty"`
}

// Parse reads a workflow file and checks it against every rule. The file
// is read strictly: a field the format does not have, or one given twice,
// is refused, and so is a text out of quotes that YAML reads as another
// value than written (012345 as 5349). A file that cannot be read gives
// one problem, where reading stopped; one that can is checked in full, and
// the error lists every rule it breaks. Problems gives them one by one.
func Parse(text []byte) (*Workflow, error) {
	if p := unplain(text); p != nil {
		return nil, problems{*p}
	}
	var w Workflow
	if err := yaml.UnmarshalWithOptions(text, &w, yaml.DisallowUnknownField()); err != nil {
		return nil, problems{decodeProblem(err)}
	}
	if found := append(retyped(text), validate(&w)...); len(found) > 0 {
		return nil, placed(found, text)
	}
	return &w, nil
}

// Secrets names the secrets the workflow's steps refer to, each once, in
// order: the session must list them, so Comm Head reads them from the
// vault.
func (w *Workflow) Secrets() []string {
	var names []string
	walk(w.Steps, "steps", "", func(_ string, s *Step, _ string) {
		for _, t := range s.texts() {
			names = append(names, referencesIn(t.text)...)
		}
	})
	slices.Sort(names)
	return slices.Compact(names)
}

// walk visits every step, depth first, with its path in the file, such as
// "steps[3].for_each.steps[1]" or "steps[4].if.else[0]", and the path of
// the for_each it is inside, such as "steps[3]"; "" outside one.
func walk(list []Step, base, forEach string, visit func(path string, s *Step, forEach string)) {
	for i := range list {
		s := &list[i]
		path := fmt.Sprintf("%s[%d]", base, i)
		visit(path, s, forEach)
		if s.ForEach != nil {
			walk(s.ForEach.Steps, path+".for_each.steps", path, visit)
		}
		if s.If != nil {
			walk(s.If.Then, path+".if.then", forEach, visit)
			walk(s.If.Else, path+".if.else", forEach, visit)
		}
	}
}

// blocks names the blocks a step has, in the format's order.
func (s *Step) blocks() []string {
	var names []string
	for _, b := range []struct {
		name string
		has  bool
	}{
		{"open", s.Open != nil}, {"find", s.Find != nil}, {"set", s.Set != nil},
		{"click", s.Click != nil}, {"press", s.Press != nil}, {"wait_for", s.WaitFor != nil}, {"hover", s.Hover != nil},
		{"excel", s.Excel != nil}, {"for_each", s.ForEach != nil}, {"if", s.If != nil},
	} {
		if b.has {
			names = append(names, b.name)
		}
	}
	return names
}

// stepText is a text of a step that may hold expressions and references,
// with where it is in the step, such as ".set.value".
type stepText struct {
	at, text string
}

// texts returns the step's own texts that may hold expressions and
// references, those that are not blank: its targets', its values and its
// checks'. An if's condition is apart, as it is a whole expression.
func (s *Step) texts() []stepText {
	var out []stepText
	add := func(at, text string) {
		if text != "" {
			out = append(out, stepText{at, text})
		}
	}
	target := func(at string, t Target) {
		add(at+".window", t.Window)
		add(at+".app", t.App)
		add(at+".site", t.Site)
		for i, c := range t.In {
			add(fmt.Sprintf("%s.in[%d].role", at, i), c.Role)
			add(fmt.Sprintf("%s.in[%d].name", at, i), c.Name)
		}
		add(at+".role", t.Role)
		add(at+".name", t.Name)
		for i, text := range t.Row {
			add(fmt.Sprintf("%s.row[%d]", at, i), text)
		}
		add(at+".label", t.Label)
		add(at+".placeholder", t.Placeholder)
		add(at+".text", t.Text)
		for i, text := range t.Near {
			add(fmt.Sprintf("%s.near[%d]", at, i), text)
		}
		if v := t.Via; v != nil {
			add(at+".via.role", v.Role)
			add(at+".via.name", v.Name)
			add(at+".via.label", v.Label)
			add(at+".via.text", v.Text)
		}
	}
	checks := func(at string, list []Check) {
		for i, c := range list {
			where := fmt.Sprintf("%s[%d]", at, i)
			target(where, c.Target)
			if c.Value != nil {
				add(where+".value", *c.Value)
			}
		}
	}
	if o := s.Open; o != nil {
		add(".open.app", o.App)
		add(".open.path", o.Path)
		for i, u := range o.URLs {
			add(fmt.Sprintf(".open.urls[%d]", i), u)
		}
	}
	if s.Find != nil {
		target(".find", s.Find.Target)
	}
	if s.Set != nil {
		target(".set", s.Set.Target)
		add(".set.value", s.Set.Value)
	}
	if s.Click != nil {
		target(".click", s.Click.Target)
	}
	if s.Press != nil {
		target(".press", s.Press.Target)
	}
	if s.If != nil && s.If.Shows != nil {
		target(".if.shows", s.If.Shows.Target)
	}
	if s.WaitFor != nil {
		target(".wait_for", s.WaitFor.Target)
	}
	if s.Hover != nil {
		target(".hover", *s.Hover)
	}
	if s.Excel != nil {
		excelTexts(s.Excel, add)
	}
	checks(".expect", s.Expect)
	checks(".after", s.After)
	return out
}

// ReadsRow reports whether one of step s's own texts, or its if's
// condition, reads a row's value, as ${{ row.bank }} or row.amount > 0
// does; the steps inside its blocks are not its own.
func (s *Step) ReadsRow() bool {
	return len(s.rowColumns()) > 0
}

// rowColumns are the row's columns step s's own texts and its if's
// condition read, in order, once for each time read.
func (s *Step) rowColumns() []string {
	var inners []string
	for _, t := range s.texts() {
		in, _ := expressionsIn(t.text)
		inners = append(inners, in...)
	}
	if s.If != nil && !blank(s.If.When) {
		inners = append(inners, bare(s.If.When))
	}
	var columns []string
	for _, inner := range inners {
		sides := []string{inner}
		if lhs, _, rhs, ok := splitComparison(inner); ok {
			sides = []string{lhs, rhs}
		}
		for _, side := range sides {
			if root, name, _ := strings.Cut(strings.TrimSpace(side), "."); root == "row" {
				columns = append(columns, name)
			}
		}
	}
	return columns
}

// RowColumns are the columns of the row that steps read, the steps inside
// their blocks among them, each once, in the order first read: the columns
// a rows input needs for them, when no rows file named its own.
func RowColumns(steps []Step) []string {
	var columns []string
	var walk func(steps []Step)
	walk = func(steps []Step) {
		for i := range steps {
			s := &steps[i]
			for _, c := range s.rowColumns() {
				if !slices.Contains(columns, c) {
					columns = append(columns, c)
				}
			}
			if s.ForEach != nil {
				walk(s.ForEach.Steps)
			}
			if s.If != nil {
				walk(s.If.Then)
				walk(s.If.Else)
			}
		}
	}
	walk(steps)
	return columns
}

// Around gives up to n of the workflow's steps that act before the step
// with id, in the order they play, and up to n after it: the recorded
// steps an agent that takes that step over reads, so it knows what was
// done before and what is still to come. A for_each is left out and its
// steps taken in; so is an if the step is in, of whose steps only the
// branch holding the step is taken in, as a run that plays this branch
// never plays the other. An if the step is not in is given as itself, its
// steps left out, as either branch may have played. Both are nil when no
// step that acts has id.
func (w *Workflow) Around(id string, n int) (before, after []Step) {
	var acts []Step
	at := -1
	var visit func(list []Step)
	visit = func(list []Step) {
		for _, s := range list {
			switch {
			case s.ForEach != nil:
				visit(s.ForEach.Steps)
			case s.If != nil && HasStep(s.If.Then, id):
				visit(s.If.Then)
			case s.If != nil && HasStep(s.If.Else, id):
				visit(s.If.Else)
			default:
				if s.ID == id && s.If == nil {
					at = len(acts)
				}
				acts = append(acts, s)
			}
		}
	}
	visit(w.Steps)
	if at < 0 {
		return nil, nil
	}
	return acts[max(0, at-n):at], acts[at+1 : min(len(acts), at+1+n)]
}

// HasStep reports whether one of steps, or a step inside one, as in a
// for_each or an if, has id.
func HasStep(steps []Step, id string) bool {
	for i := range steps {
		s := &steps[i]
		switch {
		case s.ID == id:
			return true
		case s.ForEach != nil && HasStep(s.ForEach.Steps, id):
			return true
		case s.If != nil && (HasStep(s.If.Then, id) || HasStep(s.If.Else, id)):
			return true
		}
	}
	return false
}

// RowsInput returns the workflow's rows input, or nil when it has none.
func (w *Workflow) RowsInput() *Input {
	i := slices.IndexFunc(w.Inputs, func(in Input) bool { return in.Type == TypeRows })
	if i < 0 {
		return nil
	}
	return &w.Inputs[i]
}

// input returns the input named name, or nil.
func (w *Workflow) input(name string) *Input {
	i := slices.IndexFunc(w.Inputs, func(in Input) bool { return in.Name == name })
	if i < 0 {
		return nil
	}
	return &w.Inputs[i]
}
