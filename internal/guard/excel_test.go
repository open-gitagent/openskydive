// Tests for the guard and the driver's workbook tools: which read and
// which act, and a save by the agent asked of a person.

package guard

import (
	"errors"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// TestTheWorkbookToolsReadOrAct checks that reading and waiting for a
// workbook are reads, and inserting a row, setting cells and saving act,
// each allowed by its group's permission.
func TestTheWorkbookToolsReadOrAct(t *testing.T) {
	for _, tool := range []string{"read_workbook", "wait_workbook"} {
		if !ReadTool(tool) {
			t.Errorf("%s is not a read", tool)
		}
	}
	r := newRig(t, []string{"read"}, nil)
	if _, err := r.call("insert_sheet_row", `{"workbook":"lines.xlsx","cells":[{"column":"Item","value":"A"}]}`); !errors.Is(err, ErrRefused) {
		t.Errorf("an insert under the read permission alone: %v", err)
	}
	r = newRig(t, []string{"act"}, nil)
	for _, tool := range []string{"insert_sheet_row", "set_sheet_cells", "save_workbook"} {
		if _, err := r.call(tool, `{"workbook":"lines.xlsx"}`); err != nil {
			t.Errorf("%s under act: %v", tool, err)
		}
	}
}

// TestTheAgentAsksBeforeItSavesAWorkbook checks that the agent saves a
// workbook, where it is or as a path, only once a person approves it, as
// a save may replace what the file held and a save as puts a file where
// its path says; a workflow's own save step is not asked.
func TestTheAgentAsksBeforeItSavesAWorkbook(t *testing.T) {
	r := newRig(t, nil, nil)
	r.session.decision = protocol.DecisionRefuse
	if _, err := r.agentCall("save_workbook", `{"workbook":"lines.xlsx","path":"C:\\Users\\ada\\copy.xlsx"}`); !errors.Is(err, ErrRefused) {
		t.Errorf("a refused save as: %v", err)
	}
	if len(r.session.questions) != 1 || len(r.driver.calls) != 0 {
		t.Fatalf("asked %q; the driver got %d calls", r.session.questions, len(r.driver.calls))
	}
	r.session.decision = protocol.DecisionApprove
	if _, err := r.agentCall("save_workbook", `{"workbook":"lines.xlsx"}`); err != nil || len(r.session.questions) != 2 || len(r.driver.calls) != 1 {
		t.Errorf("an approved save: %v, asked %q", err, r.session.questions)
	}
	if _, err := r.call("save_workbook", `{"workbook":"lines.xlsx","path":"C:\\work\\copy.xlsx"}`); err != nil || len(r.session.questions) != 2 {
		t.Errorf("the workflow's own save as: %v, asked %q", err, r.session.questions)
	}
}
