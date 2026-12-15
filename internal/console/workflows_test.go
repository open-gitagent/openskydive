// Tests for /api/workflows: a workflow saved in versions, one saved from
// an old version refused, and one that breaks a rule not saved.

package console

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// payroll is a workflow file that keeps every rule, named name.
func payroll(name string) string {
	return "name: " + name + "\nsystem: windows\nsteps:\n  - id: open\n    action: Open the app.\n    open: {app: Payroll}\n"
}

// body writes v as JSON, for a request's body.
func body(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// workflow is a workflow's version as the Console answers it.
type workflow struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Name    string `json:"name"`
	File    string `json:"file"`
}

// TestAWorkflowIsSavedInVersions checks that a workflow is saved as
// version 1, then each change as the next version, that a change from a
// version someone has saved over is refused, and that each version reads
// back, the list giving each workflow's newest without its file.
func TestAWorkflowIsSavedInVersions(t *testing.T) {
	srv := startConsole(t, "")
	status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": payroll("Payroll")}))
	first := decode[workflow](t, got)
	if status != http.StatusCreated || first.Version != 1 || first.Name != "Payroll" || first.File != payroll("Payroll") {
		t.Fatalf("saved: %d %s", status, got)
	}
	change := body(t, map[string]any{"from": 1, "file": payroll("Payroll run")})
	if status, got := do(t, srv, http.MethodPut, "/api/workflows/"+first.ID, change); status != http.StatusCreated || decode[workflow](t, got).Version != 2 {
		t.Errorf("changed: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPut, "/api/workflows/"+first.ID, change); status != http.StatusConflict {
		t.Errorf("changed again from version 1: %d %s", status, got)
	}
	status, got = do(t, srv, http.MethodGet, "/api/workflows", "")
	list := decode[[]workflow](t, got)
	if status != http.StatusOK || len(list) != 1 || list[0].Version != 2 || list[0].Name != "Payroll run" || list[0].File != "" {
		t.Errorf("listed: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodGet, "/api/workflows/"+first.ID+"/versions/1", ""); status != http.StatusOK || decode[workflow](t, got).File != payroll("Payroll") {
		t.Errorf("version 1: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodGet, "/api/workflows/"+first.ID+"/versions/9", ""); status != http.StatusNotFound {
		t.Errorf("version 9: %d %s", status, got)
	}
}

// TestAWorkflowsNameIsTakenOnce checks that a workflow cannot be saved
// under the name another workflow has, in any capitals, neither added nor
// renamed by a new version, 409 saying so; and that a new version of the
// same workflow keeps its own name.
func TestAWorkflowsNameIsTakenOnce(t *testing.T) {
	srv := startConsole(t, "")
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": payroll("Payroll")}))
	first := decode[workflow](t, got)
	if status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": payroll("payroll")})); status != http.StatusConflict ||
		!strings.Contains(got, `another workflow has this name: \"Payroll\" is workflow `+first.ID) {
		t.Errorf("a second workflow of the same name: %d %s", status, got)
	}
	_, got = do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": payroll("Payroll run")}))
	second := decode[workflow](t, got)
	if status, got := do(t, srv, http.MethodPut, "/api/workflows/"+second.ID, body(t, map[string]any{"from": 1, "file": payroll("PAYROLL")})); status != http.StatusConflict {
		t.Errorf("renamed to another's name: %d %s", status, got)
	}
	changed := strings.Replace(payroll("Payroll"), "Open the app.", "Open the payroll app.", 1)
	if status, got := do(t, srv, http.MethodPut, "/api/workflows/"+first.ID, body(t, map[string]any{"from": 1, "file": changed})); status != http.StatusCreated {
		t.Errorf("a new version of the same workflow: %d %s", status, got)
	}
}

// TestAWorkflowSavedUnchangedIsNoNewVersion checks that saving the same
// file as the version it was changed from is refused, saying nothing
// changed, so pressing Save twice does not make versions that differ in
// nothing.
func TestAWorkflowSavedUnchangedIsNoNewVersion(t *testing.T) {
	srv := startConsole(t, "")
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": payroll("Payroll")}))
	first := decode[workflow](t, got)
	same := body(t, map[string]any{"from": 1, "file": payroll("Payroll")})
	if status, got := do(t, srv, http.MethodPut, "/api/workflows/"+first.ID, same); status != http.StatusBadRequest || !strings.Contains(got, "nothing changed since version 1") {
		t.Errorf("saved unchanged: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows/"+first.ID, ""); decode[workflow](t, got).Version != 1 {
		t.Errorf("newest after: %s", got)
	}
}

// TestAWorkflowThatBreaksARuleIsNotSaved checks that a file the workflow
// format refuses is answered 400, naming the rule, and nothing is saved.
func TestAWorkflowThatBreaksARuleIsNotSaved(t *testing.T) {
	srv := startConsole(t, "")
	status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": "name: Broken\nsystem: windows\nsteps: []\n"}))
	if status != http.StatusBadRequest || !strings.Contains(got, "the workflow breaks a rule") {
		t.Errorf("a file that breaks a rule: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows", ""); got != "[]\n" {
		t.Errorf("listed after: %s", got)
	}
}

// TestAWorkflowComesWithItsStepsRead checks that one workflow's version is
// answered with the workflow as the format reads it, its inputs and its
// steps, nested, so a page can show them without reading the file itself,
// and that the list leaves it out.
func TestAWorkflowComesWithItsStepsRead(t *testing.T) {
	srv := startConsole(t, "")
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	var read struct {
		Workflow *struct {
			Inputs []struct {
				Name, Type    string
				SealedColumns []string
			}
			Steps []struct {
				ID, Action string
				ForEach    *struct{ Steps []struct{ ID, Action string } }
			}
		} `json:"workflow"`
	}
	if err := json.Unmarshal([]byte(got), &read); err != nil {
		t.Fatal(err)
	}
	w := read.Workflow
	if w == nil || len(w.Inputs) != 1 || w.Inputs[0].SealedColumns[0] != "account_number" ||
		len(w.Steps) != 1 || w.Steps[0].ForEach == nil || w.Steps[0].ForEach.Steps[0].Action != "Open the app." {
		t.Errorf("the workflow read: %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows", ""); strings.Contains(got, `"workflow"`) {
		t.Errorf("the list holds each workflow read: %s", got)
	}
}
