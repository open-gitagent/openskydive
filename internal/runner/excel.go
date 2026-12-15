// Playing an excel step (ADR 0018): one call of the driver's workbook
// tools, which act through Excel's own automation and read each cell back.

package runner

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/workflows"
)

// loadTimeout is how long a wait until a workbook has loaded waits when
// its step does not say: a query that loads a workbook's data from a
// server may take a minute or more.
const loadTimeout = 2 * time.Minute

// excel plays an excel step: its values filled from the session's, it
// becomes its tool's call. A cell the workbook does not keep fails the
// step, saying what it reads; the agent is never handed it, as the
// workbook's state, not the screen, is what differs.
func (p *player) excel(ctx context.Context, s *workflows.Step, v *scope) error {
	x := s.Excel
	fill := v.values.Fill
	workbook, err := fill(x.Workbook)
	if err != nil {
		return err
	}
	sheet, err := fill(x.Sheet)
	if err != nil {
		return err
	}
	args := map[string]any{"workbook": workbook, "sheet": sheet}
	key := func(k *workflows.KeyCell) (map[string]any, error) {
		column, err := fill(k.Column)
		if err != nil {
			return nil, err
		}
		value, err := fill(k.Value)
		return map[string]any{"column": column, "value": value}, err
	}
	var cells []map[string]any
	for _, c := range x.Cells {
		cell, err := key(&workflows.KeyCell{Column: c.Column, Value: c.Value})
		if err != nil {
			return err
		}
		cells = append(cells, cell)
	}
	var tool string
	switch x.Do {
	case workflows.ExcelWaitLoaded:
		tool, args["timeout"] = "wait_workbook", int(math.Ceil(timeout(s, loadTimeout).Seconds()))
		return p.call(ctx, tool, args, nil)
	case workflows.ExcelInsertRow:
		tool, args["cells"] = "insert_sheet_row", cells
		if x.After != nil {
			if args["after"], err = key(x.After); err != nil {
				return err
			}
		}
	case workflows.ExcelSetCells:
		tool, args["cells"] = "set_sheet_cells", cells
		if args["row"], err = key(x.Row); err != nil {
			return err
		}
	case workflows.ExcelSaveAs:
		tool = "save_workbook"
		if args["path"], err = fill(x.Path); err != nil {
			return err
		}
	default:
		tool = "save_workbook"
	}
	return p.act(ctx, window{}, tool, args)
}

// seenBook is what an excel step's workbook holds, for a step that failed:
// its sheet's headers and rows as Excel's automation reads them, a line
// each, up to seenLines. An excel step never acts in a window, so the one
// in front says nothing of why it failed. It is "" when the workbook
// cannot be read, as when Excel has closed it.
func (p *player) seenBook(ctx context.Context, x *workflows.Excel) string {
	var book struct {
		Workbook string     `json:"workbook"`
		Sheet    string     `json:"sheet"`
		Headers  []string   `json:"headers"`
		Rows     [][]string `json:"rows"`
		RowCount int        `json:"row_count"`
	}
	args := map[string]any{"workbook": x.Workbook, "sheet": x.Sheet, "max_rows": seenLines - 2}
	if err := p.call(ctx, "read_workbook", args, &book); err != nil {
		return ""
	}
	lines := []string{fmt.Sprintf("workbook %q, sheet %q", book.Workbook, book.Sheet), "  " + strings.Join(book.Headers, " | ")}
	for _, row := range book.Rows {
		lines = append(lines, "  "+strings.Join(row, " | "))
	}
	if more := book.RowCount - len(book.Rows); more > 0 {
		lines = append(lines, fmt.Sprintf("… and %d more", more))
	}
	return strings.Join(lines, "\n")
}
