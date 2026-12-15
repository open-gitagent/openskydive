// Trying a recording's draft before it is saved: POST
// /api/recordings/{id}/try plays the draft as it stands on the
// recording's computer, as a session, and the recording shows its trials.

package console

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
	"github.com/open-gitagent/openskydive/internal/store"
)

// trialsShown is how many of a recording's trials its view gives, the
// newest.
const trialsShown = 20

// errNotTried is the error of a recording whose draft cannot be tried as
// it stands: still recording, or with no draft.
var errNotTried = errors.New("the recording cannot be tried")

// trialView is one trial of a recording's draft, as the Console answers
// it: its session, how it ended, its rows counted, the first step that
// failed, "" for none, and which version of the draft it played.
type trialView struct {
	Session      string     `json:"session"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Outcome      string     `json:"outcome"`
	Reason       string     `json:"reason"`
	RowsTotal    int        `json:"rows_total"`
	RowsDone     int        `json:"rows_done"`
	RowsFailed   int        `json:"rows_failed"`
	RowsWaiting  int        `json:"rows_waiting"`
	FailedStep   string     `json:"failed_step"`
	TriedVersion int        `json:"tried_version"`
	// How it was played (its agent's id in Agent), the rows it was given,
	// a sealed cell as ••••, how each row ended, and how many steps the
	// agent took over.
	playedHow
	Agent      string              `json:"agent,omitempty"`
	Rows       []map[string]string `json:"rows"`
	RowResults []rowResult         `json:"row_results"`
	AgentSteps int                 `json:"agent_steps"`
	// Fixes are what its agent did to get past a step, as the draft, as
	// it now stands, could take it: none for a trial played as recorded.
	Fixes []trialFix `json:"fixes,omitempty"`
}

// trialFix is what a trial's agent did for a step, as a fix of the
// recording's draft: its agent_did event, which accepting it names, the
// step, and the steps it would put before the step, in words, with the
// values those put for every row (none the row gave).
type trialFix struct {
	Event   int64    `json:"event"`
	Step    string   `json:"step"`
	Added   []string `json:"added"`
	Literal []string `json:"literal,omitempty"`
}

// tryRecording answers POST /api/recordings/{id}/try: the stopped
// recording's draft, as it stands after any change made in review, played
// on the recording's computer as a session of no saved workflow, 201 with
// the session, its trial_of the recording. The body is {"rows" or
// "rows_csv", "mode" (as_recorded when left out, or agent_steps_in with
// "agent"), "pause_at"}; the rows bind as a run's, their sealed cells
// never kept.
//
// 409 while it records or with no draft, saying which, and when its
// computer is busy, as a run. A trial really does the task on the
// computer; the page says so.
func tryRecording(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := p.recs.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		var body struct {
			Rows    []map[string]string `json:"rows"`
			RowsCSV string              `json:"rows_csv"`
			Mode    string              `json:"mode"`
			Agent   string              `json:"agent"`
			PauseAt []string            `json:"pause_at"`
		}
		if err := readBodyUpTo(w, r, &body, protocol.MaxSession); err != nil {
			return err
		}
		switch mode := cmp.Or(body.Mode, modeAsRecorded); {
		case mode != modeAsRecorded && mode != modeAgentStepsIn:
			return &badRequest{fmt.Errorf("mode %q: give %s (no agent) or %s", body.Mode, modeAsRecorded, modeAgentStepsIn)}
		case mode == modeAsRecorded && body.Agent != "":
			return &badRequest{errors.New("a trial played as recorded has no agent: leave agent out")}
		case mode == modeAgentStepsIn && body.Agent == "":
			return &badRequest{errors.New("an agent steps in: name the agent")}
		case len(body.Rows) > 0 && body.RowsCSV != "":
			return &badRequest{errors.New("give rows or rows_csv, not both")}
		}
		rows := body.Rows
		if body.RowsCSV != "" {
			if rows, err = rowsFromCSV(body.RowsCSV); err != nil {
				return &badRequest{err}
			}
		}
		rec.mu.Lock()
		stopped, draft, version, problem := rec.stopped, rec.draft, rec.version, rec.problem
		rec.mu.Unlock()
		switch {
		case !stopped:
			return fmt.Errorf("%w: it is still recording: stop it first", errNotTried)
		case draft == nil:
			return fmt.Errorf("%w: it has no draft: %s", errNotTried, problem)
		}
		s, err := p.start(r.Context(), startRequest{Computer: rec.computer, Trial: rec.id, File: draft.Text, FileVersion: version,
			Rows: rows, Agent: body.Agent, PauseAt: body.PauseAt})
		if err != nil {
			return err
		}
		answer(w, http.StatusCreated, sessionViewOf(s))
		return nil
	}
}

// answer answers status with recording rec as the Console answers it,
// with its trials once it has stopped.
func (h *recordingsHeld) answer(w http.ResponseWriter, r *http.Request, status int, rec *recorded) error {
	v := rec.view()
	if v.Stopped {
		sessions, err := h.st.Trials(r.Context(), rec.id, trialsShown)
		if err != nil {
			return err
		}
		ids := make([]string, len(sessions))
		for i, s := range sessions {
			ids[i] = s.ID
		}
		events, err := h.st.EventsOfKindIn(r.Context(), ids, protocol.KindRowDone, protocol.KindStepFailed, protocol.KindAgentDid,
			protocol.KindStepDone, protocol.KindStepHanded)
		if err != nil {
			return err
		}
		sealed := v.Sealed
		for _, head := range sessions {
			s, err := h.st.Session(r.Context(), head.ID) // with its rows, which a list of sessions leaves out
			if err != nil {
				return err
			}
			t := trialViewOf(s, events[s.ID])
			if t.playedHow, err = howPlayed(r.Context(), h.st, s); err != nil {
				return err
			}
			t.Agent, t.Rows, t.RowResults, t.AgentSteps = s.AgentID, shownRows(s.Rows, sealed), rowResultsIn(events[s.ID]), handedSteps(events[s.ID])
			if did := didIn(events[s.ID]); len(did) > 0 && v.Draft != nil {
				if t.Fixes, err = h.trialFixes(r, s.ID, did, v.Draft.Text); err != nil {
					return err
				}
			}
			v.Trials = append(v.Trials, t)
		}
		v.Tried = len(v.Trials) > 0 && passed(v.Trials[0]) && v.Trials[0].TriedVersion == v.DraftVersion
	}
	answer(w, status, v)
	return nil
}

// trialFixes are the fixes what the agent did in trial session, its
// agent_did events did, makes of the recording's draft, whose file is
// file: each one recordings.Heal makes, as for a saved workflow; what it
// cannot make a sure fix of is left out.
func (h *recordingsHeld) trialFixes(r *http.Request, session string, did []protocol.Event, file string) ([]trialFix, error) {
	s, err := h.st.Session(r.Context(), session) // with its rows, which a fix reads
	if err != nil {
		return nil, err
	}
	var fixes []trialFix
	for _, e := range did {
		f, err := recordings.Heal(file, e.Step, e.Did, e.Row, rowOf(s, e.Row))
		if err != nil {
			continue
		}
		fix := trialFix{Event: e.ID, Step: f.Step, Added: []string{}, Literal: f.Literal}
		for _, a := range f.Added {
			fix.Added = append(fix.Added, a.Action)
		}
		fixes = append(fixes, fix)
	}
	return fixes, nil
}

// acceptTrialFix answers POST
// /api/recordings/{id}/trials/{session}/accept: what the trial's agent
// did for a step, its agent_did event {"event"}, is put into the
// recording's draft as steps just before that step, under the rules a
// saved workflow's fix keeps (recordings.Mend); 200 with the recording,
// its draft another version, to be tried again. 400 for a session that is
// no trial of the recording, an event it has not, or a fix the draft
// cannot take.
func acceptTrialFix(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		var body struct {
			Event int64 `json:"event"`
		}
		if err := readBody(w, r, &body); err != nil {
			return err
		}
		s, err := h.st.Session(r.Context(), r.PathValue("session"))
		if err != nil {
			return err
		}
		if s.TrialOf != rec.id {
			return &badRequest{fmt.Errorf("session %s is no trial of recording %s", s.ID, rec.id)}
		}
		did, err := agentDid(r, h.st, s.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(did, func(e protocol.Event) bool { return e.ID == body.Event })
		if i < 0 {
			return &badRequest{fmt.Errorf("trial %s has no event %d of what the agent did", s.ID, body.Event)}
		}
		rec.mu.Lock()
		_, err = rec.apply(change{Mend: &mend{Step: did[i].Step, Did: did[i].Did, Row: did[i].Row, Cells: rowOf(s, did[i].Row)}})
		rec.mu.Unlock()
		if err != nil {
			return &badRequest{err}
		}
		h.keep(r.Context(), rec)
		return h.answer(w, r, http.StatusOK, rec)
	}
}

// trialViewOf is session s, a trial, as the Console answers it, from
// events, its row_done and step_failed events: the first step that failed
// is the innermost, as a step inside an if or a row fails before it.
func trialViewOf(s store.Session, events []store.Event) trialView {
	run := rowsCounted(s, events)
	t := trialView{Session: s.ID, StartedAt: s.StartedAt, EndedAt: run.EndedAt, Outcome: s.Outcome, Reason: s.Reason,
		RowsTotal: run.RowsTotal, RowsDone: run.RowsDone, RowsFailed: run.RowsFailed, RowsWaiting: run.RowsWaiting, TriedVersion: s.WorkflowVersion}
	for _, e := range events {
		var failed protocol.Event
		if e.Kind == protocol.KindStepFailed && json.Unmarshal(e.Raw, &failed) == nil {
			t.FailedStep = failed.Step
			break
		}
	}
	return t
}

// passed reports whether trial t ended done with every row done.
func passed(t trialView) bool {
	return t.EndedAt != nil && t.Outcome == protocol.OutcomeDone && t.RowsDone == t.RowsTotal
}
