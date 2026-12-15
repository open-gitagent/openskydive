// A recording's excel actions as excel steps (ADR 0018): what a person did
// in a workbook, its values bound to the row's columns as a set's are.

package recordings

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// excelStep is an excel action as a step's excel block: a key's value and
// a cell's bound to the row's column whose sample cell it is, as a set's
// value is. A value is bound whole or not at all: "ITEM-1001" holds a
// line's "100" by chance.
func (r *Recording) excelStep(x protocol.ExcelAction) *workflows.Excel {
	key := func(k *protocol.SheetCell) *workflows.KeyCell {
		if k == nil {
			return nil
		}
		return &workflows.KeyCell{Column: k.Column, Value: r.bind(k.Value)}
	}
	s := &workflows.Excel{Workbook: x.Workbook, Sheet: x.Sheet, Do: x.Do, After: key(x.After), Row: key(x.Row), Path: x.Path}
	for _, c := range x.Cells {
		s.Cells = append(s.Cells, workflows.Cell{Column: c.Column, Value: r.bind(c.Value)})
	}
	return s
}

// excelWords is an excel step's action in words.
func excelWords(x *workflows.Excel) string {
	columns := func() string {
		var names []string
		for _, c := range x.Cells {
			names = append(names, c.Column)
		}
		switch len(names) {
		case 0:
			return ""
		case 1:
			return ", with " + names[0]
		}
		return ", with " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	sheet := x.Sheet
	if sheet == "" {
		sheet = x.Workbook
	}
	keyed := func(k *workflows.KeyCell) string {
		return fmt.Sprintf("whose %s is %s", k.Column, valueWords([]string{k.Value}))
	}
	switch x.Do {
	case workflows.ExcelWaitLoaded:
		return fmt.Sprintf("Wait until %s has loaded its data.", x.Workbook)
	case workflows.ExcelInsertRow:
		if x.After == nil {
			return fmt.Sprintf("Add a row at the end of %s%s.", sheet, columns())
		}
		return fmt.Sprintf("Insert a row in %s after the one %s%s.", sheet, keyed(x.After), columns())
	case workflows.ExcelSetCells:
		return fmt.Sprintf("Set %s in the row of %s %s.", strings.TrimPrefix(columns(), ", with "), sheet, keyed(x.Row))
	case workflows.ExcelSaveAs:
		return fmt.Sprintf("Save %s as %s.", x.Workbook, strconv.Quote(x.Path))
	}
	return fmt.Sprintf("Save %s.", x.Workbook)
}

// excelTexts are a captured excel action's texts, a copy of it made so
// they can be changed without changing the action captured.
func excelTexts(c *protocol.Captured) []*string {
	if c.Excel == nil {
		return nil
	}
	x := *c.Excel
	c.Excel = &x
	texts := []*string{&x.Path}
	for _, k := range []**protocol.SheetCell{&x.After, &x.Row} {
		if *k != nil {
			cell := **k
			*k = &cell
			texts = append(texts, &cell.Value)
		}
	}
	x.Cells = slices.Clone(x.Cells)
	for i := range x.Cells {
		texts = append(texts, &x.Cells[i].Value)
	}
	return texts
}

// savesBook reports whether a step saves a workbook: a recording plays it
// once, after each row's steps, not once for every row.
func savesBook(s *Step) bool {
	return s.Excel != nil && (s.Excel.Do == workflows.ExcelSave || s.Excel.Do == workflows.ExcelSaveAs) && !s.ReadsRow()
}
