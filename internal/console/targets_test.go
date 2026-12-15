// Tests for POST /api/computers/{id}/targets against a pretend Comm Head:
// a saved workflow's target check sent to the computer, and its answer
// passed on.

package console

import (
	"net/http"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// targetsFound is the pretend Comm Head's answer to a target check.
var targetsFound = protocol.TargetsFound{Steps: []protocol.TargetFound{
	{Step: "pick", State: protocol.TargetOne},
	{Step: "save", State: protocol.TargetSeveral, Text: `2 elements are button "Save" in window "Form": give nth to choose one`},
}}

// TestAWorkflowsTargetsAreCheckedOnAComputer checks that a target check
// sends the computer the saved workflow's file with the rows given, and
// answers what the computer found for each step.
func TestAWorkflowsTargetsAreCheckedOnAComputer(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	status, got := do(t, srv, http.MethodPost, "/api/computers/"+computerID+"/targets", body(t, map[string]any{"workflow": workflowID, "rows_csv": oneRow}))
	if status != http.StatusOK {
		t.Fatalf("answered %d %s", status, got)
	}
	found := decode[protocol.TargetsFound](t, got)
	if len(found.Steps) != 2 || found.Steps[1] != targetsFound.Steps[1] {
		t.Errorf("answered %s, want what the computer found", got)
	}
	c.mu.Lock()
	checked := c.checked
	c.mu.Unlock()
	if checked == nil || checked.Workflow.ID != workflowID || checked.Workflow.Version != 1 || checked.Workflow.File != banking ||
		len(checked.Rows) != 1 || checked.Rows[0]["account_number"] != "4410003" {
		t.Errorf("the computer was sent %+v", checked)
	}
}

// TestATargetCheckThatCannotRunSaysWhy checks that values that do not fit
// the workflow are answered 400 before the computer is asked, and that a
// computer in use is answered 409 with its reason.
func TestATargetCheckThatCannotRunSaysWhy(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	path := "/api/computers/" + computerID + "/targets"
	if status, got := do(t, srv, http.MethodPost, path, body(t, map[string]any{"workflow": workflowID})); status != http.StatusBadRequest || !strings.Contains(got, "no rows") {
		t.Errorf("no rows: %d %s", status, got)
	}
	c.mu.Lock()
	checked := c.checked
	c.mu.Unlock()
	if checked != nil {
		t.Errorf("the computer was asked all the same: %+v", checked)
	}
	busy := startCommHead(t, true, false)
	srv, computerID, workflowID = startWith(t, busy)
	status, got := do(t, srv, http.MethodPost, "/api/computers/"+computerID+"/targets", body(t, map[string]any{"workflow": workflowID, "rows_csv": oneRow}))
	if status != http.StatusConflict || !strings.Contains(got, "a recording is running") {
		t.Errorf("a computer in use: %d %s", status, got)
	}
}
