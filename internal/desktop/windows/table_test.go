// Tests of placing a table's cells by their row and column.

package windows

import (
	"fmt"
	"testing"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestAGridsCellsArePlacedByTheirRowAndColumn checks that cells are placed
// by the row and column their system gives them, in whatever order the
// read holds them; that a head row of column headers gives the headers
// and is left out of the rows; that a page of rows is given; and that a
// row the read does not hold, out of view, is nil.
func TestAGridsCellsArePlacedByTheirRowAndColumn(t *testing.T) {
	cell := func(role, name string) *desktop.Element { return &desktop.Element{Role: role, Name: name} }
	head := []gridCell{{cell("columnheader", "Invoice"), 0, 0}, {cell("columnheader", "Amount"), 0, 1}}
	body := []gridCell{
		{cell("row", "200.00"), 2, 1}, {cell("row", "INV-2"), 2, 0}, // Chromium's cells are data items, read as rows
		{cell("row", "INV-1"), 1, 0}, {cell("row", "100.00"), 1, 1},
		{cell("row", "INV-1 again"), 1, 0}, // a second cell at a place: the first is kept
		{cell("row", "INV-9"), 9, 0},
	}
	show := func(tb desktop.Table) string {
		s := fmt.Sprintf("%d rows, %d columns, headers %q:", tb.Rows, tb.Cols, tb.Headers)
		for _, r := range tb.Cells {
			if r == nil {
				s += " out;"
				continue
			}
			for _, c := range r {
				if c == nil {
					s += " -"
				} else {
					s += " " + c.Name
				}
			}
			s += ";"
		}
		return s
	}
	for _, c := range []struct {
		cells      []gridCell
		rows       int
		start, max int
		want       string
	}{
		{append(head, body...), 11, 0, 50, `10 rows, 2 columns, headers ["Invoice" "Amount"]: INV-1 100.00; INV-2 200.00; out; out; out; out; out; out; INV-9 -; out;`},
		{append(head, body...), 11, 1, 1, `10 rows, 2 columns, headers ["Invoice" "Amount"]: INV-2 200.00;`},
		{body, 10, 0, 3, `10 rows, 2 columns, headers []: out; INV-1 100.00; INV-2 200.00;`},
		{nil, 0, 0, 50, `0 rows, 2 columns, headers []:`},
	} {
		if got := show(gridTable(c.rows, 2, c.cells, c.start, c.max)); got != c.want {
			t.Errorf("start %d, max %d:\ngot  %s\nwant %s", c.start, c.max, got, c.want)
		}
	}
}

// TestAGridWithoutItsSizeTakesItFromItsCells checks that a grid whose row
// or column count its system did not give (read as -1) is sized by the
// cells it holds, rather than failing, and that one with no cells is
// empty.
func TestAGridWithoutItsSizeTakesItFromItsCells(t *testing.T) {
	cell := func(name string) *desktop.Element { return &desktop.Element{Role: "cell", Name: name} }
	cells := []gridCell{{cell("INV-1"), 0, 0}, {cell("100.00"), 0, 1}, {cell("INV-2"), 1, 0}, {cell("200.00"), 1, 1}}
	for _, c := range []struct {
		rows, cols int
		cells      []gridCell
		wantRows   int
		wantCols   int
	}{
		{-1, -1, cells, 2, 2},
		{-1, 2, cells, 2, 2},
		{5, -1, cells, 5, 2},
		{-1, -1, nil, 0, 0},
	} {
		tb := gridTable(c.rows, c.cols, c.cells, 0, 50)
		if tb.Rows != c.wantRows || tb.Cols != c.wantCols {
			t.Errorf("a grid of %d by %d read as %d rows, %d columns; want %d, %d", c.rows, c.cols, tb.Rows, tb.Cols, c.wantRows, c.wantCols)
		}
	}
}

// TestATablesRowsInViewComeFromItsPlace checks which rows of a table show
// in a view, from the table's place alone: a table of 10 rows of 30 pixels
// from y 100, seen through views that hold it whole, part of it, a row
// half, or none of it.
func TestATablesRowsInViewComeFromItsPlace(t *testing.T) {
	table := desktop.Rect{X: 0, Y: 100, W: 400, H: 300}
	for _, c := range []struct {
		view       desktop.Rect
		first, end int
	}{
		{desktop.Rect{X: 0, Y: 0, W: 400, H: 600}, 0, 10},    // the whole table
		{desktop.Rect{X: 0, Y: 160, W: 400, H: 90}, 2, 5},    // rows 2 to 4 exactly
		{desktop.Rect{X: 0, Y: 170, W: 400, H: 65}, 2, 5},    // rows 2 and 4 in part
		{desktop.Rect{X: 0, Y: 370, W: 400, H: 200}, 9, 10},  // the last row, the view running past it
		{desktop.Rect{X: 0, Y: 0, W: 400, H: 100}, 0, 0},     // above it
		{desktop.Rect{X: 500, Y: 100, W: 100, H: 300}, 0, 0}, // beside it
	} {
		if first, end := rowsInView(table, 10, c.view); first != c.first || end != c.end {
			t.Errorf("view %+v: rows %d to %d, want %d to %d", c.view, first, end, c.first, c.end)
		}
	}
	if first, end := rowsInView(table, 0, table); first != 0 || end != 0 {
		t.Errorf("a table of no rows: rows %d to %d", first, end)
	}
}

// TestAHeaderShowsItsValueOrElseItsName checks the text a column header
// gives: its value when it has one, which a page's header may, or else its
// name.
func TestAHeaderShowsItsValueOrElseItsName(t *testing.T) {
	head := []gridCell{
		{&desktop.Element{Role: "columnheader", Name: "Invoice"}, 0, 0},
		{&desktop.Element{Role: "columnheader", Name: "col2", Value: "Amount"}, 0, 1},
	}
	if got := gridTable(1, 2, head, 0, 50).Headers; fmt.Sprint(got) != "[Invoice Amount]" {
		t.Fatalf("headers %q", got)
	}
}
