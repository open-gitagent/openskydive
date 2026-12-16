// The handlers of /api/sessions: starting a session on a computer, listing
// the sessions, one with its rows' outcomes, its events as they come, and
// stopping it.

package console

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// The modes a session plays in.
const (
	// modeAsRecorded plays the workflow's steps alone, with no agent: a
	// step whose target is lost fails.
	modeAsRecorded = "as_recorded"
	// modeAgentStepsIn gives a step whose target is lost to the agent.
	modeAgentStepsIn = "agent_steps_in"
	// modeChat plays no workflow: the agent takes a person's tasks in
	// words, one after another, starting with the instruction when there
	// is one, or else with their first message.
	modeChat = "chat"
)

const (
	// commHeadLimit is how long a call to a Comm Head waits, but for an
	// event stream, which lasts as long as its session.
	commHeadLimit = 30 * time.Second
	// streamKeepalive is how often a browser's event stream says it is
	// alive while nothing happens, so a proxy keeps it open.
	streamKeepalive = 15 * time.Second
)

// errPaused is the error of a trigger's session on a computer whose
// triggers wait for a person to confirm its new address or certificate:
// not now, as the dispatcher reads it, so its records wait.
var errPaused = errors.New("the computer's triggers wait for a person to confirm its new address or certificate")

// errTooSoon is the error of a Comm Head that asks to be called less
// often (429): not now, as a busy one, answered 503.
var errTooSoon = errors.New("the computer's Comm Head asks to be called less often: try again shortly")

// errBusy is the error of a computer whose Comm Head plays another
// session.
var errBusy = errors.New("the computer is busy with another session")

// errNotSteered is the error of a steer the session's computer refused as
// it stands: ended, or with no agent to tell.
var errNotSteered = errors.New("the session cannot be steered so")

// commHeadRefused is a Comm Head's answer refusing what the Console asked:
// what was asked, the status, and Comm Head's reason.
type commHeadRefused struct {
	what, status, reason string
}

// Error says what the Comm Head refused, and why.
func (c *commHeadRefused) Error() string {
	if c.reason == "" {
		return fmt.Sprintf("the computer's Comm Head refused to %s: %s", c.what, c.status)
	}
	return fmt.Sprintf("the computer's Comm Head refused to %s: %s: %s", c.what, c.status, c.reason)
}

// commHeadFailed is a call to a Comm Head that got no answer the Console
// can use: not reached, or an answer it cannot read. It is answered 502,
// saying so: the Console is fine, the computer is not.
type commHeadFailed struct{ err error }

// Error says what failed.
func (c *commHeadFailed) Error() string { return c.err.Error() }

// Unwrap gives the error under it, so one not reached is found.
func (c *commHeadFailed) Unwrap() error { return c.err }

// errShuttingDown is the error of a request the Console's shutdown cut
// short, answered 503.
var errShuttingDown = errors.New("the Console is shutting down")

// sessionView is a session as the Console answers it; one session alone
// has its rows and their outcomes.
type sessionView struct {
	ID              string     `json:"id"`
	Computer        string     `json:"computer"`
	Workflow        string     `json:"workflow"`
	WorkflowVersion int        `json:"workflow_version"`
	Agent           string     `json:"agent,omitempty"`
	AgentVersion    int        `json:"agent_version,omitempty"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	Outcome         string     `json:"outcome,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	// Trigger is the trigger that started the session; left out for one a
	// person started.
	Trigger string `json:"trigger,omitempty"`
	// TrialOf is the recording whose draft the session tries before it is
	// saved; left out for a run. A trial has no workflow, and its
	// workflow_version is the draft's.
	TrialOf     string              `json:"trial_of,omitempty"`
	Rows        []map[string]string `json:"rows,omitempty"`
	RowOutcomes []rowOutcome        `json:"row_outcomes,omitempty"`
	// RowResults are how each row ended, for one session alone; with how
	// it was played (playedHow).
	RowResults []rowResult `json:"row_results,omitempty"`
	playedHow
	// RowsTotal is how many rows it plays; RowsDone and RowsFailed how
	// many have ended each way so far, a row a person stopped or left in
	// neither.
	RowsTotal  int `json:"rows_total"`
	RowsDone   int `json:"rows_done"`
	RowsFailed int `json:"rows_failed"`
	// RowsWaiting is how many rows wait for a person's answer.
	RowsWaiting int `json:"rows_waiting"`
	// FailedBeforeRows says it failed with rows to play and none ended,
	// as when a step before them, a sign-in say, failed: its counts are
	// all 0, and this says why.
	FailedBeforeRows bool `json:"failed_before_rows,omitempty"`
	// Usage is what the session's agent used of its model, added up from
	// its usage events; nil when it used nothing.
	Usage *protocol.Usage `json:"usage,omitempty"`
	// Permissions is a chat's permission mode, ask or auto: whether its
	// agent asks a person before it sends, submits, saves or closes.
	Permissions string `json:"permissions,omitempty"`
}

// rowOutcome is how one row ended, from its row_done event: for a row
// that waits for a person, Text is the question and Step the step it
// reached.
type rowOutcome struct {
	Row     int    `json:"row"`
	Outcome string `json:"outcome"`
	Text    string `json:"text,omitempty"`
	Step    string `json:"step,omitempty"`
}

// sessionViewOf is s as the Console answers it.
func sessionViewOf(s store.Session) sessionView {
	v := sessionView{ID: s.ID, Computer: s.ComputerID, Workflow: s.WorkflowID, WorkflowVersion: s.WorkflowVersion,
		Agent: s.AgentID, AgentVersion: s.AgentVersion, StartedAt: s.StartedAt, Outcome: s.Outcome, Reason: s.Reason, Trigger: s.TriggerID, TrialOf: s.TrialOf,
		Permissions: s.PermissionMode}
	if !s.EndedAt.IsZero() {
		v.EndedAt = &s.EndedAt
	}
	return v
}

// startSession answers POST /api/sessions: it starts a workflow's version
// on a computer, with its inputs and rows (as a list, or as CSV text whose
// first line names the columns), as recorded or with an agent stepping in;
// or a chat with an agent, from its instruction, if any; and follows its
// events.
// The body is {"computer", "workflow", "version" (0 for the newest),
// "inputs", "rows" or "rows_csv", "mode", "agent", "agent_version",
// "instruction", "permissions", "answers", "answering"}; a chat gives no
// workflow, inputs or rows, and its instruction, its first task, may be
// left out, its agent then waiting for the person's first message. A
// chat's "permissions", ask (the default) or auto, says whether its agent
// asks the person before it sends, submits, saves or closes.
//
// Rows that waited for a person in session "answering" play again with
// the person's "answers", one for each row, "" for none, which their
// agent reads with each of the row's steps; the audit log keeps that the
// session was answered, never what was said.
func startSession(p parts, tokenAsked bool) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			Computer     string              `json:"computer"`
			Workflow     string              `json:"workflow"`
			Version      int                 `json:"version"`
			Inputs       map[string]string   `json:"inputs"`
			Rows         []map[string]string `json:"rows"`
			RowsCSV      string              `json:"rows_csv"`
			Mode         string              `json:"mode"`
			Agent        string              `json:"agent"`
			AgentVersion int                 `json:"agent_version"`
			Instruction  string              `json:"instruction"`
			Permissions  string              `json:"permissions"`
			Watch        bool                `json:"watch"`
			Think        bool                `json:"think"`
			Answers      []string            `json:"answers"`
			Answering    string              `json:"answering"`
			From         string              `json:"from"`
			PauseAt      []string            `json:"pause_at"`
		}
		if err := readBodyUpTo(w, r, &body, protocol.MaxSession); err != nil {
			return err
		}
		answered := slices.ContainsFunc(body.Answers, func(a string) bool { return strings.TrimSpace(a) != "" })
		chat := body.Mode == modeChat
		switch {
		case body.Mode != modeAsRecorded && body.Mode != modeAgentStepsIn && !chat:
			return &badRequest{fmt.Errorf("mode %q: give %s (no agent), %s or %s", body.Mode, modeAsRecorded, modeAgentStepsIn, modeChat)}
		case body.Mode == modeAsRecorded && body.Agent != "":
			return &badRequest{errors.New("a session played as recorded has no agent: leave agent out")}
		case body.Mode == modeAgentStepsIn && body.Agent == "":
			return &badRequest{errors.New("an agent steps in: name the agent")}
		case chat && body.Agent == "":
			return &badRequest{errors.New("a chat is with an agent: name the agent")}
		case chat && (body.Workflow != "" || len(body.Inputs) > 0 || len(body.Rows) > 0 || body.RowsCSV != "" || body.From != "" || len(body.PauseAt) > 0):
			return &badRequest{errors.New("a chat plays no workflow: leave workflow, inputs, rows, from and pause_at out")}
		case !chat && body.Instruction != "":
			return &badRequest{errors.New("an instruction is for a chat: give mode chat")}
		case !chat && body.Watch:
			return &badRequest{errors.New("watch is a chat's: give mode chat")}
		case !chat && body.Think:
			return &badRequest{errors.New("think is a chat's: give mode chat")}
		case !chat && body.Permissions != "":
			return &badRequest{errors.New("permissions are a chat's: give mode chat")}
		case body.Permissions != "" && body.Permissions != protocol.PermissionAsk && body.Permissions != protocol.PermissionAuto:
			return &badRequest{fmt.Errorf("permissions %q: give %s or %s", body.Permissions, protocol.PermissionAsk, protocol.PermissionAuto)}
		case len(body.Rows) > 0 && body.RowsCSV != "":
			return &badRequest{errors.New("give rows or rows_csv, not both")}
		case answered && body.Mode != modeAgentStepsIn:
			return &badRequest{errors.New("answers are read by the agent: give mode agent_steps_in")}
		}
		rows := body.Rows
		if body.RowsCSV != "" {
			var err error
			if rows, err = rowsFromCSV(body.RowsCSV); err != nil {
				return &badRequest{err}
			}
		}
		if body.Answering != "" {
			earlier, err := p.st.Session(r.Context(), body.Answering)
			if err != nil {
				return err
			}
			if earlier.TriggerID != "" {
				return &badRequest{fmt.Errorf("session %s's rows came from trigger %s: its caller plays them again by sending each record again", earlier.ID, earlier.TriggerID)}
			}
		}
		if len(body.Answers) > 0 && len(body.Answers) != len(rows) {
			return &badRequest{fmt.Errorf(`answers: %d, rows: %d; give one answer for each row, "" for none`, len(body.Answers), len(rows))}
		}
		req := startRequest{Computer: body.Computer, Workflow: body.Workflow, Version: body.Version, Inputs: body.Inputs,
			Rows: rows, Chat: chat, Agent: body.Agent, AgentVersion: body.AgentVersion, Instruction: body.Instruction,
			From: body.From, PauseAt: body.PauseAt}
		if chat {
			req.Permissions = cmp.Or(body.Permissions, protocol.PermissionAsk)
			req.Watch, req.Think, req.Actor = body.Watch, body.Think, actorOf(tokenAsked)
		}
		if answered {
			req.Answers = body.Answers
		}
		s, err := p.start(r.Context(), req)
		if err != nil {
			return err
		}
		if body.Answering != "" {
			p.auditAnswers(r.Context(), actorOf(tokenAsked), body.Answering, s.ID, len(rows), body.Answers)
		}
		answer(w, http.StatusCreated, sessionViewOf(s))
		return nil
	}
}

// auditAnswers keeps in the audit log that the rows session answering
// stopped at play again in session played, and how many with an answer
// from actor; never what was said, as an answer may hold a secret. An
// entry that cannot be kept is logged, as the session has started: an
// error answered then would have a person start it, and its rows, again.
func (p parts) auditAnswers(ctx context.Context, actor, answering, played string, rows int, answers []string) {
	said := 0
	for _, a := range answers {
		if strings.TrimSpace(a) != "" {
			said++
		}
	}
	detail := fmt.Sprintf("%d rows played again in %s, %d with an answer", rows, played, said)
	if rows == 1 {
		detail = fmt.Sprintf("1 row played again in %s, %d with an answer", played, said)
	}
	e := store.AuditEntry{Actor: actor, Action: "run.answer", Subject: answering, Detail: detail}
	if err := p.st.AddAudit(context.WithoutCancel(ctx), e); err != nil {
		p.lg.Printf("%s %s was made, but not kept in the audit log: %v", e.Action, e.Subject, err)
	}
}

// startRequest is what a session starts with: its id, "" for a new one;
// its computer; the workflow and its version (0 for the newest) with its
// inputs and rows, or for a chat its instruction; and its agent, "" to
// play as recorded.
type startRequest struct {
	ID           string
	Computer     string
	Workflow     string
	Version      int
	Inputs       map[string]string
	Rows         []map[string]string
	Chat         bool
	Agent        string
	AgentVersion int
	Instruction  string
	// Permissions is a chat's permission mode, ask or auto; "" for a
	// workflow's session.
	Permissions string
	// Watch is a chat's, in the live harness or Comm Head's own loop: its agent's model is given the screen as
	// pictures. Actor is who asked for that, as the audit log says it.
	Watch bool
	// Think is a chat's: its agent's model thinks before each answer.
	Think   bool
	Actor   string
	Answers []string
	// Trigger is the trigger that starts the session, "" for a person.
	Trigger string
	// From is the step a workflow's session starts at, "" for its first;
	// PauseAt the steps it pauses before.
	From    string
	PauseAt []string
	// Trial is the recording whose draft the session tries, "" for a run:
	// it plays File, the draft as it stands, its FileVersion counted from
	// the draft's changes, and no saved workflow.
	Trial       string
	File        string
	FileVersion int
}

// start starts a session on its computer as req says, keeps it, and
// follows its events; it returns the session as kept. Rows that do not
// bind to the workflow are a *badRequest; a computer busy with another
// session, errBusy; one that asks to be called later, errTooSoon; one
// never sent, errNotSent, nothing following it; a trigger's session on a computer whose triggers are
// paused, errPaused, nothing kept.
func (p parts) start(ctx context.Context, req startRequest) (store.Session, error) {
	c, err := p.reg.Get(ctx, req.Computer)
	if err != nil {
		return store.Session{}, err
	}
	if req.Trigger != "" && c.Paused {
		return store.Session{}, errPaused
	}
	s := store.Session{ID: cmp.Or(req.ID, newID("s_")), ComputerID: c.ID, Rows: []map[string]string{}, TriggerID: req.Trigger, TrialOf: req.Trial,
		PermissionMode: req.Permissions}
	payload := protocol.Session{Version: protocol.Version, ID: s.ID, Instruction: strings.TrimSpace(req.Instruction), PermissionMode: req.Permissions}
	if !req.Chat {
		// A trial's file is its recording's draft, sent under the
		// recording's id; a run's is the saved version's.
		v := store.WorkflowVersion{WorkflowID: req.Trial, Version: req.FileVersion, File: req.File}
		if req.Trial == "" {
			if v, err = p.st.WorkflowVersion(ctx, req.Workflow, req.Version); err != nil {
				return store.Session{}, err
			}
		}
		wf, err := workflows.Parse([]byte(v.File))
		if err != nil {
			return store.Session{}, &badRequest{unreadable(v, err)}
		}
		if _, err := wf.Bind(req.Inputs, req.Rows); err != nil {
			return store.Session{}, &badRequest{err}
		}
		for _, id := range append([]string{req.From}, req.PauseAt...) {
			if id != "" && !workflows.HasStep(wf.Steps, id) {
				return store.Session{}, &badRequest{fmt.Errorf("workflow %s version %d has no step %q", v.WorkflowID, v.Version, id)}
			}
		}
		s.WorkflowID, s.WorkflowVersion, s.Rows = v.WorkflowID, v.Version, plainCells(wf, req.Rows)
		if req.Trial != "" {
			s.WorkflowID = "" // no saved workflow: a trial is never one of a workflow's runs
		}
		payload.Inputs, payload.Rows, payload.Answers = req.Inputs, req.Rows, req.Answers
		payload.From, payload.PauseAt = req.From, req.PauseAt
		payload.Workflow = &protocol.Workflow{ID: v.WorkflowID, Version: v.Version, File: v.File}
	}
	if req.Agent != "" {
		a, err := p.st.AgentVersion(ctx, req.Agent, req.AgentVersion)
		if err != nil {
			return store.Session{}, err
		}
		s.AgentID, s.AgentVersion = a.AgentID, a.Version
		payload.Agent = protocol.Agent{Model: a.Model, Name: a.Name, Version: strconv.Itoa(a.Version), Files: a.Files, Harness: a.Harness}
	}
	payload.Think = req.Think
	if req.Watch {
		if payload.Agent.Harness != protocol.HarnessLive && payload.Agent.Harness != protocol.HarnessOwn {
			return store.Session{}, &badRequest{errors.New("an agent gitagent runs does not watch the screen: leave watch out, or choose an agent in the live harness or Comm Head's own loop")}
		}
		payload.Watch = true
		// The screen goes to the agent's model service, so it is kept in
		// the audit log before the chat starts, as a person's watch is.
		e := store.AuditEntry{Actor: req.Actor, Action: "chat.watch", Subject: s.ID, Detail: cmp.Or(c.Name, c.ID)}
		if err := p.st.AddAudit(context.WithoutCancel(ctx), e); err != nil {
			return store.Session{}, err
		}
	}
	if err := p.st.AddSession(ctx, s); err != nil {
		return store.Session{}, err
	}
	status, reply, err := callCommHead(ctx, c, http.MethodPost, "/v1/sessions", payload)
	switch {
	case errors.Is(err, errNotSent):
		return store.Session{}, p.f.endUnsent(ctx, s.ID, err)
	case err != nil, status == http.StatusBadGateway, status == http.StatusGatewayTimeout:
		// Comm Head may have taken it all the same: no answer came, or a
		// gateway between lost Comm Head's. The follower asks for its
		// events, and ends it should Comm Head have none.
	case status == http.StatusConflict:
		return store.Session{}, p.f.endUnsent(ctx, s.ID, errBusy)
	case status == http.StatusTooManyRequests:
		return store.Session{}, p.f.endUnsent(ctx, s.ID, fmt.Errorf("%w: %s", errTooSoon, reasonIn(reply)))
	case status != http.StatusCreated && status != http.StatusOK:
		return store.Session{}, p.f.endUnsent(ctx, s.ID, &commHeadRefused{"start the session", http.StatusText(status), reasonIn(reply)})
	}
	p.f.start(s.ID)
	kept, err := p.st.Session(ctx, s.ID)
	if err != nil {
		// Comm Head has it, or may: an error now would have it started
		// again, and its rows played twice.
		p.lg.Printf("session %s was started, but could not be read back: %v", s.ID, err)
		return s, nil
	}
	return kept, nil
}

// rowsFromCSV reads rows from CSV text, its first line naming the columns
// as a person writes them, each named as a recording names its columns
// (workflows.ColumnName): "Account Number" is account_number. Two cells
// giving one name, or a cell giving none, are refused, naming them.
func rowsFromCSV(text string) ([]map[string]string, error) {
	records, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read rows_csv: %w", err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	columns, err := workflows.ColumnNames(records[0])
	if err != nil {
		return nil, err
	}
	var rows []map[string]string
	for _, record := range records[1:] {
		row := map[string]string{}
		for i, column := range columns {
			row[column] = record[i]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// plainCells is rows without the cells of the workflow's sealed columns,
// which the Console never keeps.
func plainCells(wf *workflows.Workflow, rows []map[string]string) []map[string]string {
	var sealed []string
	if in := wf.RowsInput(); in != nil {
		sealed = in.SealedColumns
	}
	out := make([]map[string]string, 0, len(rows))
	for _, row := range rows {
		plain := maps.Clone(row)
		maps.DeleteFunc(plain, func(column, _ string) bool { return slices.Contains(sealed, column) })
		out = append(out, plain)
	}
	return out
}

// The sessions GET /api/sessions answers: sessionsShown unless the
// request asks for another number, at most sessionsMost.
const (
	sessionsShown = 200
	sessionsMost  = 1000
)

// listSessions answers GET /api/sessions?limit=N&workflow=W: the newest N
// sessions (sessionsShown when not asked, at most sessionsMost), of
// workflow W alone when it is given, the newest first, each with its rows
// counted, never read. The trials of recordings' drafts, which are no
// runs, are left out unless ?trials=1. The events that count them are
// read in one go for the whole list.
func listSessions(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		limit := sessionsShown
		if text := r.URL.Query().Get("limit"); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 {
				return &badRequest{fmt.Errorf("limit %q: give a number from 1", text)}
			}
			limit = min(n, sessionsMost)
		}
		all, err := st.NewestSessions(r.Context(), r.URL.Query().Get("workflow"), r.URL.Query().Get("trials") == "1", limit)
		if err != nil {
			return err
		}
		ids := make([]string, len(all))
		for i, s := range all {
			ids[i] = s.ID
		}
		events, err := st.EventsOfKindIn(r.Context(), ids, protocol.KindRowDone, protocol.KindUsage)
		if err != nil {
			return err
		}
		list := []sessionView{}
		for _, s := range all {
			v := rowsCounted(s, events[s.ID])
			v.RowOutcomes = nil // the list counts them; one session gives them
			list = append(list, v)
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// withRows is session s as the Console answers it, with how each row ended,
// from its row_done events, and the rows counted. Only those events and
// the usage events are read, not the thousands of steps a long run has.
func withRows(ctx context.Context, st keeper, s store.Session) (sessionView, error) {
	events, err := st.EventsOfKind(ctx, s.ID, protocol.KindRowDone, protocol.KindUsage)
	if err != nil {
		return sessionView{}, err
	}
	return rowsCounted(s, events), nil
}

// rowsCounted is session s as the Console answers it, with how each row
// ended and the rows counted, from events, its row_done and usage events.
func rowsCounted(s store.Session, events []store.Event) sessionView {
	v := sessionViewOf(s)
	v.RowsTotal = s.RowCount
	for _, e := range events {
		if e.Kind == protocol.KindUsage {
			var used protocol.Event
			if json.Unmarshal(e.Raw, &used) == nil && used.Usage != nil {
				v.Usage = cmp.Or(v.Usage, &protocol.Usage{})
				v.Usage.InputTokens += used.Usage.InputTokens
				v.Usage.OutputTokens += used.Usage.OutputTokens
				v.Usage.Requests += used.Usage.Requests
				v.Usage.CostUSD += used.Usage.CostUSD
			}
			continue
		}
		if e.Kind != protocol.KindRowDone {
			continue
		}
		var done rowOutcome
		if json.Unmarshal(e.Raw, &done) != nil {
			continue
		}
		v.RowOutcomes = append(v.RowOutcomes, done)
		switch done.Outcome {
		case protocol.OutcomeDone:
			v.RowsDone++
		case protocol.OutcomeNeedsPerson:
			v.RowsWaiting++
		case protocol.OutcomeStopped, protocol.OutcomeSkipped: // a row a person stopped or left is neither
		default:
			v.RowsFailed++
		}
	}
	// A row that starts always ends with a row_done, so none means the
	// session failed before its first row.
	v.FailedBeforeRows = s.Outcome == protocol.OutcomeFailed && s.RowCount > 0 && len(v.RowOutcomes) == 0
	return v
}

// getSession answers GET /api/sessions/{id}: the session, with how it was
// played, its rows (a sealed cell as ••••) and how each row ended, at
// which step and why, and what its submit put again (rowResult), for a
// person watching it; and its rows'
// plain cells and how each row ended, from its row_done events.
func getSession(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		s, err := p.st.Session(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		v, err := withRows(r.Context(), p.st, s)
		if err != nil {
			return err
		}
		sealed, err := p.sealedOf(r.Context(), s)
		if err != nil {
			return err
		}
		events, err := p.st.EventsOfKind(r.Context(), s.ID, protocol.KindRowDone, protocol.KindStepFailed, protocol.KindStepDone)
		if err != nil {
			return err
		}
		if v.playedHow, err = howPlayed(r.Context(), p.st, s); err != nil {
			return err
		}
		v.Rows, v.RowResults = shownRows(s.Rows, sealed), rowResultsIn(events)
		answer(w, http.StatusOK, v)
		return nil
	}
}

// streamSession answers GET /api/sessions/{id}/events with the session's
// events as Server-Sent Events, each as its Comm Head sent it: those after
// the Last-Event-ID the browser gives (or ?after=), then each as it is
// kept, until the session has ended and its last is sent.
func streamSession(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, id := r.Context(), r.PathValue("id")
		if _, err := p.st.Session(ctx, id); err != nil {
			return err
		}
		after, err := resumeFrom(r)
		if err != nil {
			return &badRequest{err}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flush := func() {
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		for {
			wake := p.f.waiter(id)
			events, err := p.st.Events(ctx, id, after)
			if err != nil {
				return nil // the stream ends, and the browser resumes it
			}
			for _, e := range events {
				if writeEvent(w, e) != nil {
					return nil
				}
				after = e.ID
			}
			flush()
			s, err := p.st.Session(ctx, id)
			if err != nil {
				return nil
			}
			if !s.EndedAt.IsZero() {
				// Its every event is kept before it ends: send those left.
				rest, _ := p.st.Events(ctx, id, after)
				for _, e := range rest {
					writeEvent(w, e)
				}
				flush()
				return nil
			}
			select {
			case <-ctx.Done():
				return nil
			case <-p.closing:
				return nil // the browser asks again of the Console that comes next
			case <-wake:
			case <-time.After(streamKeepalive):
				if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
					return nil
				}
				flush()
			}
		}
	}
}

// writeEvent writes a kept event as one Server-Sent Event: its id, its
// kind as the event's name when it is lower-case letters and _, and its
// exact bytes on one data line, as Comm Head sent them on one.
func writeEvent(w io.Writer, e store.Event) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "id: %d\n", e.ID)
	if e.Kind != "" && !strings.ContainsFunc(e.Kind, func(c rune) bool { return (c < 'a' || c > 'z') && c != '_' }) {
		fmt.Fprintf(&b, "event: %s\n", e.Kind)
	}
	fmt.Fprintf(&b, "data: %s\n\n", e.Raw)
	_, err := w.Write(b.Bytes())
	return err
}

// resumeFrom is the event id a stream starts after: the Last-Event-ID
// header a browser sends when it comes back, or ?after=, or 0 for all.
func resumeFrom(r *http.Request) (int64, error) {
	v := r.Header.Get("Last-Event-ID")
	if v == "" {
		v = r.URL.Query().Get("after")
	}
	if v == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id < 0 {
		return 0, fmt.Errorf("the event id to resume after is %q, not a number from 0", v)
	}
	return id, nil
}

// stopSession answers POST /api/sessions/{id}/stop: it asks the session's
// computer to stop it, and answers 204 once it has.
func stopSession(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		s, err := p.st.Session(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		c, err := p.reg.Get(ctx, s.ComputerID)
		if err != nil {
			return err
		}
		status, reply, err := callCommHead(ctx, c, http.MethodPost, "/v1/sessions/"+s.ID+"/stop", nil)
		switch {
		case err != nil:
			return err
		case status != http.StatusNoContent:
			return &commHeadRefused{"stop the session", http.StatusText(status), reasonIn(reply)}
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// steerSession answers POST /api/sessions/{id}/steer: a person's pause,
// resume, leave of a row, message for the agent or stop of a chat's task,
// {"action", "row", "text"}, checked by the protocol's own rule and sent to the session's
// computer, which takes it before the next step; 200 with the session's id
// and the action, kept in the audit log as its words (never a message's),
// 409 with the computer's reason when it cannot take it as the session
// stands (ended, or no agent listens), 404 when the computer no longer has
// the session.
func steerSession(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		st, err := protocol.DecodeSteer(r.Body)
		if err != nil {
			return &badRequest{err}
		}
		s, err := p.st.Session(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		c, err := p.reg.Get(ctx, s.ComputerID)
		if err != nil {
			return err
		}
		status, reply, err := callCommHead(ctx, c, http.MethodPost, "/v1/sessions/"+s.ID+"/steer", st)
		switch {
		case err != nil:
			return err
		case status == http.StatusConflict:
			return fmt.Errorf("%w: %s", errNotSteered, cmp.Or(reasonIn(reply), "it has ended"))
		case status == http.StatusNotFound:
			return fmt.Errorf("%w: its computer no longer has session %s", store.ErrNotFound, s.ID)
		case status != http.StatusNoContent:
			return &commHeadRefused{"steer the session", http.StatusText(status), reasonIn(reply)}
		}
		answer(w, http.StatusOK, map[string]string{"id": s.ID, "action": st.Action})
		return nil
	}
}

// answerSession answers POST /api/sessions/{id}/answer: a person's
// decision on an approval the session asked for with an approval_asked
// event, {"id", "decision", "text"} (protocol.Approval), checked by the
// protocol's rule and sent to the session's computer; 200 with the
// session's id and the decision and approval as its action, which the
// audit log keeps as run.approve, never the person's words; 404 when the
// computer has no such session or approval.
func answerSession(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		a, err := protocol.DecodeApproval(r.Body)
		if err != nil {
			return &badRequest{err}
		}
		s, err := p.st.Session(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		c, err := p.reg.Get(ctx, s.ComputerID)
		if err != nil {
			return err
		}
		status, reply, err := callCommHead(ctx, c, http.MethodPost, "/v1/sessions/"+s.ID+"/answer", a)
		switch {
		case err != nil:
			return err
		case status == http.StatusNotFound:
			return fmt.Errorf("%w: %s", store.ErrNotFound, cmp.Or(reasonIn(reply), "its computer has no such approval"))
		case status != http.StatusNoContent:
			return &commHeadRefused{"take the answer", http.StatusText(status), reasonIn(reply)}
		}
		answer(w, http.StatusOK, map[string]string{"id": s.ID, "action": a.Decision + " " + a.ID})
		return nil
	}
}

// callCommHead sends method to path on computer c's Comm Head, with body
// as JSON when it is not nil and its access token when it has one, and
// returns the answer's status and body, of maxBody bytes at most. It gives
// up after commHeadLimit.
func callCommHead(ctx context.Context, c computers.Computer, method, path string, body any) (int, []byte, error) {
	return callCommHeadUpTo(ctx, c, method, path, body, maxBody)
}

// callCommHeadUpTo is callCommHead for an answer of up to limit bytes; a
// longer one is refused, not cut short.
func callCommHeadUpTo(ctx context.Context, c computers.Computer, method, path string, body any, limit int64) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commHeadLimit)
	defer cancel()
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("encode what to send the computer's Comm Head: %w", err)
		}
		in = bytes.NewReader(b)
	}
	req, err := commHeadRequest(ctx, c, method, path, in)
	if err != nil {
		return 0, nil, fmt.Errorf("ask the computer's Comm Head: %w", err)
	}
	res, err := doCommHead(c, req)
	switch {
	case errors.Is(err, errNotSent):
		return 0, nil, &commHeadFailed{err}
	case err != nil:
		return 0, nil, &commHeadFailed{fmt.Errorf("%w: %w", errNotReached, err)}
	}
	defer res.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return 0, nil, &commHeadFailed{fmt.Errorf("read the computer's Comm Head's answer: %w", err)}
	}
	if int64(len(reply)) > limit {
		return 0, nil, &commHeadFailed{fmt.Errorf("the computer's Comm Head answered more than %d bytes", limit)}
	}
	return res.StatusCode, reply, nil
}

// commHeadRequest is a request of method to path on computer c's Comm
// Head, with body (nil for none) and its access token when it has one. A
// change says it is JSON even with no body, as Comm Head refuses any other
// (internal/access).
func commHeadRequest(ctx context.Context, c computers.Computer, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Address+path, body)
	if err != nil {
		return nil, err
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	}
	return req, nil
}

// reasonIn is the reason a Comm Head's error answer gives, {"error": "..."},
// or "".
func reasonIn(reply []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	json.Unmarshal(reply, &e)
	return e.Error
}

// newID returns a new id with prefix, such as "s_5e1f0a9b2c3d4e7f": lower
// case, as a session's id must be.
func newID(prefix string) string {
	b := make([]byte, 8)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}
