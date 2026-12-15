// Placing a table's cells by the row and column the system gives each one,
// and finding a table's rows in view. UI Automation's Grid and the Java
// Access Bridge's tables both give a cell's place, so this part is shared,
// and tested on any computer.

package windows

import "github.com/open-gitagent/openskydive/internal/desktop"

// maxHeaderRows is the most rows of column headers read at a table's top.
const maxHeaderRows = 3

// gridCell is a cell with the row and column its system gives it, from 0.
type gridCell struct {
	n        *desktop.Element
	row, col int
}

// gridTable places the cells of a table of rows by cols for the core.
//
// The first cell at a place is kept, so a cell over two columns is at its
// first. Rows of column headers at the top give the headers and are left
// out of the rows: Chromium counts a page's head row among its rows. Then
// come up to most rows from start, each by column. A row none of whose
// cells the read holds is nil: a long grid makes only the rows in view. A
// size the system did not give, read as -1, is taken from the cells.
func gridTable(rows, cols int, cells []gridCell, start, most int) desktop.Table {
	at := map[[2]int]*desktop.Element{}
	lastRow, lastCol := -1, -1
	for _, c := range cells {
		k := [2]int{c.row, c.col}
		if _, ok := at[k]; !ok && c.row >= 0 && c.col >= 0 {
			at[k] = c.n
			lastRow, lastCol = max(lastRow, c.row), max(lastCol, c.col)
		}
	}
	if rows < 0 {
		rows = lastRow + 1
	}
	if cols < 0 {
		cols = lastCol + 1
	}
	var headers []string
	top := 0
	for ; top < min(rows, maxHeaderRows); top++ {
		var names []string
		for c := range cols {
			n := at[[2]int{top, c}]
			if n == nil || n.Role != "columnheader" {
				names = nil
				break
			}
			names = append(names, headerText(n))
		}
		if names == nil {
			break
		}
		headers = names
	}
	out := desktop.Table{Rows: rows - top, Cols: cols, Headers: headers, Cells: [][]*desktop.Element{}}
	for r := top + start; r < rows && r < top+start+most; r++ {
		row, held := make([]*desktop.Element, cols), false
		for c := range cols {
			row[c] = at[[2]int{r, c}]
			held = held || row[c] != nil
		}
		if !held {
			row = nil
		}
		out.Cells = append(out.Cells, row)
	}
	return out
}

// rowsInView are the rows of a table that show in a view, from first up to
// but not including end, worked out from the table's own place: its rows
// share its height evenly, as a Swing table's rows do unless its app gives
// one a height of its own. A table wholly out of the view has none.
func rowsInView(table desktop.Rect, rows int, view desktop.Rect) (first, end int) {
	seen := intersect(table, view)
	if rows <= 0 || empty(seen) {
		return 0, 0
	}
	first = (seen.Y - table.Y) * rows / table.H
	end = ((seen.Y+seen.H-table.Y)*rows + table.H - 1) / table.H // rounded up, for a row half in view
	return first, min(end, rows)
}

// headerText is what a column header shows: its value, or else its name.
func headerText(n *desktop.Element) string {
	if n.Value != "" {
		return n.Value
	}
	return n.Name
}
