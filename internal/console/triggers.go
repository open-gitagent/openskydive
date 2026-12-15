// A workflow's triggers: the handlers that make, list, rotate and revoke
// them; the signed calls another system makes to hand over records
// (/hooks/triggers/{id}); and the dispatcher that plays those records on
// the trigger's computer and calls each one's end back.

package console

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/triggers"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// recordsShown is how many of a trigger's records its list answers,
	// the newest.
	recordsShown = 50
	// callbackLimit is how long a callback waits for the caller's answer.
	callbackLimit = 15 * time.Second
	// headerTime and headerSignature carry a call's and a callback's time
	// and signature.
	headerTime      = "X-Trigger-Timestamp"
	headerSignature = "X-Trigger-Signature"
)

var (
	// errRevoked is the error of a call to a trigger that was revoked.
	errRevoked = errors.New("the trigger was revoked: it takes no call")
)

// triggerView is a trigger as the Console answers it: never its secrets,
// and the path its calls go to, with how many of its records are where.
type triggerView struct {
	ID       string `json:"id"`
	Workflow string `json:"workflow"`
	Name     string `json:"name"`
	Computer string `json:"computer"`
	// MoreComputers are its other computers, when it has a pool: its
	// records go to whichever of them all is free.
	MoreComputers []string       `json:"more_computers,omitempty"`
	Agent         string         `json:"agent,omitempty"`
	CallbackURL   string         `json:"callback_url"`
	Revoked       bool           `json:"revoked"`
	CreatedAt     time.Time      `json:"created_at"`
	CallPath      string         `json:"call_path"`
	Records       map[string]int `json:"records,omitempty"`
	// Schedule is when the trigger plays, and NextAt the next of its
	// times; both left out for one that plays as its records come.
	Schedule *triggers.Schedule `json:"schedule,omitempty"`
	NextAt   *time.Time         `json:"next_at,omitempty"`
}

// triggerMade is a trigger as made or rotated: with its two secrets, which
// the Console shows this once, never again.
type triggerMade struct {
	triggerView
	Secret         string `json:"secret"`
	CallbackSecret string `json:"callback_secret"`
}

// recordView is one of a trigger's records as the Console answers it:
// never its fields.
type recordView struct {
	ID            string    `json:"id"`
	Status        string    `json:"status"`
	Message       string    `json:"message,omitempty"`
	Session       string    `json:"session,omitempty"`
	Row           int       `json:"row,omitempty"`
	Context       string    `json:"context,omitempty"`
	ReceivedAt    time.Time `json:"received_at"`
	Attempts      int       `json:"callback_attempts"`
	CallbackError string    `json:"callback_error,omitempty"`
}

// triggerViewOf is t as the Console answers it.
func triggerViewOf(t triggers.Trigger) triggerView {
	v := triggerView{ID: t.ID, Workflow: t.WorkflowID, Name: t.Name, Computer: t.ComputerID, MoreComputers: t.MoreComputerIDs, Agent: t.AgentID, CallbackURL: t.CallbackURL,
		Revoked: t.Revoked, CreatedAt: t.CreatedAt, CallPath: "/hooks/triggers/" + t.ID, Schedule: t.Schedule}
	if t.Schedule != nil {
		if next := t.Schedule.Next(time.Now()); !next.IsZero() {
			v.NextAt = &next
		}
	}
	return v
}

// recordViewOf is r as the Console answers it.
func recordViewOf(r triggers.Record) recordView {
	return recordView{ID: r.ID, Status: r.Status, Message: r.Message, Session: r.SessionID, Row: r.Row, Context: r.Context,
		ReceivedAt: r.ReceivedAt, Attempts: r.Attempts, CallbackError: r.CallbackError}
}

// playable is workflow id's newest version, as a trigger plays it
// (triggers.Playable); one it cannot is a *badRequest.
func playable(ctx context.Context, st keeper, id string) (*workflows.Workflow, error) {
	v, err := st.WorkflowVersion(ctx, id, 0)
	if err != nil {
		return nil, err
	}
	wf, err := workflows.Parse([]byte(v.File))
	if err != nil {
		return nil, &badRequest{unreadable(v, err)}
	}
	if err := triggers.Playable(id, wf); err != nil {
		return nil, &badRequest{err}
	}
	return wf, nil
}

// addTrigger answers POST /api/workflows/{workflow}/triggers: a trigger on the
// workflow, from {"name", "computer", "more_computers", "agent",
// "callback_url", "schedule"} (more_computers are its other computers,
// when its records may play on whichever of several is free; a schedule
// is optional for a workflow over rows, whose records then
// wait for its next time, and needed for one with no rows, which it then
// plays at each time, with no callback; agent ""
// plays as recorded), 201 with its two secrets, shown this once.
func addTrigger(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name          string             `json:"name"`
			Computer      string             `json:"computer"`
			MoreComputers []string           `json:"more_computers"`
			Agent         string             `json:"agent"`
			CallbackURL   string             `json:"callback_url"`
			Schedule      *triggers.Schedule `json:"schedule"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		if strings.TrimSpace(in.Name) == "" {
			return &badRequest{errors.New("a trigger needs a name")}
		}
		if in.Schedule != nil {
			if err := in.Schedule.Check(); err != nil {
				return &badRequest{err}
			}
		}
		wf, err := playable(ctx, p.st, r.PathValue("workflow"))
		if err != nil {
			return err
		}
		switch {
		case wf.RowsInput() == nil && in.Schedule == nil:
			return &badRequest{fmt.Errorf("workflow %s takes no rows, so its trigger takes no records: give it a schedule", r.PathValue("workflow"))}
		case wf.RowsInput() == nil && in.CallbackURL != "":
			return &badRequest{errors.New("a trigger of a workflow with no rows has no records to call back: leave callback_url out")}
		case wf.RowsInput() != nil:
			if err := triggers.CallbackAddress(in.CallbackURL, p.allowPrivate); err != nil {
				return &badRequest{err}
			}
		}
		if err := fitComputers(ctx, p, wf, r.PathValue("workflow"), in.Computer, in.MoreComputers); err != nil {
			return err
		}
		if in.Agent != "" {
			if _, err := p.st.AgentVersion(ctx, in.Agent, 0); err != nil {
				return err
			}
		}
		// A time before the trigger was made is not one it plays at.
		t := triggers.Trigger{ID: newID("trg_"), WorkflowID: r.PathValue("workflow"), Name: strings.TrimSpace(in.Name), ComputerID: in.Computer,
			MoreComputerIDs: in.MoreComputers, AgentID: in.Agent, CallbackURL: in.CallbackURL, Schedule: in.Schedule, FiredAt: time.Now().UTC()}
		t.Secret, t.CallbackSecret = triggers.NewSecrets()
		if err := p.st.SaveTrigger(ctx, t); err != nil {
			return err
		}
		kept, err := p.st.Trigger(ctx, t.ID)
		if err != nil {
			return err
		}
		answer(w, http.StatusCreated, triggerMade{triggerViewOf(kept), kept.Secret, kept.CallbackSecret})
		return nil
	}
}

// listTriggers answers GET /api/workflows/{id}/triggers: the workflow's
// triggers, the newest first, each with how many of its newest records are
// where.
func listTriggers(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		all, err := p.st.Triggers(r.Context())
		if err != nil {
			return err
		}
		list := []triggerView{}
		for _, t := range all {
			if t.WorkflowID != r.PathValue("id") {
				continue
			}
			v := triggerViewOf(t)
			records, err := p.st.Records(r.Context(), t.ID, recordsShown)
			if err != nil {
				return err
			}
			v.Records = map[string]int{}
			for _, rec := range records {
				v.Records[rec.Status]++
			}
			list = append(list, v)
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// fitComputers checks the computers a trigger of workflow wf, whose id is
// workflow, is to play on, its first then its others: each known to the
// Console and named once, and none whose last health check says it runs
// another system than the workflow's, as a session there could only fail.
// One never checked is taken, as its system is not known yet.
func fitComputers(ctx context.Context, p parts, wf *workflows.Workflow, workflow, first string, more []string) error {
	if first == "" {
		return &badRequest{errors.New("a trigger plays on a computer: name it")}
	}
	for i, id := range append([]string{first}, more...) {
		if i > 0 && (id == first || slices.Contains(more[:i-1], id)) {
			return &badRequest{fmt.Errorf("computer %s is named twice", id)}
		}
		c, err := p.reg.Get(ctx, id)
		if err != nil {
			return err
		}
		if hc := c.LastHealthCheck; hc != nil && hc.Health != nil && hc.Health.System != "" && hc.Health.System != wf.System {
			return &badRequest{fmt.Errorf("computer %s runs %s, and workflow %s plays on %s", cmp.Or(c.Name, c.ID), hc.Health.System, workflow, wf.System)}
		}
	}
	return nil
}

// changeComputers answers PUT /api/triggers/{id}/computers: the trigger
// now plays on {"computer", "more_computers"}, checked as when it is
// made, 200 with it, its secrets never shown again. Records queued go to
// the new computers; those playing end where they play. A revoked
// trigger is not changed.
func changeComputers(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Computer      string   `json:"computer"`
			MoreComputers []string `json:"more_computers"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		t, err := p.st.Trigger(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if t.Revoked {
			return &badRequest{errRevoked}
		}
		wf, err := playable(ctx, p.st, t.WorkflowID)
		if err != nil {
			return err
		}
		if err := fitComputers(ctx, p, wf, t.WorkflowID, in.Computer, in.MoreComputers); err != nil {
			return err
		}
		// Only its computers change, so a rotate made meanwhile stays.
		if err := p.st.MoveTrigger(ctx, t.ID, in.Computer, in.MoreComputers); err != nil {
			return err
		}
		t.ComputerID, t.MoreComputerIDs = in.Computer, in.MoreComputers
		answer(w, http.StatusOK, triggerViewOf(t))
		return nil
	}
}

// rotateTrigger answers POST /api/triggers/{id}/rotate: both secrets made
// anew, the old ones taken no more, 200 with the new ones, shown this once.
func rotateTrigger(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		t, err := p.st.Trigger(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if t.Revoked {
			return &badRequest{errRevoked}
		}
		t.Secret, t.CallbackSecret = triggers.NewSecrets()
		if err := p.st.RotateTrigger(r.Context(), t.ID, t.Secret, t.CallbackSecret); err != nil {
			return err
		}
		answer(w, http.StatusOK, triggerMade{triggerViewOf(t), t.Secret, t.CallbackSecret})
		return nil
	}
}

// revokeTrigger answers POST /api/triggers/{id}/revoke: the trigger takes
// no call again and calls nothing back, for good; 200 with it.
func revokeTrigger(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		t, err := p.st.Trigger(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := p.st.RevokeTrigger(r.Context(), t.ID); err != nil {
			return err
		}
		t.Revoked = true
		if err := triggers.FailRevoked(r.Context(), p.st, t.ID); err != nil {
			return err
		}
		answer(w, http.StatusOK, triggerViewOf(t))
		return nil
	}
}

// listRecords answers GET /api/triggers/{id}/records: the trigger's newest
// records, the newest first, never their fields.
func listRecords(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		if _, err := p.st.Trigger(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		records, err := p.st.Records(r.Context(), r.PathValue("id"), recordsShown)
		if err != nil {
			return err
		}
		list := []recordView{}
		for _, rec := range records {
			list = append(list, recordViewOf(rec))
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// signed reads a call's body, at most triggers.MaxBody, and checks it was
// signed with trigger t's secret now: 401 for a signature that does not
// match, 403 for a revoked trigger, each kept in the audit log. A read
// (GET) has no body and is signed over its path, so a signature overheard
// reads no other record.
func signed(p parts, w http.ResponseWriter, r *http.Request, t triggers.Trigger) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, triggers.MaxBody))
	if err != nil {
		return nil, &badRequest{fmt.Errorf("read the call's body: %w", err)}
	}
	over := body
	if r.Method == http.MethodGet {
		over = []byte(r.URL.Path)
	}
	refuse := func(status int, why error) error {
		if kept, more := p.refused.note(t.ID, time.Now()); kept {
			detail := "refused: " + why.Error()
			if more > 0 {
				detail += fmt.Sprintf(" (and %d more refused since the last entry)", more)
			}
			if err := p.auditCall(r.Context(), t.ID, detail); err != nil {
				p.lg.Printf("triggers: %v", err)
			}
		}
		return &callRefused{status, why}
	}
	if err := triggers.Verify(t.Secret, r.Header.Get(headerTime), r.Header.Get(headerSignature), over, time.Now()); err != nil {
		return nil, refuse(http.StatusUnauthorized, err)
	}
	if t.Revoked {
		return nil, refuse(http.StatusForbidden, errRevoked)
	}
	return body, nil
}

// refusals counts the calls each trigger refused, so that refused calls,
// which anyone may send as the hook asks for no Console token, make one
// audit entry a minute for their trigger, not one each.
type refusals struct {
	mu    sync.Mutex
	kept  map[string]time.Time // when a refusal was last kept, by trigger
	since map[string]int       // the refusals not kept since then
}

// newRefusals returns refusals that have counted none.
func newRefusals() *refusals {
	return &refusals{kept: map[string]time.Time{}, since: map[string]int{}}
}

// note counts a refusal of trigger at now, and says whether to keep it in
// the audit log, and how many were refused since the last one kept.
func (q *refusals) note(trigger string, now time.Time) (keep bool, more int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if now.Sub(q.kept[trigger]) < time.Minute {
		q.since[trigger]++
		return false, 0
	}
	more = q.since[trigger]
	q.kept[trigger], q.since[trigger] = now, 0
	return true, more
}

// callRefused is a trigger's call refused with its own status.
type callRefused struct {
	status int
	err    error
}

// Error says why the call was refused.
func (c *callRefused) Error() string { return c.err.Error() }

// takeCall answers POST /hooks/triggers/{id}: another system's call,
// signed with the trigger's secret, handing over records. Each is checked
// against the workflow's columns and kept, queued, once: an id the trigger
// has is a duplicate, whatever its fields, unless its record ended not
// done (failed, needs_person, skipped), which is queued again with the
// fields sent, as the caller sends it again to try once more or
// corrected; but not by the same signed call again, which answers its
// records as duplicates (triggers.Replays). The call is in the audit log,
// with its record ids and never a field, before the records are kept; 202
// with each record's status.
func takeCall(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		t, err := p.st.Trigger(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := signed(p, w, r, t)
		if err != nil {
			return err
		}
		records, err := triggers.Read(body)
		if err != nil {
			return &badRequest{err}
		}
		wf, err := playable(ctx, p.st, t.WorkflowID)
		if err != nil {
			return err
		}
		if wf.RowsInput() == nil {
			return &badRequest{errors.New("the trigger's workflow takes no rows: it plays on its schedule and takes no records")}
		}
		if err := triggers.Check(records, wf.RowsInput().Columns); err != nil {
			return &badRequest{err}
		}
		ids := make([]string, len(records))
		for i, rec := range records {
			ids[i] = rec.ID
			if why := triggers.Unplayable(wf, rec); why != "" {
				return &badRequest{fmt.Errorf("record %s: %s", rec.ID, why)}
			}
		}
		// The same signed call kept already, sent again, is its records'
		// duplicates, kept as they are: one that ended not done meanwhile
		// is queued again only by a call signed afresh.
		signature := r.Header.Get(headerSignature)
		if p.replays.Kept(signature, time.Now()) {
			if err := p.auditCall(ctx, t.ID, fmt.Sprintf("the same signed call again, %d records answered as duplicates: %s", len(ids), strings.Join(ids, ", "))); err != nil {
				return err
			}
			answerTaken(w, ids, make([]bool, len(ids)))
			return nil
		}
		if err := p.auditCall(ctx, t.ID, fmt.Sprintf("%d records: %s", len(ids), strings.Join(ids, ", "))); err != nil {
			return err
		}
		// Received on the Console's clock, which its schedule is read on.
		for i := range records {
			records[i].ReceivedAt = time.Now()
		}
		fresh, err := p.st.AddRecords(ctx, t.ID, records)
		switch {
		case errors.Is(err, triggers.ErrRevoked):
			return &callRefused{http.StatusForbidden, errRevoked}
		case err != nil:
			return err
		}
		p.replays.Keep(signature, time.Now())
		answerTaken(w, ids, fresh)
		return nil
	}
}

// answerTaken answers a call's records with ids, 202, each queued when
// fresh says it was kept, else a duplicate.
func answerTaken(w http.ResponseWriter, ids []string, fresh []bool) {
	type taken struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	out := make([]taken, len(ids))
	for i, id := range ids {
		out[i] = taken{id, "duplicate"}
		if fresh[i] {
			out[i].Status = triggers.Queued
		}
	}
	answer(w, http.StatusAccepted, map[string]any{"records": out})
}

// readRecord answers GET /hooks/triggers/{id}/records/{record}, signed as
// a call is, over an empty body: the record, never its fields.
func readRecord(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		t, err := p.st.Trigger(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if _, err := signed(p, w, r, t); err != nil {
			return err
		}
		rec, err := p.st.TriggerRecord(r.Context(), t.ID, r.PathValue("record"))
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, recordViewOf(rec))
		return nil
	}
}

// auditCall keeps a call to trigger id in the audit log, with what came of
// it in words; the actor is the trigger's caller.
func (p parts) auditCall(ctx context.Context, id, detail string) error {
	e := store.AuditEntry{Actor: "the caller of trigger " + id, Action: "trigger.call", Subject: id, Detail: detail}
	if err := p.st.AddAudit(context.WithoutCancel(ctx), e); err != nil {
		return fmt.Errorf("keep the call in the audit log: %w", err)
	}
	return nil
}

// dispatching is what the dispatcher asks of the Console
// (triggers.Console): its sessions, recordings and workflows, its audit
// log, and the client callbacks go out on.
type dispatching struct {
	p      parts
	client *http.Client
}

// newDispatcher returns the dispatcher of p's triggers, telling the time
// with now. Its callbacks follow no redirect and, unless p allows private
// addresses, connect to none, whatever a callback address's name resolves
// to.
func newDispatcher(p parts, now func() time.Time) *triggers.Dispatcher {
	dialer := &net.Dialer{Timeout: callbackLimit}
	if !p.allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip, err := netip.ParseAddr(host); err != nil || triggers.Private(ip) {
				return fmt.Errorf("the callback address resolves to %s, a private address", host)
			}
			return nil
		}
	}
	client := &http.Client{
		Timeout:       callbackLimit,
		Transport:     &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: callbackLimit},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return triggers.NewDispatcher(p.st, dispatching{p: p, client: client}, p.lg, now)
}

// Running are the computers a session the Console follows plays on now.
// As the dispatcher asks it at each tick, the recordings past their time
// are let go of then too, read or not.
func (c dispatching) Running(ctx context.Context) (map[string]bool, error) {
	c.p.recs.release(time.Now())
	on, err := inUse(ctx, c.p.st)
	if err != nil {
		return nil, err
	}
	running := map[string]bool{}
	for computer := range on {
		running[computer] = true
	}
	return running, nil
}

// Recording reports whether a recording the Console holds runs on
// computer.
func (c dispatching) Recording(computer string) bool {
	return c.p.recs.recordingOn(computer)
}

// Workflow is workflow id's newest version, read; triggers.ErrGone when
// no version of it is kept, or its newest no longer reads.
func (c dispatching) Workflow(ctx context.Context, id string) (*workflows.Workflow, error) {
	v, err := c.p.st.WorkflowVersion(ctx, id, 0)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, fmt.Errorf("%w: %w", triggers.ErrGone, err)
	case err != nil:
		return nil, err
	}
	wf, err := workflows.Parse([]byte(v.File))
	if err != nil {
		// A trigger cannot play it until a person saves it again: as a
		// workflow no longer kept, its time and its records end, saying
		// why, rather than wait.
		return nil, &unplayable{unreadable(v, err)}
	}
	return wf, nil
}

// unplayable is a workflow a trigger cannot play until a person fixes it,
// which the dispatcher takes as one no longer kept (triggers.ErrGone),
// with its own words.
type unplayable struct{ err error }

// Error says why the workflow cannot play.
func (u *unplayable) Error() string { return u.err.Error() }

// Is makes an unplayable workflow triggers.ErrGone to the dispatcher.
func (u *unplayable) Is(target error) bool { return target == triggers.ErrGone }

// Start starts s as New run starts a session (parts.start). A computer
// busy, not reached (a gateway between answering 503 for it), with no access
// token, or whose token does not open, and the Console's own store
// failing, are triggers.ErrNotNow, to ask again; a computer removed,
// triggers.ErrGone. A Comm Head that refuses otherwise
// (400, 401, 413, 500) refuses for good: asked again, it would refuse
// again.
func (c dispatching) Start(ctx context.Context, s triggers.Start) error {
	// A computer with no token could be anyone's: one whose token was
	// taken away, or does not open as its row was changed in the database.
	computer, err := c.p.reg.Get(ctx, s.Computer)
	switch {
	case errors.Is(err, computers.ErrNotFound):
		return fmt.Errorf("%w: %w", triggers.ErrGone, err)
	case err != nil:
		return fmt.Errorf("%w: %w", triggers.ErrNotNow, err)
	case computer.AccessToken == "":
		return fmt.Errorf("%w: computer %s has no access token: give it its Comm Head's", triggers.ErrNotNow, s.Computer)
	}
	_, err = c.p.start(ctx, startRequest{ID: s.ID, Computer: s.Computer, Workflow: s.Workflow, Rows: s.Rows, Agent: s.Agent, Trigger: s.Trigger})
	var bad *badRequest
	var refused *commHeadRefused
	switch {
	case err == nil:
		return nil
	case errors.Is(err, computers.ErrNotFound):
		return fmt.Errorf("%w: %w", triggers.ErrGone, err)
	case errors.As(err, &refused) && !slices.Contains(unreached, refused.status), errors.As(err, &bad), errors.Is(err, store.ErrNotFound):
		return err
	}
	return fmt.Errorf("%w: %w", triggers.ErrNotNow, err)
}

// unreached are the answers of a gateway between the Console and a Comm
// Head that did not reach it, by their status text: 503 alone. A 502 or
// 504 may hide a session Comm Head took, so parts.start follows it.
var unreached = []string{http.StatusText(http.StatusServiceUnavailable)}

// Played is how session id stands, with how each row ended, from its
// row_done events, the rows a step_started began, and unsure how the rest
// went when its session_started is kept and its session_ended is not: the
// Console ended it, not its computer. triggers.ErrGone when the Console
// never kept it.
func (c dispatching) Played(ctx context.Context, id string) (triggers.Played, error) {
	s, err := c.p.st.Session(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return triggers.Played{}, fmt.Errorf("%w: %w", triggers.ErrGone, err)
	case err != nil || s.EndedAt.IsZero():
		return triggers.Played{}, err
	}
	v, err := withRows(ctx, c.p.st, s)
	if err != nil {
		return triggers.Played{}, err
	}
	marks, err := c.p.st.EventsOfKind(ctx, id, protocol.KindSessionStarted, protocol.KindSessionEnded, protocol.KindStepStarted)
	if err != nil {
		return triggers.Played{}, err
	}
	played := triggers.Played{Ended: true, Outcome: s.Outcome, Reason: s.Reason, Rows: map[int]triggers.RowEnd{}, Begun: map[int]bool{}}
	var kinds []string
	for _, e := range marks {
		kinds = append(kinds, e.Kind)
		var step protocol.Event
		if e.Kind == protocol.KindStepStarted && json.Unmarshal(e.Raw, &step) == nil && step.Row > 0 {
			played.Begun[step.Row] = true
		}
	}
	played.Unsure = slices.Contains(kinds, protocol.KindSessionStarted) && !slices.Contains(kinds, protocol.KindSessionEnded)
	for _, o := range v.RowOutcomes {
		if _, ok := played.Rows[o.Row]; !ok {
			played.Rows[o.Row] = triggers.RowEnd{Outcome: o.Outcome, Text: o.Text}
		}
	}
	return played, nil
}

// Post sends a callback's body to url, with its time and signature in
// their headers; an answer other than 2xx is not heard.
func (c dispatching) Post(ctx context.Context, url string, body []byte, timestamp int64, signature string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerTime, fmt.Sprint(timestamp))
	req.Header.Set(headerSignature, signature)
	res, err := c.client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("the caller answered %s", res.Status)
	}
	return nil
}

// Audit keeps a change the dispatcher made in the audit log; one that
// cannot be kept is logged, as what it records was done all the same.
func (c dispatching) Audit(ctx context.Context, actor, action, subject, detail string) {
	e := store.AuditEntry{Actor: actor, Action: action, Subject: subject, Detail: detail}
	if err := c.p.st.AddAudit(ctx, e); err != nil {
		c.p.lg.Printf("%s %s was made, but not kept in the audit log: %v", action, subject, err)
	}
}
