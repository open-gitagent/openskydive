// Rewrite: the only way a model changes a draft. Each operation is one
// code defines, on steps, elements and values the recording itself holds,
// applied only when its evidence and its sample row prove it; anything
// else is skipped, saying why. Each applied operation can be undone.

package recordings

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// The operations Rewrite takes.
const (
	// OpDelete deletes step Step.
	OpDelete = "delete"
	// OpMerge makes steps Steps, which together put one value in one
	// field, the one step Into.Step, a set of that field to Into.Value.
	OpMerge = "merge"
	// OpBind binds step Step's value or its element's name (Field) to
	// column Column.
	OpBind = "bind"
	// OpCheck adds, after step Step, a check of what its evidence shows
	// (Shows).
	OpCheck = "check"
	// OpRestart starts each row where the first did.
	OpRestart = "restart"
	// OpNote gives step Step the note Text.
	OpNote = "note"
)

// Op is one operation on a draft, as a model answers it.
type Op struct {
	Op    string   `json:"op"`
	Step  string   `json:"step,omitempty"`
	Steps []string `json:"steps,omitempty"`
	Into  *Into    `json:"into,omitempty"`
	// Field is "value" or "name"; Column a column of the rows.
	Field  string `json:"field,omitempty"`
	Column string `json:"column,omitempty"`
	Shows  *Shows `json:"shows,omitempty"`
	Text   string `json:"text,omitempty"`
	// Why is the model's reason, kept for a person to read.
	Why string `json:"why,omitempty"`
}

// Into is a merge's result: which of its steps stays, and the value it
// sets, a text or a row's column as "${{ row.dob }}".
type Into struct {
	Step  string `json:"step"`
	Value string `json:"value"`
}

// Shows is what a check reads: a line of its step's evidence, word for
// word, or the element of another step, which that evidence must show.
type Shows struct {
	Step string `json:"step,omitempty"`
	Line string `json:"line,omitempty"`
}

// Applied is how one operation went: N is its number, from 1, to undo it
// by, when it was applied; Skipped is why it was not, in words, when N is
// 0.
type Applied struct {
	Op      Op     `json:"op"`
	N       int    `json:"n,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

// written is an applied operation with what undoing it needs.
type written struct {
	Applied
	// was are the steps it changed or removed, as they were, each with
	// the id of the step it came after ("" for the first); gone says
	// which of them it removed.
	was []before
	// check is the check it added, to step Op.Step.
	check *workflows.Check
	// restart, noRestart and inputs are the recording's as they were.
	restart, noRestart bool
	inputs             []workflows.Input
}

// before is a step as it was before an operation: the step, the id of the
// step it came after, and whether the operation removed it.
type before struct {
	step  Step
	after string
	gone  bool
}

// Rewrite applies each of ops it can prove against the recording's own
// evidence and sample row, in order, and says of each whether it was
// applied, with its number to undo it by, or why not. An operation that
// cannot be proven is skipped, never guessed; one that holds a value
// hidden as a secret is refused. Nothing is invented: every element and
// value an operation writes is one the recording holds.
//
// The draft must still be one the format reads once they are applied:
// while it is not, the last one applied is undone and reported so. The
// error is of a recording whose draft could not be made before any of
// them.
func (r *Recording) Rewrite(ops []Op) ([]Applied, error) {
	if _, err := r.Finish("draft", "windows"); err != nil {
		return nil, fmt.Errorf("the draft cannot be made, so nothing is rewritten: %w", err)
	}
	out := make([]Applied, len(ops))
	var mine []int // the indexes in out of those applied
	for i, op := range ops {
		out[i] = Applied{Op: op}
		w, err := r.apply(op)
		if err != nil {
			out[i].Skipped = err.Error()
			continue
		}
		r.writeN++
		w.Applied = Applied{Op: op, N: r.writeN}
		r.writes = append(r.writes, w)
		out[i].N = w.N
		mine = append(mine, i)
	}
	for len(mine) > 0 {
		_, err := r.Finish("draft", "windows")
		if err == nil {
			break
		}
		last := mine[len(mine)-1]
		mine = mine[:len(mine)-1]
		if uerr := r.Undo(out[last].N); uerr != nil {
			return out, uerr
		}
		out[last].N, out[last].Skipped = 0, "with it the draft is no workflow the format reads: "+err.Error()
	}
	return out, nil
}

// Written returns the operations applied and still in force, oldest
// first, each with its number.
func (r *Recording) Written() []Applied {
	out := []Applied{}
	for _, w := range r.writes {
		out = append(out, w.Applied)
	}
	return out
}

// Undo undoes the applied operation numbered n, leaving the others in
// force: the steps it changed or removed are as they were, with their
// evidence. It refuses a number no operation in force has.
func (r *Recording) Undo(n int) error {
	i := slices.IndexFunc(r.writes, func(w written) bool { return w.N == n })
	if i < 0 {
		return fmt.Errorf("no change numbered %d is in force", n)
	}
	w := r.writes[i]
	for _, b := range w.was {
		s := b.step
		s.behind = slices.Clone(s.behind)
		at := r.entryByID(s.ID)
		switch {
		case b.gone && at >= 0:
			return fmt.Errorf("undo change %d: a step %s is there already", n, s.ID)
		case b.gone:
			to := 0
			if j := r.entryByID(b.after); j >= 0 {
				to = j + 1
			}
			r.entries = slices.Insert(r.entries, to, entry{step: &s})
		case at < 0:
			return fmt.Errorf("undo change %d: step %s is no longer in the recording", n, s.ID)
		default:
			r.entries[at].step = &s
		}
	}
	if w.check != nil {
		at := r.entryByID(w.Op.Step)
		if at < 0 {
			return fmt.Errorf("undo change %d: step %s is no longer in the recording", n, w.Op.Step)
		}
		s := *r.entries[at].step
		s.After = slices.Clone(s.After)
		if j := slices.IndexFunc(s.After, func(c workflows.Check) bool { return sameCheck(c, *w.check) }); j >= 0 {
			s.After = slices.Delete(s.After, j, j+1)
		}
		r.entries[at].step = &s
	}
	if w.Op.Op == OpRestart {
		r.restart, r.noRestart = w.restart, w.noRestart
	}
	if w.inputs != nil {
		r.inputs = w.inputs
	}
	r.writes = slices.Delete(slices.Clone(r.writes), i, i+1)
	return nil
}

// apply applies one operation, or says why it cannot be proven.
func (r *Recording) apply(op Op) (written, error) {
	for _, text := range append([]string{op.Step, op.Column, op.Text, op.Field}, op.Steps...) {
		if masked(text) {
			return written{}, errors.New("it holds a value hidden as a secret, which is no value")
		}
	}
	switch op.Op {
	case OpDelete:
		return r.applyDelete(op)
	case OpMerge:
		return r.applyMerge(op)
	case OpBind:
		return r.applyBind(op)
	case OpCheck:
		return r.applyCheck(op)
	case OpRestart:
		switch {
		case len(r.rowSteps()) == 0:
			return written{}, errors.New("the draft plays no rows, so there is no row to start again")
		case r.restarts():
			return written{}, errors.New("each row starts from the start page already")
		}
		w := written{restart: r.restart, noRestart: r.noRestart}
		r.restart, r.noRestart = true, false
		return w, nil
	case OpNote:
		at := r.entryByID(op.Step)
		switch {
		case at < 0:
			return written{}, fmt.Errorf("the recording has no step %q", op.Step)
		case strings.TrimSpace(op.Text) == "" || utf8.RuneCountInString(op.Text) > 1000:
			return written{}, errors.New("a note is 1 to 1000 characters")
		}
		w := written{was: []before{r.asItWas(at, false)}}
		s := *r.entries[at].step
		s.Guide = strings.TrimSpace(op.Text)
		r.entries[at].step = &s
		return w, nil
	}
	return written{}, fmt.Errorf("%q is no operation: use delete, merge, bind, check, restart or note", op.Op)
}

// applyDelete deletes a step the recording has. A step whose kept value
// another step reads stays: deleting it would change those too.
func (r *Recording) applyDelete(op Op) (written, error) {
	at := r.entryByID(op.Step)
	if at < 0 {
		return written{}, fmt.Errorf("the recording has no step %q", op.Step)
	}
	s := r.entries[at].step
	if s.Find != nil && s.Find.Capture != "" && slices.ContainsFunc(r.entries, func(e entry) bool {
		return e.step != nil && e.step.Set != nil && e.step.Set.Value == capturedRef(s.Find.Capture)
	}) {
		return written{}, fmt.Errorf("step %s keeps a value another step puts in a field: delete it in the panel, which sets that field back", op.Step)
	}
	w := written{was: []before{r.asItWas(at, true)}, inputs: slices.Clone(r.inputs)}
	r.entries = slices.Delete(slices.Clone(r.entries), at, at+1)
	r.dropUnusedInputs()
	return w, nil
}

// changed reads a line of evidence saying an element's value changed, as
// `~ textbox "Date of Birth": "20 Aug 1995" → "15 Aug 1995"`: its role,
// its name and what it ended on.
var changed = regexp.MustCompile(`^~ (\S+)(?: "((?:[^"\\]|\\.)*)")?: .*→ "((?:[^"\\]|\\.)*)"$`)

// appeared reads a line of evidence saying an element appeared, as
// `+ dialog "Thanks"` or `+ text "Status" = "Saved"`: its role, its name
// and the value it showed, if any.
var appeared = regexp.MustCompile(`^\+ (\S+) "((?:[^"\\]|\\.)*)"(?: = "((?:[^"\\]|\\.)*)")?$`)

// applyMerge makes several steps that together put one value in one field
// the one step Into.Step, a set of its element to Into.Value. The steps
// must be next to each other in the recording, Into.Step one of them, and
// the last line of their evidence that says that step's element changed
// must end on the value: the very text, or the sample row's cell of the
// column the value names.
func (r *Recording) applyMerge(op Op) (written, error) {
	if op.Into == nil || len(op.Steps) < 2 {
		return written{}, errors.New("a merge names two steps or more and the one that stays, with its value")
	}
	at := make([]int, len(op.Steps))
	for i, id := range op.Steps {
		if at[i] = r.entryByID(id); at[i] < 0 {
			return written{}, fmt.Errorf("the recording has no step %q", id)
		}
	}
	slices.Sort(at)
	for i := 1; i < len(at); i++ {
		if at[i] != at[i-1]+1 {
			return written{}, errors.New("the steps are not next to each other in the recording")
		}
	}
	keep := r.entryByID(op.Into.Step)
	if !slices.Contains(op.Steps, op.Into.Step) || keep < 0 {
		return written{}, fmt.Errorf("the step that stays, %q, is none of the steps merged", op.Into.Step)
	}
	t := elementOf(&r.entries[keep].step.Step)
	if t == nil || toggles[t.Role] || t.Role == "radio" || r.entries[keep].step.Set == nil && !valueRoles[t.Role] {
		return written{}, fmt.Errorf("step %s acts on no field a value goes in", op.Into.Step)
	}
	final, ok := "", false
	for _, i := range at {
		for _, a := range r.entries[i].step.behind {
			if a.Evidence == nil {
				continue
			}
			for _, line := range a.Evidence.Changes {
				if m := changed.FindStringSubmatch(strings.TrimSpace(line)); m != nil && named(*t, m[1], m[2]) {
					final, ok = m[3], true
				}
			}
		}
	}
	if !ok {
		return written{}, fmt.Errorf("the evidence of these steps does not show step %s's element changing its value", op.Into.Step)
	}
	if err := r.proves(op.Into.Value, final); err != nil {
		return written{}, err
	}
	var w written
	var behind []protocol.Captured
	for _, i := range at {
		w.was = append(w.was, r.asItWas(i, i != keep))
		behind = append(behind, r.entries[i].step.behind...)
	}
	s := *r.entries[keep].step
	s.Click, s.Press, s.Find, s.WaitFor, s.Expect, s.After = nil, nil, nil, nil, nil, nil
	s.Set = &workflows.Set{Target: *t, Value: op.Into.Value}
	s.Action = setWords(protocol.CapturedSet, *t, op.Into.Value)
	s.submits, s.readEmpty, s.chosen, s.protected, s.behind = false, false, false, false, behind
	r.entries = slices.Clone(r.entries)
	r.entries[keep].step = &s
	r.entries = slices.DeleteFunc(r.entries, func(e entry) bool {
		return e.step != nil && e.step.ID != s.ID && slices.Contains(op.Steps, e.step.ID)
	})
	return w, nil
}

// named reports whether a line of evidence about an element of role and
// name is about target t: of its role, and named by its name, or, for a
// target with no name of its own, by its label.
func named(t workflows.Target, role, name string) bool {
	if t.Role != "" && t.Role != role || name == "" {
		return false
	}
	if t.Name != "" && !bound(t.Name) {
		return t.Name == name
	}
	return t.Name == "" && t.Label == name
}

// proves says why value is not proven to be what a field ended on, final,
// as the evidence shows it, or nil when it is: the very text, or the
// column, as "${{ row.dob }}", whose cell of the sample row is that text.
// A text that holds a hidden value, a reference, or a value of the sample
// row is no text to write: what works for the sample row must work for
// the next.
//
// A sealed column is never proven. Evidence shows its cell as its
// reference, "⟪account_number⟫", which a page can show as well; the
// recording binds a sealed value only where the person typed it.
func (r *Recording) proves(value, final string) error {
	if masked(value) || masked(final) {
		return errors.New("it holds a value hidden as a secret, which is no value")
	}
	if column, ok := columnOf(value); ok {
		cell := strings.TrimSpace(r.sample[column])
		switch {
		case !slices.Contains(r.columns, column):
			return fmt.Errorf("the rows have no column %q", column)
		case slices.Contains(r.sealed, column):
			return fmt.Errorf("the column %s is sealed: only what the person typed puts a sealed value in a field", column)
		case cell == "" || cell != strings.TrimSpace(final):
			return fmt.Errorf("the sample row's %s is not what the field ended on, %q", column, final)
		}
		return nil
	}
	switch {
	case strings.Contains(value, "${{") || strings.Contains(value, "⟪"):
		return errors.New("a value is a text, or one column of the row as ${{ row.<column> }}")
	case value != final:
		return fmt.Errorf("the field ended on %q, not on that value", final)
	case !r.plain(value):
		return errors.New("that text holds a value of the sample row, which every row would then get: give its column")
	}
	return nil
}

// columnOf reads value as one column of the row, "${{ row.dob }}", and
// gives its name.
func columnOf(value string) (string, bool) {
	inner, opened := strings.CutPrefix(strings.TrimSpace(value), "${{")
	inner, closed := strings.CutSuffix(inner, "}}")
	if !opened || !closed {
		return "", false
	}
	column, ok := strings.CutPrefix(strings.TrimSpace(inner), "row.")
	return column, ok && !strings.ContainsAny(column, " ${}")
}

// applyBind binds a step's value, or its element's name, to a column,
// when it is that column's cell of the sample row exactly, spaces at
// either end aside; a name never to a sealed column, as a name is shown.
func (r *Recording) applyBind(op Op) (written, error) {
	at := r.entryByID(op.Step)
	if at < 0 {
		return written{}, fmt.Errorf("the recording has no step %q", op.Step)
	}
	cell := strings.TrimSpace(r.sample[op.Column])
	if !slices.Contains(r.columns, op.Column) || cell == "" {
		return written{}, fmt.Errorf("the sample row has no value for a column %q", op.Column)
	}
	s := *r.entries[at].step
	ref := "${{ row." + op.Column + " }}"
	switch op.Field {
	case "value":
		if s.Set == nil {
			return written{}, fmt.Errorf("step %s puts no value in a field", op.Step)
		}
		if strings.TrimSpace(s.Set.Value) != cell {
			return written{}, fmt.Errorf("step %s's value is not the sample row's %s", op.Step, op.Column)
		}
		set := *s.Set
		set.Value = ref
		s.Set, s.readEmpty = &set, false
		s.Action = setWords(protocol.CapturedSet, set.Target, ref)
	case "name":
		t := elementOf(&s.Step)
		switch {
		case t == nil:
			return written{}, fmt.Errorf("step %s acts on no element", op.Step)
		case slices.Contains(r.sealed, op.Column):
			return written{}, fmt.Errorf("the column %s is sealed, and an element's name is shown", op.Column)
		case strings.TrimSpace(t.Name) != cell:
			return written{}, fmt.Errorf("step %s's element is not named by the sample row's %s", op.Step, op.Column)
		}
		named := *t
		named.Name = ref
		switch {
		case s.Click != nil:
			click := *s.Click
			click.Target = named
			s.Click, s.Action = &click, clickWords(named)
		case s.Set != nil:
			set := *s.Set
			set.Target = named
			s.Set, s.Action = &set, setWords(protocol.CapturedSet, named, set.Value)
		default:
			press := *s.Press
			press.Target = named
			s.Press, s.Action = &press, fmt.Sprintf("Press %s in %s.", press.Keys, called(named))
		}
	default:
		return written{}, fmt.Errorf("%q is no field to bind: use value or name", op.Field)
	}
	w := written{was: []before{r.asItWas(at, false)}}
	r.entries = slices.Clone(r.entries)
	r.entries[at].step = &s
	return w, nil
}

// applyCheck adds, after a step that may carry one, a check of what the
// step's own evidence shows: the line given, which must be in it word for
// word, or the line in it about the element of the step named. The line
// must say something appeared or changed. A value or a name that is a
// sample cell is its column's; one that only holds a sample cell, or a
// hidden value, would hold for the sample row alone, and is refused.
func (r *Recording) applyCheck(op Op) (written, error) {
	at := r.entryByID(op.Step)
	switch {
	case at < 0:
		return written{}, fmt.Errorf("the recording has no step %q", op.Step)
	case op.Shows == nil || (op.Shows.Line == "") == (op.Shows.Step == ""):
		return written{}, errors.New("a check names a line of the step's evidence, or a step whose element to read")
	}
	s := *r.entries[at].step
	if s.Click == nil && s.Press == nil && (s.Set == nil || s.Set.By != workflows.ByPath) {
		return written{}, fmt.Errorf("step %s is no click or press, and only those carry a check after them", op.Step)
	}
	var lines []string
	for _, a := range s.behind {
		if a.Evidence != nil {
			lines = append(lines, a.Evidence.Changes...)
		}
	}
	line := op.Shows.Line
	if op.Shows.Step != "" {
		other := r.entryByID(op.Shows.Step)
		if other < 0 {
			return written{}, fmt.Errorf("the recording has no step %q", op.Shows.Step)
		}
		t := targetOfStep(r.entries[other].step.Step)
		i := slices.IndexFunc(lines, func(l string) bool {
			l = strings.TrimSpace(l)
			if m := changed.FindStringSubmatch(l); m != nil {
				return t != nil && named(*t, m[1], m[2])
			}
			m := appeared.FindStringSubmatch(l)
			return m != nil && t != nil && named(*t, m[1], m[2])
		})
		if i < 0 {
			return written{}, fmt.Errorf("the evidence of step %s does not show step %s's element", op.Step, op.Shows.Step)
		}
		line = lines[i]
	} else if !slices.Contains(lines, line) {
		return written{}, fmt.Errorf("that line is not in the evidence of step %s, word for word", op.Step)
	}
	check, err := r.checkOf(strings.TrimSpace(line))
	if err != nil {
		return written{}, err
	}
	w := written{check: &check}
	s.After = append(slices.Clone(s.After), check)
	r.entries = slices.Clone(r.entries)
	r.entries[at].step = &s
	return w, nil
}

// checkOf is the check a line of evidence gives: of the element it says
// appeared, with the value it showed if any, or of the one it says
// changed, with what it ended on. A text that is a plain sample cell is
// its column's; any other must hold nothing of the sample row, no hidden
// value and no reference.
func (r *Recording) checkOf(line string) (workflows.Check, error) {
	var role, name string
	var value *string
	var ticked *bool
	if m := changed.FindStringSubmatch(line); m != nil {
		role, name, value = m[1], m[2], &m[3]
		words := strings.Split(m[3], ", ")
		switch {
		case toggles[role] || role == "radio":
			// A box's line says its state, in words: it is checked for
			// being ticked or not, never for holding the word.
			on := slices.Contains(words, "checked")
			ticked, value = &on, nil
		case m[3] == "" || !slices.ContainsFunc(words, func(w string) bool { return !stateWords[w] }):
			if !valueRoles[role] {
				return workflows.Check{}, errors.New("the line says the element's state changed, not what it shows")
			}
		}
	} else if m := appeared.FindStringSubmatch(line); m != nil {
		role, name = m[1], m[2]
		if strings.Contains(line, `" = "`) {
			value = &m[3]
		}
	} else {
		return workflows.Check{}, errors.New("the line does not say an element appeared or changed its value")
	}
	if name == "" {
		return workflows.Check{}, errors.New("the line's element has no name to check it by")
	}
	texts := []*string{&name}
	if value != nil {
		texts = append(texts, value)
	}
	for _, text := range texts {
		column := r.cellOf(*text)
		switch {
		case column != "":
			*text = "${{ row." + column + " }}"
		case *text != "" && !r.plain(*text):
			return workflows.Check{}, fmt.Errorf("%q holds part of the sample row's values, a hidden value or a reference, so it would hold for the sample row alone", *text)
		}
	}
	return workflows.Check{Target: workflows.Target{Role: role, Name: name}, Value: value, Checked: ticked}, nil
}

// valueRoles are the roles of a field, whose line of evidence gives its
// value; stateWords the words a line gives for an element's state.
var (
	valueRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "spinbutton": true}
	stateWords = map[string]bool{"checked": true, "disabled": true, "expanded": true, "collapsed": true, "selected": true,
		"focused": true, "required": true, "editable": true, "protected": true, "pressed": true}
)

// cellOf is the one column whose cell of the sample row is text, spaces
// at either end aside; "" when none or several are. A sealed column is
// never one: evidence shows its cell as its reference, which a page can
// show as well.
func (r *Recording) cellOf(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	is := slices.DeleteFunc(slices.Clone(r.columns), func(c string) bool {
		return slices.Contains(r.sealed, c) || strings.TrimSpace(r.sample[c]) != text
	})
	if len(is) != 1 {
		return ""
	}
	return is[0]
}

// sameCheck reports whether two checks are of the same element and value.
func sameCheck(a, b workflows.Check) bool {
	same := func(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	ticked := func(x, y *bool) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return a.Role == b.Role && a.Name == b.Name && same(a.Value, b.Value) && ticked(a.Checked, b.Checked)
}

// entryByID is the index among the entries of the step with id, or -1.
func (r *Recording) entryByID(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(r.entries, func(e entry) bool { return e.step != nil && e.step.ID == id })
}

// asItWas is the step at entry at as it is now, for an operation that
// changes it, or with gone removes it, to be undone: with the id of the
// step before it.
func (r *Recording) asItWas(at int, gone bool) before {
	b := before{step: *r.entries[at].step, gone: gone}
	b.step.behind = slices.Clone(b.step.behind)
	for _, e := range slices.Backward(r.entries[:at]) {
		if e.step != nil {
			b.after = e.step.ID
			break
		}
	}
	return b
}
