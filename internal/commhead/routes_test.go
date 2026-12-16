// Tests for Comm Head's routes: the health check and the access token.

package commhead

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// get asks srv for path, with the access token when token is not "", and
// returns the answer with its body, read whole and closed.
func get(t *testing.T, srv *httptest.Server, path, token string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, body
}

// readHealth reads Comm Head's health from srv.
func readHealth(t *testing.T, srv *httptest.Server) protocol.Health {
	t.Helper()
	res, body := get(t, srv, "/v1/health", "")
	var h protocol.Health
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &h) != nil {
		t.Fatalf("health answered %s", res.Status)
	}
	return h
}

// TestHealthSaysWhatCommHeadIsAndThatTheDriverRuns checks that the health
// check gives Comm Head's build, the protocol it speaks, its system, a
// running driver with no error, the browsers whose extension reached the
// driver, and gitagent "" when it is not installed, stopped when it is.
func TestHealthSaysWhatCommHeadIsAndThatTheDriverRuns(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	call(t, d, "echo", nil)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	defer srv.Close()
	h := readHealth(t, srv)
	if h.Build != "v1.2.3" || !slices.Equal(h.Protocols, []int{protocol.Version}) || h.System != runtime.GOOS ||
		h.Driver != "running" || h.DriverError != "" || h.Gitagent != "" || !slices.Equal(h.Browsers, []string{"edge"}) {
		t.Errorf("health %+v", h)
	}
	agent := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3", GitagentCommand: []string{"gitagent"}}))
	defer agent.Close()
	if h := readHealth(t, agent); h.Gitagent != "stopped" {
		t.Errorf("with gitagent installed, health %+v", h)
	}
}

// TestHealthNamesTheBrowsersWhileTheDriverIsBusy checks that while the
// driver is busy with a long call, as a recording's read, the health check
// answers at once with the browsers the driver last named, not none after
// waiting behind that call, so the Console never shows a browser that is
// connected as not connected.
func TestHealthNamesTheBrowsersWhileTheDriverIsBusy(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	call(t, d, "echo", nil)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	defer srv.Close()
	if h := readHealth(t, srv); !slices.Equal(h.Browsers, []string{"edge"}) {
		t.Fatalf("health %+v", h)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.Call(ctx, "wait", map[string]any{})
	time.Sleep(50 * time.Millisecond) // the wait reaches the driver first
	start := time.Now()
	h := readHealth(t, srv)
	if took := time.Since(start); !slices.Equal(h.Browsers, []string{"edge"}) || took >= browsersLimit/2 {
		t.Errorf("while the driver was busy, health named %q after %s", h.Browsers, took)
	}
}

// TestHealthSaysWhyTheDriverIsNotRunning checks that while the driver keeps
// failing, the health check says it is not running and gives the driver's
// own reason.
func TestHealthSaysWhyTheDriverIsNotRunning(t *testing.T) {
	d, _ := pretend(t, "fails-at-start", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	defer srv.Close()
	want := "desktop-driver: no desktop backend for this system yet (exit status 1)"
	eventually(t, "health gives the driver's reason", func() bool {
		h := readHealth(t, srv)
		return h.Driver != "running" && h.DriverError == want
	})
}

// TestEveryRouteAsksForTheAccessTokenWhenOneIsSet checks that with an
// access token set, a request to any route without it, or with another,
// is answered 401, asked for a bearer token, and one with it is answered.
// Each request comes from an address of its own, as the wrong tokens of
// one address are slowed down after a few.
func TestEveryRouteAsksForTheAccessTokenWhenOneIsSet(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	h := routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3", Token: "s3cret"})
	caller := 0
	call := func(method, path, token string) *httptest.ResponseRecorder {
		caller++
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", caller)
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/v1/health"}, {http.MethodGet, "/v1/screen"}, {http.MethodGet, "/v1/screen/stream"}, {http.MethodPost, "/v1/screen/rtc"}, {http.MethodPost, "/v1/sessions"},
		{http.MethodGet, "/v1/sessions/s1/events"}, {http.MethodPost, "/v1/sessions/s1/stop"}, {http.MethodPost, "/v1/sessions/s1/answer"},
		{http.MethodPost, "/v1/sessions/s1/steer"}, {http.MethodDelete, "/v1/sessions/s1"}, {http.MethodPost, "/v1/vault/test"},
		{http.MethodGet, "/v1/permissions"}, {http.MethodPost, "/v1/permissions/screen"},
		{http.MethodPut, "/v1/vault"}, {http.MethodPut, "/v1/settings"}, {http.MethodPost, "/v1/recordings"},
		{http.MethodGet, "/v1/recordings/r1/events"}, {http.MethodPost, "/v1/recordings/r1/stop"}, {http.MethodPost, "/v1/targets"},
		{http.MethodGet, "/v1/no-such-route"},
	} {
		for _, token := range []string{"", "guess"} {
			if w := call(route.method, route.path, token); w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with token %q: %d %s", route.method, route.path, token, w.Code, w.Body)
			}
		}
	}
	if w := call(http.MethodGet, "/v1/health", "guess"); w.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("a 401 asks for WWW-Authenticate %q", w.Header().Get("WWW-Authenticate"))
	}
	if w := call(http.MethodGet, "/v1/health", "s3cret"); w.Code != http.StatusOK {
		t.Errorf("with the token: %d", w.Code)
	}
}
