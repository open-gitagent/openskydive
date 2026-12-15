// Tests for playing excel steps: each one call of the driver's workbook
// tools, its values filled from the row.

package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// workbookCalls is a pretend driver that answers the workbook tools,
// writing each call down as its tool and arguments, and fails a call of
// the tool named in fails as a cell Excel did not keep.
func workbookCalls(fails string) (*pretend, *[]string) {
	f := newPretend()
	var got []string
	f.before = func(_ context.Context, tool string, args map[string]any) (json.RawMessage, error) {
		b, _ := json.Marshal(args)
		got = append(got, tool+" "+string(b))
		if tool == fails {
			return answer("set cells, but Amount reads \"1\"", map[string]any{"held": false, "route": "automation"}, true), nil
		}
		return answer("done", map[string]any{"route": "automation"}, false), nil
	}
	return f, &got
}

// TestExcelStepsAreTheWorkbookTools plays a workbook task for two rows:
// a wait until the workbook has loaded, for each row a row inserted after
// the row's key and one at the end, then a save as, each its tool with
// the row's values filled in.
func TestExcelStepsAreTheWorkbookTools(t *testing.T) {
	f, got := workbookCalls("")
	s := run(t, f, `name: Lines
system: windows
inputs:
  - {name: lines, type: rows, columns: [after, item, amount]}
steps:
  - {id: loaded, action: Wait., excel: {workbook: lines.xlsx, do: wait_loaded}, timeout: 2m}
  - id: each
    action: Each line.
    for_each:
      rows: lines
      steps:
        - id: insert
          action: Insert.
          excel:
            workbook: lines.xlsx
            sheet: Lines
            do: insert_row
            after: {column: Item, value: "${{ row.after }}"}
            cells: [{column: Item, value: "${{ row.item }}"}, {column: Amount, value: "${{ row.amount }}"}]
        - {id: end, action: Add., excel: {workbook: lines.xlsx, do: insert_row, cells: [{column: Item, value: "${{ row.item }}-END"}]}}
        - {id: fix, action: Fix., excel: {workbook: lines.xlsx, do: set_cells, row: {column: Item, value: "${{ row.item }}"}, cells: [{column: Amount, value: "0"}]}}
  - {id: copy, action: Save a copy., excel: {workbook: lines.xlsx, do: save_as, path: 'C:\work\copy.xlsx'}}
`, nil, []map[string]string{{"after": "ITEM-1005", "item": "NEW-1", "amount": "10"}, {"after": "ITEM-1007", "item": "NEW-2", "amount": "20"}})
	if s.outcome != protocol.OutcomeDone {
		t.Fatalf("ended %s, %q", s.outcome, s.why)
	}
	same(t, "calls", *got, []string{
		`wait_workbook {"sheet":"","timeout":120,"workbook":"lines.xlsx"}`,
		`insert_sheet_row {"after":{"column":"Item","value":"ITEM-1005"},"cells":[{"column":"Item","value":"NEW-1"},{"column":"Amount","value":"10"}],"sheet":"Lines","workbook":"lines.xlsx"}`,
		`insert_sheet_row {"cells":[{"column":"Item","value":"NEW-1-END"}],"sheet":"","workbook":"lines.xlsx"}`,
		`set_sheet_cells {"cells":[{"column":"Amount","value":"0"}],"row":{"column":"Item","value":"NEW-1"},"sheet":"","workbook":"lines.xlsx"}`,
		`insert_sheet_row {"after":{"column":"Item","value":"ITEM-1007"},"cells":[{"column":"Item","value":"NEW-2"},{"column":"Amount","value":"20"}],"sheet":"Lines","workbook":"lines.xlsx"}`,
		`insert_sheet_row {"cells":[{"column":"Item","value":"NEW-2-END"}],"sheet":"","workbook":"lines.xlsx"}`,
		`set_sheet_cells {"cells":[{"column":"Amount","value":"0"}],"row":{"column":"Item","value":"NEW-2"},"sheet":"","workbook":"lines.xlsx"}`,
		`save_workbook {"path":"C:\\work\\copy.xlsx","sheet":"","workbook":"lines.xlsx"}`,
	})
}

// TestACellExcelDidNotKeepFailsTheStep fails an excel step whose cells
// read back otherwise, saying what they read, and plays no more.
func TestACellExcelDidNotKeepFailsTheStep(t *testing.T) {
	f, got := workbookCalls("set_sheet_cells")
	s := run(t, f, workflow(`
  - {id: fix, action: Fix., excel: {workbook: lines.xlsx, do: set_cells, row: {column: Item, value: A}, cells: [{column: Amount, value: "2"}]}}
  - {id: save, action: Save., excel: {workbook: lines.xlsx, do: save}}
`), nil, nil)
	if s.outcome != protocol.OutcomeFailed || f.count("save_workbook") > 0 {
		t.Fatalf("ended %s after %q", s.outcome, *got)
	}
	same(t, "events", s.lines()[1:2], []string{`step_failed fix: set_sheet_cells: set cells, but Amount reads "1"`})
}

// TestAFailedExcelStepShowsItsWorkbook checks that an excel step that
// fails carries what its workbook's sheet held then, as Excel's automation
// reads it, not the window in front (here the taskbar), which an excel
// step never acts in.
func TestAFailedExcelStepShowsItsWorkbook(t *testing.T) {
	f, _ := workbookCalls("set_sheet_cells")
	f.windows = []*screen{win(1, "explorer", "Taskbar", &item{Role: "button", Name: "Start"})}
	fails := f.before
	f.before = func(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
		if tool == "read_workbook" {
			return answer("lines.xlsx, sheet Lines", map[string]any{"workbook": "lines.xlsx", "sheet": "Lines",
				"headers": []string{"Item", "Amount"}, "rows": [][]string{{"A", "1"}, {"B", "5"}}, "row_count": 2}, false), nil
		}
		return fails(ctx, tool, args)
	}
	s := run(t, f, workflow(`
  - {id: fix, action: Fix., excel: {workbook: lines.xlsx, do: set_cells, row: {column: Item, value: A}, cells: [{column: Amount, value: "2"}]}}
`), nil, nil)
	for _, e := range s.events {
		if e.Kind == protocol.KindStepFailed && e.Seen != "workbook \"lines.xlsx\", sheet \"Lines\"\n  Item | Amount\n  A | 1\n  B | 5" {
			t.Errorf("the failed excel step saw %q", e.Seen)
		}
	}
}
