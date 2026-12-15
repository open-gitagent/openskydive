// Tests for reading a window: its elements, their tokens, and waiting for
// something to show.

package desktop

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestReadWindowNumbersWhatAPersonCanActOn reads the Notes window and checks
// the list an agent sees. Each element a person can act on gets a number,
// which with the snapshot id is its token (s1:2 is the Title field). A
// group with nothing to say is folded away, and the Save button's own label
// is left out, since it only repeats the button's name.
func TestReadWindowNumbersWhatAPersonCanActOn(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.tool("read_window", map[string]any{"pid": 100})
	want := `window 11 "Notes" pid 100, snapshot s1, 3 elements
[1] button "Save"
[2] textbox "Title" = "draft" (editable)
[3] checkbox "Bold" (checked)
text "Ready"`
	if r.IsError || r.text() != want {
		t.Errorf("read_window answered\n%s\nwant\n%s", r.text(), want)
	}
	if r.Structured["snapshot"] != "s1" || r.Structured["elements"] != float64(3) {
		t.Errorf("structured: %v", r.Structured)
	}
	if again := c.tool("read_window", map[string]any{"window_id": 11}); again.Structured["snapshot"] != "s2" {
		t.Errorf("a second read is snapshot %v, want s2", again.Structured["snapshot"])
	}
}

// TestReadWindowFindsTheWindow checks how a read picks its window, and that
// it says why when it cannot.
func TestReadWindowFindsTheWindow(t *testing.T) {
	c := serveFake(t, newFake())
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "give pid or window_id"},
		{map[string]any{"pid": 999}, "pid 999 has no window"},
		{map[string]any{"window_id": 99}, "no window 99"},
		{map[string]any{"window_id": 12, "pid": 100}, "window 12 belongs to pid 200, not 100"},
	}
	for _, tc := range cases {
		r := c.tool("read_window", tc.args)
		if !r.IsError || !strings.Contains(r.text(), tc.want) {
			t.Errorf("read_window %v answered %q, want an error saying %q", tc.args, r.text(), tc.want)
		}
	}
}

// TestReadWindowWithAQueryListsOnlyMatches checks that a query keeps only
// the elements whose role, name or value holds it, as a flat list, and says
// so when nothing matches.
func TestReadWindowWithAQueryListsOnlyMatches(t *testing.T) {
	c := serveFake(t, newFake())
	if got := c.tool("read_window", map[string]any{"pid": 100, "query": "BOLD"}).text(); !strings.HasSuffix(got, "1 element\n[1] checkbox \"Bold\" (checked)") {
		t.Errorf("query BOLD answered\n%s", got)
	}
	if got := c.tool("read_window", map[string]any{"pid": 100, "query": "italic"}).text(); !strings.Contains(got, `nothing matches "italic"`) {
		t.Errorf("query italic answered\n%s", got)
	}
}

// TestALongReadKeepsWhatTheAgentActsOn reads a window with more elements
// than max_elements allows, and checks the read keeps the controls before
// plain text, and says how much it left out.
func TestALongReadKeepsWhatTheAgentActsOn(t *testing.T) {
	f := newFake()
	root := &Element{Role: "window", Name: "Notes"}
	for i := range 5 {
		root.Children = append(root.Children, &Element{Role: "text", Name: fmt.Sprintf("line %d", i)})
	}
	root.Children = append(root.Children, &Element{Role: "button", Name: "OK", Press: true})
	f.tree = root
	c := serveFake(t, f)
	got := c.tool("read_window", map[string]any{"pid": 100, "max_elements": 3}).text()
	if !strings.Contains(got, `[1] button "OK"`) || !strings.Contains(got, "3 more left out: 3 text and other elements") {
		t.Errorf("a read cut to 3 lines answered\n%s", got)
	}
}

// TestALongValueIsGivenWholeInTheData checks that a field whose value is too
// long for its line still gives the whole value in the read's data, so the
// runner can compare it exactly; and that full_text gives it whole in the
// text too.
func TestALongValueIsGivenWholeInTheData(t *testing.T) {
	f := newFake()
	long := strings.Repeat("word ", 40)
	f.tree.Children[1].Value = long
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	values, _ := r.Structured["values"].(map[string]any)
	if values["2"] != long {
		t.Errorf("values: %v, want line 2's whole value", r.Structured["values"])
	}
	full := c.tool("read_window", map[string]any{"pid": 100, "full_text": true}).text()
	if !strings.Contains(full, strings.TrimSpace(long)) {
		t.Errorf("full_text did not give the value whole:\n%s", full)
	}
}

// TestReadWindowGivesItsLinesAsItems reads a window with a table row and a
// long field, and checks the structured part gives the same lines as items,
// in order: each one's token when it has one, its role, name, value and
// states, its depth, and the item it sits under. The field's value, cut on
// its line, is whole in its item. The text is the same as without items. A
// read with a query gives a flat list.
func TestReadWindowGivesItsLinesAsItems(t *testing.T) {
	f := newFake()
	long := strings.Repeat("word ", 40)
	f.tree = &Element{Role: "window", Name: "Notes", Children: []*Element{
		{Role: "table", Name: "Accounts", Children: []*Element{
			{Role: "row", Children: []*Element{
				{Role: "cell", Name: "Harbor Savings Bank"},
				{Role: "cell", Name: "12-34-56"},
			}},
		}},
		{Role: "textbox", Name: "Note", Value: long, States: []string{"editable"}, Settable: true},
		{Role: "text", Name: "Ready"},
	}}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	wantText := `window 11 "Notes" pid 100, snapshot s1, 3 elements
table "Accounts"
  row
    [1] cell "Harbor Savings Bank"
    [2] cell "12-34-56"
[3] textbox "Note" = ` + clip(long, lineWidth) + ` (editable)
text "Ready"`
	if r.text() != wantText {
		t.Errorf("read_window answered\n%s\nwant\n%s", r.text(), wantText)
	}
	want := []item{
		{Role: "table", Name: "Accounts", Parent: -1},
		{Role: "row", Depth: 1, Parent: 0},
		{Token: "s1:1", Role: "cell", Name: "Harbor Savings Bank", Depth: 2, Parent: 1},
		{Token: "s1:2", Role: "cell", Name: "12-34-56", Depth: 2, Parent: 1},
		{Token: "s1:3", Role: "textbox", Name: "Note", Value: long, States: []string{"editable"}, Parent: -1},
		{Role: "text", Name: "Ready", Parent: -1},
	}
	if got := itemsOf(t, r); !reflect.DeepEqual(got, want) {
		t.Errorf("items:\n%+v\nwant\n%+v", got, want)
	}
	q := c.tool("read_window", map[string]any{"pid": 100, "query": "harbor savings"})
	if got, want := itemsOf(t, q), []item{{Token: "s2:1", Role: "cell", Name: "Harbor Savings Bank", Parent: -1}}; !reflect.DeepEqual(got, want) {
		t.Errorf("items of a read with a query: %+v, want %+v", got, want)
	}
}

// TestAReadShowsAnElementsIDAndClass checks that an element's id and
// class, as a web page's HTML gives them, show on its line as #id and
// .class (several classes as one .a.b, cut when long), and in its item, so
// a reader can tell look-alike elements apart; an element with neither
// shows as before.
func TestAReadShowsAnElementsIDAndClass(t *testing.T) {
	f := newFake()
	long := strings.Repeat("wide ", 20)
	f.tree = &Element{Role: "window", Name: "Notes", Children: []*Element{
		{Role: "button", Name: "Go", ID: "bank-go", Class: "go  primary", Press: true},
		{Role: "button", Name: "Go", Class: "go", Press: true},
		{Role: "textbox", Name: "Search", Value: "jp", ID: "q", States: []string{"editable"}, Settable: true},
		{Role: "button", Name: "Save", Class: long, Press: true},
		{Role: "button", Name: "Cancel", Press: true},
	}}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	want := `window 11 "Notes" pid 100, snapshot s1, 5 elements
[1] button "Go" #bank-go .go.primary
[2] button "Go" .go
[3] textbox "Search" = "jp" #q (editable)
[4] button "Save" .wide.wide.wide.wide.wide.wide.wide.wide.…
[5] button "Cancel"`
	if r.text() != want {
		t.Errorf("read_window answered\n%s\nwant\n%s", r.text(), want)
	}
	items := itemsOf(t, r)
	if items[0].ID != "bank-go" || items[0].Class != "go primary" || items[1].ID != "" || items[1].Class != "go" {
		t.Errorf("items: %+v", items)
	}
}

// itemsOf reads the items of a read_window answer.
func itemsOf(t *testing.T, r toolResult) []item {
	t.Helper()
	b, err := json.Marshal(r.Structured["items"])
	if err != nil {
		t.Fatal(err)
	}
	var items []item
	if err := json.Unmarshal(b, &items); err != nil {
		t.Fatalf("items: %v: %s", err, b)
	}
	return items
}

// TestReadsGiveBackHandlesTheyNoLongerHold checks that the driver hands each
// element handle back to the backend once it stops holding it: at once for
// the elements a read gives no token, and for the rest when their snapshot
// is pushed out by newer reads. On Windows these handles hold memory in the
// app being read, so keeping them would leak.
func TestReadsGiveBackHandlesTheyNoLongerHold(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("read_window", map[string]any{"pid": 100})
	got := f.releasedRefs()
	for _, ref := range []any{"window", "save-label", "group", "ready"} {
		if !slices.Contains(got, ref) {
			t.Errorf("after one read, %v was not given back; given back: %v", ref, got)
		}
	}
	if slices.Contains(got, "save") {
		t.Error("the Save button was given back while its token still works")
	}
	for range maxSnapshots {
		c.tool("read_window", map[string]any{"pid": 100})
	}
	if !slices.Contains(f.releasedRefs(), "save") {
		t.Error("the first read's Save button was not given back once its snapshot was pushed out")
	}
}

// TestReadWindowWaitsForSomethingToShow checks wait: the driver reads the
// window again until the query matches, then gives that read. With gone it
// waits for the matches to go. A wait that runs out is an error that says
// what did not show.
func TestReadWindowWaitsForSomethingToShow(t *testing.T) {
	f := newFake()
	f.treeAt = func(reads int) *Element {
		tree := notesTree()
		if reads >= 3 {
			tree.Children[3].Name = "Saved"
		}
		return tree
	}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100, "query": "saved", "wait": 5})
	if r.IsError || !strings.Contains(r.text(), `"saved" shows`) || !strings.Contains(r.text(), `text "Saved"`) {
		t.Errorf("a wait for saved answered\n%s", r.text())
	}
	gone := c.tool("read_window", map[string]any{"pid": 100, "query": "draft", "wait": 1, "gone": true})
	if !gone.IsError || !strings.Contains(gone.text(), `"draft" still shows after`) {
		t.Errorf("a wait for draft to go answered\n%s", gone.text())
	}
}

// TestAWaitEndsWhenTheAppOpensAWindow checks that a wait stops early when
// the app opens another window meanwhile (an error popup, say), so the
// agent reads it instead of waiting out the limit.
func TestAWaitEndsWhenTheAppOpensAWindow(t *testing.T) {
	f := newFake()
	f.treeAt = func(reads int) *Element {
		if reads == 2 {
			f.windows = append(f.windows, Window{ID: 13, PID: 100, App: "notes", Title: "Error"})
		}
		return notesTree()
	}
	c := serveFake(t, f)
	start := time.Now()
	r := c.tool("read_window", map[string]any{"pid": 100, "query": "saved", "wait": 30})
	if !strings.Contains(r.text(), `window 13 "Error" (pid 100) opened`) || time.Since(start) > 10*time.Second {
		t.Errorf("a wait while a window opened answered after %s\n%s", time.Since(start), r.text())
	}
}

// TestWaitNeedsAQuery checks the arguments a wait needs.
func TestWaitNeedsAQuery(t *testing.T) {
	c := serveFake(t, newFake())
	for args, want := range map[string]string{
		`{"pid":100,"wait":5}`:                "wait needs query",
		`{"pid":100,"query":"x","wait":61}`:   "wait is 1 to 60 seconds",
		`{"pid":100,"query":"x","gone":true}`: "gone goes with wait",
	} {
		r := c.tool("read_window", rawJSON(args))
		if !r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("read_window %s answered %q, want an error saying %q", args, r.text(), want)
		}
	}
}

// TestAReadSaysTheWindowAsAStepNamesIt checks that a read gives its
// window's app and the name a step gives the window, a browser's its
// page's title alone, so what an agent does in it can be kept as steps.
func TestAReadSaysTheWindowAsAStepNamesIt(t *testing.T) {
	f := newFake()
	f.windows[1].Title = "Manage Bank Accounts - Profile 1 - Microsoft Edge"
	c := serveFake(t, f)
	for id, want := range map[int64][2]string{11: {"notes", "Notes"}, 12: {"browser", "Manage Bank Accounts"}} {
		r := c.tool("read_window", map[string]any{"window_id": id})
		if r.IsError {
			t.Fatalf("read_window %d: %s", id, r.text())
		}
		if r.Structured["app"] != want[0] || r.Structured["named"] != want[1] {
			t.Errorf("window %d read as app %v, named %v; want %v", id, r.Structured["app"], r.Structured["named"], want)
		}
	}
}

// TestATextBeforeANamedFieldIsNotItsLabel checks that a field with a name
// of its own takes no label from the text before it: there that text is
// often a status line ("not submitted"), which changes as the screen does.
func TestATextBeforeANamedFieldIsNotItsLabel(t *testing.T) {
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Form", Children: []*Element{
		{Role: "text", Name: "not submitted"},
		{Role: "textbox", Name: "Name", Settable: true},
	}}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	want := `window 11 "Notes" pid 100, snapshot s1, 1 element
text "not submitted"
[1] textbox "Name"`
	if r.text() != want {
		t.Errorf("read_window answered\n%s\nwant\n%s", r.text(), want)
	}
}

// TestAReadShowsAFieldsLabelAndPlaceholder checks that a read gives each
// field the words of its label, the text just before it with no control
// between when its reader names none, and the hint it shows when empty,
// on its line and in its item, and that a query finds a field by either,
// so a step whose field has no name of its own still finds it.
func TestAReadShowsAFieldsLabelAndPlaceholder(t *testing.T) {
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Notes", Children: []*Element{
		{Role: "text", Name: "First Name"},
		{Role: "textbox", Settable: true, Placeholder: "As on your passport"},
		{Role: "button", Name: "Clear", Press: true},
		{Role: "textbox", Name: "Email", Label: "Work email", Settable: true},
		{Role: "text", Name: "Remarks"},
		{Role: "textbox", Name: "Remarks", Settable: true},
	}}
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100})
	want := `window 11 "Notes" pid 100, snapshot s1, 4 elements
text "First Name"
[1] textbox label "First Name" placeholder "As on your passport"
[2] button "Clear"
[3] textbox "Email" label "Work email"
text "Remarks"
[4] textbox "Remarks"`
	if r.text() != want {
		t.Errorf("read_window answered\n%s\nwant\n%s", r.text(), want)
	}
	items := itemsOf(t, r)
	if len(items) != 6 || items[1].Label != "First Name" || items[1].Placeholder != "As on your passport" || items[3].Label != "Work email" ||
		items[2].Label != "" || items[5].Label != "" {
		t.Errorf("items %+v", items)
	}
	for _, query := range []string{"first name", "passport", "work email"} {
		q := c.tool("read_window", map[string]any{"pid": 100, "query": query})
		found := false
		for _, it := range itemsOf(t, q) {
			found = found || it.Token != "" && it.Role == "textbox"
		}
		if !found {
			t.Errorf("query %q answered\n%s", query, q.text())
		}
	}
}
