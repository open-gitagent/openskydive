// Tests for recording through Comm Head: started on the driver, what it
// captures streamed to the Console, and stopped.

package commhead

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// recordingServer serves Comm Head's routes on the pretend driver, with
// sessions that end at once.
func recordingServer(t *testing.T) *httptest.Server {
	t.Helper()
	return sessionsServer(t, noSessions(t))
}

// recordingEvents reads a recording's event stream until it ends, and returns
// each event's kind and, for an action, its target's name.
func recordingEvents(t *testing.T, srv *httptest.Server, id string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10e9)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/recordings/"+id+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out []string
	r := protocol.NewEventReader(res.Body)
	for {
		e, _, err := r.Next()
		if err != nil {
			return out
		}
		line := e.Kind
		if e.Captured != nil {
			line += " " + e.Captured.Target.Name
		}
		if e.Captured != nil && e.Captured.Excel != nil {
			line += "excel " + e.Captured.Excel.Do
		}
		out = append(out, line)
		if e.Kind == protocol.KindRecordingEnded {
			return out
		}
	}
}

// TestARecordingStreamsWhatItCapturesUntilStopped checks that a recording
// started on the driver streams each action it captures, and on stop the
// field the person was still in, then its end; and that a value that looks
// like a secret, though its field is no password's, is sent as protected,
// with no value, and one typed into a workbook's cell as ⟪hidden⟫.
func TestARecordingStreamsWhatItCapturesUntilStopped(t *testing.T) {
	srv := recordingServer(t)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil); status != http.StatusCreated {
		t.Fatalf("start answered %d", status)
	}
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings/rec-1/stop", "", nil); status != http.StatusOK {
		t.Fatalf("stop answered %d", status)
	}
	want := []string{"captured Save", "captured Title", "captured Body", "captured excel insert_row", "recording_ended"}
	if got := recordingEvents(t, srv, "rec-1"); !slices.Equal(got, want) {
		t.Errorf("the stream gave %q, want %q", got, want)
	}
	// The key typed into Body goes to the Console as a protected value.
	_, stream := send(t, srv, http.MethodGet, "/v1/recordings/rec-1/events", "", nil)
	if strings.Contains(stream, pastedKey) || !strings.Contains(stream, `"protected":true`) || !strings.Contains(stream, `"value":"⟪hidden⟫"`) {
		t.Errorf("the key typed into Body and a cell:\n%s", stream)
	}
}

// TestACapturedActionKeepsItsEvidenceWithNoSecretInIt checks that an
// action streamed to the Console keeps the evidence the driver gave with
// it and the other ways to find its target, with each value that looks
// like a secret in them as ⟪hidden⟫, the outline cut to the most
// characters a captured action holds and the changes to the most lines.
func TestACapturedActionKeepsItsEvidenceWithNoSecretInIt(t *testing.T) {
	srv := recordingServer(t)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil); status != http.StatusCreated {
		t.Fatalf("start answered %d", status)
	}
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings/rec-1/stop", "", nil); status != http.StatusOK {
		t.Fatalf("stop answered %d", status)
	}
	res, err := http.Get(srv.URL + "/v1/recordings/rec-1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var title *protocol.Captured
	for r := protocol.NewEventReader(res.Body); title == nil; {
		e, _, err := r.Next()
		if err != nil {
			t.Fatalf("the stream ended with no Title action: %v", err)
		}
		if e.Captured != nil && e.Captured.Target.Name == "Title" {
			title = e.Captured
		}
	}
	whole, _ := json.Marshal(title)
	if strings.Contains(string(whole), shownKey) || strings.Contains(string(whole), shownCard) {
		t.Errorf("the action shows a secret:\n%.600s", whole)
	}
	want := protocol.Target{Window: "Notes", Role: "textbox", Name: "Title", Label: "Title, not ⟪hidden⟫",
		Placeholder: "such as ⟪hidden⟫", Text: "Report ⟪hidden⟫", Near: []string{"Save", "Card ⟪hidden⟫", "Body"}}
	if !reflect.DeepEqual(title.Target, want) {
		t.Errorf("the target is %+v, want %+v", title.Target, want)
	}
	ev := title.Evidence
	if ev == nil {
		t.Fatal("the action has no evidence")
	}
	if n := utf8.RuneCountInString(ev.Around); n != protocol.MaxAround || !strings.HasPrefix(ev.Around, `form "Notes"`+"\n"+`  textbox "Title"`+"\n"+`  text "Key ⟪hidden⟫"`) {
		t.Errorf("the outline is %d characters, starting %.80q; want %d, starting with the form", n, ev.Around, protocol.MaxAround)
	}
	if len(ev.Changes) != protocol.MaxChanges || !slices.Equal(ev.Changes[:3],
		[]string{`~ textbox "Title": "" → "Report"`, `+ text "Token ⟪hidden⟫"`, `+ text "Card ⟪hidden⟫"`}) {
		t.Errorf("%d changes, starting %q", len(ev.Changes), ev.Changes[:min(3, len(ev.Changes))])
	}
}

// TestARecordingNobodyFollowsEnds checks that a recording whose stream no
// one has followed for a while, as the Console that started it is gone,
// ends by itself: its stream ends with recording_ended, and the computer
// takes a session again.
func TestARecordingNobodyFollowsEnds(t *testing.T) {
	was := unfollowedFor
	unfollowedFor = 300 * time.Millisecond
	t.Cleanup(func() { unfollowedFor = was })
	srv := recordingServer(t)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil); status != http.StatusCreated {
		t.Fatalf("start answered %d", status)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, got := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil)
		if status == http.StatusCreated {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the computer still refuses a session: %d %s", status, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := recordingEvents(t, srv, "rec-1"); len(got) == 0 || got[len(got)-1] != protocol.KindRecordingEnded {
		t.Errorf("the stream gave %q", got)
	}
}

// TestARecordingGoesOnAfterTheDriverRestarts checks that when the driver
// restarts mid-recording, Comm Head starts the recording again on it and
// goes on keeping what it captures after what it kept before.
func TestARecordingGoesOnAfterTheDriverRestarts(t *testing.T) {
	d, record := pretend(t, "answer", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	t.Cleanup(srv.Close)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil); status != http.StatusCreated {
		t.Fatalf("start answered %d", status)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The second read starts once the first one's actions are kept.
	waitFor(ctx, t, record, func(r string) bool { return strings.Count(r, "read_recording") >= 2 })
	d.Call(ctx, "die", map[string]any{}) // its answer never comes: the driver exits
	waitFor(ctx, t, record, func(r string) bool {
		_, after, _ := strings.Cut(r, "die")
		return strings.Contains(after, "start_recording") && strings.Contains(after, "read_recording")
	})
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings/rec-1/stop", "", nil); status != http.StatusOK {
		t.Fatalf("stop answered %d", status)
	}
	got := recordingEvents(t, srv, "rec-1")
	want := []string{"captured Save", "captured Title", "captured Save", "captured Title", "captured Body", "captured excel insert_row", "recording_ended"}
	if !slices.Equal(got, want) {
		t.Errorf("the stream gave %q, want %q", got, want)
	}
}

// TestARecordingTheDriverRefusesIsRefused checks that a recording the
// driver will not start is refused with the driver's reason, and leaves
// the computer free for a session.
func TestARecordingTheDriverRefusesIsRefused(t *testing.T) {
	d, _ := pretend(t, "refuses-recording", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	t.Cleanup(srv.Close)
	status, got := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil)
	if status != http.StatusBadGateway || !strings.Contains(got, "the system refuses to tell the person's presses and keys") {
		t.Errorf("start answered %d %s, want 502 with the driver's reason", status, got)
	}
	if status, got := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil); status != http.StatusCreated {
		t.Errorf("a session after the refusal answered %d %s", status, got)
	}
}

// TestARecordingWhoseCaptureStopsEnds checks that when the driver says
// its capture stopped, the recording ends after the actions it kept,
// saying why, without being started again, and the computer takes a
// session again.
func TestARecordingWhoseCaptureStopsEnds(t *testing.T) {
	d, record := pretend(t, "capture-stops", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	t.Cleanup(srv.Close)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil); status != http.StatusCreated {
		t.Fatalf("start answered %d", status)
	}
	// Stopped, the driver still gives the field the person was in.
	got := recordingEvents(t, srv, "rec-1")
	if want := []string{"captured Save", "captured Title", "captured Body", "captured excel insert_row", "recording_ended"}; !slices.Equal(got, want) {
		t.Errorf("the stream gave %q, want %q", got, want)
	}
	if _, stream := send(t, srv, http.MethodGet, "/v1/recordings/rec-1/events", "", nil); !strings.Contains(stream, "the recording stopped capturing") {
		t.Errorf("the end does not say why:\n%s", stream)
	}
	if status, got := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil); status != http.StatusCreated {
		t.Errorf("a session after the recording ended answered %d %s", status, got)
	}
	if b, _ := os.ReadFile(record); strings.Count(string(b), "start_recording") != 1 {
		t.Errorf("the driver was asked to start recording more than once:\n%s", b)
	}
}

// waitFor waits until what the pretend driver wrote to its record so far
// is as done wants, and fails the test once ctx ends first.
func waitFor(ctx context.Context, t *testing.T, record string, done func(string) bool) {
	t.Helper()
	for {
		b, _ := os.ReadFile(record) // none yet before its first line
		if done(string(b)) {
			return
		}
		if ctx.Err() != nil {
			t.Fatalf("the driver's record never got there: %s", b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestARecordingAndASessionNeverRunTogether checks that a second recording,
// and a session, are refused while a recording runs.
func TestARecordingAndASessionNeverRunTogether(t *testing.T) {
	srv := recordingServer(t)
	send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-1"}`, nil)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-2"}`, nil); status != http.StatusConflict {
		t.Errorf("a second recording answered %d", status)
	}
	if status, _ := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s-1"), nil); status != http.StatusConflict {
		t.Errorf("a session while recording answered %d", status)
	}
	send(t, srv, http.MethodPost, "/v1/recordings/rec-1/stop", "", nil)
	if status, _ := send(t, srv, http.MethodPost, "/v1/recordings", `{"id": "rec-2"}`, nil); status != http.StatusCreated {
		t.Errorf("a recording after the first stopped answered %d", status)
	}
}

// TestASessionAndARecordingAskedAtOnceNeverBothStart checks that a session
// and a recording asked for at the same moment never both start: exactly
// one starts and the other is refused. They are asked for many times over,
// as the instant the two cross cannot be chosen from outside.
func TestASessionAndARecordingAskedAtOnceNeverBothStart(t *testing.T) {
	srv := sessionsServer(t, computerWith(t, func(ctx context.Context, _ *sessions.Session) (string, string) {
		<-ctx.Done()
		return protocol.OutcomeDone, ""
	}))
	// post is send for two requests at once: t.Fatal cannot be called from
	// another goroutine, so a failed request answers 0.
	post := func(path, body string) int {
		res, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	for i := range 200 {
		session, recording := fmt.Sprintf("s-%d", i), fmt.Sprintf("rec-%d", i)
		body := sessionBody(t, session)
		var sessionAnswer, recordingAnswer int
		var wg sync.WaitGroup
		wg.Go(func() { sessionAnswer = post("/v1/sessions", body) })
		wg.Go(func() { recordingAnswer = post("/v1/recordings", `{"id": "`+recording+`"}`) })
		wg.Wait()
		answers := []int{sessionAnswer, recordingAnswer}
		slices.Sort(answers)
		if !slices.Equal(answers, []int{http.StatusCreated, http.StatusConflict}) {
			t.Fatalf("round %d: the session answered %d and the recording %d; want one started, the other refused", i, sessionAnswer, recordingAnswer)
		}
		if sessionAnswer == http.StatusCreated {
			send(t, srv, http.MethodPost, "/v1/sessions/"+session+"/stop", "", nil)
		} else {
			send(t, srv, http.MethodPost, "/v1/recordings/"+recording+"/stop", "", nil)
		}
	}
}

// TestARecordingEndsOnce checks that two stops at the same moment end the
// recording once: one recording_ended, not two.
func TestARecordingEndsOnce(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	r := newRecorder(d, noSessions(t))
	r.id, r.running = "rec-1", true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	call(t, d, "start_recording", map[string]any{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { r.finish(ctx, "") })
	}
	wg.Wait()
	ends := 0
	for _, e := range r.events {
		if e.Kind == protocol.KindRecordingEnded {
			ends++
		}
	}
	if ends != 1 {
		t.Errorf("the recording ended %d times", ends)
	}
}
