// Tests for /v1/sessions: taking a session, its event stream and resuming
// it, stopping, a person's answer, and forgetting an ended session.

package commhead

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// computerWith opens the sessions of a new folder, played by play, and
// closes them when the test ends.
func computerWith(t *testing.T, play sessions.Player) *sessions.Computer {
	t.Helper()
	c, err := sessions.Open(t.TempDir(), play, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// noSessions is a computer whose sessions end at once, for the tests of
// other routes.
func noSessions(t *testing.T) *sessions.Computer {
	return computerWith(t, func(context.Context, *sessions.Session) (string, string) { return protocol.OutcomeDone, "" })
}

// sessionsServer serves Comm Head's routes for c, with a pretend driver.
func sessionsServer(t *testing.T, c *sessions.Computer) *httptest.Server {
	t.Helper()
	d, _ := pretend(t, "answer", quick)
	srv := httptest.NewServer(routes(d, c, holdVault(nil), Config{Build: "v1.2.3"}))
	t.Cleanup(srv.Close)
	return srv
}

// sessionBody is the protocol's example session with id.
func sessionBody(t *testing.T, id string) string {
	t.Helper()
	b, err := os.ReadFile("../protocol/testdata/session.json")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(string(b), `"ses_7f3a9c"`, `"`+id+`"`, 1)
}

// send sends method and path to srv with body, as JSON as the Console sends
// it, and returns the status and the body of the answer.
func send(t *testing.T, srv *httptest.Server, method, path, body string, header http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return res.StatusCode, b.String()
}

// stream reads the event stream of session id from srv, resuming after the
// id given (0 for all), to its end.
func stream(t *testing.T, srv *httptest.Server, id string, after string) []protocol.Event {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/sessions/"+id+"/events", nil)
	if after != "" {
		req.Header.Set("Last-Event-ID", after)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := srv.Client().Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events: %s %s", res.Status, res.Header.Get("Content-Type"))
	}
	var out []protocol.Event
	r := protocol.NewEventReader(res.Body)
	for {
		e, _, err := r.Next()
		if err != nil {
			return out
		}
		out = append(out, e)
	}
}

// eventKinds are the kinds of events, in order.
func eventKinds(events []protocol.Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

// twoSteps is a player that plays one step and ends done.
func twoSteps(_ context.Context, s *sessions.Session) (string, string) {
	s.Emit(protocol.Event{Kind: protocol.KindStepStarted, Step: "open"})
	s.Emit(protocol.Event{Kind: protocol.KindStepDone, Step: "open"})
	return protocol.OutcomeDone, ""
}

// TestASessionTakenStreamsItsEventsAndResumes checks that a session taken
// is answered 201, that its event stream gives every event to its end,
// and that a stream resumed after an event id gives only those after it.
func TestASessionTakenStreamsItsEventsAndResumes(t *testing.T) {
	srv := sessionsServer(t, computerWith(t, twoSteps))
	if status, got := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil); status != http.StatusCreated || !strings.Contains(got, `"s1"`) {
		t.Fatalf("take: %d %s", status, got)
	}
	all := stream(t, srv, "s1", "")
	want := []string{protocol.KindSessionStarted, protocol.KindStepStarted, protocol.KindStepDone, protocol.KindSessionEnded}
	if !slices.Equal(eventKinds(all), want) {
		t.Fatalf("stream %v; want %v", eventKinds(all), want)
	}
	if rest := stream(t, srv, "s1", "2"); len(rest) != 2 || rest[0].ID != 3 {
		t.Errorf("resumed after 2: %+v", rest)
	}
	if status, _ := send(t, srv, http.MethodGet, "/v1/sessions/s1/events?after=x", "", nil); status != http.StatusBadRequest {
		t.Errorf("a resume point that is no number: %d", status)
	}
}

// TestASessionIsTakenOnceAndAlone checks that the same session sent again
// is answered 200 and not started twice, that another is refused 409 while
// one runs, and that a session breaking the protocol's rules is refused
// 400, saying which.
func TestASessionIsTakenOnceAndAlone(t *testing.T) {
	srv := sessionsServer(t, computerWith(t, func(ctx context.Context, _ *sessions.Session) (string, string) {
		<-ctx.Done()
		return protocol.OutcomeDone, ""
	}))
	send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil)
	if status, _ := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil); status != http.StatusOK {
		t.Errorf("the same session again: %d", status)
	}
	if status, got := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s2"), nil); status != http.StatusConflict || !strings.Contains(got, "another session is running") {
		t.Errorf("another while one runs: %d %s", status, got)
	}
	if status, got := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "../x"), nil); status != http.StatusBadRequest || !strings.Contains(got, "session id") {
		t.Errorf("an id that climbs out of a folder: %d %s", status, got)
	}
}

// TestASessionIsStoppedAnsweredAndForgotten checks that a stop ends a
// running session stopped, that a person's answer reaches the approval it
// waits on (and one for no approval is not found), and that only an ended
// session can be forgotten, after which it is gone.
func TestASessionIsStoppedAnsweredAndForgotten(t *testing.T) {
	asked := make(chan protocol.Approval, 1)
	srv := sessionsServer(t, computerWith(t, func(ctx context.Context, s *sessions.Session) (string, string) {
		a, err := s.Ask(ctx, "ap1", "Submit?")
		if err == nil {
			asked <- a
		}
		<-ctx.Done()
		return protocol.OutcomeDone, ""
	}))
	send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil)
	approve := `{"id": "ap1", "decision": "approve"}`
	for i := 0; i < 50; i++ {
		if status, _ := send(t, srv, http.MethodPost, "/v1/sessions/s1/answer", approve, nil); status == http.StatusNoContent {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case a := <-asked:
		if a.Decision != protocol.DecisionApprove {
			t.Errorf("the approval got %+v", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the answer never reached the approval")
	}
	if status, _ := send(t, srv, http.MethodPost, "/v1/sessions/s1/answer", `{"id": "nobody", "decision": "approve"}`, nil); status != http.StatusNotFound {
		t.Errorf("an answer for no approval: %d", status)
	}
	if status, _ := send(t, srv, http.MethodDelete, "/v1/sessions/s1", "", nil); status != http.StatusConflict {
		t.Errorf("forget a running session: %d", status)
	}
	if status, _ := send(t, srv, http.MethodPost, "/v1/sessions/s1/stop", "", nil); status != http.StatusNoContent {
		t.Errorf("stop: %d", status)
	}
	events := stream(t, srv, "s1", "")
	if last := events[len(events)-1]; last.Outcome != protocol.OutcomeStopped {
		t.Errorf("the session ended %+v; want stopped", last)
	}
	if status, _ := send(t, srv, http.MethodDelete, "/v1/sessions/s1", "", nil); status != http.StatusNoContent {
		t.Errorf("forget the ended session: %d", status)
	}
	if status, _ := send(t, srv, http.MethodGet, "/v1/sessions/s1/events", "", nil); status != http.StatusNotFound {
		t.Errorf("the events of a forgotten session: %d", status)
	}
}

// TestARunningSessionIsSteered checks POST /v1/sessions/{id}/steer: a pause
// and a resume a running session takes, a way to steer it does not know,
// a session it does not have, and one that has ended.
func TestARunningSessionIsSteered(t *testing.T) {
	srv := sessionsServer(t, computerWith(t, func(ctx context.Context, s *sessions.Session) (string, string) {
		<-ctx.Done()
		return protocol.OutcomeDone, ""
	}))
	send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil)
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{"/v1/sessions/s1/steer", `{"action": "pause"}`, http.StatusNoContent},
		{"/v1/sessions/s1/steer", `{"action": "resume"}`, http.StatusNoContent},
		{"/v1/sessions/s1/steer", `{"action": "fly"}`, http.StatusBadRequest},
		{"/v1/sessions/s1/steer", `{"action": "pause", "colour": "red"}`, http.StatusBadRequest},
		{"/v1/sessions/nobody/steer", `{"action": "pause"}`, http.StatusNotFound},
	} {
		if status, got := send(t, srv, http.MethodPost, c.path, c.body, nil); status != c.want {
			t.Errorf("%s %s: %d %s, want %d", c.path, c.body, status, got, c.want)
		}
	}
	send(t, srv, http.MethodPost, "/v1/sessions/s1/stop", "", nil)
	if status, got := send(t, srv, http.MethodPost, "/v1/sessions/s1/steer", `{"action": "pause"}`, nil); status != http.StatusConflict {
		t.Errorf("an ended session steered: %d %s", status, got)
	}
}
