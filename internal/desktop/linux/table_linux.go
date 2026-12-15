// Reading a table through AT-SPI's Table interface: its size, its column
// headers, and the cell at each row and column. GTK's tree view lists its
// cells flat, without rows, so this is how its rows are found at all.

package linux

import (
	"context"
	"slices"

	"github.com/godbus/dbus/v5"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

const (
	// nullPath is the object AT-SPI answers with where there is none, such
	// as a column with no header.
	nullPath = dbus.ObjectPath("/org/a11y/atspi/null")
	// maxHeaderRows is the most rows of column headers read at a table's
	// top.
	maxHeaderRows = 3
)

// headerRoles are AT-SPI's roles of a column's header.
var headerRoles = map[string]bool{"column header": true, "table column header": true}

// Table reads a table through AT-SPI's Table. Rows of column headers at
// its top are left out of its rows, and name its columns where the table
// itself names none: Chromium counts a page table's head row among its
// rows, and GTK does not. Each cell is the window's read's own element
// where the read holds it, else read now.
func (b *Backend) Table(ctx context.Context, t *desktop.Element, start, max int) (desktop.Table, error) {
	tr, ok := t.Ref.(ref)
	if !ok {
		return desktop.Table{}, desktop.ErrNoAction
	}
	var ifaces []string
	if err := b.a.call(ctx, tr, ifAccessible+".GetInterfaces", []any{&ifaces}); err != nil {
		return desktop.Table{}, err
	}
	if !slices.Contains(ifaces, ifTable) {
		return desktop.Table{}, desktop.ErrNoAction
	}
	var props map[string]dbus.Variant
	if err := b.a.call(ctx, tr, ifProps+".GetAll", []any{&props}, ifTable); err != nil {
		return desktop.Table{}, err
	}
	rows, _ := props["NRows"].Value().(int32)
	cols, _ := props["NColumns"].Value().(int32)
	read := map[ref]*desktop.Element{}
	var walk func(*desktop.Element)
	walk = func(e *desktop.Element) {
		if r, ok := e.Ref.(ref); ok {
			read[r] = e
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(t)
	at := func(row, col int32) (ref, error) {
		var c ref
		err := b.a.call(ctx, tr, ifTable+".GetAccessibleAt", []any{&c}, row, col)
		return c, err
	}

	// The rows of column headers at the top.
	var heads []string
	top := int32(0)
	for ; top < min(rows, maxHeaderRows); top++ {
		var names []string
		for c := range cols {
			r, err := at(top, c)
			if err != nil {
				return desktop.Table{}, err
			}
			var role string
			if r.Path == nullPath || b.a.call(ctx, r, ifAccessible+".GetRoleName", []any{&role}) != nil || !headerRoles[role] {
				names = nil
				break
			}
			name, _ := b.a.name(ctx, r)
			names = append(names, name)
		}
		if names == nil {
			break
		}
		heads = names
	}
	headers := make([]string, cols)
	named := false
	for c := range cols {
		var h ref
		if b.a.call(ctx, tr, ifTable+".GetColumnHeader", []any{&h}, c) == nil && h.Path != nullPath {
			headers[c], _ = b.a.name(ctx, h)
		}
		if headers[c] == "" {
			b.a.call(ctx, tr, ifTable+".GetColumnDescription", []any{&headers[c]}, c)
		}
		if headers[c] == "" && int(c) < len(heads) {
			headers[c] = heads[c]
		}
		named = named || headers[c] != ""
	}
	if !named {
		headers = nil
	}

	out := desktop.Table{Rows: int(rows - top), Cols: int(cols), Headers: headers, Cells: [][]*desktop.Element{}}
	for row := top + int32(start); row < rows && row < top+int32(start+max); row++ {
		cells := make([]*desktop.Element, cols)
		for c := range cols {
			r, err := at(row, c)
			if err != nil {
				return desktop.Table{}, err
			}
			if r.Path == nullPath {
				continue
			}
			if e, ok := read[r]; ok {
				cells[c] = e
				continue
			}
			n, _, err := b.a.fetch(ctx, r, false)
			if err != nil {
				return desktop.Table{}, err
			}
			cells[c] = element(n)
		}
		out.Cells = append(out.Cells, cells)
	}
	return out, nil
}
