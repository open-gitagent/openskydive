// The store in memory: what Postgres keeps, in maps, for tests and a
// Console run without a database.

package store

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/triggers"
)

// Memory keeps what Postgres keeps, in maps. Nothing survives the program.
type Memory struct {
	mu         sync.Mutex
	computers  map[string]computers.Computer
	workflows  map[string][]WorkflowVersion // by id, version 1 first
	agents     map[string][]AgentVersion
	sessions   map[string]*Session
	events     map[string][]Event // by session, in order
	audit      []AuditEntry       // oldest first
	triggers   map[string]triggers.Trigger
	records    []*triggers.Record // every trigger's, in the order they came
	recordings map[string]Recording
}

// NewMemory returns an empty store in memory.
func NewMemory() *Memory {
	return &Memory{computers: map[string]computers.Computer{}, workflows: map[string][]WorkflowVersion{},
		agents: map[string][]AgentVersion{}, sessions: map[string]*Session{}, events: map[string][]Event{},
		triggers: map[string]triggers.Trigger{}, recordings: map[string]Recording{}}
}

// ListComputers returns every computer, in no order.
func (m *Memory) ListComputers(context.Context) ([]computers.Computer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Collect(maps.Values(m.computers)), nil
}

// GetComputer returns the computer with id.
func (m *Memory) GetComputer(_ context.Context, id string) (computers.Computer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.computers[id]
	if !ok {
		return computers.Computer{}, fmt.Errorf("%w: %s", computers.ErrNotFound, id)
	}
	return c, nil
}

// PutComputer adds c, or replaces the computer with its id, unless another
// has its name in any capitals.
func (m *Memory) PutComputer(_ context.Context, c computers.Computer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, other := range m.computers {
		if other.ID != c.ID && strings.EqualFold(other.Name, c.Name) {
			return fmt.Errorf("%w: %q", computers.ErrNameTaken, c.Name)
		}
	}
	m.computers[c.ID] = c
	return nil
}

// DeleteComputer removes the computer with id.
func (m *Memory) DeleteComputer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.computers[id]; !ok {
		return fmt.Errorf("%w: %s", computers.ErrNotFound, id)
	}
	delete(m.computers, id)
	return nil
}

// SaveWorkflow keeps v as its workflow's next version, which must be one
// above the newest, and returns it with the time it was saved.
func (m *Memory) SaveWorkflow(_ context.Context, v WorkflowVersion) (WorkflowVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v.SavedAt = time.Now().UTC()
	list, err := next(m.workflows[v.WorkflowID], v, "workflow", v.WorkflowID, v.Version)
	if err != nil {
		return WorkflowVersion{}, err
	}
	m.workflows[v.WorkflowID] = list
	return v, nil
}

// Workflows returns each workflow's newest version, by name.
func (m *Memory) Workflows(context.Context) ([]WorkflowVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return newestByName(m.workflows, func(v WorkflowVersion) string { return v.Name }), nil
}

// WorkflowVersion returns version n of workflow id, its newest when n is 0.
func (m *Memory) WorkflowVersion(_ context.Context, id string, n int) (WorkflowVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return versionOf(m.workflows[id], "workflow", id, n)
}

// SaveAgent keeps v as its agent's next version, as SaveWorkflow does.
func (m *Memory) SaveAgent(_ context.Context, v AgentVersion) (AgentVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v.SavedAt = time.Now().UTC()
	v.Files = maps.Clone(v.Files)
	list, err := next(m.agents[v.AgentID], v, "agent", v.AgentID, v.Version)
	if err != nil {
		return AgentVersion{}, err
	}
	m.agents[v.AgentID] = list
	return v, nil
}

// Agents returns each agent's newest version, by name.
func (m *Memory) Agents(context.Context) ([]AgentVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return newestByName(m.agents, func(v AgentVersion) string { return v.Name }), nil
}

// AgentVersion returns version n of agent id, its newest when n is 0.
func (m *Memory) AgentVersion(_ context.Context, id string, n int) (AgentVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return versionOf(m.agents[id], "agent", id, n)
}

// next is list with v after it, when v's number n is one above the
// newest: a number taken is ErrConflict, one further above ErrNotFound.
func next[V any](list []V, v V, what, id string, n int) ([]V, error) {
	switch {
	case n < 1:
		return nil, fmt.Errorf("save version %d of %s %s: versions start at 1", n, what, id)
	case n <= len(list):
		return nil, fmt.Errorf("%w: version %d of %s %s", ErrConflict, n, what, id)
	case n > len(list)+1:
		return nil, fmt.Errorf("%w: version %d of %s %s, to save version %d after", ErrNotFound, n-1, what, id, n)
	}
	return append(list, v), nil
}

// versionOf is version n of list, its newest when n is 0.
func versionOf[V any](list []V, what, id string, n int) (V, error) {
	var none V
	switch {
	case len(list) == 0:
		return none, fmt.Errorf("%w: %s %s", ErrNotFound, what, id)
	case n == 0:
		return list[len(list)-1], nil
	case n < 1 || n > len(list):
		return none, fmt.Errorf("%w: version %d of %s %s", ErrNotFound, n, what, id)
	}
	return list[n-1], nil
}

// newestByName is each list's newest version, by name whatever its
// capitals, then by id, as Postgres lists them.
func newestByName[V any](byID map[string][]V, name func(V) string) []V {
	out := []V{}
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		out = append(out, byID[id][len(byID[id])-1])
	}
	slices.SortStableFunc(out, func(a, b V) int {
		return cmp.Compare(strings.ToLower(name(a)), strings.ToLower(name(b)))
	})
	return out
}

// AddSession keeps a new session, started now.
func (m *Memory) AddSession(_ context.Context, s Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[s.ID]; ok {
		return fmt.Errorf("%w: session %s", ErrConflict, s.ID)
	}
	s.StartedAt = time.Now().UTC()
	s.Rows, s.RowCount = slices.Clone(s.Rows), len(s.Rows)
	m.sessions[s.ID] = &s
	return nil
}

// Sessions returns every session, the newest first.
func (m *Memory) Sessions(context.Context) ([]Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Session{}
	for _, s := range m.sessions {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b Session) int {
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), strings.Compare(b.ID, a.ID))
	})
	return out, nil
}

// NewestSessions returns the newest limit sessions, the newest first, of
// workflow alone when it is not "", their rows counted but not read. The
// trials of recordings' drafts, which are no runs, are among them only
// when trials is true.
func (m *Memory) NewestSessions(ctx context.Context, workflow string, trials bool, limit int) ([]Session, error) {
	return m.newest(ctx, limit, func(s Session) bool {
		return (workflow == "" || s.WorkflowID == workflow) && (trials || s.TrialOf == "")
	})
}

// Trials returns the newest limit sessions that tried recording's draft,
// the newest first, their rows counted but not read.
func (m *Memory) Trials(ctx context.Context, recording string, limit int) ([]Session, error) {
	return m.newest(ctx, limit, func(s Session) bool { return recording != "" && s.TrialOf == recording })
}

// newest returns the newest limit sessions that keep takes, the newest
// first, without their rows.
func (m *Memory) newest(ctx context.Context, limit int, keep func(Session) bool) ([]Session, error) {
	all, _ := m.Sessions(ctx)
	out := []Session{}
	for _, s := range all {
		if len(out) == limit {
			break
		}
		if keep(s) {
			s.Rows = nil
			out = append(out, s)
		}
	}
	return out, nil
}

// Session returns the session with id.
func (m *Memory) Session(_ context.Context, id string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return Session{}, fmt.Errorf("%w: session %s", ErrNotFound, id)
	}
	return *s, nil
}

// AddEvent keeps one of a session's events; one it has already is
// skipped, as a stream resumed may send it again.
func (m *Memory) AddEvent(_ context.Context, session string, e Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[session]; !ok {
		return fmt.Errorf("%w: session %s", ErrNotFound, session)
	}
	list := m.events[session]
	if slices.ContainsFunc(list, func(k Event) bool { return k.ID == e.ID }) {
		return nil
	}
	list = append(list, Event{ID: e.ID, Kind: e.Kind, Raw: slices.Clone(e.Raw)})
	slices.SortFunc(list, func(a, b Event) int { return cmp.Compare(a.ID, b.ID) })
	m.events[session] = list
	return nil
}

// Events returns a session's events after the one with id after, in
// order.
func (m *Memory) Events(_ context.Context, session string, after int64) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Event
	for _, e := range m.events[session] {
		if e.ID > after {
			out = append(out, e)
		}
	}
	return out, nil
}

// EventsOfKind returns a session's events of kinds, in order.
func (m *Memory) EventsOfKind(_ context.Context, session string, kinds ...string) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Event
	for _, e := range m.events[session] {
		if slices.Contains(kinds, e.Kind) {
			out = append(out, e)
		}
	}
	return out, nil
}

// EventsOfKindIn returns the events of kinds of each of sessions, each
// session's in order; a session with none is left out.
func (m *Memory) EventsOfKindIn(ctx context.Context, sessions []string, kinds ...string) (map[string][]Event, error) {
	out := map[string][]Event{}
	for _, id := range sessions {
		if events, _ := m.EventsOfKind(ctx, id, kinds...); len(events) > 0 {
			out[id] = events
		}
	}
	return out, nil
}

// LastEventID is the id of a session's last event kept, 0 for none.
func (m *Memory) LastEventID(_ context.Context, session string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.events[session]
	if len(list) == 0 {
		return 0, nil
	}
	return list[len(list)-1].ID, nil
}

// EndSession keeps how a session ended, now.
func (m *Memory) EndSession(_ context.Context, id, outcome, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return fmt.Errorf("%w: session %s", ErrNotFound, id)
	}
	s.EndedAt, s.Outcome, s.Reason = time.Now().UTC(), outcome, reason
	return nil
}

// ForgetSession keeps that Comm Head deleted its record of the session.
func (m *Memory) ForgetSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return fmt.Errorf("%w: session %s", ErrNotFound, id)
	}
	s.Forgotten = true
	return nil
}

// Following returns the sessions Comm Head still has a record of: those
// whose events may still come, or whose record it is yet to delete.
func (m *Memory) Following(context.Context) ([]Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Session
	for _, s := range m.sessions {
		if !s.Forgotten {
			out = append(out, *s)
		}
	}
	return out, nil
}

// AddAudit keeps e in the audit log.
func (m *Memory) AddAudit(_ context.Context, e AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID, e.At = int64(len(m.audit)+1), time.Now()
	m.audit = append(m.audit, e)
	return nil
}

// Audit returns the newest limit entries of the audit log, the newest
// first.
func (m *Memory) Audit(_ context.Context, limit int) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.audit)
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

// SaveTrigger keeps t, a new one or a change to one kept; a revoke is for
// good.
func (m *Memory) SaveTrigger(_ context.Context, t triggers.Trigger) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.triggers[t.ID]; ok {
		t.CreatedAt, t.Revoked = old.CreatedAt, old.Revoked || t.Revoked
		if old.FiredAt.After(t.FiredAt) {
			t.FiredAt = old.FiredAt
		}
	} else {
		t.CreatedAt = time.Now().UTC()
	}
	m.triggers[t.ID] = t
	return nil
}

// FireTrigger moves when trigger id last fired from was to at, only while
// it is still was, and says whether it did.
func (m *Memory) FireTrigger(_ context.Context, id string, was, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.triggers[id]
	if !ok || !t.FiredAt.Equal(was) {
		return false, nil
	}
	t.FiredAt = at.UTC()
	m.triggers[id] = t
	return true, nil
}

// RotateTrigger keeps trigger id's two new secrets, and nothing else.
func (m *Memory) RotateTrigger(_ context.Context, id, secret, callbackSecret string) error {
	return m.changeTrigger(id, func(t *triggers.Trigger) { t.Secret, t.CallbackSecret = secret, callbackSecret })
}

// MoveTrigger keeps trigger id's computers, and nothing else.
func (m *Memory) MoveTrigger(_ context.Context, id, computer string, more []string) error {
	return m.changeTrigger(id, func(t *triggers.Trigger) { t.ComputerID, t.MoreComputerIDs = computer, slices.Clone(more) })
}

// RevokeTrigger keeps trigger id revoked, for good, and nothing else.
func (m *Memory) RevokeTrigger(_ context.Context, id string) error {
	return m.changeTrigger(id, func(t *triggers.Trigger) { t.Revoked = true })
}

// changeTrigger changes trigger id as change says.
func (m *Memory) changeTrigger(id string, change func(*triggers.Trigger)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.triggers[id]
	if !ok {
		return fmt.Errorf("%w: trigger %s", ErrNotFound, id)
	}
	change(&t)
	m.triggers[id] = t
	return nil
}

// Trigger returns the trigger with id.
func (m *Memory) Trigger(_ context.Context, id string) (triggers.Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.triggers[id]
	if !ok {
		return triggers.Trigger{}, fmt.Errorf("%w: trigger %s", ErrNotFound, id)
	}
	return t, nil
}

// Triggers returns every trigger, the newest first.
func (m *Memory) Triggers(context.Context) ([]triggers.Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := slices.Collect(maps.Values(m.triggers))
	slices.SortFunc(list, func(a, b triggers.Trigger) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return list, nil
}

// AddRecords keeps the records of trigger rs that it has not, or whose
// record ended not done, which go at the end as new; it says of each
// whether it was kept.
func (m *Memory) AddRecords(_ context.Context, trigger string, rs []triggers.Record) ([]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch t, ok := m.triggers[trigger]; {
	case !ok:
		return nil, fmt.Errorf("%w: trigger %s", ErrNotFound, trigger)
	case t.Revoked:
		return nil, triggers.ErrRevoked
	}
	fresh := make([]bool, len(rs))
	for i, r := range rs {
		received := cmp.Or(r.ReceivedAt, time.Now()).UTC()
		if kept := m.record(trigger, r.ID); kept != nil {
			if !slices.Contains(sentAgain, kept.Status) {
				continue
			}
			m.records = slices.DeleteFunc(m.records, func(k *triggers.Record) bool { return k == kept })
			// A play is told from the last by when it came, so it comes
			// later even within the clock's tick, as Windows' is coarse.
			if next := kept.ReceivedAt.Add(time.Microsecond); received.Before(next) {
				received = next
			}
		}
		r.TriggerID, r.ReceivedAt, r.Fields = trigger, received, maps.Clone(r.Fields)
		m.records = append(m.records, &r)
		fresh[i] = true
	}
	return fresh, nil
}

// record is the record of trigger with id, or nil; m.mu is held.
func (m *Memory) record(trigger, id string) *triggers.Record {
	i := slices.IndexFunc(m.records, func(k *triggers.Record) bool { return k.TriggerID == trigger && k.ID == id })
	if i < 0 {
		return nil
	}
	return m.records[i]
}

// TriggerRecord returns trigger's record with id.
func (m *Memory) TriggerRecord(_ context.Context, trigger, id string) (triggers.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.record(trigger, id)
	if r == nil {
		return triggers.Record{}, fmt.Errorf("%w: record %s of trigger %s", ErrNotFound, id, trigger)
	}
	return copyRecord(r), nil
}

// Records returns trigger's newest limit records, the newest first,
// without their fields.
func (m *Memory) Records(_ context.Context, trigger string, limit int) ([]triggers.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []triggers.Record
	for _, r := range slices.Backward(m.records) {
		if len(out) == limit {
			break
		}
		if r.TriggerID == trigger {
			c := copyRecord(r)
			c.Fields = nil
			out = append(out, c)
		}
	}
	return out, nil
}

// QueuedRecords returns trigger's first limit queued records, the oldest
// first, with their fields.
func (m *Memory) QueuedRecords(_ context.Context, trigger string, limit int) ([]triggers.Record, error) {
	return m.where(func(r *triggers.Record) bool { return r.TriggerID == trigger && r.Status == triggers.Queued }, limit), nil
}

// RunningRecords returns every trigger's records a session is playing,
// in the order they came.
func (m *Memory) RunningRecords(context.Context) ([]triggers.Record, error) {
	return m.where(func(r *triggers.Record) bool { return r.Status == triggers.Running }, -1), nil
}

// DueCallbacks returns, of each trigger, the first limit records whose
// callback is due by now, the longest due first.
func (m *Memory) DueCallbacks(_ context.Context, now time.Time, limit int) ([]triggers.Record, error) {
	due := m.where(func(r *triggers.Record) bool { return !r.CallbackDue.IsZero() && !r.CallbackDue.After(now) }, -1)
	slices.SortStableFunc(due, func(a, b triggers.Record) int { return a.CallbackDue.Compare(b.CallbackDue) })
	taken := map[string]int{}
	return slices.DeleteFunc(due, func(r triggers.Record) bool {
		taken[r.TriggerID]++
		return taken[r.TriggerID] > limit
	}), nil
}

// PutCallback keeps the state of record r's callback while the record is
// still the play r is.
func (m *Memory) PutCallback(_ context.Context, r triggers.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if kept := m.record(r.TriggerID, r.ID); kept != nil && kept.Status == r.Status && kept.ReceivedAt.Equal(r.ReceivedAt) {
		kept.Attempts, kept.CallbackDue, kept.CallbackError = r.Attempts, r.CallbackDue, r.CallbackError
	}
	return nil
}

// PutRecord keeps r as it now is: its fields, status, message, session and
// row, and its callback's state.
func (m *Memory) PutRecord(_ context.Context, r triggers.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.record(r.TriggerID, r.ID)
	if kept == nil {
		return fmt.Errorf("%w: record %s of trigger %s", ErrNotFound, r.ID, r.TriggerID)
	}
	put(kept, r)
	return nil
}

// PutRecordIf keeps r as PutRecord does while the record's status is still
// was, and says whether it kept it.
func (m *Memory) PutRecordIf(_ context.Context, r triggers.Record, was string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.record(r.TriggerID, r.ID)
	if kept == nil || kept.Status != was {
		return false, nil
	}
	put(kept, r)
	return true, nil
}

// put changes kept to r but for when it was received and its caller's
// context, which a record keeps from its call.
func put(kept *triggers.Record, r triggers.Record) {
	r.ReceivedAt, r.Context, r.Fields = kept.ReceivedAt, kept.Context, maps.Clone(r.Fields)
	*kept = r
}

// where returns copies of the records keep holds, in the order they came,
// the first limit of them, or every one when limit is negative.
func (m *Memory) where(keep func(*triggers.Record) bool, limit int) []triggers.Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []triggers.Record
	for _, r := range m.records {
		if keep(r) && (limit < 0 || len(out) < limit) {
			out = append(out, copyRecord(r))
		}
	}
	return out
}

// copyRecord is a copy of r whose fields are its own.
func copyRecord(r *triggers.Record) triggers.Record {
	c := *r
	c.Fields = maps.Clone(r.Fields)
	return c
}
