// A workflow's triggers and the records their calls hand over, in
// Postgres.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-gitagent/openskydive/internal/triggers"
)

// triggerColumns and recordColumns are the columns scanTrigger and
// scanRecord read, in their order.
const (
	triggerColumns = `id, workflow_id, name, computer_id, agent_id, callback_url, secret, callback_secret, revoked, created_at, schedule, fired_at, more_computers`
	recordColumns  = `trigger_id, id, fields, context, status, message, session_id, row_number, received_at, attempts, callback_due, callback_error`
)

// SaveTrigger keeps t, a new one or a change to one kept. A revoke is for
// good: a change saved after it, as a rotate read before it, leaves the
// trigger revoked; and when it last fired never goes back, so such a
// change never plays a time again.
func (p *Postgres) SaveTrigger(ctx context.Context, t triggers.Trigger) error {
	var schedule []byte
	if t.Schedule != nil {
		b, err := json.Marshal(t.Schedule)
		if err != nil {
			return fmt.Errorf("keep trigger %s: %w", t.ID, err)
		}
		schedule = b
	}
	var fired *time.Time
	if !t.FiredAt.IsZero() {
		fired = &t.FiredAt
	}
	more := t.MoreComputerIDs
	if more == nil {
		more = []string{}
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO triggers (id, workflow_id, name, computer_id, agent_id, callback_url, secret, callback_secret, revoked, schedule, fired_at, more_computers)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET name = $3, computer_id = $4, agent_id = $5, callback_url = $6, secret = $7, callback_secret = $8,
			revoked = triggers.revoked OR $9, schedule = $10, fired_at = GREATEST(triggers.fired_at, $11), more_computers = $12`,
		t.ID, t.WorkflowID, t.Name, t.ComputerID, t.AgentID, t.CallbackURL, p.seal(t.Secret, boundTo("triggers.secret", t.ID)),
		p.seal(t.CallbackSecret, boundTo("triggers.callback_secret", t.ID)), t.Revoked, schedule, fired, more)
	if err != nil {
		return fmt.Errorf("keep trigger %s: %w", t.ID, err)
	}
	return nil
}

// FireTrigger moves when trigger id last fired from was to at, only while
// it is still was, and says whether it did. It changes nothing else.
func (p *Postgres) FireTrigger(ctx context.Context, id string, was, at time.Time) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE triggers SET fired_at = $3 WHERE id = $1 AND fired_at IS NOT DISTINCT FROM $2`, id, orNull(was), orNull(at))
	if err != nil {
		return false, fmt.Errorf("keep when trigger %s played: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}

// orNull is t for a column that may be NULL: nil for zero.
func orNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// RotateTrigger keeps trigger id's two new secrets, and nothing else.
func (p *Postgres) RotateTrigger(ctx context.Context, id, secret, callbackSecret string) error {
	return p.changeTrigger(ctx, id, "rotate", "secret = $2, callback_secret = $3",
		p.seal(secret, boundTo("triggers.secret", id)), p.seal(callbackSecret, boundTo("triggers.callback_secret", id)))
}

// MoveTrigger keeps trigger id's computers, its first and its others, and
// nothing else.
func (p *Postgres) MoveTrigger(ctx context.Context, id, computer string, more []string) error {
	if more == nil {
		more = []string{}
	}
	return p.changeTrigger(ctx, id, "move", "computer_id = $2, more_computers = $3", computer, more)
}

// RevokeTrigger keeps trigger id revoked, for good, and nothing else.
func (p *Postgres) RevokeTrigger(ctx context.Context, id string) error {
	return p.changeTrigger(ctx, id, "revoke", "revoked = true")
}

// changeTrigger sets, on trigger id, what set says, with args after the
// id; what names the change for its error.
func (p *Postgres) changeTrigger(ctx context.Context, id, what, set string, args ...any) error {
	tag, err := p.pool.Exec(ctx, "UPDATE triggers SET "+set+" WHERE id = $1", append([]any{id}, args...)...)
	switch {
	case err != nil:
		return fmt.Errorf("%s trigger %s: %w", what, id, err)
	case tag.RowsAffected() == 0:
		return fmt.Errorf("%w: trigger %s", ErrNotFound, id)
	}
	return nil
}

// Trigger returns the trigger with id.
func (p *Postgres) Trigger(ctx context.Context, id string) (triggers.Trigger, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+triggerColumns+" FROM triggers WHERE id = $1", id)
	if err != nil {
		return triggers.Trigger{}, fmt.Errorf("read trigger %s: %w", id, err)
	}
	t, err := pgx.CollectExactlyOneRow(rows, p.scanTrigger)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return triggers.Trigger{}, fmt.Errorf("%w: trigger %s", ErrNotFound, id)
	case err != nil:
		return triggers.Trigger{}, fmt.Errorf("read trigger %s: %w", id, err)
	}
	return t, nil
}

// Triggers returns every trigger, the newest first.
func (p *Postgres) Triggers(ctx context.Context) ([]triggers.Trigger, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+triggerColumns+" FROM triggers ORDER BY created_at DESC, id")
	if err != nil {
		return nil, fmt.Errorf("list the triggers: %w", err)
	}
	list, err := pgx.CollectRows(rows, p.scanTrigger)
	if err != nil {
		return nil, fmt.Errorf("list the triggers: %w", err)
	}
	return list, nil
}

// scanTrigger reads one trigger's row, its secrets opened.
func (p *Postgres) scanTrigger(row pgx.CollectableRow) (triggers.Trigger, error) {
	var t triggers.Trigger
	var secret, callback, schedule []byte
	var fired *time.Time
	if err := row.Scan(&t.ID, &t.WorkflowID, &t.Name, &t.ComputerID, &t.AgentID, &t.CallbackURL, &secret, &callback, &t.Revoked, &t.CreatedAt,
		&schedule, &fired, &t.MoreComputerIDs); err != nil {
		return t, err
	}
	t.CreatedAt = t.CreatedAt.UTC()
	if fired != nil {
		t.FiredAt = fired.UTC()
	}
	if schedule != nil {
		t.Schedule = &triggers.Schedule{}
		if err := json.Unmarshal(schedule, t.Schedule); err != nil {
			return t, fmt.Errorf("trigger %s's schedule: %w", t.ID, err)
		}
	}
	var err error
	if t.Secret, err = p.open(secret, boundTo("triggers.secret", t.ID)); err != nil {
		return t, fmt.Errorf("trigger %s's secret: %w", t.ID, err)
	}
	if t.CallbackSecret, err = p.open(callback, boundTo("triggers.callback_secret", t.ID)); err != nil {
		return t, fmt.Errorf("trigger %s's callback secret: %w", t.ID, err)
	}
	return t, nil
}

// sentAgain are the statuses of a record that a call sending its id again
// queues again: it ended not done, and the calling system sends it again,
// corrected or to try once more. A record queued, playing or done is the
// same call again, which changes nothing.
var sentAgain = []string{triggers.Failed, triggers.NeedsPerson, triggers.Skipped}

// AddRecords keeps the records of trigger rs that it has not, or whose
// record ended not done, which go at the end as new; it says of each
// whether it was kept. Any other record whose id the trigger has is a
// repeat, kept as it was.
func (p *Postgres) AddRecords(ctx context.Context, trigger string, rs []triggers.Record) ([]bool, error) {
	fresh := make([]bool, len(rs))
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// The trigger's row is held until the records are kept, so a
		// revoke either comes first, and none is kept, or waits, and then
		// finds them queued.
		var revoked bool
		err := tx.QueryRow(ctx, "SELECT revoked FROM triggers WHERE id = $1 FOR SHARE", trigger).Scan(&revoked)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("%w: trigger %s", ErrNotFound, trigger)
		case err != nil:
			return err
		case revoked:
			return triggers.ErrRevoked
		}
		for i, r := range rs {
			fields, err := p.sealFields(trigger, r.ID, r.Fields)
			if err != nil {
				return err
			}
			var received *time.Time
			if !r.ReceivedAt.IsZero() {
				received = &r.ReceivedAt
			}
			// A record that ended not done is queued again, at the end,
			// as a new one; any other is the same call again.
			tag, err := tx.Exec(ctx, `INSERT INTO trigger_records (trigger_id, id, fields, context, status, received_at)
				VALUES ($1, $2, $3, $4, $5, coalesce($7::timestamptz, now()))
				ON CONFLICT (trigger_id, id) DO UPDATE SET fields = $3, context = $4, status = $5, message = '', session_id = '',
					row_number = 0, received_at = GREATEST(coalesce($7::timestamptz, now()), trigger_records.received_at + interval '1 microsecond'),
					attempts = 0, callback_due = NULL, callback_error = '',
					seq = nextval(pg_get_serial_sequence('trigger_records', 'seq'))
				WHERE trigger_records.status = ANY($6)`, trigger, r.ID, fields, r.Context, r.Status, sentAgain, received)
			if err != nil {
				return err
			}
			fresh[i] = tag.RowsAffected() == 1
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("keep the records of trigger %s: %w", trigger, err)
	}
	return fresh, nil
}

// TriggerRecord returns trigger's record with id.
func (p *Postgres) TriggerRecord(ctx context.Context, trigger, id string) (triggers.Record, error) {
	list, err := p.records(ctx, "read the record", "trigger_records WHERE trigger_id = $1 AND id = $2", trigger, id)
	switch {
	case err != nil:
		return triggers.Record{}, err
	case len(list) == 0:
		return triggers.Record{}, fmt.Errorf("%w: record %s of trigger %s", ErrNotFound, id, trigger)
	}
	return list[0], nil
}

// Records returns trigger's newest limit records, the newest first,
// without their fields.
func (p *Postgres) Records(ctx context.Context, trigger string, limit int) ([]triggers.Record, error) {
	list, err := p.records(ctx, "list the records", "trigger_records WHERE trigger_id = $1 ORDER BY seq DESC LIMIT $2", trigger, limit)
	for i := range list {
		list[i].Fields = nil
	}
	return list, err
}

// QueuedRecords returns trigger's first limit queued records, the oldest
// first, with their fields.
func (p *Postgres) QueuedRecords(ctx context.Context, trigger string, limit int) ([]triggers.Record, error) {
	return p.records(ctx, "list the queued records", "trigger_records WHERE trigger_id = $1 AND status = $2 ORDER BY seq LIMIT $3", trigger, triggers.Queued, limit)
}

// RunningRecords returns every trigger's records a session is playing,
// in the order they came.
func (p *Postgres) RunningRecords(ctx context.Context) ([]triggers.Record, error) {
	return p.records(ctx, "list the running records", "trigger_records WHERE status = $1 ORDER BY seq", triggers.Running)
}

// DueCallbacks returns, of each trigger, the first limit records whose
// callback is due by now, the longest due first, so one trigger's many,
// its caller down, never hide another's.
func (p *Postgres) DueCallbacks(ctx context.Context, now time.Time, limit int) ([]triggers.Record, error) {
	return p.records(ctx, "list the callbacks due", `(SELECT `+recordColumns+`, seq,
		row_number() OVER (PARTITION BY trigger_id ORDER BY callback_due, seq) AS place
		FROM trigger_records WHERE callback_due <= $1) due WHERE place <= $2 ORDER BY callback_due, seq`, now, limit)
}

// PutCallback keeps the state of record r's callback, its attempts, when
// it is due again and why it was not heard, while the record is still the
// play r is, by its status and when it was received: a record sent again
// meanwhile, queued again or played again, is left as it is, as the
// callback was of its last play.
func (p *Postgres) PutCallback(ctx context.Context, r triggers.Record) error {
	var due *time.Time
	if !r.CallbackDue.IsZero() {
		due = &r.CallbackDue
	}
	_, err := p.pool.Exec(ctx, `UPDATE trigger_records SET attempts = $4, callback_due = $5, callback_error = $6
		WHERE trigger_id = $1 AND id = $2 AND status = $3 AND received_at = $7`, r.TriggerID, r.ID, r.Status, r.Attempts, due, r.CallbackError, r.ReceivedAt)
	if err != nil {
		return fmt.Errorf("keep the callback of record %s of trigger %s: %w", r.ID, r.TriggerID, err)
	}
	return nil
}

// PutRecord keeps r as it now is: its fields (nil drops them), status,
// message, session and row, and its callback's state.
func (p *Postgres) PutRecord(ctx context.Context, r triggers.Record) error {
	kept, err := p.putRecord(ctx, r, "")
	if err == nil && !kept {
		return fmt.Errorf("%w: record %s of trigger %s", ErrNotFound, r.ID, r.TriggerID)
	}
	return err
}

// PutRecordIf keeps r as PutRecord does while the record's status is still
// was, and says whether it kept it.
func (p *Postgres) PutRecordIf(ctx context.Context, r triggers.Record, was string) (bool, error) {
	return p.putRecord(ctx, r, " AND status = $11", was)
}

// putRecord keeps r where its row also meets guard, with guard's args,
// and says whether a row was kept.
func (p *Postgres) putRecord(ctx context.Context, r triggers.Record, guard string, args ...any) (bool, error) {
	fields, err := p.sealFields(r.TriggerID, r.ID, r.Fields)
	if err != nil {
		return false, err
	}
	var due *time.Time
	if !r.CallbackDue.IsZero() {
		due = &r.CallbackDue
	}
	tag, err := p.pool.Exec(ctx, `UPDATE trigger_records SET fields = $3, status = $4, message = $5, session_id = $6, row_number = $7,
		attempts = $8, callback_due = $9, callback_error = $10 WHERE trigger_id = $1 AND id = $2`+guard,
		append([]any{r.TriggerID, r.ID, fields, r.Status, r.Message, r.SessionID, r.Row, r.Attempts, due, r.CallbackError}, args...)...)
	if err != nil {
		return false, fmt.Errorf("keep record %s of trigger %s: %w", r.ID, r.TriggerID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// records returns the records from says, a table or a query and what
// follows it, with its args; what names the read for its error.
func (p *Postgres) records(ctx context.Context, what, from string, args ...any) ([]triggers.Record, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+recordColumns+" FROM "+from, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	list, err := pgx.CollectRows(rows, p.scanRecord)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return list, nil
}

// scanRecord reads one record's row, its fields opened.
func (p *Postgres) scanRecord(row pgx.CollectableRow) (triggers.Record, error) {
	var r triggers.Record
	var fields []byte
	var due *time.Time
	if err := row.Scan(&r.TriggerID, &r.ID, &fields, &r.Context, &r.Status, &r.Message, &r.SessionID, &r.Row, &r.ReceivedAt,
		&r.Attempts, &due, &r.CallbackError); err != nil {
		return r, err
	}
	r.ReceivedAt = r.ReceivedAt.UTC()
	if due != nil {
		r.CallbackDue = due.UTC()
	}
	if len(fields) > 0 {
		plain, err := p.open(fields, boundTo("trigger_records.fields", r.TriggerID, r.ID))
		if err != nil {
			return r, fmt.Errorf("record %s's fields: %w", r.ID, err)
		}
		if err := json.Unmarshal([]byte(plain), &r.Fields); err != nil {
			return r, fmt.Errorf("record %s's fields: %w", r.ID, err)
		}
	}
	return r, nil
}

// sealFields seals the fields of trigger's record id, as they may hold
// sealed values, bound to the record; nil for none.
func (p *Postgres) sealFields(trigger, id string, fields map[string]string) ([]byte, error) {
	if fields == nil {
		return nil, nil
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("write the record's fields: %w", err)
	}
	return p.seal(string(b), boundTo("trigger_records.fields", trigger, id)), nil
}
