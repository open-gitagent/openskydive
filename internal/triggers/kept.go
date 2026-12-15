// A trigger and its records as they are kept, and the store that keeps
// them.

package triggers

import (
	"context"
	"errors"
	"time"
)

// Trigger is a workflow's trigger: another system's way to start it with
// no person in the Console, on a computer, as recorded or with an agent
// (AgentID "" for none). Secret signs that system's calls and
// CallbackSecret the Console's callbacks to CallbackURL; both are sealed at
// rest. A revoked trigger takes no call and calls nothing back.
type Trigger struct {
	ID         string
	WorkflowID string
	Name       string
	ComputerID string
	// MoreComputerIDs are the trigger's other computers, when it has a
	// pool of them: its records go to whichever of them all is free.
	MoreComputerIDs []string
	AgentID         string
	CallbackURL     string
	Secret          string
	CallbackSecret  string
	Revoked         bool
	CreatedAt       time.Time
	// Schedule is when the trigger plays, nil for as soon as its records
	// come; FiredAt the last of its times it played at, zero before any.
	Schedule *Schedule
	FiredAt  time.Time
}

// Computers are the trigger's computers, its first, then its others.
func (t Trigger) Computers() []string {
	return append([]string{t.ComputerID}, t.MoreComputerIDs...)
}

// Record is one record a trigger's call handed over: its id, the caller's
// own; its fields by the workflow's column, sealed at rest and kept only
// until the record ends (nil after); and the caller's context, echoed in
// callbacks, never given to a run or a model. Once kept it has a status,
// and why when it did not end done; the session and row it played in; and
// its callback: how many attempts were made, when the next is due (zero
// when none is), and why the last failed.
type Record struct {
	TriggerID     string
	ID            string
	Fields        map[string]string
	Context       string
	Status        string
	Message       string
	SessionID     string
	Row           int
	ReceivedAt    time.Time
	Attempts      int
	CallbackDue   time.Time
	CallbackError string
}

// ErrRevoked is the error of records handed to a trigger that was revoked:
// none is kept.
var ErrRevoked = errors.New("the trigger was revoked: it takes no call")

// Store keeps the triggers and their records (internal/store).
type Store interface {
	// SaveTrigger keeps t, a new one or a change to one kept. A revoke is
	// for good, and when it last fired never goes back.
	SaveTrigger(ctx context.Context, t Trigger) error
	// FireTrigger moves when trigger id last fired from was to at, only
	// while it is still was, changing nothing else, and says whether it
	// did: a time is so claimed by one play alone, and a claim given back
	// the same way. Zero is never fired.
	FireTrigger(ctx context.Context, id string, was, at time.Time) (bool, error)
	// RotateTrigger, MoveTrigger and RevokeTrigger each change one thing of
	// trigger id and nothing else, so one made from the trigger as read
	// before another never undoes it: its two secrets; its computers, the
	// first and the others; that it is revoked, for good.
	RotateTrigger(ctx context.Context, id, secret, callbackSecret string) error
	MoveTrigger(ctx context.Context, id, computer string, more []string) error
	RevokeTrigger(ctx context.Context, id string) error
	Trigger(ctx context.Context, id string) (Trigger, error)
	// Triggers are every trigger, the newest first.
	Triggers(ctx context.Context) ([]Trigger, error)
	// AddRecords keeps the records of trigger rs that it has not, or whose
	// record ended not done, which go at the end as new; it says of each
	// whether it was kept. Each is received when its ReceivedAt says (now
	// when zero), and after its last play. A revoked trigger keeps none:
	// ErrRevoked, whenever its revoke came.
	AddRecords(ctx context.Context, trigger string, rs []Record) ([]bool, error)
	TriggerRecord(ctx context.Context, trigger, id string) (Record, error)
	// Records are trigger's newest limit records, the newest first,
	// without their fields.
	Records(ctx context.Context, trigger string, limit int) ([]Record, error)
	// QueuedRecords are trigger's first limit queued records, the oldest
	// first, with their fields.
	QueuedRecords(ctx context.Context, trigger string, limit int) ([]Record, error)
	// RunningRecords are every trigger's records a session is playing, in
	// the order they came.
	RunningRecords(ctx context.Context) ([]Record, error)
	// DueCallbacks are the records whose callback is due by now, the
	// longest due first.
	DueCallbacks(ctx context.Context, now time.Time, limit int) ([]Record, error)
	// PutRecord keeps r as it now is: its fields (nil drops them), status,
	// message, session and row, and its callback's state.
	PutRecord(ctx context.Context, r Record) error
	// PutRecordIf keeps r as PutRecord does while the record's status is
	// still was, and says whether it kept it: a change made since, as a
	// session taking it or a revoke failing it, stays.
	PutRecordIf(ctx context.Context, r Record, was string) (bool, error)
	// PutCallback keeps the state of r's callback while the record is still
	// the play r is, by its status and when it was received.
	PutCallback(ctx context.Context, r Record) error
}
