// Tests for the tools that work with what a window holds: tables, selected
// text, pasting, file dialogs and dragging.

package desktop

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// accountsTree is a window with a table of bank accounts: a row of column
// headers, and two rows, the second with a link in its last cell.
func accountsTree() *Element {
	return &Element{Role: "window", Name: "Notes", Children: []*Element{
		{Role: "table", Name: "Accounts", Children: []*Element{
			{Role: "row", Children: []*Element{{Role: "columnheader", Name: "Bank"}, {Role: "columnheader", Name: "Branch"}}},
			{Role: "row", Children: []*Element{{Role: "cell", Name: "First Bank", Ref: "c1"}, {Role: "cell", Name: "Main St", Ref: "c2"}}},
			{Role: "row", Children: []*Element{{Role: "cell", Name: "Second Bank", Ref: "c3"}, {Role: "cell", Children: []*Element{{Role: "link", Name: "Open", Press: true, Ref: "open-link"}}}}},
		}},
		{Role: "button", Name: "Close", Press: true, Ref: "close"},
	}}
}

// TestReadTableGivesRowsAndColumns reads the table a cell sits in and checks
// the agent sees its column headers and each row's cells, each cell with a
// token; a cell holding only a link is listed as that link.
func TestReadTableGivesRowsAndColumns(t *testing.T) {
	f := newFake()
	f.tree = accountsTree()
	c := serveFake(t, f)
	c.read()
	r := c.tool("read_table", map[string]any{"element_token": "s1:1"})
	want := `table "Accounts" in window 11 "Notes" pid 100, snapshot s2: rows 1-2 of 2, 2 columns
columns: "Bank" | "Branch"
1: [1] "First Bank" | [2] "Main St"
2: [3] "Second Bank" | [4] link "Open"`
	if r.IsError || r.text() != want {
		t.Errorf("read_table answered\n%s\nwant\n%s", r.text(), want)
	}
	page := c.tool("read_table", map[string]any{"element_token": "s1:1", "start_row": 2, "max_rows": 1}).text()
	if !strings.Contains(page, "rows 2-2 of 2") || !strings.Contains(page, `2: [1] "Second Bank"`) {
		t.Errorf("read_table from row 2 answered\n%s", page)
	}
	if r := c.tool("read_table", map[string]any{"element_token": "s1:6"}); !r.IsError || !strings.Contains(r.text(), "not within a table") {
		t.Errorf("read_table on the Close button answered %q", r.text())
	}
}

// TestATableWhoseRowsHoldNoCellsUsesTheirItems reads a table as AppKit
// gives one: rows that hold fields rather than cells, and the table's
// columns beside them. Each field is a cell of its own column, and the
// columns add no rows.
func TestATableWhoseRowsHoldNoCellsUsesTheirItems(t *testing.T) {
	field := func(v, ref string) *Element {
		return &Element{Role: "textbox", Value: v, States: []string{"editable"}, Settable: true, Ref: ref}
	}
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Notes", Children: []*Element{
		{Role: "table", Name: "Ledger", Children: []*Element{
			{Role: "row", Children: []*Element{field("INV-1", "a1"), field("Acme", "a2")}},
			{Role: "row", Children: []*Element{field("INV-2", "b1"), field("Globex", "b2")}},
			{Role: "column", Children: []*Element{field("INV-1", "a1"), field("INV-2", "b1")}},
		}},
	}}
	c := serveFake(t, f)
	c.read()
	r := c.tool("read_table", map[string]any{"element_token": "s1:1"})
	want := `table "Ledger" in window 11 "Notes" pid 100, snapshot s2: rows 1-2 of 2, 2 columns
1: [1] textbox = "INV-1" (editable) | [2] textbox = "Acme" (editable)
2: [3] textbox = "INV-2" (editable) | [4] textbox = "Globex" (editable)`
	if r.IsError || r.text() != want {
		t.Errorf("read_table answered\n%s\nwant\n%s", r.text(), want)
	}
}

// TestHighlightTextSelectsPartOfAnElement checks that highlight_text finds
// the text in the element and selects that span, by occurrence or by
// position, and says when the text is not there.
func TestHighlightTextSelectsPartOfAnElement(t *testing.T) {
	f := newFake()
	f.tree.Children[1].Value = "one two one"
	c := serveFake(t, f)
	c.read()
	c.tool("highlight_text", map[string]any{"element_token": "s1:2", "text": "one", "occurrence": 2})
	c.tool("highlight_text", map[string]any{"element_token": "s1:2", "start": 4, "end": 7})
	if got := f.done(); !slices.Equal(got, []string{"select title 8-11", "select title 4-7"}) {
		t.Errorf("the backend did %v", got)
	}
	if r := c.tool("highlight_text", map[string]any{"element_token": "s1:2", "text": "three"}); !r.IsError || !strings.Contains(r.text(), "does not hold that text") {
		t.Errorf("highlighting text that is not there answered %q", r.text())
	}
}

// TestPasteIntoChecksTheFieldShowsTheText checks that paste_into puts the
// text on the clipboard, pastes it into the focused field, checks the field
// shows it, and empties the clipboard after, so nothing lingers there; and
// that a paste the field does not show is reported.
func TestPasteIntoChecksTheFieldShowsTheText(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("paste_into", map[string]any{"element_token": "s1:2", "text": " and more"})
	want := []string{"focus title", `clipboard " and more"`, "key v" + held(commandMods()), `clipboard ""`}
	if r.IsError || !strings.Contains(r.text(), "which shows them") || !slices.Equal(f.done(), want) {
		t.Errorf("paste_into answered %q; the backend did %v", r.text(), f.done())
	}
	f.noPaste = true
	if r := c.tool("paste_into", map[string]any{"element_token": "s1:2", "text": "lost"}); !r.IsError || !strings.Contains(r.text(), "does not show") {
		t.Errorf("a paste the field ignored answered %q", r.text())
	}
}

// TestFillFilePathTypesThePathAndOpens checks that fill_file_path puts the
// whole path in an Open dialog's field, checks the field holds it, presses
// Enter, and says the dialog closed.
func TestFillFilePathTypesThePathAndOpens(t *testing.T) {
	f := newFake()
	f.showOpenDialog()
	c := serveFake(t, f)
	if r := c.tool("read_window", map[string]any{"window_id": 15}); r.IsError {
		t.Fatal(r.text())
	}
	r := c.tool("fill_file_path", map[string]any{"element_token": "s1:1", "path": `C:\Reports\march.xlsx`})
	if r.IsError || !strings.Contains(r.text(), "the dialog closed") {
		t.Errorf("fill_file_path answered %q; the backend did %v", r.text(), f.done())
	}
	if got := f.done(); !slices.Contains(got, `set filename = C:\Reports\march.xlsx`) || got[len(got)-1] != "key enter" {
		t.Errorf("the backend did %v", got)
	}
}

// TestFillFilePathTypesOverANameTheFieldTakesNoSetFor checks that
// fill_file_path, in a dialog whose file name field offers a name and
// takes no set, as Windows' file dialogs answer, selects the name and
// types the path over it, then presses Enter once the field holds it.
func TestFillFilePathTypesOverANameTheFieldTakesNoSetFor(t *testing.T) {
	f := newFake()
	f.showOpenDialog()
	field := f.dialog.Children[0]
	field.Settable, field.Value = false, "line 1.txt"
	c := serveFake(t, f)
	if r := c.tool("read_window", map[string]any{"window_id": 15}); r.IsError {
		t.Fatal(r.text())
	}
	r := c.tool("fill_file_path", map[string]any{"element_token": "s1:1", "path": `C:\Reports\march.txt`})
	if r.IsError || !strings.Contains(r.text(), "the dialog closed") || field.Value != `C:\Reports\march.txt` {
		t.Errorf("fill_file_path answered %q; the field holds %q", r.text(), field.Value)
	}
	got := f.done()
	if i := slices.Index(got, "key a"+held(commandMods())); i < 0 || i+2 >= len(got) || got[i+1] != `type C:\Reports\march.txt` || got[len(got)-1] != "key enter" {
		t.Errorf("the backend did %v", got)
	}
}

// TestDragElementDragsFromOneToAnother checks that drag_element drags from
// the middle of one element to the middle of another.
func TestDragElementDragsFromOneToAnother(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("drag_element", map[string]any{"from": map[string]any{"element_token": "s1:1"}, "to": map[string]any{"element_token": "s1:3"}})
	if r.IsError || !slices.Equal(f.done(), []string{"drag 140,70 to 130,150"}) {
		t.Errorf("drag_element answered %q; the backend did %v", r.text(), f.done())
	}
}

// TestATableCutShortGivesNoTokensForRowsItLeftOut checks that when a table's
// rows run past what one answer holds, the rows left out get no tokens: each
// token names an element some line shows.
func TestATableCutShortGivesNoTokensForRowsItLeftOut(t *testing.T) {
	f := newFake()
	table := &Element{Role: "table", Name: "Big"}
	for i := range maxTableRows {
		name := strings.Repeat("x", 70) + fmt.Sprint(i)
		table.Children = append(table.Children, &Element{Role: "row", Children: []*Element{{Role: "cell", Name: name}, {Role: "cell", Name: name}}})
	}
	f.tree = &Element{Role: "window", Name: "Notes", Children: []*Element{table}}
	c := serveFake(t, f)
	c.read()
	r := c.tool("read_table", map[string]any{"element_token": "s1:1", "max_rows": maxTableRows})
	given, _ := r.Structured["given"].(float64)
	if r.IsError || given == 0 || given >= maxTableRows {
		t.Fatalf("read_table answered %v rows of %d: %q", given, maxTableRows, r.Structured)
	}
	past := fmt.Sprintf("s2:%d", int(given)*2+1)
	if click := c.tool("click_element", map[string]any{"element_token": past}); !strings.Contains(click.text(), "has no element") {
		t.Errorf("token %s, past the rows shown, answered %q", past, click.text())
	}
}

// TestReadTableAsksTheSystemsTableInterface checks that a system with a
// table interface of its own (UI Automation's Grid, the Java Access
// Bridge's tables) is asked for the rows, so a table longer than the window
// shows can be read past what is scrolled into view; and that a row the
// system cannot give is said to be out of view, with no token.
func TestReadTableAsksTheSystemsTableInterface(t *testing.T) {
	f := newFake()
	f.tree = accountsTree()
	f.table = func(_ *Element, start, max int) (Table, error) {
		cells := [][]*Element{
			{{Role: "cell", Name: fmt.Sprintf("Bank %d", start+1)}, {Role: "cell", Name: "North"}},
			nil, // a row the system could not give
		}
		return Table{Rows: 500, Cols: 2, Headers: []string{"Bank", "Branch"}, Cells: cells}, nil
	}
	c := serveFake(t, f)
	c.read()
	r := c.tool("read_table", map[string]any{"element_token": "s1:1", "start_row": 300, "max_rows": 2})
	for _, want := range []string{"rows 300-301 of 500", `300: [1] "Bank 300" | [2] "North"`, "301: not in the window's read (scrolled out of view)"} {
		if r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("read_table through the system's table answered\n%s\nwant it to say %q", r.text(), want)
		}
	}
}
