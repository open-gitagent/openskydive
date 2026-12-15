// The excel step: what a person does in a workbook, said through Excel's
// own terms (ADR 0018), and the rules it keeps.

package workflows

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What an excel step does.
const (
	// ExcelWaitLoaded waits until the workbook has loaded its data: no
	// query refreshing, nothing calculating.
	ExcelWaitLoaded = "wait_loaded"
	// ExcelInsertRow inserts a sheet row after the one After names, or at
	// the end, and fills its cells.
	ExcelInsertRow = "insert_row"
	// ExcelSetCells sets cells of the sheet row Row names.
	ExcelSetCells = "set_cells"
	// ExcelSave saves the workbook where it is.
	ExcelSave = "save"
	// ExcelSaveAs saves the workbook as Path.
	ExcelSaveAs = "save_as"
)

// excelDos are the things an excel step may do, in the order a problem
// names them.
var excelDos = []string{ExcelWaitLoaded, ExcelInsertRow, ExcelSetCells, ExcelSave, ExcelSaveAs}

// Excel is a step in a workbook open in Excel, played through Excel's own
// automation rather than its screen. A sheet row is named by the value a
// key column holds in it, and a cell by its column's header, never by an
// address, which moves as soon as a row goes in.
type Excel struct {
	// Workbook is the workbook's name, as "lines.xlsx", its extension
	// may be left out.
	Workbook string `yaml:"workbook,omitempty"`
	// Sheet is the sheet's name; "" for the one in front.
	Sheet string `yaml:"sheet,omitempty"`
	// Do is what the step does, one of the Excel words above.
	Do string `yaml:"do,omitempty"`
	// After is the sheet row an inserted row goes after; nil for the end.
	After *KeyCell `yaml:"after,omitempty"`
	// Row is the sheet row whose cells a set_cells sets.
	Row *KeyCell `yaml:"row,omitempty"`
	// Cells are the cells set, of the row inserted or of Row.
	Cells []Cell `yaml:"cells,omitempty"`
	// Path is where save_as saves the workbook, as C:\work\copy.xlsx.
	Path string `yaml:"path,omitempty"`
}

// KeyCell names a sheet row: the one whose cell in Column, by its header,
// holds Value.
type KeyCell struct {
	Column string `yaml:"column,omitempty"`
	Value  string `yaml:"value,omitempty"`
}

// Cell is one cell of a sheet row, by its column's header, and the value
// it is given.
type Cell struct {
	Column string `yaml:"column,omitempty"`
	Value  string `yaml:"value,omitempty"`
}

// excelTexts adds an excel block's texts to a step's, by add.
func excelTexts(x *Excel, add func(at, text string)) {
	add(".excel.workbook", x.Workbook)
	add(".excel.sheet", x.Sheet)
	for _, k := range []struct {
		at  string
		key *KeyCell
	}{{".excel.after", x.After}, {".excel.row", x.Row}} {
		if k.key != nil {
			add(k.at+".column", k.key.Column)
			add(k.at+".value", k.key.Value)
		}
	}
	for i, c := range x.Cells {
		add(fmt.Sprintf(".excel.cells[%d].column", i), c.Column)
		add(fmt.Sprintf(".excel.cells[%d].value", i), c.Value)
	}
	add(".excel.path", x.Path)
}

// excel checks an excel block at path: a workbook, a do it knows, and the
// fields that do needs and no others.
func (v *validation) excel(path, id string, x *Excel) {
	bad := func(at, format string, args ...any) { v.bad(path+at, id, format, args...) }
	if blank(x.Workbook) {
		bad(".excel.workbook", "name the workbook, as lines.xlsx")
	}
	if !slices.Contains(excelDos, x.Do) {
		bad(".excel.do", "do %q: use %s or %s", x.Do, strings.Join(excelDos[:len(excelDos)-1], ", "), excelDos[len(excelDos)-1])
		return
	}
	var extra []string
	for _, f := range []struct {
		name  string
		given bool
		takes []string
	}{
		{"after", x.After != nil, []string{ExcelInsertRow}},
		{"row", x.Row != nil, []string{ExcelSetCells}},
		{"cells", len(x.Cells) > 0, []string{ExcelInsertRow, ExcelSetCells}},
		{"path", x.Path != "", []string{ExcelSaveAs}},
	} {
		if f.given && !slices.Contains(f.takes, x.Do) {
			extra = append(extra, f.name)
		}
	}
	if len(extra) > 0 {
		bad(".excel", "%s takes no %s", x.Do, strings.Join(extra, " or "))
	}
	v.keyCell(path+".excel.after", id, x.After)
	if x.Do == ExcelSetCells {
		if x.Row == nil {
			bad(".excel.row", "name the sheet row by a column and the value it holds there")
		}
		v.keyCell(path+".excel.row", id, x.Row)
		if len(x.Cells) == 0 {
			bad(".excel.cells", "no cells: name each by its column's header, with its value")
		}
	}
	for i, c := range x.Cells {
		at := fmt.Sprintf(".excel.cells[%d]", i)
		switch {
		case blank(c.Column):
			bad(at, "name the cell's column by its header")
		case slices.IndexFunc(x.Cells, func(o Cell) bool { return strings.EqualFold(strings.TrimSpace(o.Column), strings.TrimSpace(c.Column)) }) < i:
			bad(at, "the column %q is named twice", c.Column)
		}
		if formula(c.Value) {
			bad(at+".value", "a cell takes a value, never a formula: Excel would read %q as one", c.Value)
		}
	}
	if x.Do == ExcelSaveAs && blank(x.Path) {
		bad(".excel.path", "save_as needs the path to save to")
	}
}

// keyCell checks a sheet row's key at path, when it is given: a column
// and a value.
func (v *validation) keyCell(at, id string, k *KeyCell) {
	if k != nil && (blank(k.Column) || blank(k.Value)) {
		v.bad(at, id, "name the sheet row by a column and the value it holds there")
	}
}

// formula reports whether Excel would take a value as a formula: one that
// starts with =, or with +, - or @ and is no number ("-5" is one,
// "+cmd|..." is not). A value must never become code in the person's
// workbook. The driver keeps the same rule for a row's values as they are
// played.
func formula(value string) bool {
	v := strings.TrimSpace(value)
	if v == "" || !strings.ContainsRune("=+-@", rune(v[0])) {
		return false
	}
	_, err := strconv.ParseFloat(v, 64)
	return v[0] == '=' || v[0] == '@' || err != nil
}
