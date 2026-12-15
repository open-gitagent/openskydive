// Tests for the fixes runs suggest to a workflow: what the agent did when it
// stepped in, listed with how many runs needed it, and saved as the next
// version once a person accepts it.

package console

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// cashFile is a workflow whose step searches for the cash account, on the
// form's next page.
const cashFile = "name: Bank accounts\nsystem: windows\nsteps:\n" +
	"- id: set-start-date\n  action: Put the date.\n  set: {window: Create Bank Account, role: textbox, name: Start Date, value: 11/19/26}\n" +
	"- id: click-search-cash\n  action: 'Click \"Search: Cash\".'\n  click: {window: Create Bank Account, role: button, name: \"Search: Cash\"}\n"

// TestARunsFixIsListedAndAccepted checks that what the agent did for a
// step, in two runs alike, is one fix of the workflow, counted twice, the
// steps it adds in words; that accepting it saves the workflow's next
// version with them; and that accepting it from a version since saved
// over is refused; and that once accepted it is no longer offered.
func TestARunsFixIsListedAndAccepted(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": cashFile}))
	wf := decode[workflow](t, got)
	did := []protocol.Captured{
		{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Create Bank Account", App: "msedge", Role: "button", Name: "Save and Next"}, Matches: 1},
		{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Create Bank Account", App: "msedge", Role: "button", Name: "Search: Cash"}, Matches: 1},
	}
	for _, id := range []string{"s_one", "s_two"} {
		if err := p.st.AddSession(ctx, store.Session{ID: id, ComputerID: "c_1", WorkflowID: wf.ID, WorkflowVersion: 1}); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(protocol.Event{ID: 1, Kind: protocol.KindAgentDid, Row: 1, Step: "click-search-cash", Did: did})
		if err := p.st.AddEvent(ctx, id, store.Event{ID: 1, Kind: protocol.KindAgentDid, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	status, got := do(t, srv, http.MethodGet, "/api/workflows/"+wf.ID+"/fixes", "")
	var fixes []struct {
		Step    string   `json:"step"`
		Session string   `json:"session"`
		Event   int64    `json:"event"`
		Runs    int      `json:"runs"`
		Added   []string `json:"added"`
	}
	if err := json.Unmarshal([]byte(got), &fixes); err != nil || status != http.StatusOK || len(fixes) != 1 || fixes[0].Runs != 2 ||
		fixes[0].Step != "click-search-cash" || len(fixes[0].Added) != 1 || fixes[0].Added[0] != `Click "Save and Next".` {
		t.Fatalf("the fixes: %d %s", status, got)
	}
	accept := body(t, map[string]any{"session": fixes[0].Session, "event": fixes[0].Event, "from": 1})
	status, got = do(t, srv, http.MethodPost, "/api/workflows/"+wf.ID+"/fixes", accept)
	if saved := decode[workflow](t, got); status != http.StatusCreated || saved.Version != 2 || !strings.Contains(saved.File, "Save and Next") {
		t.Fatalf("accepting: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/workflows/"+wf.ID+"/fixes", accept); status != http.StatusConflict {
		t.Errorf("accepting from version 1 again: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows/"+wf.ID+"/fixes", ""); got != "[]\n" {
		t.Errorf("the fix accepted is still offered: %s", got)
	}
}

// rowsFile is a workflow over rows whose step searches for the cash
// account.
const rowsFile = "name: Bank accounts\nsystem: windows\ninputs:\n- name: rows\n  type: rows\n  columns: [account_name]\nsteps:\n" +
	"- id: each\n  action: For each row.\n  for_each:\n    rows: rows\n    steps:\n" +
	"    - id: click-search-cash\n      action: 'Click \"Search: Cash\".'\n      click: {window: Create Bank Account, role: button, name: \"Search: Cash\"}\n"

// TestARunsFixTakesItsRowsValues checks that a value the agent put that
// is the row's own is the row's in the fix listed, not a value put for
// every row: the sessions are listed without their rows, but a fix reads
// its session's.
func TestARunsFixTakesItsRowsValues(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": rowsFile}))
	wf := decode[workflow](t, got)
	if err := p.st.AddSession(ctx, store.Session{ID: "s_row", ComputerID: "c_1", WorkflowID: wf.ID, WorkflowVersion: 1,
		Rows: []map[string]string{{"account_name": "Payroll USD"}}}); err != nil {
		t.Fatal(err)
	}
	did := []protocol.Captured{
		{Kind: protocol.CapturedSet, Target: protocol.Target{Window: "Create Bank Account", App: "msedge", Role: "textbox", Name: "Nickname"}, Matches: 1, Value: "Payroll USD"},
		{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Create Bank Account", App: "msedge", Role: "button", Name: "Search: Cash"}, Matches: 1},
	}
	raw, _ := json.Marshal(protocol.Event{ID: 1, Kind: protocol.KindAgentDid, Row: 1, Step: "click-search-cash", Did: did})
	if err := p.st.AddEvent(ctx, "s_row", store.Event{ID: 1, Kind: protocol.KindAgentDid, Raw: raw}); err != nil {
		t.Fatal(err)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows/"+wf.ID+"/fixes", ""); !strings.Contains(got, `Put the row's account_name in \"Nickname\".`) || strings.Contains(got, "literal") {
		t.Errorf("the fix: %s", got)
	}
}

// labelledFile is a workflow whose step names its button by a name that
// changes, and also holds its label.
const labelledFile = "name: Bank accounts\nsystem: windows\nsteps:\n" +
	"- id: click-search-cash\n  action: 'Click \"Search: Cash\".'\n" +
	"  click: {window: Create Bank Account, role: button, name: \"Search: Cash\", label: Search cash accounts}\n"

// TestAStepFoundAnotherWayIsOfferedAsAFix checks that a step a run found
// by its label, after its name found nothing, is offered as a fix that
// names it by its label, counted once for each run; that accepting it
// saves the workflow's next version with the step named so and nothing
// else changed; that it is then offered no more; and that a step found by
// its neighbours, which name no element, is no fix.
func TestAStepFoundAnotherWayIsOfferedAsAFix(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": labelledFile}))
	wf := decode[workflow](t, got)
	for i, text := range []string{protocol.FoundBy + protocol.WayLabel, protocol.FoundBy + protocol.WayLabel + "; it took two tries", protocol.FoundBy + protocol.WayNear} {
		id := fmt.Sprintf("s_%d", i)
		if err := p.st.AddSession(ctx, store.Session{ID: id, ComputerID: "c_1", WorkflowID: wf.ID, WorkflowVersion: 1}); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(protocol.Event{ID: 7, Kind: protocol.KindStepDone, Step: "click-search-cash", Text: text})
		if err := p.st.AddEvent(ctx, id, store.Event{ID: 7, Kind: protocol.KindStepDone, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	status, got := do(t, srv, http.MethodGet, "/api/workflows/"+wf.ID+"/fixes", "")
	var fixes []struct {
		Step    string   `json:"step"`
		Session string   `json:"session"`
		Event   int64    `json:"event"`
		Runs    int      `json:"runs"`
		Added   []string `json:"added"`
		Renamed string   `json:"renamed"`
	}
	if err := json.Unmarshal([]byte(got), &fixes); err != nil || status != http.StatusOK || len(fixes) != 1 || fixes[0].Runs != 2 ||
		fixes[0].Step != "click-search-cash" || len(fixes[0].Added) != 0 || !strings.Contains(fixes[0].Renamed, "by its label") || fixes[0].Event != 7 {
		t.Fatalf("the fixes: %d %s", status, got)
	}
	accept := body(t, map[string]any{"session": fixes[0].Session, "event": fixes[0].Event, "from": 1})
	status, got = do(t, srv, http.MethodPost, "/api/workflows/"+wf.ID+"/fixes", accept)
	saved := decode[workflow](t, got)
	if status != http.StatusCreated || saved.Version != 2 || strings.Contains(saved.File, "Search: Cash\"}") || !strings.Contains(saved.File, "label: Search cash accounts") ||
		!strings.Contains(saved.File, "window: Create Bank Account") {
		t.Fatalf("accepting: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows/"+wf.ID+"/fixes", ""); got != "[]\n" {
		t.Errorf("the fix accepted is still offered: %s", got)
	}
	again := body(t, map[string]any{"session": fixes[0].Session, "event": fixes[0].Event, "from": 2})
	if status, got := do(t, srv, http.MethodPost, "/api/workflows/"+wf.ID+"/fixes", again); status != http.StatusBadRequest {
		t.Errorf("accepting a fix that changes nothing: %d %s", status, got)
	}
}
