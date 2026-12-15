// The dispatcher: playing each trigger's records on its computers, ending
// each as its row did, and calling each one's end back, signed.

package triggers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// RowsPerSession is the most queued records one session takes, and the
	// most callbacks sent at once.
	RowsPerSession = 100
	// Every is how often the dispatcher looks for records to play and
	// callbacks due.
	Every = 5 * time.Second
	// restFor is how long the dispatcher leaves a computer that was busy,
	// or could not be reached, before it asks again, so a busy computer
	// costs one failed session a minute, not one each tick.
	restFor = time.Minute
)

var (
	// ErrNotNow is the error of a session its computer cannot take now:
	// busy, or not reached. Its records wait.
	ErrNotNow = errors.New("the computer cannot take a session now")
	// ErrGone is the error of a computer, workflow or session the Console
	// no longer keeps, or of a workflow it can no longer read, as the
	// rules changed since it was saved: neither plays again.
	ErrGone = errors.New("no longer kept")
)

// Start is a session the dispatcher starts on a computer: its id; the
// trigger that starts it, its workflow's newest version, played as
// recorded or with its agent; and its rows, the records' fields, none for
// a scheduled play of a workflow that takes no rows.
type Start struct {
	ID       string
	Computer string
	Trigger  string
	Workflow string
	Agent    string
	Rows     []map[string]string
}

// Played is how a session that plays a trigger's records stands: whether
// it has ended, how and why; how each of its rows ended, by number from 1,
// as its row_done events say; the rows it began, a step started in them;
// and whether it is unsure how the rest went, as the Console ended it, its
// computer having started it but never said how it ended (the computer
// removed, not reached, or with no record of it): those rows may have been
// done.
type Played struct {
	Ended   bool
	Outcome string
	Reason  string
	Rows    map[int]RowEnd
	Begun   map[int]bool
	Unsure  bool
}

// RowEnd is how one row of a session ended: a protocol Outcome, and why.
type RowEnd struct {
	Outcome string
	Text    string
}

// Console is what the dispatcher asks of the Console that runs it.
type Console interface {
	// Running are the computers a session plays on now.
	Running(ctx context.Context) (map[string]bool, error)
	// Recording reports whether a person records on computer, which then
	// takes no session.
	Recording(computer string) bool
	// Workflow is workflow id's newest version; ErrGone when it is no
	// longer kept, or no longer reads.
	Workflow(ctx context.Context, id string) (*workflows.Workflow, error)
	// Start starts s and follows its events. ErrNotNow is its computer
	// busy or not reached, ErrGone its computer removed; any other error
	// is a refusal that asking again would not change.
	Start(ctx context.Context, s Start) error
	// Played is how session id stands; ErrGone when the Console never
	// kept it.
	Played(ctx context.Context, id string) (Played, error)
	// Post sends a callback's body to url with its time and signature, and
	// returns nil once the caller answers 2xx.
	Post(ctx context.Context, url string, body []byte, timestamp int64, signature string) error
	// Audit keeps in the audit log what actor did to subject, in words.
	Audit(ctx context.Context, actor, action, subject, detail string)
}

// Dispatcher plays the triggers' records and calls their ends back, a tick
// apart: each trigger's queued records start a session on its computer
// when that is free; a record ends as its row in the session did, once the
// session has ended; and each record's end is called back, signed, again
// as Retry says until the caller answers.
type Dispatcher struct {
	st      Store
	console Console
	lg      *log.Logger
	now     func() time.Time
	// rested are the computers a session could not start on, busy or not
	// reached, and when to ask them again; gone those removed. Only Play
	// reads and writes them.
	rested map[string]time.Time
	gone   map[string]bool
	// sending are the triggers whose callbacks are under way (sends), so
	// a turn starts none of theirs again.
	mu      sync.Mutex
	sending map[string]bool
	sends   sync.WaitGroup
}

// NewDispatcher returns the dispatcher of the triggers st keeps, starting
// their sessions through console, telling the time with now and logging
// what goes wrong to lg.
func NewDispatcher(st Store, console Console, lg *log.Logger, now func() time.Time) *Dispatcher {
	return &Dispatcher{st: st, console: console, lg: lg, now: now, rested: map[string]time.Time{}, gone: map[string]bool{}, sending: map[string]bool{}}
}

// Run plays what is queued and ends what has played, and calls back what
// is due, every Every until ctx ends: the callbacks in a loop of their
// own, as a caller slow to answer would otherwise hold up every trigger's
// next session for as long as its callback waits.
func (d *Dispatcher) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { d.every(ctx, d.CallBack) })
	d.every(ctx, d.Play)
	wg.Wait()
	d.Wait()
}

// every does step, then again every Every, until ctx ends. What goes
// wrong is logged and tried again the next time.
func (d *Dispatcher) every(ctx context.Context, step func(context.Context) error) {
	tick := time.NewTicker(Every)
	defer tick.Stop()
	for {
		if err := step(ctx); err != nil && ctx.Err() == nil {
			d.lg.Printf("triggers: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Play starts, for each trigger not revoked and each of its computers that
// runs no session and records nothing, one session: with the trigger's
// oldest queued records as rows, at most RowsPerSession, and for a trigger
// with a schedule only those that came before the last of its times; or,
// for one whose workflow takes no rows, a session at each of its times.
// Then it ends each record whose session has ended.
func (d *Dispatcher) Play(ctx context.Context) error {
	return errors.Join(d.startQueued(ctx), d.endPlayed(ctx))
}

// startQueued starts each trigger's next session on each of its computers
// that is free (startOn).
func (d *Dispatcher) startQueued(ctx context.Context) error {
	all, err := d.st.Triggers(ctx)
	if err != nil {
		return err
	}
	running, err := d.console.Running(ctx)
	if err != nil {
		return err
	}
	// What goes wrong with one trigger holds up no other: it is told after
	// each has had its turn.
	var errs []error
	for _, t := range all {
		if t.Revoked {
			// A call that raced the revoke may have queued records since.
			if err := FailRevoked(ctx, d.st, t.ID); err != nil {
				errs = append(errs, fmt.Errorf("trigger %s: %w", t.ID, err))
			}
			continue
		}
		for _, computer := range t.Computers() {
			if running[computer] || d.gone[computer] || d.now().Before(d.rested[computer]) || d.console.Recording(computer) {
				continue
			}
			took, err := d.startOn(ctx, t, computer)
			if err != nil {
				errs = append(errs, fmt.Errorf("trigger %s: %w", t.ID, err))
				break
			}
			running[computer] = took
		}
	}
	return errors.Join(errs...)
}

// startOn starts trigger t's next session on computer, one of t's that is
// free, and says whether it took the computer: its schedule's time when
// one is due, else its oldest queued records. A trigger with several
// computers so plays on each that is free, the records one took not
// waiting for another that is busy.
//
// The records are marked running under the session's id before it
// starts, so a Console stopped halfway never plays them twice (endPlayed
// queues them again when the session never came to be); each only while
// it is still queued, so one a revoke failed meanwhile stays failed. A
// record the
// workflow cannot take fails on its own; a trigger whose workflow or
// agent was removed, or whose only computer was, fails its records; a
// computer busy or not reached, or removed while the trigger has others,
// is left for restFor, its records queued again.
func (d *Dispatcher) startOn(ctx context.Context, t Trigger, computer string) (bool, error) {
	if t.Schedule != nil {
		took, err := d.scheduled(ctx, t, computer)
		if err != nil || took {
			return took, err
		}
	}
	queued, err := d.st.QueuedRecords(ctx, t.ID, RowsPerSession)
	if err != nil {
		return false, err
	}
	if t.Schedule != nil {
		due := t.Schedule.Last(d.now())
		queued = slices.DeleteFunc(queued, func(r Record) bool { return r.ReceivedAt.After(due) })
	}
	queued, err = d.playables(ctx, t, queued)
	if err != nil || len(queued) == 0 {
		return false, err
	}
	id := sessionID()
	var taken []Record
	var rows []map[string]string
	for _, r := range queued {
		r.Status, r.SessionID, r.Row = Running, id, len(taken)+1
		kept, err := d.st.PutRecordIf(ctx, r, Queued)
		if err != nil {
			return false, err
		}
		if kept {
			taken, rows = append(taken, r), append(rows, r.Fields)
		}
	}
	if len(taken) == 0 {
		return false, nil
	}
	queued = taken
	err = d.console.Start(ctx, Start{ID: id, Computer: computer, Trigger: t.ID, Workflow: t.WorkflowID, Agent: t.AgentID, Rows: rows})
	switch {
	case err == nil:
		d.console.Audit(ctx, "trigger "+t.ID, "trigger.run", id, fmt.Sprintf("%d records on computer %s", len(queued), computer))
		return true, nil
	case d.waits(t, computer, err):
		d.lg.Printf("triggers: trigger %s could not start a session on computer %s: %v; its records wait %v", t.ID, computer, err, restFor)
		d.rested[computer] = d.now().Add(restFor)
		return false, d.requeue(ctx, queued)
	}
	for _, r := range queued {
		if err := d.end(ctx, t, r, Failed, "the trigger's session could not start: "+err.Error()); err != nil {
			return false, err
		}
	}
	return false, nil
}

// waits reports whether a session of trigger t that could not start on
// computer for err waits for it, or another of t's: one busy or not
// reached, or one removed while another of t's is not known to be. A
// computer removed is remembered, and asked no more.
func (d *Dispatcher) waits(t Trigger, computer string, err error) bool {
	if errors.Is(err, ErrGone) {
		d.gone[computer] = true
		return slices.ContainsFunc(t.Computers(), func(c string) bool { return !d.gone[c] })
	}
	return errors.Is(err, ErrNotNow)
}

// scheduled starts trigger t's workflow, when it takes no rows, at the
// last of t's times, once: a time missed while the Console was down plays
// when it is back, and only the last of those missed, on computer, one
// of t's. It says whether it took the computer.
//
// The time is claimed first (FireTrigger, from when t last fired as read),
// so of a trigger's several free computers only the first plays it, and a
// start that went through is never followed by the time played again. A
// computer busy or not reached gives the time back and is left for
// restFor, as startOn leaves one, so another, or this one later, plays
// it; a workflow that cannot start fails that time, in the audit log, the
// time kept as played.
func (d *Dispatcher) scheduled(ctx context.Context, t Trigger, computer string) (bool, error) {
	due := t.Schedule.Last(d.now())
	if !due.After(t.FiredAt) {
		return false, nil
	}
	if claimed, err := d.st.FireTrigger(ctx, t.ID, t.FiredAt, due); err != nil || !claimed {
		return false, err
	}
	cannot := func(err error) {
		d.console.Audit(ctx, "trigger "+t.ID, "trigger.run", t.ID,
			fmt.Sprintf("its time of %s could not start: %v", due.Format(time.RFC3339), err))
	}
	wf, err := d.console.Workflow(ctx, t.WorkflowID)
	switch {
	case errors.Is(err, ErrGone):
		cannot(err)
		return false, nil
	case err != nil:
		return false, d.giveBack(ctx, t, computer, due, err)
	}
	if err := Playable(t.WorkflowID, wf); err != nil {
		cannot(err)
		return false, nil
	}
	if wf.RowsInput() != nil {
		// Its records play at the time instead. The time is kept, so the
		// workflow is not read again at each tick until the next.
		return false, nil
	}
	id := sessionID()
	err = d.console.Start(ctx, Start{ID: id, Computer: computer, Trigger: t.ID, Workflow: t.WorkflowID, Agent: t.AgentID})
	switch {
	case err == nil:
		d.console.Audit(ctx, "trigger "+t.ID, "trigger.run", id,
			fmt.Sprintf("on its schedule, the time of %s, on computer %s", due.Format(time.RFC3339), computer))
		return true, nil
	case d.waits(t, computer, err):
		return false, d.giveBack(ctx, t, computer, due, err)
	}
	cannot(err)
	return false, nil
}

// giveBack gives trigger t's time due back, as it could not start on
// computer for err, and leaves computer for restFor.
func (d *Dispatcher) giveBack(ctx context.Context, t Trigger, computer string, due time.Time, err error) error {
	d.lg.Printf("triggers: trigger %s could not start its time of %s on computer %s: %v; asked again in %v", t.ID, due.Format(time.RFC3339), computer, err, restFor)
	d.rested[computer] = d.now().Add(restFor)
	_, err = d.st.FireTrigger(ctx, t.ID, due, t.FiredAt)
	return err
}

// playables are the records of queued that trigger t's workflow can play
// as rows; each it cannot fails, saying why, its fields masked out.
func (d *Dispatcher) playables(ctx context.Context, t Trigger, queued []Record) ([]Record, error) {
	if len(queued) == 0 {
		return nil, nil
	}
	wf, err := d.console.Workflow(ctx, t.WorkflowID)
	if err == nil {
		err = Playable(t.WorkflowID, wf)
	} else if !errors.Is(err, ErrGone) {
		return nil, err
	}
	if err != nil {
		for _, r := range queued {
			if err := d.end(ctx, t, r, Failed, "the workflow cannot take the record: "+err.Error()); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	var ok []Record
	for _, r := range queued {
		if why := Unplayable(wf, r); why != "" {
			if err := d.end(ctx, t, r, Failed, why); err != nil {
				return nil, err
			}
			continue
		}
		ok = append(ok, r)
	}
	return ok, nil
}

// FailRevoked fails revoked trigger's queued records, which no session
// will take, with no callback, as a revoked trigger calls nothing back;
// each only while still queued, so one a session took meanwhile plays and
// ends as its row does.
func FailRevoked(ctx context.Context, st Store, trigger string) error {
	for {
		queued, err := st.QueuedRecords(ctx, trigger, RowsPerSession)
		if err != nil || len(queued) == 0 {
			return err
		}
		for _, r := range queued {
			r.Status, r.Message, r.Fields = Failed, "the trigger was revoked before it played", nil
			if _, err := st.PutRecordIf(ctx, r, Queued); err != nil {
				return err
			}
		}
	}
}

// requeue puts records, which never played, back in the queue, their
// session forgotten; each only while it is still running, so a change
// made since stays. A record of a trigger revoked meanwhile fails instead,
// as no session takes a revoked trigger's queue again.
func (d *Dispatcher) requeue(ctx context.Context, records []Record) error {
	revoked := map[string]bool{}
	for _, r := range records {
		if _, read := revoked[r.TriggerID]; !read {
			t, err := d.st.Trigger(ctx, r.TriggerID)
			if err != nil {
				return err
			}
			revoked[r.TriggerID] = t.Revoked
		}
		r.Status, r.SessionID, r.Row = Queued, "", 0
		if revoked[r.TriggerID] {
			r.Status, r.Message, r.Fields = Failed, "the trigger was revoked before it played", nil
		}
		if _, err := d.st.PutRecordIf(ctx, r, Running); err != nil {
			return err
		}
	}
	return nil
}

// endPlayed ends each running record whose session has ended as its row
// did: done, failed with why, or skipped by a person; a row the session
// never reached fails with the session's reason, unless the session ended
// needing a person, or unsure how its rows went (Played.Unsure): such a
// row may have been done, and a caller sending a failed record again
// would play it twice, so it ends needs_person. Records whose session the
// Console never kept, as when it stopped between marking them and starting
// it, are queued again.
func (d *Dispatcher) endPlayed(ctx context.Context) error {
	running, err := d.st.RunningRecords(ctx)
	if err != nil {
		return err
	}
	bySession := map[string][]Record{}
	for _, r := range running {
		bySession[r.SessionID] = append(bySession[r.SessionID], r)
	}
	for _, id := range slices.Sorted(maps.Keys(bySession)) {
		p, err := d.console.Played(ctx, id)
		switch {
		case errors.Is(err, ErrGone):
			if err := d.requeue(ctx, bySession[id]); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		case !p.Ended:
			continue
		}
		for _, r := range bySession[id] {
			t, err := d.st.Trigger(ctx, r.TriggerID)
			if err != nil {
				return err
			}
			status, why := Failed, "the session ended before this row: "+p.Reason
			switch {
			case p.Unsure:
				status, why = NeedsPerson, "whether this row was done is not known: "+p.Reason
			case p.Begun[r.Row]:
				status, why = NeedsPerson, "the session ended while it played this row, so whether it was done is not known: "+p.Reason
			case p.Outcome == protocol.OutcomeNeedsPerson:
				status = NeedsPerson
			}
			if row, ok := p.Rows[r.Row]; ok {
				status, why = Ended(row.Outcome, row.Text)
			}
			if err := d.end(ctx, t, r, status, why); err != nil {
				return err
			}
		}
	}
	return nil
}

// end ends record r of trigger t with status and why, its fields masked
// out of why (Mask) and dropped; its callback is due now when t has one.
func (d *Dispatcher) end(ctx context.Context, t Trigger, r Record, status, why string) error {
	r.Status, r.Message, r.Fields = status, Mask(why, r.Fields), nil
	if t.CallbackURL != "" && !t.Revoked {
		r.CallbackDue = d.now()
	}
	return d.st.PutRecord(ctx, r)
}

// CallBack starts sending the callbacks due, each trigger's in its own
// goroutine, and returns without waiting for them, so a caller slow to
// answer holds up only its own: the next turn starts no second send of a
// trigger whose last is still under way, and sends every other's. Each
// goes to the trigger's callback address, signed with its callback
// secret, the record's end with its context and no field. One the caller
// answers with 2xx is heard; another is tried again as Retry says, then
// given up, why kept on the record. A trigger's first callback not heard
// leaves its others for the next turn, as its address is likely down.
// Each attempt is in the audit log; what goes wrong is logged.
func (d *Dispatcher) CallBack(ctx context.Context) error {
	due, err := d.st.DueCallbacks(ctx, d.now(), RowsPerSession)
	if err != nil {
		return err
	}
	byTrigger := map[string][]Record{}
	for _, r := range due {
		byTrigger[r.TriggerID] = append(byTrigger[r.TriggerID], r)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, records := range byTrigger {
		if d.sending[id] {
			continue
		}
		d.sending[id] = true
		d.sends.Go(func() {
			if err := d.callBackFor(ctx, id, records); err != nil && ctx.Err() == nil {
				d.lg.Printf("triggers: trigger %s: %v", id, err)
			}
			d.mu.Lock()
			delete(d.sending, id)
			d.mu.Unlock()
		})
	}
	return nil
}

// Wait waits for the callbacks under way to end, as Run does once its
// context ends.
func (d *Dispatcher) Wait() {
	d.sends.Wait()
}

// callBackFor sends trigger id's callbacks due, records, in order, until
// one is not heard.
func (d *Dispatcher) callBackFor(ctx context.Context, id string, records []Record) error {
	t, err := d.st.Trigger(ctx, id)
	if err != nil {
		return err
	}
	for _, r := range records {
		if t.Revoked || t.CallbackURL == "" {
			r.CallbackDue = time.Time{}
			if err := d.st.PutCallback(ctx, r); err != nil {
				return err
			}
			continue
		}
		r.Attempts++
		r.CallbackError = ""
		if err := d.send(ctx, t, r); err != nil {
			r.CallbackError = err.Error()
		}
		r.CallbackDue = time.Time{}
		if wait, again := Retry(r.Attempts); r.CallbackError != "" && again {
			r.CallbackDue = d.now().Add(wait)
		}
		said := "heard"
		if r.CallbackError != "" {
			said = "not heard: " + r.CallbackError
		}
		d.console.Audit(ctx, "trigger "+t.ID, "trigger.callback", t.ID, fmt.Sprintf("record %s, %s, attempt %d: %s", r.ID, r.Status, r.Attempts, said))
		if err := d.st.PutCallback(ctx, r); err != nil {
			return err
		}
		if r.CallbackError != "" {
			return nil
		}
	}
	return nil
}

// send sends record r's callback to trigger t's address, signed with its
// callback secret: {trigger, workflow, record, status, message, session,
// at, context}, never a field.
func (d *Dispatcher) send(ctx context.Context, t Trigger, r Record) error {
	body, err := json.Marshal(map[string]any{"trigger": t.ID, "workflow": t.WorkflowID, "record": r.ID, "status": r.Status,
		"message": r.Message, "session": r.SessionID, "at": d.now().UTC(), "context": r.Context})
	if err != nil {
		return err
	}
	ts := d.now().Unix()
	return d.console.Post(ctx, t.CallbackURL, body, ts, Sign(t.CallbackSecret, ts, body))
}

// Playable says why workflow wf, whose id is id, cannot be a trigger's: an
// input with no default but its rows, as a trigger's records give only
// rows. Whether it must take rows is its callers' to say.
func Playable(id string, wf *workflows.Workflow) error {
	for _, in := range wf.Inputs {
		if in.Type != workflows.TypeRows && in.Default == nil {
			return fmt.Errorf("workflow %s's input %s has no default, and a trigger's records give only rows", id, in.Name)
		}
	}
	return nil
}

// Unplayable is why workflow wf cannot play record r as a row, its fields
// masked out of it, or "".
func Unplayable(wf *workflows.Workflow, r Record) string {
	if _, err := wf.Bind(nil, []map[string]string{r.Fields}); err != nil {
		return "the workflow cannot take the record: " + Mask(err.Error(), r.Fields)
	}
	return ""
}

// sessionID is a new session's id, such as "s_5e1f0a9b2c3d4e7f", made as
// the Console makes those a person starts: lower case, as the protocol
// asks of a session's id.
func sessionID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return "s_" + hex.EncodeToString(b)
}
