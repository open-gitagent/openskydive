// Tests for GET /api/computers/{id}/screen against a pretend Comm Head: the
// picture passed on, and each watch kept in the audit log.

package console

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/store"
)

// screenPicture is the pretend Comm Head's picture of its screen: larger
// than any other answer the Console reads from a Comm Head, as a real one
// is.
var screenPicture = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("screen "), 20<<10)...)

// TestAComputersScreenIsShownAndTheWatchKept checks that the Console
// passes on its computer's picture whole, as a PNG the browser does not
// keep, and keeps a watch in the audit log once, not once per picture.
func TestAComputersScreenIsShownAndTheWatchKept(t *testing.T) {
	head := startCommHead(t, false, false)
	srv := startConsole(t, "")
	c := add(t, srv, body(t, map[string]string{"name": "Finance AVD", "address": head.srv.URL}))
	for range 2 {
		res, err := srv.Client().Get(srv.URL + "/api/computers/" + c.ID + "/screen")
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		got.ReadFrom(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("answered %s, %s, Cache-Control %q", res.Status, res.Header.Get("Content-Type"), res.Header.Get("Cache-Control"))
		}
		if !bytes.Equal(got.Bytes(), screenPicture) {
			t.Fatalf("a picture of %d bytes, want the %d the computer gave", got.Len(), len(screenPicture))
		}
	}
	_, audit := do(t, srv, http.MethodGet, "/api/audit", "")
	if n := strings.Count(audit, `"action":"computer.watch","subject":"`+c.ID+`"`); n != 1 {
		t.Errorf("%d watches in the audit log, want 1: %s", n, audit)
	}
}

// screenStream is the pretend Comm Head's stream of its screen: two parts.
const screenStream = "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: 3\r\n\r\none\r\n" +
	"--frame\r\nContent-Type: image/jpeg\r\nContent-Length: 3\r\n\r\ntwo\r\n"

// TestAComputersScreenIsStreamedAndTheWatchKept checks that the Console
// passes on its computer's stream of its screen as it is, in the form the
// computer sent it, keeps the watch in the audit log once, and says why
// when the computer gives no picture.
func TestAComputersScreenIsStreamedAndTheWatchKept(t *testing.T) {
	head := startCommHead(t, false, false)
	srv := startConsole(t, "")
	c := add(t, srv, body(t, map[string]string{"name": "Finance AVD", "address": head.srv.URL}))
	for range 2 {
		res, err := srv.Client().Get(srv.URL + "/api/computers/" + c.ID + "/screen/stream")
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		got.ReadFrom(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "multipart/x-mixed-replace; boundary=frame" || got.String() != screenStream {
			t.Fatalf("answered %s, %s: %q", res.Status, res.Header.Get("Content-Type"), got.String())
		}
	}
	if _, audit := do(t, srv, http.MethodGet, "/api/audit", ""); strings.Count(audit, "computer.watch") != 1 {
		t.Errorf("want one watch in the audit log: %s", audit)
	}
	head.mu.Lock()
	head.noShots = true
	head.mu.Unlock()
	status, got := do(t, srv, http.MethodGet, "/api/computers/"+c.ID+"/screen/stream", "")
	if status != http.StatusConflict || !strings.Contains(got, "screenshots are turned off") {
		t.Errorf("answered %d %s, want 409 saying screenshots are turned off", status, got)
	}
}

// TestAnOfferOfVideoIsPassedToTheComputerAndTheWatchKept checks POST
// /api/computers/{id}/screen/rtc: the browser's offer reaches the
// computer's Comm Head and its answer comes back, the watch is kept in
// the audit log once, and a computer with no video to give, or with
// screenshots turned off, says why and keeps no watch.
func TestAnOfferOfVideoIsPassedToTheComputerAndTheWatchKept(t *testing.T) {
	head := startCommHead(t, false, false)
	srv := startConsole(t, "")
	c := add(t, srv, body(t, map[string]string{"name": "Finance AVD", "address": head.srv.URL}))
	path := "/api/computers/" + c.ID + "/screen/rtc"
	status, got := do(t, srv, http.MethodPost, path, `{"sdp": "no video here"}`)
	if status != http.StatusBadGateway || !strings.Contains(got, "no video encoder") {
		t.Errorf("no encoder: answered %d %s, want 502 saying why", status, got)
	}
	if _, audit := do(t, srv, http.MethodGet, "/api/audit", ""); strings.Contains(audit, "computer.watch") {
		t.Errorf("a watch was kept for video that never came: %s", audit)
	}
	for range 2 {
		status, got := do(t, srv, http.MethodPost, path, `{"sdp": "offer"}`)
		if status != http.StatusOK || !strings.Contains(got, `"answer to offer"`) {
			t.Fatalf("answered %d %s", status, got)
		}
	}
	if _, audit := do(t, srv, http.MethodGet, "/api/audit", ""); strings.Count(audit, "computer.watch") != 1 {
		t.Errorf("want one watch in the audit log: %s", audit)
	}
	head.mu.Lock()
	head.noShots = true
	head.mu.Unlock()
	status, got = do(t, srv, http.MethodPost, path, `{"sdp": "offer"}`)
	if status != http.StatusConflict || !strings.Contains(got, "screenshots are turned off") {
		t.Errorf("answered %d %s, want 409 saying screenshots are turned off", status, got)
	}
}

// TestAScreenTheComputerCannotGiveSaysWhy checks that when the computer
// gives no picture, the Console says why, and keeps no watch.
func TestAScreenTheComputerCannotGiveSaysWhy(t *testing.T) {
	head := startCommHead(t, false, false)
	head.mu.Lock()
	head.noShots = true
	head.mu.Unlock()
	srv := startConsole(t, "")
	c := add(t, srv, body(t, map[string]string{"name": "Finance AVD", "address": head.srv.URL}))
	status, got := do(t, srv, http.MethodGet, "/api/computers/"+c.ID+"/screen", "")
	if status != http.StatusConflict || !strings.Contains(got, "screenshots are turned off") {
		t.Errorf("answered %d %s, want 409 saying screenshots are turned off", status, got)
	}
	if _, audit := do(t, srv, http.MethodGet, "/api/audit", ""); strings.Contains(audit, "computer.watch") {
		t.Errorf("a watch was kept: %s", audit)
	}
}

// slowAudit is a store whose audit log takes its time for the watches of
// the computer named "Slow AVD", until let go.
type slowAudit struct {
	keeper
	letGo   chan struct{}
	waiting chan struct{}
}

// AddAudit waits until let go for the slow computer's watch.
func (s slowAudit) AddAudit(ctx context.Context, e store.AuditEntry) error {
	if e.Action == "computer.watch" && e.Detail == "Slow AVD" {
		close(s.waiting)
		<-s.letGo
	}
	return s.keeper.AddAudit(ctx, e)
}

// TestASlowAuditHoldsUpNoOtherComputersScreen checks that while one
// computer's watch waits to be kept in the audit log, another computer's
// screen is shown.
func TestASlowAuditHoldsUpNoOtherComputersScreen(t *testing.T) {
	head := startCommHead(t, false, false)
	st := slowAudit{keeper: store.NewMemory(), letGo: make(chan struct{}), waiting: make(chan struct{})}
	p := newParts(t.Context(), st, nil, log.New(io.Discard, "", 0))
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	a := add(t, srv, body(t, map[string]string{"name": "Slow AVD", "address": head.srv.URL}))
	b := add(t, srv, body(t, map[string]string{"name": "Quick AVD", "address": head.srv.URL}))
	slow := make(chan int)
	go func() {
		status, _ := do(t, srv, http.MethodGet, "/api/computers/"+a.ID+"/screen", "")
		slow <- status
	}()
	select {
	case <-st.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("the slow computer's watch never reached the audit log")
	}
	quick := make(chan int)
	go func() {
		status, _ := do(t, srv, http.MethodGet, "/api/computers/"+b.ID+"/screen", "")
		quick <- status
	}()
	select {
	case status := <-quick:
		if status != http.StatusOK {
			t.Errorf("the quick computer's screen: %d", status)
		}
	case <-time.After(3 * time.Second):
		t.Error("the quick computer's screen waited on the slow one's audit entry")
	}
	close(st.letGo)
	if status := <-slow; status != http.StatusOK {
		t.Errorf("the slow computer's screen: %d", status)
	}
}

// TestAWatchShowsNoPictureBeforeItIsKept checks that while a watch's
// entry waits to be kept in the audit log, a second picture of the same
// computer waits too, rather than being shown unseen by the audit log;
// and that once it is kept, both are shown and the watch kept once.
func TestAWatchShowsNoPictureBeforeItIsKept(t *testing.T) {
	head := startCommHead(t, false, false)
	st := slowAudit{keeper: store.NewMemory(), letGo: make(chan struct{}), waiting: make(chan struct{})}
	p := newParts(t.Context(), st, nil, log.New(io.Discard, "", 0))
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	a := add(t, srv, body(t, map[string]string{"name": "Slow AVD", "address": head.srv.URL}))
	shown := make(chan int, 2)
	look := func() {
		status, _ := do(t, srv, http.MethodGet, "/api/computers/"+a.ID+"/screen", "")
		shown <- status
	}
	go look()
	select {
	case <-st.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("the watch never reached the audit log")
	}
	go look()
	waiting := 2
	select {
	case status := <-shown:
		t.Errorf("a picture was shown, %d, before its watch was kept", status)
		waiting--
	case <-time.After(300 * time.Millisecond):
	}
	close(st.letGo)
	for range waiting {
		if status := <-shown; status != http.StatusOK {
			t.Errorf("a picture once the watch was kept: %d", status)
		}
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); strings.Count(got, `"action":"computer.watch"`) != 1 {
		t.Errorf("the audit log: %s", got)
	}
}
