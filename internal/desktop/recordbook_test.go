// Tests for recording in a workbook: what a person does in a pretend
// Excel, captured from the workbook's own state, not its screen.

package desktop

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// excelActions are the excel actions captured, each as JSON, for a test to
// compare whole.
func excelActions(t *testing.T, cs []protocol.Captured) []string {
	t.Helper()
	var out []string
	for _, c := range cs {
		if c.Kind != protocol.CapturedExcel || c.Excel == nil {
			t.Errorf("captured %s %+v, not an excel action", c.Kind, c.Target)
			continue
		}
		b, _ := json.Marshal(c.Excel)
		out = append(out, string(b))
	}
	return out
}

// set puts a value in a cell of the pretend sheet, as Excel does once the
// person commits it.
func (f *fakeBooks) set(row, col int, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.book.Sheet.Rows[row][col] = value
	f.book.Saved = false
}

// insert puts a blank sheet row at index at, as Ctrl+Shift+= does.
func (f *fakeBooks) insert(at int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &f.book.Sheet
	s.Rows = slices.Insert(s.Rows, at, make([]string, len(s.Headers)))
	f.book.Saved = false
}

// TestWorkInAWorkbookIsCapturedFromItsState records a person inserting a
// row after INV-1003 and typing its cells cell to cell with Tab, changing
// INV-1005's amount, typing a row at the end, and saving the workbook as
// a copy through Excel's dialog. Each is one excel action, a row named by
// its key, cells by header, the first after a wait until loaded; nothing
// of the screen is captured.
func TestWorkInAWorkbookIsCapturedFromItsState(t *testing.T) {
	f := newFakeBooks()
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 200, Y: 200, Button: "left"}) // a cell of INV-1003's row
	f.person(Input{Key: "space", Mods: []string{"shift"}})
	f.insert(3)
	f.person(Input{Key: "=", Mods: []string{"ctrl", "shift"}})
	for col, v := range []string{"INV-1003A", "Staples", "35"} {
		f.person(Input{Key: string(rune('a' + col))}) // typing, no read
		f.set(3, col, v)
		f.person(Input{Key: "tab"})
	}
	f.person(Input{X: 300, Y: 260, Button: "left"}) // INV-1005's amount
	f.set(5, 2, "55")
	f.person(Input{Key: "enter"})
	f.person(Input{Key: "end", Mods: []string{"ctrl"}})
	f.insert(6) // typed below the table, which grows by a row
	f.set(6, 0, "INV-1006")
	f.person(Input{Key: "tab"})
	f.set(6, 2, "60")
	f.person(Input{Key: "enter"})
	f.person(Input{Key: "f12"})
	f.mu.Lock()
	f.book.Name, f.book.Path, f.book.Saved = "copy.xlsx", `C:\work\copy.xlsx`, true
	f.mu.Unlock()
	f.focusWindow(15) // Excel's Save As dialog
	f.person(Input{Key: "enter"})
	if r := c.tool("stop_recording", map[string]any{}); r.IsError {
		t.Fatalf("stop_recording: %s", r.text())
	}
	got := excelActions(t, c.captured(0))
	want := []string{
		`{"workbook":"lines.xlsx","sheet":"Lines","do":"wait_loaded"}`,
		`{"workbook":"lines.xlsx","sheet":"Lines","do":"insert_row","after":{"column":"Invoice","value":"INV-1003"},` +
			`"cells":[{"column":"Invoice","value":"INV-1003A"},{"column":"Item","value":"Staples"},{"column":"Amount","value":"35"}]}`,
		`{"workbook":"lines.xlsx","sheet":"Lines","do":"set_cells","row":{"column":"Invoice","value":"INV-1005"},"cells":[{"column":"Amount","value":"55"}]}`,
		`{"workbook":"lines.xlsx","sheet":"Lines","do":"insert_row","cells":[{"column":"Invoice","value":"INV-1006"},{"column":"Amount","value":"60"}]}`,
		`{"workbook":"lines.xlsx","do":"save_as","path":"C:\\work\\copy.xlsx"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("captured\n%s\nwant\n%s", jsonLines(got), jsonLines(want))
	}
}

// TestAWorkbookLoadingIsNoChange records a workbook whose query fills its
// rows while the person waits: no row inserted or set is captured, and
// the change after it is.
func TestAWorkbookLoadingIsNoChange(t *testing.T) {
	f := newFakeBooks()
	f.book.Sheet.Rows = nil
	f.busy = 1
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	full := newFakeBooks()
	f.mu.Lock()
	f.book.Sheet.Rows = full.book.Sheet.Rows
	f.mu.Unlock()
	f.person(Input{X: 200, Y: 200, Button: "left"})
	f.set(0, 1, "Markers")
	f.person(Input{Key: "enter"})
	c.tool("stop_recording", map[string]any{})
	got := excelActions(t, c.captured(0))
	want := []string{
		`{"workbook":"lines.xlsx","sheet":"Lines","do":"wait_loaded"}`,
		`{"workbook":"lines.xlsx","sheet":"Lines","do":"set_cells","row":{"column":"Invoice","value":"INV-1001"},"cells":[{"column":"Item","value":"Markers"}]}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("captured\n%s\nwant\n%s", jsonLines(got), jsonLines(want))
	}
}

// TestAKeyIsTheFirstColumnWhoseValueIsTheRowsAlone names a sheet row by
// the first column, left to right, whose value no other row has.
func TestAKeyIsTheFirstColumnWhoseValueIsTheRowsAlone(t *testing.T) {
	s := Sheet{Headers: []string{"Line", "Invoice", "Item"}, Rows: [][]string{
		{"1", "INV-1", "Ink"}, {"1", "INV-2", "Ink"}, {"2", "", "Pens"}, {"=A1+1", "INV-2", "Tape"},
	}}
	for row, want := range []*protocol.SheetCell{
		{Column: "Invoice", Value: "INV-1"}, nil, {Column: "Line", Value: "2"}, {Column: "Item", Value: "Tape"},
	} {
		if got := keyOf(s, row); !(got == nil && want == nil || got != nil && want != nil && *got == *want) {
			t.Errorf("row %d: key %+v, want %+v", row, got, want)
		}
	}
}

// jsonLines writes captured actions one to a line, for an error message.
func jsonLines(lines []string) string {
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}

// focusWindow gives window id the keyboard focus, adding it as a dialog
// of the pretend app when it is not open yet.
func (f *fakeBooks) focusWindow(id int64) {
	f.fake.mu.Lock()
	defer f.fake.mu.Unlock()
	if !slices.ContainsFunc(f.windows, func(w Window) bool { return w.ID == id }) {
		f.windows = append([]Window{{ID: id, PID: 100, App: "notes", Title: "Save As", Bounds: Rect{X: 300, Y: 200, W: 400, H: 300}}}, f.windows...)
	}
	for i := range f.windows {
		f.windows[i].Focused = f.windows[i].ID == id
	}
}
