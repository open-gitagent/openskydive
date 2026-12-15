// The read_table tool: a table, grid, list or tree as its column headers and
// its rows of cells, each cell with a token.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	defaultTableRows = 50
	maxTableRows     = 200
)

var (
	// tableRoles are what read_table reads.
	tableRoles = map[string]bool{"table": true, "grid": true, "treegrid": true, "list": true, "listbox": true, "tree": true}
	// rowRoles are a table's rows, and a list's or a tree's items.
	rowRoles = map[string]bool{"row": true, "listitem": true, "treeitem": true, "option": true}
	// cellRoles are a row's cells.
	cellRoles = map[string]bool{"cell": true, "gridcell": true, "columnheader": true, "rowheader": true}
	// fieldRoles are the roles a person types into.
	fieldRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "spinbutton": true}
)

// tableRow is one row as the read shows it: its cells by column, and how
// deep it sits within other rows, as a tree's item within an item. A row
// from the system's table interface that it could not give has given
// false and no cells.
type tableRow struct {
	row   *Element
	cells []*Element
	depth int
	given bool
}

// readTable reads the table, grid, list or tree an element sits in, in a
// fresh read of its window, and gives its rows from start_row (from 1), at
// most max_rows, each cell with a token of a new snapshot.
func (d *Driver) readTable(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		Token string `json:"element_token"`
		Start *int   `json:"start_row"`
		Max   *int   `json:"max_rows"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	start, most := 1, defaultTableRows
	switch {
	case a.Token == "":
		return nil, errors.New("element_token required: a cell, a row or the table, from read_window")
	case a.Start != nil && *a.Start < 1:
		return nil, errors.New("start_row counts from 1")
	case a.Max != nil && (*a.Max < 1 || *a.Max > maxTableRows):
		return nil, fmt.Errorf("max_rows is 1 to %d", maxTableRows)
	}
	if a.Start != nil {
		start = *a.Start
	}
	if a.Max != nil {
		most = *a.Max
	}
	sn, n, err := d.snaps.find(a.Token)
	if err != nil {
		return nil, err
	}
	_, root, err := d.reread(ctx, a.Token, sn, n)
	if err != nil {
		return nil, err
	}
	t := tableAround(root, sn.pathOf(n))
	if t == nil {
		d.release(root, nil, nil)
		return nil, fmt.Errorf("%s is not within a table, grid, list or tree: give a cell's or a row's token", describe(a.Token, n))
	}
	headers, rows := tableRows(t)
	total := len(rows)
	page := rows[min(start-1, total):min(start-1+most, total)]
	// The system's own table interface, where it has one, gives rows the
	// read leaves out because they are scrolled away.
	var extra []*Element // cells it read that the window's read did not hold
	if tr, ok := d.backend.(TableReader); ok {
		tb, err := tr.Table(ctx, t, start-1, most)
		switch {
		case errors.Is(err, ErrNoAction):
		case err != nil:
			d.release(root, nil, nil)
			return nil, fmt.Errorf("read the table: %w", err)
		default:
			if tb.Headers != nil {
				headers = tb.Headers
			}
			if tb.Cells != nil {
				total, page = tb.Rows, nil
				inRead := pathsIn(root)
				for _, cells := range tb.Cells {
					page = append(page, tableRow{cells: cells, given: cells != nil})
					for _, c := range cells {
						if _, in := inRead[c]; c != nil && !in && !slices.Contains(extra, c) {
							extra = append(extra, c)
						}
					}
				}
			}
		}
	}
	if start > 1 && start > total {
		d.release(root, nil, nil)
		d.release(&Element{Children: extra}, nil, nil)
		return nil, fmt.Errorf("start_row %d is past the table's %s", start, count(total, "row"))
	}
	cols := len(headers)
	for _, r := range page {
		cols = max(cols, len(r.cells))
	}

	head := fmt.Sprintf("%s in window %d %s pid %d", elementText(t), sn.window.ID, clip(sn.window.Title, lineWidth), sn.window.PID)
	colLine := ""
	if slices.ContainsFunc(headers, func(h string) bool { return h != "" }) {
		quoted := make([]string, len(headers))
		for i, h := range headers {
			quoted[i] = clip(h, 40)
		}
		colLine = "columns: " + strings.Join(quoted, " | ")
	}
	v, given := tablePage(page, start, pathsIn(root), len(head)+len(colLine))
	tsn, dropped := d.snaps.add(sn.window, v.elems, v.paths)
	d.release(root, v.elems, dropped)
	d.release(&Element{Children: extra}, v.elems, nil)

	more := max(0, total-(start-1)-given)
	switch {
	case total == 0:
		head += fmt.Sprintf(", snapshot %s: no rows", tsn.id)
	default:
		head += fmt.Sprintf(", snapshot %s: rows %d-%d of %d, %s", tsn.id, start, start+given-1, total, count(cols, "column"))
	}
	if more > 0 {
		head += fmt.Sprintf(" (%d more: start_row %d)", more, start+given)
	}
	lines := []string{head}
	if colLine != "" {
		lines = append(lines, colLine)
	}
	lines = append(lines, v.lines...)
	if headers == nil {
		headers = []string{}
	}
	return &result{text: strings.Join(lines, "\n"), structured: map[string]any{
		"snapshot": tsn.id, "window_id": sn.window.ID, "pid": sn.window.PID, "table": elementText(t),
		"rows": total, "columns": cols, "start_row": start, "given": given, "more": more, "headers": headers,
	}}, nil
}

// tableAround is the nearest table, grid, list or tree on the path from the
// root to an element, the element itself included and the window left out.
func tableAround(root *Element, path []int) *Element {
	var found *Element
	n := root
	for _, i := range path {
		if i >= len(n.Children) {
			break
		}
		n = n.Children[i]
		if tableRoles[n.Role] {
			found = n
		}
	}
	return found
}

// tableRows reads a table as its rows show it: the texts of its row of
// column headers, and its rows of data. A table's or grid's row with no
// cells, as AppKit gives them, takes its items as cells, one a column; any
// other row with no cells, like a list's item, is its own one cell. Cells
// listed outside any row make rows of as many cells as there are headers.
// A table within a table keeps its rows, and a table's columns add none.
func tableRows(t *Element) ([]string, []tableRow) {
	var headers []string
	var rows []tableRow
	var loose []*Element
	// inRow is true within a row, whose cells are its own.
	var visit func(n *Element, depth int, inRow bool)
	visit = func(n *Element, depth int, inRow bool) {
		for _, c := range n.Children {
			switch {
			// A table within is read on its own, and a column's cells are
			// its rows' too.
			case tableRoles[c.Role] || c.Role == "column":
			case rowRoles[c.Role]:
				cells, nested := cellsOf(c), true
				// AppKit gives a table's rows fields and texts, not cells:
				// each is a cell of its own column.
				if len(cells) == 0 && (t.Role == "table" || t.Role == "grid") {
					if items := itemsIn(c); len(items) > 0 {
						cells, nested = items, false
					}
				}
				if heads := headerTexts(cells); heads != nil {
					headers = heads
					continue
				}
				if len(cells) == 0 {
					cells = []*Element{c}
				}
				rows = append(rows, tableRow{row: c, cells: cells, depth: depth, given: true})
				if nested {
					visit(c, depth+1, true) // a tree's items within an item
				}
			case cellRoles[c.Role] && inRow:
			case cellRoles[c.Role]:
				loose = append(loose, c)
			default:
				visit(c, depth, inRow)
			}
		}
	}
	visit(t, 0, false)
	for cells := range slices.Chunk(loose, max(1, len(headers))) {
		rows = append(rows, tableRow{cells: cells, given: true})
	}
	return headers, rows
}

// cellsOf are a row's cells, in order, leaving out those of rows and tables
// within it.
func cellsOf(row *Element) []*Element {
	var out []*Element
	var visit func(*Element)
	visit = func(n *Element) {
		for _, c := range n.Children {
			switch {
			case cellRoles[c.Role]:
				out = append(out, c)
			case rowRoles[c.Role] || tableRoles[c.Role]:
			default:
				visit(c)
			}
		}
	}
	visit(row)
	return out
}

// itemsIn are the nearest elements within a row that are no group with
// something in it: an AppKit row's fields and texts.
func itemsIn(row *Element) []*Element {
	var out []*Element
	var visit func(*Element)
	visit = func(n *Element) {
		for _, c := range n.Children {
			if c.Role == "group" && len(c.Children) > 0 {
				visit(c)
			} else {
				out = append(out, c)
			}
		}
	}
	visit(row)
	return out
}

// headerTexts are the texts of a row of column headers, or nil when the row
// holds anything else.
func headerTexts(cells []*Element) []string {
	if len(cells) == 0 {
		return nil
	}
	out := make([]string, len(cells))
	for i, c := range cells {
		if c.Role != "columnheader" {
			return nil
		}
		out[i] = cellText(c)
	}
	return out
}

// visibleText is the text an element shows a person: a field's value, else its
// name.
func visibleText(n *Element) string {
	if n.Value != "" || fieldRoles[n.Role] || slices.Contains(n.States, "editable") {
		return n.Value
	}
	return n.Name
}

// cellText is what a cell shows: its own text, else the texts within it in
// order, each once.
func cellText(n *Element) string {
	if s := strings.TrimSpace(visibleText(n)); s != "" {
		return s
	}
	var parts []string
	var visit func(at *Element, above string)
	visit = func(at *Element, above string) {
		for _, c := range at.Children {
			if rowRoles[n.Role] && (rowRoles[c.Role] || tableRoles[c.Role]) {
				continue // a row within an item is a row of its own
			}
			s := strings.TrimSpace(visibleText(c))
			if s != "" && s != above {
				parts = append(parts, s)
			}
			visit(c, s)
		}
	}
	visit(n, "")
	return strings.Join(parts, " ")
}

// controlsIn are the controls within a cell a person acts on, like a link,
// a button, a checkbox or a field.
func controlsIn(cell *Element) []*Element {
	var out []*Element
	var visit func(*Element)
	visit = func(n *Element) {
		for _, c := range n.Children {
			if c.Settable || (interactive[c.Role] && !cellRoles[c.Role]) {
				out = append(out, c)
			}
			visit(c)
		}
	}
	visit(cell)
	return out
}

// faces are what a cell is listed as, each with a token: the controls
// within it alone, when the cell shows nothing more than they do (a link,
// an Approve and a Reject button); else the cell, then its controls.
func faces(cell *Element) []*Element {
	cs := controlsIn(cell)
	if len(cs) == 0 {
		return []*Element{cell}
	}
	texts := make([]string, 0, len(cs))
	for _, c := range cs {
		if s := cellText(c); s != "" {
			texts = append(texts, s)
		}
	}
	if text := cellText(cell); text == "" || text == strings.Join(texts, " ") {
		return cs
	}
	return append([]*Element{cell}, cs...)
}

// pathsIn maps every element of a read to its place in the tree.
func pathsIn(root *Element) map[*Element][]int {
	out := map[*Element][]int{}
	var visit func(n *Element, path []int)
	visit = func(n *Element, path []int) {
		for i, c := range n.Children {
			here := append(slices.Clone(path), i)
			out[c] = here
			visit(c, here)
		}
	}
	visit(root, nil)
	return out
}

// tablePage lists rows from first (counted from 1), each cell's faces with
// a token, while the lines fit in maxValueBytes after used. It returns the
// lines as a read's view, and how many rows they give.
func tablePage(rows []tableRow, first int, paths map[*Element][]int, used int) (view, int) {
	v := view{}
	num := map[*Element]int{}
	token := func(n *Element) int {
		if i, ok := num[n]; ok {
			return i
		}
		v.elems, v.paths = append(v.elems, n), append(v.paths, paths[n])
		num[n] = len(v.elems)
		return num[n]
	}
	given := 0
	for i, r := range rows {
		mark := len(v.elems) // so a row left out takes its tokens with it
		var b strings.Builder
		switch {
		case !r.given:
			fmt.Fprintf(&b, "%d: not in the window's read (scrolled out of view): scroll the table there, then read it again", first+i)
		default:
			b.WriteString(strings.Repeat("  ", r.depth) + fmt.Sprint(first+i))
			if r.row != nil && len(r.row.States) > 0 && !(len(r.cells) == 1 && r.cells[0] == r.row) {
				b.WriteString(" (" + strings.Join(r.row.States, ", ") + ")")
			}
			b.WriteString(":")
			for k, c := range r.cells {
				if k > 0 {
					b.WriteString(" |")
				}
				if c == nil { // a column this row has nothing in
					b.WriteString(" -")
					continue
				}
				for _, f := range faces(c) {
					b.WriteString(" " + faceLine(f, token(f), f == c))
				}
			}
		}
		line := b.String()
		if used+len(line)+1 > maxValueBytes && given > 0 {
			v.elems, v.paths = v.elems[:mark], v.paths[:mark]
			break
		}
		used += len(line) + 1
		v.lines = append(v.lines, line)
		given = i + 1
	}
	return v, given
}

// faceLine writes one of a cell's faces: a cell as its text and states, or
// a control within it as a read's line shows it.
func faceLine(n *Element, num int, cell bool) string {
	if !cell || n.Settable || (interactive[n.Role] && !cellRoles[n.Role] && !rowRoles[n.Role]) {
		return elementLine(n, num, 0, lineWidth)
	}
	s := fmt.Sprintf("[%d] %s", num, clip(cellText(n), lineWidth))
	if len(n.States) > 0 {
		s += " (" + strings.Join(n.States, ", ") + ")"
	}
	return s
}
