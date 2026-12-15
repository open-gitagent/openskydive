// Recordings kept in the store: each change to a recording kept in order,
// with no sealed value, so a Console that starts again, or that let the
// recording go from its memory, makes it again as it was; and the routes
// that list and remove them.

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
	"github.com/open-gitagent/openskydive/internal/store"
)

const (
	// keepEvery is how often a recording that records is kept, at most:
	// its actions come many a second.
	keepEvery = time.Second
	// recordingsShown is how many recordings the list gives unless asked
	// for another number, the newest.
	recordingsShown = 200
	// restartedWhy is why a recording the Console left recording, as it
	// stopped, is stopped.
	restartedWhy = "the Console restarted while it recorded: its steps up to then are kept"
)

// errStillRecording is the error of a recording that cannot be removed
// while it records.
var errStillRecording = errors.New("the recording is still recording: stop it first")

// change is one change made to a recording, as it is kept: an action
// captured, a control of the panel or the review, a suggestion accepted,
// an agent's operations, an undo of one, or a trial's fix put in. Applied
// again in order to a recording made from the same start (on), it gives
// the same recording.
type change struct {
	Captured *protocol.Captured `json:"captured,omitempty"`
	Mark     *recordings.Mark   `json:"mark,omitempty"`
	Accept   string             `json:"accept,omitempty"`
	Rewrite  []recordings.Op    `json:"rewrite,omitempty"`
	Undo     int                `json:"undo,omitempty"`
	Mend     *mend              `json:"mend,omitempty"`
}

// mend is a trial's fix put into a recording: the step, what the agent
// did, the row it did it in and that row's plain cells.
type mend struct {
	Step  string              `json:"step"`
	Did   []protocol.Captured `json:"did"`
	Row   int                 `json:"row"`
	Cells map[string]string   `json:"cells,omitempty"`
}

// on makes change c to recording r, and gives what an agent's operations
// came to, nil for any other change.
func (c change) on(r *recordings.Recording) ([]recordings.Applied, error) {
	switch {
	case c.Captured != nil:
		r.Add(*c.Captured)
	case c.Mark != nil:
		return nil, r.Mark(*c.Mark)
	case c.Accept != "":
		return nil, r.Accept(c.Accept)
	case c.Rewrite != nil:
		return r.Rewrite(c.Rewrite)
	case c.Undo != 0:
		return nil, r.Undo(c.Undo)
	case c.Mend != nil:
		_, err := r.Mend(c.Mend.Step, c.Mend.Did, c.Mend.Row, c.Mend.Cells)
		return nil, err
	}
	return nil, nil
}

// apply makes change c to the recording as change() does, and keeps it,
// with each sealed sample value in it as its column's reference, when it
// is made. The caller holds rec.mu.
func (rec *recorded) apply(c change) ([]recordings.Applied, error) {
	stored := rec.stored(c)
	var went []recordings.Applied
	err := rec.change(func(r *recordings.Recording) error {
		var err error
		went, err = c.on(r)
		return err
	})
	if err == nil {
		rec.log = append(rec.log, stored)
	}
	return went, err
}

// stored is change c as a store keeps it: each sealed sample value in the
// actions and values it holds as its column's reference
// (recordings.Stored). The caller holds rec.mu.
func (rec *recorded) stored(c change) change {
	if c.Captured != nil {
		kept := rec.rec.Stored(*c.Captured)
		c.Captured = &kept
	}
	if c.Mark != nil {
		m := *c.Mark
		m.Value = rec.rec.StoredText(m.Value)
		c.Mark = &m
	}
	if c.Mend != nil {
		m := *c.Mend
		m.Did = make([]protocol.Captured, len(c.Mend.Did))
		for i, d := range c.Mend.Did {
			m.Did[i] = rec.rec.Stored(d)
		}
		c.Mend = &m
	}
	return c
}

// keptState is a recording's state as the store keeps it, the Console's
// own: what it was made from (its system, columns, sealed columns and the
// sample's plain cells), every change made to it in order, and how it
// ended.
type keptState struct {
	System    string            `json:"system"`
	Columns   []string          `json:"columns"`
	Sealed    []string          `json:"sealed"`
	Sample    map[string]string `json:"sample"`
	Changes   []change          `json:"changes"`
	EndedWhy  string            `json:"ended_why,omitempty"`
	StopAsked bool              `json:"stop_asked,omitempty"`
}

// keep writes recording rec to the store as it now stands; one that
// cannot be kept is logged, as the recording stands all the same in
// memory.
func (h *recordingsHeld) keep(ctx context.Context, rec *recorded) {
	rec.keeping.Lock() // one write at a time, so an older one never follows a newer
	defer rec.keeping.Unlock()
	rec.mu.Lock()
	state, err := json.Marshal(keptState{System: rec.system, Columns: rec.rec.Columns(), Sealed: rec.rec.Sealed(), Sample: rec.rec.Sample(),
		Changes: rec.log, EndedWhy: rec.endedWhy, StopAsked: rec.stopAsked})
	k := store.Recording{ID: rec.id, ComputerID: rec.computer, Name: rec.name, StartedAt: rec.startedAt, Steps: len(rec.rec.Steps()),
		DraftVersion: rec.version, SavedAs: rec.savedAs, FromSession: rec.fromChat, State: state}
	if rec.stopped {
		k.StoppedAt = rec.stoppedAt
	}
	rec.keepDue = false
	rec.mu.Unlock()
	if err == nil {
		err = h.st.PutRecording(ctx, k)
	}
	if err != nil {
		h.lg.Printf("recording %s is not kept: %v", rec.id, err)
	}
}

// keepSoon keeps recording rec within keepEvery: its actions come many a
// second, and one write holds them all.
func (h *recordingsHeld) keepSoon(rec *recorded) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.keepDue {
		return
	}
	rec.keepDue = true
	time.AfterFunc(keepEvery, func() { h.keep(context.WithoutCancel(h.ctx), rec) })
}

// load makes recording id again from the store, stopped, and holds it.
func (h *recordingsHeld) load(ctx context.Context, id string) (*recorded, error) {
	k, err := h.st.Recording(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", errNoRecording, id)
	}
	if err != nil {
		return nil, err
	}
	rec, err := h.rebuild(k)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if held, ok := h.byID[id]; ok {
		return held, nil // made again meanwhile
	}
	h.byID[id] = rec
	return rec, nil
}

// rebuild makes recording k again, stopped, from its start and its
// changes in order: the same draft, at the same version.
func (h *recordingsHeld) rebuild(k store.Recording) (*recorded, error) {
	var s keptState
	if err := json.Unmarshal(k.State, &s); err != nil {
		return nil, fmt.Errorf("read recording %s as it was kept: %w", k.ID, err)
	}
	r := recordings.Restored(s.Columns, s.Sealed, s.Sample)
	for i, c := range s.Changes {
		if _, err := c.on(r); err != nil {
			h.lg.Printf("recording %s: change %d made again: %v", k.ID, i+1, err)
		}
	}
	ended := make(chan struct{})
	close(ended)
	rec := &recorded{id: k.ID, computer: k.ComputerID, name: k.Name, system: s.System, rec: r, stopped: true, stoppedAt: k.StoppedAt,
		startedAt: k.StartedAt, version: k.DraftVersion, endedWhy: s.EndedWhy, stopAsked: s.StopAsked, savedAs: k.SavedAs, fromChat: k.FromSession,
		log: s.Changes, ended: ended}
	if rec.stoppedAt.IsZero() {
		rec.stoppedAt = time.Now().UTC()
	}
	if d, err := r.Finish(rec.name, rec.system); err != nil {
		rec.problem = err.Error()
	} else {
		rec.draft = &d
	}
	return rec, nil
}

// restore stops each recording the store keeps as recording, as a Console
// that starts finds them: their Comm Head ends a recording nobody follows,
// so each comes back stopped with the steps it had, saying why.
func (h *recordingsHeld) restore(ctx context.Context) error {
	still, err := h.st.StillRecording(ctx)
	if err != nil {
		return fmt.Errorf("find the recordings left recording: %w", err)
	}
	for _, k := range still {
		rec, err := h.rebuild(k)
		if err != nil {
			h.lg.Printf("%v", err)
			continue
		}
		rec.endedWhy, rec.stoppedAt = restartedWhy, time.Now().UTC()
		h.keep(ctx, rec)
	}
	return nil
}

// listedView is a recording as the list gives it.
type listedView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Computer  string     `json:"computer"`
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
	Stopped   bool       `json:"stopped"`
	Steps     int        `json:"steps"`
	Trials    int        `json:"trials"`
	Tried     bool       `json:"tried"`
	Workflow  string     `json:"workflow"`
	// FromChat is the chat session it was made from, left out for one a
	// person recorded.
	FromChat string `json:"from_chat,omitempty"`
}

// listRecordings answers GET /api/recordings?limit=N: the newest N
// recordings kept (recordingsShown when not asked), the newest first, each
// with how many steps and trials it has, whether its newest trial played
// its draft as it stands with every row done, the workflow it was saved
// as, and the chat it was made from. Their trials are read in one go, their states never.
func listRecordings(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		limit := recordingsShown
		if text := r.URL.Query().Get("limit"); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 {
				return &badRequest{fmt.Errorf("limit %q: give a number from 1", text)}
			}
			limit = n
		}
		kept, err := h.st.Recordings(r.Context(), limit)
		if err != nil {
			return err
		}
		ids := make([]string, len(kept))
		for i, k := range kept {
			ids[i] = k.ID
		}
		heads, err := h.st.TrialHeads(r.Context(), ids)
		if err != nil {
			return err
		}
		newest := []string{}
		for _, t := range heads {
			newest = append(newest, t.Newest.ID)
		}
		events, err := h.st.EventsOfKindIn(r.Context(), newest, protocol.KindRowDone, protocol.KindStepFailed)
		if err != nil {
			return err
		}
		list := []listedView{}
		for _, k := range kept {
			v := listedView{ID: k.ID, Name: k.Name, Computer: k.ComputerID, StartedAt: k.StartedAt, Stopped: !k.StoppedAt.IsZero(),
				Steps: k.Steps, Workflow: k.SavedAs, FromChat: k.FromSession}
			if v.Stopped {
				v.StoppedAt = &k.StoppedAt
			}
			if t, ok := heads[k.ID]; ok {
				v.Trials = t.Count
				newest := trialViewOf(t.Newest, events[t.Newest.ID])
				v.Tried = passed(newest) && newest.TriedVersion == k.DraftVersion
			}
			list = append(list, v)
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// removeRecording answers DELETE /api/recordings/{id}: the recording and
// what is kept of it are removed, 200 with its id and name; its trials
// stay, as runs do. 409 while it records.
func removeRecording(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		h.mu.Lock()
		rec, held := h.byID[id]
		h.mu.Unlock()
		if held && !rec.isStopped() {
			return errStillRecording
		}
		k, err := h.st.Recording(r.Context(), id)
		if err == nil {
			err = h.st.DeleteRecording(r.Context(), id)
		}
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: %s", errNoRecording, id)
			}
			return err
		}
		h.mu.Lock()
		delete(h.byID, id)
		h.mu.Unlock()
		answer(w, http.StatusOK, removedView{ID: id, Name: k.Name})
		return nil
	}
}
