// Tests for the Console's recordings: one started on a computer, what it
// captures turned into steps, the panel's controls, and the draft on stop.

package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// recordingCommHead is a Comm Head that takes one recording and streams
// two actions at once, then on stop the field the person was still in and
// the recording's end.
type recordingCommHead struct {
	srv     *httptest.Server
	mu      sync.Mutex
	stopped chan struct{}
	// gone, once closed, is a Comm Head that restarted: it ends the
	// stream, and has no record of the recording after.
	gone chan struct{}
	// events are what it streams: the first two at once, the rest after
	// the stop.
	events []protocol.Event
	// It also takes a session, as a trial of the recording's draft: took
	// is the last it was sent, played are the events it then streams, and
	// busy has it answer 409.
	took   *protocol.Session
	played []protocol.Event
	busy   bool
	// browsers are the browsers its health check names as having the
	// extension connected.
	browsers []string
}

// startRecordingCommHead starts one streaming recordedEvents, closed when
// the test ends.
func startRecordingCommHead(t *testing.T) *recordingCommHead {
	t.Helper()
	return startRecordingCommHeadWith(t, recordedEvents())
}

// startRecordingCommHeadWith starts one streaming events.
func startRecordingCommHeadWith(t *testing.T, events []protocol.Event) *recordingCommHead {
	t.Helper()
	c := &recordingCommHead{stopped: make(chan struct{}), gone: make(chan struct{}), events: events}
	c.srv = httptest.NewTLSServer(access.Require("", http.HandlerFunc(c.serve))) // as Comm Head checks a call
	t.Cleanup(c.srv.Close)
	return c
}

// recordedEvents are the pretend recording's events: two actions, then
// after the stop a third and the end.
func recordedEvents() []protocol.Event {
	page := protocol.Target{Window: "Manage Bank Accounts", App: "msedge"}
	at := func(role, name string) protocol.Target { t := page; t.Role, t.Name = role, name; return t }
	return []protocol.Event{
		{ID: 1, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedSet, Target: at("textbox", "Account Name"), Matches: 1, Value: "Payroll USD"}},
		{ID: 2, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedClick, Target: at("button", "Search"), Matches: 1, Button: "left", Count: 1}},
		{ID: 3, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedClick, Target: at("button", "Create"), Matches: 2, Button: "left", Count: 1}},
		{ID: 4, Kind: protocol.KindRecordingEnded},
	}
}

// serve answers the Console's calls about the recording.
func (c *recordingCommHead) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
		h := ready
		c.mu.Lock()
		h.Browsers = c.browsers
		c.mu.Unlock()
		json.NewEncoder(w).Encode(h)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/recordings":
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
		ses, err := protocol.DecodeSession(r.Body)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case err != nil:
			http.Error(w, `{"error": "`+err.Error()+`"}`, http.StatusBadRequest)
		case c.busy:
			http.Error(w, `{"error": "busy"}`, http.StatusConflict)
		default:
			c.took = &ses
			w.WriteHeader(http.StatusCreated)
		}
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/events"):
		after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.played {
			if e.ID > after {
				protocol.WriteEvent(w, e)
			}
		}
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/sessions/"):
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events") && closed(c.gone):
		http.Error(w, `{"error": "no recording"}`, http.StatusNotFound)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
		after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
		all := c.events
		for _, e := range all[:2] {
			if e.ID > after {
				protocol.WriteEvent(w, e)
				after = e.ID
			}
		}
		w.(http.Flusher).Flush()
		select {
		case <-c.stopped:
		case <-c.gone:
			return
		case <-r.Context().Done():
			return
		}
		for _, e := range all[2:] {
			if e.ID > after {
				protocol.WriteEvent(w, e)
			}
		}
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
		c.mu.Lock()
		select {
		case <-c.stopped:
		default:
			close(c.stopped)
		}
		c.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

// closed reports whether ch is closed.
func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// TestARecordingItsComputerLostEndsWithWhatItHas checks that a recording
// whose Comm Head no longer has it, as it restarted, ends: its steps so
// far become its draft, and it says why it ended.
func TestARecordingItsComputerLostEndsWithWhatItHas(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	close(c.gone)
	r := recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Stopped })
	if r.Draft == nil || len(r.Steps) != 2 || !strings.Contains(r.Ended, "no longer has the recording") {
		t.Errorf("the recording ended %+v", r)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", ""); status != http.StatusOK {
		t.Errorf("a stop after it ended answered %d: %s", status, got)
	}
}

// TestARecordingItsComputerNoLongerAnswersEnds checks that a recording
// whose Comm Head goes unreached ends with what it has, saying why, and no
// longer holds its computer, so that computer's triggers play again; that
// its Comm Head is asked at the computer's address as it is now, not as
// when the recording started; that a stop its Comm Head cannot be reached
// for ends it all the same; and that a stopped recording is let go of
// from memory after a while, and made again from the store when read.
func TestARecordingItsComputerNoLongerAnswersEnds(t *testing.T) {
	p := testParts(t, nil)
	p.recs.unreached, p.recs.keptFor = 100*time.Millisecond, time.Hour
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	c := startRecordingCommHead(t)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	do(t, srv, http.MethodPut, "/api/computers/"+pc.ID, body(t, map[string]string{"name": "Bank AVD", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}))
	close(c.gone) // the stream to the old address ends
	r := recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Stopped })
	if r.Draft == nil || len(r.Steps) != 2 || !strings.Contains(r.Ended, "could not be reached") {
		t.Errorf("the recording ended %+v", r)
	}
	if p.recs.recordingOn(pc.ID) {
		t.Error("the computer is still taken by the recording")
	}

	c2 := startRecordingCommHead(t)
	pc2 := add(t, srv, body(t, map[string]string{"name": "Second AVD", "address": c2.srv.URL}))
	_, got = do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc2.ID, "name": "Bank accounts"}))
	id2 := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id2, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	do(t, srv, http.MethodPut, "/api/computers/"+pc2.ID, body(t, map[string]string{"name": "Second AVD", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}))
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id2+"/stop", "")
	if r := decode[liveRecordingAnswer](t, got); status != http.StatusOK || !r.Stopped || r.Draft == nil || !strings.Contains(r.Ended, "could not be reached") {
		t.Errorf("a stop its Comm Head cannot be reached for: %d %s", status, got)
	}

	p.recs.keptFor = 0
	p.recs.release(time.Now())
	p.recs.mu.Lock()
	_, held := p.recs.byID[id]
	p.recs.mu.Unlock()
	if held {
		t.Error("a stopped recording past its time is still held in memory")
	}
	if status, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, ""); status != http.StatusOK || !decode[liveRecordingAnswer](t, got).Stopped {
		t.Errorf("a recording let go of is not made again from the store: %d %s", status, got)
	}
}

// liveRecording is a recording as the Console answers it.
type liveRecordingAnswer struct {
	ID       string            `json:"id"`
	Columns  []string          `json:"columns"`
	Sample   map[string]string `json:"sample"`
	Sealed   []string          `json:"sealed"`
	Stopped  bool              `json:"stopped"`
	Browsers []string          `json:"browsers"`
	Ended    string            `json:"ended"`
	Problem  string            `json:"problem"`
	Steps    []struct {
		Action  string `json:"action"`
		Matches int    `json:"matches"`
		Guide   string `json:"guide"`
	} `json:"steps"`
	Draft *struct {
		Text     string `json:"text"`
		Problems []struct {
			Step string `json:"step"`
			Text string `json:"text"`
		} `json:"problems"`
		Suggestions []struct {
			Kind string `json:"kind"`
		} `json:"suggestions"`
	} `json:"draft"`
}

// recordingUntil reads recording id until done says it is as wanted.
func recordingUntil(t *testing.T, srv *httptest.Server, id string, done func(liveRecordingAnswer) bool) liveRecordingAnswer {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
		r := decode[liveRecordingAnswer](t, got)
		if done(r) {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("the recording never got there:\n%s", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestARecordingBecomesADraftWorkflow checks that a recording started on a
// computer turns each action its Comm Head streams into a step, takes the
// panel's controls, and on stop gives a draft: a workflow the format
// reads, with the step that matched several elements as a problem.
func TestARecordingBecomesADraftWorkflow(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	status, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{
		"computer": pc.ID, "name": "Bank accounts",
		"columns": []string{"account_name", "account_number"}, "sealed": []string{"account_number"},
		"sample": map[string]string{"account_name": "Payroll USD", "account_number": "4410003"},
	}))
	if status != http.StatusCreated {
		t.Fatalf("start answered %d: %s", status, got)
	}
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "note", "value": "Here the person checks the name."})); status != http.StatusOK {
		t.Fatalf("a note answered %d: %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", ""); status != http.StatusOK {
		t.Fatalf("stop answered %d: %s", status, got)
	}
	r := recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	if len(r.Steps) != 3 || r.Steps[2].Guide != "Here the person checks the name." || r.Steps[2].Matches != 2 {
		t.Errorf("steps %+v", r.Steps)
	}
	if _, err := workflows.Parse([]byte(r.Draft.Text)); err != nil {
		t.Errorf("the draft does not parse: %v\n%s", err, r.Draft.Text)
	}
	if len(r.Draft.Problems) != 1 || len(r.Draft.Suggestions) != 1 {
		t.Errorf("problems %+v, suggestions %+v", r.Draft.Problems, r.Draft.Suggestions)
	}
	status, got = do(t, srv, http.MethodPost, "/api/recordings/"+id+"/accept", body(t, map[string]string{"kind": "find_first"}))
	if status != http.StatusOK {
		t.Fatalf("accepting find it first answered %d: %s", status, got)
	}
	r = decode[liveRecordingAnswer](t, got)
	if len(r.Draft.Suggestions) != 0 || !strings.Contains(r.Draft.Text, "gone: true") {
		t.Errorf("after accepting, suggestions %+v and the file:\n%s", r.Draft.Suggestions, r.Draft.Text)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": r.Draft.Text})); status != http.StatusCreated {
		t.Errorf("saving the draft answered %d: %s", status, got)
	}
}

// TestARecordingNamesItsRowsFilesColumns checks that a recording started
// with a rows file's header as a person writes it takes each cell as a
// column's name the format reads, and shows the names, the sealed ones
// and the sample, a sealed column left out, while it records; and that a header two of
// whose cells give one name is refused, naming them, before anything is
// recorded.
func TestARecordingNamesItsRowsFilesColumns(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	status, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{
		"computer": pc.ID, "name": "Contacts", "columns": []string{"Name", "Email", "Mobile"}, "sealed": []string{"Mobile"},
		"sample": map[string]string{"Name": "Ravi", "Email": "ravi@example.com", "Mobile": "9876543210"},
	}))
	if status != http.StatusCreated {
		t.Fatalf("start answered %d: %s", status, got)
	}
	r := decode[liveRecordingAnswer](t, got)
	_, hasMobile := r.Sample["mobile"]
	if !slices.Equal(r.Columns, []string{"name", "email", "mobile"}) || !slices.Equal(r.Sealed, []string{"mobile"}) ||
		r.Sample["name"] != "Ravi" || hasMobile || strings.Contains(got, "9876543210") {
		t.Errorf("the recording answered %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/recordings/"+r.ID, ""); strings.Contains(got, "9876543210") || !strings.Contains(got, `"columns":["name","email","mobile"]`) {
		t.Errorf("the recording reads %s", got)
	}
	status, got = do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{
		"computer": pc.ID, "name": "Contacts", "columns": []string{"Name", "name"}}))
	if status != http.StatusBadRequest || !strings.Contains(got, `\"Name\" and \"name\"`) {
		t.Errorf("a header with two cells alike answered %d: %s", status, got)
	}
}

// TestARecordingSaysTheBrowsersItsStartFound checks that a recording asks
// its computer afresh, as it starts, which browsers have the extension
// connected, and keeps the answer: the computer's last health check may be
// older than the extension being turned on, and one taken while the driver
// records may not name the browsers at all.
func TestARecordingSaysTheBrowsersItsStartFound(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	c.mu.Lock()
	c.browsers = []string{"edge"}
	c.mu.Unlock()
	status, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	if status != http.StatusCreated {
		t.Fatalf("start answered %d: %s", status, got)
	}
	id := decode[liveRecordingAnswer](t, got).ID
	c.mu.Lock()
	c.browsers = nil
	c.mu.Unlock()
	_, got = do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
	if r := decode[liveRecordingAnswer](t, got); !slices.Equal(r.Browsers, []string{"edge"}) {
		t.Errorf("the recording names the browsers %q", r.Browsers)
	}
}

// TestEachRowNeedsAColumn checks that a recording started with no rows
// file, as one made from a chat, refuses each row's steps while no step
// uses a column, by a mark while it records or a wrap once stopped, in
// words that say what to do, rather than with the draft's own error about
// its inputs; and that once a value is bound to a column (Value), the
// wrap is taken and the draft takes rows of that column.
func TestEachRowNeedsAColumn(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	const want = "bind a value to a column first (Value)"
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "each_start"}))
	if status != http.StatusBadRequest || !strings.Contains(got, want) {
		t.Errorf("each_start with no column answered %d: %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Stopped })
	wrap := body(t, map[string]any{"kind": "wrap_each", "step": 0, "last": 1})
	status, got = do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", wrap)
	if status != http.StatusBadRequest || !strings.Contains(got, want) {
		t.Errorf("wrap_each with no column answered %d: %s", status, got)
	}
	status, got = do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "value", "step": 0, "value": "${{ row.account_name }}"}))
	if status != http.StatusOK {
		t.Fatalf("value answered %d: %s", status, got)
	}
	status, got = do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", wrap)
	if status != http.StatusOK || !strings.Contains(got, "for_each") || !strings.Contains(got, "account_name") {
		t.Errorf("wrap_each once a value is bound to a column answered %d: %s", status, got)
	}
}

// TestARecordingsControlIsChecked checks that a control the recording does
// not have, or one on a step it does not have, is refused.
func TestARecordingsControlIsChecked(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	for _, control := range []map[string]any{{"kind": "fly"}, {"kind": "delete", "step": 9}} {
		if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, control)); status != http.StatusBadRequest {
			t.Errorf("%v answered %d: %s", control, status, got)
		}
	}
	if status, _ := do(t, srv, http.MethodGet, "/api/recordings/rec_none", ""); status != http.StatusNotFound {
		t.Errorf("a recording that does not exist answered %d", status)
	}
}

// TestPauseResumeAndStartAgainAreInTheAuditLog checks that the recording
// panel's Pause, Resume and Start again are kept in the audit log by the
// recording's name, as its start and stop are; that a control that edits a
// step is not; and that one refused, as Start again once stopped, keeps
// none.
func TestPauseResumeAndStartAgainAreInTheAuditLog(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	for _, kind := range []string{"pause", "resume", "reset", "note"} {
		if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": kind, "value": "Use the bank app"})); status != http.StatusOK {
			t.Fatalf("%s: %d %s", kind, status, got)
		}
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "reset"})); status != http.StatusBadRequest {
		t.Errorf("start again once stopped: %d %s", status, got)
	}
	_, got = do(t, srv, http.MethodGet, "/api/audit", "")
	var actions []string
	for _, e := range decode[[]struct{ Action, Subject, Detail string }](t, got) {
		if e.Subject == id {
			if e.Detail != "Bank accounts" {
				t.Errorf("%s names no recording: %q", e.Action, e.Detail)
			}
			actions = append(actions, e.Action)
		}
	}
	if want := []string{"recording.stop", "recording.reset", "recording.resume", "recording.pause", "recording.start"}; !slices.Equal(actions, want) {
		t.Errorf("the audit log of the recording: %v, want %v", actions, want)
	}
}

// TestAStoppedRecordingCanStillBeShaped checks that, once stopped, a
// recording's steps can still be wrapped, deleted or given a value, each
// making the draft again, while a control that starts a block is refused,
// and so is a change the draft cannot be made from, which is not kept.
func TestAStoppedRecordingCanStillBeShaped(t *testing.T) {
	c := startRecordingCommHead(t)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", ""); status != http.StatusOK {
		t.Fatalf("stop answered %d: %s", status, got)
	}
	wrap := map[string]any{"kind": "wrap_if", "step": 0, "last": 1, "if": map[string]any{"Shows": map[string]any{"Window": "Manage Bank Accounts", "Name": "No results found"}}}
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, wrap))
	if status != http.StatusOK {
		t.Fatalf("a wrap answered %d: %s", status, got)
	}
	if r := decode[liveRecordingAnswer](t, got); r.Draft == nil || !strings.Contains(r.Draft.Text, "No results found") {
		t.Errorf("the draft was not made again:\n%s", got)
	}
	var read struct {
		Workflow *struct {
			Steps []struct {
				If *struct{ Then []struct{ ID string } }
			}
		} `json:"workflow"`
	}
	if err := json.Unmarshal([]byte(got), &read); err != nil || read.Workflow == nil || len(read.Workflow.Steps) != 2 ||
		read.Workflow.Steps[0].If == nil || len(read.Workflow.Steps[0].If.Then) != 2 {
		t.Errorf("the draft was not answered read, an if holding the first two steps: %v\n%s", err, got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "each_start"})); status != http.StatusBadRequest {
		t.Errorf("a block started after stop answered %d: %s", status, got)
	}
	var marked struct {
		Marks []struct {
			Kind string `json:"kind"`
			At   int    `json:"at"`
			Text string `json:"text"`
		} `json:"marks"`
	}
	if err := json.Unmarshal([]byte(got), &marked); err != nil || len(marked.Marks) != 2 || marked.Marks[0].Kind != "if_start" ||
		marked.Marks[0].At != 0 || marked.Marks[1].At != 2 || marked.Marks[0].Text == "" {
		t.Errorf("the wrap's marks were not answered where they are: %v\n%s", err, got)
	}
	alone := map[string]any{"kind": "wrap_if", "step": 2, "last": 2, "if": map[string]any{"Shows": map[string]any{"Window": "Manage Bank Accounts", "Name": "Create"}}}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, alone)); status != http.StatusOK {
		t.Fatalf("a wrap of the last step answered %d: %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "delete", "step": 2})); status != http.StatusBadRequest {
		t.Errorf("deleting the only step of an if answered %d: %s", status, got)
	}
	if r := recordingUntil(t, srv, id, func(liveRecordingAnswer) bool { return true }); len(r.Steps) != 3 || r.Draft == nil {
		t.Errorf("a refused change was kept: %d steps, draft %v", len(r.Steps), r.Draft != nil)
	}
}

// TestABrokenRecordingIsMendedByDeletingAnyStep checks that a stopped
// recording whose draft cannot be made still takes a delete of a step
// other than the broken one, keeping the draft's problem, and makes its
// draft once the broken step is deleted too: a person may clear the
// steps around a broken one in any order.
func TestABrokenRecordingIsMendedByDeletingAnyStep(t *testing.T) {
	page := protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "textbox", Name: "Account Name"}
	search := page
	search.Role, search.Name = "button", "Search"
	c := startRecordingCommHeadWith(t, []protocol.Event{
		{ID: 1, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedSet, Target: page, Matches: 1, Value: "Payroll USD"}},
		{ID: 2, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedPress, Target: protocol.Target{}, Value: "enter"}},
		{ID: 3, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedClick, Target: search, Matches: 1, Button: "left", Count: 1}},
		{ID: 4, Kind: protocol.KindRecordingEnded},
	})
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	r := recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Stopped && len(r.Steps) == 3 })
	if r.Draft != nil || r.Problem == "" {
		t.Fatalf("a recording with a key pressed in nothing made a draft: %+v", r)
	}
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "delete", "step": 2}))
	if r := decode[liveRecordingAnswer](t, got); status != http.StatusOK || len(r.Steps) != 2 || r.Draft != nil || r.Problem == "" {
		t.Errorf("deleting a step beside the broken one answered %d: %s", status, got)
	}
	status, got = do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "delete", "step": 1}))
	if r := decode[liveRecordingAnswer](t, got); status != http.StatusOK || len(r.Steps) != 1 || r.Draft == nil || r.Problem != "" {
		t.Errorf("deleting the broken step answered %d: %s", status, got)
	}
}

// TestARecordingIsForTheComputersOwnSystem checks that a recording on a
// computer whose Comm Head does not answer a health check is refused, as
// its system is not known, rather than labelled with a guess.
func TestARecordingIsForTheComputersOwnSystem(t *testing.T) {
	srv := startConsole(t, "")
	down := httptest.NewTLSServer(http.NotFoundHandler())
	down.Close()
	pc := add(t, srv, body(t, map[string]string{"name": "Away AVD", "address": down.URL, "cert_sha256": pinOf(down)}))
	status, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	if status != http.StatusBadRequest || !strings.Contains(got, "system is not known") {
		t.Errorf("a recording on a computer that does not answer: %d %s", status, got)
	}
}

// TestARecordingWhoseStreamsBreakIsNotLost checks that a recording whose
// Comm Head answers every stream, though each breaks early, is never
// ended as unreached: only a Comm Head that does not answer counts.
func TestARecordingWhoseStreamsBreakIsNotLost(t *testing.T) {
	head := httptest.NewTLSServer(access.Require("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/health":
			json.NewEncoder(w).Encode(ready)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/recordings":
			w.WriteHeader(http.StatusCreated)
		case strings.HasSuffix(r.URL.Path, "/events"):
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler) // the stream breaks, as a proxy that cuts it
		default:
			http.NotFound(w, r)
		}
	})))
	t.Cleanup(head.Close)
	p := testParts(t, nil)
	p.recs.unreached, p.recs.retry = 100*time.Millisecond, 10*time.Millisecond
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": head.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	time.Sleep(400 * time.Millisecond) // four times as long as unreached, many streams
	if _, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, ""); decode[liveRecordingAnswer](t, got).Stopped {
		t.Errorf("a recording whose Comm Head answers was ended: %s", got)
	}
}

// TestARecordingEndedByItsComputerSaysWhy checks that a recording its
// Comm Head ended with no stop asked, as when nobody followed it, says why
// in Comm Head's own words; and that a stopped recording is let go of on
// the dispatcher's tick, with no one reading it.
func TestARecordingEndedByItsComputerSaysWhy(t *testing.T) {
	events := recordedEvents()
	ended := protocol.Event{ID: 2, Kind: protocol.KindRecordingEnded, Text: "nobody followed the recording for 2 minutes"}
	c := startRecordingCommHeadWith(t, []protocol.Event{events[0], ended})
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	if r := recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Stopped }); !strings.Contains(r.Ended, "nobody followed") {
		t.Errorf("the recording ended saying %q", r.Ended)
	}
	p.recs.keptFor = 0
	tick(t, newDispatcher(p, time.Now))
	p.recs.mu.Lock()
	held := len(p.recs.byID)
	p.recs.mu.Unlock()
	if held != 0 {
		t.Errorf("%d stopped recordings still held after the tick", held)
	}
}

// TestTheDraftsOwnLoopIsRemovedInReview checks that a stopped recording's
// each-row loop the draft set by itself is listed among its marks, that
// Remove takes it away, the steps played once (BUG-013), and that the
// each_rows control turns it on again.
func TestTheDraftsOwnLoopIsRemovedInReview(t *testing.T) {
	c := startRecordingCommHeadWith(t, evidencedEvents())
	srv := startConsole(t, "")
	id := recordedBankOn(t, srv, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	r := recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	if !strings.Contains(r.Draft.Text, "for_each") {
		t.Fatalf("the draft has no loop to remove:\n%s", r.Draft.Text)
	}
	_, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
	if !strings.Contains(got, `"kind":"each_start"`) {
		t.Errorf("the draft's own loop is not among the marks: %s", got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "remove_mark", "step": 0})); status != http.StatusOK ||
		strings.Contains(got, "for_each") || !strings.Contains(got, "each_rows_off") {
		t.Errorf("removing the draft's loop: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "each_rows", "value": "on"})); status != http.StatusOK ||
		!strings.Contains(got, "for_each") {
		t.Errorf("turning each row on again: %d %s", status, got)
	}
}
