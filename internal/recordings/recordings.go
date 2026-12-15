// A recording: a person's actions turned into workflow steps as they are
// captured, the recording panel's controls, and the finish that makes the
// workflow.

// Package recordings turns what a person does once on a computer into a
// workflow. Each action comes already in the runner's terms, the target a
// step carries, and becomes a step at once; the person shapes the steps
// with the recording panel's controls; Finish makes the workflow, with the
// problems to fix before it is saved and the suggestions to accept or
// drop. No model is needed. It knows nothing of HTTP or SQL.
package recordings

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// rowsInput is the name a recording gives the workflow's rows input.
const rowsInput = "rows"

// The recording panel's controls.
const (
	// MarkDelete deletes the step numbered Step.
	MarkDelete = "delete"
	// MarkValue gives the set numbered Step the value Value: a row's
	// column ("${{ row.bank }}"), a vault secret ("⟪ebs-password⟫") or a
	// fixed text.
	MarkValue = "value"
	// MarkNote keeps Value as the next step's guide.
	MarkNote = "note"
	// MarkEachStart and MarkEachEnd hold the steps played for each row.
	MarkEachStart = "each_start"
	MarkEachEnd   = "each_end"
	// MarkIfStart and MarkIfEnd hold the steps played only when If's
	// condition holds.
	MarkIfStart = "if_start"
	MarkIfEnd   = "if_end"
	// MarkWrapIf and MarkWrapEach put the steps numbered Step to Last,
	// already recorded, in an if on If's condition, or in each row's
	// steps: while recording or after.
	MarkWrapIf   = "wrap_if"
	MarkWrapEach = "wrap_each"
	// MarkRemove removes the mark numbered Step, in Marks.
	MarkRemove = "remove_mark"
	// MarkReset drops every step and mark so far, to start again.
	MarkReset = "reset"
	// MarkRestart turns each row's start from the start page on or off,
	// its Value "on" or "off": a person's word over what the draft set by
	// itself.
	MarkRestart = "restart"
	// MarkEachRows turns playing the steps for each row on or off, its
	// Value "on" or "off". Off, the steps play once, with no loop, a row's
	// values given to the run as its inputs; on, the draft marks each
	// row's steps itself again where no mark of a person's does.
	MarkEachRows = "each_rows"
)

// SuggestFindFirst is the suggestion to look a record up before creating
// it, so a row played twice is not created twice.
const SuggestFindFirst = "find_first"

// SuggestRestart is the suggestion to start each row where the first did,
// for rows that end on another screen than they start on.
const SuggestRestart = "restart_each_row"

// Mark is one control of the recording panel.
type Mark struct {
	Kind string
	// Step is the number, from 0, of the step it is about, in Steps; Last
	// is a wrap's last step.
	Step  int
	Last  int
	Value string
	// If is an if mark's condition: its When or its Shows.
	If *workflows.If
}

// Step is one step of a recording: the workflow step, and how many
// elements its target matched when it was captured.
type Step struct {
	workflows.Step
	Matches int
	// launcher is a click in the system's launcher still waiting for the
	// app whose window comes next.
	launcher bool
	// submits is a click that may send or submit.
	submits bool
	// selfNamed is a copy of a text whose name is the very value copied,
	// which differs on each run, so its find cannot find it.
	selfNamed bool
	// readEmpty is a field read empty right after its value was set, its
	// value kept.
	readEmpty bool
	// protected is a password field, whose value no read gives, so a
	// submit checks it is there and never what it holds.
	protected bool
	// chosen is a value picked from a box's list or suggestions, which a
	// box may show otherwise, or clear once picked, so a submit checks the
	// box is there and not what it holds.
	chosen bool
	// app and page are the app the action was in and the address of the
	// browser page it was in, "" outside a page, as in a browser's
	// address bar.
	app, page string
	// hiddenName is an element whose name held a value hidden as a
	// secret, so the step cannot name it by it.
	hiddenName bool
	// behind are the captured actions the step came from, with their
	// evidence, sealed values and secrets hidden.
	behind []protocol.Captured
}

// maxExpect is the most fields a submit checks before it goes.
const maxExpect = 15

// Problem is something to fix in a recording before its workflow is
// saved: the step's id and what is wrong with it.
type Problem struct {
	Step string `json:"step"`
	Text string `json:"text"`
}

// Suggestion is a change the person may accept or drop: its kind, the
// step it is about, and what it would do.
type Suggestion struct {
	Kind string `json:"kind"`
	Step string `json:"step"`
	Text string `json:"text"`
	// column is find it first's: the column whose value the search finds.
	column string
}

// Draft is a finished recording: the workflow file's text, and what to fix
// and what to consider before saving it.
type Draft struct {
	Text        string       `json:"text"`
	Problems    []Problem    `json:"problems"`
	Suggestions []Suggestion `json:"suggestions"`
	// Notes are what the draft set by itself, for the person to know and
	// undo: its kind, the step it is about, and what it did in words.
	Notes []Note `json:"notes"`
}

// Note is something a draft set by itself on clear evidence, which a
// person may turn off: its kind (SuggestRestart), the step that showed
// it, and what it did and why, in words.
type Note struct {
	Kind string `json:"kind"`
	Step string `json:"step"`
	Text string `json:"text"`
}

// entry is one entry of a recording, in order: a step, or a mark that
// holds steps (the start or end of each row, an if or its end).
type entry struct {
	step    *Step
	mark    string
	cond    *workflows.If
	timeout string // an if's: how long it looks for its element
	// auto is a mark the draft set by itself (rowsMarked), no person's.
	auto bool
}

// Recording is one recording, as its actions arrive.
type Recording struct {
	columns []string
	sealed  []string
	sample  map[string]string
	entries []entry
	note    string
	inputs  []workflows.Input
	ids     map[string]int
	// copies are the names each copied value is kept under, by the value,
	// so a field later set to it is set from the find that keeps it.
	copies map[string]string
	// took is the step the action being added became or was merged into.
	took *Step
	// hovering is the pointer's last rest on an element, until the next
	// action says whether it made what that acts on show.
	hovering *protocol.Captured
	// beforeHover is the action captured just before the hover, nil when
	// none was: when it made what the next action acts on show, the
	// hover did not.
	beforeHover *protocol.Captured
	// prev is the action captured last, of any kind: how long the person
	// waited after it is how long a step may need to.
	prev *protocol.Captured
	// restart is a person's or an agent's word that each row starts where
	// the first did (the for_each's restart: each_row), and noRestart a
	// person's that it does not, over what the evidence says (restarts).
	restart, noRestart bool
	// noEach is a person's word that the steps play once, with no loop:
	// the draft then marks no row's steps by itself.
	noEach bool
	// writes are the operations Rewrite applied that are still in force,
	// each with what undoing it needs; writeN numbered the last.
	writes []written
	writeN int
}

// New returns a recording for a workflow over rows with columns, those of
// sealed holding sealed values. sample is the row the person types while
// recording: a value equal to one of its cells is bound to that column.
func New(columns, sealed []string, sample map[string]string) *Recording {
	return &Recording{columns: slices.Clone(columns), sealed: slices.Clone(sealed), sample: sample, ids: map[string]int{}, copies: map[string]string{}}
}

// Start returns a recording for a workflow over rows whose file has the
// header cells header, as a person writes them ("Name", "E-mail Address").
// Each cell becomes its column's name (workflows.ColumnNames); sealed
// names the cells whose values are sealed, and sample is the row the
// person types, by cell, each either as written or as named already, as
// the page sends them. A header the names refuse (a cell giving no name a
// column takes, two giving one), and a sealed or sample cell it has not,
// are refused, naming them.
func Start(header, sealed []string, sample map[string]string) (*Recording, error) {
	columns, err := workflows.ColumnNames(header)
	if err != nil {
		return nil, err
	}
	named := func(cell string) (string, error) {
		name := workflows.ColumnName(cell)
		if !slices.Contains(columns, name) {
			return "", fmt.Errorf("%q is none of the rows file's columns", cell)
		}
		return name, nil
	}
	var sealedNames []string
	for _, cell := range sealed {
		name, err := named(cell)
		if err != nil {
			return nil, fmt.Errorf("sealed column: %w", err)
		}
		sealedNames = append(sealedNames, name)
	}
	row := map[string]string{}
	for cell, value := range sample {
		name, err := named(cell)
		if err != nil {
			return nil, fmt.Errorf("sample: %w", err)
		}
		row[name] = value
	}
	return New(columns, sealedNames, row), nil
}

// Columns are the names of the recording's columns, in the rows file's
// order; empty, not nil, with no rows file.
func (r *Recording) Columns() []string { return append([]string{}, r.columns...) }

// Sealed are the names of the recording's sealed columns; empty, not nil,
// with none.
func (r *Recording) Sealed() []string { return append([]string{}, r.sealed...) }

// Sample is the row the person types, by column, a sealed column left out,
// so its value never leaves the Console.
func (r *Recording) Sample() map[string]string {
	out := map[string]string{}
	for _, c := range r.columns {
		if !slices.Contains(r.sealed, c) {
			out[c] = r.sample[c]
		}
	}
	return out
}

// Add turns one of the person's actions into a step, or into the last
// step: a field left again keeps its last value, and a launcher's click,
// or a name typed into its search or the Run box, becomes the opening of
// the app the next action is in, the launcher's keys no step. A mark
// made on an element becomes a check after the step before it (a click,
// a press or a set by path; after any other, or none, a wait for the
// element), a wait for the element, or the start of an if on the screen.
// A page reached through the browser's own bar is an open of its address;
// a new tab or a switch of tabs is no step. A sign-in submitted again at
// once with the same values keeps the later try alone. Each line break in
// its texts is taken as "\n".
func (r *Recording) Add(c protocol.Captured) {
	c = r.eachText(c, newLines)
	prev := r.prev
	r.prev = &c
	if c.Kind == protocol.CapturedHover {
		// A step only if what is done next showed under the pointer: kept
		// until then, and given way to by a hover after it.
		if prev == nil || prev.Kind != protocol.CapturedHover {
			r.beforeHover = prev
		}
		r.hovering = &c
		return
	}
	if h := r.hovering; h != nil {
		r.hovering = nil
		if showedAfter(*h, c) && !showedWith(r.beforeHover, c) {
			r.pointAt(*h)
		}
	}
	wait := waited(prev, c)
	if wait > 0 && actsOnElement(c) {
		r.awaitProgress(prev, c)
	}
	if wait > 0 && actsOnElement(c) && waitsFor(prev, c) {
		r.waitFor(c, wait)
	}
	r.took = nil
	r.add(c)
	if r.took != nil {
		r.took.behind = append(r.took.behind, r.hidden(c))
		if wait > 0 && c.Kind == protocol.CapturedCheck && longer(r.took.Timeout, wait) {
			r.took.Timeout = wait.String() // the check waits as long as the person did
		}
	}
}

// newLines is text with each line break as "\n". Notepad on Windows gives
// a lone "\r" between lines, which the YAML writer puts in a block it
// cannot read back, so no draft could be written; "\r\n" becomes "\n" too,
// as a run types each line break as Enter whichever it is.
func newLines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// The bounds of a wait the draft puts where the person waited: at least
// half as long again as they did, ten seconds to two minutes.
const (
	minWait = 10 * time.Second
	maxWait = 2 * time.Minute
)

// waited is how long the draft waits before action c, from how long the
// person waited after the action before it, prev: half as long again,
// within minWait and maxWait, when it was over two seconds; 0 otherwise,
// or when either time is not known.
func waited(prev *protocol.Captured, c protocol.Captured) time.Duration {
	if prev == nil || prev.At.IsZero() || c.At.IsZero() {
		return 0
	}
	gap := c.At.Sub(prev.At)
	if gap <= 2*time.Second {
		return 0
	}
	wait := (gap*3/2 + time.Second - 1).Truncate(time.Second)
	return min(max(wait, minWait), maxWait)
}

// waitsFor reports whether the element action c acts on was not ready at
// the action before it, prev, as its evidence shows: it appeared then, or
// became enabled or no longer busy, or the screen around prev did not
// show it.
func waitsFor(prev *protocol.Captured, c protocol.Captured) bool {
	ev, role, name := prev.Evidence, c.Target.Role, c.Target.Name
	if ev == nil || name == "" {
		return false
	}
	for _, line := range ev.Changes {
		if says(line, "+", role, name) {
			return true
		}
		m := changedFrom.FindStringSubmatch(strings.TrimSpace(line))
		if m != nil && m[1] == role && m[2] == name && (strings.Contains(m[3], "disabled") || strings.Contains(m[3], "busy")) {
			return true
		}
	}
	return ev.Around != "" && !strings.Contains(ev.Around, name)
}

// changedFrom reads a line of evidence saying an element's value or state
// changed: its role, its name, and what it was before.
var changedFrom = regexp.MustCompile(`^~ (\S+) "((?:[^"\\]|\\.)*)": "((?:[^"\\]|\\.)*)" → `)

// actsOnElement reports whether action c acts on an element a step names:
// a click, a set, a choice or a press on an element with a name.
func actsOnElement(c protocol.Captured) bool {
	switch c.Kind {
	case protocol.CapturedClick, protocol.CapturedSet, protocol.CapturedChoose, protocol.CapturedPress:
		return c.Target.Name != "" && !c.Launcher
	}
	return false
}

// longer reports whether wait is longer than timeout, a step's own ("" for
// none).
func longer(timeout string, wait time.Duration) bool {
	d, err := time.ParseDuration(timeout)
	return err != nil || wait > d
}

// waitFor adds a wait, of at most wait, for the element action c acts on,
// before its step, as the person waited for it; unless the step before
// waits for that element already, as a wait the person marked.
func (r *Recording) waitFor(c protocol.Captured, wait time.Duration) {
	c = withoutOwnValue(c)
	t := r.target(c.Target, c.RowCounts)
	t.Name = r.bindName(t.Name)
	if last := r.lastStep(); last != nil && last.WaitFor != nil && sameTarget(last.WaitFor.Target, t) {
		return
	}
	s := &Step{Step: workflows.Step{WaitFor: &workflows.WaitFor{Target: t}, Timeout: wait.String(),
		Action: fmt.Sprintf("Wait for %s, as the person did.", called(t))}, Matches: 1, app: c.Target.App, page: c.Page}
	s.ID = newID(r.ids, s.Step)
	r.entries = append(r.entries, entry{step: s})
}

// barAt finds, in an outline of a page, a progress bar's element and what
// tells it: its role, its id and its value now (aria-valuenow).
var barAt = regexp.MustCompile(`<\w+(?: id="([^"]*)")?[^>]* role="(progressbar|meter)"[^>]* aria-valuenow="([^"]+)"`)

// awaitProgress has the step of the action before c, prev, wait for a
// progress bar to reach the value it showed as c was done, when the person
// waited for it: c came long after prev (over two seconds), and
// the bar moved meanwhile, its value just before c (c's evidence, an
// outline) another than just before prev (prev's), or prev's evidence
// showing its value changing (an upload stopped at 75 %). The step must
// act, as a click, for a check to follow it; the runner holds the check
// once the bar reaches the value. It waits up to maxWait, however long
// the person did: a task's speed differs from one run to the next.
func (r *Recording) awaitProgress(prev *protocol.Captured, c protocol.Captured) {
	last := r.lastStep()
	if last == nil || last.Click == nil && last.Press == nil || prev.Evidence == nil || c.Evidence == nil {
		return
	}
	m := barAt.FindStringSubmatch(c.Evidence.Around)
	if m == nil {
		return
	}
	before := barAt.FindStringSubmatch(prev.Evidence.Around)
	moved := before != nil && before[1] == m[1] && before[2] == m[2] && before[3] != m[3]
	for _, line := range prev.Evidence.Changes {
		if ch := changedFrom.FindStringSubmatch(strings.TrimSpace(line)); ch != nil && ch[1] == m[2] {
			moved = true
		}
	}
	if !moved {
		return
	}
	value := m[3]
	last.After = append(last.After, workflows.Check{Target: workflows.Target{Window: r.target(c.Target, nil).Window, App: c.Target.App, Role: m[2], ID: m[1]},
		Value: &value})
	if longer(last.Timeout, maxWait) {
		last.Timeout = maxWait.String()
	}
}

// withoutOwnValue is c with the field's own value left out of its row's
// texts, for a set or a choice: its row or card shows it once it is set,
// as a docs example around a field shows what was typed, and the next
// row's shows its own only once set too, so it keys no row.
func withoutOwnValue(c protocol.Captured) protocol.Captured {
	if c.Kind != protocol.CapturedSet && c.Kind != protocol.CapturedChoose || strings.TrimSpace(c.Value) == "" {
		return c
	}
	var row []string
	var counts []int
	for i, text := range c.Target.Row {
		if strings.TrimSpace(text) == strings.TrimSpace(c.Value) {
			continue
		}
		row = append(row, text)
		if len(c.RowCounts) == len(c.Target.Row) {
			counts = append(counts, c.RowCounts[i])
		}
	}
	c.Target.Row, c.RowCounts = row, counts
	return c
}

// pointAt adds the step that points at the element hover h rested on.
func (r *Recording) pointAt(h protocol.Captured) {
	t := r.target(h.Target, h.RowCounts)
	t.Name = r.bindName(t.Name)
	s := &Step{Step: workflows.Step{Hover: &t, Action: fmt.Sprintf("Point at %s.", called(t))}, Matches: h.Matches,
		app: h.Target.App, page: h.Page, behind: []protocol.Captured{r.hidden(h)}}
	s.Guide, r.note = r.note, ""
	s.ID = newID(r.ids, s.Step)
	r.entries = append(r.entries, entry{step: s})
}

// showedAfter reports whether the element action c acts on showed only
// once the pointer rested as hover h: h's evidence says it appeared, or
// the screen around h, as it was before, did not show it. With no
// evidence it is not known, and false.
func showedAfter(h, c protocol.Captured) bool {
	if h.Evidence == nil || c.Target.Name == "" {
		return false
	}
	return showedWith(&h, c) || h.Evidence.Around != "" && !strings.Contains(h.Evidence.Around, c.Target.Name)
}

// showedWith reports whether the evidence of action a, nil for none, says
// the element action c acts on appeared with it. A hover's evidence is
// measured from the press before it, as a page tells it, so a day of the
// calendar that press opened appears in both: the press showed it.
func showedWith(a *protocol.Captured, c protocol.Captured) bool {
	return a != nil && a.Evidence != nil && c.Target.Name != "" &&
		slices.ContainsFunc(a.Evidence.Changes, func(line string) bool { return says(line, "+", c.Target.Role, c.Target.Name) })
}

// add is Add without the evidence: it turns c into a step, or into the
// last one, and notes in r.took the step that took it, nil when none did.
func (r *Recording) add(c protocol.Captured) {
	last := r.lastStep()
	if l := r.launching(); l != nil && c.Target.App != "" && !c.Launcher {
		l.launcher = false
		l.Open.App = c.Target.App
		l.Action = fmt.Sprintf("Open %s.", c.Target.App)
	}
	if c.Launcher && (c.Kind != protocol.CapturedClick || r.launching() != nil && c.Target.Window != "Taskbar") {
		// What starts an app from the launcher's search or the Run box:
		// its keys and its buttons (the Run box's OK) are part of the
		// launch, and the name typed is the app until the first action in
		// the app it started names it. A taskbar click is a launch of its
		// own.
		if c.Kind != protocol.CapturedSet || r.launching() != nil {
			return
		}
		s := &Step{Step: workflows.Step{Open: &workflows.Open{App: c.Value}, Action: fmt.Sprintf("Open %s.", c.Value)}, Matches: 1, launcher: true}
		s.ID = newID(r.ids, s.Step)
		r.entries = append(r.entries, entry{step: s})
		r.took = s
		return
	}
	switch c.Kind {
	case protocol.CapturedNavigate:
		r.navigate(c.Target.App, cmp.Or(c.Value, c.Page))
		if l := r.lastStep(); l != nil && l.Open != nil {
			r.took = l // the open the navigation made, or was told again for
		}
		return
	case protocol.CapturedNewTab, protocol.CapturedSwitchTab:
		return // the navigation after a new tab is the step; a step finds its page's tab itself
	}
	if c.Page != "" && c.Target.App != "" {
		r.openPage(c.Target.App, c.Page)
	}
	// A value Comm Head hid as one that looks like a secret is no value:
	// its field is a password's to the recording, and an element named by
	// it is known another way, or not at all.
	if masked(c.Value) {
		c.Value, c.Protected = "", c.Kind == protocol.CapturedSet || c.Kind == protocol.CapturedChoose
	}
	c = withoutOwnValue(c)
	t := r.target(c.Target, c.RowCounts)
	s := &Step{Matches: c.Matches, app: c.Target.App, page: c.Page, hiddenName: masked(c.Target.Name) || r.holdsSealed(c.Target.Name)}
	switch {
	case c.Kind == protocol.CapturedCheck && last != nil && (last.Click != nil || last.Press != nil || last.Set != nil && last.Set.By == workflows.ByPath):
		// "Check this shows" is judged after the step before it, as the
		// status line a save leaves. Only a step that acts on something a
		// check could follow takes one; after any other it is a wait for
		// the element.
		check := workflows.Check{Target: t}
		if c.Value != "" {
			value := r.bindIn(r.bind(c.Value))
			check.Value = &value
		}
		last.After = append(last.After, check)
		r.took = last
		return
	case c.Kind == protocol.CapturedCheck, c.Kind == protocol.CapturedWait:
		t.Name = r.bindName(t.Name) // a wait for the row's own element, as its list's row
		s.WaitFor = &workflows.WaitFor{Target: t}
		s.Action = fmt.Sprintf("Wait for %s.", called(t))
	case c.Kind == protocol.CapturedOnlyWhen:
		r.entries = append(r.entries, entry{mark: MarkIfStart, cond: &workflows.If{Shows: &workflows.Shown{Target: t}}})
		return
	case c.Kind == protocol.CapturedClick && c.Launcher:
		app := launcherLabel.ReplaceAllString(c.Target.Name, "")
		s.launcher = true
		s.Open = &workflows.Open{App: app}
		s.Action = fmt.Sprintf("Open %s.", app)
	case c.Kind == protocol.CapturedClick && last != nil && last.Click != nil && pickRoles[t.Role] && sameTarget(last.Click.Target, t):
		return // the same pick again changes nothing
	case c.Kind == protocol.CapturedClick && toggles[t.Role] && ticked(c) != "":
		// A box the evidence shows ticked is made ticked, not clicked: a
		// run that finds it ticked already leaves it so.
		t.Name = r.bindName(t.Name)
		s.Set = &workflows.Set{Target: t, Value: ticked(c)}
		s.Action = tickWords(t, s.Set.Value)
	case c.Kind == protocol.CapturedClick:
		t.Name = r.bindName(t.Name)
		s.Click = &workflows.Click{Target: t}
		s.submits = c.Submits
		if c.Button != "" && c.Button != "left" {
			s.Click.Button = c.Button
		}
		if c.Count > 1 {
			s.Click.Count = c.Count
		}
		s.Action = clickWords(t)
	case c.Kind == protocol.CapturedCopy:
		name := r.captureName(c.Target.Name)
		s.Find = &workflows.Find{Target: t, Capture: name}
		s.Action = fmt.Sprintf("Keep what %s shows.", called(t))
		s.selfNamed = c.Value != "" && c.Target.Name == c.Value
		if c.Value != "" {
			r.copies[c.Value] = name
		}
	case c.Kind == protocol.CapturedSet && c.Appended && !c.Protected:
		// Text added at the end of a rich editor: typed there, keeping its
		// text and formatting. Added again with no step between, it is one
		// addition.
		value := r.bindAdded(c.Value)
		if last != nil && last.Set != nil && last.Set.By == workflows.ByEnd && sameTarget(last.Set.Target, t) {
			last.Set.Value += value
			last.Action = fmt.Sprintf("Type %s at the end of %s.", valueWords([]string{last.Set.Value}), called(t))
			r.took = last
			return
		}
		s.Set = &workflows.Set{Target: t, Value: value, By: workflows.ByEnd}
		s.Action = fmt.Sprintf("Type %s at the end of %s.", valueWords([]string{value}), called(t))
	case c.Kind == protocol.CapturedSet || c.Kind == protocol.CapturedChoose:
		value := r.bind(c.Value)
		if c.Kind == protocol.CapturedSet {
			// A row's value among other words, as an editor that held text
			// before the row's was typed after it: that part is the
			// column's. Not a choice's, whose option, words and all, is
			// the list's own.
			value = r.bindIn(value)
		} else {
			value = r.bindTitle(value)
		}
		if name, ok := r.copies[c.Value]; ok && c.Value != "" && !c.Protected {
			value = capturedRef(name)
		}
		if c.Protected {
			value = r.sealedInput(c.Target.Name)
		}
		if last != nil && last.Set != nil && sameTarget(last.Set.Target, t) && !(last.chosen && c.Kind == protocol.CapturedChoose && keepsBoth(c)) {
			if value == "" && last.Set.Value != "" && !c.Protected {
				// Read empty right after its value, as a field covered or
				// gone when left reads: the value is kept, for a person to
				// check.
				last.readEmpty = true
				r.took = last
				return
			}
			last.Set.Value, last.readEmpty, last.chosen = value, false, c.Kind == protocol.CapturedChoose
			last.Action = setWords(c.Kind, t, value)
			r.took = last
			return
		}
		s.Set = &workflows.Set{Target: t, Value: value}
		if c.Typed && !c.Protected {
			s.Set.By = workflows.ByKeys // the page took it key by key
		}
		s.Action = setWords(c.Kind, t, value)
		s.protected, s.chosen = c.Protected, c.Kind == protocol.CapturedChoose
	case c.Kind == protocol.CapturedExcel && c.Excel != nil:
		s.Excel = r.excelStep(*c.Excel)
		s.Action = excelWords(s.Excel)
	case c.Kind == protocol.CapturedPress:
		s.Press = &workflows.Press{Target: t, Keys: c.Value}
		s.Action = fmt.Sprintf("Press %s in %s.", c.Value, called(t))
		s.submits = c.Submits || pressSubmits(c.Value, t)
	default:
		return
	}
	if last != nil && s.Open == nil && s.WaitFor == nil && s.Excel == nil && opened(last, t) {
		s.Retry = &workflows.Retry{Times: 3, Every: "1s"}
	}
	if s.submits {
		r.dropFailedTry(s)
	}
	s.Guide, r.note = r.note, ""
	s.ID = newID(r.ids, s.Step)
	r.entries = append(r.entries, entry{step: s})
	r.took = s
}

// dropFailedTry drops the first try of a sign-in that submit s, about to
// be added, tries again at once: the steps just before s fill fields, or
// wait, and nothing else, back to a submit on the same element, or of the
// same keys on it, that went to no other page or window; each field filled
// again was filled in the first try with the same value, and one is a
// password. A person submits the same values again only when the first
// try failed, as a password mistyped, which no read tells from the right
// one. Kept, a run would type the one sealed input twice, the first try
// would sign in, and the second would find its fields gone. The first
// try's submit and its fills of the fields filled again are dropped; its
// other steps, as a user name the page kept, stay.
func (r *Recording) dropFailedTry(s *Step) {
	again, at := filledBefore(r.entries, len(r.entries))
	if at < 0 || len(again) == 0 {
		return
	}
	first := r.entries[at].step
	if first == nil || !first.submits || !sameSubmit(first, s) || movedOn(first) ||
		!slices.ContainsFunc(again, func(i int) bool { return r.entries[i].step.protected }) {
		return
	}
	tried, _ := filledBefore(r.entries, at)
	drop := []int{at}
	for _, i := range again {
		set := r.entries[i].step.Set
		j := slices.IndexFunc(tried, func(j int) bool { return sameTarget(r.entries[j].step.Set.Target, set.Target) })
		if j < 0 || r.entries[tried[j]].step.Set.Value != set.Value {
			return
		}
		drop = append(drop, tried[j])
	}
	slices.Sort(drop)
	for _, i := range slices.Backward(slices.Compact(drop)) {
		r.entries = slices.Delete(r.entries, i, i+1)
	}
}

// filledBefore walks back from entries[end] over the steps that fill a
// field or wait, and gives the fills, by index, and the index of the entry
// before them, -1 when they reach the start.
func filledBefore(entries []entry, end int) (fills []int, at int) {
	for at = end - 1; at >= 0; at-- {
		s := entries[at].step
		switch {
		case s != nil && s.Set != nil:
			fills = append(fills, at)
		case s != nil && s.WaitFor != nil:
		default:
			return fills, at
		}
	}
	return fills, -1
}

// sameSubmit reports whether steps a and b submit alike: a click on the
// same element with the same button, or the same keys pressed on it.
func sameSubmit(a, b *Step) bool {
	switch {
	case a.Click != nil && b.Click != nil:
		return sameTarget(a.Click.Target, b.Click.Target) && a.Click.Button == b.Click.Button && a.Click.Count == b.Click.Count
	case a.Press != nil && b.Press != nil:
		return sameTarget(a.Press.Target, b.Press.Target) && a.Press.Keys == b.Press.Keys
	}
	return false
}

// movedOn reports whether the evidence of step s shows another page or
// window coming once it was done, as a sign-in that worked opens one.
func movedOn(s *Step) bool {
	return slices.ContainsFunc(s.behind, func(a protocol.Captured) bool {
		return a.Evidence != nil && slices.ContainsFunc(a.Evidence.Changes, func(line string) bool {
			line = strings.TrimSpace(line)
			return strings.HasPrefix(line, "+ page") || strings.HasPrefix(line, "+ window")
		})
	})
}

// StepEvidence is what a recording saw behind one of its steps (ADR 0017):
// the actions the step came from, in order, each with what the screen
// showed around it. It is for whoever writes or checks the steps to read,
// and never part of the workflow's file.
type StepEvidence struct {
	Step    string              `json:"step"`
	Actions []protocol.Captured `json:"actions"`
}

// Evidence returns, for each step of the recording in order, the actions
// behind it: the one that made it and those merged into it since, as a
// field typed twice. A sealed sample value shows in them as its column's
// reference, and what looks like a secret as ⟪hidden⟫.
func (r *Recording) Evidence() []StepEvidence {
	out := []StepEvidence{}
	for _, e := range r.entries {
		if e.step != nil {
			out = append(out, StepEvidence{Step: e.step.ID, Actions: slices.Clone(e.step.behind)})
		}
	}
	return out
}

// masks are the marks a capture puts for a value it will not show: what
// looks like a secret, and a token's shape a page's outline masks. They
// stand for no value: nothing is typed, found or checked by one.
var masks = []string{protocol.Hidden, "⟪token⟫"}

// masked reports whether text holds one of masks.
func masked(text string) bool {
	return slices.ContainsFunc(masks, func(mark string) bool { return strings.Contains(text, mark) })
}

// hiddenWord stands in evidence for a value that looks like a secret.
const hiddenWord = protocol.Hidden

// hidden is captured action c as the recording keeps it for its evidence:
// every text of it with each sealed sample value as its column's
// reference and what looks like a secret as hiddenWord, so neither is
// shown to a person or sent to a model with it.
func (r *Recording) hidden(c protocol.Captured) protocol.Captured {
	return r.eachText(c, r.hide)
}

// Stored is captured action c as a store keeps it, for the recording to be
// made again from (Restored): every text of it with each sealed sample
// value as its column's reference, ⟪account_number⟫, so no sealed value is
// ever kept. Nothing else changes, so the recording made again gives the
// same draft.
func (r *Recording) Stored(c protocol.Captured) protocol.Captured {
	return r.eachText(c, r.unsealedText)
}

// StoredText is text as Stored keeps an action's: each sealed sample value
// in it as its column's reference.
func (r *Recording) StoredText(text string) string {
	return r.unsealedText(text)
}

// Restored returns a recording to be made again from actions Stored kept,
// over columns, those of sealed holding sealed values, with plain, the
// sample row's plain cells. Each sealed column's sample cell is its
// reference, as the actions hold it, so the recording binds it to its
// column as the first bound the value, and never holds the value.
func Restored(columns, sealed []string, plain map[string]string) *Recording {
	sample := map[string]string{}
	for c, v := range plain {
		if !slices.Contains(sealed, c) {
			sample[c] = v
		}
	}
	for _, c := range sealed {
		sample[c] = workflows.Reference(c)
	}
	return New(columns, sealed, sample)
}

// unsealedText is text with each sealed sample value in it as its column's
// reference.
func (r *Recording) unsealedText(text string) string {
	for _, c := range r.sealed {
		if cell := strings.TrimSpace(r.sample[c]); cell != "" && cell != workflows.Reference(c) {
			text = strings.ReplaceAll(text, cell, workflows.Reference(c))
		}
	}
	return text
}

// eachText is captured action c, a copy, with each of its texts given to
// change: its value, its page's address, its target's every way, and its
// evidence. A page may show a sealed value anywhere, as in an element's id
// ("account-4410003") or its address (".../accounts/4410003").
func (r *Recording) eachText(c protocol.Captured, change func(string) string) protocol.Captured {
	t := &c.Target
	t.In, t.Row, t.Near = slices.Clone(t.In), slices.Clone(t.Row), slices.Clone(t.Near)
	texts := []*string{&c.Value, &c.Page, &t.Window, &t.Name, &t.ID, &t.Label, &t.Placeholder, &t.Text}
	for i := range t.In {
		texts = append(texts, &t.In[i].Name)
	}
	if t.Via != nil {
		via := *t.Via
		via.In, via.Row, via.Near = slices.Clone(via.In), slices.Clone(via.Row), nil
		t.Via = &via
		texts = append(texts, &via.Window, &via.Name, &via.ID, &via.Label, &via.Placeholder, &via.Text)
		for i := range via.In {
			texts = append(texts, &via.In[i].Name)
		}
		for i := range via.Row {
			texts = append(texts, &via.Row[i])
		}
	}
	for i := range t.Row {
		texts = append(texts, &t.Row[i])
	}
	for i := range t.Near {
		texts = append(texts, &t.Near[i])
	}
	texts = append(texts, excelTexts(&c)...)
	if c.Evidence != nil {
		ev := *c.Evidence
		ev.Changes = slices.Clone(ev.Changes)
		c.Evidence = &ev
		texts = append(texts, &ev.Around)
		for i := range ev.Changes {
			texts = append(texts, &ev.Changes[i])
		}
	}
	for _, text := range texts {
		*text = change(*text)
	}
	return c
}

// hide is text with each sealed sample value in it as its column's
// reference, ⟪account_number⟫, and each value that looks like a secret as
// hiddenWord.
func (r *Recording) hide(text string) string {
	text = r.unsealedText(text)
	for _, secret := range guard.SecretsIn(text) {
		text = strings.ReplaceAll(text, secret, hiddenWord)
	}
	return text
}

// checked returns the entries with each step that may submit given what
// it expects just before it goes, worked out from the steps before it as
// they stand now, so a value changed or a step deleted in the panel is
// checked as it is: the fields filled since the last submit or, when none
// was, the element it acts on, which proves the right page is in front. A
// key pressed in a window, with no field filled, has nothing to check.
// The driver refuses a submit with no such checks. The recording's own
// steps are left as they are.
func (r *Recording) checked() []entry {
	out := slices.Clone(r.entries)
	for i, e := range out {
		if e.step == nil || !e.step.submits {
			continue
		}
		s := *e.step
		t := s.Click
		if t == nil {
			t = &workflows.Click{Target: s.Press.Target}
		}
		s.Expect = checksBefore(out[:i], t.Target)
		if s.Expect == nil && (t.Role != "" || t.Name != "") {
			s.Expect = []workflows.Check{{Target: t.Target}}
		}
		out[i].step = &s
	}
	return out
}

// checksBefore are the fields a step that may submit, on target t,
// expects just before it goes, the entries being those before it: each
// field filled since the last submit, with the value it was given (a
// password field, and one text was added to the end of, only there, as
// no read gives the one's value nor the step the other's whole), the
// last 15; nil when none was.
func checksBefore(entries []entry, t workflows.Target) []workflows.Check {
	var checks []workflows.Check
	var picked []workflows.Target // fields a suggestion filled, checked by no value of theirs
	var after *Step               // the step after s, as the entries are walked back
	for k, e := range slices.Backward(entries) {
		s := e.step
		if s == nil {
			continue
		}
		if s.submits {
			break
		}
		next := after
		after = s
		if s.Set == nil || !onPageOf(s.Set.Target, t) || gone(s, entries[k+1:]) ||
			slices.ContainsFunc(checks, func(c workflows.Check) bool { return sameTarget(c.Target, s.Set.Target) }) ||
			slices.ContainsFunc(picked, func(p workflows.Target) bool { return sameTarget(p, s.Set.Target) }) {
			continue
		}
		if next != nil && next.Click != nil && suggestionRoles[next.Click.Role] {
			picked = append(picked, s.Set.Target) // a suggestion filled it: it holds that, not what was typed
			continue
		}
		check := workflows.Check{Target: s.Set.Target}
		switch {
		case toggles[s.Set.Role]:
			on := s.Set.Value == tickedWord
			check.Checked = &on
		case !s.protected && !s.chosen && s.Set.By != workflows.ByEnd: // text added holds its field's text before too
			value := s.Set.Value
			check.Value = &value
		}
		checks = append(checks, check)
	}
	if len(checks) == 0 {
		return nil
	}
	checks = checks[:min(len(checks), maxExpect)]
	slices.Reverse(checks)
	return checks
}

// pressSubmits reports whether pressing keys on target t may send or
// submit where it goes, as the driver judges it before it acts
// (keySubmits in internal/desktop/check.go, which this package may not
// import): Ctrl+S, Cmd+S or F10 anywhere; a key that closes a window;
// Enter anywhere; Space on a button, a link or a menu item, or in a window.
// Where the driver knows better, as for Enter in a grid's cell, it is
// taken as one that may: checking the fields first does no harm, while a
// submit sent without checks is refused.
func pressSubmits(keys string, t workflows.Target) bool {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(keys, " ", "")), "+")
	key, mods := parts[len(parts)-1], parts[:len(parts)-1]
	for i, m := range mods {
		mods[i] = cmp.Or(modAliases[m], m)
	}
	held := strings.Join(mods, "+")
	command := held == "ctrl" || held == "super"
	switch {
	case key == "s" && command, key == "f10" && held == "", key == "enter":
		return true
	case key == "f4":
		return held == "alt" || held == "ctrl"
	case key == "w":
		return held == "ctrl" || held == "ctrl+shift" || held == "super"
	case key == "q":
		return held == "super"
	case key == "space" && held == "":
		return t.Role == "" && t.Name == "" || clickRoles[t.Role]
	}
	return false
}

// adWords are words that mark an element as part of an advertisement: the
// name of an ad's frame or region, or a host ads are served from, as an
// element's id may carry.
var adWords = []string{"advertisement", "sponsored", "doubleclick", "googlesyndication", "2mdn"}

// targetOfStep is the element or window step s acts on or looks for, nil
// for one that names none, as an open.
func targetOfStep(s workflows.Step) *workflows.Target {
	switch {
	case s.Find != nil:
		return &s.Find.Target
	case s.WaitFor != nil:
		return &s.WaitFor.Target
	case s.Hover != nil:
		return s.Hover
	}
	return elementOf(&s)
}

// advertised reports whether step s acts on, or looks for, an element of
// an advertisement: named, or in a container named, with one of adWords.
func advertised(s workflows.Step) bool {
	t := targetOfStep(s)
	if t == nil {
		return false
	}
	texts := []string{t.Name, t.ID}
	for _, c := range t.In {
		texts = append(texts, c.Name)
	}
	return slices.ContainsFunc(texts, func(text string) bool {
		text = strings.ToLower(text)
		return slices.ContainsFunc(adWords, func(w string) bool { return strings.Contains(text, w) })
	})
}

// calendarDay reports whether t is one day of a calendar: a cell, or a
// button or option, in a container named for a date or a calendar, as
// "Choose Date".
func calendarDay(t workflows.Target) bool {
	if t.Role != "gridcell" && t.Role != "cell" && t.Role != "button" && t.Role != "option" {
		return false
	}
	return slices.ContainsFunc(t.In, func(c workflows.Container) bool {
		name := strings.ToLower(c.Name)
		return strings.Contains(name, "date") || strings.Contains(name, "calendar")
	})
}

// nameless reports whether step s acts on, or looks for, an element by
// its role alone, with no name, no id and no row's texts.
func nameless(s workflows.Step) bool {
	t := targetOfStep(s)
	return t != nil && t.Role != "" && t.Name == "" && t.ID == "" && len(t.Row) == 0
}

// gone reports whether the field step s set has gone from the screen by
// the end of the steps in later, as their evidence shows: a line says it
// went, as a tab's panel left for another, and none after says it came
// back. A submit cannot check what the screen no longer shows.
func gone(s *Step, later []entry) bool {
	role, name := rawOf(s)
	if name == "" {
		return false
	}
	went := false
	for _, e := range later {
		if e.step == nil {
			continue
		}
		for _, a := range e.step.behind {
			if a.Evidence == nil {
				continue
			}
			for _, line := range a.Evidence.Changes {
				switch {
				case says(line, "-", role, name):
					went = true
				case says(line, "+", role, name):
					went = false
				}
			}
		}
	}
	return went
}

// tickedWord and untickedWord are the values a set of a box takes: what
// the box must be once the step is done.
const (
	tickedWord   = "checked"
	untickedWord = "unchecked"
)

// ticked is what the evidence of a click on a box shows it became,
// tickedWord or untickedWord; "" when the evidence does not say.
func ticked(c protocol.Captured) string {
	if c.Evidence == nil {
		return ""
	}
	for _, line := range c.Evidence.Changes {
		m := changed.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || m[1] != c.Target.Role || m[2] != c.Target.Name {
			continue
		}
		if slices.Contains(strings.Split(m[3], ", "), "checked") {
			return tickedWord
		}
		return untickedWord
	}
	return ""
}

// tickWords is the action, in words, of a step that makes a box ticked or
// not.
func tickWords(t workflows.Target, value string) string {
	if value == untickedWord {
		return fmt.Sprintf("Untick %s.", called(t))
	}
	return fmt.Sprintf("Tick %s.", called(t))
}

// keepsBoth reports whether the evidence of a choice in a box shows the
// box did not take the choice as its value, as a box of several values
// clears, or goes on to the next, once each is picked: a second choice in
// it is then a step of its own, not the box's new value.
func keepsBoth(c protocol.Captured) bool {
	if c.Evidence == nil {
		return false
	}
	for _, line := range c.Evidence.Changes {
		m := changed.FindStringSubmatch(strings.TrimSpace(line))
		if m != nil && m[1] == c.Target.Role && m[2] == c.Target.Name {
			return strings.TrimSpace(m[3]) != strings.TrimSpace(c.Value)
		}
	}
	return false
}

// onPageOf reports whether field f is still on the screen, and in reach,
// when a click on t goes: in the same window, in no popup or dialog t is
// not in, and, for t in a dialog, in that dialog, as the dialog covers
// the page behind it.
func onPageOf(f, t workflows.Target) bool {
	if f.Window != t.Window {
		return false
	}
	popup := func(c workflows.Container) bool { return c.Role == "window" || c.Role == "dialog" }
	if slices.ContainsFunc(f.In, func(c workflows.Container) bool { return popup(c) && !slices.Contains(t.In, c) }) {
		return false
	}
	return !slices.ContainsFunc(t.In, func(c workflows.Container) bool { return popup(c) && !slices.Contains(f.In, c) })
}

// Mark applies one of the recording panel's controls.
func (r *Recording) Mark(m Mark) error {
	switch m.Kind {
	case MarkDelete:
		i := r.entryOf(m.Step)
		if i < 0 {
			return fmt.Errorf("delete step %d: the recording has %d steps", m.Step, len(r.Steps()))
		}
		gone := r.entries[i].step
		r.entries = slices.Delete(r.entries, i, i+1)
		if gone.Find != nil && gone.Find.Capture != "" {
			r.forgetCopy(gone.Find.Capture)
		}
		r.dropUnusedInputs()
	case MarkValue:
		i := r.entryOf(m.Step)
		if i < 0 || r.entries[i].step.Set == nil {
			return fmt.Errorf("change step %d's value: it is not a step that puts a value in a field", m.Step)
		}
		s := r.entries[i].step
		s.Set.Value, s.readEmpty = m.Value, false
		s.Action = setWords(protocol.CapturedSet, s.Set.Target, m.Value)
		r.dropUnusedInputs()
	case MarkNote:
		r.note = strings.TrimSpace(m.Value)
	case MarkReset:
		*r = *New(r.columns, r.sealed, r.sample)
	case MarkRestart:
		if m.Value != "on" && m.Value != "off" {
			return fmt.Errorf("restart %q: use on or off", m.Value)
		}
		r.restart, r.noRestart = m.Value == "on", m.Value == "off"
	case MarkEachRows:
		if m.Value != "on" && m.Value != "off" {
			return fmt.Errorf("each row %q: use on or off", m.Value)
		}
		r.noEach = m.Value == "off"
	case MarkRemove:
		marks := r.Marks()
		if m.Step < 0 || m.Step >= len(marks) {
			return fmt.Errorf("remove mark %d: the recording has %d marks", m.Step, len(marks))
		}
		if marks[m.Step].Kind == MarkEachStart || marks[m.Step].Kind == MarkEachEnd {
			// Removed, each row's steps stay unmarked: the draft would
			// otherwise mark them again by itself.
			r.noEach = true
		}
		if marks[m.Step].Auto {
			return nil
		}
		// The person's marks come in the entries in the order Marks gives
		// them, among the draft's own.
		own := 0
		for _, mk := range marks[:m.Step] {
			if !mk.Auto {
				own++
			}
		}
		i := r.markEntry(own)
		if j := r.partner(i); j >= 0 {
			r.entries = slices.Delete(r.entries, max(i, j), max(i, j)+1)
			i = min(i, j)
		}
		r.entries = slices.Delete(r.entries, i, i+1)
	case MarkEachStart, MarkEachEnd, MarkIfEnd:
		if err := r.nests(m.Kind); err != nil {
			return err
		}
		r.entries = append(r.entries, entry{mark: m.Kind})
		r.noEach = r.noEach && m.Kind == MarkIfEnd
	case MarkIfStart:
		if !oneCondition(m.If) {
			return errNoCondition
		}
		r.entries = append(r.entries, entry{mark: m.Kind, cond: m.If})
	case MarkWrapIf, MarkWrapEach:
		return r.wrap(m)
	default:
		return fmt.Errorf("no control %q", m.Kind)
	}
	return nil
}

// errNoCondition is the error of an if without exactly one condition.
var errNoCondition = errors.New("an if needs one condition: when, on a row's values, or shows, on the screen")

// oneCondition says whether an if mark's condition is When or Shows, not
// both and not neither.
func oneCondition(c *workflows.If) bool {
	return c != nil && (c.When == "") != (c.Shows == nil)
}

// wrap puts the steps numbered m.Step to m.Last in a block: an if on
// m.If's condition, or each row's steps. The block takes in whole any
// block those steps open or close at its edges, so wrapping steps 1 to 4
// takes in an if that ends just after step 4; a range that cuts another
// block in two is refused.
func (r *Recording) wrap(m Mark) error {
	what := fmt.Sprintf("wrap steps %d to %d", m.Step+1, m.Last+1)
	first, last := r.entryOf(m.Step), r.entryOf(m.Last)
	switch {
	case m.Last < m.Step:
		return fmt.Errorf("%s: the last comes before the first", what)
	case first < 0 || last < 0:
		return fmt.Errorf("%s: the recording has %d steps", what, len(r.Steps()))
	case m.Kind == MarkWrapIf && !oneCondition(m.If):
		return errNoCondition
	case m.Kind == MarkWrapEach && slices.ContainsFunc(r.entries, func(e entry) bool { return e.mark == MarkEachStart }):
		return fmt.Errorf("%s: the recording marks each row's steps already", what)
	}
	open, closed := 0, 0 // blocks the range opens and does not close, and closes and did not open
	for _, e := range r.entries[first : last+1] {
		switch {
		case isStart(e.mark):
			open++
		case isEnd(e.mark) && open > 0:
			open--
		case isEnd(e.mark):
			closed++
		}
	}
	for ; closed > 0 && first > 0 && isStart(r.entries[first-1].mark); closed-- {
		first--
	}
	for ; open > 0 && last+1 < len(r.entries) && isEnd(r.entries[last+1].mark); open-- {
		last++
	}
	if open > 0 || closed > 0 {
		return fmt.Errorf("%s: they cut another block in two", what)
	}
	start, end := entry{mark: MarkIfStart, cond: m.If}, entry{mark: MarkIfEnd}
	if m.Kind == MarkWrapEach {
		start, end = entry{mark: MarkEachStart}, entry{mark: MarkEachEnd}
	}
	r.entries = slices.Insert(r.entries, last+1, end)
	r.entries = slices.Insert(r.entries, first, start)
	r.noEach = r.noEach && m.Kind != MarkWrapEach
	return nil
}

// outermostStart returns where the outermost block holding entry i
// starts, or i when no block holds it, so each row's steps start there and
// take the block in whole.
func outermostStart(entries []entry, i int) int {
	var starts []int
	for j, e := range entries[:i] {
		switch {
		case isStart(e.mark):
			starts = append(starts, j)
		case isEnd(e.mark) && len(starts) > 0:
			starts = starts[:len(starts)-1]
		}
	}
	if len(starts) > 0 {
		return starts[0]
	}
	return i
}

// isStart says whether a mark starts a block: each row's steps or an if.
func isStart(mark string) bool { return mark == MarkEachStart || mark == MarkIfStart }

// isEnd says whether a mark ends a block.
func isEnd(mark string) bool { return mark == MarkEachEnd || mark == MarkIfEnd }

// Copy returns a copy of the recording that takes a change alone: its
// entries, inputs and step ids are its own, and so is each step's value
// and app, the parts a later action changes. A change can be tried on the
// copy and kept only if its draft can be made, and the copy's steps read
// while the recording goes on.
func (r *Recording) Copy() *Recording {
	c := *r
	c.entries = slices.Clone(r.entries)
	for i, e := range c.entries {
		if e.step != nil {
			s := *e.step
			s.behind = slices.Clone(s.behind)
			if s.Set != nil {
				set := *s.Set
				s.Set = &set
			}
			if s.Open != nil {
				open := *s.Open
				s.Open = &open
			}
			c.entries[i].step = &s
		}
	}
	c.inputs = slices.Clone(r.inputs)
	c.ids = maps.Clone(r.ids)
	c.copies = maps.Clone(r.copies)
	c.took = nil
	c.writes = slices.Clone(r.writes)
	return &c
}

// Steps returns the recording's steps so far, in order, each that may
// submit with what it expects.
func (r *Recording) Steps() []Step {
	var out []Step
	for _, e := range r.checked() {
		if e.step != nil {
			out = append(out, *e.step)
		}
	}
	return out
}

// Finish makes the recording's workflow, named name, for system: its rows
// input when a step uses a row's value (its columns the rows file's, or,
// with no rows file, those the steps read), the steps for each row (between
// the person's marks, or from the first that uses a row's value to the
// end), each if around its steps. Its text is checked with the format's
// own rules.
func (r *Recording) Finish(name, system string) (Draft, error) {
	steps, err := r.nest()
	if err != nil {
		return Draft{}, err
	}
	w := workflows.Workflow{Name: name, System: system, Steps: steps,
		ErrorHandling: workflows.ErrorHandling{OnStepFailure: "skip"}}
	once := r.noEach && usesRows(steps)
	if once {
		// Played once, with no loop: each column a step reads is an input
		// the run is given, a sealed one sealed.
		for _, c := range workflows.RowColumns(steps) {
			in := workflows.Input{Name: c, Type: workflows.TypeText}
			if slices.Contains(r.sealed, c) {
				in.Type = workflows.TypeSealed
			}
			w.Inputs = append(w.Inputs, in)
		}
	} else if usesRows(steps) {
		columns := r.columns
		if len(columns) == 0 {
			// No rows file named the columns, as for a chat saved as a
			// recording: they are those a person bound values to.
			columns = workflows.RowColumns(steps)
		}
		w.Inputs = append(w.Inputs, workflows.Input{Name: rowsInput, Type: workflows.TypeRows, Columns: columns, SealedColumns: r.sealed})
	}
	w.Inputs = append(w.Inputs, r.inputs...)
	b, err := workflows.Marshal(&w)
	if err != nil {
		return Draft{}, fmt.Errorf("write the workflow: %w", r.unwritten(err))
	}
	if once {
		b = bytes.ReplaceAll(b, []byte("${{ row."), []byte("${{ inputs."))
	}
	if _, err := workflows.Parse(b); err != nil {
		return Draft{}, fmt.Errorf("the recording's workflow breaks a rule: %w", err)
	}
	d := Draft{Text: string(b), Suggestions: r.suggestions()}
	if once {
		d.Notes = append(d.Notes, Note{Kind: NoteEachOff, Text: "The steps play once, not for each row: the row's values are given to the run as its inputs. Turn each row on to play them for every row of a rows file."})
	}
	rowSteps := r.rowSteps()
	for _, s := range r.Steps() {
		if !slices.ContainsFunc(rowSteps, func(o *Step) bool { return o.ID == s.ID }) {
			continue
		}
		for _, c := range s.After {
			if computed(c) {
				d.Notes = append(d.Notes, Note{Kind: NoteDroppedCheck, Step: s.ID, Text: fmt.Sprintf(
					"The check that %s shows %q is left out: no column gives that value, so it was made from this row's values, as a total is, and would hold for this row alone.",
					called(c.Target), *c.Value)})
			}
		}
	}
	if !r.restart && r.restarts() {
		why := r.movesOn()
		if why == "" {
			why = "its steps tick a box, which the next row would find as this one left it"
		}
		d.Notes = append(d.Notes, Note{Kind: SuggestRestart, Step: rowSteps[len(rowSteps)-1].ID,
			Text: "Each row starts from the start page: " + why + ". Turn it off if each row carries on where the last ended."})
	}
	for _, s := range r.Steps() {
		switch {
		// An open or an excel step names no element on the screen, so the
		// checks of a target below do not apply.
		case s.Open != nil, s.Excel != nil:
		case s.readEmpty:
			d.Problems = append(d.Problems, Problem{s.ID, fmt.Sprintf("%q was read empty right after it was given %q, which is kept: if it should be empty, give it no value", s.Set.Name, s.Set.Value)})
		case s.Set != nil && s.Set.Value == "":
			d.Problems = append(d.Problems, Problem{s.ID, fmt.Sprintf("it puts nothing in %q: if a value was picked there from a list or a calendar, give it here, or delete the step", s.Set.Name)})
		case s.submits && len(s.Expect) == 0:
			d.Problems = append(d.Problems, Problem{s.ID, fmt.Sprintf("pressing %s may submit, and nothing filled before it, nor what it is pressed in, can be checked first: the driver refuses it until the file gives it expect checks", s.Press.Keys)})
		case s.selfNamed:
			d.Problems = append(d.Problems, Problem{s.ID, "it keeps a text named by the very value it copied, which differs on each run: name it by its label or its row in the file"})
		case s.Click != nil && toggles[s.Click.Role] && !r.restarts() && slices.ContainsFunc(rowSteps, func(o *Step) bool { return o.ID == s.ID }):
			d.Problems = append(d.Problems, Problem{s.ID, fmt.Sprintf("it ticks or unticks %s, which the next row would find as this one left it and turn back: start each row from the start page, or delete the step", called(s.Click.Target))})
		case s.hiddenName:
			d.Problems = append(d.Problems, Problem{s.ID, "its element's name held a value hidden as a secret, so the step cannot find it by its name: name it by its label in the file, or delete the step"})
		case advertised(s.Step):
			d.Problems = append(d.Problems, Problem{s.ID, "it acts on an advertisement, whose content changes from one visit to the next: delete the step"})
		case s.Click != nil && calendarDay(s.Click.Target):
			d.Problems = append(d.Problems, Problem{s.ID, "it clicks one day of a calendar, which plays only when the calendar opens on that month and never takes a row's date: put the date in its field instead"})
		case nameless(s.Step):
			d.Problems = append(d.Problems, Problem{s.ID, "its element has no name or id, so a run finds it by its role alone, which others may share: name it by its label in the file"})
		case s.Matches == 0:
			d.Problems = append(d.Problems, Problem{s.ID, "its target matched no element when it was recorded: name it as the screen shows it"})
		case s.Matches > 1 && targetOfStep(s.Step) != nil && targetOfStep(s.Step).Nth == 0:
			d.Problems = append(d.Problems, Problem{s.ID, fmt.Sprintf("its target matched %d elements when it was recorded: name the containers it sits in, or its row", s.Matches)})
		}
	}
	return d, nil
}

// unwritten is err, the error of a workflow the YAML writer could not
// write, as the step that broke it: its number, as the panel shows it, and
// its id. The writer's own error names lines of a file the person never
// sees. When no step alone breaks it, err is given as it is.
func (r *Recording) unwritten(err error) error {
	for i, s := range r.Steps() {
		if _, e := workflows.Marshal(&workflows.Workflow{Steps: []workflows.Step{s.Step}}); e != nil {
			return fmt.Errorf("step %d (%s) holds a text the file cannot hold: change its value, or delete the step", i+1, s.ID)
		}
	}
	return err
}

// nest builds the workflow's steps from the entries: each if around the
// steps up to its end, and the steps for each row in a for_each, between
// the person's marks or, without them, from the first step that uses a
// row's value to the end, as the steps after the last value (its save)
// belong to the row too.
func (r *Recording) nest() ([]workflows.Step, error) {
	steps, rest, err := r.block(r.rowsMarked(), "", maps.Clone(r.ids))
	switch {
	case err != nil:
		return nil, err
	case len(rest) > 0:
		return nil, fmt.Errorf("a %s mark has no start", rest[0].mark)
	}
	return steps, nil
}

// rowsMarked returns the entries, each submit with its checks, with the
// start and end of each row's steps among them: the person's marks or,
// without them, from the first step that uses a row's value to the end,
// marks the draft sets by itself (auto), unless a person turned each row
// off.
func (r *Recording) rowsMarked() []entry {
	entries := r.checked()
	if !r.noEach && !slices.ContainsFunc(entries, func(e entry) bool { return e.mark == MarkEachStart }) {
		first := slices.IndexFunc(entries, func(e entry) bool {
			return e.step != nil && e.step.ReadsRow() || e.mark == MarkIfStart && (&workflows.Step{If: e.cond}).ReadsRow()
		})
		// The press that opened what the first row step acts in is the
		// row's too: a later row would find it closed.
		for first > 0 && entries[first].step != nil && entries[first-1].step != nil && opens(entries[first-1].step, entries[first].step) {
			first--
		}
		if first >= 0 {
			first = outermostStart(entries, first)
			// A workbook saved at the end is saved once, after the rows.
			last := len(entries)
			for last > first+1 && entries[last-1].step != nil && savesBook(entries[last-1].step) {
				last--
			}
			// An if still open at Stop runs to the end of the steps: it
			// ends there, inside each row's steps.
			open := 0
			for _, e := range entries[first:last] {
				switch {
				case isStart(e.mark):
					open++
				case isEnd(e.mark) && open > 0:
					open--
				}
			}
			entries = slices.Concat(entries[:first], []entry{{mark: MarkEachStart, auto: true}}, entries[first:last],
				slices.Repeat([]entry{{mark: MarkIfEnd, auto: true}}, open), []entry{{mark: MarkEachEnd, auto: true}}, entries[last:])
		}
	}
	// A check in each row's steps of a number no column gave was made
	// from row one's values, as a total: it would hold for row one alone.
	in := false
	for i, e := range entries {
		switch {
		case e.mark == MarkEachStart:
			in = true
		case e.mark == MarkEachEnd:
			in = false
		case in && e.step != nil && slices.ContainsFunc(e.step.After, computed):
			s := *e.step
			s.After = slices.DeleteFunc(slices.Clone(s.After), computed)
			entries[i].step = &s
		}
	}
	return entries
}

// NoteEachOff is the kind of a draft's note that a person turned each
// row off: the steps play once, the row's values as inputs.
const NoteEachOff = "each_rows_off"

// NoteDroppedCheck is the kind of a draft's note on a check it left out,
// one made from row one's values that would hold for row one alone.
const NoteDroppedCheck = "dropped_check"

// computed reports whether check c shows a number no column of the row
// gave, as "$ 29.99", a total made from row one's items: a check of each
// row's steps that holds it would hold for row one alone.
func computed(c workflows.Check) bool {
	return c.Value != nil && !strings.Contains(*c.Value, "${{") && strings.ContainsAny(*c.Value, "0123456789")
}

// rowSteps are the steps played for each row, in order: those between the
// start and the end of each row's steps, to the end when it is left open.
func (r *Recording) rowSteps() []*Step {
	var out []*Step
	in := false
	for _, e := range r.rowsMarked() {
		switch {
		case e.mark == MarkEachStart:
			in = true
		case e.mark == MarkEachEnd:
			in = false
		case in && e.step != nil:
			out = append(out, e.step)
		}
	}
	return out
}

// lastSeen is the evidence of the last action of each row's steps, with
// those steps; nil when the rows have none.
func (r *Recording) lastSeen() (*protocol.Evidence, []*Step) {
	rows := r.rowSteps()
	if len(rows) == 0 || len(rows[len(rows)-1].behind) == 0 {
		return nil, rows
	}
	last := rows[len(rows)-1].behind
	return last[len(last)-1].Evidence, rows
}

// movesOn says what shows each row's steps ending on another screen than
// they start on, clearly: the last action of them made a dialog or a page
// appear. It is "" when nothing shows it.
func (r *Recording) movesOn() string {
	ev, _ := r.lastSeen()
	if ev == nil {
		return ""
	}
	for _, line := range ev.Changes {
		switch line = strings.TrimSpace(line); {
		case strings.HasPrefix(line, "+ dialog"):
			return "a dialog appeared once its last step was done, " + strings.TrimPrefix(line, "+ dialog ")
		case strings.HasPrefix(line, "+ page"):
			return "another page showed once its last step was done"
		}
	}
	return ""
}

// ticks reports whether each row's steps turn a box on or off, which the
// next row would find as this one left it.
func (r *Recording) ticks() bool {
	return slices.ContainsFunc(r.rowSteps(), func(s *Step) bool {
		return s.Click != nil && toggles[s.Click.Role] || s.Set != nil && toggles[s.Set.Role]
	})
}

// restarts reports whether each row starts where the first did, the
// for_each's restart: each_row: when a person or an agent said so, or,
// unless a person said not, when the evidence is clear that a second row
// could not start where the first ended (movesOn, ticks). What works for
// the first row must work for the next.
func (r *Recording) restarts() bool {
	return !r.noRestart && (r.restart || r.movesOn() != "" || r.ticks())
}

// endsElsewhere reports whether each row's steps may end on another
// screen than they start on, less clearly than movesOn: the screen their
// last action was done on did not show the first of the row's elements,
// and the action did not bring it back. With no such evidence it is not
// known, and false.
func (r *Recording) endsElsewhere() bool {
	ev, rows := r.lastSeen()
	if ev == nil || ev.Around == "" {
		return false
	}
	first := targetOfStep(rows[0].Step)
	if first == nil {
		return false
	}
	role, name := rawOf(rows[0])
	if name != "" && slices.ContainsFunc(ev.Changes, func(line string) bool { return says(line, "+", role, name) }) {
		return false
	}
	known := first.Name
	if known == "" || bound(known) {
		known = cmp.Or(first.ID, first.Label)
	}
	return known != "" && !strings.Contains(ev.Around, known)
}

// rawOf is a step's element as it was captured, its role and name before
// any binding to a row's column: what the evidence's lines call it.
func rawOf(s *Step) (role, name string) {
	if len(s.behind) > 0 {
		return s.behind[0].Target.Role, s.behind[0].Target.Name
	}
	if t := targetOfStep(s.Step); t != nil && !bound(t.Name) {
		return t.Role, t.Name
	}
	return "", ""
}

// says reports whether a line of evidence, of the kind sign gives ("+"
// appeared, "-" went), is about the element of role and name.
func says(line, sign, role, name string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), sign+" "+role+" "+strconv.Quote(name))
	return ok && (rest == "" || strings.HasPrefix(rest, " "))
}

// opens reports whether a press, step p, opened what step s, just after
// it, acts in, so that the two belong together: p is a click on the very
// element s acts on, as a field whose press opens its calendar; or p's
// evidence shows s's element appearing with it, as an option of the list
// it opened; or, with no evidence, p is a click on a field and s a pick
// in a list.
func opens(p, s *Step) bool {
	if p.Click == nil {
		return false
	}
	role, name := rawOf(s)
	pRole, pName := rawOf(p)
	if role == pRole && name == pName && name != "" {
		return true
	}
	seen := false
	for _, a := range p.behind {
		if a.Evidence == nil {
			continue
		}
		seen = true
		if name != "" && slices.ContainsFunc(a.Evidence.Changes, func(line string) bool { return says(line, "+", role, name) }) {
			return true
		}
	}
	return !seen && valueRoles[p.Click.Role] && s.Click != nil && (suggestionRoles[s.Click.Role] || pickRoles[s.Click.Role])
}

// block turns entries into steps until the end mark that closes open, and
// returns the entries after it.
func (r *Recording) block(entries []entry, open string, ids map[string]int) ([]workflows.Step, []entry, error) {
	var out []workflows.Step
	for len(entries) > 0 {
		e := entries[0]
		entries = entries[1:]
		switch e.mark {
		case "":
			out = append(out, r.sited(e.step))
		case MarkEachStart:
			inner, rest, err := r.block(entries, MarkEachEnd, ids)
			if err != nil {
				return nil, nil, err
			}
			entries = rest
			each := workflows.Step{Action: "For each row of the rows file.", ForEach: &workflows.ForEach{Rows: rowsInput, Steps: inner}}
			if r.restarts() {
				each.ForEach.Restart = workflows.RestartEachRow
			}
			each.ID = newID(ids, each)
			out = append(out, each)
		case MarkIfStart:
			inner, rest, err := r.block(entries, MarkIfEnd, ids)
			if err != nil {
				return nil, nil, err
			}
			entries = rest
			cond := *e.cond
			cond.Then = inner
			when := workflows.Step{Action: ifWords(cond), If: &cond, Timeout: e.timeout}
			when.ID = newID(ids, when)
			out = append(out, when)
		case open:
			return out, entries, nil
		default:
			return nil, nil, fmt.Errorf("a %s mark has no start", e.mark)
		}
	}
	// A start left open when the person stopped runs to the end of the
	// steps, as they would have marked its end there.
	return out, nil, nil
}

// sited is step s as the workflow writes it. A set of a sealed value in a
// browser page names the page's site, so a run types the value only into
// a page of that site, never into one of another site titled alike. On
// the start page's site it is the start page input, so a run given a test
// system's address follows it.
func (r *Recording) sited(s *Step) workflows.Step {
	site := workflows.SiteOf(s.page)
	sealed := workflows.Workflow{Inputs: append(slices.Clone(r.inputs),
		workflows.Input{Name: rowsInput, Type: workflows.TypeRows, SealedColumns: r.sealed})}
	if s.Set == nil || site == "" || !sealed.NamesSealed(s.Set.Value) {
		return s.Step
	}
	set := *s.Set
	set.Site = site
	if i := slices.IndexFunc(r.inputs, func(in workflows.Input) bool { return in.Name == startPage }); i >= 0 &&
		r.inputs[i].Default != nil && workflows.SiteOf(*r.inputs[i].Default) == site {
		set.Site = inputRef(startPage)
	}
	out := s.Step
	out.Set = &set
	return out
}

// MarkAt is one of a recording's marks as the panel shows it: its kind,
// how many steps come before it, what it does in words, and whether the
// draft set it by itself (Auto), no person.
type MarkAt struct {
	Kind string
	At   int
	Text string
	Auto bool
}

// Marks returns the recording's marks in order, each with the number of
// steps before it, so the panel shows them between the steps: a person's,
// and each row's start and end the draft sets by itself, which a person
// may remove as theirs.
func (r *Recording) Marks() []MarkAt {
	var out []MarkAt
	steps := 0
	for _, e := range r.rowsMarked() {
		switch {
		case e.step != nil:
			steps++
			continue
		case e.auto && e.mark == MarkIfEnd:
			continue // an if left open, ended with the rows' steps: its start is the mark to remove
		}
		text := map[string]string{MarkEachStart: "Each row's steps start here.", MarkEachEnd: "Each row's steps end here.",
			MarkIfEnd: "The if's steps end here."}[e.mark]
		switch {
		case e.mark == MarkIfStart:
			text = ifWords(*e.cond)
		case e.auto && e.mark == MarkEachStart:
			text = "Each row's steps start here, at the first step that uses a row's value, as the draft set."
		}
		out = append(out, MarkAt{Kind: e.mark, At: steps, Text: text, Auto: e.auto})
	}
	return out
}

// partner is the index of the mark that closes, or opens, the block whose
// mark is at index i of the entries, or -1 when it has none.
func (r *Recording) partner(i int) int {
	depth := 0
	if isStart(r.entries[i].mark) {
		for j := i + 1; j < len(r.entries); j++ {
			switch m := r.entries[j].mark; {
			case isStart(m):
				depth++
			case isEnd(m) && depth > 0:
				depth--
			case isEnd(m):
				return j
			}
		}
		return -1
	}
	for j := i - 1; j >= 0; j-- {
		switch m := r.entries[j].mark; {
		case isEnd(m):
			depth++
		case isStart(m) && depth > 0:
			depth--
		case isStart(m):
			return j
		}
	}
	return -1
}

// markEntry is the index in the entries of the mark numbered n, from 0,
// or -1.
func (r *Recording) markEntry(n int) int {
	for i, e := range r.entries {
		if e.step != nil {
			continue
		}
		if n == 0 {
			return i
		}
		n--
	}
	return -1
}

// nests refuses a mark of kind that would not nest as it is clicked, not
// at Stop: an end whose start is not the one open innermost, and each
// row's start inside another, as the rows' steps play once each.
func (r *Recording) nests(kind string) error {
	var open []string
	for _, e := range r.entries {
		switch {
		case isStart(e.mark):
			open = append(open, e.mark)
		case isEnd(e.mark) && len(open) > 0:
			open = open[:len(open)-1]
		}
	}
	inner := ""
	if len(open) > 0 {
		inner = open[len(open)-1]
	}
	switch {
	case kind == MarkEachStart && slices.Contains(open, MarkEachStart):
		return errors.New("each row's steps are started already: press End of each row first")
	case kind == MarkEachEnd && !slices.Contains(open, MarkEachStart):
		return errors.New("no each row's steps are started: press Start of each row first")
	case kind == MarkEachEnd && inner != MarkEachStart:
		return errors.New("an if inside each row's steps is still open: press End if first")
	case kind == MarkIfEnd && inner == "":
		return errors.New("no if is open: press Start if first")
	case kind == MarkIfEnd && inner != MarkIfStart:
		return errors.New("each row's steps inside the if are still open: press End of each row first")
	}
	return nil
}

// Accept takes the suggestion of kind. Find it first plays the steps after
// the search, to the end of the row's steps, only when the search does not
// show the row's value, looking for it up to 5 seconds.
func (r *Recording) Accept(kind string) error {
	all := r.suggestions()
	sg := slices.DeleteFunc(slices.Clone(all), func(s Suggestion) bool { return s.Kind != kind })
	switch {
	case kind == SuggestRestart && len(sg) == 0:
		return errors.New("nothing shows each row ending on another screen than it starts on")
	case kind == SuggestRestart:
		r.restart, r.noRestart = true, false
		return nil
	case kind != SuggestFindFirst:
		return fmt.Errorf("no suggestion %q: there are %s and %s", kind, SuggestFindFirst, SuggestRestart)
	case len(sg) == 0:
		return errors.New("there is no search on a row's value before a step that creates the record")
	}
	at := slices.IndexFunc(r.entries, func(e entry) bool { return e.step != nil && e.step.ID == sg[0].Step })
	search := r.entries[at].step
	shown := workflows.Target{Window: search.Click.Window, App: search.Click.App, Name: "${{ row." + sg[0].column + " }}"}
	end := len(r.entries)
	if i := slices.IndexFunc(r.entries[at:], func(e entry) bool { return e.mark == MarkEachEnd }); i >= 0 {
		end = at + i
	}
	r.entries = slices.Insert(r.entries, end, entry{mark: MarkIfEnd})
	r.entries = slices.Insert(r.entries, at+1, entry{mark: MarkIfStart, timeout: "5s",
		cond: &workflows.If{Shows: &workflows.Shown{Target: shown, Gone: true}}})
	return nil
}

// suggestions are the changes the person may accept: find it first, when
// a search on a row's value, on the page itself, comes before a button
// that creates the record, and the search is in no if. A search in a
// dialog is a picker's, which looks up a value to choose, not the record;
// a section whose name says "create" is no button.
func (r *Recording) suggestions() []Suggestion {
	out := r.findFirst()
	if rows := r.rowSteps(); !r.restarts() && !r.noRestart && r.endsElsewhere() {
		out = append(out, Suggestion{Kind: SuggestRestart, Step: rows[len(rows)-1].ID,
			Text: "Each row ends on another screen than it starts on: start each row from the start page."})
	}
	return out
}

// findFirst is the suggestion to find a record before creating it, when
// the recording shows one; nil otherwise.
func (r *Recording) findFirst() []Suggestion {
	steps := r.Steps()
	for i, s := range steps {
		if s.Set == nil || !strings.HasPrefix(s.Set.Value, "${{ row.") || i+1 >= len(steps) || inDialog(s.Set.Target) {
			continue
		}
		search := steps[i+1]
		if search.Click == nil || !hasWord(search.Click.Name, searchWords) {
			continue
		}
		at := slices.IndexFunc(r.entries, func(e entry) bool { return e.step != nil && e.step.ID == search.ID })
		if r.inIf(at) || at+1 < len(r.entries) && r.entries[at+1].mark == MarkIfStart {
			continue // taken already, or inside an if one made
		}
		if slices.ContainsFunc(steps[i+2:], func(c Step) bool {
			return c.Click != nil && pressRoles[c.Click.Role] && hasWord(c.Click.Name, createWords)
		}) {
			column := strings.TrimSuffix(strings.TrimPrefix(s.Set.Value, "${{ row."), " }}")
			return []Suggestion{{Kind: SuggestFindFirst, Step: search.ID, column: column, Text: fmt.Sprintf(
				"Find it first: create the record only when the search on %s shows none, so a row played twice is not created twice.", column)}}
		}
	}
	return nil
}

// inDialog reports whether t is inside a dialog or a window of the page,
// as a picker's Search and Select popup.
func inDialog(t workflows.Target) bool {
	return slices.ContainsFunc(t.In, func(c workflows.Container) bool { return c.Role == "dialog" || c.Role == "window" })
}

// inIf reports whether the entry at index at is inside an if: after an
// if's start whose end has not come before it.
func (r *Recording) inIf(at int) bool {
	depth := 0
	for _, e := range r.entries[:max(at, 0)] {
		switch e.mark {
		case MarkIfStart:
			depth++
		case MarkIfEnd:
			depth--
		}
	}
	return depth > 0
}

var (
	// suggestionRoles are the roles of what a field's list of suggestions
	// offers, a pick of which fills the field.
	suggestionRoles = map[string]bool{"option": true, "listitem": true, "menuitem": true}
	// pressRoles are the roles of what a person presses to make something
	// happen, as a create button: "text" is words a page takes presses on
	// with no role, as the browser extension names them.
	pressRoles = map[string]bool{"button": true, "link": true, "menuitem": true, "text": true}
	// modAliases are the other names of a modifier key, by the driver's
	// spelling of it: "cmd" is "super".
	modAliases = map[string]string{"cmd": "super", "command": "super", "meta": "super", "win": "super",
		"windows": "super", "control": "ctrl", "option": "alt"}
	// clickRoles are the controls the driver takes a press of Space on as
	// a click.
	clickRoles = map[string]bool{"button": true, "link": true, "menuitem": true, "menuitemcheckbox": true, "menuitemradio": true}
	// toggles are the roles of a control a click turns on or off, so a
	// second click turns it back.
	toggles = map[string]bool{"checkbox": true, "switch": true, "menuitemcheckbox": true}
	// pickRoles are the roles of what a click picks, which picking again
	// does not change.
	pickRoles = map[string]bool{"radio": true, "option": true, "listitem": true, "tab": true, "treeitem": true, "row": true, "cell": true}
	// searchWords and createWords name a control that searches and one
	// that starts a new record.
	searchWords = []string{"search", "find", "go", "look up"}
	createWords = []string{"create", "new", "add"}
	// idWord is a run of what a step's id may hold.
	idWord = regexp.MustCompile(`[a-z0-9]+`)
	// launcherLabel is what Windows' taskbar adds to an app's name in its
	// button's label: "Microsoft Edge - 1 running window pinned".
	launcherLabel = regexp.MustCompile(`(?i)\s+-\s+\d+\s+running\s+windows?|\s+pinned$`)
)

// hasWord reports whether name, in any capitals, is one of words or
// starts with one followed by a space or a colon.
func hasWord(name string, words []string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return slices.ContainsFunc(words, func(w string) bool {
		return name == w || strings.HasPrefix(name, w+" ") || strings.HasPrefix(name, w+":")
	})
}

// target is a captured target as a step carries it, each row text equal
// to a sample cell bound to that column, and the others left out when any
// is and tells the row apart; counts are how many rows showed each text as
// it was captured, nil when not known.
func (r *Recording) target(t protocol.Target, counts []int) workflows.Target {
	out := workflows.Target{Window: t.Window, App: t.App, Role: t.Role, Name: t.Name, ID: t.ID, Nth: t.Nth}
	if listRows[out.Role] {
		out.Name = positionless(out.Name)
	}
	// Nothing is found by a text holding a hidden value, nor a sealed
	// sample value, which no workflow's file may hold: a name is left
	// out, and a window keeps the part of its title before it.
	if masked(out.Name) || r.holdsSealed(out.Name) {
		out.Name = ""
	}
	for _, mark := range append(slices.Clone(masks), r.sealedCells()...) {
		out.Window, _, _ = strings.Cut(out.Window, mark)
	}
	// A page titled by the row's value, as search results by what was
	// searched for, is each row's own page.
	out.Window = r.bindText(strings.TrimSpace(out.Window), true)
	if masked(out.ID) || r.holdsSealed(out.ID) || r.idHoldsRow(out.ID) {
		out.ID = "" // an id made from a row's value names row one's element alone
	}
	out.Name = r.bindIn(out.Name)
	t.In = slices.DeleteFunc(slices.Clone(t.In), func(c protocol.Container) bool { return masked(c.Name) || r.holdsSealed(c.Name) })
	// A row's text that is a sealed cell whole is bound to its column
	// below; one holding it among other words is left out.
	t.Row = slices.DeleteFunc(slices.Clone(t.Row), func(text string) bool {
		return masked(text) || r.holdsSealed(text) && !bound(r.bind(text))
	})
	// The other ways to find it, each only when it holds nothing of the
	// sample row and nothing that looks secret: a way naming the sample's
	// own value would find the sample's element in every row.
	if r.plain(t.Label) {
		out.Label = t.Label
	}
	if r.plain(t.Placeholder) {
		out.Placeholder = t.Placeholder
	}
	if r.plain(t.Text) {
		out.Text = t.Text
	}
	for _, near := range t.Near {
		if near != "" && r.plain(near) {
			out.Near = append(out.Near, near)
		}
	}
	for _, c := range t.In {
		out.In = append(out.In, workflows.Container{Role: c.Role, Name: r.bindText(c.Name, true)})
	}
	// The element the person pressed for this one, as a box's label: in
	// the step's own window, its name bound to a column as a step's is.
	if t.Via != nil {
		via := r.target(*t.Via, nil)
		via.Window, via.App, via.Via = "", "", nil
		via.Name = r.bindName(via.Name)
		out.Via = &via
	}
	for _, text := range t.Row {
		out.Row = append(out.Row, r.bind(text))
	}
	// A row whose texts a column holds is keyed on those alone: the rest,
	// such as a bank's name beside its number, shows otherwise on another
	// row's. Unless none of them told the row apart when recorded, as a
	// bank's number shows on each of its branches: the rest, the branch's
	// name, is kept too, so the step names one row; but not a text made
	// from a column's value, as the branch's own number made from the
	// bank's, which changes with the row.
	apart := len(counts) != len(out.Row)
	var values []string
	for i, text := range out.Row {
		if !bound(text) {
			continue
		}
		values = append(values, strings.TrimSpace(t.Row[i]))
		if !apart {
			apart = counts[i] == 1
		}
	}
	if len(values) > 0 {
		out.Row = slices.DeleteFunc(out.Row, func(text string) bool {
			return !bound(text) && (apart || slices.ContainsFunc(values, func(v string) bool { return strings.Contains(text, v) }))
		})
	}
	// An element named by a cell, in a row no text of which is a cell
	// whole but one holds it among other words, as a search result's link
	// beside its heading "serde v1.0.229": the row is the result's own,
	// its other texts row one's data (a description, a count), and it is
	// keyed on the cell alone, which the element itself shows.
	if name := r.bind(t.Name); len(values) == 0 && bound(name) &&
		slices.ContainsFunc(out.Row, func(text string) bool { return r.bindText(text, false) != text }) {
		out.Row = []string{name}
	}
	for i, text := range out.Row {
		out.Row[i] = r.bindText(text, true)
	}
	return out
}

// listRows are the roles of a list's rows, as a read gives them: a
// table's, a list's, a tree's, a list box's options.
var listRows = map[string]bool{"row": true, "listitem": true, "treeitem": true, "option": true}

// listPlace finds a row's place in its list among its words, as "408 of
// 1000", which a virtualized list shows on each row.
var listPlace = regexp.MustCompile(`(^|\s)\d+ of \d+(\s|$)`)

// positionless is a row's name without its place in its list ("408 of
// 1000"): the place changes as the list does, so a step names the row by
// its words alone, and the runner finds a row named with its place by
// them (positionless in internal/runner/screen.go).
func positionless(name string) string {
	return strings.Join(strings.Fields(listPlace.ReplaceAllString(name, " ")), " ")
}

// bindIn is text with a sample cell found inside it bound to its column,
// as "Select Public" for the row's leaf Public is "Select ${{ row.leaf
// }}", so each row names its own: only a cell of three characters or
// more, which few texts hold by chance, of one column alone, never a
// sealed one, and only in a text with no expression of its own. A text
// that is the cell whole is left to bind and bindName.
func (r *Recording) bindIn(text string) string { return r.bindText(text, false) }

// bindText is bindIn, which with whole also binds a text that is the cell
// whole, as a container named for the row's person: a target's own name
// is bound so by bindName, a set's value by bind.
func (r *Recording) bindText(text string, whole bool) string {
	if strings.Contains(text, "${{") {
		return text
	}
	var column, cell string
	for _, c := range r.columns {
		v := strings.TrimSpace(r.sample[c])
		if slices.Contains(r.sealed, c) || utf8.RuneCountInString(v) < 3 || !strings.Contains(text, v) {
			continue
		}
		if column != "" {
			return text // two columns' cells: which one it shows is not known
		}
		column, cell = c, v
	}
	if column == "" || !whole && strings.TrimSpace(text) == cell {
		return text
	}
	return strings.ReplaceAll(text, cell, "${{ row."+column+" }}")
}

// bindTitle is a choice's value, the words of the option chosen, as the
// column alone when they are one column's sample cell, of three
// characters or more, then a description after a space, as a search's
// suggestion "Ada Lovelace English mathematician (1815–1852)": each row's
// suggestion has a description of its own, and the run picks the option
// that starts with the row's value.
func (r *Recording) bindTitle(value string) string {
	if bound(value) {
		return value
	}
	column := ""
	for _, c := range r.columns {
		v := strings.TrimSpace(r.sample[c])
		if slices.Contains(r.sealed, c) || utf8.RuneCountInString(v) < 3 || !strings.HasPrefix(value, v+" ") {
			continue
		}
		if column != "" {
			return value // two columns' cells: which one it shows is not known
		}
		column = c
	}
	if column == "" {
		return value
	}
	return "${{ row." + column + " }}"
}

// idHoldsRow reports whether an element's id is made from a sample cell
// of three characters or more, as add-to-cart-sauce-labs-backpack from
// "Sauce Labs Backpack": the next row's element has another id.
func (r *Recording) idHoldsRow(id string) bool {
	slug := func(text string) string {
		return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(text), "-"), "-")
	}
	id = slug(id)
	return id != "" && slices.ContainsFunc(r.columns, func(c string) bool {
		v := strings.TrimSpace(r.sample[c])
		return utf8.RuneCountInString(v) >= 3 && strings.Contains(id, slug(v))
	})
}

// nonWord finds each run of characters other than letters and digits.
var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// plain reports whether text may be kept in the workflow's file as a way
// to find an element in any row: it holds none of the sample row's cells
// of two characters or more, sealed or not, nothing that looks like a
// secret, and no expression or reference of its own.
func (r *Recording) plain(text string) bool {
	if guard.LooksSecret(text) || strings.Contains(text, "${{") || strings.Contains(text, "⟪") {
		return false
	}
	return !slices.ContainsFunc(r.columns, func(c string) bool {
		cell := strings.TrimSpace(r.sample[c])
		return utf8.RuneCountInString(cell) >= 2 && strings.Contains(strings.ToLower(text), strings.ToLower(cell))
	})
}

// bound reports whether a text is a row's column, as bind writes one.
func bound(text string) bool {
	return strings.HasPrefix(text, "${{ row.")
}

// bind is a value as a step writes it: a row's column when it equals the
// sample's cell of one, else the value itself, with a sealed sample value
// in it as its column, "Saved ${{ row.account_number }}", as no workflow's
// file may hold one.
func (r *Recording) bind(value string) string {
	v := strings.TrimSpace(value)
	for _, c := range r.columns {
		if v != "" && strings.TrimSpace(r.sample[c]) == v {
			return "${{ row." + c + " }}"
		}
	}
	for _, c := range r.sealed {
		if cell := strings.TrimSpace(r.sample[c]); cell != "" {
			value = strings.ReplaceAll(value, cell, "${{ row."+c+" }}")
		}
	}
	return value
}

// bindAdded is text added at the end of a field, as bind and bindIn write
// a value, with the line breaks and spaces around it kept ("\nCall the
// bank" is "\n${{ row.task }}"): typed, they are new lines and spaces. Of
// those, the ones a bound cell holds itself are left to it, as "Note for "
// typed whole is its column alone.
func (r *Recording) bindAdded(text string) string {
	core := strings.TrimSpace(text)
	if core == "" {
		return text
	}
	at := strings.Index(text, core)
	lead, trail := text[:at], text[at+len(core):]
	value := r.bindIn(r.bind(core))
	if column, ok := strings.CutPrefix(value, "${{ row."); ok && strings.HasSuffix(column, " }}") {
		cell := r.sample[strings.TrimSuffix(column, " }}")]
		lead = strings.TrimSuffix(lead, cell[:len(cell)-len(strings.TrimLeft(cell, " \t\n"))])
		trail = strings.TrimPrefix(trail, cell[len(strings.TrimRight(cell, " \t\n")):])
	}
	return lead + value + trail
}

// sealedCells are the sample row's sealed cells, each as the recording
// holds it: the value, or, in a recording made again (Restored), its
// column's reference.
func (r *Recording) sealedCells() []string {
	var out []string
	for _, c := range r.sealed {
		if cell := strings.TrimSpace(r.sample[c]); cell != "" {
			out = append(out, cell)
		}
	}
	return out
}

// holdsSealed reports whether text holds one of the sample row's sealed
// cells.
func (r *Recording) holdsSealed(text string) bool {
	return slices.ContainsFunc(r.sealedCells(), func(cell string) bool { return strings.Contains(text, cell) })
}

// bindName is an element's name as a click names it: a row's column when
// the whole name, spaces at either end aside, is the sample's cell of that
// column alone, as a radio "Male" for a gender, so each row clicks its
// own; else the name itself. A sealed column, a cell of under two
// characters, which many names would equal by chance, and a value two
// columns share are never taken.
func (r *Recording) bindName(name string) string {
	v := strings.TrimSpace(name)
	if utf8.RuneCountInString(v) < 2 {
		return name
	}
	matched := slices.DeleteFunc(slices.Clone(r.columns), func(c string) bool {
		return slices.Contains(r.sealed, c) || strings.TrimSpace(r.sample[c]) != v
	})
	if len(matched) != 1 {
		return name
	}
	return "${{ row." + matched[0] + " }}"
}

// sealedInput is the sealed input a password field named field takes, as
// its value is never read: the input is added once, named after the
// field, within a name's 40 characters.
func (r *Recording) sealedInput(field string) string {
	name := strings.Join(idWord.FindAllString(strings.ToLower(field), -1), "_")
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "secret_" + name
	}
	name = strings.TrimSuffix(name[:min(len(name), 40)], "_")
	if !slices.ContainsFunc(r.inputs, func(in workflows.Input) bool { return in.Name == name }) {
		r.inputs = append(r.inputs, workflows.Input{Name: name, Type: workflows.TypeSealed})
	}
	return inputRef(name)
}

// forgetCopy forgets the copy kept under name, its step deleted: each
// field set from it is set again to the value it was given, as it was
// recorded, so no step reads a value nothing keeps.
func (r *Recording) forgetCopy(name string) {
	for value, kept := range r.copies {
		if kept != name {
			continue
		}
		delete(r.copies, value)
		for _, e := range r.entries {
			if s := e.step; s != nil && s.Set != nil && s.Set.Value == capturedRef(name) {
				s.Set.Value = r.bind(value)
				s.Action = setWords(protocol.CapturedSet, s.Set.Target, s.Set.Value)
			}
		}
	}
}

// inputRef is the reference to the input named name: "${{ inputs.name }}".
func inputRef(name string) string { return "${{ inputs." + name + " }}" }

// capturedRef is the reference to the value a find keeps under name:
// "${{ captured.name }}".
func capturedRef(name string) string { return "${{ captured." + name + " }}" }

// captureName is the name a copy's value is kept under, from the words of
// the element it was copied from, such as "reference", with a number
// after it when taken.
func (r *Recording) captureName(field string) string {
	name := strings.Join(idWord.FindAllString(strings.ToLower(field), -1), "_")
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "copied_" + name
	}
	name = strings.TrimSuffix(name[:min(len(name), 32)], "_")
	taken := func(n string) bool { return slices.Contains(slices.Collect(maps.Values(r.copies)), n) }
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s_%d", strings.TrimRight(name, "_0123456789"), i)
	}
	return name
}

// dropUnusedInputs drops the inputs no step uses any more, as when a
// password field's step is given a vault secret instead, or the step
// opening the start page is deleted.
func (r *Recording) dropUnusedInputs() {
	r.inputs = slices.DeleteFunc(r.inputs, func(in workflows.Input) bool {
		ref := inputRef(in.Name)
		return !slices.ContainsFunc(r.Steps(), func(s Step) bool {
			return s.Set != nil && s.Set.Value == ref || s.Open != nil && slices.Contains(s.Open.URLs, ref)
		})
	})
}

// startPage is the input holding the address a browser recording opens
// first.
const startPage = "start_page"

// openPage makes a recording whose first action is in app's page, at
// address page, start by opening app on it, before any mark: a run on a
// computer nobody prepared opens the page the person began on. When the
// person opened the browser from the launcher first, that step opens the
// page. Keys and values in the browser's own parts before the page, as an
// address typed into its address bar and the Enter after it, give way to
// the open, which plays whatever the browser names its bar; a click there,
// as on a bookmark, is kept, and the page is then not opened. The address is
// an input whose default is page, so a run can give another, as a test
// system's or production's. A page seen after any other action opens
// nothing. A sealed sample value in the address is written as its
// column's reference, as no workflow's file may hold one.
func (r *Recording) openPage(app, page string) bool {
	page = r.unsealedText(page)
	steps := r.Steps()
	launched := len(steps) > 0 && steps[0].Open != nil && steps[0].Open.App == app && len(steps[0].Open.URLs) == 0
	n := 0
	if launched {
		n = 1
	}
	for n < len(steps) && (steps[n].Set != nil || steps[n].Press != nil) && steps[n].app == app && steps[n].page == "" {
		n++
	}
	if n < len(steps) {
		return false
	}
	r.inputs = append(r.inputs, workflows.Input{Name: startPage, Type: workflows.TypeText, Default: &page})
	urls := []string{inputRef(startPage)}
	action := fmt.Sprintf("Open %s at the start page.", app)
	var open *Step
	if launched {
		open = r.entries[r.entryOf(0)].step
		open.Open.URLs, open.Action = urls, action
	} else {
		open = &Step{Step: workflows.Step{Action: action, Open: &workflows.Open{App: app, URLs: urls}}, Matches: 1}
		open.ID = newID(r.ids, open.Step)
		r.entries = slices.Insert(r.entries, 0, entry{step: open})
	}
	r.entries = slices.DeleteFunc(r.entries, func(e entry) bool { return e.step != nil && e.step != open })
	return true
}

// navigate makes a page the person reached through the browser app's own
// bar, at address, an open of the browser at that address: the text typed
// into the bar and the Enter after it, the steps just before in the
// browser's own parts, give way to it. As the recording's first action,
// it opens the start page. A sealed sample value in the address is written
// as its column's reference.
func (r *Recording) navigate(app, address string) {
	address = r.unsealedText(address)
	if app == "" || address == "" || r.intoLastOpen(app, address) || r.openPage(app, address) {
		return
	}
	for len(r.entries) > 0 {
		s := r.lastStep()
		if s == nil || s.Set == nil && s.Press == nil || s.app != app || s.page != "" {
			break
		}
		r.entries = r.entries[:len(r.entries)-1]
	}
	s := &Step{Step: workflows.Step{Action: fmt.Sprintf("Open %s at %s.", app, address), Open: &workflows.Open{App: app, URLs: []string{address}}},
		Matches: 1, app: app}
	s.Guide, r.note = r.note, ""
	s.ID = newID(r.ids, s.Step)
	r.entries = append(r.entries, entry{step: s})
}

// intoLastOpen reports whether a navigation to address in app is taken by
// the last step, an open of app at one address with nothing after it.
// It is the same page told again when the host is the same: the driver
// tells it from the bar's text ("chatgpt.com") and the extension from the
// page's address once it loads ("https://chatgpt.com/"), and the open
// takes the address with its scheme, the page's. Another host is an
// address corrected, as one mistyped: the open goes there instead, as a
// run never needs the first page.
func (r *Recording) intoLastOpen(app, address string) bool {
	s := r.lastStep()
	if s == nil || s.Open == nil || s.Open.App != app || len(s.Open.URLs) != 1 {
		return false
	}
	was := s.Open.URLs[0]
	in := slices.IndexFunc(r.inputs, func(in workflows.Input) bool { return was == inputRef(in.Name) && in.Default != nil })
	if in >= 0 {
		was = *r.inputs[in].Default
	}
	if host(was) != "" && host(was) == host(address) && !strings.Contains(address, "://") {
		return true // the bar's text after the page's own address
	}
	switch {
	case in >= 0:
		r.inputs[in].Default = &address
	default:
		s.Open.URLs[0], s.Action = address, fmt.Sprintf("Open %s at %s.", app, address)
	}
	return true
}

// host is an address's host, lower case, "www." aside; an address typed
// with no scheme, "chatgpt.com/c", is read as https.
func host(address string) string {
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// newID is a new step id, from what step s does and the name it acts on,
// such as "click-create", "set-account-name" or "each-row", with a number
// after it when ids, the count of each taken so far, has it.
func newID(ids map[string]int, s workflows.Step) string {
	words := func(name string) string {
		return strings.Join(idWord.FindAllString(strings.ToLower(name), -1), "-")
	}
	var base string
	switch {
	case s.ForEach != nil:
		base = "each-row"
	case s.If != nil:
		base = "only-when"
	case s.Open != nil:
		base = "open"
	case s.Find != nil:
		base = "keep-" + words(s.Find.Name)
	case s.Click != nil:
		base = "click-" + words(s.Click.Name)
	case s.Set != nil:
		base = "set-" + words(s.Set.Name)
	case s.Press != nil:
		base = "press-" + words(s.Press.Keys)
	case s.WaitFor != nil:
		base = "wait-" + words(s.WaitFor.Name)
	case s.Hover != nil:
		base = "point-" + words(s.Hover.Name)
	case s.Excel != nil:
		base = "excel-" + words(s.Excel.Do)
	}
	base = strings.TrimSuffix(base[:min(len(base), 56)], "-")
	ids[base]++
	if n := ids[base]; n > 1 {
		return base + "-" + strconv.Itoa(n)
	}
	return base
}

// launching is the last launcher click still waiting for the app it
// opened, or nil: the steps after it, as a key pressed while the app
// was starting, may name no app.
func (r *Recording) launching() *Step {
	for _, e := range slices.Backward(r.entries) {
		if e.step != nil && e.step.launcher {
			return e.step
		}
	}
	return nil
}

// lastStep is the recording's last entry when it is a step, or nil.
func (r *Recording) lastStep() *Step {
	if n := len(r.entries); n > 0 {
		return r.entries[n-1].step
	}
	return nil
}

// entryOf is the index among the entries of the step numbered n, or -1.
func (r *Recording) entryOf(n int) int {
	for i, e := range r.entries {
		if e.step == nil {
			continue
		}
		if n == 0 {
			return i
		}
		n--
	}
	return -1
}

// opened reports whether a step on target t comes in a window or popup
// the step before opened: one opened by a click or an open, in another
// window or another outermost container.
func opened(before *Step, t workflows.Target) bool {
	var prev workflows.Target
	switch {
	case before.Open != nil:
		return true
	case before.Click != nil:
		prev = before.Click.Target
	default:
		return false
	}
	return prev.Window != t.Window || outermost(prev) != outermost(t)
}

// outermost is a target's outermost container, or none.
func outermost(t workflows.Target) workflows.Container {
	if len(t.In) == 0 {
		return workflows.Container{}
	}
	return t.In[0]
}

// sameTarget reports whether two targets name the same element.
func sameTarget(a, b workflows.Target) bool {
	return a.Window == b.Window && a.App == b.App && a.Role == b.Role && a.Name == b.Name && a.ID == b.ID && a.Nth == b.Nth &&
		slices.Equal(a.In, b.In) && slices.Equal(a.Row, b.Row)
}

// usesRows reports whether a step among steps, or within them, uses a
// row's value.
func usesRows(steps []workflows.Step) bool {
	return slices.ContainsFunc(steps, func(s workflows.Step) bool {
		return s.ForEach != nil || s.ReadsRow() || s.If != nil && (usesRows(s.If.Then) || usesRows(s.If.Else))
	})
}

// clickWords is a click's action in words: `Click "Create".`, or for a
// pick in a list, the row it picks.
func clickWords(t workflows.Target) string {
	if len(t.Row) > 0 {
		return fmt.Sprintf("Click %s in the row showing %s.", called(t), valueWords(t.Row))
	}
	return fmt.Sprintf("Click %s.", called(t))
}

// called is how a step's words name its target's element: by its name in
// quotes, or a row's column as "the row's gender"; with none, by its role
// and its id, or its role alone, never "".
func called(t workflows.Target) string {
	role := cmp.Or(t.Role, "element")
	switch {
	case bound(t.Name):
		return valueWords([]string{t.Name})
	case t.Name != "":
		return strconv.Quote(t.Name)
	case t.ID != "":
		return fmt.Sprintf("the %s %q", role, t.ID)
	}
	return "the " + role
}

// setWords is a set's action in words: what goes in which field, a
// choice's option in a dropdown.
func setWords(kind string, t workflows.Target, value string) string {
	if kind == protocol.CapturedChoose || t.Role == "combobox" {
		return fmt.Sprintf("Choose %s in %s.", valueWords([]string{value}), called(t))
	}
	return fmt.Sprintf("Put %s in %s.", valueWords([]string{value}), called(t))
}

// ifWords is an if's action in words.
func ifWords(c workflows.If) string {
	switch {
	case c.Shows != nil && c.Shows.Gone:
		return fmt.Sprintf("Only when %s does not show.", valueWords([]string{c.Shows.Name}))
	case c.Shows != nil:
		return fmt.Sprintf("Only when %s shows.", valueWords([]string{c.Shows.Name}))
	}
	when := strings.TrimSuffix(strings.TrimPrefix(c.When, "${{ "), " }}")
	return "Only when " + rowWord.ReplaceAllString(when, "the row's $1") + "."
}

// rowWord finds a row's column in an expression, as "row.amount".
var rowWord = regexp.MustCompile(`\brow\.([A-Za-z0-9_-]+)`)

// valueWords writes values as a person reads them: a row's column as "the
// row's bank", a secret as itself, a text in quotes, a comma apart.
func valueWords(values []string) string {
	var out []string
	for _, v := range values {
		if col, ok := strings.CutPrefix(v, "${{ row."); ok {
			out = append(out, "the row's "+strings.TrimSuffix(col, " }}"))
			continue
		}
		if in, ok := strings.CutPrefix(v, "${{ inputs."); ok {
			out = append(out, "the input "+strings.TrimSuffix(in, " }}"))
			continue
		}
		if strings.HasPrefix(v, "⟪") {
			out = append(out, v)
			continue
		}
		out = append(out, strconv.Quote(v))
	}
	return strings.Join(out, ", ")
}
