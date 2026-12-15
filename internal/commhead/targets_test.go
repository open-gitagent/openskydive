// Tests for POST /v1/targets: a workflow's targets looked for on the
// screen, with nothing acted on, and refused while the computer is in use.

package commhead

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// targetCheck is the body of a target check of the workflow text file,
// with the values inputs.
func targetCheck(t *testing.T, file string, inputs map[string]string) string {
	t.Helper()
	b, err := json.Marshal(protocol.TargetCheck{Version: protocol.Version,
		Workflow: protocol.Workflow{ID: "wf_bank", Version: 1, File: file}, Inputs: inputs})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// signIn is a workflow of this system that types a sealed PIN in the Sign
// In window's Password field, presses a button the window does not show,
// and presses one in a window that is not open.
var signIn = "name: sign-in\nsystem: " + runtime.GOOS + "\ninputs:\n  - {name: pin, type: sealed}\nsteps:\n" +
	"  - {id: pin, action: Type the PIN., set: {window: Sign In, role: textbox, name: Password, value: \"${{ inputs.pin }}\"}}\n" +
	"  - {id: go, action: Sign in., click: {window: Sign In, role: button, name: Go}}\n" +
	"  - {id: report, action: Open the report., click: {window: Report, role: button, name: Open}}\n"

// TestATargetCheckSaysHowEachStepsTargetIsFound checks that POST
// /v1/targets answers, for each step, how its target is found on the
// screen now; that nothing is typed or pressed; and that the answer never
// shows a sealed value.
func TestATargetCheckSaysHowEachStepsTargetIsFound(t *testing.T) {
	d := &signInDriver{}
	srv := httptest.NewServer(checkTargets(newRecorder(nil, noSessions(t)), d, holdVault(nil)))
	defer srv.Close()
	status, body := send(t, srv, http.MethodPost, "/", targetCheck(t, signIn, map[string]string{"pin": "4412-9"}), nil)
	if status != http.StatusOK {
		t.Fatalf("answered %d: %s", status, body)
	}
	var found protocol.TargetsFound
	if err := json.Unmarshal([]byte(body), &found); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range found.Steps {
		got = append(got, f.Step+" "+f.State)
	}
	if want := "pin one, go none, report no_window"; strings.Join(got, ", ") != want {
		t.Errorf("found: %s\nwant:  %s", strings.Join(got, ", "), want)
	}
	if len(d.filled) != 0 {
		t.Errorf("the check acted: %q", d.filled)
	}
	if strings.Contains(body, "4412-9") {
		t.Errorf("the answer shows the sealed value: %s", body)
	}
}

// TestATargetCheckIsRefusedForAWorkflowThisComputerCannotPlay checks that
// a workflow that does not parse, and one whose values do not fit, are
// answered 400 with why, before anything reaches the driver.
func TestATargetCheckIsRefusedForAWorkflowThisComputerCannotPlay(t *testing.T) {
	srv := httptest.NewServer(checkTargets(newRecorder(nil, noSessions(t)), noDriver{t}, holdVault(nil)))
	defer srv.Close()
	for _, c := range []struct{ name, body, why string }{
		{"a broken workflow", targetCheck(t, "name: x\nsteps: [}", nil), "does not parse"},
		{"a value missing", targetCheck(t, signIn, nil), "no value for input"},
	} {
		status, body := send(t, srv, http.MethodPost, "/", c.body, nil)
		if status != http.StatusBadRequest || !strings.Contains(body, c.why) {
			t.Errorf("%s answered %d: %s", c.name, status, body)
		}
	}
}

// TestATargetCheckIsRefusedWhileARecordingRuns checks that a target check
// is answered 409 while a recording runs on the computer, and taken once
// it has stopped.
func TestATargetCheckIsRefusedWhileARecordingRuns(t *testing.T) {
	srv := recordingServer(t)
	check := targetCheck(t, "name: x\nsystem: "+runtime.GOOS+"\nsteps:\n  - {id: open, action: Open it., open: {app: notes}}\n", nil)
	send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil)
	if status, body := send(t, srv, http.MethodPost, "/v1/targets", check, nil); status != http.StatusConflict {
		t.Errorf("a target check while recording answered %d: %s", status, body)
	}
	send(t, srv, http.MethodPost, "/v1/recordings/rec-1/stop", "", nil)
	if status, body := send(t, srv, http.MethodPost, "/v1/targets", check, nil); status != http.StatusOK {
		t.Errorf("a target check after the recording answered %d: %s", status, body)
	}
}
