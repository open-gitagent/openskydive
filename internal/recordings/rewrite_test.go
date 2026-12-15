// Tests for Rewrite, the only way a model changes a draft: each operation
// applied only when the recording's own evidence and sample prove it, and
// refused, with a reason, when a model sends one they do not.

package recordings

import (
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// formRecording is a recording of a practice form for a row of a name, a
// date of birth and a sealed account number: the name typed, the date
// picked in a calendar by four presses, a city typed that no column holds,
// then Submit, each action with the evidence the page gave.
func formRecording(t *testing.T) *Recording {
	t.Helper()
	return formRecordingFor(t, "15 Aug 1995")
}

// formRecordingFor is formRecording for a sample row whose date of birth
// is dob, the date picked on the screen being 15 Aug 1995 all the same.
func formRecordingFor(t *testing.T, dob string) *Recording {
	t.Helper()
	r, err := Start([]string{"name", "dob", "account_number"}, []string{"account_number"},
		map[string]string{"name": "Ravi", "dob": dob, "account_number": "4410003"})
	if err != nil {
		t.Fatal(err)
	}
	on := func(role, name string, containers ...protocol.Container) protocol.Target {
		return protocol.Target{Window: "Practice form", App: "msedge", Role: role, Name: name, In: containers}
	}
	calendar := protocol.Container{Role: "dialog", Name: "Choose Date"}
	add := func(c protocol.Captured, changes ...string) {
		c.Evidence = &protocol.Evidence{Around: `form "Practice form"`, Changes: changes}
		r.Add(c)
	}
	add(one(protocol.CapturedSet, on("textbox", "Name"), "Ravi"), `~ textbox "Name": "" → "Ravi"`)
	add(one(protocol.CapturedClick, on("textbox", "Date of Birth"), ""), `+ dialog "Choose Date"`)
	add(one(protocol.CapturedClick, on("option", "August", calendar), ""), `~ textbox "Date of Birth": "20 Nov 2026" → "20 Aug 2026"`)
	add(one(protocol.CapturedClick, on("option", "1995", calendar), ""), `~ textbox "Date of Birth": "20 Aug 2026" → "20 Aug 1995"`)
	add(one(protocol.CapturedClick, on("gridcell", "15", calendar), ""), `~ textbox "Date of Birth": "20 Aug 1995" → "15 Aug 1995"`, `- dialog "Choose Date"`)
	add(one(protocol.CapturedSet, on("textbox", "City"), "Pune"), `~ textbox "City": "" → "Pune"`)
	add(one(protocol.CapturedPress, on("textbox", "Ravi"), "tab"))
	add(one(protocol.CapturedPress, on("textbox", "4410003"), "tab"))
	submit := one(protocol.CapturedClick, on("button", "Submit"), "")
	submit.Submits = true
	add(submit, `+ dialog "Thanks for submitting the form"`, `~ text "Status": "" → "Saved"`, `~ text "Student": "" → "Ravi"`,
		`+ text "Welcome Ravi"`, `~ textbox "City": "Pune" → ""`, `- text "Fill the form"`, `+ text "Key `+protocol.Hidden+`"`, `+ page https://example.com/done`)
	return r
}

// stepIDs are the recording's step ids, in order.
func stepIDs(r *Recording) []string {
	var out []string
	for _, s := range r.Steps() {
		out = append(out, s.ID)
	}
	return out
}

// rewrite applies one op and returns how it went.
func rewrite(t *testing.T, r *Recording, op Op) Applied {
	t.Helper()
	got, err := r.Rewrite([]Op{op})
	if err != nil || len(got) != 1 {
		t.Fatalf("rewrite %+v: %v %+v", op, err, got)
	}
	return got[0]
}

// refused checks that each op is skipped, with a reason, and changes
// nothing of the draft.
func refused(t *testing.T, r *Recording, ops map[string]Op) {
	t.Helper()
	before, err := r.Finish("Form", "windows")
	if err != nil {
		t.Fatal(err)
	}
	for name, op := range ops {
		if got := rewrite(t, r, op); got.N != 0 || got.Skipped == "" {
			t.Errorf("%s: applied as %d, %q", name, got.N, got.Skipped)
		}
	}
	if after, err := r.Finish("Form", "windows"); err != nil || after.Text != before.Text {
		t.Errorf("a refused op changed the draft: %v\n%s", err, after.Text)
	}
	if len(r.Written()) != 0 {
		t.Errorf("refused ops are kept as written: %+v", r.Written())
	}
}

// TestRewriteMergesStepsTheEvidenceShowsAsOneValue checks that the presses
// that picked a date become one set of the date's field to the row's
// column, when the evidence of those steps shows that field ending on the
// sample's date; and that a merge a model might send is refused when the
// field is not the one the evidence shows changing, the value is not what
// it ended on or not the sample's cell, the steps are not next to each
// other, or they do not end on that value; and that a value the sample
// row holds is never written as a text, which every row would then get.
func TestRewriteMergesStepsTheEvidenceShowsAsOneValue(t *testing.T) {
	r := formRecording(t)
	date := []string{"click-date-of-birth", "click-august", "click-1995", "click-15"}
	refused(t, r, map[string]Op{
		"an element the evidence does not show changing": {Op: OpMerge, Steps: date, Into: &Into{Step: "click-august", Value: "${{ row.dob }}"}},
		"a value it did not end on":                      {Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "16 Aug 1995"}},
		"the sample row's value written as a text":       {Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "15 Aug 1995"}},
		"a column whose cell differs":                    {Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "${{ row.name }}"}},
		"a column the rows have not":                     {Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "${{ row.birthday }}"}},
		"steps not next to each other":                   {Op: OpMerge, Steps: []string{date[0], date[2], date[3]}, Into: &Into{Step: date[0], Value: "${{ row.dob }}"}},
		"steps that do not end on the value":             {Op: OpMerge, Steps: date[:3], Into: &Into{Step: date[0], Value: "${{ row.dob }}"}},
		"a step that is none of them":                    {Op: OpMerge, Steps: date, Into: &Into{Step: "set-city", Value: "${{ row.dob }}"}},
		"a step the recording has not":                   {Op: OpMerge, Steps: append([]string{"click-nothing"}, date...), Into: &Into{Step: date[0], Value: "${{ row.dob }}"}},
		"one step alone":                                 {Op: OpMerge, Steps: date[:1], Into: &Into{Step: date[0], Value: "${{ row.dob }}"}},
	})
	got := rewrite(t, r, Op{Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "${{ row.dob }}"}, Why: "one date"})
	if got.N != 1 || got.Skipped != "" {
		t.Fatalf("the merge: %+v", got)
	}
	steps := r.Steps()
	if want := []string{"set-name", "click-date-of-birth", "set-city", "press-tab", "press-tab-2", "click-submit"}; !slices.Equal(stepIDs(r), want) {
		t.Fatalf("steps %v, want %v", stepIDs(r), want)
	}
	if s := steps[1]; s.Set == nil || s.Click != nil || s.Set.Name != "Date of Birth" || s.Set.Value != "${{ row.dob }}" ||
		s.Action != `Put the row's dob in "Date of Birth".` {
		t.Errorf("the merged step %+v, %q", s.Set, s.Action)
	}
	if ev := r.Evidence()[1]; len(ev.Actions) != 4 {
		t.Errorf("the merged step keeps %d actions' evidence, want the four", len(ev.Actions))
	}
	d, err := r.Finish("Form", "windows")
	if err != nil || strings.Contains(d.Text, "August") {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
	literal := formRecordingFor(t, "1 Jan 2000")
	if got := rewrite(t, literal, Op{Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "15 Aug 1995"}}); got.N == 0 {
		t.Errorf("a merge to the very text it ended on, which no column holds: %q", got.Skipped)
	}
}

// TestRewriteBindsOnlyWhatTheSampleRowHolds checks that a step's value or
// its element's name is bound to a column only when it is that column's
// cell of the sample row exactly, and never a name to a sealed column.
func TestRewriteBindsOnlyWhatTheSampleRowHolds(t *testing.T) {
	r := formRecording(t)
	if err := r.Mark(Mark{Kind: MarkValue, Step: 5, Value: " 15 Aug 1995 "}); err != nil {
		t.Fatal(err)
	}
	refused(t, r, map[string]Op{
		"a value to a column whose cell differs": {Op: OpBind, Step: "set-city", Field: "value", Column: "name"},
		"a name to a column whose cell differs":  {Op: OpBind, Step: "press-tab", Field: "name", Column: "dob"},
		"a name to a sealed column":              {Op: OpBind, Step: "press-tab-2", Field: "name", Column: "account_number"},
		"a column the rows have not":             {Op: OpBind, Step: "set-city", Field: "value", Column: "city"},
		"a value of a step that sets none":       {Op: OpBind, Step: "click-submit", Field: "value", Column: "dob"},
		"another field":                          {Op: OpBind, Step: "set-city", Field: "window", Column: "dob"},
		"a step the recording has not":           {Op: OpBind, Step: "set-nothing", Field: "value", Column: "dob"},
	})
	if got := rewrite(t, r, Op{Op: OpBind, Step: "set-city", Field: "value", Column: "dob"}); got.N == 0 {
		t.Fatalf("a value that is the column's cell: %q", got.Skipped)
	}
	if got := rewrite(t, r, Op{Op: OpBind, Step: "press-tab", Field: "name", Column: "name"}); got.N == 0 {
		t.Fatalf("a name that is the column's cell: %q", got.Skipped)
	}
	steps := r.Steps()
	if steps[5].Set.Value != "${{ row.dob }}" || steps[6].Press.Name != "${{ row.name }}" {
		t.Errorf("bound as %q and %q", steps[5].Set.Value, steps[6].Press.Name)
	}
}

// TestRewriteChecksOnlyWhatTheStepsEvidenceShows checks that a check is
// added after a step only for a line of that step's own evidence, word
// for word, of something that appeared or changed; that a value or a name
// that is a sample cell becomes its column; and that a line the evidence
// has not, one of another step, one of something that went, one holding
// part of the sample row or a hidden value, and one for a step that
// carries no check, are refused.
func TestRewriteChecksOnlyWhatTheStepsEvidenceShows(t *testing.T) {
	r := formRecording(t)
	refused(t, r, map[string]Op{
		"a line the evidence has not":     {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `+ text "Done"`}},
		"a line altered":                  {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `~ text "Status": "" → "Sent"`}},
		"another step's line":             {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `~ textbox "City": "" → "Pune"`}},
		"something that went":             {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `- text "Fill the form"`}},
		"part of the sample row's value":  {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `+ text "Welcome Ravi"`}},
		"a hidden value":                  {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `+ text "Key ` + protocol.Hidden + `"`}},
		"a page, which is no element":     {Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `+ page https://example.com/done`}},
		"a step that carries no check":    {Op: OpCheck, Step: "set-city", Shows: &Shows{Line: `~ textbox "City": "" → "Pune"`}},
		"an element its evidence has not": {Op: OpCheck, Step: "click-submit", Shows: &Shows{Step: "set-name"}},
		"neither a line nor a step":       {Op: OpCheck, Step: "click-submit", Shows: &Shows{}},
	})
	for _, shows := range []Shows{
		{Line: `~ text "Status": "" → "Saved"`}, {Line: `+ dialog "Thanks for submitting the form"`},
		{Line: `~ text "Student": "" → "Ravi"`}, {Step: "set-city"},
	} {
		if got := rewrite(t, r, Op{Op: OpCheck, Step: "click-submit", Shows: &shows}); got.N == 0 {
			t.Errorf("%+v: %q", shows, got.Skipped)
		}
	}
	after := r.Steps()[8].After
	value := func(c workflows.Check) string {
		if c.Value == nil {
			return "<shows>"
		}
		return *c.Value
	}
	if len(after) != 4 || after[0].Name != "Status" || value(after[0]) != "Saved" || after[1].Role != "dialog" || value(after[1]) != "<shows>" ||
		value(after[2]) != "${{ row.name }}" || after[3].Name != "City" || value(after[3]) != "" {
		t.Errorf("the checks %+v", after)
	}
	if _, err := r.Finish("Form", "windows"); err != nil {
		t.Error(err)
	}
}

// TestRewriteDeletesRestartsAndNotes checks the plain operations: a step
// the recording has is deleted or given a note, each row restarts only
// when the draft has rows, and none of them takes a step it has not or a
// hidden value.
func TestRewriteDeletesRestartsAndNotes(t *testing.T) {
	r := formRecording(t)
	refused(t, r, map[string]Op{
		"delete a step it has not":          {Op: OpDelete, Step: "click-nothing"},
		"a note on a step it has not":       {Op: OpNote, Step: "click-nothing", Text: "x"},
		"a note with a hidden value":        {Op: OpNote, Step: "set-city", Text: "type " + protocol.Hidden},
		"an operation code does not define": {Op: "retarget", Step: "set-city"},
	})
	// The draft restarts each row by itself here, as Submit opens a
	// dialog: the person turned that off, so the operation has it to set.
	if err := r.Mark(Mark{Kind: MarkRestart, Value: "off"}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []Op{{Op: OpDelete, Step: "press-tab-2"}, {Op: OpNote, Step: "set-city", Text: "The city is always Pune."}, {Op: OpRestart}} {
		if got := rewrite(t, r, op); got.N == 0 {
			t.Errorf("%+v: %q", op, got.Skipped)
		}
	}
	d, err := r.Finish("Form", "windows")
	if err != nil || slices.Contains(stepIDs(r), "press-tab-2") || !strings.Contains(d.Text, "guide: The city is always Pune.") || !strings.Contains(d.Text, "restart: each_row") {
		t.Errorf("the draft: %v\n%s", err, d.Text)
	}
	if got := rewrite(t, r, Op{Op: OpRestart}); got.N != 0 {
		t.Error("a restart already set was applied again")
	}
	plain := New(nil, nil, nil)
	plain.Add(one(protocol.CapturedClick, in("button", "Save"), ""))
	if got := rewrite(t, plain, Op{Op: OpRestart}); got.N != 0 || got.Skipped == "" {
		t.Errorf("a restart for a draft with no rows: %+v", got)
	}
}

// TestRewriteUndoesWhatLeavesNoDraftAndWhatAPersonUndoes checks that an
// op proven by itself but leaving a draft the format refuses is undone and
// reported; that each applied op is kept, numbered, and can be undone by
// a person, the steps and their evidence as they were; and that undoing
// one leaves the others in force.
func TestRewriteUndoesWhatLeavesNoDraftAndWhatAPersonUndoes(t *testing.T) {
	marked := formRecording(t)
	if err := marked.Mark(Mark{Kind: MarkWrapEach, Step: 0, Last: 8}); err != nil {
		t.Fatal(err)
	}
	closing := one(protocol.CapturedClick, protocol.Target{Window: "Practice form", App: "msedge", Role: "button", Name: "Close"}, "")
	closing.Evidence = &protocol.Evidence{Changes: []string{`~ text "Student": "" → "Ravi"`}}
	marked.Add(closing)
	got := rewrite(t, marked, Op{Op: OpCheck, Step: "click-close", Shows: &Shows{Line: `~ text "Student": "" → "Ravi"`}})
	if got.N != 0 || !strings.Contains(got.Skipped, "for_each") || len(marked.Steps()[9].After) != 0 || len(marked.Written()) != 0 {
		t.Errorf("a check of a row's value outside each row's steps: %+v", got)
	}

	r := formRecording(t)
	if err := r.Mark(Mark{Kind: MarkRestart, Value: "off"}); err != nil {
		t.Fatal(err)
	}
	before, _ := r.Finish("Form", "windows")
	date := []string{"click-date-of-birth", "click-august", "click-1995", "click-15"}
	applied, err := r.Rewrite([]Op{
		{Op: OpMerge, Steps: date, Into: &Into{Step: date[0], Value: "${{ row.dob }}"}},
		{Op: OpDelete, Step: "press-tab"},
		{Op: OpCheck, Step: "click-submit", Shows: &Shows{Line: `~ text "Status": "" → "Saved"`}},
		{Op: OpBind, Step: "set-city", Field: "value", Column: "name"},
		{Op: OpRestart},
	})
	if err != nil || len(applied) != 5 || applied[0].N != 1 || applied[1].N != 2 || applied[2].N != 3 || applied[3].N != 0 || applied[4].N != 4 {
		t.Fatalf("applied %+v, %v", applied, err)
	}
	if w := r.Written(); len(w) != 4 || w[0].Op.Op != OpMerge || w[3].Op.Op != OpRestart {
		t.Errorf("written %+v", w)
	}
	if err := r.Undo(1); err != nil {
		t.Fatal(err)
	}
	if want := []string{"set-name", "click-date-of-birth", "click-august", "click-1995", "click-15", "set-city", "press-tab-2", "click-submit"}; !slices.Equal(stepIDs(r), want) {
		t.Errorf("after undoing the merge, steps %v", stepIDs(r))
	}
	if s := r.Steps()[1]; s.Click == nil || s.Set != nil || len(r.Evidence()[1].Actions) != 1 {
		t.Errorf("the merged step is not as it was: %+v", s.Step)
	}
	if w := r.Written(); len(w) != 3 || w[0].N != 2 {
		t.Errorf("after undoing the merge, written %+v", w)
	}
	for _, n := range []int{4, 3, 2} {
		if err := r.Undo(n); err != nil {
			t.Fatal(err)
		}
	}
	if after, err := r.Finish("Form", "windows"); err != nil || after.Text != before.Text {
		t.Errorf("with every op undone the draft is not as it was: %v\n%s", err, after.Text)
	}
	if err := r.Undo(2); err == nil {
		t.Error("an op undone already was undone again")
	}
	c := formRecording(t)
	rewrite(t, c, Op{Op: OpDelete, Step: "press-tab"})
	if cp := c.Copy(); cp.Undo(1) != nil || len(c.Written()) != 1 || len(stepIDs(c)) != 8 {
		t.Error("undoing on a copy changed the recording")
	}
}

// TestRewriteReadsAStateAsAStateAndAMarkAsNoValue checks the lines a page
// writes for a state: a checkbox that became checked is checked for being
// ticked, never set to the word, and merged into no set; a state of
// another element is no value to check; and a text holding a mark that
// stands for a masked token is refused as one holding a hidden value is.
func TestRewriteReadsAStateAsAStateAndAMarkAsNoValue(t *testing.T) {
	r := New(nil, nil, nil)
	seen := func(c protocol.Captured, changes ...string) protocol.Captured {
		c.Evidence = &protocol.Evidence{Changes: changes}
		return c
	}
	r.Add(seen(one(protocol.CapturedClick, in("button", "Hobbies"), ""), `+ checkbox "Sports"`))
	r.Add(seen(one(protocol.CapturedClick, in("button", "All sports"), ""), `~ checkbox "Sports": "" → "checked"`,
		`~ button "Next": "disabled" → ""`, `+ text "Key ⟪token⟫"`))
	r.Add(seen(one(protocol.CapturedClick, in("checkbox", "Sports"), ""), `~ checkbox "Sports": "checked" → ""`))
	r.Add(one(protocol.CapturedSet, in("textbox", "Token"), "⟪token⟫"))
	if v := r.Steps()[3].Set.Value; strings.Contains(v, "⟪token⟫") {
		t.Errorf("a masked token became a step's value: %q", v)
	}
	refused(t, r, map[string]Op{
		"a tick merged into a set": {Op: OpMerge, Steps: []string{"click-all-sports", "set-sports"}, Into: &Into{Step: "set-sports", Value: ""}},
		"a state of a button":      {Op: OpCheck, Step: "click-all-sports", Shows: &Shows{Line: `~ button "Next": "disabled" → ""`}},
		"a masked token":           {Op: OpCheck, Step: "click-all-sports", Shows: &Shows{Line: `+ text "Key ⟪token⟫"`}},
	})
	if got := rewrite(t, r, Op{Op: OpCheck, Step: "click-all-sports", Shows: &Shows{Line: `~ checkbox "Sports": "" → "checked"`}}); got.N == 0 {
		t.Fatalf("a check that the box is ticked: %q", got.Skipped)
	}
	if c := r.Steps()[1].After[0]; c.Value != nil || c.Checked == nil || !*c.Checked || c.Role != "checkbox" {
		t.Errorf("the check %+v", c)
	}
}

// TestRewritePutsNoSealedColumnInAField checks that a merge or a check never
// binds a sealed column, live or in a recording made again (Restored): a
// page can show the text "⟪account_number⟫", which is how evidence writes
// the column's cell, so only what the person typed puts a sealed value in
// a field.
func TestRewritePutsNoSealedColumnInAField(t *testing.T) {
	columns, sealed := []string{"name", "account_number"}, []string{"account_number"}
	live, err := Start(columns, sealed, map[string]string{"name": "Ravi", "account_number": "4410003"})
	if err != nil {
		t.Fatal(err)
	}
	for when, r := range map[string]*Recording{"live": live, "made again": Restored(columns, sealed, map[string]string{"name": "Ravi"})} {
		add := func(c protocol.Captured, changes ...string) {
			c.Evidence = &protocol.Evidence{Changes: changes}
			r.Add(c)
		}
		add(one(protocol.CapturedClick, in("textbox", "Notes"), ""), `~ textbox "Notes": "" → "Hello"`)
		add(one(protocol.CapturedSet, in("textbox", "Notes"), "Hello"), `~ textbox "Notes": "Hello" → "⟪account_number⟫"`)
		add(one(protocol.CapturedClick, in("button", "Save"), ""), `~ text "Reference": "" → "⟪account_number⟫"`)
		t.Run(when, func(t *testing.T) {
			refused(t, r, map[string]Op{
				"a merge into a sealed column": {Op: OpMerge, Steps: []string{"click-notes", "set-notes"},
					Into: &Into{Step: "set-notes", Value: "${{ row.account_number }}"}},
				"a check of a sealed column": {Op: OpCheck, Step: "click-save", Shows: &Shows{Line: `~ text "Reference": "" → "⟪account_number⟫"`}},
			})
		})
	}
}
