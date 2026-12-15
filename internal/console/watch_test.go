// Tests for what a person watching a run or comparing trials reads: how
// each was played, the rows it was given, sealed cells hidden, and how
// each row ended; and the computer's screen while it plays.

package console

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// playedTrial is a trial as the recording's view gives it, with how it
// was played.
type playedTrial struct {
	Session    string              `json:"session"`
	Mode       string              `json:"mode"`
	Agent      string              `json:"agent"`
	AgentName  string              `json:"agent_name"`
	Harness    string              `json:"harness"`
	Rows       []map[string]string `json:"rows"`
	RowResults []rowResult         `json:"row_results"`
	AgentSteps int                 `json:"agent_steps"`
	EndedAt    *time.Time          `json:"ended_at"`
}

// playedEvents are a trial of the bank recording over two rows with an
// agent: row 1 done, its submit's field put again and its search found
// by its label; the agent taking over a step of row 2, which then fails.
var playedEvents = []protocol.Event{
	{ID: 1, Kind: protocol.KindSessionStarted},
	{ID: 2, Kind: protocol.KindStepDone, Row: 1, Step: "click-search", Text: protocol.FoundBy + "label; put again: Account Name, Notes"},
	{ID: 3, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone},
	{ID: 4, Kind: protocol.KindStepHanded, Row: 2, Step: "click-search", Text: "no element matches"},
	{ID: 5, Kind: protocol.KindStepFailed, Row: 2, Step: "click-search", Text: "the agent could not do the step: no Search button"},
	{ID: 6, Kind: protocol.KindStepFailed, Row: 2, Step: "each-row", Text: "the agent could not do the step: no Search button"},
	{ID: 7, Kind: protocol.KindRowDone, Row: 2, Outcome: protocol.OutcomeFailed, Text: "the agent could not do the step: no Search button"},
	{ID: 8, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeFailed, Text: "1 of 2 rows failed"},
}

// TestATrialSaysHowItWasPlayedAndWithWhat checks that each trial on the
// recording says it was played with an agent stepping in, which agent and
// harness; the rows it was given, a sealed cell as •••• and never its
// value; how each row ended, at which step and why, and which fields its
// submit put again; and how many steps the agent took over. The run's
// own page reads the same rows and results.
func TestATrialSaysHowItWasPlayedAndWithWhat(t *testing.T) {
	c := startRecordingCommHead(t)
	c.played = playedEvents
	srv, id := recordedBank(t, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	tried(t, srv, id, func(r triedRecording) bool { return r.Draft != nil })
	_, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "harness": "own", "files": operatorFiles(t)}))
	a := decode[agent](t, got)
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/try", body(t, map[string]any{"rows": bankRows, "mode": "agent_steps_in", "agent": a.ID}))
	if status != http.StatusCreated {
		t.Fatalf("the try: %d %s", status, got)
	}
	ses := decode[trial](t, got).ID
	var tr playedTrial
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, got = do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
		v := decode[struct {
			Trials []playedTrial `json:"trials"`
		}](t, got)
		if len(v.Trials) == 1 && v.Trials[0].EndedAt != nil {
			tr = v.Trials[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the trial never ended: %s", got)
		}
	}
	if tr.Mode != "agent_steps_in" || tr.Agent != a.ID || tr.AgentName != a.Name || tr.Harness != "own" || tr.AgentSteps != 1 {
		t.Errorf("how the trial was played: %+v", tr)
	}
	if len(tr.Rows) != 2 || tr.Rows[0]["account_name"] != "Payroll USD" || tr.Rows[0]["account_number"] != "••••" ||
		tr.Rows[1]["account_name"] != "Savings EUR" || tr.Rows[1]["account_number"] != "••••" {
		t.Errorf("the trial's rows: %+v", tr.Rows)
	}
	if strings.Contains(got, "4410003") || strings.Contains(got, "7720019") {
		t.Errorf("a sealed value is in the recording's view: %s", got)
	}
	want := []rowResult{
		{Row: 1, Outcome: "done", Repaired: []string{"Account Name", "Notes"}},
		{Row: 2, Outcome: "failed", Step: "click-search", Reason: "the agent could not do the step: no Search button", Repaired: []string{}},
	}
	if len(tr.RowResults) != 2 || !sameResult(tr.RowResults[0], want[0]) || !sameResult(tr.RowResults[1], want[1]) {
		t.Errorf("the rows' results: %+v", tr.RowResults)
	}
	_, one := do(t, srv, http.MethodGet, "/api/sessions/"+ses, "")
	run := decode[struct {
		Rows       []map[string]string `json:"rows"`
		RowResults []rowResult         `json:"row_results"`
		Mode       string              `json:"mode"`
		AgentName  string              `json:"agent_name"`
		Harness    string              `json:"harness"`
	}](t, one)
	if len(run.Rows) != 2 || run.Rows[1]["account_number"] != "••••" || len(run.RowResults) != 2 || !sameResult(run.RowResults[0], want[0]) ||
		run.Mode != "agent_steps_in" || run.AgentName != a.Name || run.Harness != "own" {
		t.Errorf("the run's page: %s", one)
	}
}

// sameResult reports whether two rows' results are alike.
func sameResult(a, b rowResult) bool {
	return a.Row == b.Row && a.Outcome == b.Outcome && a.Step == b.Step && a.Reason == b.Reason &&
		strings.Join(a.Repaired, "|") == strings.Join(b.Repaired, "|")
}

// TestARunsScreenIsWatchedWhileItPlays checks that a computer's screen is
// shown while a run plays on it, and that a computer whose screenshots are
// turned off says so plainly, 409, rather than that its Comm Head failed.
func TestARunsScreenIsWatchedWhileItPlays(t *testing.T) {
	head := startCommHead(t, false, false)
	head.mu.Lock()
	head.endless = true
	head.mu.Unlock()
	srv, computerID, workflowID := startWith(t, head)
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": computerID, "workflow": workflowID, "mode": "as_recorded", "rows_csv": oneRow})); status != http.StatusCreated {
		t.Fatalf("start: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodGet, "/api/computers/"+computerID+"/screen", ""); status != http.StatusOK || !strings.HasPrefix(got, "\x89PNG") {
		t.Errorf("the screen while a run plays: %d %.40q", status, got)
	}
	head.mu.Lock()
	head.noShots = true
	head.mu.Unlock()
	status, got := do(t, srv, http.MethodGet, "/api/computers/"+computerID+"/screen", "")
	if status != http.StatusConflict || !strings.Contains(got, "screenshots are turned off") || strings.Contains(got, "refused") {
		t.Errorf("a screen with screenshots off: %d %s", status, got)
	}
}
