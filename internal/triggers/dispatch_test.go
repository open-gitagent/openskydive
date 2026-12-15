// Tests for the dispatcher, against the store in memory and a pretend
// Console: records ended as their rows did, callbacks sent per trigger,
// and records a revoke failed never taken by a session.

package triggers_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/triggers"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// banking is the workflow the pretend Console's triggers play: a row for
// each bank account.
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

// pretendConsole is a Console for the dispatcher's tests: every trigger's
// workflow is banking; reading it first runs meanwhile, when set, as
// another change made while the dispatcher works; a session started is
// kept; played says how each session stands, running when it is not
// there; and each callback posted is kept, answered by down when set.
type pretendConsole struct {
	meanwhile func()
	file      string // the workflow's file, banking when ""
	refuse    error  // what Start answers, nil to start
	played    map[string]triggers.Played
	forgets   bool // a session not in played was never kept
	down      map[string]bool
	// hold keeps a callback to its address from being answered until the
	// channel is closed; heard is told each address answered.
	hold  map[string]chan struct{}
	heard chan string

	mu      sync.Mutex
	started []triggers.Start
	posted  []string
}

// Running says no computer plays a session.
func (c *pretendConsole) Running(context.Context) (map[string]bool, error) {
	return map[string]bool{}, nil
}

// Recording says no person records.
func (c *pretendConsole) Recording(string) bool { return false }

// Workflow is file, or banking, after meanwhile runs.
func (c *pretendConsole) Workflow(context.Context, string) (*workflows.Workflow, error) {
	if c.meanwhile != nil {
		c.meanwhile()
	}
	return workflows.Parse([]byte(cmp.Or(c.file, banking)))
}

// Start keeps s, and answers refuse.
func (c *pretendConsole) Start(_ context.Context, s triggers.Start) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.started = append(c.started, s)
	return c.refuse
}

// Played is how played says session id stands: running, or never kept
// when forgets is set.
func (c *pretendConsole) Played(_ context.Context, id string) (triggers.Played, error) {
	p, ok := c.played[id]
	if !ok && c.forgets {
		return p, triggers.ErrGone
	}
	return p, nil
}

// Post keeps url, answered once hold lets it, and fails when down says its
// caller is down.
func (c *pretendConsole) Post(_ context.Context, url string, _ []byte, _ int64, _ string) error {
	if held, ok := c.hold[url]; ok {
		<-held
	}
	c.mu.Lock()
	c.posted = append(c.posted, url)
	c.mu.Unlock()
	if c.heard != nil {
		c.heard <- url
	}
	if c.down[url] {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// Audit keeps nothing.
func (c *pretendConsole) Audit(context.Context, string, string, string, string) {}

// keep saves a trigger with id whose callbacks go to callback, and queues
// records with ids for it.
func keep(t *testing.T, st *store.Memory, id, callback string, ids ...string) {
	t.Helper()
	ctx := context.Background()
	if err := st.SaveTrigger(ctx, triggers.Trigger{ID: id, WorkflowID: "w_1", Name: id, ComputerID: "c_" + id, CallbackURL: callback,
		Secret: "trs_" + id, CallbackSecret: "tcs_" + id}); err != nil {
		t.Fatal(err)
	}
	var rs []triggers.Record
	for _, r := range ids {
		rs = append(rs, triggers.Record{ID: r, Fields: map[string]string{"bank": "Harbor Savings Bank", "account_number": "4410003"}, Status: triggers.Queued})
	}
	if _, err := st.AddRecords(ctx, id, rs); err != nil {
		t.Fatal(err)
	}
}

// status is record id of trigger's status, and why.
func status(t *testing.T, st *store.Memory, trigger, id string) (string, string) {
	t.Helper()
	r, err := st.TriggerRecord(context.Background(), trigger, id)
	if err != nil {
		t.Fatal(err)
	}
	return r.Status, r.Message
}

// quiet is a logger for tests that do not look at what is logged.
var quiet = log.New(io.Discard, "", 0)

// TestRecordsARevokeFailedAreNotPlayed checks that records a revoke fails
// while the dispatcher is about to take them stay failed, and no session
// starts with them.
func TestRecordsARevokeFailedAreNotPlayed(t *testing.T) {
	st := store.NewMemory()
	keep(t, st, "trg_1", "https://hooks.example.com/bank", "r1")
	ctx := context.Background()
	c := &pretendConsole{}
	c.meanwhile = func() {
		queued, _ := st.QueuedRecords(ctx, "trg_1", 10)
		for _, r := range queued {
			r.Status, r.Message, r.Fields = triggers.Failed, "the trigger was revoked before it played", nil
			st.PutRecordIf(ctx, r, triggers.Queued)
		}
	}
	d := triggers.NewDispatcher(st, c, quiet, time.Now)
	if err := d.Play(ctx); err != nil {
		t.Fatal(err)
	}
	if got, why := status(t, st, "trg_1", "r1"); got != triggers.Failed {
		t.Errorf("the record revoked meanwhile is %s (%s); want it failed", got, why)
	}
	if len(c.started) != 0 {
		t.Errorf("a session started with records a revoke failed: %+v", c.started)
	}
}

// TestARowASessionLeftUnsaidIsNotFailed checks that when the Console ended
// a session its computer had started without the computer saying how it
// ended, as when the computer was removed, a row it gave no end of ends
// needs_person, never failed, as it may have been done and a caller
// sending a failed record again would play it twice; while a row it ended
// ends as it did.
func TestARowASessionLeftUnsaidIsNotFailed(t *testing.T) {
	st := store.NewMemory()
	keep(t, st, "trg_1", "https://hooks.example.com/bank", "r1", "r2")
	ctx := context.Background()
	c := &pretendConsole{}
	d := triggers.NewDispatcher(st, c, quiet, time.Now)
	if err := d.Play(ctx); err != nil || len(c.started) != 1 {
		t.Fatalf("started %+v, %v", c.started, err)
	}
	c.played = map[string]triggers.Played{c.started[0].ID: {Ended: true, Outcome: protocol.OutcomeFailed, Unsure: true,
		Reason: "the computer was removed before every event of the session was kept",
		Rows:   map[int]triggers.RowEnd{1: {Outcome: protocol.OutcomeDone}}}}
	if err := d.Play(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := status(t, st, "trg_1", "r1"); got != triggers.Done {
		t.Errorf("the row the session ended is %s; want done", got)
	}
	if got, why := status(t, st, "trg_1", "r2"); got != triggers.NeedsPerson {
		t.Errorf("the row the session gave no end of is %s (%s); want needs_person", got, why)
	}
}

// TestOneTriggersCallersBeingDownHoldsUpNoOther checks that a trigger with
// more callbacks due than are sent at once, its caller down, does not keep
// another trigger's callback, due later, from being sent at the same tick.
func TestOneTriggersCallersBeingDownHoldsUpNoOther(t *testing.T) {
	st := store.NewMemory()
	ctx := context.Background()
	now := time.Now()
	var many []string
	for i := range triggers.RowsPerSession + 20 {
		many = append(many, fmt.Sprintf("a%03d", i))
	}
	keep(t, st, "trg_a", "https://down.example.com/bank", many...)
	keep(t, st, "trg_b", "https://up.example.com/bank", "b1")
	ended := func(trigger string, ids []string, at time.Time) {
		for _, id := range ids {
			if err := st.PutRecord(ctx, triggers.Record{TriggerID: trigger, ID: id, Status: triggers.Done, CallbackDue: at}); err != nil {
				t.Fatal(err)
			}
		}
	}
	ended("trg_a", many, now.Add(-time.Hour))
	ended("trg_b", []string{"b1"}, now.Add(-time.Minute))
	c := &pretendConsole{down: map[string]bool{"https://down.example.com/bank": true}}
	d := triggers.NewDispatcher(st, c, quiet, func() time.Time { return now })
	if err := d.CallBack(ctx); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	if !slices.Contains(c.posted, "https://up.example.com/bank") {
		t.Errorf("posted %v; want trg_b's callback sent while trg_a's caller is down", c.posted)
	}
}

// TestARecordOfARevokedTriggerIsNotQueuedAgain checks that a record whose
// session never came to be, its trigger revoked meanwhile, fails rather
// than wait in a queue no session ever takes from again.
func TestARecordOfARevokedTriggerIsNotQueuedAgain(t *testing.T) {
	st := store.NewMemory()
	keep(t, st, "trg_1", "https://hooks.example.com/bank", "r1")
	ctx := context.Background()
	if err := st.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: "r1", Status: triggers.Running, SessionID: "s_never", Row: 1}); err != nil {
		t.Fatal(err)
	}
	tr, _ := st.Trigger(ctx, "trg_1")
	tr.Revoked = true
	if err := st.SaveTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if err := triggers.NewDispatcher(st, &pretendConsole{forgets: true}, quiet, time.Now).Play(ctx); err != nil {
		t.Fatal(err)
	}
	if got, why := status(t, st, "trg_1", "r1"); got != triggers.Failed {
		t.Errorf("the record of a revoked trigger is %s (%s); want failed", got, why)
	}
}

// noRows is a workflow that takes no rows, played at its trigger's times.
const noRows = `name: Daily report
system: windows
steps:
  - {id: open, action: Open the app., open: {app: Bank}}
`

// failingFire is the store in memory whose first claim of a trigger's time
// fails, as a database that hiccups would.
type failingFire struct {
	*store.Memory
	failed bool
}

// FireTrigger fails the first time, then claims as the store does.
func (f *failingFire) FireTrigger(ctx context.Context, id string, was, at time.Time) (bool, error) {
	if !f.failed {
		f.failed = true
		return false, errors.New("the database hiccupped")
	}
	return f.Memory.FireTrigger(ctx, id, was, at)
}

// TestAScheduledTimePlaysOnceOnAPool checks that a scheduled time of a
// trigger with several free computers plays on one of them alone, once,
// though its claim failed at first and it is asked again at later ticks.
func TestAScheduledTimePlaysOnceOnAPool(t *testing.T) {
	st := &failingFire{Memory: store.NewMemory()}
	ctx := context.Background()
	now := time.Date(2026, 11, 23, 9, 30, 0, 0, time.UTC)
	if err := st.SaveTrigger(ctx, triggers.Trigger{ID: "trg_s", WorkflowID: "w_1", Name: "Daily", ComputerID: "c_1", MoreComputerIDs: []string{"c_2", "c_3"},
		Secret: "trs_s", CallbackSecret: "tcs_s", Schedule: &triggers.Schedule{Times: []string{"09:00"}}, FiredAt: now.Add(-24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	c := &pretendConsole{file: noRows}
	d := triggers.NewDispatcher(st, c, quiet, func() time.Time { return now })
	for range 3 {
		d.Play(ctx)
		now = now.Add(time.Minute)
	}
	if len(c.started) != 1 {
		t.Errorf("one time of the schedule started %d sessions: %+v", len(c.started), c.started)
	}
}

// TestAScheduledTimeAComputerCannotTakeNowPlaysOnAnother checks that a
// time a busy computer could not take is given back, and another of the
// trigger's computers plays it, once.
func TestAScheduledTimeAComputerCannotTakeNowPlaysOnAnother(t *testing.T) {
	st := store.NewMemory()
	ctx := context.Background()
	now := time.Date(2026, 11, 23, 9, 30, 0, 0, time.UTC)
	if err := st.SaveTrigger(ctx, triggers.Trigger{ID: "trg_s", WorkflowID: "w_1", Name: "Daily", ComputerID: "c_1", MoreComputerIDs: []string{"c_2"},
		Secret: "trs_s", CallbackSecret: "tcs_s", Schedule: &triggers.Schedule{Times: []string{"09:00"}}, FiredAt: now.Add(-24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	c := &busyFirst{pretendConsole: pretendConsole{file: noRows}, busy: "c_1"}
	if err := triggers.NewDispatcher(st, c, quiet, func() time.Time { return now }).Play(ctx); err != nil {
		t.Fatal(err)
	}
	if len(c.started) != 2 || c.started[1].Computer != "c_2" {
		t.Errorf("asked %+v; want c_1, busy, then c_2", c.started)
	}
	if got, _ := st.Trigger(ctx, "trg_s"); !got.FiredAt.Equal(time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("fired %s; want the time kept as played", got.FiredAt)
	}
}

// busyFirst is a pretend Console whose computer busy answers not now.
type busyFirst struct {
	pretendConsole
	busy string
}

// Start keeps s, and refuses it, not now, on the busy computer.
func (c *busyFirst) Start(ctx context.Context, s triggers.Start) error {
	c.pretendConsole.Start(ctx, s)
	if s.Computer == c.busy {
		return triggers.ErrNotNow
	}
	return nil
}

// TestARevokedTriggersQueuedRecordsFailAtTheNextTick checks that a record
// left queued under a revoked trigger, as by a call that raced the revoke,
// fails at the next tick rather than wait for good.
func TestARevokedTriggersQueuedRecordsFailAtTheNextTick(t *testing.T) {
	st := store.NewMemory()
	keep(t, st, "trg_1", "https://hooks.example.com/bank", "r1")
	ctx := context.Background()
	if err := st.RevokeTrigger(ctx, "trg_1"); err != nil {
		t.Fatal(err)
	}
	c := &pretendConsole{}
	if err := triggers.NewDispatcher(st, c, quiet, time.Now).Play(ctx); err != nil {
		t.Fatal(err)
	}
	if got, why := status(t, st, "trg_1", "r1"); got != triggers.Failed || len(c.started) != 0 {
		t.Errorf("the queued record of a revoked trigger is %s (%s), %d sessions started; want failed, none", got, why, len(c.started))
	}
}

// TestAPoolWhoseComputersAreAllGoneFailsItsRecords checks that a trigger
// whose every computer was removed fails its records, with their callback,
// rather than keep them queued for good.
func TestAPoolWhoseComputersAreAllGoneFailsItsRecords(t *testing.T) {
	st := store.NewMemory()
	ctx := context.Background()
	if err := st.SaveTrigger(ctx, triggers.Trigger{ID: "trg_p", WorkflowID: "w_1", Name: "p", ComputerID: "c_1", MoreComputerIDs: []string{"c_2"},
		CallbackURL: "https://hooks.example.com/bank", Secret: "trs_p", CallbackSecret: "tcs_p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRecords(ctx, "trg_p", []triggers.Record{{ID: "r1", Fields: map[string]string{"bank": "Harbor", "account_number": "4410003"}, Status: triggers.Queued}}); err != nil {
		t.Fatal(err)
	}
	c := &pretendConsole{refuse: triggers.ErrGone}
	now := time.Now()
	d := triggers.NewDispatcher(st, c, quiet, func() time.Time { return now })
	for i := range 5 {
		now = now.Add(time.Duration(i) * 2 * time.Minute)
		if err := d.Play(ctx); err != nil {
			t.Fatal(err)
		}
	}
	r, err := st.TriggerRecord(ctx, "trg_p", "r1")
	if err != nil || r.Status != triggers.Failed || r.CallbackDue.IsZero() {
		t.Errorf("the record of a pool whose computers are all gone: %+v, %v; want failed, its callback due", r, err)
	}
}

// TestASlowCallerHoldsUpNoOtherTriggersCallbacks checks that a turn of
// callbacks does not wait for a caller slow to answer: another trigger's
// callback is heard meanwhile, and the next turn sends the slow one's no
// second time while the first is under way.
func TestASlowCallerHoldsUpNoOtherTriggersCallbacks(t *testing.T) {
	st := store.NewMemory()
	ctx := context.Background()
	now := time.Now()
	for id, url := range map[string]string{"trg_slow": "https://slow.example.com/bank", "trg_fast": "https://fast.example.com/bank"} {
		keep(t, st, id, url, "r1")
		if err := st.PutRecord(ctx, triggers.Record{TriggerID: id, ID: "r1", Status: triggers.Done, CallbackDue: now}); err != nil {
			t.Fatal(err)
		}
	}
	slow := make(chan struct{})
	c := &pretendConsole{hold: map[string]chan struct{}{"https://slow.example.com/bank": slow}, heard: make(chan string, 4)}
	d := triggers.NewDispatcher(st, c, quiet, func() time.Time { return now })
	turned := make(chan error)
	go func() { turned <- d.CallBack(ctx) }()
	select {
	case err := <-turned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a turn of callbacks waited for the slow caller")
	}
	select {
	case url := <-c.heard:
		if url != "https://fast.example.com/bank" {
			t.Errorf("heard %s first; want the fast caller while the slow one is held", url)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the fast caller was not heard while the slow one was held")
	}
	if err := d.CallBack(ctx); err != nil {
		t.Fatal(err)
	}
	close(slow)
	d.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := slices.Index(c.posted, "https://slow.example.com/bank"); n < 0 || slices.Contains(c.posted[n+1:], "https://slow.example.com/bank") {
		t.Errorf("posted %v; want the slow caller once", c.posted)
	}
}

// TestARecordWhoseSessionWasNeverKeptIsQueuedAgain checks that a record
// marked running under a session the Console never kept, as when it
// stopped between marking it and starting the session, goes back to the
// queue, its session forgotten, to play later.
func TestARecordWhoseSessionWasNeverKeptIsQueuedAgain(t *testing.T) {
	st := store.NewMemory()
	keep(t, st, "trg_1", "https://hooks.example.com/bank", "r1")
	ctx := context.Background()
	if err := st.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: "r1", Status: triggers.Running, SessionID: "s_never", Row: 1}); err != nil {
		t.Fatal(err)
	}
	if err := triggers.NewDispatcher(st, &pretendConsole{forgets: true}, quiet, time.Now).Play(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := st.TriggerRecord(ctx, "trg_1", "r1"); err != nil || r.Status != triggers.Queued || r.SessionID != "" || r.Row != 0 {
		t.Errorf("the record of a session never kept: %+v, %v; want it queued again, its session forgotten", r, err)
	}
}
