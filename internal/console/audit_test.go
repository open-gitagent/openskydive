// Tests for /api/audit: each change made through the Console kept, and a
// change refused never.

package console

import (
	"net/http"
	"strings"
	"testing"
)

// TestEachChangeIsInTheAuditLog checks that a computer added and a
// workflow saved are in the audit log, the newest first, with what they
// were done to and their names, and that a change the Console refused is
// not.
func TestEachChangeIsInTheAuditLog(t *testing.T) {
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}))
	if status, got := do(t, srv, http.MethodPost, "/api/computers", body(t, map[string]string{"name": "Bank AVD", "address": "https://127.0.0.1:2", "cert_sha256": "abababababababababababababababababababababababababababababababab"})); status == http.StatusCreated {
		t.Fatalf("a second computer of the same name was added: %s", got)
	}
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": payroll("Payroll")}))
	w := decode[workflow](t, got)
	status, got := do(t, srv, http.MethodGet, "/api/audit", "")
	type entry struct {
		Actor, Action, Subject, Detail string
		At                             string
	}
	log := decode[[]entry](t, got)
	if status != http.StatusOK || len(log) != 2 ||
		log[0] != (entry{Actor: log[0].Actor, Action: "workflow.save", Subject: w.ID, Detail: "Payroll, version 1", At: log[0].At}) ||
		log[1].Action != "computer.add" || log[1].Subject != pc.ID || log[1].Detail != "Bank AVD" || log[1].Actor == "" || log[1].At == "" {
		t.Errorf("the audit log: %d %s", status, got)
	}
}

// TestATriggersChangesNameItsWorkflow checks that a change made to a
// trigger is kept with its workflow in its words, so the audit log can
// lead from the trigger to the workflow it plays.
func TestATriggersChangesNameItsWorkflow(t *testing.T) {
	head := startCommHead(t, false, false)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": head.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	wf := decode[workflow](t, got).ID
	tr := makeTrigger(t, srv, wf, pc.ID, "https://hooks.example.com/bank")
	do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/rotate", "")
	_, got = do(t, srv, http.MethodGet, "/api/audit", "")
	for _, action := range []string{"trigger.create", "trigger.rotate"} {
		if !strings.Contains(got, `"action":"`+action+`","subject":"`+tr.ID+`","detail":"Bank requests, workflow `+wf+`"`) {
			t.Errorf("%s: %s", action, got)
		}
	}
}
