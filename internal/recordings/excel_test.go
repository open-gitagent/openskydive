// Tests for a recording's excel actions: each one an excel step, its
// values bound to the row's columns as a set's are.

package recordings

import (
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// excelDid is an excel action captured in the workbook lines.xlsx.
func excelDid(x protocol.ExcelAction) protocol.Captured {
	x.Workbook = "lines.xlsx"
	return protocol.Captured{Kind: protocol.CapturedExcel, Target: protocol.Target{Window: "lines - Excel", App: "EXCEL"}, Excel: &x}
}

// TestExcelActionsBecomeExcelSteps records a workbook task: wait until
// the workbook has loaded, insert a sheet row after the row's key and one
// at the end, and save the workbook as a copy. Each action is one excel
// step, a value equal to the sample's cell bound to its column, and the
// save comes once, after each row's steps. The draft finds no problem with
// them, as an excel step names a workbook, not an element on the screen.
func TestExcelActionsBecomeExcelSteps(t *testing.T) {
	r := New([]string{"after_item", "line", "item", "amount"}, nil,
		map[string]string{"after_item": "ITEM-1005", "line": "100", "item": "ITEM-EDGE-1", "amount": "99.5"})
	r.Add(excelDid(protocol.ExcelAction{Sheet: "Lines", Do: workflows.ExcelWaitLoaded}))
	r.Add(excelDid(protocol.ExcelAction{Sheet: "Lines", Do: workflows.ExcelInsertRow,
		After: &protocol.SheetCell{Column: "Item", Value: "ITEM-1005"},
		Cells: []protocol.SheetCell{{Column: "Line", Value: "100"}, {Column: "Item", Value: "ITEM-EDGE-1"},
			{Column: "Description", Value: "Inserted between"}, {Column: "Amount", Value: "99.5"}}}))
	r.Add(excelDid(protocol.ExcelAction{Sheet: "Lines", Do: workflows.ExcelInsertRow,
		Cells: []protocol.SheetCell{{Column: "Item", Value: "ITEM-EDGE-1-END"}}}))
	r.Add(excelDid(protocol.ExcelAction{Sheet: "Lines", Do: workflows.ExcelSetCells,
		Row: &protocol.SheetCell{Column: "Item", Value: "ITEM-1001"}, Cells: []protocol.SheetCell{{Column: "Amount", Value: "1"}}}))
	r.Add(excelDid(protocol.ExcelAction{Do: workflows.ExcelSaveAs, Path: `C:\osd-test\edge-copy.xlsx`}))
	steps := r.Steps()
	want := []string{
		"Wait until lines.xlsx has loaded its data.",
		"Insert a row in Lines after the one whose Item is the row's after_item, with Line, Item, Description and Amount.",
		"Add a row at the end of Lines, with Item.",
		`Set Amount in the row of Lines whose Item is "ITEM-1001".`,
		`Save lines.xlsx as "C:\\osd-test\\edge-copy.xlsx".`,
	}
	if got := lines(steps); !slices.Equal(got, want) {
		t.Fatalf("steps:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	x := steps[1].Excel
	if x.After.Value != "${{ row.after_item }}" || x.Cells[0].Value != "${{ row.line }}" || x.Cells[2].Value != "Inserted between" ||
		x.Cells[3].Value != "${{ row.amount }}" {
		t.Errorf("insert %+v %+v", x.After, x.Cells)
	}
	if v := steps[2].Excel.Cells[0].Value; v != "ITEM-EDGE-1-END" {
		t.Errorf("a cell holding the row's item and more is %q, not kept as it is", v)
	}
	d, err := r.Finish("Lines", "windows")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse([]byte(d.Text))
	if err != nil {
		t.Fatalf("the draft does not read: %v\n%s", err, d.Text)
	}
	if len(w.Steps) != 3 || w.Steps[0].Excel == nil || w.Steps[1].ForEach == nil || len(w.Steps[1].ForEach.Steps) != 3 ||
		w.Steps[2].Excel == nil || w.Steps[2].Excel.Do != workflows.ExcelSaveAs {
		t.Errorf("the draft is not wait, each row, save as:\n%s", d.Text)
	}
	if len(d.Problems) != 0 {
		t.Errorf("an excel step names no element on the screen, yet the draft finds problems: %+v", d.Problems)
	}
}
