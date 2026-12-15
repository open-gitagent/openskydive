// The fixes runs suggest to a workflow: what the agent did when it stepped
// in for a step, listed with how many runs needed it, and saved as the
// workflow's next version once a person accepts it.

package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// fixRuns is how many of a workflow's newest sessions are read for the
	// fixes their agent's steps suggest.
	fixRuns = 30
	// foundRuns is how many of those are read for the steps found another
	// way: fewer, as every step_done of each is read to find them.
	foundRuns = 5
)

// fixView is a fix runs suggest, as the Console answers it: the step, the
// newest session that suggested it and the event of it that accepting
// names, and how many runs did. A fix of what the agent did (its
// agent_did event) has the steps it puts before the step, in words, and
// the values those put for every row; a fix of a step found another way
// (its step_done event) has none, and Renamed, how the step then finds
// its element, in words.
type fixView struct {
	Step    string   `json:"step"`
	Session string   `json:"session"`
	Event   int64    `json:"event"`
	Runs    int      `json:"runs"`
	Added   []string `json:"added"`
	Literal []string `json:"literal,omitempty"`
	Renamed string   `json:"renamed,omitempty"`
}

// listFixes answers GET /api/workflows/{id}/fixes: the fixes the workflow's
// newest sessions suggest to its newest version, each once, the most
// needed first; ?session= keeps those of one session.
func listFixes(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		newest, err := st.WorkflowVersion(r.Context(), id, 0)
		if err != nil {
			return err
		}
		runs, err := fixSessions(r, st, id)
		if err != nil {
			return err
		}
		ids := make([]string, len(runs))
		for i, s := range runs {
			ids[i] = s.ID
		}
		events, err := st.EventsOfKindIn(r.Context(), ids, protocol.KindAgentDid)
		if err != nil {
			return err
		}
		fixes := []fixView{}
		for _, head := range runs {
			did := didIn(events[head.ID])
			if len(did) == 0 {
				continue
			}
			s, err := st.Session(r.Context(), head.ID) // with its rows, which a fix reads
			if err != nil {
				return err
			}
			for _, e := range did {
				f, err := recordings.Heal(newest.File, e.Step, e.Did, e.Row, rowOf(s, e.Row))
				if err != nil {
					continue // a fix the newest version no longer takes, or that changes nothing
				}
				v := fixViewOf(f, s.ID, e.ID)
				if i := slices.IndexFunc(fixes, func(o fixView) bool { return sameFix(o, v) }); i >= 0 {
					fixes[i].Runs++
					continue
				}
				fixes = append(fixes, v)
			}
		}
		found, err := st.EventsOfKindIn(r.Context(), ids[:min(len(ids), foundRuns)], protocol.KindStepDone)
		if err != nil {
			return err
		}
		for _, head := range runs[:min(len(runs), foundRuns)] {
			var mine []fixView // this run's, each counted once however many rows found it so
			for _, e := range foundIn(found[head.ID]) {
				f, err := recordings.FoundBy(newest.File, e.Step, wayOf(e.Text))
				if err != nil || !changes(newest.File, f) {
					continue // a way that names no element, or one the newest version names it by already
				}
				v := fixViewOf(f, head.ID, e.ID)
				if slices.ContainsFunc(mine, func(o fixView) bool { return sameFix(o, v) }) {
					continue
				}
				mine = append(mine, v)
				if i := slices.IndexFunc(fixes, func(o fixView) bool { return sameFix(o, v) }); i >= 0 {
					fixes[i].Runs++
					continue
				}
				fixes = append(fixes, v)
			}
		}
		slices.SortStableFunc(fixes, func(a, b fixView) int { return b.Runs - a.Runs })
		answer(w, http.StatusOK, fixes)
		return nil
	}
}

// fixSessions are the sessions whose fixes to workflow id a list reads:
// its fixRuns newest, read without their rows, or the one ?session= names
// when it played the workflow.
func fixSessions(r *http.Request, st keeper, id string) ([]store.Session, error) {
	only := r.URL.Query().Get("session")
	if only == "" {
		return st.NewestSessions(r.Context(), id, false, fixRuns)
	}
	s, err := st.Session(r.Context(), only)
	if errors.Is(err, store.ErrNotFound) || err == nil && s.WorkflowID != id {
		return nil, nil
	}
	return []store.Session{s}, err
}

// acceptFix answers POST /api/workflows/{id}/fixes: the fix a session's
// agent_did event suggests, from {"session", "event", "from"}, as the list
// showed it, made to version from and saved as the next version (409 when
// someone saved one since).
func acceptFix(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			Session string `json:"session"`
			Event   int64  `json:"event"`
			From    int    `json:"from"`
		}
		if err := readBody(w, r, &body); err != nil {
			return err
		}
		if body.From < 1 {
			return &badRequest{fmt.Errorf("from is %d: give the version the fix is made to", body.From)}
		}
		id := r.PathValue("id")
		s, err := st.Session(r.Context(), body.Session)
		if err != nil {
			return err
		}
		if s.WorkflowID != id {
			return &badRequest{fmt.Errorf("session %s did not play workflow %s", s.ID, id)}
		}
		did, err := agentDid(r, st, s.ID)
		if err != nil {
			return err
		}
		v, err := st.WorkflowVersion(r.Context(), id, body.From)
		if err != nil {
			return err
		}
		var f recordings.Fix
		if i := slices.IndexFunc(did, func(e protocol.Event) bool { return e.ID == body.Event }); i >= 0 {
			f, err = recordings.Heal(v.File, did[i].Step, did[i].Did, did[i].Row, rowOf(s, did[i].Row))
		} else {
			f, err = foundFix(r, st, s.ID, body.Event, v.File)
		}
		if err != nil {
			return &badRequest{err}
		}
		return keepWorkflow(w, r, st, id, body.From+1, f.Text)
	}
}

// foundFix is the fix session's step_done event numbered event suggests
// to the workflow in file: the step it found another way named by that
// way. It is none for an event the session has not, one whose step was
// found as written, and a fix that changes nothing.
func foundFix(r *http.Request, st keeper, session string, event int64, file string) (recordings.Fix, error) {
	events, err := st.EventsOfKind(r.Context(), session, protocol.KindStepDone)
	if err != nil {
		return recordings.Fix{}, err
	}
	found := foundIn(events)
	i := slices.IndexFunc(found, func(e protocol.Event) bool { return e.ID == event })
	if i < 0 {
		return recordings.Fix{}, fmt.Errorf("session %s has no event %d of what the agent did, or of a step found another way", session, event)
	}
	f, err := recordings.FoundBy(file, found[i].Step, wayOf(found[i].Text))
	switch {
	case err != nil:
		return recordings.Fix{}, err
	case !changes(file, f):
		return recordings.Fix{}, fmt.Errorf("step %s finds its element so already", f.Step)
	}
	return f, nil
}

// foundIn are the step_done events among events whose step the runner
// found another way than its role and name (protocol.FoundBy), read.
func foundIn(events []store.Event) []protocol.Event {
	var out []protocol.Event
	for _, e := range events {
		var pe protocol.Event
		if e.Kind == protocol.KindStepDone && json.Unmarshal(e.Raw, &pe) == nil && strings.HasPrefix(pe.Text, protocol.FoundBy) {
			out = append(out, pe)
		}
	}
	return out
}

// wayOf is the way a step_done's text says its step was found by: the
// word after protocol.FoundBy, such as "label".
func wayOf(text string) string {
	way, _, _ := strings.Cut(strings.TrimPrefix(text, protocol.FoundBy), ";")
	return strings.TrimSpace(way)
}

// changes reports whether fix f's file is another workflow than file,
// both written the same way, so a hand-written file's layout is no
// change.
func changes(file string, f recordings.Fix) bool {
	w, err := workflows.Parse([]byte(file))
	if err != nil {
		return true
	}
	as, err := workflows.Marshal(w)
	return err != nil || string(as) != f.Text
}

// agentDid are the agent_did events of session id, in order.
func agentDid(r *http.Request, st keeper, id string) ([]protocol.Event, error) {
	events, err := st.EventsOfKind(r.Context(), id, protocol.KindAgentDid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return didIn(events), nil
}

// didIn are the agent_did events among events that say what the agent
// did, read.
func didIn(events []store.Event) []protocol.Event {
	out := make([]protocol.Event, 0, len(events))
	for _, e := range events {
		var pe protocol.Event
		if json.Unmarshal(e.Raw, &pe) == nil && len(pe.Did) > 0 {
			out = append(out, pe)
		}
	}
	return out
}

// fixViewOf is fix f, which event of session suggested, as the Console
// answers it.
func fixViewOf(f recordings.Fix, session string, event int64) fixView {
	v := fixView{Step: f.Step, Session: session, Event: event, Runs: 1, Added: []string{}, Literal: f.Literal, Renamed: f.Renamed}
	for _, s := range f.Added {
		v.Added = append(v.Added, s.Action)
	}
	return v
}

// sameFix reports whether two fixes change the workflow alike.
func sameFix(a, b fixView) bool {
	return a.Step == b.Step && a.Renamed == b.Renamed && slices.Equal(a.Added, b.Added) && slices.Equal(a.Literal, b.Literal)
}

// rowOf is the plain cells of session s's row, counted from 1, as kept;
// nil for a step in no row, or a row not kept.
func rowOf(s store.Session, row int) map[string]string {
	if row < 1 || row > len(s.Rows) {
		return nil
	}
	return s.Rows[row-1]
}
