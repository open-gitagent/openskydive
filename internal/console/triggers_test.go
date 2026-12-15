// Tests for triggers: one made, listed, rotated and revoked through the
// Console's API; another system's signed calls queuing records once each;
// and the dispatcher playing them on the trigger's computer and calling
// each one's end back, signed, again until it is heard.

package console

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/triggers"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// triggerAnswer is a trigger as the Console answers it, with its secrets
// when it was made or rotated.
type triggerAnswer struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	CallbackURL    string         `json:"callback_url"`
	Revoked        bool           `json:"revoked"`
	CallPath       string         `json:"call_path"`
	Secret         string         `json:"secret"`
	CallbackSecret string         `json:"callback_secret"`
	Records        map[string]int `json:"records"`
}

// recordAnswer is a trigger's record as the Console answers it.
type recordAnswer struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Session  string `json:"session"`
	Context  string `json:"context"`
	Attempts int    `json:"callback_attempts"`
}

// call sends body to path, signed with secret at time at, and returns the
// answer's status and body; a read sends none, and body is then what it is
// signed over, its path.
func call(t *testing.T, srv *httptest.Server, method, path, secret, body string, at time.Time) (int, string) {
	t.Helper()
	sent := body
	if method == http.MethodGet {
		sent = "" // a read sends no body, and is signed over its path
	}
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Trigger-Timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set("X-Trigger-Signature", triggers.Sign(secret, at.Unix(), []byte(body)))
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// makeTrigger makes a trigger on workflow and computer whose callbacks go
// to callback, and returns it with its secrets.
func makeTrigger(t *testing.T, srv *httptest.Server, workflow, computer, callback string) triggerAnswer {
	t.Helper()
	status, got := do(t, srv, http.MethodPost, "/api/workflows/"+workflow+"/triggers",
		body(t, map[string]string{"name": "Bank requests", "computer": computer, "callback_url": callback}))
	if status != http.StatusCreated {
		t.Fatalf("make a trigger: %d %s", status, got)
	}
	return decode[triggerAnswer](t, got)
}

// token is the access token of the computers triggers play on, as a
// trigger plays on no computer without one.
const token = "trigger-tests-access-token-0123456789abcdef012345"

// oneRecord is a call handing over one record for the banking workflow,
// its account number sealed.
const oneRecord = `{"records":[{"id":"req-1","fields":{"bank":"XB National","account_number":"4410003"},"context":"form 1"}]}`

// TestATriggerIsMadeListedRotatedAndRevoked checks that a trigger is made
// on a workflow over rows, its two secrets answered once, never listed;
// that a rotate gives both anew and a revoke ends it; that a callback
// address that is not public https, a computer the Console does not know,
// and a workflow with no rows are refused; and that each change is in the
// audit log, its making as done to the trigger made, no secret with it.
func TestATriggerIsMadeListedRotatedAndRevoked(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	tr := makeTrigger(t, srv, workflowID, computerID, "https://hooks.example.com/bank")
	if !strings.HasPrefix(tr.Secret, "trs_") || !strings.HasPrefix(tr.CallbackSecret, "tcs_") || tr.CallPath != "/hooks/triggers/"+tr.ID {
		t.Fatalf("made %+v", tr)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/workflows/"+workflowID+"/triggers", ""); !strings.Contains(got, `"Bank requests"`) || strings.Contains(got, tr.Secret) {
		t.Errorf("the list: %s", got)
	}
	_, got := do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/rotate", "")
	if rotated := decode[triggerAnswer](t, got); rotated.Secret == tr.Secret || rotated.CallbackSecret == tr.CallbackSecret || !strings.HasPrefix(rotated.Secret, "trs_") {
		t.Errorf("rotated %+v", rotated)
	}
	if _, got := do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/revoke", ""); !decode[triggerAnswer](t, got).Revoked {
		t.Errorf("revoked: %s", got)
	}
	_, got = do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": "name: Once\nsystem: windows\nsteps:\n  - {id: go, action: Go., click: {window: Form, name: Go}}\n"}))
	once := decode[workflow](t, got).ID
	// Another workflow of its own name, as two workflows may not share one.
	asking := strings.NewReplacer("name: Bank accounts\n", "name: Bank accounts of a company\n", "inputs:\n", "inputs:\n  - {name: company, type: text}\n").Replace(banking)
	_, got = do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": asking}))
	asked := decode[workflow](t, got).ID
	for name, c := range map[string]struct {
		workflow, computer, callback string
		status                       int
	}{
		"an http callback":         {workflowID, computerID, "http://hooks.example.com/bank", http.StatusBadRequest},
		"a private callback":       {workflowID, computerID, "https://10.0.0.5/bank", http.StatusBadRequest},
		"an unknown computer":      {workflowID, "c_none", "https://hooks.example.com/bank", http.StatusNotFound},
		"a workflow with no rows":  {once, computerID, "https://hooks.example.com/bank", http.StatusBadRequest},
		"an input no record gives": {asked, computerID, "https://hooks.example.com/bank", http.StatusBadRequest},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/workflows/"+c.workflow+"/triggers",
			body(t, map[string]string{"name": "x", "computer": c.computer, "callback_url": c.callback})); status != c.status {
			t.Errorf("%s answered %d: %s", name, status, got)
		}
	}
	_, got = do(t, srv, http.MethodGet, "/api/audit", "")
	for _, action := range []string{"trigger.create", "trigger.rotate", "trigger.revoke"} {
		if !strings.Contains(got, `"action":"`+action+`"`) {
			t.Errorf("the audit log lacks %s: %s", action, got)
		}
	}
	if strings.Contains(got, "trs_") || strings.Contains(got, "tcs_") {
		t.Errorf("a secret is in the audit log: %s", got)
	}
	var entries []struct{ Action, Subject string }
	json.Unmarshal([]byte(got), &entries)
	if !slices.ContainsFunc(entries, func(e struct{ Action, Subject string }) bool {
		return e.Action == "trigger.create" && e.Subject == tr.ID
	}) {
		t.Errorf("trigger.create is not kept as done to trigger %s: %s", tr.ID, got)
	}
}

// TestASignedCallQueuesItsRecordsOnce checks that a call signed with the
// trigger's secret queues its records, a repeat of an id a duplicate, the
// same signed call sent again too; that
// a call signed otherwise, or too long ago, is refused, and so is a record
// whose fields are not the workflow's columns, named without a value, and
// one the workflow cannot take; that a record is read back over a call
// signed over its path; that a revoked trigger takes no call and ends its
// queued records; and that the audit log keeps each call with no field.
func TestASignedCallQueuesItsRecordsOnce(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	tr := makeTrigger(t, srv, workflowID, computerID, "https://hooks.example.com/bank")
	path, now := tr.CallPath, time.Now()
	if status, got := call(t, srv, http.MethodPost, path, tr.Secret, oneRecord, now); status != http.StatusAccepted || !strings.Contains(got, `"status":"queued"`) {
		t.Fatalf("a call: %d %s", status, got)
	}
	if status, got := call(t, srv, http.MethodPost, path, tr.Secret, oneRecord, now.Add(time.Second)); status != http.StatusAccepted || !strings.Contains(got, `"status":"duplicate"`) {
		t.Errorf("the call again, signed anew: %d %s", status, got)
	}
	if status, got := call(t, srv, http.MethodPost, path, tr.Secret, oneRecord, now); status != http.StatusAccepted || !strings.Contains(got, `"status":"duplicate"`) {
		t.Errorf("the first call sent again as it was signed: %d %s", status, got)
	}
	for name, c := range map[string]struct {
		secret, body string
		at           time.Time
		status       int
	}{
		"another secret":   {"trs_other", oneRecord, now, http.StatusUnauthorized},
		"signed too early": {tr.Secret, oneRecord, now.Add(-10 * time.Minute), http.StatusUnauthorized},
		"an unknown field": {tr.Secret, `{"id":"req-2","fields":{"bank":"XB National","account_number":"4410004","colour":"red"}}`, now, http.StatusBadRequest},
	} {
		status, got := call(t, srv, http.MethodPost, path, c.secret, c.body, c.at)
		if status != c.status || strings.Contains(got, "4410004") {
			t.Errorf("%s answered %d: %s", name, status, got)
		}
	}
	status, got := call(t, srv, http.MethodGet, path+"/records/req-1", tr.Secret, path+"/records/req-1", now)
	if r := decode[recordAnswer](t, got); status != http.StatusOK || r.Status != "queued" || r.Context != "form 1" {
		t.Errorf("the record read back: %d %s", status, got)
	}
	if status, got := call(t, srv, http.MethodGet, path+"/records/req-1", tr.Secret, path+"/records/req-other", now); status != http.StatusUnauthorized {
		t.Errorf("a read signed over another record's path: %d %s", status, got)
	}
	if status, got := call(t, srv, http.MethodPost, path, tr.Secret, `{"id":"req-4","fields":{"bank":"XB National","account_number":"⟪pin⟫"}}`, now); status != http.StatusBadRequest || !strings.Contains(got, "req-4") {
		t.Errorf("a record the workflow cannot take: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"req-1"`) || strings.Contains(got, "4410003") {
		t.Errorf("the records listed: %s", got)
	}
	do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/revoke", "")
	if status, got := call(t, srv, http.MethodPost, path, tr.Secret, `{"id":"req-3","fields":{"bank":"XB National","account_number":"4410005"}}`, now); status != http.StatusForbidden {
		t.Errorf("a call to a revoked trigger: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"failed"`) || !strings.Contains(got, "revoked") {
		t.Errorf("a revoke left the queued record waiting: %s", got)
	}
	_, got = do(t, srv, http.MethodGet, "/api/audit", "")
	if !strings.Contains(got, `"action":"trigger.call"`) || strings.Contains(got, "4410003") || strings.Contains(got, "XB National") {
		t.Errorf("the audit log: %s", got)
	}
}

// tick plays what is queued, ends what has played, and calls back what is
// due, once, in that order, as the dispatcher's two loops do, and waits
// for the callbacks it sent; what goes wrong is logged, as they log it.
func tick(t *testing.T, d *triggers.Dispatcher) {
	t.Helper()
	if err := errors.Join(d.Play(t.Context()), d.CallBack(t.Context())); err != nil {
		t.Logf("triggers: %v", err)
	}
	d.Wait()
}

// callbacks is a pretend caller's callback address: it keeps each callback
// it is sent, and answers the first fail with 500, then 204.
type callbacks struct {
	srv  *httptest.Server
	mu   sync.Mutex
	fail int
	got  []*http.Request
	body []string
}

// startCallbacks starts a pretend caller that fails its first fail
// callbacks.
func startCallbacks(t *testing.T, fail int) *callbacks {
	t.Helper()
	cb := &callbacks{fail: fail}
	cb.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		cb.mu.Lock()
		defer cb.mu.Unlock()
		cb.got, cb.body = append(cb.got, r), append(cb.body, string(b))
		if len(cb.got) <= cb.fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(cb.srv.Close)
	return cb
}

// TestTheDispatcherPlaysRecordsAndCallsBack checks that the dispatcher
// starts a session on the trigger's computer with its queued records as
// rows, the session naming the trigger, its rows answered by the
// trigger's caller, not in the Console; that once the session ends each
// record ends as its row did and is called back, signed with the callback
// secret, carrying its context and no field; and that a callback that
// fails is sent again when its retry is due.
func TestTheDispatcherPlaysRecordsAndCallsBack(t *testing.T) {
	c := startCommHead(t, false, false)
	p := testParts(t, nil)
	p.allowPrivate = true
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	workflowID := decode[workflow](t, got).ID
	cb := startCallbacks(t, 1)
	tr := makeTrigger(t, srv, workflowID, pc.ID, cb.srv.URL+"/bank")
	now := time.Now()
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now); status != http.StatusAccepted {
		t.Fatalf("a call: %d %s", status, got)
	}
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took == nil || len(took.Rows) != 1 || took.Rows[0]["account_number"] != "4410003" {
		t.Fatalf("the session started with %+v", took)
	}
	if s := ended(t, srv, took.ID); s.Trigger != tr.ID {
		t.Errorf("the session names trigger %q, want %q", s.Trigger, tr.ID)
	}
	answer := body(t, map[string]any{"computer": pc.ID, "workflow": workflowID, "mode": "as_recorded",
		"rows": []map[string]string{{"bank": "XB National", "account_number": "4410003"}}, "answering": took.ID})
	if status, got := do(t, srv, http.MethodPost, "/api/sessions", answer); status != http.StatusBadRequest || !strings.Contains(got, "caller") {
		t.Errorf("rows of a trigger's session answered in the Console: %d %s", status, got)
	}
	tick(t, d)
	now = now.Add(20 * time.Second)
	tick(t, d)
	_, got = do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", "")
	var listed []recordAnswer
	json.Unmarshal([]byte(got), &listed)
	if len(listed) != 1 || listed[0].Status != "done" || listed[0].Session != took.ID || listed[0].Attempts != 2 {
		t.Fatalf("the records: %s", got)
	}
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if len(cb.got) != 2 {
		t.Fatalf("%d callbacks sent, want the failed one and its retry", len(cb.got))
	}
	last := cb.got[1]
	if err := triggers.Verify(tr.CallbackSecret, last.Header.Get("X-Trigger-Timestamp"), last.Header.Get("X-Trigger-Signature"), []byte(cb.body[1]), now); err != nil {
		t.Errorf("the callback's signature: %v", err)
	}
	var said map[string]any
	json.Unmarshal([]byte(cb.body[1]), &said)
	if said["record"] != "req-1" || said["status"] != "done" || said["context"] != "form 1" || said["session"] != took.ID || strings.Contains(cb.body[1], "4410003") {
		t.Errorf("the callback said %s", cb.body[1])
	}
}

// TestABusyComputerHoldsItsRecordsBack checks that records whose computer
// is busy wait queued, the dispatcher trying again only a while later, not
// at each tick; and that records whose computer was removed fail.
func TestABusyComputerHoldsItsRecordsBack(t *testing.T) {
	c := startCommHead(t, true, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	tick(t, d)
	if _, got := do(t, srv, http.MethodGet, "/api/sessions", ""); strings.Count(got, `"id":"s_`) != 1 {
		t.Errorf("a busy computer was asked again at each tick: %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the record does not wait for the busy computer: %s", got)
	}
	do(t, srv, http.MethodDelete, "/api/computers/"+pc.ID, "")
	now = now.Add(5 * time.Minute)
	tick(t, d)
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"failed"`) {
		t.Errorf("a record whose computer was removed still waits: %s", got)
	}
}

// TestRefusedCallsAreAuditedOnceAMinute checks that calls refused for
// their signature, which anyone may send as the hook asks for no Console
// token, make one audit entry a minute for their trigger, saying how many
// more were refused, not one each.
func TestRefusedCallsAreAuditedOnceAMinute(t *testing.T) {
	c := startCommHead(t, false, false)
	srv, computerID, workflowID := startWith(t, c)
	tr := makeTrigger(t, srv, workflowID, computerID, "https://hooks.example.com/bank")
	for range 5 {
		if status, got := call(t, srv, http.MethodPost, tr.CallPath, "trs_other", oneRecord, time.Now()); status != http.StatusUnauthorized {
			t.Fatalf("a call signed with another secret: %d %s", status, got)
		}
	}
	_, got := do(t, srv, http.MethodGet, "/api/audit", "")
	if n := strings.Count(got, `refused: `); n != 1 {
		t.Errorf("%d refusals in the audit log, want 1: %s", n, got)
	}
}

// TestAScheduledTriggerPlaysItsRecordsAtItsTime checks that a trigger
// with a schedule keeps the records that come before its next time
// queued, and plays them once that time has come.
func TestAScheduledTriggerPlaysItsRecordsAtItsTime(t *testing.T) {
	c := startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	now := time.Now()
	at := now.Add(time.Hour).UTC().Format("15:04")
	status, got := do(t, srv, http.MethodPost, "/api/workflows/"+decode[workflow](t, got).ID+"/triggers", body(t, map[string]any{
		"name": "Bank requests at night", "computer": pc.ID, "callback_url": "https://hooks.example.com/bank",
		"schedule": map[string]any{"times": []string{at}}}))
	if status != http.StatusCreated || !strings.Contains(got, `"next_at"`) {
		t.Fatalf("make a trigger with a schedule: %d %s", status, got)
	}
	tr := decode[triggerAnswer](t, got)
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	c.mu.Lock()
	early := c.took
	c.mu.Unlock()
	if early != nil {
		t.Fatalf("the record played before its time: %+v", early)
	}
	now = now.Add(2 * time.Hour)
	tick(t, d)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.took == nil || len(c.took.Rows) != 1 {
		t.Errorf("at its time the session started with %+v", c.took)
	}
}

// noRows is a workflow that takes no rows and no input without a default.
const noRows = `name: Daily report
system: windows
steps:
  - {id: open, action: Open the reports., open: {app: reports}}
`

// TestAScheduleStartsAWorkflowThatTakesNoRows checks that a trigger on a
// workflow that takes no rows needs a schedule and no callback, and plays
// the workflow once at each of its times, not at a time before it was
// made; and that it takes no call.
func TestAScheduleStartsAWorkflowThatTakesNoRows(t *testing.T) {
	c := startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": noRows}))
	path := "/api/workflows/" + decode[workflow](t, got).ID + "/triggers"
	if status, got := do(t, srv, http.MethodPost, path, body(t, map[string]any{"name": "Daily", "computer": pc.ID})); status != http.StatusBadRequest {
		t.Errorf("a trigger with no schedule on a workflow with no rows: %d %s", status, got)
	}
	now := time.Now()
	at := now.Add(-time.Hour).UTC().Format("15:04") // an hour ago today: before the trigger was made
	status, got := do(t, srv, http.MethodPost, path, body(t, map[string]any{"name": "Daily", "computer": pc.ID,
		"schedule": map[string]any{"times": []string{at}}}))
	if status != http.StatusCreated {
		t.Fatalf("make a scheduled trigger: %d %s", status, got)
	}
	tr := decode[triggerAnswer](t, got)
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now); status != http.StatusBadRequest {
		t.Errorf("a call to a trigger of a workflow with no rows: %d %s", status, got)
	}
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	if _, got := do(t, srv, http.MethodGet, "/api/sessions", ""); strings.Contains(got, `"id":"s_`) {
		t.Fatalf("a time before the trigger was made played: %s", got)
	}
	now = now.Add(24 * time.Hour)
	tick(t, d)
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took == nil || len(took.Rows) != 0 {
		t.Fatalf("at its time the session started with %+v", took)
	}
	ended(t, srv, took.ID)
	tick(t, d)
	if _, got := do(t, srv, http.MethodGet, "/api/sessions", ""); strings.Count(got, `"id":"s_`) != 1 {
		t.Errorf("the same time played again: %s", got)
	}
}

// TestAScheduleWhoseComputerIsBusyHoldsUpNoOtherTrigger checks that a
// scheduled trigger whose computer refuses the session, busy, leaves the
// other triggers to play in the same tick, and is asked again only a
// while later, not at each tick.
func TestAScheduleWhoseComputerIsBusyHoldsUpNoOtherTrigger(t *testing.T) {
	busy := startCommHead(t, true, false)
	free := startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	busyPC := add(t, srv, body(t, map[string]string{"name": "Busy AVD", "address": busy.srv.URL, "access_token": token}))
	freePC := add(t, srv, body(t, map[string]string{"name": "Free AVD", "address": free.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, freePC.ID, "https://hooks.example.com/bank")
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	_, got = do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": noRows}))
	at := now.Add(-time.Hour).UTC().Format("15:04")
	if status, got := do(t, srv, http.MethodPost, "/api/workflows/"+decode[workflow](t, got).ID+"/triggers", body(t, map[string]any{
		"name": "Daily", "computer": busyPC.ID, "schedule": map[string]any{"times": []string{at}}})); status != http.StatusCreated {
		t.Fatalf("make the scheduled trigger: %d %s", status, got)
	}
	now = now.Add(24 * time.Hour)
	d := newDispatcher(p, func() time.Time { return now })
	for range 3 {
		tick(t, d)
	}
	free.mu.Lock()
	took := free.took
	free.mu.Unlock()
	if took == nil || len(took.Rows) != 1 {
		t.Errorf("the free computer's trigger started with %+v", took)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/sessions", ""); strings.Count(got, `"id":"s_`) != 2 {
		t.Errorf("want the free computer's session and one refused on the busy one: %s", got)
	}
}

// TestRefusalsAreKeptOnceAMinuteSayingHowManyMore checks that of a
// trigger's refused calls, the first is kept, those within a minute only
// counted, and the next a minute later kept with that count; another
// trigger's are its own.
func TestRefusalsAreKeptOnceAMinuteSayingHowManyMore(t *testing.T) {
	q := newRefusals()
	at := time.Now()
	if keep, more := q.note("trg_1", at); !keep || more != 0 {
		t.Errorf("the first refusal: kept %v, %d more", keep, more)
	}
	for i := range 4 {
		if keep, _ := q.note("trg_1", at.Add(time.Duration(i+1)*10*time.Second)); keep {
			t.Errorf("refusal %d within the minute was kept", i+2)
		}
	}
	if keep, _ := q.note("trg_2", at.Add(20*time.Second)); !keep {
		t.Error("another trigger's first refusal was not kept")
	}
	if keep, more := q.note("trg_1", at.Add(61*time.Second)); !keep || more != 4 {
		t.Errorf("the refusal a minute later: kept %v, %d more; want kept, 4 more", keep, more)
	}
}

// TestRecordsGoToWhicheverOfATriggersComputersIsFree checks that a trigger
// made with more than one computer plays its records on one that is free
// while another is busy, at the same tick; that it is listed with all its
// computers; and that a computer the Console does not know, or the same
// one twice, is refused.
func TestRecordsGoToWhicheverOfATriggersComputersIsFree(t *testing.T) {
	busy, free := startCommHead(t, true, false), startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	first := add(t, srv, body(t, map[string]string{"name": "Bank AVD 1", "address": busy.srv.URL, "access_token": token}))
	second := add(t, srv, body(t, map[string]string{"name": "Bank AVD 2", "address": free.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	wf := decode[workflow](t, got).ID
	make := func(more ...string) (int, string) {
		return do(t, srv, http.MethodPost, "/api/workflows/"+wf+"/triggers", body(t, map[string]any{"name": "Bank requests",
			"computer": first.ID, "more_computers": more, "callback_url": "https://hooks.example.com/bank"}))
	}
	if status, got := make("c_nope"); status != http.StatusNotFound {
		t.Errorf("a computer the Console does not know: %d %s", status, got)
	}
	if status, got := make(first.ID); status != http.StatusBadRequest {
		t.Errorf("the same computer twice: %d %s", status, got)
	}
	status, got := make(second.ID)
	if status != http.StatusCreated || !strings.Contains(got, `"more_computers":["`+second.ID+`"]`) {
		t.Fatalf("make a trigger on two computers: %d %s", status, got)
	}
	tr := decode[triggerAnswer](t, got)
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	free.mu.Lock()
	took := free.took
	free.mu.Unlock()
	if took == nil || len(took.Rows) != 1 || took.Rows[0]["bank"] != "XB National" {
		t.Fatalf("the free computer took %+v, want the record's row", took)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the record still waits for the busy computer: %s", got)
	}
}

// TestATriggerTakesOnlyComputersOfItsWorkflowsSystem checks that a
// computer whose last health check says it runs another system than the
// workflow's is refused, as its first computer or one of the others, as
// a session there could only fail.
func TestATriggerTakesOnlyComputersOfItsWorkflowsSystem(t *testing.T) {
	windows, mac := startCommHead(t, false, false), startCommHead(t, false, false)
	windows.health = &protocol.Health{Build: "v1", Protocols: []int{protocol.Version}, System: "windows", Driver: "running"}
	mac.health = &protocol.Health{Build: "v1", Protocols: []int{protocol.Version}, System: "darwin", Driver: "running"}
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": windows.srv.URL}))
	mc := add(t, srv, body(t, map[string]string{"name": "A Mac", "address": mac.srv.URL}))
	for _, id := range []string{pc.ID, mc.ID} {
		if status, got := do(t, srv, http.MethodPost, "/api/computers/"+id+"/health-check", ""); status != http.StatusOK {
			t.Fatalf("health check: %d %s", status, got)
		}
	}
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	wf := decode[workflow](t, got).ID
	for name, b := range map[string]map[string]any{
		"first":  {"name": "Bank requests", "computer": mc.ID, "callback_url": "https://hooks.example.com/bank"},
		"others": {"name": "Bank requests", "computer": pc.ID, "more_computers": []string{mc.ID}, "callback_url": "https://hooks.example.com/bank"},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/workflows/"+wf+"/triggers", body(t, b)); status != http.StatusBadRequest || !strings.Contains(got, "macOS") && !strings.Contains(got, "darwin") {
			t.Errorf("a Mac as the %s computer of a Windows workflow: %d %s", name, status, got)
		}
	}
}

// TestATriggersComputersAreChanged checks that a trigger's computers are
// changed after it is made: its records then go to the new ones; that the
// same rules hold as when it is made (known, named once, of its
// workflow's system); that a revoked trigger is not changed; and that the
// change is in the audit log.
func TestATriggersComputersAreChanged(t *testing.T) {
	busy, free := startCommHead(t, true, false), startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	first := add(t, srv, body(t, map[string]string{"name": "Bank AVD 1", "address": busy.srv.URL, "access_token": token}))
	second := add(t, srv, body(t, map[string]string{"name": "Bank AVD 2", "address": free.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, first.ID, "https://hooks.example.com/bank")
	path := "/api/triggers/" + tr.ID + "/computers"
	for name, b := range map[string]map[string]any{
		"unknown": {"computer": "c_nope"},
		"twice":   {"computer": second.ID, "more_computers": []string{second.ID}},
		"none":    {"computer": ""},
	} {
		if status, got := do(t, srv, http.MethodPut, path, body(t, b)); status != http.StatusBadRequest && status != http.StatusNotFound {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
	status, got := do(t, srv, http.MethodPut, path, body(t, map[string]any{"computer": second.ID, "more_computers": []string{first.ID}}))
	if status != http.StatusOK || !strings.Contains(got, `"computer":"`+second.ID+`"`) || !strings.Contains(got, `"more_computers":["`+first.ID+`"]`) || strings.Contains(got, "secret") {
		t.Fatalf("changed: %d %s", status, got)
	}
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	free.mu.Lock()
	took := free.took
	free.mu.Unlock()
	if took == nil || len(took.Rows) != 1 {
		t.Errorf("the trigger's new computer took %+v", took)
	}
	if _, audit := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(audit, `"action":"trigger.change"`) {
		t.Errorf("the change is not in the audit log: %s", audit)
	}
	do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/revoke", "")
	if status, got := do(t, srv, http.MethodPut, path, body(t, map[string]any{"computer": first.ID})); status != http.StatusBadRequest {
		t.Errorf("a revoked trigger changed: %d %s", status, got)
	}
}

// TestAComputerRefusingTheSessionFailsItsRecords checks that a Comm Head
// that refuses a trigger's session for good, not busy, fails its records
// at once, saying why, rather than leave them queued and ask again each
// minute for ever.
func TestAComputerRefusingTheSessionFailsItsRecords(t *testing.T) {
	var asked int
	var mu sync.Mutex
	refusing := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
			mu.Lock()
			asked++
			mu.Unlock()
		}
		http.Error(w, `{"error": "this computer cannot take the session"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(refusing.Close)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": refusing.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	now = now.Add(2 * time.Minute)
	tick(t, d)
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"failed"`) || !strings.Contains(got, "cannot take the session") {
		t.Errorf("the record of a refused session: %s", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if asked != 1 {
		t.Errorf("the refusing computer was asked %d times, want once", asked)
	}
}

// TestARowOfASessionTheConsoleEndedIsNotFailed checks that when the
// Console ends a session its computer had started, its computer never
// saying how it ended (here, the computer removed meanwhile), a trigger's
// record whose row the session gave no end of ends needs_person, never
// failed, as it may have been done, while one whose row ended ends as it
// did.
func TestARowOfASessionTheConsoleEndedIsNotFailed(t *testing.T) {
	p := testParts(t, nil)
	ctx := t.Context()
	if err := p.st.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_gone",
		Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"bank": "a"}, Status: triggers.Queued},
		{ID: "r2", Fields: map[string]string{"bank": "b"}, Status: triggers.Queued}}); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"r1", "r2"} {
		if err := p.st.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: id, Status: triggers.Running, SessionID: "s_1", Row: i + 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_1", ComputerID: "c_gone", WorkflowID: "w_1", WorkflowVersion: 1, TriggerID: "trg_1"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []protocol.Event{{ID: 1, Kind: protocol.KindSessionStarted}, {ID: 2, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone}} {
		raw, _ := json.Marshal(e)
		if err := p.st.AddEvent(ctx, "s_1", store.Event{ID: e.ID, Kind: e.Kind, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.st.EndSession(ctx, "s_1", protocol.OutcomeFailed, "the computer was removed before every event of the session was kept"); err != nil {
		t.Fatal(err)
	}
	tick(t, newDispatcher(p, time.Now))
	for id, want := range map[string]string{"r1": triggers.Done, "r2": triggers.NeedsPerson} {
		if r, err := p.st.TriggerRecord(ctx, "trg_1", id); err != nil || r.Status != want {
			t.Errorf("record %s: %+v, %v; want %s", id, r, err, want)
		}
	}
}

// TestAScheduledTimeARefusingComputerRefusesIsNotAskedAgain checks that a
// scheduled time whose computer refuses the session for good is counted as
// played, in the audit log saying why, not asked again each minute.
func TestAScheduledTimeARefusingComputerRefusesIsNotAskedAgain(t *testing.T) {
	var asked int
	var mu sync.Mutex
	refusing := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
			mu.Lock()
			asked++
			mu.Unlock()
		}
		http.Error(w, `{"error": "this computer cannot take the session"}`, http.StatusBadRequest)
	}))
	t.Cleanup(refusing.Close)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": refusing.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": noRows}))
	now := time.Now()
	at := now.Add(-time.Hour).UTC().Format("15:04")
	if status, got := do(t, srv, http.MethodPost, "/api/workflows/"+decode[workflow](t, got).ID+"/triggers", body(t, map[string]any{
		"name": "Daily", "computer": pc.ID, "schedule": map[string]any{"times": []string{at}}})); status != http.StatusCreated {
		t.Fatalf("make the scheduled trigger: %d %s", status, got)
	}
	now = now.Add(24 * time.Hour)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	now = now.Add(2 * time.Minute)
	tick(t, d)
	mu.Lock()
	n := asked
	mu.Unlock()
	if n != 1 {
		t.Errorf("the refusing computer was asked %d times for one time, want once", n)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, "could not start") {
		t.Errorf("the refused time is not in the audit log: %s", got)
	}
}

// dueCallback keeps, in p's store, a trigger whose callbacks go to url and
// one record of it ended done, its callback due now.
func dueCallback(t *testing.T, p parts, url string, now time.Time) {
	t.Helper()
	ctx := t.Context()
	if err := p.st.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1",
		CallbackURL: url, Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"bank": "a"}, Status: triggers.Queued}}); err != nil {
		t.Fatal(err)
	}
	if err := p.st.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: "r1", Status: triggers.Done, CallbackDue: now}); err != nil {
		t.Fatal(err)
	}
}

// TestACallbackConnectsToNoPrivateAddress checks that a callback whose
// address names a host that resolves to a private address, here this
// computer's, is refused as it connects, whatever was checked when the
// trigger was made, and the caller there hears nothing.
func TestACallbackConnectsToNoPrivateAddress(t *testing.T) {
	cb := startCallbacks(t, 0)
	p := testParts(t, nil)
	now := time.Now()
	dueCallback(t, p, strings.Replace(cb.srv.URL, "127.0.0.1", "localhost", 1)+"/bank", now)
	d := newDispatcher(p, func() time.Time { return now })
	if err := d.CallBack(t.Context()); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	cb.mu.Lock()
	heard := len(cb.got)
	cb.mu.Unlock()
	if heard != 0 {
		t.Errorf("a callback reached a private address %d times", heard)
	}
	if r, err := p.st.TriggerRecord(t.Context(), "trg_1", "r1"); err != nil || !strings.Contains(r.CallbackError, "private address") {
		t.Errorf("the record after its callback: %+v, %v; want it not heard, as the address is private", r, err)
	}
}

// TestACallbackFollowsNoRedirect checks that a callback answered with a
// redirect is not heard, and the address it points to is never called.
func TestACallbackFollowsNoRedirect(t *testing.T) {
	elsewhere := startCallbacks(t, 0)
	redirecting := httptest.NewServer(http.RedirectHandler(elsewhere.srv.URL+"/stolen", http.StatusFound))
	t.Cleanup(redirecting.Close)
	p := testParts(t, nil)
	p.allowPrivate = true
	now := time.Now()
	dueCallback(t, p, redirecting.URL+"/bank", now)
	d := newDispatcher(p, func() time.Time { return now })
	if err := d.CallBack(t.Context()); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	elsewhere.mu.Lock()
	heard := len(elsewhere.got)
	elsewhere.mu.Unlock()
	if heard != 0 {
		t.Errorf("the redirect was followed %d times", heard)
	}
	if r, err := p.st.TriggerRecord(t.Context(), "trg_1", "r1"); err != nil || !strings.Contains(r.CallbackError, "302") {
		t.Errorf("the record after its callback: %+v, %v; want it not heard", r, err)
	}
}

// TestNoTriggerPlaysOnAComputerWithNoToken checks that a trigger's records
// wait, never sent, while its computer has no access token, as one whose
// token was taken away, or will not open, could be anyone's.
func TestNoTriggerPlaysOnAComputerWithNoToken(t *testing.T) {
	c := startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	tick(t, newDispatcher(p, func() time.Time { return now }))
	c.mu.Lock()
	took := c.took
	c.mu.Unlock()
	if took != nil {
		t.Errorf("a computer with no token was sent the records: %+v", took)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the record does not wait: %s", got)
	}
}

// oldLogin types a sealed column's cell into the address an app opens: a
// workflow saved before the rule that refuses it, which no longer reads.
const oldLogin = `name: Old login
system: windows
inputs:
  - {name: accounts, type: rows, columns: [bank, pin], sealed_columns: [pin]}
steps:
  - id: each
    action: Each.
    for_each:
      rows: accounts
      steps:
        - {id: open, action: Open the bank., open: {app: Bank, urls: ["https://bank.example.com/?p=${{ row.pin }}"]}}
`

// TestAWorkflowThatNoLongerReadsHoldsUpNoOtherTrigger checks that a
// trigger whose workflow no longer reads, the rules having changed since
// it was saved, fails its records, saying why, and holds up no other
// trigger's.
func TestAWorkflowThatNoLongerReadsHoldsUpNoOtherTrigger(t *testing.T) {
	if _, err := workflows.Parse([]byte(oldLogin)); err == nil {
		t.Fatal("oldLogin reads: the test needs a workflow the rules refuse")
	}
	ch := startCommHead(t, false, false)
	p := testParts(t, nil)
	ctx := t.Context()
	for _, c := range []computers.Computer{{ID: "c_1", Name: "A", Address: ch.srv.URL, AccessToken: token, CertSHA256: pinOf(ch.srv)}, {ID: "c_2", Name: "B", Address: ch.srv.URL, AccessToken: token, CertSHA256: pinOf(ch.srv)}} {
		if err := p.st.PutComputer(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	for id, file := range map[string]string{"w_old": oldLogin, "w_good": banking} {
		if _, err := p.st.SaveWorkflow(ctx, store.WorkflowVersion{WorkflowID: id, Name: id, Version: 1, File: file}); err != nil {
			t.Fatal(err)
		}
	}
	// The old one is made last and sorts first by id, so it is listed, and
	// played, before the other on any clock.
	fields := map[string]map[string]string{"trg_b_good": {"bank": "A", "account_number": "4410003"}, "trg_a_old": {"bank": "A", "pin": "9999"}}
	for _, tr := range []triggers.Trigger{{ID: "trg_b_good", WorkflowID: "w_good", ComputerID: "c_1"}, {ID: "trg_a_old", WorkflowID: "w_old", ComputerID: "c_2"}} {
		tr.Name, tr.Secret, tr.CallbackSecret = tr.ID, "trs_"+tr.ID, "tcs_"+tr.ID
		if err := p.st.SaveTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.AddRecords(ctx, tr.ID, []triggers.Record{{ID: "r1", Fields: fields[tr.ID], Status: triggers.Queued}}); err != nil {
			t.Fatal(err)
		}
	}
	tick(t, newDispatcher(p, time.Now))
	if r, err := p.st.TriggerRecord(ctx, "trg_a_old", "r1"); err != nil || r.Status != triggers.Failed {
		t.Errorf("the record of the workflow that no longer reads: %+v, %v; want failed", r, err)
	}
	if r, err := p.st.TriggerRecord(ctx, "trg_b_good", "r1"); err != nil || r.Status != triggers.Running {
		t.Errorf("the other trigger's record: %+v, %v; want it playing", r, err)
	}
}

// TestARowInProgressWhenCommHeadStoppedIsNotFailed checks that when Comm
// Head stops in the middle of a session, its end saying so, the row it was
// playing ends needs_person, as it may have been done, while a row it
// never began fails and a row it ended ends as it did.
func TestARowInProgressWhenCommHeadStoppedIsNotFailed(t *testing.T) {
	p := testParts(t, nil)
	ctx := t.Context()
	if err := p.st.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1", Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
		t.Fatal(err)
	}
	ids := []string{"r1", "r2", "r3"}
	for i, id := range ids {
		if _, err := p.st.AddRecords(ctx, "trg_1", []triggers.Record{{ID: id, Fields: map[string]string{"bank": id}, Status: triggers.Queued}}); err != nil {
			t.Fatal(err)
		}
		if err := p.st.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: id, Status: triggers.Running, SessionID: "s_1", Row: i + 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.st.AddSession(ctx, store.Session{ID: "s_1", ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1, TriggerID: "trg_1"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []protocol.Event{{ID: 1, Kind: protocol.KindSessionStarted}, {ID: 2, Kind: protocol.KindStepStarted, Row: 1, Step: "open"},
		{ID: 3, Kind: protocol.KindRowDone, Row: 1, Outcome: protocol.OutcomeDone}, {ID: 4, Kind: protocol.KindStepStarted, Row: 2, Step: "open"},
		{ID: 5, Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeFailed, Text: "Comm Head stopped while the session ran"}} {
		raw, _ := json.Marshal(e)
		if err := p.st.AddEvent(ctx, "s_1", store.Event{ID: e.ID, Kind: e.Kind, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.st.EndSession(ctx, "s_1", protocol.OutcomeFailed, "Comm Head stopped while the session ran"); err != nil {
		t.Fatal(err)
	}
	tick(t, newDispatcher(p, time.Now))
	for id, want := range map[string]string{"r1": triggers.Done, "r2": triggers.NeedsPerson, "r3": triggers.Failed} {
		if r, err := p.st.TriggerRecord(ctx, "trg_1", id); err != nil || r.Status != want {
			t.Errorf("record %s: %s (%s), %v; want %s", id, r.Status, r.Message, err, want)
		}
	}
}

// TestTheSameSignedCallNeverQueuesARecordAgain checks that a call kept,
// sent again as it was signed, as one overheard would be, answers its
// records as duplicates and queues none again, though one ended not done
// meanwhile; while the caller's own call sending it again, signed afresh,
// queues it.
func TestTheSameSignedCallNeverQueuesARecordAgain(t *testing.T) {
	c := startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	ctx, now := t.Context(), time.Now()
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now); status != http.StatusAccepted || !strings.Contains(got, `"status":"queued"`) {
		t.Fatalf("a call: %d %s", status, got)
	}
	r, err := p.st.TriggerRecord(ctx, tr.ID, "req-1")
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.Message, r.Fields = triggers.Failed, "no such bank", nil
	if err := p.st.PutRecord(ctx, r); err != nil {
		t.Fatal(err)
	}
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now); status != http.StatusAccepted || !strings.Contains(got, `"status":"duplicate"`) {
		t.Errorf("the same signed call again: %d %s", status, got)
	}
	if r, err := p.st.TriggerRecord(ctx, tr.ID, "req-1"); err != nil || r.Status != triggers.Failed {
		t.Errorf("the same signed call queued its record again: %+v, %v", r, err)
	}
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now.Add(time.Second)); status != http.StatusAccepted || !strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the record sent again, signed afresh: %d %s", status, got)
	}
}

// revokingStore is the store in memory that runs during, once, as a
// call's audit entry is kept: after the hook read the trigger, before it
// keeps the call's records.
type revokingStore struct {
	*store.Memory
	during func()
}

// AddAudit runs during, once, as a call's entry is kept, then keeps e.
func (s *revokingStore) AddAudit(ctx context.Context, e store.AuditEntry) error {
	if e.Action == "trigger.call" && s.during != nil {
		f := s.during
		s.during = nil
		f()
	}
	return s.Memory.AddAudit(ctx, e)
}

// TestARecordOfACallThatRacedARevokeIsNotLeftQueued checks that a call
// whose trigger is revoked after the call read it, before its records are
// kept, leaves no record queued for good: none is kept, or each fails.
func TestARecordOfACallThatRacedARevokeIsNotLeftQueued(t *testing.T) {
	c := startCommHead(t, false, false)
	rs := &revokingStore{Memory: store.NewMemory()}
	p := newParts(t.Context(), rs, nil, log.New(io.Discard, "", 0))
	p.f.retry = 20 * time.Millisecond
	t.Cleanup(p.f.wait)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	rs.during = func() {
		if status, got := do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/revoke", ""); status != http.StatusOK {
			t.Fatalf("revoke: %d %s", status, got)
		}
	}
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	for range 3 {
		tick(t, d)
		now = now.Add(2 * time.Minute)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); strings.Contains(got, `"status":"queued"`) {
		t.Errorf("a record taken while its trigger was revoked stays queued for good")
	}
}

// rotatingStore is the store in memory that runs during, once, as a
// workflow's version is read: inside a change of a trigger's computers,
// after it read the trigger.
type rotatingStore struct {
	*store.Memory
	during func()
}

// WorkflowVersion runs during, once, then reads the version.
func (s *rotatingStore) WorkflowVersion(ctx context.Context, id string, n int) (store.WorkflowVersion, error) {
	if s.during != nil {
		f := s.during
		s.during = nil
		f()
	}
	return s.Memory.WorkflowVersion(ctx, id, n)
}

// TestAComputersChangeDuringARotateKeepsTheNewSecrets checks that a change
// of a trigger's computers made from the trigger read before a rotate
// keeps the rotated secrets: the old one is refused, the new one taken.
func TestAComputersChangeDuringARotateKeepsTheNewSecrets(t *testing.T) {
	c := startCommHead(t, false, false)
	rs := &rotatingStore{Memory: store.NewMemory()}
	p := newParts(t.Context(), rs, nil, log.New(io.Discard, "", 0))
	t.Cleanup(p.f.wait)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	var rotated triggerAnswer
	rs.during = func() {
		_, got := do(t, srv, http.MethodPost, "/api/triggers/"+tr.ID+"/rotate", "")
		rotated = decode[triggerAnswer](t, got)
	}
	if status, got := do(t, srv, http.MethodPut, "/api/triggers/"+tr.ID+"/computers", body(t, map[string]any{"computer": pc.ID})); status != http.StatusOK {
		t.Fatalf("change: %d %s", status, got)
	}
	now := time.Now()
	newStatus, _ := call(t, srv, http.MethodPost, tr.CallPath, rotated.Secret, oneRecord, now)
	oldStatus, _ := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, `{"id":"req-9","fields":{"bank":"XB National","account_number":"4410009"}}`, now)
	if newStatus != http.StatusAccepted || oldStatus != http.StatusUnauthorized {
		t.Errorf("signed with the rotated secret: %d; with the one it replaced: %d; want 202 and 401", newStatus, oldStatus)
	}
}

// TestAGatewaysAnswerToATriggersSessionIsReadByItsStatus checks the
// answers of a gateway between the Console and a Comm Head to a trigger's
// session: 503, the computer not reached, leaves the records queued for
// later; 502 and 504, an answer lost on the way, may hide a session Comm
// Head took, so the session is followed and its records stay with it,
// never started again.
func TestAGatewaysAnswerToATriggersSessionIsReadByItsStatus(t *testing.T) {
	for status, want := range map[int]string{http.StatusServiceUnavailable: triggers.Queued, http.StatusBadGateway: triggers.Running,
		http.StatusGatewayTimeout: triggers.Running} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var asked atomic.Int32
			gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
					asked.Add(1)
				}
				http.Error(w, "the gateway's own page", status)
			}))
			t.Cleanup(gateway.Close)
			p := testParts(t, nil)
			srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
			t.Cleanup(srv.Close)
			pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": gateway.URL, "access_token": token}))
			_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
			tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
			now := time.Now()
			call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
			d := newDispatcher(p, func() time.Time { return now })
			tick(t, d)
			now = now.Add(2 * time.Minute)
			tick(t, d)
			r, err := p.st.TriggerRecord(t.Context(), tr.ID, "req-1")
			if err != nil || r.Status != want {
				t.Errorf("the record after a %d: %s, %v; want %s", status, r.Status, err, want)
			}
			if status != http.StatusServiceUnavailable && asked.Load() != 1 {
				t.Errorf("after a %d the session was sent %d times; want once", status, asked.Load())
			}
		})
	}
}

// failingStore is the store in memory whose first keeping of a call's
// records fails, as a database that hiccups would.
type failingStore struct {
	*store.Memory
	failed bool
}

// AddRecords fails the first time, then keeps as the store does.
func (s *failingStore) AddRecords(ctx context.Context, trigger string, rs []triggers.Record) ([]bool, error) {
	if !s.failed {
		s.failed = true
		return nil, errors.New("the database hiccupped")
	}
	return s.Memory.AddRecords(ctx, trigger, rs)
}

// TestACallThatFailedIsTakenWhenSentAgainAsSigned checks that a call the
// Console failed to keep (500) is taken when its caller sends it again as
// it was signed, as its outbox would: a signature is remembered only once
// its records are kept.
func TestACallThatFailedIsTakenWhenSentAgainAsSigned(t *testing.T) {
	c := startCommHead(t, false, false)
	p := newParts(t.Context(), &failingStore{Memory: store.NewMemory()}, nil, log.New(io.Discard, "", 0))
	t.Cleanup(p.f.wait)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	now := time.Now()
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now); status != http.StatusInternalServerError {
		t.Fatalf("the call the store failed: %d %s", status, got)
	}
	if status, got := call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now); status != http.StatusAccepted || !strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the same call sent again as signed: %d %s; want its record queued", status, got)
	}
}
