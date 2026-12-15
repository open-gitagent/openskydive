// The workbook tools: a workbook open in a spreadsheet app read and changed
// through the app's own automation, never its screen (ADR 0018). A sheet
// row is found by the value a key column holds in it, a cell by its
// column's header.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Book is a workbook open in a spreadsheet app, as its automation reads it.
type Book struct {
	// Name is the workbook's name, as "lines.xlsx"; Path its whole path,
	// "" while it has never been saved.
	Name, Path string
	// Saved says nothing changed since it was last saved.
	Saved bool
	// Busy says the workbook is still loading: a query refreshing its
	// data, or a calculation not done.
	Busy  bool
	Sheet Sheet
}

// Sheet is a sheet's table: its first table where it has one, else what it
// uses, the first row its headers.
type Sheet struct {
	Name    string
	Headers []string
	// Rows are the sheet rows below the headers, each cell as a person
	// would type it: a number as "99.5", a formula with its "=", "" for an
	// empty cell. Each row has as many cells as there are headers.
	Rows [][]string
}

// Workbooks is a Backend that reads and changes the workbooks open in a
// spreadsheet app through the app's own automation: Excel's on Windows.
// A workbook is named as SameBook matches it; a sheet by its name, the
// one in front when "". Rows are indexes into Sheet.Rows.
type Workbooks interface {
	// Spreadsheet reports whether a window is the spreadsheet app's: one
	// showing a workbook, or another of its own, as its Save As dialog.
	// It asks the app nothing, so it is quick, and never waits on an app
	// busy while a person edits a cell.
	Spreadsheet(w Window) bool
	// BookIn reads the workbook a window of the app shows, and the sheet
	// in front; it fails for a window that shows none.
	BookIn(ctx context.Context, w Window) (Book, error)
	// ReadBook reads a workbook and one of its sheets.
	ReadBook(ctx context.Context, name, sheet string) (Book, error)
	// InsertRow inserts a blank sheet row at index at, the rows from there
	// moving down (len(Rows) for after the last), then sets its cells,
	// each by its column's index.
	InsertRow(ctx context.Context, name, sheet string, at int, cells map[int]string) error
	// SetCells sets cells of the sheet row at index row.
	SetCells(ctx context.Context, name, sheet string, row int, cells map[int]string) error
	// SaveBook saves the workbook where it is, or as path when given.
	SaveBook(ctx context.Context, name, path string) error
}

// SameBook reports whether a workbook open as open is the one a step names
// as want: the same name, case aside, with or without its extension.
func SameBook(open, want string) bool {
	want = strings.TrimSpace(want)
	return strings.EqualFold(open, want) || strings.EqualFold(strings.TrimSuffix(open, filepath.Ext(open)), want)
}

// routeAutomation is the route of an action through an app's own
// automation interface, as Excel's.
const routeAutomation = "automation"

// The limits of the workbook tools.
const (
	// maxBookWait is the longest, in seconds, wait_workbook waits.
	maxBookWait = 600
	// bookPoll is how far apart wait_workbook reads the workbook.
	bookPoll = 500 * time.Millisecond
	// maxSheetRows is the most sheet rows read_workbook gives.
	maxSheetRows = 200
)

// keyCell names a sheet row by the value its cell in a column holds.
type keyCell struct {
	Column string `json:"column"`
	Value  string `json:"value"`
}

// cellValue is one cell to set, by its column's header.
type cellValue struct {
	Column string `json:"column"`
	Value  string `json:"value"`
}

// addWorkbookTools registers the workbook tools.
func (d *Driver) addWorkbookTools() {
	book := map[string]any{
		"workbook": map[string]any{"type": "string", "description": "The workbook's name, as lines.xlsx; its extension may be left out."},
		"sheet":    map[string]any{"type": "string", "description": "The sheet's name; the one in front when left out."},
	}
	key := object(map[string]any{
		"column": map[string]any{"type": "string", "description": "A column's header."},
		"value":  map[string]any{"type": "string", "description": "The value the row's cell in that column holds, in one row alone."},
	})
	cells := map[string]any{"type": "array", "items": object(map[string]any{
		"column": map[string]any{"type": "string", "description": "The column's header."},
		"value":  map[string]any{"type": "string", "description": "The value, never a formula."},
	})}
	d.add("read_workbook", "Read a workbook open in Excel through Excel itself: its path, whether it is saved or still loading, and a sheet's headers and rows.",
		object(with(book, map[string]any{
			"max_rows": map[string]any{"type": "integer", "minimum": 1, "maximum": maxSheetRows, "description": "At most this many rows (default 50)."},
		})), d.readWorkbook)
	d.add("wait_workbook", "Wait until a workbook open in Excel has loaded its data: no query refreshing, nothing calculating.",
		object(with(book, map[string]any{
			"timeout": map[string]any{"type": "integer", "minimum": 1, "maximum": maxBookWait, "description": "Seconds to wait (default 60)."},
		})), d.waitWorkbook)
	d.add("insert_sheet_row", "Insert a row into a sheet of a workbook open in Excel, after the row whose cell in a column holds a value, or at the end; then set its cells by their column's header and read them back.",
		object(with(book, map[string]any{"after": key, "cells": cells})), d.insertSheetRow)
	d.add("set_sheet_cells", "Set cells, by their column's header, of the one row of a sheet whose cell in a column holds a value, in a workbook open in Excel; then read them back.",
		object(with(book, map[string]any{"row": key, "cells": cells})), d.setSheetCells)
	d.add("save_workbook", "Save a workbook open in Excel, or save it as a path.",
		object(with(book, map[string]any{"path": map[string]any{"type": "string", "description": "Save as this path; left out, where it is."}})),
		d.saveWorkbook)
}

// bookArgs are what every workbook tool takes: the workbook and its sheet.
type bookArgs struct {
	checkArgs
	Workbook string `json:"workbook"`
	Sheet    string `json:"sheet"`
}

// books is the backend's workbooks, or why there are none.
func (d *Driver) books() (Workbooks, error) {
	b, ok := d.backend.(Workbooks)
	if !ok {
		return nil, errors.New("workbooks are read through Excel's own automation, which only Windows has")
	}
	return b, nil
}

// readBook reads the workbook and sheet a tool's arguments name.
func (d *Driver) readBook(ctx context.Context, a bookArgs) (Workbooks, Book, error) {
	if strings.TrimSpace(a.Workbook) == "" {
		return nil, Book{}, errors.New("workbook required: its name, as lines.xlsx")
	}
	b, err := d.books()
	if err != nil {
		return nil, Book{}, err
	}
	book, err := b.ReadBook(ctx, a.Workbook, a.Sheet)
	if err != nil {
		return nil, Book{}, fmt.Errorf("read workbook %q: %w", a.Workbook, err)
	}
	return b, book, nil
}

// readWorkbook gives a workbook's state and a sheet's headers and rows.
func (d *Driver) readWorkbook(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		bookArgs
		MaxRows int `json:"max_rows"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	_, book, err := d.readBook(ctx, a.bookArgs)
	if err != nil {
		return nil, err
	}
	n := min(max(a.MaxRows, 0), maxSheetRows)
	if n == 0 {
		n = 50
	}
	s := book.Sheet
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s), sheet %s: %s", book.Name, bookState(book), s.Name, count(len(s.Rows), "sheet row"))
	b.WriteString("\n" + strings.Join(s.Headers, " | "))
	for _, row := range s.Rows[:min(n, len(s.Rows))] {
		b.WriteString("\n" + strings.Join(row, " | "))
	}
	if len(s.Rows) > n {
		fmt.Fprintf(&b, "\n(%d more)", len(s.Rows)-n)
	}
	return &result{text: b.String(), structured: map[string]any{"workbook": book.Name, "path": book.Path, "saved": book.Saved,
		"busy": book.Busy, "sheet": s.Name, "headers": s.Headers, "rows": s.Rows[:min(n, len(s.Rows))], "row_count": len(s.Rows)}}, nil
}

// bookState says whether a workbook is loading, and whether it is saved.
func bookState(b Book) string {
	state := "saved"
	if !b.Saved {
		state = "changed since saved"
	}
	if b.Busy {
		state = "loading, " + state
	}
	return state
}

// waitWorkbook waits until a workbook has loaded: two reads a moment apart
// find it not busy, with as many sheet rows. One read is not enough, as a
// workbook just opened may not have started its query yet.
func (d *Driver) waitWorkbook(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		bookArgs
		Timeout int `json:"timeout"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	limit := time.Duration(min(max(a.Timeout, 0), maxBookWait)) * time.Second
	if limit == 0 {
		limit = time.Minute
	}
	deadline := time.Now().Add(limit)
	var last *Book
	for {
		_, book, err := d.readBook(ctx, a.bookArgs)
		switch {
		case err != nil && time.Now().After(deadline):
			return nil, err
		case err == nil && !book.Busy && last != nil && !last.Busy && len(last.Sheet.Rows) == len(book.Sheet.Rows):
			return &result{text: fmt.Sprintf("%s has loaded: sheet %s holds %s", book.Name, book.Sheet.Name, count(len(book.Sheet.Rows), "sheet row")),
				structured: map[string]any{"workbook": book.Name, "sheet": book.Sheet.Name, "row_count": len(book.Sheet.Rows)}}, nil
		case time.Now().After(deadline):
			return nil, fmt.Errorf("%s is still loading after %v", book.Name, limit)
		}
		if err == nil {
			last = &book
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(bookPoll):
		}
	}
}

// insertSheetRow inserts a sheet row after the one a key names, or at the
// end, sets its cells, and reads them back.
func (d *Driver) insertSheetRow(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		bookArgs
		After *keyCell    `json:"after"`
		Cells []cellValue `json:"cells"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	b, book, err := d.readBook(ctx, a.bookArgs)
	if err != nil {
		return nil, err
	}
	s := book.Sheet
	at, where := len(s.Rows), "at the end of "+s.Name
	if a.After != nil {
		i, err := keyedRow(s, *a.After)
		if err != nil {
			return nil, err
		}
		at, where = i+1, fmt.Sprintf("after the row of %s where %s is %q", s.Name, a.After.Column, a.After.Value)
	}
	cells, err := sheetCells(s, a.Cells)
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", nil)
	if err != nil {
		return nil, err
	}
	if err := b.InsertRow(ctx, book.Name, s.Name, at, cells); err != nil {
		return k.failed(routeAutomation, fmt.Errorf("insert a row %s: %w", where, err))
	}
	return d.readBack(ctx, k, b, book, at, cells, "inserted a row "+where)
}

// setSheetCells sets cells of the sheet row a key names, and reads them
// back.
func (d *Driver) setSheetCells(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		bookArgs
		Row   *keyCell    `json:"row"`
		Cells []cellValue `json:"cells"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Row == nil || len(a.Cells) == 0 {
		return nil, errors.New("row and cells required")
	}
	b, book, err := d.readBook(ctx, a.bookArgs)
	if err != nil {
		return nil, err
	}
	s := book.Sheet
	at, err := keyedRow(s, *a.Row)
	if err != nil {
		return nil, err
	}
	cells, err := sheetCells(s, a.Cells)
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", nil)
	if err != nil {
		return nil, err
	}
	where := fmt.Sprintf("the row of %s where %s is %q", s.Name, a.Row.Column, a.Row.Value)
	if err := b.SetCells(ctx, book.Name, s.Name, at, cells); err != nil {
		return k.failed(routeAutomation, fmt.Errorf("set cells of %s: %w", where, err))
	}
	return d.readBack(ctx, k, b, book, at, cells, "set cells of "+where)
}

// readBack reads the sheet again and checks that the sheet row at index at
// holds each cell set: an answer that says what it did, or, when a cell
// reads otherwise, a not held naming it.
func (d *Driver) readBack(ctx context.Context, k checked, b Workbooks, book Book, at int, cells map[int]string, did string) (*result, error) {
	again, err := b.ReadBook(ctx, book.Name, book.Sheet.Name)
	if err != nil {
		return k.failed(routeAutomation, fmt.Errorf("%s, but could not read it back: %w", did, err))
	}
	s := again.Sheet
	if at >= len(s.Rows) {
		return k.notHeld(routeAutomation, fmt.Errorf("%s, but the sheet has %s now", did, count(len(s.Rows), "row")))
	}
	var set, off []string
	for c := range len(s.Headers) {
		v, ok := cells[c]
		if !ok {
			continue
		}
		set = append(set, fmt.Sprintf("%s %q", s.Headers[c], v))
		if read := s.Rows[at][c]; !sameCell(read, v) {
			off = append(off, fmt.Sprintf("%s reads %q", s.Headers[c], read))
		}
	}
	if len(set) > 0 {
		did += ": " + strings.Join(set, ", ")
	}
	if len(off) > 0 {
		return k.notHeld(routeAutomation, fmt.Errorf("%s, but %s", did, strings.Join(off, ", ")))
	}
	return k.wrap(acted(did, routeAutomation)), nil
}

// saveWorkbook saves a workbook where it is, or as a path, and reads back
// that it is saved there.
func (d *Driver) saveWorkbook(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		bookArgs
		Path string `json:"path"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	b, book, err := d.readBook(ctx, a.bookArgs)
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", nil)
	if err != nil {
		return nil, err
	}
	did := "saved " + book.Name
	if a.Path != "" {
		did += " as " + a.Path
	}
	if err := b.SaveBook(ctx, book.Name, a.Path); err != nil {
		return k.failed(routeAutomation, fmt.Errorf("save %s: %w", book.Name, err))
	}
	want := book.Name
	if a.Path != "" {
		want = filepath.Base(strings.ReplaceAll(a.Path, `\`, "/"))
	}
	again, err := b.ReadBook(ctx, want, "")
	switch {
	case err != nil:
		return k.failed(routeAutomation, fmt.Errorf("%s, but could not read it back: %w", did, err))
	case !again.Saved || a.Path != "" && !strings.EqualFold(again.Path, a.Path):
		return k.notHeld(routeAutomation, fmt.Errorf("%s, but it reads %s at %s", did, bookState(again), again.Path))
	}
	r := k.wrap(acted(did, routeAutomation))
	r.structured["path"] = again.Path
	return r, nil
}

// column is the index of the header a step names, case and spaces aside.
func column(s Sheet, header string) (int, error) {
	found := -1
	for i, h := range s.Headers {
		if strings.EqualFold(strings.TrimSpace(h), strings.TrimSpace(header)) {
			if found >= 0 {
				return 0, fmt.Errorf("two columns of %s are headed %q", s.Name, header)
			}
			found = i
		}
	}
	if found < 0 {
		return 0, fmt.Errorf("no column %q in %s: its headers are %s", header, s.Name, strings.Join(s.Headers, ", "))
	}
	return found, nil
}

// keyedRow is the index of the one sheet row whose cell in the key's
// column holds its value.
func keyedRow(s Sheet, k keyCell) (int, error) {
	c, err := column(s, k.Column)
	if err != nil {
		return 0, err
	}
	var found []int
	for i, row := range s.Rows {
		if sameCell(row[c], k.Value) {
			found = append(found, i)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return 0, fmt.Errorf("no sheet row of %s where %s is %q", s.Name, s.Headers[c], k.Value)
	}
	return 0, fmt.Errorf("%d sheet rows of %s where %s is %q: name the row by a column whose value is its alone", len(found), s.Name, s.Headers[c], k.Value)
}

// sheetCells maps cells named by header to their columns' indexes, refusing a
// value Excel would read as a formula.
func sheetCells(s Sheet, cells []cellValue) (map[int]string, error) {
	out := map[int]string{}
	for _, cell := range cells {
		c, err := column(s, cell.Column)
		if err != nil {
			return nil, err
		}
		if _, twice := out[c]; twice {
			return nil, fmt.Errorf("the column %q is named twice", cell.Column)
		}
		if Formula(cell.Value) {
			return nil, fmt.Errorf("a cell takes a value, never a formula: Excel would read %q in %s as one", cell.Value, s.Headers[c])
		}
		out[c] = cell.Value
	}
	return out, nil
}

// Formula reports whether Excel would take a value as a formula: one that
// starts with =, or with +, - or @ and is no number ("-5" is one,
// "+cmd|..." is not). A value given to a cell must never become code in
// the person's workbook; a backend that sets a cell refuses one too.
func Formula(value string) bool {
	v := strings.TrimSpace(value)
	if v == "" || !strings.ContainsRune("=+-@", rune(v[0])) {
		return false
	}
	_, err := strconv.ParseFloat(v, 64)
	return v[0] == '=' || v[0] == '@' || err != nil
}

// sameCell reports whether a cell read holds the value set: the same
// number, as Excel writes 99.50 as 99.5, or the same text, spaces aside.
func sameCell(read, set string) bool {
	r, err1 := strconv.ParseFloat(strings.TrimSpace(read), 64)
	s, err2 := strconv.ParseFloat(strings.TrimSpace(set), 64)
	if err1 == nil && err2 == nil {
		return r == s
	}
	return protocol.SameValue(read, set)
}
