// Tests for trying a recording's draft before it is saved: the trial
// played as a session on the recording's computer, kept apart from the
// runs, and shown on the recording.

package console

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// triedRecording is a recording as the Console answers it, with its
// trials.
type triedRecording struct {
	DraftVersion int  `json:"draft_version"`
	Tried        bool `json:"tried"`
	Draft        *struct {
		Text string `json:"text"`
	} `json:"draft"`
	Trials []struct {
		Session      string     `json:"session"`
		StartedAt    time.Time  `json:"started_at"`
		EndedAt      *time.Time `json:"ended_at"`
		Outcome      string     `json:"outcome"`
		Reason       string     `json:"reason"`
		RowsTotal    int        `json:"rows_total"`
		RowsDone     int        `json:"rows_done"`
		RowsFailed   int        `json:"rows_failed"`
		RowsWaiting  int        `json:"rows_waiting"`
		FailedStep   string     `json:"failed_step"`
		TriedVersion int        `json:"tried_version"`
	} `json:"trials"`
}

// trial is a trial's session as the Console answers it.
type trial struct {
	ID       string `json:"id"`
	Workflow string `json:"workflow"`
	TrialOf  string `json:"trial_of"`
}

// tried reads recording id until done says its trials are as wanted.
func tried(t *testing.T, srv *httptest.Server, id string, done func(triedRecording) bool) triedRecording {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
		if r := decode[triedRecording](t, got); done(r) {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("the recording's trials never got there:\n%s", got)
		}
	}
}

// bankRows are two rows for the recorded bank accounts workflow: the
// sample row, and a second with other values.
var bankRows = []map[string]string{
	{"account_name": "Payroll USD", "account_number": "4410003"},
	{"account_name": "Savings EUR", "account_number": "7720019"},
}

// recordedBank records the pretend bank accounts recording over two
// columns, the account number sealed, on c, and returns the Console and
// the recording's id, not yet stopped.
func recordedBank(t *testing.T, c *recordingCommHead) (*httptest.Server, string) {
	t.Helper()
	srv := startConsole(t, "")
	return srv, recordedBankOn(t, srv, c)
}

// recordedBankOn is recordedBank on the Console srv; it returns the
// recording's id.
func recordedBankOn(t *testing.T, srv *httptest.Server, c *recordingCommHead) string {
	t.Helper()
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	status, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{
		"computer": pc.ID, "name": "Bank accounts",
		"columns": []string{"account_name", "account_number"}, "sealed": []string{"account_number"},
		"sample": map[string]string{"account_name": "Payroll USD", "account_number": "4410003"},
	}))
	if status != http.StatusCreated {
		t.Fatalf("start a recording: %d %s", status, got)
	}
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	return id
}

// TestARecordingsDraftIsTriedBeforeItIsSaved checks that a stopped
// recording's draft, as it stands, plays on the recording's computer as a
// session of no saved workflow, its rows bound as a run's and its sealed
// cells never kept; that the trial is no run in the sessions' list unless
// trials are asked for; that the recording shows the trial with its rows
// counted, and says it is tried once every row is done; that while it
// runs its computer is held by a trial, not a chat; and that the try is in
// the audit log, with its session.
func TestARecordingsDraftIsTriedBeforeItIsSaved(t *testing.T) {
	c := startRecordingCommHead(t)
	c.played = []protocol.Event{{ID: 1, Kind: protocol.KindSessionStarted}} // it runs on until the test lets it end
	srv, id := recordedBank(t, c)
	try := body(t, map[string]any{"rows": bankRows})
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", try); status != http.StatusConflict || !strings.Contains(got, "stop") {
		t.Errorf("a try while it records: %d %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	before := tried(t, srv, id, func(r triedRecording) bool { return r.Draft != nil })
	if before.Tried || len(before.Trials) != 0 || before.DraftVersion != 1 {
		t.Errorf("before any trial: %+v", before)
	}
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", try)
	ses := decode[trial](t, got)
	if status != http.StatusCreated || ses.TrialOf != id || ses.Workflow != "" || !strings.HasPrefix(ses.ID, "s_") {
		t.Fatalf("the try: %d %s", status, got)
	}
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took == nil || took.Workflow == nil || took.Workflow.File != before.Draft.Text || len(took.Rows) != 2 ||
		took.Rows[1]["account_number"] != "7720019" || took.Agent.Model != "" {
		t.Fatalf("the computer took %+v", took)
	}
	if _, one := do(t, srv, http.MethodGet, "/api/sessions/"+ses.ID, ""); !strings.Contains(one, "Savings EUR") || strings.Contains(one, "7720019") || !strings.Contains(one, `"trial_of":"`+id+`"`) {
		t.Errorf("the trial's session: %s", one)
	}
	if _, list := do(t, srv, http.MethodGet, "/api/computers", ""); !strings.Contains(list, `"in_use":{"id":"`+ses.ID+`","chat":false,"trial_of":"`+id+`"`) {
		t.Errorf("the computer while its trial runs: %s", list)
	}
	if running := tried(t, srv, id, func(r triedRecording) bool { return len(r.Trials) == 1 }); running.Tried || running.Trials[0].EndedAt != nil {
		t.Errorf("the recording while its trial runs: %+v", running)
	}
	c.mu.Lock()
	c.played = append(c.played,
		protocol.Event{ID: 2, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
		protocol.Event{ID: 3, Kind: protocol.KindRowDone, Row: 2, Outcome: protocol.OutcomeDone},
		protocol.Event{ID: 4, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone, Text: "every row done"})
	c.mu.Unlock()
	after := tried(t, srv, id, func(r triedRecording) bool { return len(r.Trials) == 1 && r.Trials[0].EndedAt != nil })
	if tr := after.Trials[0]; !after.Tried || tr.Session != ses.ID || tr.Outcome != protocol.OutcomeDone || tr.RowsTotal != 2 || tr.RowsDone != 2 ||
		tr.RowsFailed != 0 || tr.FailedStep != "" || tr.TriedVersion != 1 || tr.StartedAt.IsZero() || tr.Reason != "every row done" {
		t.Errorf("the recording once tried: %+v", after)
	}
	if _, list := do(t, srv, http.MethodGet, "/api/sessions", ""); strings.Contains(list, ses.ID) {
		t.Errorf("the trial is listed as a run: %s", list)
	}
	if _, list := do(t, srv, http.MethodGet, "/api/sessions?trials=1", ""); !strings.Contains(list, ses.ID) {
		t.Errorf("the sessions with trials: %s", list)
	}
	if _, log := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(log, `"action":"recording.try","subject":"`+id+`","detail":"`+ses.ID+`"`) {
		t.Errorf("the audit log: %s", log)
	}
}

// TestATrialThatFailsSaysWhere checks that a trial whose step fails shows
// the step on the recording, which is then not tried; that a draft changed
// since a trial is not tried either, though that trial ended done, its
// version telling them apart; and that the next trial plays the draft as
// changed.
func TestATrialThatFailsSaysWhere(t *testing.T) {
	c := startRecordingCommHead(t)
	c.played = []protocol.Event{
		{ID: 1, Kind: protocol.KindSessionStarted},
		{ID: 2, Kind: protocol.KindStepFailed, Row: 2, Step: "click-search", Text: "no element matches"},
		{ID: 3, Kind: protocol.KindStepFailed, Row: 2, Step: "each-row", Text: "no element matches"},
		{ID: 4, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
		{ID: 5, Kind: protocol.KindRowDone, Row: 2, Outcome: protocol.OutcomeFailed, Text: "no element matches"},
		{ID: 6, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeFailed, Text: "1 of 2 rows failed"},
	}
	srv, id := recordedBank(t, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	tried(t, srv, id, func(r triedRecording) bool { return r.Draft != nil })
	try := body(t, map[string]any{"rows": bankRows})
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", try)
	failed := tried(t, srv, id, func(r triedRecording) bool { return len(r.Trials) == 1 && r.Trials[0].EndedAt != nil })
	if tr := failed.Trials[0]; failed.Tried || tr.Outcome != protocol.OutcomeFailed || tr.FailedStep != "click-search" || tr.RowsDone != 1 || tr.RowsFailed != 1 {
		t.Errorf("a trial that failed: %+v", failed)
	}

	c.mu.Lock()
	c.played = []protocol.Event{
		{ID: 1, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
		{ID: 2, Kind: protocol.KindRowDone, Row: 2, Outcome: protocol.OutcomeDone},
		{ID: 3, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone, Text: "every row done"},
	}
	c.mu.Unlock()
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", try)
	done := tried(t, srv, id, func(r triedRecording) bool { return len(r.Trials) == 2 && r.Trials[0].EndedAt != nil })
	if !done.Tried || done.Trials[0].Outcome != protocol.OutcomeDone || done.Trials[1].Outcome != protocol.OutcomeFailed {
		t.Errorf("tried again, the newest first: %+v", done)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "delete", "step": 2})); status != http.StatusOK {
		t.Fatalf("delete a step: %d %s", status, got)
	}
	changed := tried(t, srv, id, func(r triedRecording) bool { return r.DraftVersion == 2 })
	if changed.Tried || changed.Trials[0].TriedVersion != 1 {
		t.Errorf("the draft changed since its trial: %+v", changed)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", try)
	again := tried(t, srv, id, func(r triedRecording) bool { return len(r.Trials) == 3 && r.Trials[0].EndedAt != nil })
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if !again.Tried || again.Trials[0].TriedVersion != 2 || took.Workflow.File != changed.Draft.Text || took.Workflow.Version != 2 {
		t.Errorf("the changed draft tried: %+v, the computer took version %d", again, took.Workflow.Version)
	}
}

// TestATryIsChecked checks that a try is refused when it names a mode a
// trial does not have, an agent stepping in with none named, rows given
// two ways, rows the draft does not take, or a step to pause before that
// the draft does not have; when the recording has no draft; and when its
// computer is busy, as a run is. Nothing is sent for any but the last.
func TestATryIsChecked(t *testing.T) {
	c := startRecordingCommHead(t)
	srv, id := recordedBank(t, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	tried(t, srv, id, func(r triedRecording) bool { return r.Draft != nil })
	for name, b := range map[string]map[string]any{
		"a chat":              {"rows": bankRows, "mode": "chat"},
		"an agent not named":  {"rows": bankRows, "mode": "agent_steps_in"},
		"an agent for no one": {"rows": bankRows, "agent": "a_1"},
		"rows two ways":       {"rows": bankRows, "rows_csv": "account_name,account_number\nA,1\n"},
		"a column it has not": {"rows": []map[string]string{{"account_name": "A", "iban": "1"}}},
		"a step it has not":   {"rows": bankRows, "pause_at": []string{"click-nothing"}},
		"a field it has not":  {"rows": bankRows, "workflow": "w_1"},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", body(t, b)); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/rec_nothere/try", body(t, map[string]any{"rows": bankRows})); status != http.StatusNotFound {
		t.Errorf("a recording not there: %d %s", status, got)
	}
	c.mu.Lock()
	sent := c.took
	c.busy = true
	c.mu.Unlock()
	if sent != nil {
		t.Errorf("a refused try was sent to the computer: %+v", sent)
	}
	csv := body(t, map[string]any{"rows_csv": "Account Name,Account Number\nPayroll USD,4410003\n", "pause_at": []string{"click-search"}})
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", csv); status != http.StatusConflict || !strings.Contains(got, "busy") {
		t.Errorf("a try on a busy computer: %d %s", status, got)
	}
	if r := tried(t, srv, id, func(r triedRecording) bool { return true }); r.Tried {
		t.Errorf("a recording whose computer was busy says it is tried: %+v", r)
	}

	// A recording with no draft: a key pressed in nothing stops it.
	page := protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "textbox", Name: "Account Name"}
	broken := startRecordingCommHeadWith(t, []protocol.Event{
		{ID: 1, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedSet, Target: page, Matches: 1, Value: "Payroll USD"}},
		{ID: 2, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedPress, Target: protocol.Target{}, Value: "enter"}},
		{ID: 3, Kind: protocol.KindRecordingEnded},
	})
	pc := add(t, srv, body(t, map[string]string{"name": "Broken AVD", "address": broken.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	bad := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, bad, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	do(t, srv, http.MethodPost, "/api/recordings/"+bad+"/stop", "")
	recordingUntil(t, srv, bad, func(r liveRecordingAnswer) bool { return r.Stopped && r.Draft == nil })
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+bad+"/try", "{}"); status != http.StatusConflict || !strings.Contains(got, "draft") {
		t.Errorf("a try of a recording with no draft: %d %s", status, got)
	}
}

// TestWhatTheAgentDidInATrialIsPutIntoTheDraft checks that a trial whose
// agent got past a step shows, on the recording, the steps that would be
// put before that step, in words; that accepting it puts them into the
// recording's draft, which is then another version and not yet tried, and
// offers it no more; and that a session that is no trial of the
// recording, an event it has not, and the same fix again are refused. It
// is in the audit log.
func TestWhatTheAgentDidInATrialIsPutIntoTheDraft(t *testing.T) {
	on := func(name string) protocol.Target {
		return protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "button", Name: name}
	}
	c := startRecordingCommHead(t)
	c.played = []protocol.Event{
		{ID: 1, Kind: protocol.KindSessionStarted},
		{ID: 2, Kind: protocol.KindAgentDid, Row: 2, Step: "click-search", Did: []protocol.Captured{
			{Kind: protocol.CapturedClick, Target: on("Open filters"), Matches: 1},
			{Kind: protocol.CapturedClick, Target: on("Search"), Matches: 1},
		}},
		{ID: 3, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
		{ID: 4, Kind: protocol.KindRowDone, Row: 2, Outcome: protocol.OutcomeDone},
		{ID: 5, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone, Text: "every row done"},
	}
	srv, id := recordedBank(t, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	tried(t, srv, id, func(r triedRecording) bool { return r.Draft != nil })
	_, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", body(t, map[string]any{"rows": bankRows}))
	ses := decode[trial](t, got).ID
	type fixed struct {
		DraftVersion int  `json:"draft_version"`
		Tried        bool `json:"tried"`
		Steps        []struct {
			ID string `json:"id"`
		} `json:"steps"`
		Trials []struct {
			EndedAt *time.Time `json:"ended_at"`
			Fixes   []struct {
				Event int64    `json:"event"`
				Step  string   `json:"step"`
				Added []string `json:"added"`
			} `json:"fixes"`
		} `json:"trials"`
	}
	var offered fixed
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, got = do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
		if offered = decode[fixed](t, got); len(offered.Trials) == 1 && offered.Trials[0].EndedAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the trial never ended: %s", got)
		}
	}
	if f := offered.Trials[0].Fixes; !offered.Tried || len(f) != 1 || f[0].Event != 2 || f[0].Step != "click-search" ||
		len(f[0].Added) != 1 || f[0].Added[0] != `Click "Open filters".` {
		t.Fatalf("the trial's fixes: %s", got)
	}
	path := "/api/recordings/" + id + "/trials/"
	if status, got := do(t, srv, http.MethodPost, path+ses+"/accept", `{"event": 9}`); status != http.StatusBadRequest {
		t.Errorf("an event the trial has not: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, path+"s_nothere/accept", `{"event": 2}`); status != http.StatusNotFound {
		t.Errorf("a session not there: %d %s", status, got)
	}
	status, got := do(t, srv, http.MethodPost, path+ses+"/accept", `{"event": 2}`)
	put := decode[fixed](t, got)
	var ids []string
	for _, s := range put.Steps {
		ids = append(ids, s.ID)
	}
	if status != http.StatusOK || strings.Join(ids, " ") != "set-account-name click-open-filters click-search click-create" ||
		put.DraftVersion != 2 || put.Tried || len(put.Trials[0].Fixes) != 0 {
		t.Fatalf("the fix accepted: %d %v %s", status, ids, got)
	}
	if status, got := do(t, srv, http.MethodPost, path+ses+"/accept", `{"event": 2}`); status != http.StatusBadRequest {
		t.Errorf("the same fix again: %d %s", status, got)
	}
	if _, log := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(log, `"action":"recording.fix","subject":"`+id+`"`) {
		t.Errorf("the audit log: %s", log)
	}
}
