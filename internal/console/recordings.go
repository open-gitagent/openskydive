// The Console's recordings: each started on a computer's Comm Head, what it
// captures turned into steps as it comes, the recording panel's controls,
// and the draft made when it stops. A recording lives in the Console's
// memory only: a day after it stops, or when the Console stops, it is gone.

package console

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// errNoRecording is the error for an id no recording has.
var errNoRecording = errors.New("no such recording")

// errEachNoRows is the error for each row's steps in a recording started
// with no rows file, as one made from a chat, while no step reads a
// column: the rows would have no columns to give.
var errEachNoRows = errors.New("each row's steps need a row's values, and no step uses a column yet: bind a value to a column first (Value)")

// errRecordingLost is a recording its computer's Comm Head no longer has,
// as it restarted: it captures nothing more.
var errRecordingLost = errors.New("the computer's Comm Head no longer has the recording, as it restarted: the steps captured before it are kept")

const (
	// recordingUnreached is how long a recording's Comm Head may go
	// unreached before the recording ends: Comm Head itself ends one
	// nobody follows after 2 minutes, so by then it records nothing more.
	recordingUnreached = 5 * time.Minute
	// recordingKept is how long a stopped recording is held, for a person
	// to review and save its draft, before it is let go of.
	recordingKept = 24 * time.Hour
)

// recorded is one recording the Console holds.
type recorded struct {
	mu       sync.Mutex
	id       string
	computer string
	name     string
	system   string
	// browsers are those whose extension was connected as it started,
	// nil when that is not known (freshCheck).
	browsers []string
	rec      *recordings.Recording
	seen     int64 // the last event of Comm Head's stream taken
	paused   bool
	stopped  bool
	// stoppedAt is when it stopped, in UTC as startedAt and the store's
	// times are, for it to be let go of keptFor after.
	stoppedAt time.Time
	draft     *recordings.Draft
	problem   string
	// version counts the draft's files, from 1: each change that makes
	// another file is the next.
	version int
	// endedWhy is why the recording ended with no stop, "" when it was
	// stopped; stopAsked says a person asked for the stop.
	endedWhy  string
	stopAsked bool
	ended     chan struct{} // closed once recording_ended is taken
	// startedAt is when it started; savedAs the workflow it was saved as,
	// "" for none; fromChat the chat session it was made from, "" for one a
	// person recorded.
	startedAt time.Time
	savedAs   string
	fromChat  string
	// log is every change made to it, in order, as the store keeps it
	// (kept.go); keepDue says a write of it is due within keepEvery, and
	// keeping lets one write of it at a time.
	log     []change
	keepDue bool
	keeping sync.Mutex
}

// recordingsHeld are the recordings the Console holds, by id.
type recordingsHeld struct {
	mu   sync.Mutex
	byID map[string]*recorded
	ctx  context.Context
	reg  *computers.Registry
	st   keeper // where the sessions that try a recording's draft are kept
	lg   *log.Logger
	// closing is closed as the Console shuts down (parts.closing).
	closing chan struct{}
	// unreached is how long a recording's Comm Head may go unreached
	// before the recording ends with what it has; keptFor how long a
	// stopped recording is held for its review before it is let go of;
	// retry how long the follower waits before it asks again.
	unreached, keptFor, retry time.Duration
}

// release lets go of the recordings past their time at now (letGo).
func (h *recordingsHeld) release(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.letGo(now)
}

// recordingOn reports whether a recording the Console holds is running on
// computer, which then takes no session.
func (h *recordingsHeld) recordingOn(computer string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.byID {
		r.mu.Lock()
		running := r.computer == computer && !r.stopped
		r.mu.Unlock()
		if running {
			return true
		}
	}
	return false
}

// newRecordingsHeld holds recordings of the computers in reg, following
// each until ctx ends; closing is closed as the Console shuts down.
func newRecordingsHeld(ctx context.Context, reg *computers.Registry, st keeper, lg *log.Logger, closing chan struct{}) *recordingsHeld {
	return &recordingsHeld{byID: map[string]*recorded{}, ctx: ctx, reg: reg, st: st, lg: lg, closing: closing,
		unreached: recordingUnreached, keptFor: recordingKept, retry: time.Second}
}

// letGo lets go of the recordings stopped keptFor before now or more,
// whose steps and sample row would otherwise stay in memory until the
// Console stops. The caller holds h.mu.
func (h *recordingsHeld) letGo(now time.Time) {
	for key, r := range h.byID {
		r.mu.Lock()
		old := r.stopped && now.Sub(r.stoppedAt) >= h.keptFor
		r.mu.Unlock()
		if old {
			delete(h.byID, key)
		}
	}
}

// get returns the recording with id, once those past their time are let
// go of: from memory, or made again from the store.
func (h *recordingsHeld) get(ctx context.Context, id string) (*recorded, error) {
	h.mu.Lock()
	h.letGo(time.Now())
	r, ok := h.byID[id]
	h.mu.Unlock()
	if !ok {
		return h.load(ctx, id)
	}
	return r, nil
}

// startRecording answers POST /api/recordings: it starts a recording on
// the computer the body names, for a workflow over rows with its columns
// (those sealed) and a sample row the person will type, 201 with its id.
// The workflow's system is the computer's, and the browsers with the
// extension connected are those it names as the recording starts
// (freshCheck).
func startRecording(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Computer string            `json:"computer"`
			Name     string            `json:"name"`
			Columns  []string          `json:"columns"`
			Sealed   []string          `json:"sealed"`
			Sample   map[string]string `json:"sample"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		c, err := h.reg.Get(r.Context(), in.Computer)
		if err != nil {
			return err
		}
		if in.Name == "" {
			return &badRequest{errors.New("a recording needs the workflow's name")}
		}
		// The rows file's header as a person writes it: each cell named
		// as a column now, so a header the format cannot take is said
		// before anything is recorded.
		started, err := recordings.Start(in.Columns, in.Sealed, in.Sample)
		if err != nil {
			return &badRequest{err}
		}
		system, browsers, err := h.freshCheck(r.Context(), c)
		if err != nil {
			return err
		}
		rec := &recorded{id: newID("rec_"), computer: c.ID, name: in.Name, system: system, browsers: browsers,
			rec: started, ended: make(chan struct{}), startedAt: time.Now().UTC()}
		status, reply, err := callCommHead(r.Context(), c, http.MethodPost, "/v1/recordings", map[string]string{"id": rec.id})
		switch {
		case err != nil:
			return err
		case status == http.StatusConflict:
			return fmt.Errorf("%w: %s", errBusy, reasonIn(reply))
		case status != http.StatusCreated && status != http.StatusOK:
			return &commHeadRefused{"start the recording", http.StatusText(status), reasonIn(reply)}
		}
		h.mu.Lock()
		h.byID[rec.id] = rec
		h.mu.Unlock()
		h.keep(r.Context(), rec)
		go h.follow(rec)
		return h.answer(w, r, http.StatusCreated, rec)
	}
}

// freshCheck checks computer c's health as a recording is made on it, and
// gives its system and the browsers whose extension is connected, none as
// an empty list. The check is fresh because the last one can mislead: it
// may predate the extension being turned on, and one taken while the
// driver records waits behind the recording and names no browser at all.
//
// A computer that does not answer has its system from its last health
// check, and its browsers not known (nil). A workflow labelled with
// another system would not play on the computer it was recorded on, so a
// system not known is a *badRequest, saying why.
func (h *recordingsHeld) freshCheck(ctx context.Context, c computers.Computer) (string, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, healthLimit)
	hc, err := h.reg.CheckHealth(ctx, c.ID, askHealth)
	cancel()
	why := ""
	switch {
	case err != nil:
		why = err.Error()
	case hc.Health == nil:
		why = hc.Problem
	}
	if why == "" {
		return systemKnown(hc.Health.System, why, append([]string{}, hc.Health.Browsers...))
	}
	if last := c.LastHealthCheck; last != nil && last.Health != nil {
		return systemKnown(last.Health.System, why, nil)
	}
	return systemKnown("", why, nil)
}

// systemKnown gives system and browsers back when system is one a
// workflow can be for, and otherwise a *badRequest saying why it is not
// known.
func systemKnown(system, why string, browsers []string) (string, []string, error) {
	if system != "windows" && system != "darwin" && system != "linux" {
		return "", nil, &badRequest{fmt.Errorf("the computer's system is not known, as its Comm Head did not answer a health check: %s", why)}
	}
	return system, browsers, nil
}

// follow streams recording rec's events from its computer's Comm Head,
// at the computer's address as it is at each try, resuming after the last
// taken, and turns each action into a step, until the recording ends or
// the Console stops. A recording ends with the steps it has when its Comm
// Head no longer has it, when its computer was removed, and when its Comm
// Head goes unreached for h.unreached, as it then records nothing more.
func (h *recordingsHeld) follow(rec *recorded) {
	defer h.keep(context.WithoutCancel(h.ctx), rec) // as it ended, or as the Console stops
	var since time.Time                             // when its Comm Head stopped answering; zero while it answers
	for h.ctx.Err() == nil && !rec.isStopped() {
		c, err := h.reg.Get(h.ctx, rec.computer)
		if errors.Is(err, computers.ErrNotFound) {
			rec.lose(errors.New("the computer was removed: the steps captured before are kept"))
			return
		}
		ended, answered := false, false
		if err == nil {
			ended, answered, err = h.stream(rec, c)
		}
		switch {
		case ended:
			return
		case errors.Is(err, errRecordingLost):
			rec.lose(err)
			return
		case err == nil, answered:
			since = time.Time{} // a stream that broke after its answer was reached all the same
		case since.IsZero():
			since = time.Now()
			h.lg.Printf("follow recording %s: %v; asking again", rec.id, err)
		case time.Since(since) >= h.unreached:
			rec.lose(fmt.Errorf("the computer's Comm Head could not be reached for %s: the steps captured before are kept", h.unreached))
			return
		}
		select {
		case <-h.ctx.Done():
		case <-time.After(h.retry):
		}
	}
}

// stream reads one stream of recording rec's events, and says whether it
// reached the recording's end, and whether Comm Head answered it at all.
func (h *recordingsHeld) stream(rec *recorded, c computers.Computer) (ended, answered bool, err error) {
	req, err := commHeadRequest(h.ctx, c, http.MethodGet, "/v1/recordings/"+rec.id+"/events", nil)
	if err != nil {
		return false, false, fmt.Errorf("follow the recording: %w", err)
	}
	rec.mu.Lock()
	req.Header.Set("Last-Event-ID", strconv.FormatInt(rec.seen, 10))
	rec.mu.Unlock()
	res, err := doCommHead(c, req)
	if err != nil {
		return false, false, fmt.Errorf("follow the recording: the computer's Comm Head could not be reached: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return false, true, errRecordingLost
	default:
		return false, true, fmt.Errorf("follow the recording: the computer's Comm Head answered %s", res.Status)
	}
	events := protocol.NewEventReader(res.Body)
	for {
		e, _, err := events.Next()
		switch {
		case errors.Is(err, io.EOF):
			return false, true, nil
		case err != nil:
			return false, true, err
		}
		if rec.take(e) {
			return true, true, nil
		}
		h.keepSoon(rec)
	}
}

// take turns one of the recording's events into a step, unless the
// recording is paused, and says whether it was the recording's end, after
// which the draft is made. A reference in what it captured is page text,
// and is taken as a chat's is (asRecorded): a page that puts
// "⟪app-password⟫" in a field the person typed into gives that field's
// sealed input, never the vault secret it names.
func (rec *recorded) take(e protocol.Event) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.stopped {
		return true // ended already, with no stop its Comm Head took
	}
	if e.ID <= rec.seen {
		return false
	}
	rec.seen = e.ID
	switch {
	case e.Kind == protocol.KindCaptured && e.Captured != nil && !rec.paused:
		c := asRecorded(*e.Captured)
		rec.apply(change{Captured: &c})
	case e.Kind == protocol.KindRecordingEnded:
		rec.redraft()
		rec.stopped, rec.stoppedAt = true, time.Now().UTC()
		if !rec.stopAsked {
			rec.endedWhy = e.Text // Comm Head ended it, as when nobody followed it
		}
		close(rec.ended)
		return true
	}
	return false
}

// lose ends the recording with the steps it has, as why says it can
// capture nothing more; one already ended is left as it is.
func (rec *recorded) lose(why error) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.stopped {
		return
	}
	rec.redraft()
	rec.stopped, rec.stoppedAt, rec.endedWhy = true, time.Now().UTC(), why.Error()
	close(rec.ended)
}

// isStopped reports whether the recording has ended.
func (rec *recorded) isStopped() bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.stopped
}

// afterStop are the controls a stopped recording still takes: those that
// change steps already recorded and leave every block whole.
var afterStop = []string{recordings.MarkDelete, recordings.MarkValue, recordings.MarkWrapIf, recordings.MarkWrapEach, recordings.MarkRemove,
	recordings.MarkRestart, recordings.MarkEachRows}

// auditedControls are the controls kept in the audit log, as a recording's
// start and stop are: they change what it records, or drop what it has.
// The others edit its steps, as its review does, and are not.
var auditedControls = []string{"pause", "resume", recordings.MarkReset}

// recordingControl answers POST /api/recordings/{id}/controls: one of
// the recording panel's controls (pause, resume, or one recordings.Mark
// takes), 200 with the recording as it now is. Once stopped, a recording
// takes only the controls in afterStop, each making its draft again.
//
// Pause, Resume and Start again are kept in the audit log as
// recording.pause, recording.resume and recording.reset, with the
// recording's name; tokenAsked says who made them, as for any change.
func recordingControl(h *recordingsHeld, tokenAsked bool) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		var in struct {
			Kind  string        `json:"kind"`
			Step  int           `json:"step"`
			Last  int           `json:"last"`
			Value string        `json:"value"`
			If    *workflows.If `json:"if"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		rec.mu.Lock()
		switch {
		case rec.stopped && !slices.Contains(afterStop, in.Kind):
			err = errors.New("the recording has stopped: delete, change or wrap its steps instead")
		case (in.Kind == recordings.MarkEachStart || in.Kind == recordings.MarkWrapEach) && len(rec.rec.Columns()) == 0 && !readsRow(rec.rec):
			// Left to the draft, this fails on the workflow's inputs,
			// in words a person cannot act on.
			err = errEachNoRows
		case in.Kind == "pause" || in.Kind == "resume":
			rec.paused = in.Kind == "pause"
		default:
			m := recordings.Mark{Kind: in.Kind, Step: in.Step, Last: in.Last, Value: in.Value, If: in.If}
			_, err = rec.apply(change{Mark: &m})
		}
		rec.mu.Unlock()
		if err != nil {
			return &badRequest{err}
		}
		h.keep(r.Context(), rec)
		if slices.Contains(auditedControls, in.Kind) {
			e := store.AuditEntry{Actor: actorOf(tokenAsked), Action: "recording." + in.Kind, Subject: rec.id, Detail: rec.name}
			if err := h.st.AddAudit(context.WithoutCancel(r.Context()), e); err != nil {
				h.lg.Printf("%s %s was made, but not kept in the audit log: %v", e.Action, e.Subject, err)
			}
		}
		return h.answer(w, r, http.StatusOK, rec)
	}
}

// readsRow reports whether a step of rec reads a row's column, as one a
// person bound a value to with Value: a recording with no rows file has
// those columns alone.
func readsRow(rec *recordings.Recording) bool {
	var steps []workflows.Step
	for _, s := range rec.Steps() {
		steps = append(steps, s.Step)
	}
	return len(workflows.RowColumns(steps)) > 0
}

// acceptSuggestion answers POST /api/recordings/{id}/accept: it takes one
// of the draft's suggestions, by its kind, and makes the draft again; 200
// with the recording.
func acceptSuggestion(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		var in struct {
			Kind string `json:"kind"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		rec.mu.Lock()
		_, err = rec.apply(change{Accept: in.Kind})
		rec.mu.Unlock()
		if err != nil {
			return &badRequest{err}
		}
		h.keep(r.Context(), rec)
		return h.answer(w, r, http.StatusOK, rec)
	}
}

// change makes a change to the recording's steps. While it records, the
// change is made at once, as an if may still wait for its end; once
// stopped, it is tried on a copy and kept only if the draft can still be
// made, so a change that would leave no draft, such as deleting the only
// step of an if, is refused and the recording stays as it was.
//
// A recording with no draft already takes any change, its problem made
// again: a broken step is mended by deleting the steps around it in any
// order, not only itself first. The caller holds rec.mu.
func (rec *recorded) change(f func(*recordings.Recording) error) error {
	if !rec.stopped {
		return f(rec.rec)
	}
	next := rec.rec.Copy()
	if err := f(next); err != nil {
		return err
	}
	d, err := next.Finish(rec.name, rec.system)
	if err != nil && rec.draft != nil {
		return err
	}
	rec.rec = next
	if err != nil {
		rec.draft, rec.problem = nil, err.Error()
		return nil
	}
	rec.drafted(d)
	return nil
}

// drafted keeps d as the recording's draft, and counts it as a new
// version of the draft when its file is another than the one before, so
// a trial says which draft it played. The caller holds rec.mu.
func (rec *recorded) drafted(d recordings.Draft) {
	if rec.draft == nil || rec.draft.Text != d.Text {
		rec.version++
	}
	rec.draft, rec.problem = &d, ""
}

// redraft makes the recording's draft when it stops. A draft that cannot
// be made leaves none, and its error as the recording's problem. The
// caller holds rec.mu.
func (rec *recorded) redraft() {
	d, err := rec.rec.Finish(rec.name, rec.system)
	if err != nil {
		rec.draft, rec.problem = nil, err.Error()
		return
	}
	rec.drafted(d)
}

// stopRecording answers POST /api/recordings/{id}/stop: the computer's
// Comm Head stops the recording, and once its last action is taken the
// draft is made; 200 with the recording and its draft. A Comm Head that
// cannot be reached ends the recording with the steps it has, so a person
// is never left with one they cannot stop; Comm Head ends its own once
// nobody follows it.
func stopRecording(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		c, err := h.reg.Get(r.Context(), rec.computer)
		if err != nil {
			return err
		}
		rec.mu.Lock()
		rec.stopAsked = true
		rec.mu.Unlock()
		status, reply, err := callCommHead(r.Context(), c, http.MethodPost, "/v1/recordings/"+rec.id+"/stop", nil)
		switch {
		case err != nil:
			rec.lose(errors.New("the computer's Comm Head could not be reached to stop the recording: the steps captured before are kept"))
		case status != http.StatusOK && status != http.StatusNotFound:
			return &commHeadRefused{"stop the recording", http.StatusText(status), reasonIn(reply)}
		}
		select {
		case <-rec.ended:
		case <-r.Context().Done():
			return r.Context().Err()
		case <-h.closing:
			return fmt.Errorf("%w: stop the recording again once it is back", errShuttingDown)
		case <-time.After(commHeadLimit):
			return &commHeadFailed{errors.New("the recording's last actions never came from the computer's Comm Head")}
		}
		h.keep(r.Context(), rec)
		return h.answer(w, r, http.StatusOK, rec)
	}
}

// getRecording answers GET /api/recordings/{id}: its steps so far, and
// its draft once stopped.
func getRecording(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return h.answer(w, r, http.StatusOK, rec)
	}
}

// recordingView is a recording as the Console answers it.
type recordingView struct {
	ID       string `json:"id"`
	Computer string `json:"computer"`
	Name     string `json:"name"`
	Paused   bool   `json:"paused"`
	Stopped  bool   `json:"stopped"`
	// Ended is why the recording ended with no stop; "" when it was
	// stopped.
	Ended string `json:"ended,omitempty"`
	// StartedAt and StoppedAt are when it started and stopped, the second
	// left out while it records; SavedAs is the workflow it was saved as,
	// "" for none.
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
	SavedAs   string     `json:"saved_as"`
	// FromChat is the chat session it was made from, left out for one a
	// person recorded.
	FromChat string `json:"from_chat,omitempty"`
	// Browsers are those whose extension was connected as it started,
	// null when that is not known.
	Browsers []string `json:"browsers"`
	// Columns are the rows file's columns as the workflow names them,
	// Sealed those of them that are sealed, and Sample the row the person
	// types by column, the sealed ones left out, for the page to show
	// while it records.
	Columns []string          `json:"columns"`
	Sealed  []string          `json:"sealed"`
	Sample  map[string]string `json:"sample"`
	Steps   []stepView        `json:"steps"`
	// Marks are the each-row and if marks, each with the number of steps
	// before it, for the panel to show between the steps.
	Marks []markView        `json:"marks"`
	Draft *recordings.Draft `json:"draft,omitempty"`
	// Workflow is the draft as the format reads it, for a page to show
	// its steps nested.
	Workflow *workflows.Workflow `json:"workflow,omitempty"`
	Problem  string              `json:"problem,omitempty"`
	// DraftVersion counts the draft's files, from 1: a trial whose
	// tried_version is lower played a draft changed since.
	DraftVersion int `json:"draft_version"`
	// Trials are the sessions that tried the draft (trials.go), the newest
	// first; Tried says the newest played the draft as it now stands and
	// every row ended done.
	Trials []trialView `json:"trials"`
	Tried  bool        `json:"tried"`
	// Written are the operations an agent's write applied that are still
	// in force, oldest first, each with its number to undo it by.
	Written []recordings.Applied `json:"written"`
}

// stepView is one step of a recording, as the panel shows it: its words,
// how many elements its target matched (1 is the only good answer), its
// guide, and the step as the workflow file holds it.
type stepView struct {
	ID      string          `json:"id"`
	Action  string          `json:"action"`
	Guide   string          `json:"guide,omitempty"`
	Matches int             `json:"matches"`
	Step    *workflows.Step `json:"step"`
}

// markView is one each-row or if mark of a recording: its kind, the
// number of steps before it, and what it does in words.
type markView struct {
	Kind string `json:"kind"`
	At   int    `json:"at"`
	Text string `json:"text"`
}

// view is the recording as the Console answers it.
func (rec *recorded) view() recordingView {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	v := recordingView{ID: rec.id, Computer: rec.computer, Name: rec.name, Paused: rec.paused, Stopped: rec.stopped,
		Ended: rec.endedWhy, Draft: rec.draft, Problem: rec.problem, Steps: []stepView{}, Marks: []markView{},
		DraftVersion: rec.version, Trials: []trialView{}, StartedAt: rec.startedAt, SavedAs: rec.savedAs, FromChat: rec.fromChat, Browsers: rec.browsers}
	if rec.stopped {
		stopped := rec.stoppedAt
		v.StoppedAt = &stopped
	}
	if rec.draft != nil {
		v.Workflow, _ = workflows.Parse([]byte(rec.draft.Text)) // Finish checked it parses
	}
	c := rec.rec.Copy() // the copy's, as the answer is written after the lock is let go
	v.Columns, v.Sealed, v.Sample, v.Written = c.Columns(), c.Sealed(), c.Sample(), c.Written()
	for _, s := range c.Steps() {
		step := s.Step
		v.Steps = append(v.Steps, stepView{ID: s.ID, Action: s.Action, Guide: s.Guide, Matches: s.Matches, Step: &step})
	}
	for _, m := range c.Marks() {
		v.Marks = append(v.Marks, markView{Kind: m.Kind, At: m.At, Text: m.Text})
	}
	return v
}
