// The recordings, kept so a person finds them again and a Console that
// restarts has them, in Postgres and in memory.

package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Recording is a recording kept: whose computer, its name, when it started
// and stopped (zero while it records), how many steps it has, its draft's
// version, the workflow it was saved as ("" for none), the chat session it
// was made from ("" for one a person recorded), and its State, the
// Console's, as JSON, which the store does not read.
type Recording struct {
	ID           string
	ComputerID   string
	Name         string
	StartedAt    time.Time
	StoppedAt    time.Time
	Steps        int
	DraftVersion int
	SavedAs      string
	FromSession  string
	State        []byte
}

// TrialHead is how many sessions tried a recording's draft, and the
// newest of them, its rows counted, not read.
type TrialHead struct {
	Count  int
	Newest Session
}

// recordingHeads are a recording's columns but its state, in the order
// scanRecording reads them; recordingColumns the same with its state.
const (
	recordingHeads   = `id, computer_id, name, started_at, stopped_at, steps, draft_version, saved_as, from_session, NULL::jsonb`
	recordingColumns = `id, computer_id, name, started_at, stopped_at, steps, draft_version, saved_as, from_session, state`
)

// PutRecording keeps r, or replaces the recording with its id.
func (p *Postgres) PutRecording(ctx context.Context, r Recording) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO recordings (`+recordingColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET computer_id = $2, name = $3, started_at = $4, stopped_at = $5, steps = $6, draft_version = $7, saved_as = $8,
		from_session = $9, state = $10`,
		r.ID, r.ComputerID, r.Name, r.StartedAt, nullTime(r.StoppedAt), r.Steps, r.DraftVersion, r.SavedAs, r.FromSession, string(r.State))
	if err != nil {
		return fmt.Errorf("keep recording %s: %w", r.ID, err)
	}
	return nil
}

// Recording returns the recording with id, its state with it.
func (p *Postgres) Recording(ctx context.Context, id string) (Recording, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+recordingColumns+" FROM recordings WHERE id = $1", id)
	if err != nil {
		return Recording{}, fmt.Errorf("read recording %s: %w", id, err)
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanRecording)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Recording{}, fmt.Errorf("%w: recording %s", ErrNotFound, id)
	case err != nil:
		return Recording{}, fmt.Errorf("read recording %s: %w", id, err)
	}
	return r, nil
}

// Recordings returns the newest limit recordings, the newest first,
// without their states.
func (p *Postgres) Recordings(ctx context.Context, limit int) ([]Recording, error) {
	return p.recordings(ctx, "list the recordings", "SELECT "+recordingHeads+" FROM recordings ORDER BY started_at DESC, id DESC LIMIT $1", limit)
}

// StillRecording returns the recordings kept as still recording, with
// their states: those a Console that stopped left unstopped.
func (p *Postgres) StillRecording(ctx context.Context) ([]Recording, error) {
	return p.recordings(ctx, "list the recordings still recording", "SELECT "+recordingColumns+" FROM recordings WHERE stopped_at IS NULL ORDER BY started_at, id")
}

// DeleteRecording removes the recording with id; the sessions that tried
// it stay, as runs do.
func (p *Postgres) DeleteRecording(ctx context.Context, id string) error {
	tag, err := p.pool.Exec(ctx, "DELETE FROM recordings WHERE id = $1", id)
	switch {
	case err != nil:
		return fmt.Errorf("remove recording %s: %w", id, err)
	case tag.RowsAffected() == 0:
		return fmt.Errorf("%w: recording %s", ErrNotFound, id)
	}
	return nil
}

// TrialHeads returns, for each of recordings tried at least once, how
// many sessions tried it and the newest, in one read.
func (p *Postgres) TrialHeads(ctx context.Context, recordings []string) (map[string]TrialHead, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+sessionHeads+`, count(*) OVER (PARTITION BY trial_of)
		FROM sessions WHERE trial_of = ANY($1) AND trial_of <> '' ORDER BY trial_of, started_at DESC, id DESC`, recordings)
	if err != nil {
		return nil, fmt.Errorf("count the trials of %d recordings: %w", len(recordings), err)
	}
	out := map[string]TrialHead{}
	var count int
	var s Session
	var ended *time.Time
	var rowsRead []byte
	if _, err := pgx.ForEachRow(rows, []any{&s.ID, &s.ComputerID, &s.WorkflowID, &s.WorkflowVersion, &s.AgentID, &s.AgentVersion, &rowsRead,
		&s.StartedAt, &ended, &s.Outcome, &s.Reason, &s.Forgotten, &s.TriggerID, &s.TrialOf, &s.PermissionMode, &s.RowCount, &count}, func() error {
		if _, ok := out[s.TrialOf]; ok {
			return nil // the newest came first
		}
		head := s
		head.StartedAt = s.StartedAt.UTC()
		if ended != nil {
			head.EndedAt = ended.UTC()
		}
		out[s.TrialOf] = TrialHead{Count: count, Newest: head}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("count the trials of %d recordings: %w", len(recordings), err)
	}
	return out, nil
}

// recordings returns the recordings query gives; what names the read for
// its error.
func (p *Postgres) recordings(ctx context.Context, what, query string, args ...any) ([]Recording, error) {
	rows, err := p.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	list, err := pgx.CollectRows(rows, scanRecording)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return list, nil
}

// scanRecording reads one recording's row; its state is nil when the
// query left it out.
func scanRecording(row pgx.CollectableRow) (Recording, error) {
	var r Recording
	var stopped *time.Time
	var state *string
	if err := row.Scan(&r.ID, &r.ComputerID, &r.Name, &r.StartedAt, &stopped, &r.Steps, &r.DraftVersion, &r.SavedAs, &r.FromSession, &state); err != nil {
		return r, err
	}
	r.StartedAt = r.StartedAt.UTC()
	if stopped != nil {
		r.StoppedAt = stopped.UTC()
	}
	if state != nil {
		r.State = []byte(*state)
	}
	return r, nil
}

// nullTime is t, or nil for the zero time.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// PutRecording keeps r, or replaces the recording with its id.
func (m *Memory) PutRecording(_ context.Context, r Recording) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.State = slices.Clone(r.State)
	m.recordings[r.ID] = r
	return nil
}

// Recording returns the recording with id, its state with it.
func (m *Memory) Recording(_ context.Context, id string) (Recording, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recordings[id]
	if !ok {
		return Recording{}, fmt.Errorf("%w: recording %s", ErrNotFound, id)
	}
	r.State = slices.Clone(r.State)
	return r, nil
}

// Recordings returns the newest limit recordings, the newest first,
// without their states.
func (m *Memory) Recordings(_ context.Context, limit int) ([]Recording, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Recording{}
	for _, r := range m.recordings {
		r.State = nil
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Recording) int { return cmp.Or(b.StartedAt.Compare(a.StartedAt), strings.Compare(b.ID, a.ID)) })
	return out[:min(len(out), limit)], nil
}

// StillRecording returns the recordings kept as still recording, with
// their states.
func (m *Memory) StillRecording(_ context.Context) ([]Recording, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Recording
	for _, r := range m.recordings {
		if r.StoppedAt.IsZero() {
			r.State = slices.Clone(r.State)
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b Recording) int { return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.ID, b.ID)) })
	return out, nil
}

// DeleteRecording removes the recording with id; the sessions that tried
// it stay.
func (m *Memory) DeleteRecording(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.recordings[id]; !ok {
		return fmt.Errorf("%w: recording %s", ErrNotFound, id)
	}
	delete(m.recordings, id)
	return nil
}

// TrialHeads returns, for each of recordings tried at least once, how
// many sessions tried it and the newest.
func (m *Memory) TrialHeads(ctx context.Context, recordings []string) (map[string]TrialHead, error) {
	out := map[string]TrialHead{}
	for _, id := range recordings {
		trials, _ := m.Trials(ctx, id, math.MaxInt)
		if len(trials) > 0 {
			out[id] = TrialHead{Count: len(trials), Newest: trials[0]}
		}
	}
	return out, nil
}
