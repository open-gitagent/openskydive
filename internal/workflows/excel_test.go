// Tests for the excel step: what it reads as, and the rules it keeps.

package workflows

import (
	"strings"
	"testing"
)

// excelFile is a workflow of one rows input whose for_each holds steps,
// written with the step's YAML as given, indented under it.
func excelFile(steps string) string {
	return `name: Lines
system: windows
inputs:
  - name: lines
    type: rows
    columns: [after_invoice, invoice, amount]
    sealed_columns: [amount]
steps:
  - id: each
    action: Add each line.
    for_each:
      rows: lines
      steps:
` + steps
}

// TestAnExcelStepNamesARowByItsKeyAndCellsByHeader parses a workbook
// task: wait until the workbook loaded, insert a sheet row after the one
// a key column names and one at the end, set cells of a row, and save it
// as a copy. Its values come from the row, and the steps read the row.
func TestAnExcelStepNamesARowByItsKeyAndCellsByHeader(t *testing.T) {
	w, err := Parse([]byte(`name: Lines
system: windows
inputs:
  - name: lines
    type: rows
    columns: [after_invoice, invoice, item]
steps:
  - id: loaded
    action: Wait until the workbook has loaded its lines.
    excel: {workbook: lines.xlsx, do: wait_loaded}
    timeout: 2m
  - id: each
    action: Add each line.
    for_each:
      rows: lines
      steps:
        - id: insert
          action: Insert a line after the row's invoice.
          excel:
            workbook: lines.xlsx
            sheet: Lines
            do: insert_row
            after: {column: Invoice, value: "${{ row.after_invoice }}"}
            cells:
              - {column: Invoice, value: "${{ row.invoice }}"}
              - {column: Item, value: "${{ row.item }}"}
        - id: at-end
          action: Add a line at the end.
          excel:
            workbook: lines.xlsx
            do: insert_row
            cells: [{column: Invoice, value: "${{ row.invoice }}-B"}]
        - id: change
          action: Change the line's item.
          excel:
            workbook: lines.xlsx
            do: set_cells
            row: {column: Invoice, value: "${{ row.invoice }}"}
            cells: [{column: Item, value: Changed}]
  - id: save-copy
    action: Save the workbook as a copy.
    excel: {workbook: lines.xlsx, do: save_as, path: 'C:\osd-test\copy.xlsx'}
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if x := w.Steps[0].Excel; x == nil || x.Do != ExcelWaitLoaded || x.Workbook != "lines.xlsx" || w.Steps[0].Timeout != "2m" {
		t.Errorf("wait %+v", w.Steps[0])
	}
	each := w.Steps[1].ForEach.Steps
	x := each[0].Excel
	if x == nil || x.Do != ExcelInsertRow || x.Sheet != "Lines" || x.After == nil || x.After.Column != "Invoice" ||
		len(x.Cells) != 2 || x.Cells[1] != (Cell{Column: "Item", Value: "${{ row.item }}"}) {
		t.Errorf("insert %+v", x)
	}
	if !each[0].ReadsRow() || !each[1].ReadsRow() || !each[2].ReadsRow() {
		t.Error("an excel step's values read the row, but ReadsRow says not")
	}
	if x := each[1].Excel; x.After != nil {
		t.Errorf("a row inserted at the end names a row it goes after: %+v", x.After)
	}
	if x := w.Steps[2].Excel; x.Do != ExcelSaveAs || x.Path != `C:\osd-test\copy.xlsx` {
		t.Errorf("save as %+v", x)
	}
}

// TestAnExcelStepKeepsItsRules parses broken excel steps and expects
// each one problem, at its place.
func TestAnExcelStepKeepsItsRules(t *testing.T) {
	cases := []struct {
		name, step, path, message string
	}{
		{"no workbook", `{do: save}`, "excel.workbook", "name the workbook"},
		{"unknown do", `{workbook: a.xlsx, do: delete_row}`, "excel.do",
			`do "delete_row": use wait_loaded, insert_row, set_cells, save or save_as`},
		{"set without a row", `{workbook: a.xlsx, do: set_cells, cells: [{column: A, value: "1"}]}`, "excel.row",
			"name the sheet row by a column and the value it holds there"},
		{"set without cells", `{workbook: a.xlsx, do: set_cells, row: {column: A, value: "1"}}`, "excel.cells",
			"no cells: name each by its column's header, with its value"},
		{"key without a column", `{workbook: a.xlsx, do: insert_row, after: {value: "1"}}`, "excel.after",
			"name the sheet row by a column and the value it holds there"},
		{"cell without a column", `{workbook: a.xlsx, do: insert_row, cells: [{value: "1"}]}`, "excel.cells[0]",
			"name the cell's column by its header"},
		{"column twice", `{workbook: a.xlsx, do: insert_row, cells: [{column: A, value: "1"}, {column: a, value: "2"}]}`, "excel.cells[1]",
			`the column "a" is named twice`},
		{"a formula", `{workbook: a.xlsx, do: insert_row, cells: [{column: A, value: "=1+1"}]}`, "excel.cells[0].value",
			"a cell takes a value, never a formula"},
		{"save as without a path", `{workbook: a.xlsx, do: save_as}`, "excel.path", "save_as needs the path to save to"},
		{"a field another do has", `{workbook: a.xlsx, do: save, cells: [{column: A, value: "1"}]}`, "excel",
			"save takes no cells"},
		{"a sealed cell", `{workbook: a.xlsx, do: insert_row, cells: [{column: A, value: "${{ row.amount }}"}]}`, "excel.cells[0].value",
			"a sealed value goes only into a field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(excelFile("        - id: x\n          action: Do it.\n          excel: " + c.step + "\n")))
			got := Problems(err)
			if len(got) != 1 {
				t.Fatalf("problems %+v, want one", got)
			}
			if want := "steps[0].for_each.steps[0]." + c.path; got[0].Path != want || !strings.Contains(got[0].Message, c.message) {
				t.Errorf("problem %+v\nwant at %s: %s", got[0], want, c.message)
			}
		})
	}
}

// TestATimeoutBelongsToAnExcelWait checks that a wait until loaded may
// say how long it waits, and another excel step may not.
func TestATimeoutBelongsToAnExcelWait(t *testing.T) {
	_, err := Parse([]byte(excelFile("        - id: x\n          action: Save.\n          excel: {workbook: a.xlsx, do: save}\n          timeout: 1m\n")))
	got := Problems(err)
	if len(got) != 1 || got[0].Path != "steps[0].for_each.steps[0].timeout" {
		t.Fatalf("problems %+v, want the timeout refused", got)
	}
}
