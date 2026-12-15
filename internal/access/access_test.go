// Tests for the access token rule: which addresses only this computer
// reaches, requests without the token refused, and what only a web page in
// a browser would send refused too.

package access

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestOnlyThisComputerKnowsALoopbackAddressFromANetworkOne checks that
// localhost and loopback addresses count as this computer's own, that an
// address with no host or another computer's address does not, and that an
// address without a port is an error.
func TestOnlyThisComputerKnowsALoopbackAddressFromANetworkOne(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": true, "localhost:9000": true, "[::1]:8080": true, "127.0.0.2:80": true,
		"0.0.0.0:8080": false, ":8080": false, "10.0.0.59:8080": false, "[::]:8080": false,
	} {
		got, err := OnlyThisComputer(addr)
		if err != nil || got != want {
			t.Errorf("%s: %v, %v; want %v", addr, got, err, want)
		}
	}
	if _, err := OnlyThisComputer("8080"); err == nil {
		t.Error("an address with no port was taken")
	}
}

// TestRequireAsksEveryRequestForTheToken checks that with a token, a
// request without it or with another is answered 401 and asked for a
// bearer token, and one with it goes through; and that with no token,
// every request to this computer's own name goes through.
func TestRequireAsksEveryRequestForTheToken(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	send := func(h http.Handler, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = "localhost:8000"
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	guarded := Require("s3cret", ok)
	for _, auth := range []string{"", "Bearer guess", "s3cret", "Bearer s3cret "} {
		if rec := send(guarded, auth); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%q: %d, WWW-Authenticate %q", auth, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	if rec := send(guarded, "Bearer s3cret"); rec.Code != http.StatusNoContent {
		t.Errorf("with the token: %d", rec.Code)
	}
	if rec := send(Require("", ok), ""); rec.Code != http.StatusNoContent {
		t.Errorf("with no token set: %d", rec.Code)
	}
}

// TestABrowsersCallsAreRefused checks what a web page could send without
// asking: a change that is not JSON (a form, plain text, nothing at all)
// is refused 415; a call from another site's page 403, from the server's
// own page taken; and, with no token, a Host that is not this computer's
// own name 403, as a page whose name was pointed at 127.0.0.1 sends.
func TestABrowsersCallsAreRefused(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	open, guarded := Require("", ok), Require("s3cret-s3cret-s3cret-s3cret-s3cret", ok)
	type call struct {
		h                          http.Handler
		method, host, kind, origin string
		want                       int
	}
	token := func(c call) bool { return c.host == "console.example.com" }
	for _, c := range []call{
		{open, http.MethodPost, "127.0.0.1:8000", "application/json", "", http.StatusNoContent},
		{open, http.MethodPost, "localhost:8000", "application/json; charset=utf-8", "", http.StatusNoContent},
		{open, http.MethodDelete, "[::1]:8000", "application/json", "", http.StatusNoContent},
		{open, http.MethodPost, "127.0.0.1:8000", "text/plain", "", http.StatusUnsupportedMediaType},
		{open, http.MethodPost, "127.0.0.1:8000", "application/x-www-form-urlencoded", "", http.StatusUnsupportedMediaType},
		{open, http.MethodPost, "127.0.0.1:8000", "", "", http.StatusUnsupportedMediaType},
		{open, http.MethodGet, "127.0.0.1:8000", "", "", http.StatusNoContent},
		{open, http.MethodGet, "127.0.0.1:8000", "", "http://127.0.0.1:8000", http.StatusNoContent},
		{open, http.MethodGet, "127.0.0.1:8000", "", "https://evil.example", http.StatusForbidden},
		{open, http.MethodGet, "127.0.0.1:8000", "", "null", http.StatusForbidden},
		{open, http.MethodGet, "evil.example:8000", "", "", http.StatusForbidden},
		{open, http.MethodGet, "10.0.0.59:8000", "", "", http.StatusForbidden},
		{guarded, http.MethodPost, "console.example.com", "text/plain", "", http.StatusUnsupportedMediaType},
		{guarded, http.MethodGet, "console.example.com", "", "https://evil.example", http.StatusForbidden},
		{guarded, http.MethodGet, "console.example.com", "", "https://console.example.com", http.StatusNoContent},
	} {
		req := httptest.NewRequest(c.method, "/", strings.NewReader("{}"))
		req.Host = c.host
		if c.kind != "" {
			req.Header.Set("Content-Type", c.kind)
		}
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if token(c) {
			req.Header.Set("Authorization", "Bearer s3cret-s3cret-s3cret-s3cret-s3cret")
		}
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s to %s, %q from %q: %d; want %d", c.method, c.host, c.kind, c.origin, rec.Code, c.want)
		}
	}
}

// TestWrongTokensAreSlowedDown checks that an address that sent ten wrong
// tokens in a minute has each further wrong one answered 429, a while
// later, saying when to try again; that the right token from that same
// address is still taken, so a guesser sharing an address with people
// (behind one proxy) never locks them out; and that another address's
// wrong token is answered 401 at once.
func TestWrongTokensAreSlowedDown(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := Require("s3cret", ok)
	send := func(from, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = from + ":5000"
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for range 10 {
		if rec := send("10.0.0.7", "Bearer guess"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("a wrong token: %d", rec.Code)
		}
	}
	if rec := send("10.0.0.7", "Bearer s3cret"); rec.Code != http.StatusNoContent {
		t.Errorf("the right token after ten wrong ones: %d", rec.Code)
	}
	start := time.Now()
	if rec := send("10.0.0.7", "Bearer guess"); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || time.Since(start) < wrongDelay {
		t.Errorf("an eleventh wrong token: %d, Retry-After %q, in %s", rec.Code, rec.Header().Get("Retry-After"), time.Since(start))
	}
	start = time.Now()
	if rec := send("10.0.0.8", "Bearer guess"); rec.Code != http.StatusUnauthorized || time.Since(start) >= wrongDelay {
		t.Errorf("another address's wrong token: %d in %s", rec.Code, time.Since(start))
	}
}

// TestWrongTokensFromManyAddressesAreCountedCheaply checks that wrong
// tokens from a great many addresses neither take long to count nor are
// all kept: the count is capped, and never read whole at each token.
func TestWrongTokensFromManyAddressesAreCountedCheaply(t *testing.T) {
	s := newStrikes()
	start := time.Now()
	for i := range 50000 {
		s.add(fmt.Sprintf("2001:db8::%x", i), start)
	}
	if took := time.Since(start); took > time.Second || len(s.count) > strikesMost {
		t.Errorf("50,000 addresses: %s, %d kept; want under a second and at most %d", took, len(s.count), strikesMost)
	}
}
