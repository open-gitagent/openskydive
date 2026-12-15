// A fix to a workflow from what the agent did for a step it took over in a
// run: the steps it did to get the screen ready, put just before the step.
// Nothing else changes: no recorded step is removed, moved or changed.

package recordings

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// Fix is a change a run suggests to a workflow: the step the agent took
// over, the steps put before it, the values those put that are the same
// for every row (none the row gave), and the workflow's file with them.
type Fix struct {
	Step    string
	Added   []workflows.Step
	Literal []string
	Text    string
	// Renamed says, for a fix that names a step's element another way,
	// what it is now named by; "" for a fix that adds steps.
	Renamed string
}

// Heal makes the fix the agent's actions did for step in the workflow
// whose file is file, in row n, from 1, whose plain cells are row (0 and
// nil outside one). The actions it did to get the screen ready become steps just
// before step, in the same block, as a recording makes a person's actions
// steps: a value equal to one of the row's cells is that column's, this
// row's sealed cell's reference is that column too and a sealed input's
// that input, an element named by a cell is named by that column, and a
// click checks what it acts on is there before it acts, as a recorded
// submit does. A fix holding any other reference, as another row's
// sealed cell, is none.
//
// A fix only adds steps: no step is removed, moved or changed. It is made
// only when it is sure: the agent's last action must be the step itself,
// as written (its keys, its value, its button) and on the element and in
// the window the step names (a row's value there filled with the row's),
// no action before it may act on that element, and no step it adds may be
// one the workflow already does just before step, which played twice
// would do twice. Otherwise, or for a step the workflow does not have,
// there is no fix, and the error says why.
func Heal(file, step string, did []protocol.Captured, n int, row map[string]string) (Fix, error) {
	w, err := workflows.Parse([]byte(file))
	if err != nil {
		return Fix{}, fmt.Errorf("read the workflow: %w", err)
	}
	list, at, inEach := stepIn(&w.Steps, step, false)
	if list == nil {
		return Fix{}, fmt.Errorf("the workflow has no step %q", step)
	}
	s := &(*list)[at]
	var columns, sealed []string
	if in := w.RowsInput(); in != nil && inEach {
		columns, sealed = in.Columns, in.SealedColumns
	} else {
		n, row = 0, nil
	}
	// The step's texts are filled as the agent was given them: the row's
	// plain cells, and its sealed ones as this row's references.
	cells := map[string]string{}
	maps.Copy(cells, row)
	for _, c := range sealed {
		if n > 0 {
			cells[c] = workflows.Reference(fmt.Sprintf("%s_%d", c, n))
		}
	}
	values := workflows.Values{Row: cells}
	// The last action must be the step itself, as written and where it
	// names: anything else, as an Enter that did a click's work, or the
	// step done on another element, only a person can judge.
	if len(did) == 0 {
		return Fix{}, fmt.Errorf("the agent's actions for step %s were not kept: a person must look", step)
	}
	if err := itself(s, did[len(did)-1], values); err != nil {
		return Fix{}, fmt.Errorf("the agent's last action was not step %s itself: %w: a person must look", step, err)
	}
	ready := did[:len(did)-1]
	own := *elementOf(s)
	own.Name, _ = values.Fill(own.Name) // itself filled it already
	for _, c := range ready {
		if ownElement(own, c.Target) {
			return Fix{}, fmt.Errorf("the agent acted on step %s's own element before the step: a person must look", step)
		}
	}
	r := New(columns, sealed, row)
	for _, c := range ready {
		if c.Kind == protocol.CapturedClick {
			c.Submits = true // checked before it acts, as it may move the form on
		}
		c.Value = unsealed(c.Value, n, sealed, w)
		r.Add(c)
	}
	f := Fix{Step: step}
	taken := ids(w.Steps)
	for _, added := range r.Steps() {
		added.ID = freeID(added.ID, taken)
		taken[added.ID] = true
		byRow(&added.Step, row)
		f.Added = append(f.Added, added.Step)
		if v := added.Set; v != nil && inEach && !strings.Contains(v.Value, "${{") && !strings.Contains(v.Value, "⟪") {
			f.Literal = append(f.Literal, v.Value)
		}
	}
	if len(f.Added) == 0 {
		return Fix{}, errors.New("what the agent did changes nothing: it did the step alone")
	}
	before := justBefore(w.Steps, step, len(f.Added))
	for _, a := range f.Added {
		if slices.ContainsFunc(before, func(b workflows.Step) bool { return alike(b, a) }) {
			// Played with the fix, it would be done twice, as a Next pressed
			// twice skips a page.
			return Fix{}, fmt.Errorf("the workflow already does part of it just before step %s: a person must look", step)
		}
	}
	known := w.Secrets()
	*list = slices.Insert(*list, at, f.Added...)
	// Any other reference is a value the workflow does not hold for every
	// row: another row's sealed cell, which would type that row's value in
	// each, or one the guard found on the screen.
	if i := slices.IndexFunc(w.Secrets(), func(name string) bool { return !slices.Contains(known, name) }); i >= 0 {
		return Fix{}, fmt.Errorf("the agent used %s, a value the workflow does not hold for every row: a person must look",
			workflows.Reference(w.Secrets()[i]))
	}
	b, err := workflows.Marshal(w)
	if err != nil {
		return Fix{}, fmt.Errorf("write the workflow: %w", err)
	}
	if _, err := workflows.Parse(b); err != nil {
		return Fix{}, fmt.Errorf("the fixed workflow breaks a rule: %w", err)
	}
	f.Text = string(b)
	return f, nil
}

// Mend puts into the recording, just before step, the steps the agent's
// actions did for it while the recording's draft was tried, in row n,
// whose plain cells are row: the fix Heal makes of the draft, under Heal's
// rules, and returned. It is for a stopped recording.
//
// The recording's draft must then be the very file Heal made: where it is
// not, as for the first of a row's steps, which the added ones would
// stand before and outside the rows, nothing is put in and the error says
// a person must look.
func (r *Recording) Mend(step string, did []protocol.Captured, n int, row map[string]string) (Fix, error) {
	d, err := r.Finish("draft", "windows")
	if err != nil {
		return Fix{}, fmt.Errorf("the draft cannot be made, so nothing is put in: %w", err)
	}
	f, err := Heal(d.Text, step, did, n, row)
	if err != nil {
		return Fix{}, err
	}
	at := r.entryByID(step)
	if at < 0 {
		return Fix{}, fmt.Errorf("the recording has no step %q", step)
	}
	added := make([]entry, len(f.Added))
	for i, s := range f.Added {
		added[i] = entry{step: &Step{Step: s, Matches: 1}} // the agent acted on one element: the runner checked the step after
	}
	r.entries = slices.Insert(r.entries, at, added...)
	if after, err := r.Finish("draft", "windows"); err != nil || after.Text != f.Text {
		r.entries = slices.Delete(r.entries, at, at+len(added))
		return Fix{}, fmt.Errorf("the steps cannot be put before step %s as the recording stands: a person must look", step)
	}
	return f, nil
}

// unsealed is a value the agent typed as the workflow writes it: row n's
// sealed cell's reference, ⟪account_number_2⟫ in row 2, is that column,
// ${{ row.account_number }}, so each row types its own; a sealed input's,
// ⟪approver_pin⟫, is that input. Any other value is as it is.
func unsealed(value string, n int, sealed []string, w *workflows.Workflow) string {
	for _, c := range sealed {
		if n > 0 && value == workflows.Reference(fmt.Sprintf("%s_%d", c, n)) {
			return "${{ row." + c + " }}"
		}
	}
	for _, in := range w.Inputs {
		if in.Type == workflows.TypeSealed && value == workflows.Reference(in.Name) {
			return inputRef(in.Name)
		}
	}
	return value
}

// FoundBy makes the fix for step of the workflow in file whose element a
// run found by way, one of protocol's Way words, after its role and name
// found none or several: the step names its element by that way alone, the
// name, and the id unless that is the way, that found nothing left out.
// Nothing else changes. There is none for a step that does not give that
// way, nor for the neighbours, which name no element by themselves.
func FoundBy(file, step, way string) (Fix, error) {
	w, err := workflows.Parse([]byte(file))
	if err != nil {
		return Fix{}, fmt.Errorf("read the workflow: %w", err)
	}
	list, at, _ := stepIn(&w.Steps, step, false)
	if list == nil {
		return Fix{}, fmt.Errorf("the workflow has no step %q", step)
	}
	t := targetOfStep((*list)[at])
	if t == nil {
		return Fix{}, fmt.Errorf("step %s names no element", step)
	}
	by := map[string]string{protocol.WayID: t.ID, protocol.WayLabel: t.Label, protocol.WayPlaceholder: t.Placeholder, protocol.WayText: t.Text}[way]
	if by == "" {
		return Fix{}, fmt.Errorf("step %s cannot be named by its %s alone: a person must look", step, way)
	}
	t.Name = ""
	switch way {
	case protocol.WayID:
	case protocol.WayLabel:
		t.ID = ""
	case protocol.WayPlaceholder:
		t.ID, t.Label = "", ""
	case protocol.WayText:
		t.ID, t.Label, t.Placeholder = "", "", ""
	}
	b, err := workflows.Marshal(w)
	if err != nil {
		return Fix{}, fmt.Errorf("write the workflow: %w", err)
	}
	if _, err := workflows.Parse(b); err != nil {
		return Fix{}, fmt.Errorf("the fixed workflow breaks a rule: %w", err)
	}
	return Fix{Step: step, Text: string(b), Renamed: fmt.Sprintf("step %s finds its element by its %s, %q", step, way, by)}, nil
}

// stepIn finds the step with id among steps, or in a block of theirs: the
// list it is in, its place there, and whether that list plays for each
// row; nil when no step has id. inEach says steps play for each row.
func stepIn(steps *[]workflows.Step, id string, inEach bool) (*[]workflows.Step, int, bool) {
	for i := range *steps {
		s := &(*steps)[i]
		if s.ID == id {
			return steps, i, inEach
		}
		if inner := forEachSteps(s); inner != nil {
			if list, at, each := stepIn(inner, id, true); list != nil {
				return list, at, each
			}
		}
		for _, inner := range []*[]workflows.Step{ifThen(s), ifElse(s)} {
			if inner == nil {
				continue
			}
			if list, at, each := stepIn(inner, id, inEach); list != nil {
				return list, at, each
			}
		}
	}
	return nil, 0, false
}

// place is where a step is: the list it is in, its index there, and
// whether the list is a for_each's, played once for each row.
type place struct {
	list []workflows.Step
	at   int
	each bool
}

// pathTo returns the places from the workflow's top to the step with id,
// outermost first, or nil when no step has id.
func pathTo(list []workflows.Step, id string) []place {
	for i := range list {
		s := &list[i]
		if s.ID == id {
			return []place{{list: list, at: i}}
		}
		var inner [][]workflows.Step
		if s.ForEach != nil {
			inner = append(inner, s.ForEach.Steps)
		}
		if s.If != nil {
			inner = append(inner, s.If.Then, s.If.Else)
		}
		for k, steps := range inner {
			if p := pathTo(steps, id); p != nil {
				p[0].each = s.ForEach != nil && k == 0
				return append([]place{{list: list, at: i}}, p...)
			}
		}
	}
	return nil
}

// justBefore returns the steps that act and may play in the n places just
// before the step with id, in any run: those before it in its list and,
// while they are fewer than n, those before the block it is in; in a
// for_each, also the end of the row before. An if among them gives the end
// of each branch, as either may have played.
func justBefore(steps []workflows.Step, id string, n int) []workflows.Step {
	path := pathTo(steps, id)
	var out []workflows.Step
	for k := len(path) - 1; k >= 0 && n > 0; k-- {
		p := path[k]
		got, left := tail(p.list[:p.at], n)
		out = append(out, got...)
		if p.each {
			ended, _ := tail(p.list, left)
			out = append(out, ended...)
		}
		n = left
	}
	return out
}

// tail returns the steps that act among the last n places of list, and
// how many places are still to look at before it. An if gives the end of
// both branches and takes the places of its shorter one, as it may play
// that; a for_each gives the end of its steps.
func tail(list []workflows.Step, n int) ([]workflows.Step, int) {
	var out []workflows.Step
	for i := len(list) - 1; i >= 0 && n > 0; i-- {
		s := list[i]
		switch {
		case s.ForEach != nil:
			var got []workflows.Step
			got, n = tail(s.ForEach.Steps, n)
			out = append(out, got...)
		case s.If != nil:
			then, left := tail(s.If.Then, n)
			other, otherLeft := tail(s.If.Else, n)
			out = slices.Concat(out, then, other)
			n = max(left, otherLeft)
		default:
			out = append(out, s)
			n--
		}
	}
	return out, n
}

// alike reports whether steps a and b do the same: the same kind of action
// on the same element, with the same value or keys.
func alike(a, b workflows.Step) bool {
	switch {
	case a.Click != nil && b.Click != nil:
		return a.Click.Role == b.Click.Role && a.Click.Name == b.Click.Name
	case a.Set != nil && b.Set != nil:
		return a.Set.Role == b.Set.Role && a.Set.Name == b.Set.Name && a.Set.Value == b.Set.Value
	case a.Press != nil && b.Press != nil:
		return a.Press.Keys == b.Press.Keys && a.Press.Name == b.Press.Name
	}
	return false
}

// byRow names step s's element by the row's column when the row's value is
// its name, as a link showing the account, so each row acts on its own;
// its words say so.
func byRow(s *workflows.Step, row map[string]string) {
	t := elementOf(s)
	if t == nil {
		return
	}
	for _, col := range slices.Sorted(maps.Keys(row)) {
		if v := row[col]; v != "" && t.Name == v {
			t.Name = "${{ row." + col + " }}"
			break
		}
	}
	switch {
	case s.Click != nil:
		s.Action = clickWords(*t)
	case s.Set != nil:
		s.Action = setWords(protocol.CapturedSet, *t, s.Set.Value)
	}
}

// forEachSteps, ifThen and ifElse are the steps inside step s's block,
// nil when it has none.
func forEachSteps(s *workflows.Step) *[]workflows.Step {
	if s.ForEach == nil {
		return nil
	}
	return &s.ForEach.Steps
}

// ifThen is the steps an if plays when its condition holds.
func ifThen(s *workflows.Step) *[]workflows.Step {
	if s.If == nil {
		return nil
	}
	return &s.If.Then
}

// ifElse is the steps an if plays when its condition does not hold.
func ifElse(s *workflows.Step) *[]workflows.Step {
	if s.If == nil {
		return nil
	}
	return &s.If.Else
}

// elementOf is the element step s acts on, to point it elsewhere; nil for
// a step that acts on none.
func elementOf(s *workflows.Step) *workflows.Target {
	switch {
	case s.Click != nil:
		return &s.Click.Target
	case s.Set != nil:
		return &s.Set.Target
	case s.Press != nil:
		return &s.Press.Target
	}
	return nil
}

// itself says why action a is not step s itself, or nil when it is: the
// same kind of action, on an element of the step's role, name and id
// (when it names one), in a
// window of its title and app, with its value, its keys, or its button
// and count. The step's texts are filled with v; one that reads a value a
// fix cannot know, such as an input's, is a reason too.
func itself(s *workflows.Step, a protocol.Captured, v workflows.Values) error {
	t := elementOf(s)
	kinds := map[string]bool{protocol.CapturedClick: s.Click != nil, protocol.CapturedSet: s.Set != nil,
		protocol.CapturedChoose: s.Set != nil, protocol.CapturedPress: s.Press != nil}
	if t == nil || !kinds[a.Kind] {
		return errors.New("it did another kind of action")
	}
	var filled []string
	for _, text := range []string{t.Window, t.App, t.Name} {
		f, err := v.Fill(text)
		if err != nil {
			return fmt.Errorf("the step reads a value a fix cannot know, as %w", err)
		}
		filled = append(filled, f)
	}
	window, app, name := filled[0], filled[1], filled[2]
	switch {
	case t.Role != a.Target.Role || name != a.Target.Name || t.ID != "" && t.ID != a.Target.ID:
		return fmt.Errorf("it acted on %s %q", a.Target.Role, a.Target.Name)
	case !holds(a.Target.Window, window) || !holds(a.Target.App, app):
		return fmt.Errorf("it acted in the window %q", a.Target.Window)
	}
	switch {
	case s.Set != nil:
		value, err := v.Fill(s.Set.Value)
		if err != nil {
			return fmt.Errorf("the step reads a value a fix cannot know, as %w", err)
		}
		if strings.TrimSpace(value) != strings.TrimSpace(a.Value) {
			return errors.New("it put another value in")
		}
	case s.Press != nil && keysOf(s.Press.Keys) != keysOf(a.Value):
		return fmt.Errorf("it pressed %s", a.Value)
	case s.Click != nil && (cmp.Or(s.Click.Button, "left") != cmp.Or(a.Button, "left") || max(s.Click.Count, 1) != max(a.Count, 1)):
		return errors.New("it clicked otherwise")
	}
	return nil
}

// ownElement reports whether an element the agent acted on, found, may
// be the step's own, t, its name filled: the same id when both have one,
// else the same name, of any role, or with no name, the same role.
func ownElement(t workflows.Target, found protocol.Target) bool {
	switch {
	case t.ID != "" && found.ID != "":
		return found.ID == t.ID
	case t.Name != "":
		return found.Name == t.Name
	}
	return found.Name == "" && found.Role == t.Role
}

// holds reports whether text holds part, in any case: a window's title
// holds the part a step names it by.
func holds(text, part string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(part))
}

// keysOf is keys as the driver reads them, to compare: "Shift+Ctrl+S" and
// "ctrl+shift+s" are one, and so are "cmd+s" and "super+s".
func keysOf(keys string) string {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(keys, " ", "")), "+")
	mods := parts[:len(parts)-1]
	for i, m := range mods {
		mods[i] = cmp.Or(modAliases[m], m)
	}
	slices.Sort(mods)
	return strings.Join(append(mods, parts[len(parts)-1]), "+")
}

// ids are the ids of steps and of the steps in their blocks.
func ids(steps []workflows.Step) map[string]bool {
	out := map[string]bool{}
	for i := range steps {
		s := &steps[i]
		out[s.ID] = true
		for _, inner := range []*[]workflows.Step{forEachSteps(s), ifThen(s), ifElse(s)} {
			if inner != nil {
				for id := range ids(*inner) {
					out[id] = true
				}
			}
		}
	}
	return out
}

// freeID is id, or id with a number after it, that no step in taken has.
func freeID(id string, taken map[string]bool) string {
	for n, try := 2, id; ; n++ {
		if !taken[try] {
			return try
		}
		try = fmt.Sprintf("%s-%d", id, n)
	}
}
