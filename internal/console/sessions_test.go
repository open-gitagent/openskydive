// Tests for /api/sessions against a pretend Comm Head: a session started,
// its events kept as they come, its stream resumed, the computer told to
// forget it, and what the Console answers when the computer cannot take
// it.

package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/triggers"
)

// pretendCommHead is a Comm Head that takes one session, streams its
// events (the first stream breaking after two of them, so the Console
// must resume), stops it, and forgets it; it also takes vault settings and
// steers, and gives screenPicture as its screen. Its fields say what it
// was sent. A target check it answers with targetsFound.
type pretendCommHead struct {
	srv     *httptest.Server
	busy    bool // it answers 409 to a new session, and to settings
	unknown bool // it has no record of any session
	noShots bool // its driver's screenshots are turned off
	endless bool // its session runs on: its streams stop short of session_ended

	mu       sync.Mutex
	took     *protocol.Session
	resumed  []string // each stream's Last-Event-ID
	forgot   bool
	stopped  bool
	steered  []string // each steer's action, in order
	clip     []byte   // the clip of the last steer
	answered []protocol.Approval
	vault    *protocol.VaultSettings
	settings *protocol.Settings
	// health, when set, is its answer to GET /v1/health.
	health *protocol.Health
	// checked is the target check it was last sent.
	checked *protocol.TargetCheck
}

// startCommHead starts a pretend Comm Head, closed when the test ends.
func startCommHead(t *testing.T, busy, unknown bool) *pretendCommHead {
	t.Helper()
	c := &pretendCommHead{busy: busy, unknown: unknown}
	c.srv = httptest.NewTLSServer(access.Require("", http.HandlerFunc(c.serve))) // as Comm Head checks a call
	t.Cleanup(c.srv.Close)
	return c
}

// events are the events the pretend session writes, in order.
var events = []protocol.Event{
	{ID: 1, Kind: protocol.KindSessionStarted, WorkflowID: "w", WorkflowVersion: 1},
	{ID: 2, Kind: protocol.KindStepStarted, Row: 1, Step: "open"},
	{ID: 3, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
	{ID: 4, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone, Text: "every step done"},
}

// serve answers the Console's calls.
func (c *pretendCommHead) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
		s, err := protocol.DecodeSession(r.Body)
		switch {
		case err != nil:
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
		case c.busy:
			http.Error(w, `{"error": "busy"}`, http.StatusConflict)
		default:
			c.took = &s
			w.WriteHeader(http.StatusCreated)
		}
	case c.unknown:
		http.NotFound(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/health" && c.health != nil:
		json.NewEncoder(w).Encode(c.health)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
		after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
		c.resumed = append(c.resumed, r.Header.Get("Last-Event-ID"))
		sent := 0
		for _, e := range events {
			if e.ID <= after {
				continue
			}
			if after == 0 && sent == 2 {
				return // the first stream breaks
			}
			if c.endless && e.Kind == protocol.KindSessionEnded {
				return // the session runs on
			}
			protocol.WriteEvent(w, e)
			sent++
		}
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
		c.stopped = true
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && r.URL.Path == "/v1/settings":
		s, err := protocol.DecodeSettings(r.Body)
		switch {
		case err != nil:
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
		case c.busy:
			http.Error(w, `{"error": "the settings change only between sessions"}`, http.StatusConflict)
		default:
			c.settings = &s
			if c.health != nil {
				c.health.Screenshots = s.Screenshots
			}
			json.NewEncoder(w).Encode(s)
		}
	case r.Method == http.MethodPut && r.URL.Path == "/v1/vault":
		v, err := protocol.DecodeVaultSettings(r.Body)
		if err != nil {
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
			return
		}
		c.vault = &v
		json.NewEncoder(w).Encode(protocol.Vault{Kind: v.Kind})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/steer"):
		st, err := protocol.DecodeSteer(r.Body)
		switch {
		case err != nil:
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
		case c.stopped:
			http.Error(w, `{"error": "the session has ended"}`, http.StatusConflict)
		default:
			c.steered = append(c.steered, st.Action)
			c.clip = st.Clip
			w.WriteHeader(http.StatusNoContent)
		}
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/answer"):
		a, err := protocol.DecodeApproval(r.Body)
		switch {
		case err != nil:
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
		case a.ID != "ap_1":
			http.Error(w, `{"error": "the session asked no approval `+a.ID+`"}`, http.StatusNotFound)
		default:
			c.answered = append(c.answered, a)
			w.WriteHeader(http.StatusNoContent)
		}
	case r.Method == http.MethodPost && r.URL.Path == "/v1/targets":
		check, err := protocol.DecodeTargetCheck(r.Body)
		switch {
		case err != nil:
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
		case c.busy:
			http.Error(w, `{"error": "a recording is running on this computer: rec-1"}`, http.StatusConflict)
		default:
			c.checked = &check
			json.NewEncoder(w).Encode(targetsFound)
		}
	case r.Method == http.MethodGet && r.URL.Path == "/v1/screen":
		if c.noShots {
			http.Error(w, `{"error": "screenshots are turned off on this computer"}`, http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(screenPicture)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/screen/stream":
		if c.noShots {
			http.Error(w, `{"error": "screenshots are turned off on this computer"}`, http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.Write([]byte(screenStream))
	case r.Method == http.MethodPost && r.URL.Path == "/v1/screen/rtc":
		if c.noShots {
			http.Error(w, `{"error": "screenshots are turned off on this computer"}`, http.StatusConflict)
			return
		}
		var offer struct{ SDP string }
		json.NewDecoder(r.Body).Decode(&offer)
		if offer.SDP == "no video here" {
			http.Error(w, `{"error": "this system has no video encoder"}`, http.StatusNotImplemented)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"sdp": "answer to " + offer.SDP})
	case r.Method == http.MethodDelete:
		c.forgot = true
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// session is a session as the Console answers it.
type session struct {
	ID          string              `json:"id"`
	EndedAt     *time.Time          `json:"ended_at"`
	Outcome     string              `json:"outcome"`
	Reason      string              `json:"reason"`
	Rows        []map[string]string `json:"rows"`
	RowOutcomes []struct {
		Row     int    `json:"row"`
		Outcome string `json:"outcome"`
	} `json:"row_outcomes"`
	RowsTotal  int    `json:"rows_total"`
	RowsDone   int    `json:"rows_done"`
	RowsFailed int    `json:"rows_failed"`
	Trigger    string `json:"trigger"`
	// FailedBeforeRows says it failed before any of its rows played.
	FailedBeforeRows bool `json:"failed_before_rows"`
}

// TestARunThatFailedBeforeItsFirstRowSaysSo checks that a run that failed
// in the steps before its rows, no row ended, says it failed before its
// first row, on its own and in the list, as its counts (0 done, 0 failed)
// cannot; and that a run whose row failed, or one stopped before its
// first row, does not.
func TestARunThatFailedBeforeItsFirstRowSaysSo(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	for id, outcome := range map[string]string{"s_setup": protocol.OutcomeFailed, "s_row": protocol.OutcomeFailed, "s_stopped": protocol.OutcomeStopped} {
		if err := p.st.AddSession(ctx, store.Session{ID: id, ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1, Rows: []map[string]string{{"a": "1"}}}); err != nil {
			t.Fatal(err)
		}
		if id == "s_row" {
			if err := p.st.AddEvent(ctx, id, store.Event{ID: 1, Kind: protocol.KindRowDone, Raw: []byte(`{"id":1,"kind":"row_done","row":1,"outcome":"failed"}`)}); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.st.EndSession(ctx, id, outcome, "step open: the app did not start"); err != nil {
			t.Fatal(err)
		}
	}
	_, got := do(t, srv, http.MethodGet, "/api/sessions", "")
	listed := map[string]bool{}
	for _, s := range decode[[]session](t, got) {
		listed[s.ID] = s.FailedBeforeRows
	}
	for id, want := range map[string]bool{"s_setup": true, "s_row": false, "s_stopped": false} {
		_, got := do(t, srv, http.MethodGet, "/api/sessions/"+id, "")
		if one := decode[session](t, got).FailedBeforeRows; one != want || listed[id] != want {
			t.Errorf("%s: failed_before_rows %v on its own, %v in the list; want %v", id, one, listed[id], want)
		}
	}
}

// banking is a workflow with a rows input whose account_number is sealed.
const banking = `name: Bank accounts
system: windows
inputs:
  - {name: accounts, type: rows, columns: [bank, account_number], sealed_columns: [account_number]}
steps:
  - id: each
    action: Add each account.
    for_each:
      rows: accounts
      steps:
        - {id: open, action: Open the app., open: {app: Bank}}
`

// oneRow is one row for the banking workflow, as CSV.
const oneRow = "bank,account_number\nXB National,4410003\n"

// startWith starts a Console, a computer at c's address, and the banking
// workflow, and returns the Console and their ids.
func startWith(t *testing.T, c *pretendCommHead) (srv *httptest.Server, computerID, workflowID string) {
	t.Helper()
	srv = startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	return srv, pc.ID, decode[workflow](t, got).ID
}

// ended waits for session id to end, and returns it.
func ended(t *testing.T, srv *httptest.Server, id string) session {
	t.Helper()
	// The pretend Comm Head breaks its first stream, and a follower whose
	// test did not shorten its pause asks again 2 s later (followRetry): a
	// wait of 2 s in all, as this was, fails on a slow machine.
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		_, got := do(t, srv, http.MethodGet, "/api/sessions/"+id, "")
		if s := decode[session](t, got); s.EndedAt != nil {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session %s never ended", id)
	return session{}
}

// TestASessionPlaysAsRecordedAndItsEventsAreKept checks that a session
// started as recorded goes to its computer with no agent and its rows,
// that its events are kept as they come, the stream resumed after the
// last one kept, that it ends as its last event says, its sealed cells
// never kept (shown as ••••), and that the computer is then told to
// forget it; that a
// browser reads every event back; and that the list counts its rows.
func TestASessionPlaysAsRecordedAndItsEventsAreKept(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID,
		"mode": "as_recorded", "rows_csv": "bank,account_number\nXB National,4410003\n"}))
	if status != http.StatusCreated {
		t.Fatalf("started: %d %s", status, got)
	}
	s := ended(t, srv, decode[session](t, got).ID)
	if s.Outcome != "done" || len(s.RowOutcomes) != 1 || s.RowOutcomes[0].Outcome != "done" ||
		s.Rows[0]["bank"] != "XB National" || s.Rows[0]["account_number"] != "••••" {
		t.Errorf("the session kept: %+v", s)
	}
	c.mu.Lock()
	took, resumed := c.took, c.resumed
	c.mu.Unlock()
	if took == nil || took.Agent.Model != "" || took.Rows[0]["account_number"] != "4410003" || took.Workflow.File != banking {
		t.Errorf("the computer took %+v", took)
	}
	if len(resumed) < 2 || resumed[0] != "0" || resumed[1] != "2" {
		t.Errorf("the streams resumed after %v, want 0, then 2", resumed)
	}
	for range 200 {
		c.mu.Lock()
		forgot := c.forgot
		c.mu.Unlock()
		if forgot {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !c.forgot {
		t.Error("the computer was never told to forget the session")
	}
	_, stream := do(t, srv, http.MethodGet, "/api/sessions/"+s.ID+"/events", "")
	for _, e := range events {
		if !strings.Contains(stream, "id: "+strconv.FormatInt(e.ID, 10)+"\nevent: "+e.Kind+"\ndata: {") {
			t.Errorf("the browser's stream lacks event %d:\n%s", e.ID, stream)
		}
	}
	_, got = do(t, srv, http.MethodGet, "/api/sessions", "")
	if list := decode[[]session](t, got); len(list) != 1 || list[0].RowsTotal != 1 || list[0].RowsDone != 1 || list[0].RowsFailed != 0 {
		t.Errorf("listed, want one session with its one row done: %s", got)
	}
}

// TestASessionTheComputerCannotTakeEndsFailed checks that a computer busy
// with another session is answered 409, and one with no record of the
// session ends it failed, saying why.
func TestASessionTheComputerCannotTakeEndsFailed(t *testing.T) {
	busy := startCommHead(t, true, false)
	srv, computerID, workflowID := startWith(t, busy)
	start := body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow})
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", start); status != http.StatusConflict || !strings.Contains(got, "busy") {
		t.Errorf("a busy computer: %d %s", status, got)
	}
	unknown := startCommHead(t, false, true)
	srv, computerID, workflowID = startWith(t, unknown)
	unknown.mu.Lock()
	unknown.unknown = false // it takes the session, then has no record of it
	unknown.mu.Unlock()
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	if status != http.StatusCreated {
		t.Fatalf("started: %d %s", status, got)
	}
	unknown.mu.Lock()
	unknown.unknown = true
	unknown.mu.Unlock()
	if s := ended(t, srv, decode[session](t, got).ID); s.Outcome != "failed" || !strings.Contains(s.Reason, "no record of the session") {
		t.Errorf("a session the computer has no record of: %+v", s)
	}
}

// TestASessionsModeIsChecked checks that a session needs a mode, an agent
// only when one steps in, and that an agent stepping in goes to the
// computer with its definition's files and model.
func TestASessionsModeIsChecked(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	for name, b := range map[string]map[string]any{
		"no mode":                  {"computer": computerID, "workflow": workflowID},
		"an agent as recorded":     {"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "agent": "a_1"},
		"no agent to step in":      {"computer": computerID, "workflow": workflowID, "mode": "agent_steps_in"},
		"rows that break the rule": {"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": "bank,iban\nX,Y\n"},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, b)); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
	_, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": operatorFiles(t)}))
	a := decode[agent](t, got)
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID,
		"mode": "agent_steps_in", "agent": a.ID, "rows_csv": oneRow}))
	if status != http.StatusCreated {
		t.Fatalf("started with an agent: %d %s", status, got)
	}
	ended(t, srv, decode[session](t, got).ID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.took == nil || c.took.Agent.Model != "openai:gpt-5.5" || c.took.Agent.Name != "operator" || c.took.Agent.Files["SOUL.md"] == "" {
		t.Errorf("the computer took the agent %+v", c.took.Agent)
	}
}

// TestAChatStartsWithItsAgentAndAnyFirstTask checks that a chat goes to its
// computer with its agent, its first task as its instruction and no
// workflow, and is answered as a run of no workflow; that one whose first
// task is left out, or blank, goes with none, its agent waiting for the
// first message; and that a chat with no agent, or a workflow or rows, is
// refused, as is an instruction for a workflow's run.
func TestAChatStartsWithItsAgentAndAnyFirstTask(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": operatorFiles(t)}))
	a := decode[agent](t, got)
	for name, b := range map[string]map[string]any{
		"no agent":                {"computer": computerID, "mode": "chat", "instruction": "Open the bank app."},
		"a workflow":              {"computer": computerID, "mode": "chat", "agent": a.ID, "instruction": "Open it.", "workflow": workflowID},
		"rows":                    {"computer": computerID, "mode": "chat", "agent": a.ID, "instruction": "Open it.", "rows_csv": oneRow},
		"an instruction to a run": {"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "instruction": "Open it."},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, b)); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "mode": "chat",
		"agent": a.ID, "instruction": "Open the bank app."}))
	if status != http.StatusCreated {
		t.Fatalf("a chat: %d %s", status, got)
	}
	if s := decode[map[string]any](t, got); s["workflow"] != "" || s["agent"] != a.ID {
		t.Errorf("answered %v", s)
	}
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took == nil || took.Instruction != "Open the bank app." || took.Workflow != nil || took.Agent.Model != "openai:gpt-5.5" || took.Watch {
		t.Errorf("the computer took %+v", took)
	}
	// An agent gitagent runs does not watch the screen, and the choice is
	// kept in the audit log.
	watching := map[string]any{"computer": computerID, "mode": "chat", "agent": a.ID, "watch": true}
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, watching)); status != http.StatusBadRequest || !strings.Contains(got, "an agent gitagent runs does not watch the screen") {
		t.Errorf("an agent gitagent runs was let watch: %d %s", status, got)
	}
	_, got = do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-realtime-2.1", "harness": "live", "files": operatorFiles(t)}))
	watching["agent"] = decode[map[string]any](t, got)["id"]
	watching["think"] = true // the person asked its model to think, and the computer is told so
	c.mu.Lock()
	c.stopped = true // the chat before has ended, so the computer is free
	c.took = nil
	c.mu.Unlock()
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, watching)); status != http.StatusCreated {
		t.Fatalf("a chat that watches: %d %s", status, got)
	}
	c.mu.Lock()
	took = c.took
	c.mu.Unlock()
	if _, audit := do(t, srv, http.MethodGet, "/api/audit", ""); took == nil || !took.Watch || !took.Think || strings.Count(audit, "chat.watch") != 1 {
		t.Errorf("the computer took %+v, and the audit log holds %s", took, audit)
	}
	c.mu.Lock()
	c.took = nil
	c.mu.Unlock()
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "mode": "chat", "agent": a.ID, "instruction": "  "})); status != http.StatusCreated {
		t.Fatalf("a chat with a blank first task: %d %s", status, got)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.took == nil || c.took.Instruction != "" || c.took.Workflow != nil {
		t.Errorf("the computer took %+v", c.took)
	}
}

// TestAChatStartsInThePermissionModeChosen checks that a chat goes to its
// computer in the permission mode given, ask when none is, is answered
// and kept with it, and is kept so in the audit log; and that another
// mode, or a mode for a workflow's run, is refused.
func TestAChatStartsInThePermissionModeChosen(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": operatorFiles(t)}))
	a := decode[agent](t, got)
	for name, b := range map[string]map[string]any{
		"another mode": {"computer": computerID, "mode": "chat", "agent": a.ID, "permissions": "always"},
		"a run":        {"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow, "permissions": "auto"},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, b)); status != http.StatusBadRequest || !strings.Contains(got, "permissions") {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
	for given, want := range map[string]string{"": "ask", "ask": "ask", "auto": "auto"} {
		b := map[string]any{"computer": computerID, "mode": "chat", "agent": a.ID, "instruction": "Send the report."}
		if given != "" {
			b["permissions"] = given
		}
		status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, b))
		if status != http.StatusCreated {
			t.Fatalf("a chat in %q: %d %s", given, status, got)
		}
		s := decode[map[string]any](t, got)
		c.mu.Lock()
		took := c.took
		c.mu.Unlock()
		if s["permissions"] != want || took == nil || took.PermissionMode != want {
			t.Errorf("a chat in %q: answered %v, the computer took %+v", given, s["permissions"], took)
		}
		if _, kept := do(t, srv, http.MethodGet, "/api/sessions/"+s["id"].(string), ""); !strings.Contains(kept, `"permissions":"`+want+`"`) {
			t.Errorf("a chat in %q is kept as %s", given, kept)
		}
		if _, log := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(log, `"action":"run.start","subject":"`+s["id"].(string)+`","detail":"permissions `+want+`"`) {
			t.Errorf("a chat in %q: the audit log: %s", given, log)
		}
	}
}

// TestASessionIsStoppedOnItsComputer checks that a stop goes to the
// session's computer.
func TestASessionIsStoppedOnItsComputer(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	id := decode[session](t, got).ID
	if status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/stop", ""); status != http.StatusNoContent {
		t.Errorf("stopped: %d %s", status, got)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.stopped {
		t.Error("the computer was never told to stop")
	}
}

// TestEveryNewRouteAsksForTheConsolesToken checks that the routes for
// workflows, agents and sessions ask for the access token too.
func TestEveryNewRouteAsksForTheConsolesToken(t *testing.T) {
	srv := startConsole(t, "s3cret")
	for _, path := range []string{"/api/workflows", "/api/agents", "/api/sessions"} {
		if status, got, err := send(srv, http.MethodGet, path, "", ""); err != nil || status != http.StatusUnauthorized {
			t.Errorf("%s without the token: %d %s %v", path, status, got, err)
		}
	}
}

// TestASessionStartsAtAStepAndPausesWhereAsked checks that a session
// told the step to start at, and the steps to pause before, goes to its
// computer saying both; and that a step the workflow has not is refused
// before anything is kept or sent.
func TestASessionStartsAtAStepAndPausesWhereAsked(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	start := map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}
	for _, bad := range []map[string]any{{"from": "nope"}, {"pause_at": []string{"open", "nope"}}} {
		maps.Copy(bad, start)
		if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, bad)); status != http.StatusBadRequest || !strings.Contains(got, "nope") {
			t.Errorf("a step the workflow has not: %d %s", status, got)
		}
	}
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took != nil {
		t.Fatalf("the computer took %+v", took)
	}
	start["from"], start["pause_at"] = "open", []string{"open"}
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, start)); status != http.StatusCreated {
		t.Fatalf("started: %d %s", status, got)
	}
	c.mu.Lock()
	took = c.took
	c.mu.Unlock()
	if took == nil || took.From != "open" || !slices.Equal(took.PauseAt, []string{"open"}) {
		t.Errorf("the computer took %+v", took)
	}
}

// TestASpokenClipReachesTheSessionsComputer checks that a message said as
// a clip is passed to the session's computer as it was said.
func TestASpokenClipReachesTheSessionsComputer(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	id := decode[session](t, got).ID
	said := bytes.Repeat([]byte{1, 2}, 50000)
	if status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/steer", body(t, map[string]any{"action": "message", "clip": said})); status != http.StatusOK {
		t.Fatalf("answered %d %s", status, got)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !bytes.Equal(c.clip, said) {
		t.Errorf("the computer was given a clip of %d bytes, want %d", len(c.clip), len(said))
	}
}

// TestASessionIsSteeredOnItsComputer checks that a pause, a row skip and a
// message go to the session's computer and are kept in the audit log, a
// message by its kind and never its words; that a way to steer
// the protocol does not have is refused before it is sent, and that steering
// a session that has ended is answered 409.
func TestASessionIsSteeredOnItsComputer(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	id := decode[session](t, got).ID
	for _, st := range []map[string]any{{"action": "pause"}, {"action": "step"}, {"action": "skip_row", "row": 1}, {"action": "message", "text": "Use the Downtown branch."}} {
		if status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/steer", body(t, st)); status != http.StatusOK {
			t.Errorf("%v: %d %s", st, status, got)
		}
	}
	if status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/steer", body(t, map[string]string{"action": "fly"})); status != http.StatusBadRequest {
		t.Errorf("fly: %d %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/sessions/"+id+"/stop", "")
	if status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/steer", body(t, map[string]string{"action": "resume"})); status != http.StatusConflict {
		t.Errorf("an ended session steered: %d %s", status, got)
	}
	c.mu.Lock()
	steered := c.steered
	c.mu.Unlock()
	if !slices.Equal(steered, []string{"pause", "step", "skip_row", "message"}) {
		t.Errorf("the computer was steered %v", steered)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, `"action":"run.steer","subject":"`+id+`","detail":"skip_row"`) || strings.Contains(got, "Downtown") {
		t.Errorf("the audit log: %s", got)
	}
}

// TestAComputerSaysWhichSessionRunsOnIt checks that a computer is answered
// with the session running on it, whether it is a chat and since when,
// both in the list and alone, and with none once the session has ended.
func TestAComputerSaysWhichSessionRunsOnIt(t *testing.T) {
	c := startCommHead(t, false, false)
	c.mu.Lock()
	c.endless = true
	c.mu.Unlock()
	srv, computerID, workflowID := startWith(t, c)
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	if status != http.StatusCreated {
		t.Fatalf("start: %d %s", status, got)
	}
	id := decode[session](t, got).ID
	inUse := `"in_use":{"id":"` + id + `","chat":false,"started_at":"`
	if _, got := do(t, srv, http.MethodGet, "/api/computers", ""); !strings.Contains(got, inUse) {
		t.Errorf("the computers while the session runs: %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/computers/"+computerID, ""); !strings.Contains(got, inUse) {
		t.Errorf("the computer while the session runs: %s", got)
	}
	c.mu.Lock()
	c.endless = false
	c.mu.Unlock()
	ended(t, srv, id)
	if _, got := do(t, srv, http.MethodGet, "/api/computers/"+computerID, ""); strings.Contains(got, `"in_use"`) {
		t.Errorf("the computer once the session ended: %s", got)
	}
}

// TestASessionSaysWhatItsAgentUsed checks that a session is answered with
// what its agent's turns used of its model, added up from its usage
// events, and with none when its agent used nothing.
func TestASessionSaysWhatItsAgentUsed(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	for _, id := range []string{"s_used", "s_none"} {
		if err := p.st.AddSession(ctx, store.Session{ID: id, ComputerID: "c_1"}); err != nil {
			t.Fatal(err)
		}
	}
	for i, u := range []protocol.Usage{{InputTokens: 1200, OutputTokens: 80, Requests: 2, CostUSD: 0.0031}, {InputTokens: 300, OutputTokens: 20, Requests: 1}} {
		raw, _ := json.Marshal(protocol.Event{ID: int64(i + 1), Kind: protocol.KindUsage, Usage: &u})
		if err := p.st.AddEvent(ctx, "s_used", store.Event{ID: int64(i + 1), Kind: protocol.KindUsage, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if _, got := do(t, srv, http.MethodGet, "/api/sessions/s_used", ""); !strings.Contains(got, `"usage":{"input_tokens":1500,"output_tokens":100,"requests":3,"cost_usd":0.0031}`) {
		t.Errorf("the session used: %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/sessions/s_none", ""); strings.Contains(got, `"usage"`) {
		t.Errorf("a session whose agent used nothing: %s", got)
	}
}

// TestASessionCountsTheRowsThatWaitForAPerson checks that a row that ended
// needs_person is counted as waiting, neither done nor failed.
func TestASessionCountsTheRowsThatWaitForAPerson(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	rows := []map[string]string{{"bank": "A"}, {"bank": "B"}, {"bank": "C"}}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_rows", ComputerID: "c_1", Rows: rows}); err != nil {
		t.Fatal(err)
	}
	for i, outcome := range []string{protocol.OutcomeDone, protocol.OutcomeNeedsPerson, protocol.OutcomeFailed} {
		raw, _ := json.Marshal(protocol.Event{ID: int64(i + 1), Kind: protocol.KindRowDone, Row: i + 1, Outcome: outcome})
		if err := p.st.AddEvent(ctx, "s_rows", store.Event{ID: int64(i + 1), Kind: protocol.KindRowDone, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	_, got := do(t, srv, http.MethodGet, "/api/sessions/s_rows", "")
	if !strings.Contains(got, `"rows_done":1,"rows_failed":1,"rows_waiting":1`) {
		t.Errorf("the session counted: %s", got)
	}
}

// TestRowsAnsweredPlayAgainWithTheirAnswers checks that a session started
// with a person's answers to the rows another session stopped at takes
// them to its computer, one for each row, and keeps in the audit log that
// the session was answered, never what was said, as an answer may hold a
// secret; and that answers that are not one for
// each row, or with no agent to read them, are refused.
func TestRowsAnsweredPlayAgainWithTheirAnswers(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	old := ended(t, srv, decode[session](t, got).ID).ID
	_, got = do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": operatorFiles(t)}))
	start := map[string]any{"computer": computerID, "workflow": workflowID, "mode": "agent_steps_in", "agent": decode[agent](t, got).ID,
		"rows": []map[string]string{{"bank": "XB National", "account_number": "4410003"}}, "answers": []string{"Pick the CAD row."}, "answering": old}
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, start))
	if status != http.StatusCreated {
		t.Fatalf("started: %d %s", status, got)
	}
	id := decode[session](t, got).ID
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took == nil || !slices.Equal(took.Answers, []string{"Pick the CAD row."}) {
		t.Errorf("the computer took %+v", took)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, `"action":"run.answer","subject":"`+old+`","detail":"1 row played again in `+id+`, 1 with an answer"`) || strings.Contains(got, "CAD") {
		t.Errorf("the audit log: %s", got)
	}
	for name, change := range map[string]func(m map[string]any){
		"two answers for one row": func(m map[string]any) { m["answers"] = []string{"a", "b"} },
		"answers with no agent":   func(m map[string]any) { m["mode"] = "as_recorded"; delete(m, "agent") },
	} {
		b := maps.Clone(start)
		change(b)
		if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, b)); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
}

// TestASessionWhoseComputerIsNotReachedWaitsForAPerson checks that a
// session whose computer's Comm Head cannot be reached for a while ends
// needs_person, as whether its rows were done is not known; and that once
// its Comm Head answers again, the events it missed are kept, its own end
// takes the place of the Console's, and its record is deleted.
func TestASessionWhoseComputerIsNotReachedWaitsForAPerson(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close() // as a computer turned off: no answer at all
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/s_gone/events":
			after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
			for _, e := range []protocol.Event{
				{ID: 1, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
				{ID: 2, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone, Text: "every row done"},
			} {
				if e.ID > after {
					protocol.WriteEvent(w, e)
				}
			}
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	p := testParts(t, nil)
	p.f.unreached, p.f.slowRetry = 100*time.Millisecond, 20*time.Millisecond
	ctx := t.Context()
	if err := p.st.PutComputer(ctx, computers.Computer{ID: "c_gone", Name: "Gone", Address: srv.URL, CertSHA256: pinOf(srv)}); err != nil {
		t.Fatal(err)
	}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_gone", ComputerID: "c_gone", Rows: []map[string]string{{"bank": "A"}}}); err != nil {
		t.Fatal(err)
	}
	p.f.start("s_gone")
	var s store.Session
	for deadline := time.Now().Add(5 * time.Second); s.EndedAt.IsZero(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never ended")
		}
		s, _ = p.st.Session(ctx, "s_gone")
	}
	if s.Outcome != protocol.OutcomeNeedsPerson || !strings.Contains(s.Reason, "could not be reached") {
		t.Errorf("the session ended %s: %s", s.Outcome, s.Reason)
	}
	down.Store(false)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if list, _ := p.st.Following(ctx); len(list) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session's record was never deleted")
		}
	}
	s, _ = p.st.Session(ctx, "s_gone")
	if events, _ := p.st.Events(ctx, "s_gone", 0); len(events) != 2 || s.Outcome != protocol.OutcomeDone {
		t.Errorf("once answered, the session kept %d events and ended %s: %s", len(events), s.Outcome, s.Reason)
	}
}

// TestTheSessionsAreListedNewestFirstUpToALimit checks that the list is
// the newest 200 sessions unless a limit is asked, which is at most 1000,
// each with its rows counted though they are not read; that ?workflow=
// lists that workflow's alone; and that a limit that is not a number from
// 1 is refused.
func TestTheSessionsAreListedNewestFirstUpToALimit(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	for i := range 205 {
		s := store.Session{ID: fmt.Sprintf("s_%03d", i), ComputerID: "c_1", Rows: []map[string]string{{"bank": "A"}, {"bank": "B"}}}
		if err := p.st.AddSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := p.st.EndSession(ctx, s.ID, protocol.OutcomeDone, "done"); err != nil {
			t.Fatal(err)
		}
	}
	_, got := do(t, srv, http.MethodGet, "/api/sessions", "")
	list := decode[[]session](t, got)
	if len(list) != 200 || list[0].ID != "s_204" || list[0].RowsTotal != 2 {
		t.Errorf("the list: %d sessions, the first %+v", len(list), list[0])
	}
	if _, got := do(t, srv, http.MethodGet, "/api/sessions?limit=3", ""); len(decode[[]session](t, got)) != 3 {
		t.Errorf("limit 3: %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/sessions?limit=5000", ""); len(decode[[]session](t, got)) != 205 {
		t.Errorf("limit 5000, kept to 1000: %d", len(decode[[]session](t, got)))
	}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_of_w", ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/sessions?workflow=w_1", ""); len(decode[[]session](t, got)) != 1 || !strings.Contains(got, "s_of_w") {
		t.Errorf("workflow w_1's sessions: %s", got)
	}
	for _, bad := range []string{"0", "-1", "many"} {
		if status, got := do(t, srv, http.MethodGet, "/api/sessions?limit="+bad, ""); status != http.StatusBadRequest {
			t.Errorf("limit %s: %d %s", bad, status, got)
		}
	}
}

// TestAPersonAnswersAnApproval checks that a person's approve or refuse
// of an action the session asked about goes to its computer, and is kept
// in the audit log as run.approve with the decision, never the person's
// words; that a decision the protocol does not know is refused before it
// is sent; and that an approval the session never asked for is not found.
func TestAPersonAnswersAnApproval(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	_, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow}))
	id := decode[session](t, got).ID
	path := "/api/sessions/" + id + "/answer"
	if status, got := do(t, srv, http.MethodPost, path, `{"id": "ap_1", "decision": "approve", "text": "the upload is the March file"}`); status != http.StatusOK {
		t.Errorf("approve: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, path, `{"id": "ap_1", "decision": "maybe"}`); status != http.StatusBadRequest {
		t.Errorf("maybe: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, path, `{"id": "ap_9", "decision": "refuse"}`); status != http.StatusNotFound {
		t.Errorf("an approval never asked: %d %s", status, got)
	}
	c.mu.Lock()
	answered := c.answered
	c.mu.Unlock()
	if len(answered) != 1 || answered[0].Decision != protocol.DecisionApprove || answered[0].Text != "the upload is the March file" {
		t.Errorf("the computer was answered %+v", answered)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, `"action":"run.approve","subject":"`+id+`","detail":"approve ap_1"`) || strings.Contains(got, "March") {
		t.Errorf("the audit log: %s", got)
	}
}

// unaudited is a store whose audit log cannot be written.
type unaudited struct{ keeper }

// AddAudit fails, as a database that refuses the write.
func (unaudited) AddAudit(context.Context, store.AuditEntry) error {
	return errors.New("the audit log is full")
}

// TestAnAnsweredRunStartedIsAnsweredStartedEvenIfNotAudited checks that a
// session played again with answers is answered 201 once it has started,
// even when the audit log cannot keep that it was answered: answered 500,
// a person would start it again and its rows would play twice. The audit
// log's failure is logged.
func TestAnAnsweredRunStartedIsAnsweredStartedEvenIfNotAudited(t *testing.T) {
	c := startCommHead(t, false, false)
	var logged lines
	p := newParts(t.Context(), unaudited{store.NewMemory()}, nil, log.New(&logged, "", 0))
	p.f.retry = 20 * time.Millisecond
	t.Cleanup(p.f.wait)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	wf := decode[workflow](t, got).ID
	_, got = do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": pc.ID, "workflow": wf, "mode": "as_recorded", "rows_csv": oneRow}))
	old := ended(t, srv, decode[session](t, got).ID).ID
	_, got = do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": operatorFiles(t)}))
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": pc.ID, "workflow": wf, "mode": "agent_steps_in",
		"agent": decode[agent](t, got).ID, "rows_csv": oneRow, "answers": []string{"Pick the CAD row."}, "answering": old}))
	if status != http.StatusCreated {
		t.Errorf("a run started, its answers not audited: %d %s", status, got)
	}
	if !strings.Contains(logged.after(t, "run.answer"), "audit log is full") {
		t.Error("the audit log's failure was not logged")
	}
}

// broken is a store that fails every read of a trigger or a computer,
// with an error naming the database's host and user, as a driver's does.
type broken struct{ keeper }

// Trigger fails as a database that cannot be reached.
func (broken) Trigger(context.Context, string) (triggers.Trigger, error) {
	return triggers.Trigger{}, errors.New("failed to connect to `user=console database=console`: 10.0.0.5:5432")
}

// GetComputer fails the same way.
func (broken) GetComputer(context.Context, string) (computers.Computer, error) {
	return computers.Computer{}, errors.New("failed to connect to `user=console database=console`: 10.0.0.5:5432")
}

// TestAFailureInsideTheConsoleIsLoggedNotAnswered checks that a failure of
// the Console's own, such as its database, is answered 500 with no detail,
// on the API and on the open trigger hook alike, the detail going to the
// log; and that a computer whose Comm Head cannot be reached is answered
// 502, saying so.
func TestAFailureInsideTheConsoleIsLoggedNotAnswered(t *testing.T) {
	var logged lines
	p := newParts(t.Context(), broken{store.NewMemory()}, nil, log.New(&logged, "", 0))
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/computers/c_1"},
		{http.MethodPost, "/hooks/triggers/trg_1"},
	} {
		status, got := do(t, srv, c.method, c.path, "{}")
		if status != http.StatusInternalServerError || strings.Contains(got, "10.0.0.5") || strings.Contains(got, "user=") {
			t.Errorf("%s %s: %d %s", c.method, c.path, status, got)
		}
	}
	if !strings.Contains(logged.after(t, "/hooks/triggers/trg_1"), "10.0.0.5") {
		t.Error("the failure's detail was not logged")
	}

	ok := testParts(t, nil)
	live := httptest.NewServer(routes(ok, "", fstest.MapFS{}))
	t.Cleanup(live.Close)
	pc := add(t, live, `{"name": "Off", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	if status, got := do(t, live, http.MethodPut, "/api/computers/"+pc.ID+"/settings", `{"screenshots": "off"}`); status != http.StatusBadGateway || !strings.Contains(got, "could not be reached") {
		t.Errorf("settings for a computer not reached: %d %s", status, got)
	}
}

// TestASessionWhoseComputerWasRemovedWaitsForAPerson checks that a
// session still running when its computer is removed (as when the removal
// came between its start and the check) ends needs_person, not failed:
// its computer may still be playing its rows, and played again they could
// be played twice.
func TestASessionWhoseComputerWasRemovedWaitsForAPerson(t *testing.T) {
	p := testParts(t, nil)
	ctx := t.Context()
	if err := p.st.AddSession(ctx, store.Session{ID: "s_orphan", ComputerID: "c_removed", Rows: []map[string]string{{"bank": "A"}}}); err != nil {
		t.Fatal(err)
	}
	p.f.start("s_orphan")
	var s store.Session
	for deadline := time.Now().Add(5 * time.Second); s.EndedAt.IsZero(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never ended")
		}
		s, _ = p.st.Session(ctx, "s_orphan")
	}
	if s.Outcome != protocol.OutcomeNeedsPerson || !strings.Contains(s.Reason, "removed") {
		t.Errorf("the session ended %s: %s", s.Outcome, s.Reason)
	}
}

// TestAComputerNotReachedIsAskedLessOften checks that once a session has
// been ended for its computer not being reached, the follower asks that
// computer again only now and then, not at its quick pace, and logs that
// it cannot reach it once, not at each try.
func TestAComputerNotReachedIsAskedLessOften(t *testing.T) {
	var asked atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close() // a computer turned off: no answer at all
	}))
	t.Cleanup(srv.Close)
	var logged lines
	p := newParts(t.Context(), store.NewMemory(), nil, log.New(&logged, "", 0))
	p.f.retry, p.f.unreached, p.f.slowRetry = 10*time.Millisecond, 50*time.Millisecond, time.Hour
	t.Cleanup(p.f.wait)
	ctx := t.Context()
	if err := p.st.PutComputer(ctx, computers.Computer{ID: "c_off", Name: "Off", Address: srv.URL, CertSHA256: pinOf(srv)}); err != nil {
		t.Fatal(err)
	}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_off", ComputerID: "c_off"}); err != nil {
		t.Fatal(err)
	}
	p.f.start("s_off")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := p.st.Session(ctx, "s_off"); !s.EndedAt.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session never ended")
		}
	}
	then := asked.Load()
	time.Sleep(300 * time.Millisecond) // thirty tries at the quick pace
	if more := asked.Load() - then; more > 2 {
		t.Errorf("the computer was asked %d more times after the session ended", more)
	}
	logged.mu.Lock()
	defer logged.mu.Unlock()
	if n := strings.Count(logged.buf.String(), "could not be reached"); n > 2 {
		t.Errorf("the log said the computer could not be reached %d times:\n%s", n, logged.buf.String())
	}
}

// TestARunThatNeedsAPersonIsNotified checks that once a run ends needing
// a person, the notification address is sent its workflow, computer and
// why, with a link to the run; and that a run done sends nothing, nor a
// trial of a recording's draft that failed, whose person is watching it.
func TestARunThatNeedsAPersonIsNotified(t *testing.T) {
	ends := map[string]protocol.Event{
		"s_wait": {ID: 1, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeNeedsPerson, Text: "1 of 2 rows done, 1 waiting for a person"},
		"s_done": {ID: 1, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone, Text: "every row done"},
		"s_try":  {ID: 1, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeFailed, Text: "1 of 2 rows failed"},
	}
	ch := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/sessions/"), "/events")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
			protocol.WriteEvent(w, ends[id])
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(ch.Close)
	var mu sync.Mutex
	var said []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Text string `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		said = append(said, m.Text)
		mu.Unlock()
	}))
	t.Cleanup(hook.Close)
	p := testParts(t, nil)
	n := newNotifier(hook.URL, "https://console.example.com", p.st, p.reg, p.lg)
	p.f.notify = n.ended
	ctx := t.Context()
	if err := p.st.PutComputer(ctx, computers.Computer{ID: "c_1", Name: "Bank AVD", Address: ch.URL, CertSHA256: pinOf(ch)}); err != nil {
		t.Fatal(err)
	}
	v, err := p.st.SaveWorkflow(ctx, store.WorkflowVersion{WorkflowID: "w_1", Version: 1, Name: "Bank accounts", File: banking})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_try", ComputerID: "c_1", WorkflowVersion: 1, TrialOf: "rec_1"}); err != nil {
		t.Fatal(err)
	}
	p.f.start("s_try")
	for _, id := range []string{"s_done", "s_wait"} {
		if err := p.st.AddSession(ctx, store.Session{ID: id, ComputerID: "c_1", WorkflowID: v.WorkflowID, WorkflowVersion: 1}); err != nil {
			t.Fatal(err)
		}
		p.f.start(id)
	}
	// Both are told of before they are forgotten; then every notification
	// sent has been taken once the notifier has none under way.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if list, _ := p.st.Following(ctx); len(list) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sessions were never forgotten")
		}
	}
	n.wait()
	mu.Lock()
	defer mu.Unlock()
	if len(said) != 1 || !strings.Contains(said[0], "Bank accounts") || !strings.Contains(said[0], "Bank AVD") ||
		!strings.Contains(said[0], "1 waiting for a person") || !strings.Contains(said[0], "https://console.example.com/#/sessions/s_wait") {
		t.Errorf("the notifications sent: %q", said)
	}
}

// TestAWorkflowThatNoLongerReadsSaysWhereAndHowToFixIt checks that a
// session of a saved workflow the format's rules now refuse, as one with a
// text YAML reads otherwise, is refused saying which step and to quote the
// value, not as a failure of the Console's own; and that a trigger reading
// it is told the same, as a workflow it cannot play.
func TestAWorkflowThatNoLongerReadsSaysWhereAndHowToFixIt(t *testing.T) {
	p := testParts(t, nil)
	ctx := t.Context()
	if err := p.st.PutComputer(ctx, computers.Computer{ID: "c_1", Name: "Bank AVD", Address: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(banking, "steps:\n", "steps:\n  - {id: code, action: Type the code., set: {window: Bank, role: textbox, name: Code, value: 012}}\n", 1)
	if _, err := p.st.SaveWorkflow(ctx, store.WorkflowVersion{WorkflowID: "w_1", Version: 1, Name: "Bank accounts", File: old}); err != nil {
		t.Fatal(err)
	}
	_, err := p.start(ctx, startRequest{Computer: "c_1", Workflow: "w_1", Version: 1})
	var bad *badRequest
	if !errors.As(err, &bad) || !strings.Contains(err.Error(), "(code)") || !strings.Contains(err.Error(), "put it in quotes") {
		t.Errorf("the start: %v", err)
	}
	_, err = dispatching{p: p}.Workflow(ctx, "w_1")
	if !errors.Is(err, triggers.ErrGone) || strings.Contains(err.Error(), "no longer kept") || !strings.Contains(err.Error(), "put it in quotes") {
		t.Errorf("the trigger's read: %v", err)
	}
}

// TestARowsFilesHeaderIsNamedAsTheRecordingNamedIt checks that a session's
// rows file whose header is written as a person writes it ("Bank",
// "Account Number") plays, each cell named as the recording named the
// columns; and that a header two of whose cells give one name is refused,
// naming them.
func TestARowsFilesHeaderIsNamedAsTheRecordingNamedIt(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID,
		"mode": "as_recorded", "rows_csv": "Bank,Account Number\nJP Morgan,4410003\n"}))
	if status != http.StatusCreated {
		t.Fatalf("started: %d %s", status, got)
	}
	ended(t, srv, decode[session](t, got).ID)
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took == nil || took.Rows[0]["bank"] != "JP Morgan" || took.Rows[0]["account_number"] != "4410003" {
		t.Errorf("the computer took %+v", took)
	}
	status, got = do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID,
		"mode": "as_recorded", "rows_csv": "Bank,bank\nJP Morgan,JP Morgan\n"}))
	if status != http.StatusBadRequest || !strings.Contains(got, `\"Bank\" and \"bank\"`) {
		t.Errorf("a header with two cells alike answered %d: %s", status, got)
	}
}
