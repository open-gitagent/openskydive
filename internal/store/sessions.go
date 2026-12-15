// The sessions and their events, in Postgres.

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// sessionColumns are a session's columns, in the order scanSession reads
// them, its rows counted last; sessionHeads the same with its rows counted
// but not read.
const (
	sessionColumns = `id, computer_id, workflow_id, workflow_version, agent_id, agent_version, rows,
	started_at, ended_at, outcome, reason, forgotten, trigger_id, trial_of, permission_mode, jsonb_array_length(rows)`
	sessionHeads = `id, computer_id, workflow_id, workflow_version, agent_id, agent_version, NULL::jsonb,
	started_at, ended_at, outcome, reason, forgotten, trigger_id, trial_of, permission_mode, jsonb_array_length(rows)`
)

// AddSession keeps a new session, started now.
func (p *Postgres) AddSession(ctx context.Context, s Session) error {
	rows := s.Rows
	if rows == nil {
		rows = []map[string]string{}
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO sessions (id, computer_id, workflow_id, workflow_version, agent_id, agent_version, rows, trigger_id, trial_of, permission_mode)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, s.ID, s.ComputerID, s.WorkflowID, s.WorkflowVersion, s.AgentID, s.AgentVersion, rows, s.TriggerID, s.TrialOf, s.PermissionMode)
	switch {
	case refused(err, keyTaken):
		return fmt.Errorf("%w: session %s", ErrConflict, s.ID)
	case err != nil:
		return fmt.Errorf("keep session %s: %w", s.ID, err)
	}
	return nil
}

// Sessions returns every session, the newest first.
func (p *Postgres) Sessions(ctx context.Context) ([]Session, error) {
	return p.sessions(ctx, "list the sessions", "SELECT "+sessionColumns+" FROM sessions ORDER BY started_at DESC, id DESC")
}

// NewestSessions returns the newest limit sessions, the newest first, of
// workflow alone when it is not "", their rows counted but not read. The
// trials of recordings' drafts, which are no runs, are among them only
// when trials is true.
func (p *Postgres) NewestSessions(ctx context.Context, workflow string, trials bool, limit int) ([]Session, error) {
	if workflow == "" {
		return p.sessions(ctx, "list the newest sessions",
			"SELECT "+sessionHeads+" FROM sessions WHERE $2 OR trial_of = '' ORDER BY started_at DESC, id DESC LIMIT $1", limit, trials)
	}
	return p.sessions(ctx, "list the newest sessions of workflow "+workflow,
		"SELECT "+sessionHeads+" FROM sessions WHERE workflow_id = $2 AND ($3 OR trial_of = '') ORDER BY started_at DESC, id DESC LIMIT $1", limit, workflow, trials)
}

// Trials returns the newest limit sessions that tried recording's draft,
// the newest first, their rows counted but not read.
func (p *Postgres) Trials(ctx context.Context, recording string, limit int) ([]Session, error) {
	return p.sessions(ctx, "list the trials of recording "+recording,
		"SELECT "+sessionHeads+" FROM sessions WHERE trial_of = $2 AND trial_of <> '' ORDER BY started_at DESC, id DESC LIMIT $1", limit, recording)
}

// Following returns the sessions Comm Head still has a record of: those
// whose events may still come, or whose record it is yet to delete.
func (p *Postgres) Following(ctx context.Context) ([]Session, error) {
	return p.sessions(ctx, "list the sessions to follow", "SELECT "+sessionColumns+" FROM sessions WHERE NOT forgotten")
}

// sessions returns the sessions query gives with args; what names the
// read for its error.
func (p *Postgres) sessions(ctx context.Context, what, query string, args ...any) ([]Session, error) {
	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	list, err := pgx.CollectRows(rows, scanSession)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return list, nil
}

// Session returns the session with id.
func (p *Postgres) Session(ctx context.Context, id string) (Session, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE id = $1", id)
	if err != nil {
		return Session{}, fmt.Errorf("read session %s: %w", id, err)
	}
	s, err := pgx.CollectExactlyOneRow(rows, scanSession)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Session{}, fmt.Errorf("%w: session %s", ErrNotFound, id)
	case err != nil:
		return Session{}, fmt.Errorf("read session %s: %w", id, err)
	}
	return s, nil
}

// scanSession reads one session's row.
func scanSession(row pgx.CollectableRow) (Session, error) {
	var s Session
	var ended *time.Time
	err := row.Scan(&s.ID, &s.ComputerID, &s.WorkflowID, &s.WorkflowVersion, &s.AgentID, &s.AgentVersion, &s.Rows,
		&s.StartedAt, &ended, &s.Outcome, &s.Reason, &s.Forgotten, &s.TriggerID, &s.TrialOf, &s.PermissionMode, &s.RowCount)
	s.StartedAt = s.StartedAt.UTC()
	if ended != nil {
		s.EndedAt = ended.UTC()
	}
	return s, err
}

// AddEvent keeps one of a session's events; one it has already is
// skipped, as a stream resumed may send it again. An event of a session
// the store does not have is ErrNotFound.
func (p *Postgres) AddEvent(ctx context.Context, session string, e Event) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO session_events (session_id, id, kind, raw) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, session, e.ID, e.Kind, string(e.Raw))
	switch {
	case refused(err, referMissed):
		return fmt.Errorf("%w: session %s", ErrNotFound, session)
	case err != nil:
		return fmt.Errorf("keep event %d of session %s: %w", e.ID, session, err)
	}
	return nil
}

// Events returns a session's events after the one with id after, in
// order.
func (p *Postgres) Events(ctx context.Context, session string, after int64) ([]Event, error) {
	rows, err := p.pool.Query(ctx, "SELECT id, kind, raw FROM session_events WHERE session_id = $1 AND id > $2 ORDER BY id", session, after)
	if err != nil {
		return nil, fmt.Errorf("read the events of session %s: %w", session, err)
	}
	list, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, fmt.Errorf("read the events of session %s: %w", session, err)
	}
	return list, nil
}

// EventsOfKind returns a session's events of kinds, in order: the few a
// count needs, such as row_done, of a session that may hold thousands.
func (p *Postgres) EventsOfKind(ctx context.Context, session string, kinds ...string) ([]Event, error) {
	rows, err := p.pool.Query(ctx, "SELECT id, kind, raw FROM session_events WHERE session_id = $1 AND kind = ANY($2) ORDER BY id", session, kinds)
	if err != nil {
		return nil, fmt.Errorf("read the events of session %s: %w", session, err)
	}
	list, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, fmt.Errorf("read the events of session %s: %w", session, err)
	}
	return list, nil
}

// scanEvent reads one event's row: its id, kind and exact bytes.
func scanEvent(row pgx.CollectableRow) (Event, error) {
	var e Event
	var raw string
	err := row.Scan(&e.ID, &e.Kind, &raw)
	e.Raw = []byte(raw)
	return e, err
}

// EventsOfKindIn returns the events of kinds of each of sessions, each
// session's in order, in one read: a list of sessions counts their rows
// so, not with a read for each. A session with none is left out.
func (p *Postgres) EventsOfKindIn(ctx context.Context, sessions []string, kinds ...string) (map[string][]Event, error) {
	rows, err := p.pool.Query(ctx, "SELECT session_id, id, kind, raw FROM session_events WHERE session_id = ANY($1) AND kind = ANY($2) ORDER BY session_id, id", sessions, kinds)
	if err != nil {
		return nil, fmt.Errorf("read the events of %d sessions: %w", len(sessions), err)
	}
	out := map[string][]Event{}
	var session, raw string
	var e Event
	if _, err := pgx.ForEachRow(rows, []any{&session, &e.ID, &e.Kind, &raw}, func() error {
		e.Raw = []byte(raw)
		out[session] = append(out[session], e)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read the events of %d sessions: %w", len(sessions), err)
	}
	return out, nil
}

// LastEventID is the id of a session's last event kept, 0 for none.
func (p *Postgres) LastEventID(ctx context.Context, session string) (int64, error) {
	var last int64
	if err := p.pool.QueryRow(ctx, "SELECT coalesce(max(id), 0) FROM session_events WHERE session_id = $1", session).Scan(&last); err != nil {
		return 0, fmt.Errorf("read the last event of session %s: %w", session, err)
	}
	return last, nil
}

// EndSession keeps how a session ended, now.
func (p *Postgres) EndSession(ctx context.Context, id, outcome, reason string) error {
	return p.change(ctx, id, "end", "UPDATE sessions SET ended_at = now(), outcome = $2, reason = $3 WHERE id = $1", outcome, reason)
}

// ForgetSession keeps that Comm Head deleted its record of the session.
func (p *Postgres) ForgetSession(ctx context.Context, id string) error {
	return p.change(ctx, id, "forget", "UPDATE sessions SET forgotten = true WHERE id = $1")
}

// change runs update on session id with args after it; what names the
// change for its error.
func (p *Postgres) change(ctx context.Context, id, what, update string, args ...any) error {
	tag, err := p.pool.Exec(ctx, update, append([]any{id}, args...)...)
	switch {
	case err != nil:
		return fmt.Errorf("%s session %s: %w", what, id, err)
	case tag.RowsAffected() == 0:
		return fmt.Errorf("%w: session %s", ErrNotFound, id)
	}
	return nil
}
