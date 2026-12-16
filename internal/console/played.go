// How a run was played, for a person watching it or comparing a
// recording's trials: with or without an agent, the rows it was given,
// sealed cells hidden, and how each row ended.

package console

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// sealedShown is how a sealed cell shows among a run's rows: the
	// session never kept its value.
	sealedShown = "••••"
	// putAgain starts the part of a step_done's text that names the fields
	// a submit put again, as they read otherwise just before it.
	putAgain = "put again: "
)

// rowResult is how one row of a run ended: its outcome, the step it ended
// at and why, "" for a row done; and the fields its submit put again.
type rowResult struct {
	Row      int      `json:"row"`
	Outcome  string   `json:"outcome"`
	Step     string   `json:"step"`
	Reason   string   `json:"reason"`
	Repaired []string `json:"repaired"`
}

// playedHow is how a run was played: as recorded, or with an agent
// stepping in and which, in which harness.
type playedHow struct {
	Mode      string `json:"mode,omitempty"`
	AgentName string `json:"agent_name,omitempty"`
	Harness   string `json:"harness,omitempty"`
}

// howPlayed is how session s was played: a workflow's session or a trial
// played as recorded, or with its agent stepping in, named as its saved
// version names it. A chat has no mode, only its agent and harness: the
// page sends a live agent what a person says as sound.
func howPlayed(ctx context.Context, st keeper, s store.Session) (playedHow, error) {
	chat := s.WorkflowID == "" && s.TrialOf == ""
	switch {
	case s.AgentID == "" && chat:
		return playedHow{}, nil
	case s.AgentID == "":
		return playedHow{Mode: modeAsRecorded}, nil
	}
	how := playedHow{Mode: modeAgentStepsIn}
	if chat {
		how.Mode = ""
	}
	a, err := st.AgentVersion(ctx, s.AgentID, s.AgentVersion)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return how, nil // an agent since removed: its id says which
	case err != nil:
		return how, err
	}
	how.AgentName, how.Harness = a.Name, cmpHarness(a.Harness)
	return how, nil
}

// cmpHarness is a saved version's harness, gitagent when it names none.
func cmpHarness(h string) string {
	if h == "" {
		return protocol.HarnessGitagent
	}
	return h
}

// shownRows are rows, a session's plain cells, with each of sealed, a
// sealed column, as sealedShown: the session never kept its value.
func shownRows(rows []map[string]string, sealed []string) []map[string]string {
	out := make([]map[string]string, len(rows))
	for i, row := range rows {
		shown := map[string]string{}
		for c, v := range row {
			shown[c] = v
		}
		for _, c := range sealed {
			shown[c] = sealedShown
		}
		out[i] = shown
	}
	return out
}

// rowResultsIn are how each row of a run ended, from events, its
// row_done, step_failed and step_done events: a failed row's step is the
// first step of it that failed, the innermost, as a step inside a row
// fails before the row; its fields put again are those its steps' words
// say ("put again: Date of Birth").
func rowResultsIn(events []store.Event) []rowResult {
	var out []rowResult
	failedAt := map[int]string{}
	repaired := map[int][]string{}
	for _, e := range events {
		var pe protocol.Event
		if json.Unmarshal(e.Raw, &pe) != nil {
			continue
		}
		switch e.Kind {
		case protocol.KindStepFailed:
			if _, ok := failedAt[pe.Row]; !ok {
				failedAt[pe.Row] = pe.Step
			}
		case protocol.KindStepDone:
			for _, part := range strings.Split(pe.Text, "; ") {
				if fields, ok := strings.CutPrefix(part, putAgain); ok {
					for _, f := range strings.Split(fields, ", ") {
						if f = strings.TrimSpace(f); f != "" && !slices.Contains(repaired[pe.Row], f) {
							repaired[pe.Row] = append(repaired[pe.Row], f)
						}
					}
				}
			}
		case protocol.KindRowDone:
			r := rowResult{Row: pe.Row, Outcome: pe.Outcome, Step: pe.Step, Repaired: []string{}}
			if pe.Outcome != protocol.OutcomeDone {
				r.Reason = pe.Text
				if r.Step == "" {
					r.Step = failedAt[pe.Row]
				}
			}
			out = append(out, r)
		}
	}
	for i := range out {
		if put := repaired[out[i].Row]; put != nil {
			out[i].Repaired = put
		}
	}
	return out
}

// handedSteps is how many steps an agent took over, from events, their
// step_handed events.
func handedSteps(events []store.Event) int {
	n := 0
	for _, e := range events {
		if e.Kind == protocol.KindStepHanded {
			n++
		}
	}
	return n
}

// sealedOf are the sealed columns of the workflow session s played: its
// saved version's, or, for a trial, its recording's; none for a chat or
// a workflow that cannot be read now.
func (p parts) sealedOf(ctx context.Context, s store.Session) ([]string, error) {
	switch {
	case s.TrialOf != "":
		rec, err := p.recs.get(ctx, s.TrialOf)
		if errors.Is(err, errNoRecording) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return rec.rec.Sealed(), nil
	case s.WorkflowID != "":
		v, err := p.st.WorkflowVersion(ctx, s.WorkflowID, s.WorkflowVersion)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		wf, err := workflows.Parse([]byte(v.File))
		if err != nil || wf.RowsInput() == nil {
			return nil, nil
		}
		return wf.RowsInput().SealedColumns, nil
	}
	return nil, nil
}
