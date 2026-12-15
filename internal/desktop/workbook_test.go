// Tests for the workbook tools: a sheet row found by its key, cells by
// their header, on a pretend workbook.

package desktop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeBooks is the pretend desktop with one workbook open in a pretend
// spreadsheet app: lines.xlsx, its sheet Lines.
type fakeBooks struct {
	*fake
	mu    sync.Mutex
	book  Book
	busy  int      // reads still to come that find it loading
	keeps bool     // a cell set keeps its old value, as a cell Excel refuses
	acts  []string // the saves asked of the workbook, in order
	// window is the id of the window that shows the workbook.
	window int64
}

// newFakeBooks is the pretend desktop with lines.xlsx open, five lines in
// its sheet.
func newFakeBooks() *fakeBooks {
	f := &fakeBooks{fake: newFake(), window: 11}
	f.book = Book{Name: "lines.xlsx", Path: `C:\work\lines.xlsx`, Saved: true, Sheet: Sheet{Name: "Lines",
		Headers: []string{"Invoice", "Item", "Amount"},
		Rows: [][]string{
			{"INV-1001", "Pens", "10"}, {"INV-1002", "Paper", "20"}, {"INV-1003", "Ink", "30"},
			{"INV-1004", "Tape", "40"}, {"INV-1005", "Glue", "50"},
		}}}
	return f
}

// open finds the workbook by name, as a backend does.
func (f *fakeBooks) open(name, sheet string) error {
	if !SameBook(f.book.Name, name) {
		return errors.New("no workbook " + name + " is open")
	}
	if sheet != "" && sheet != f.book.Sheet.Name {
		return errors.New("no sheet " + sheet)
	}
	return nil
}

// Spreadsheet says window 11, which shows the workbook, and window 15, a
// dialog of the app, are the spreadsheet app's.
func (f *fakeBooks) Spreadsheet(w Window) bool {
	return w.ID == f.window || w.ID == 15
}

// BookIn reads the workbook window 11 shows.
func (f *fakeBooks) BookIn(ctx context.Context, w Window) (Book, error) {
	if w.ID != f.window {
		return Book{}, errors.New("the window shows no workbook")
	}
	f.mu.Lock()
	name := f.book.Name
	f.mu.Unlock()
	return f.ReadBook(ctx, name, "")
}

// ReadBook gives a copy of the workbook as it is.
func (f *fakeBooks) ReadBook(_ context.Context, name, sheet string) (Book, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.open(name, sheet); err != nil {
		return Book{}, err
	}
	b := f.book
	b.Busy = f.busy > 0
	if f.busy > 0 {
		f.busy--
	}
	b.Sheet.Rows = nil
	for _, r := range f.book.Sheet.Rows {
		b.Sheet.Rows = append(b.Sheet.Rows, slices.Clone(r))
	}
	return b, nil
}

// InsertRow puts a blank sheet row at index at, then sets its cells.
func (f *fakeBooks) InsertRow(ctx context.Context, name, sheet string, at int, cells map[int]string) error {
	f.mu.Lock()
	if err := f.open(name, sheet); err != nil {
		f.mu.Unlock()
		return err
	}
	s := &f.book.Sheet
	s.Rows = slices.Insert(s.Rows, at, make([]string, len(s.Headers)))
	f.book.Saved = false
	f.mu.Unlock()
	return f.SetCells(ctx, name, sheet, at, cells)
}

// SetCells sets cells of the sheet row at index row, unless keeps.
func (f *fakeBooks) SetCells(_ context.Context, name, sheet string, row int, cells map[int]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.open(name, sheet); err != nil {
		return err
	}
	for c, v := range cells {
		if !f.keeps {
			f.book.Sheet.Rows[row][c] = v
		}
	}
	f.book.Saved = false
	return nil
}

// SaveBook saves the workbook, as path when given.
func (f *fakeBooks) SaveBook(_ context.Context, name, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.open(name, ""); err != nil {
		return err
	}
	if path != "" {
		f.book.Path = path
		f.book.Name = path[strings.LastIndex(path, `\`)+1:]
	}
	f.book.Saved = true
	f.acts = append(f.acts, "save "+f.book.Path)
	return nil
}

// rows is a copy of the sheet's rows.
func (f *fakeBooks) rows() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, r := range f.book.Sheet.Rows {
		out = append(out, slices.Clone(r))
	}
	return out
}

// TestARowIsInsertedAfterTheRowItsKeyNames inserts a sheet row after the
// one where Invoice is INV-1003, its cells named by their headers in any
// case, and finds them there, the rows below moved down.
func TestARowIsInsertedAfterTheRowItsKeyNames(t *testing.T) {
	f := newFakeBooks()
	c := serveFake(t, f)
	r := c.tool("insert_sheet_row", map[string]any{"workbook": "lines", "sheet": "Lines",
		"after": map[string]any{"column": "invoice", "value": "INV-1003"},
		"cells": []map[string]any{{"column": "Invoice", "value": "INV-1003A"}, {"column": "amount", "value": "35"}}})
	if r.IsError {
		t.Fatalf("insert_sheet_row: %s", r.text())
	}
	rows := f.rows()
	if len(rows) != 6 || !slices.Equal(rows[3], []string{"INV-1003A", "", "35"}) || rows[4][0] != "INV-1004" {
		t.Errorf("rows %q", rows)
	}
	if r.Structured["route"] != "automation" {
		t.Errorf("route %v, want automation", r.Structured["route"])
	}
}

// TestARowIsInsertedAtTheEnd inserts a sheet row after the last when no
// row is named.
func TestARowIsInsertedAtTheEnd(t *testing.T) {
	f := newFakeBooks()
	c := serveFake(t, f)
	r := c.tool("insert_sheet_row", map[string]any{"workbook": "lines.xlsx",
		"cells": []map[string]any{{"column": "Invoice", "value": "INV-1006"}}})
	if r.IsError {
		t.Fatalf("insert_sheet_row: %s", r.text())
	}
	if rows := f.rows(); len(rows) != 6 || rows[5][0] != "INV-1006" {
		t.Errorf("rows %q", rows)
	}
}

// TestASheetRowIsNamedByOneRowAlone refuses, with nothing changed, a key
// no sheet row holds, one two rows hold, a header the sheet does not
// have, and a value Excel would read as a formula.
func TestASheetRowIsNamedByOneRowAlone(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no row", map[string]any{"after": map[string]any{"column": "Invoice", "value": "INV-9999"}},
			`no sheet row of Lines where Invoice is "INV-9999"`},
		{"two rows", map[string]any{"after": map[string]any{"column": "Item", "value": "Ink"}},
			`2 sheet rows of Lines where Item is "Ink"`},
		{"no header", map[string]any{"cells": []map[string]any{{"column": "Price", "value": "1"}}},
			`no column "Price" in Lines: its headers are Invoice, Item, Amount`},
		{"a formula", map[string]any{"cells": []map[string]any{{"column": "Item", "value": "=WEBSERVICE(\"x\")"}}},
			"a cell takes a value, never a formula"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBooks()
			if tc.name == "two rows" {
				f.book.Sheet.Rows[0][1] = "Ink"
			}
			c := serveFake(t, f)
			tc.args["workbook"] = "lines.xlsx"
			r := c.tool("insert_sheet_row", tc.args)
			if !r.IsError || !strings.Contains(r.text(), tc.want) {
				t.Errorf("answer %q, want an error saying %q", r.text(), tc.want)
			}
			if len(f.rows()) != 5 {
				t.Errorf("rows changed: %q", f.rows())
			}
		})
	}
}

// TestCellsOfAKeyedRowAreSetAndReadBack sets the cells of the row where
// Invoice is INV-1002; a cell the workbook does not keep is told as not
// held.
func TestCellsOfAKeyedRowAreSetAndReadBack(t *testing.T) {
	f := newFakeBooks()
	c := serveFake(t, f)
	args := map[string]any{"workbook": "lines.xlsx", "row": map[string]any{"column": "Invoice", "value": "INV-1002"},
		"cells": []map[string]any{{"column": "Amount", "value": "25.50"}}}
	if r := c.tool("set_sheet_cells", args); r.IsError {
		t.Fatalf("set_sheet_cells: %s", r.text())
	}
	if rows := f.rows(); rows[1][2] != "25.50" {
		t.Errorf("row %q", rows[1])
	}
	f.keeps = true
	args["cells"] = []map[string]any{{"column": "Amount", "value": "99"}}
	r := c.tool("set_sheet_cells", args)
	if !r.IsError || r.Structured["held"] != false || !strings.Contains(r.text(), `Amount reads "25.50"`) {
		t.Errorf("a cell not kept answered %q %v", r.text(), r.Structured)
	}
}

// TestANumberReadBackAsExcelWritesItHolds takes a cell set to "99.50"
// that reads "99.5" as holding its value: Excel keeps the number.
func TestANumberReadBackAsExcelWritesItHolds(t *testing.T) {
	if !sameCell("99.5", "99.50") || !sameCell("100", " 100 ") || sameCell("99.5", "99.6") || sameCell("Ink", "ink ") {
		t.Error("sameCell compares numbers as numbers and other text exactly, spaces aside")
	}
}

// TestAWorkbookIsWaitedForUntilLoaded waits while the workbook loads.
func TestAWorkbookIsWaitedForUntilLoaded(t *testing.T) {
	f := newFakeBooks()
	f.busy = 2
	c := serveFake(t, f)
	r := c.tool("wait_workbook", map[string]any{"workbook": "lines.xlsx", "timeout": 10})
	if r.IsError {
		t.Fatalf("wait_workbook: %s", r.text())
	}
	if f.busy != 0 || !strings.Contains(r.text(), "5 sheet rows") {
		t.Errorf("busy %d, answer %q", f.busy, r.text())
	}
}

// TestAWorkbookIsSavedAsAPathAndReadBack saves the workbook as a copy and
// reads back that it is there.
func TestAWorkbookIsSavedAsAPathAndReadBack(t *testing.T) {
	f := newFakeBooks()
	c := serveFake(t, f)
	r := c.tool("save_workbook", map[string]any{"workbook": "lines.xlsx", "path": `C:\work\copy.xlsx`})
	if r.IsError {
		t.Fatalf("save_workbook: %s", r.text())
	}
	if !slices.Equal(f.acts, []string{`save C:\work\copy.xlsx`}) || !strings.Contains(r.text(), "copy.xlsx") {
		t.Errorf("did %q, answered %q", f.acts, r.text())
	}
}

// TestAWorkbookIsRead lists the sheet's headers and rows.
func TestAWorkbookIsRead(t *testing.T) {
	c := serveFake(t, newFakeBooks())
	r := c.tool("read_workbook", map[string]any{"workbook": "lines.xlsx"})
	if r.IsError {
		t.Fatalf("read_workbook: %s", r.text())
	}
	if !strings.Contains(r.text(), "Invoice | Item | Amount") || !strings.Contains(r.text(), "INV-1005 | Glue | 50") {
		t.Errorf("read %q", r.text())
	}
}

// TestNoWorkbooksWithoutTheApp refuses the workbook tools on a system
// whose backend cannot reach a spreadsheet app's automation.
func TestNoWorkbooksWithoutTheApp(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.tool("read_workbook", map[string]any{"workbook": "lines.xlsx"})
	if !r.IsError || !strings.Contains(r.text(), "Excel") {
		t.Errorf("answer %q", r.text())
	}
}
