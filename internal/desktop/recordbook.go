// Recording in a workbook (ADR 0018): what a person does in a spreadsheet
// app is read from the workbook's own state at each point they commit
// something, never from the screen, and captured as excel actions.

package desktop

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// bookSettle is how long after a person commits something the workbook is
// read: long enough for the app to take the key or the press, which the
// recording sees before the app does.
const bookSettle = 50 * time.Millisecond

// The words of an excel action, as a workflow's excel step has them.
const (
	doWaitLoaded = "wait_loaded"
	doInsertRow  = "insert_row"
	doSetCells   = "set_cells"
	doSave       = "save"
	doSaveAs     = "save_as"
)

// bookWatch is what a recording knows of the workbooks a person works in:
// each one's last read, by the window that shows it, and the action still
// taking cells, as the row just inserted while the person types into it.
type bookWatch struct {
	mu sync.Mutex
	// last is each workbook window's last read.
	last map[int64]Book
	// window is the workbook window last worked in: keys in the app's
	// dialog, as its Save As, go to its workbook.
	window Window
	// open is the action still taking cells, nil when none is; openRow is
	// its sheet row's index in the last read.
	open    *protocol.Captured
	openRow int
	// waited names the workbooks whose wait until loaded is captured.
	waited map[string]bool
	// active says the person worked in the app since its actions were
	// last let go of.
	active bool
}

// watchBooks reads, as a recording starts, each workbook the spreadsheet
// app shows, so what the person does first is told from what was there.
func (d *Driver) watchBooks(ctx context.Context, rec *recording) {
	b, ok := d.backend.(Workbooks)
	if !ok {
		return
	}
	bw := &bookWatch{last: map[int64]Book{}, waited: map[string]bool{}}
	rec.book = bw
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return
	}
	for _, w := range ws {
		if !b.Spreadsheet(w) {
			continue
		}
		if book, err := b.BookIn(ctx, w); err == nil {
			bw.last[w.ID] = book
			if w.Focused || bw.window.ID == 0 {
				bw.window = w
			}
		}
	}
}

// inBook takes an input in the spreadsheet app's window, and reports
// whether it was one: at a point where the person commits something (a
// press, or a key that is not typing), the workbook is read and what
// changed is captured; typing is no step, nor is anything on the screen.
// An input in another app's window first lets go of the app's actions,
// so they come before what is done there.
func (d *Driver) inBook(ctx context.Context, rec *recording, in Input) bool {
	b, ok := d.backend.(Workbooks)
	bw := rec.book
	if !ok || bw == nil || in.Rest {
		return false
	}
	w, found := d.inputWindow(ctx, in)
	if !found || !b.Spreadsheet(w) {
		bw.mu.Lock()
		defer bw.mu.Unlock()
		if bw.active {
			d.rereadBook(ctx, b, rec, bw, Window{})
			d.letGo(rec, bw)
			bw.active = false
		}
		return false
	}
	bw.mu.Lock()
	defer bw.mu.Unlock()
	bw.active = true
	if in.Button == "" && typingMods(in.Mods) && typing(in.Key) {
		return true // typing into a cell: read once it is committed
	}
	time.Sleep(bookSettle)
	d.rereadBook(ctx, b, rec, bw, w)
	return true
}

// inputWindow is the window an input went to: for a press, the front
// window at its point; for a key, the one with the focus.
func (d *Driver) inputWindow(ctx context.Context, in Input) (Window, bool) {
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return Window{}, false
	}
	i := slices.IndexFunc(ws, func(w Window) bool {
		if in.Button != "" {
			return !w.Minimized && w.Bounds.contains(in.X, in.Y)
		}
		return w.Focused
	})
	if i < 0 {
		return Window{}, false
	}
	return ws[i], true
}

// stopBooks reads the workbook last worked in once more as the recording
// stops, and lets go of the action still taking cells.
func (d *Driver) stopBooks(ctx context.Context, rec *recording) {
	b, ok := d.backend.(Workbooks)
	bw := rec.book
	if !ok || bw == nil {
		return
	}
	bw.mu.Lock()
	defer bw.mu.Unlock()
	d.rereadBook(ctx, b, rec, bw, Window{})
	d.letGo(rec, bw)
}

// rereadBook reads the workbook window in shows, or, when it shows none
// (the app's Save As dialog) or is not given, the workbook last worked in,
// and captures what changed since its last read. A read the app refuses,
// as while a cell is edited, changes nothing: the next read finds what
// changed since. mu is held.
func (d *Driver) rereadBook(ctx context.Context, b Workbooks, rec *recording, bw *bookWatch, in Window) {
	next, err := b.BookIn(ctx, in)
	switch {
	case in.ID != 0 && err == nil:
		bw.window = in
	case bw.window.ID == 0:
		return
	case bw.window.ID != in.ID:
		next, err = b.BookIn(ctx, bw.window)
	}
	w := bw.window
	if err != nil {
		fmt.Fprintf(os.Stderr, "desktop-driver: recording: the workbook could not be read now: %v\n", err)
		return
	}
	prev, seen := bw.last[w.ID]
	bw.last[w.ID] = next
	if !seen {
		return
	}
	at := protocol.Target{Window: w.Title, App: w.App}
	for _, ch := range bookChanges(prev, next) {
		switch ch.Do {
		case doSetCells:
			if o := bw.open; o != nil && bw.openRow == ch.row && o.Excel.Sheet == ch.Sheet && o.Excel.Workbook == ch.Workbook {
				o.Excel.Cells = mergeCells(o.Excel.Cells, ch.Cells)
				continue
			}
			d.letGo(rec, bw)
			if ch.Row == nil {
				fmt.Fprintf(os.Stderr, "desktop-driver: recording: cells set in a row of %s no column names alone are not captured\n", ch.Sheet)
				continue
			}
			bw.open, bw.openRow = &protocol.Captured{Kind: protocol.CapturedExcel, Target: at, Excel: &ch.ExcelAction}, ch.row
		case doInsertRow:
			d.letGo(rec, bw)
			bw.open, bw.openRow = &protocol.Captured{Kind: protocol.CapturedExcel, Target: at, Excel: &ch.ExcelAction}, ch.row
		default:
			d.letGo(rec, bw)
			d.addBook(rec, bw, protocol.Captured{Kind: protocol.CapturedExcel, Target: at, Excel: &ch.ExcelAction})
		}
	}
}

// letGo captures the action still taking cells, if any. mu is held.
func (d *Driver) letGo(rec *recording, bw *bookWatch) {
	if bw.open != nil {
		d.addBook(rec, bw, *bw.open)
		bw.open = nil
	}
}

// addBook captures an excel action, after a wait until its workbook has
// loaded when it is the first in that workbook: a sheet row is found by
// its key, which needs the rows loaded. mu is held.
func (d *Driver) addBook(rec *recording, bw *bookWatch, c protocol.Captured) {
	if x := c.Excel; !bw.waited[x.Workbook] {
		bw.waited[x.Workbook] = true
		wait := c
		wait.Excel = &protocol.ExcelAction{Workbook: x.Workbook, Sheet: x.Sheet, Do: doWaitLoaded}
		rec.add(wait)
	}
	rec.add(c)
}

// bookChange is one change between two reads of a workbook, as the excel
// action it is; row is the index of its sheet row in the later read.
type bookChange struct {
	protocol.ExcelAction
	row int
}

// bookChanges is what a person did between two reads of a workbook: a
// sheet row inserted, with the cells it was given; cells of a sheet row
// set; a save, or a save as another path. Rows are compared only between
// reads of one sheet with the same headers, neither of them loading, so a
// query that fills the sheet is no change. A change of another shape, as
// a row deleted or rows sorted, is not captured, and nor is a formula.
func bookChanges(prev, next Book) []bookChange {
	var out []bookChange
	p, n := prev.Sheet, next.Sheet
	if !prev.Busy && !next.Busy && p.Name == n.Name && slices.Equal(p.Headers, n.Headers) {
		action := func(do string) protocol.ExcelAction {
			return protocol.ExcelAction{Workbook: prev.Name, Sheet: p.Name, Do: do}
		}
		switch {
		case len(n.Rows) == len(p.Rows)+1:
			at := insertedAt(p.Rows, n.Rows)
			switch {
			case at < 0 || at == 0 && len(p.Rows) > 0:
				fmt.Fprintf(os.Stderr, "desktop-driver: recording: rows of %s changed in a way no action names\n", p.Name)
			default:
				ch := bookChange{ExcelAction: action(doInsertRow), row: at}
				if at < len(p.Rows) {
					ch.After = keyOf(p, at-1)
				}
				ch.Cells = changedCells(n.Headers, make([]string, len(n.Headers)), n.Rows[at])
				if at < len(p.Rows) && ch.After == nil {
					fmt.Fprintf(os.Stderr, "desktop-driver: recording: a row inserted after a row of %s no column names alone is not captured\n", p.Name)
					break
				}
				out = append(out, ch)
			}
		case len(n.Rows) == len(p.Rows):
			for r := range n.Rows {
				if cells := changedCells(n.Headers, p.Rows[r], n.Rows[r]); len(cells) > 0 {
					ch := bookChange{ExcelAction: action(doSetCells), row: r}
					ch.Row, ch.Cells = keyOf(p, r), cells
					out = append(out, ch)
				}
			}
		default:
			fmt.Fprintf(os.Stderr, "desktop-driver: recording: %s went from %d rows to %d, which no action names\n", p.Name, len(p.Rows), len(n.Rows))
		}
	}
	switch {
	case next.Path != "" && !strings.EqualFold(next.Path, prev.Path):
		out = append(out, bookChange{ExcelAction: protocol.ExcelAction{Workbook: prev.Name, Do: doSaveAs, Path: next.Path}})
	case next.Saved && !prev.Saved:
		out = append(out, bookChange{ExcelAction: protocol.ExcelAction{Workbook: prev.Name, Do: doSave}})
	}
	return out
}

// insertedAt is the index of the row inserted in next, which is prev with
// one row more; -1 when the rows around it changed too.
func insertedAt(prev, next [][]string) int {
	for at := range next {
		if slices.EqualFunc(prev[:at], next[:at], slices.Equal) && slices.EqualFunc(prev[at:], next[at+1:], slices.Equal) {
			return at
		}
	}
	return -1
}

// changedCells are the cells of a row that differ between two reads, by
// header, left to right, a formula left out: Excel computes it.
func changedCells(headers, before, after []string) []protocol.SheetCell {
	var out []protocol.SheetCell
	for c, v := range after {
		if v != before[c] && !strings.HasPrefix(v, "=") {
			out = append(out, protocol.SheetCell{Column: headers[c], Value: v})
		}
	}
	return out
}

// mergeCells is cells with more set after them: a column set again keeps
// its last value.
func mergeCells(cells, more []protocol.SheetCell) []protocol.SheetCell {
	for _, m := range more {
		if i := slices.IndexFunc(cells, func(c protocol.SheetCell) bool { return c.Column == m.Column }); i >= 0 {
			cells[i].Value = m.Value
		} else {
			cells = append(cells, m)
		}
	}
	return cells
}

// keyOf names a sheet row by its key: the first column, left to right,
// where the row holds a value no other row holds there, a formula aside;
// nil when no column does.
func keyOf(s Sheet, row int) *protocol.SheetCell {
	for c, v := range s.Rows[row] {
		if strings.TrimSpace(v) == "" || strings.HasPrefix(v, "=") {
			continue
		}
		alone := true
		for i, r := range s.Rows {
			if i != row && sameCell(r[c], v) {
				alone = false
				break
			}
		}
		if alone {
			return &protocol.SheetCell{Column: s.Headers[c], Value: v}
		}
	}
	return nil
}
