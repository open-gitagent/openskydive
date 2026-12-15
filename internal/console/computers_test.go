// Tests for /api/computers: adding, listing, changing and removing
// computers, the Console's access token, and health checks against a
// pretend Comm Head.

package console

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// testParts are the Console's parts for a test: a store in memory, the
// model services m (nil for no key), and a follower that asks again quickly and
// stops when the test ends.
func testParts(t *testing.T, m models) parts {
	t.Helper()
	p := newParts(t.Context(), store.NewMemory(), m, log.New(io.Discard, "", 0))
	p.f.retry = 20 * time.Millisecond
	t.Cleanup(p.f.wait)
	return p
}

// startConsole starts the Console's routes on a test server, asking for
// token when it is not "", and closes it when the test ends.
func startConsole(t *testing.T, token string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(routes(testParts(t, nil), token, fstest.MapFS{}))
	t.Cleanup(srv.Close)
	return srv
}

// send sends method and path to srv with body, raw JSON or "" for none,
// and the access token when token is not "". It returns the status and the
// body of the answer, or the error that kept it from one.
func send(srv *httptest.Server, method, path, token, body string) (int, string, error) {
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json") // as the page sends every change
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return res.StatusCode, string(b), err
}

// do is send without a token, failing the test when no answer comes.
func do(t *testing.T, srv *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	status, got, err := send(srv, method, path, "", body)
	if err != nil {
		t.Fatal(err)
	}
	return status, got
}

// computer is a computer as the Console answers it.
type computer struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Address         string `json:"address"`
	HasAccessToken  bool   `json:"has_access_token"`
	CertSHA256      string `json:"cert_sha256"`
	TriggersPaused  bool   `json:"triggers_paused"`
	LastHealthCheck *struct {
		Problem string `json:"problem"`
	} `json:"last_health_check"`
}

// decode reads body as a T, failing the test when it cannot.
func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("answer %s: %v", body, err)
	}
	return v
}

// add adds a computer and returns it as the Console answered it.
func add(t *testing.T, srv *httptest.Server, body string) computer {
	t.Helper()
	status, got := do(t, srv, http.MethodPost, "/api/computers", body)
	if status != http.StatusCreated {
		t.Fatalf("add %s: %d %s", body, status, got)
	}
	return decode[computer](t, got)
}

// TestAComputerAddedIsListedWithoutItsToken checks that a computer added is
// answered with an id, its name and its address without the slash it was
// given with, and listed and shown the same; that its access token is in
// no answer, only that it has one; and that an unknown id is not found.
func TestAComputerAddedIsListedWithoutItsToken(t *testing.T) {
	srv := startConsole(t, "")
	head := commHead(t, ready, "s3cret").URL
	status, added := do(t, srv, http.MethodPost, "/api/computers", `{"name": "Finance AVD 1", "address": "`+head+`/", "access_token": "s3cret"}`)
	c := decode[computer](t, added)
	if status != http.StatusCreated || !strings.HasPrefix(c.ID, "c_") || c.Name != "Finance AVD 1" ||
		c.Address != head || !c.HasAccessToken || c.LastHealthCheck != nil {
		t.Errorf("added %d %s", status, added)
	}
	_, list := do(t, srv, http.MethodGet, "/api/computers", "")
	if got := decode[[]computer](t, list); len(got) != 1 || got[0].ID != c.ID {
		t.Errorf("list %s", list)
	}
	_, one := do(t, srv, http.MethodGet, "/api/computers/"+c.ID, "")
	if got := decode[computer](t, one); got.Name != c.Name {
		t.Errorf("get %s", one)
	}
	_, changed := do(t, srv, http.MethodPut, "/api/computers/"+c.ID, `{"name": "Finance AVD 1", "address": "`+head+`"}`)
	_, checked := do(t, srv, http.MethodPost, "/api/computers/"+c.ID+"/health-check", "")
	if all := added + list + one + changed + checked; strings.Contains(all, "s3cret") {
		t.Errorf("an answer holds the token: %s", all)
	}
	if status, body := do(t, srv, http.MethodGet, "/api/computers/c_nothere", ""); status != http.StatusNotFound ||
		decode[map[string]string](t, body)["error"] == "" {
		t.Errorf("an unknown id: %d %s", status, body)
	}
}

// TestTheListIsByNameWhateverItsCapitals checks that computers are listed
// by name, "acme" before "Zeta", as people read names.
func TestTheListIsByNameWhateverItsCapitals(t *testing.T) {
	srv := startConsole(t, "")
	add(t, srv, `{"name": "Zeta", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	add(t, srv, `{"name": "acme", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	_, list := do(t, srv, http.MethodGet, "/api/computers", "")
	if got := decode[[]computer](t, list); len(got) != 2 || got[0].Name != "acme" {
		t.Errorf("list %s; want acme first", list)
	}
}

// TestEveryRuleOfAComputerIsKept checks that a computer with a blank name,
// an address that is not a Comm Head's, a field the Console does not know,
// one in other capitals or one given twice is refused with 400 and why,
// http on the network and a link-local address among them; that https
// with its certificate's fingerprint and an IPv6 host are taken; that a
// name another
// computer has, whatever its capitals, is refused with 409; and that a body
// over the limit is refused with 413.
func TestEveryRuleOfAComputerIsKept(t *testing.T) {
	srv := startConsole(t, "")
	add(t, srv, `{"name": "Finance AVD 1", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab", "access_token": "s3cret"}`)
	for body, why := range map[string]string{
		`{"name": " ", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`: "name",
		`{"name": "B", "address": "10.0.0.60:8080"}`:              "address",
		`{"name": "B", "address": "ftp://10.0.0.60"}`:             "address",
		`{"name": "B", "address": "http://"}`:                     "address",
		`{"name": "B", "address": "http://127.0.0.60:8080/v1"}`:   "address",
		`{"name": "B", "address": "http://127.0.0.60:8080?a=1"}`:  "address",
		`{"name": "B", "address": "http://me:pw@10.0.0.60:8080"}`: "address",
		`{"name": "B", "address": "http://10.0.0.60:"}`:           "address",
		`{"name": "B", "address": "http://10.0.0.60:99999"}`:      "address",
		`{"name": "B", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab", "access_tokn": "x"}`: "access_tokn",
		`{"Name": "B", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`:                     "Name",
		`{"name": "B", "name": "C", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`:        "name",
		`{"name": "B", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"} {"name": "C"}`:       "body",
		`{"name": "B", "address": "http://10.0.0.60:8080"}`:        "https://",
		`{"name": "B", "address": "https://[fe80::1%25en0]:8443"}`: "link-local",
	} {
		status, got := do(t, srv, http.MethodPost, "/api/computers", body)
		if status != http.StatusBadRequest || !strings.Contains(decode[map[string]string](t, got)["error"], why) {
			t.Errorf("%s: %d %s; want 400 naming %s", body, status, got, why)
		}
	}
	for address, want := range map[string]string{
		"https://avd1.example.com:9443/": "https://avd1.example.com:9443",
		"https://[2001:db8::7]:9443":     "https://[2001:db8::7]:9443",
		"https://[::1]:8443":             "https://[::1]:8443",
	} {
		pin := ""
		if strings.HasPrefix(address, "https") {
			pin = strings.Repeat("ab", 32)
		}
		if c := add(t, srv, `{"name": "`+address+`", "address": "`+address+`", "cert_sha256": "`+pin+`"}`); c.Address != want {
			t.Errorf("%s kept as %s; want %s", address, c.Address, want)
		}
	}
	status, got := do(t, srv, http.MethodPost, "/api/computers", `{"name": "FINANCE avd 1", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	if status != http.StatusConflict || !strings.Contains(got, "Finance AVD 1") {
		t.Errorf("a name taken: %d %s", status, got)
	}
	big := `{"name": "B", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab", "access_token": "` + strings.Repeat("x", maxBody) + `"}`
	if status, got := do(t, srv, http.MethodPost, "/api/computers", big); status != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit: %d %.80s", status, got)
	}
	if _, list := do(t, srv, http.MethodGet, "/api/computers", ""); len(decode[[]computer](t, list)) != 4 {
		t.Errorf("a refused computer was kept: %s", list)
	}
}

// TestAComputerChangedKeepsItsTokenUnlessGivenOne checks that a change of
// name alone keeps the access token, that a token given sets it ("" taking
// it away), that a new address without a token drops the old one, that the
// rules hold on a change as on an add, and that an unknown id is not
// found.
func TestAComputerChangedKeepsItsTokenUnlessGivenOne(t *testing.T) {
	srv := startConsole(t, "")
	c := add(t, srv, `{"name": "Finance AVD 1", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab", "access_token": "s3cret"}`)
	add(t, srv, `{"name": "Finance AVD 2", "address": "https://127.0.0.60:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	path := "/api/computers/" + c.ID
	for _, step := range []struct {
		body     string
		hasToken bool
	}{
		{`{"name": "Payroll AVD", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`, true},
		{`{"name": "Payroll AVD", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab", "access_token": ""}`, false},
		{`{"name": "Payroll AVD", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab", "access_token": "n3w"}`, true},
		{`{"name": "Payroll AVD", "address": "https://avd1.example.com:9443", "cert_sha256": "` + strings.Repeat("ab", 32) + `"}`, false},
	} {
		status, got := do(t, srv, http.MethodPut, path, step.body)
		if v := decode[computer](t, got); status != http.StatusOK || v.Name != "Payroll AVD" || v.HasAccessToken != step.hasToken {
			t.Errorf("change %s: %d %s; want has_access_token %v", step.body, status, got, step.hasToken)
		}
	}
	for body, want := range map[string]int{
		`{"name": "finance avd 2", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`: http.StatusConflict,
		`{"name": "", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`:              http.StatusBadRequest,
		`{"name": "C", "adress": "http://127.0.0.59:8080"}`: http.StatusBadRequest,
	} {
		if status, got := do(t, srv, http.MethodPut, path, body); status != want {
			t.Errorf("change %s: %d %s; want %d", body, status, got, want)
		}
	}
	if status, _ := do(t, srv, http.MethodPut, "/api/computers/c_nothere", `{"name": "D", "address": "https://127.0.0.61:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`); status != http.StatusNotFound {
		t.Errorf("change of an unknown id: %d", status)
	}
}

// TestAComputerRemovedIsGone checks that a computer removed is answered
// 200 with its id and name, is kept in the audit log by its name, and is
// then not found, nor removed a second time.
func TestAComputerRemovedIsGone(t *testing.T) {
	srv := startConsole(t, "")
	c := add(t, srv, `{"name": "Finance AVD 1", "address": "https://127.0.0.59:8443", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	path := "/api/computers/" + c.ID
	if status, got := do(t, srv, http.MethodDelete, path, ""); status != http.StatusOK || decode[computer](t, got) != (computer{ID: c.ID, Name: "Finance AVD 1"}) {
		t.Errorf("remove: %d %s", status, got)
	}
	if _, log := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(log, `"action":"computer.remove","subject":"`+c.ID+`","detail":"Finance AVD 1"`) {
		t.Errorf("the audit log: %s", log)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if status, _ := do(t, srv, method, path, ""); status != http.StatusNotFound {
			t.Errorf("%s after the remove: %d", method, status)
		}
	}
}

// TestEveryRouteAsksForTheConsolesToken checks that with an access token
// set, a request without it or with another is answered 401 as JSON, and
// one with it is answered; and that a route the Console does not have is
// answered 404 as JSON.
func TestEveryRouteAsksForTheConsolesToken(t *testing.T) {
	srv := startConsole(t, "s3cret")
	for _, token := range []string{"", "guess"} {
		status, got, err := send(srv, http.MethodGet, "/api/computers", token, "")
		if err != nil || status != http.StatusUnauthorized || decode[map[string]string](t, got)["error"] == "" {
			t.Errorf("token %q: %d %s %v", token, status, got, err)
		}
	}
	if status, got, err := send(srv, http.MethodGet, "/api/computers", "s3cret", ""); err != nil || status != http.StatusOK {
		t.Errorf("with the token: %d %s %v", status, got, err)
	}
	if status, got, err := send(srv, http.MethodGet, "/api/nothing", "s3cret", ""); err != nil || status != http.StatusNotFound ||
		!strings.Contains(decode[map[string]string](t, got)["error"], "no such route") {
		t.Errorf("an unknown route: %d %s %v", status, got, err)
	}
}

// TestAWebPageCannotCallTheConsole checks that the Console with no access
// token refuses what another site's page could send it: a change as a form
// or plain text, a call from that site, and a call to a name pointed at
// this computer that is not its own.
func TestAWebPageCannotCallTheConsole(t *testing.T) {
	srv := startConsole(t, "")
	ask := func(method, kind, origin, host string) int {
		req, _ := http.NewRequest(method, srv.URL+"/api/computers", strings.NewReader(`{"name": "x", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`))
		if kind != "" {
			req.Header.Set("Content-Type", kind)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if host != "" {
			req.Host = host
		}
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for _, c := range []struct {
		method, kind, origin, host string
		want                       int
	}{
		{http.MethodPost, "text/plain", "", "", http.StatusUnsupportedMediaType},
		{http.MethodPost, "application/json", "https://evil.example", "", http.StatusForbidden},
		{http.MethodGet, "", "", "evil.example", http.StatusForbidden},
		{http.MethodGet, "", "", "", http.StatusOK},
	} {
		if got := ask(c.method, c.kind, c.origin, c.host); got != c.want {
			t.Errorf("%s %q from %q to %q: %d; want %d", c.method, c.kind, c.origin, c.host, got, c.want)
		}
	}
}

// commHead starts a pretend Comm Head that answers GET /v1/health with h
// to a request carrying token (any request when token is ""), and 401 to
// any other; and closes it when the test ends.
func commHead(t *testing.T, h protocol.Health, token string) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/health" {
			http.NotFound(w, r)
			return
		}
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "missing or wrong access token", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(h)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// pinOf is the fingerprint of the certificate srv, a pretend Comm Head
// over TLS, presents.
func pinOf(srv *httptest.Server) string {
	sum := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(sum[:])
}

// ready is the health of a Comm Head that can take a session.
var ready = protocol.Health{Build: "v0.1.0", Protocols: []int{protocol.Version}, System: "windows",
	Driver: protocol.StateRunning, Gitagent: protocol.StateStopped}

// TestAHealthCheckSaysWhetherTheComputerCanTakeASession checks a health
// check against a Comm Head that is ready, one whose driver is stopped, one
// too old for the Console's protocol, one that refuses the computer's
// token, and one that cannot be reached: each answered with what Comm Head
// said and why the computer cannot take a session, and kept as its last
// health check.
func TestAHealthCheckSaysWhetherTheComputerCanTakeASession(t *testing.T) {
	stopped := ready
	stopped.Driver, stopped.DriverError = protocol.StateStopped, "desktop-driver: no desktop backend for darwin yet (exit status 1)"
	old := ready
	old.Protocols = []int{protocol.Version + 1}
	gone := commHead(t, ready, "s3cret")
	gone.Close()
	for _, c := range []struct {
		name, address, token string
		driver, problem      string
	}{
		{"ready", commHead(t, ready, "s3cret").URL, "s3cret", "running", ""},
		{"driver stopped", commHead(t, stopped, "s3cret").URL, "s3cret", "stopped",
			"the driver is not running: desktop-driver: no desktop backend for darwin yet (exit status 1)"},
		{"too old", commHead(t, old, "s3cret").URL, "s3cret", "running", "needs updating"},
		{"wrong token", commHead(t, ready, "s3cret").URL, "guess", "", "refused the access token"},
		{"unreachable", gone.URL, "s3cret", "", "could not be reached"},
	} {
		srv := startConsole(t, "")
		pin := "" // the certificate presented when added
		if c.address == gone.URL {
			pin = pinOf(gone) // none is presented: it is given
		}
		v := add(t, srv, `{"name": "`+c.name+`", "address": "`+c.address+`", "access_token": "`+c.token+`", "cert_sha256": "`+pin+`"}`)
		status, got := do(t, srv, http.MethodPost, "/api/computers/"+v.ID+"/health-check", "")
		check := decode[struct {
			At      time.Time        `json:"at"`
			Health  *protocol.Health `json:"health"`
			Problem string           `json:"problem"`
		}](t, got)
		driver := ""
		if check.Health != nil {
			driver = check.Health.Driver
		}
		if status != http.StatusOK || check.At.IsZero() || driver != c.driver ||
			(c.problem == "" && check.Problem != "") || !strings.Contains(check.Problem, c.problem) {
			t.Errorf("%s: %d %s; want driver %q and a problem with %q", c.name, status, got, c.driver, c.problem)
		}
		_, one := do(t, srv, http.MethodGet, "/api/computers/"+v.ID, "")
		if last := decode[computer](t, one).LastHealthCheck; last == nil || last.Problem != check.Problem {
			t.Errorf("%s: the health check was not kept: %s", c.name, one)
		}
	}
}

// TestAHealthCheckFollowsNoRedirect checks that a Comm Head address that
// answers with a redirect is not followed, so the computer's access token
// goes nowhere else, and that the health check says what it answered.
func TestAHealthCheckFollowsNoRedirect(t *testing.T) {
	elsewhere := make(chan string, 1)
	other := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		elsewhere <- r.Header.Get("Authorization")
	}))
	defer other.Close()
	moving := httptest.NewTLSServer(http.RedirectHandler(other.URL+"/v1/health", http.StatusFound))
	defer moving.Close()
	srv := startConsole(t, "")
	v := add(t, srv, `{"name": "moving", "address": "`+moving.URL+`", "access_token": "s3cret"}`)
	_, got := do(t, srv, http.MethodPost, "/api/computers/"+v.ID+"/health-check", "")
	if !strings.Contains(got, "answered 302 Found") {
		t.Errorf("a redirect: %s", got)
	}
	select {
	case auth := <-elsewhere:
		t.Errorf("the redirect was followed, with %q", auth)
	default:
	}
}

// TestASlowComputerHoldsUpNoOther checks that while a health check waits on
// a slow Comm Head, the Console still answers at once, and that a health
// check of an unknown id is not found.
func TestASlowComputerHoldsUpNoOther(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	slow := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-release
		json.NewEncoder(w).Encode(ready)
	}))
	defer slow.Close()
	srv := startConsole(t, "")
	v := add(t, srv, `{"name": "slow", "address": "`+slow.URL+`"}`)
	done := make(chan error, 1)
	go func() {
		_, _, err := send(srv, http.MethodPost, "/api/computers/"+v.ID+"/health-check", "", "")
		done <- err
	}()
	<-arrived
	began := time.Now()
	do(t, srv, http.MethodGet, "/api/computers", "")
	if waited := time.Since(began); waited > 300*time.Millisecond {
		t.Errorf("the list waited %s on a health check", waited)
	}
	close(release)
	if err := <-done; err != nil {
		t.Error(err)
	}
	if status, _ := do(t, srv, http.MethodPost, "/api/computers/c_nothere/health-check", ""); status != http.StatusNotFound {
		t.Errorf("a health check of an unknown id: %d", status)
	}
}

// TestAComputersVaultIsSetFromTheConsole checks that a computer's vault
// settings are set, sent to its Comm Head, answered with the computer and
// whether it took them, and kept in the audit log; that settings for a
// Comm Head that cannot be reached are kept, saying why they were not
// sent; that settings lacking what their kind needs are refused; and that
// no field for a secret is taken.
func TestAComputersVaultIsSetFromTheConsole(t *testing.T) {
	head := startCommHead(t, false, false)
	srv := startConsole(t, "")
	c := add(t, srv, body(t, map[string]string{"name": "Finance AVD", "address": head.srv.URL}))
	v := map[string]string{"kind": "aws", "region": "eu-west-1", "sign_in": "identity"}
	status, got := do(t, srv, http.MethodPut, "/api/computers/"+c.ID+"/vault", body(t, v))
	if status != http.StatusOK || !strings.Contains(got, `"vault":{"kind":"aws","region":"eu-west-1","sign_in":"identity"}`) ||
		!strings.Contains(got, `"vault_sent":true`) {
		t.Fatalf("set: %d %s", status, got)
	}
	head.mu.Lock()
	sent := head.vault
	head.mu.Unlock()
	if sent == nil || sent.Region != "eu-west-1" {
		t.Errorf("the Comm Head took %+v", sent)
	}
	down := httptest.NewTLSServer(http.NotFoundHandler())
	down.Close()
	off := add(t, srv, body(t, map[string]string{"name": "Payroll AVD", "address": down.URL, "cert_sha256": pinOf(down)}))
	status, got = do(t, srv, http.MethodPut, "/api/computers/"+off.ID+"/vault", body(t, v))
	if status != http.StatusOK || !strings.Contains(got, `"vault_sent":false`) || !strings.Contains(got, `"vault_problem":"`) ||
		!strings.Contains(got, `"region":"eu-west-1"`) {
		t.Errorf("a Comm Head that is down: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/computers/"+c.ID, ""); !strings.Contains(got, `"region":"eu-west-1"`) {
		t.Errorf("read back: %s", got)
	}
	for _, bad := range []map[string]string{
		{"kind": "aws", "region": "Ireland", "sign_in": "identity"},
		{"kind": "aws", "region": "eu-west-1", "sign_in": "key", "secret_access_key": "s3cret"},
	} {
		if status, got := do(t, srv, http.MethodPut, "/api/computers/"+c.ID+"/vault", body(t, bad)); status != http.StatusBadRequest {
			t.Errorf("%v answered %d: %s", bad, status, got)
		}
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, `"action":"vault.change","subject":"`+c.ID+`"`) {
		t.Errorf("the audit log: %s", got)
	}
}

// TestAComputersSettingsAreSetOnItsCommHead checks that a computer's
// settings go to its Comm Head, which keeps them, and are answered with the
// computer and a fresh health check that shows them, the only copy; that
// the change is in the audit log; that a Comm Head running a session
// refuses them, 409; that one too old to have settings is said to be; that
// one that cannot be reached is an error; and that a word no setting has
// is refused.
func TestAComputersSettingsAreSetOnItsCommHead(t *testing.T) {
	head := startCommHead(t, false, false)
	h := ready
	h.Screenshots = protocol.ScreenshotsOn
	head.mu.Lock()
	head.health = &h
	head.mu.Unlock()
	srv := startConsole(t, "")
	c := add(t, srv, body(t, map[string]string{"name": "Finance AVD", "address": head.srv.URL}))
	off := body(t, map[string]string{"screenshots": "off"})
	if status, got := do(t, srv, http.MethodPut, "/api/computers/"+c.ID+"/settings", off); status != http.StatusOK || !strings.Contains(got, `"screenshots":"off"`) {
		t.Fatalf("set: %d %s", status, got)
	}
	head.mu.Lock()
	sent := head.settings
	head.mu.Unlock()
	if sent == nil || sent.Screenshots != protocol.ScreenshotsOff {
		t.Errorf("the Comm Head took %+v", sent)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/computers/"+c.ID, ""); strings.Contains(got, `"settings"`) || !strings.Contains(got, `"screenshots":"off"`) {
		t.Errorf("read back: %s; want the setting in its health alone", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, `"action":"computer.settings","subject":"`+c.ID+`"`) {
		t.Errorf("the audit log: %s", got)
	}

	busy := add(t, srv, body(t, map[string]string{"name": "Payroll AVD", "address": startCommHead(t, true, false).srv.URL}))
	if status, got := do(t, srv, http.MethodPut, "/api/computers/"+busy.ID+"/settings", off); status != http.StatusConflict {
		t.Errorf("a Comm Head running a session answered %d: %s", status, got)
	}
	old := add(t, srv, body(t, map[string]string{"name": "Old AVD", "address": startCommHead(t, false, true).srv.URL}))
	if status, got := do(t, srv, http.MethodPut, "/api/computers/"+old.ID+"/settings", off); status != http.StatusBadGateway || !strings.Contains(got, "too old") {
		t.Errorf("a Comm Head too old to have settings answered %d: %s", status, got)
	}
	down := httptest.NewTLSServer(http.NotFoundHandler())
	down.Close()
	away := add(t, srv, body(t, map[string]string{"name": "Away AVD", "address": down.URL, "cert_sha256": pinOf(down)}))
	if status, got := do(t, srv, http.MethodPut, "/api/computers/"+away.ID+"/settings", off); status == http.StatusOK || !strings.Contains(got, "could not be reached") {
		t.Errorf("a Comm Head that is down answered %d: %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPut, "/api/computers/"+c.ID+"/settings", body(t, map[string]string{"screenshots": "sometimes"})); status != http.StatusBadRequest {
		t.Errorf("a word no setting has answered %d: %s", status, got)
	}
}

// TestEveryComputersHealthIsChecked checks that a check of every computer
// keeps each one's health: the one that answers as it answered, the one
// that does not with why.
func TestEveryComputersHealthIsChecked(t *testing.T) {
	up := startCommHead(t, false, false)
	h := ready
	up.health = &h
	down := httptest.NewTLSServer(http.NotFoundHandler())
	down.Close()
	p := testParts(t, nil)
	ctx := t.Context()
	for _, c := range []computers.Computer{{ID: "c_up", Name: "Up", Address: up.srv.URL, CertSHA256: pinOf(up.srv)}, {ID: "c_down", Name: "Down", Address: down.URL, CertSHA256: pinOf(down)}} {
		if err := p.st.PutComputer(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	checkAll(ctx, p.reg)
	if c, _ := p.reg.Get(ctx, "c_up"); c.LastHealthCheck == nil || c.LastHealthCheck.Health == nil || c.LastHealthCheck.Health.Build != "v0.1.0" {
		t.Errorf("the computer that answers: %+v", c.LastHealthCheck)
	}
	if c, _ := p.reg.Get(ctx, "c_down"); c.LastHealthCheck == nil || c.LastHealthCheck.Problem == "" {
		t.Errorf("the computer that does not: %+v", c.LastHealthCheck)
	}
}

// TestAComputerInUseIsNotRemoved checks that a computer is not removed,
// 409, while a session runs on it or a person records on it, as its Comm
// Head would play on unseen and unstoppable; and that once the session has
// ended it is.
func TestAComputerInUseIsNotRemoved(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	pc := add(t, srv, `{"name": "Bank AVD", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}`)
	if err := p.st.AddSession(ctx, store.Session{ID: "s_running", ComputerID: pc.ID}); err != nil {
		t.Fatal(err)
	}
	if status, got := do(t, srv, http.MethodDelete, "/api/computers/"+pc.ID, ""); status != http.StatusConflict || !strings.Contains(got, "s_running") {
		t.Errorf("removing it while a session runs: %d %s", status, got)
	}
	if err := p.st.EndSession(ctx, "s_running", protocol.OutcomeDone, "done"); err != nil {
		t.Fatal(err)
	}
	if status, got := do(t, srv, http.MethodDelete, "/api/computers/"+pc.ID, ""); status != http.StatusOK {
		t.Errorf("removing it once the session ended: %d %s", status, got)
	}

	c := startRecordingCommHead(t)
	rc := add(t, srv, body(t, map[string]string{"name": "Recording AVD", "address": c.srv.URL}))
	if status, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": rc.ID, "name": "Bank accounts"})); status != http.StatusCreated {
		t.Fatalf("start a recording: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodDelete, "/api/computers/"+rc.ID, ""); status != http.StatusConflict || !strings.Contains(got, "record") {
		t.Errorf("removing it while a person records: %d %s", status, got)
	}
}

// tlsCommHead starts a pretend Comm Head over TLS, with its own certificate
// as Comm Head makes one, answering GET /v1/health with ready; it returns
// the server and its certificate's fingerprint.
func tlsCommHead(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(access.Require("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(ready)
	})))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(srv.Certificate().Raw)
	return srv, hex.EncodeToString(sum[:])
}

// TestAComputersCertificateIsPinned checks that a computer reached over
// https is added with the fingerprint of its Comm Head's certificate,
// given by the person or, when not, the one it presents then, answered so
// the person can compare it with what commhead fingerprint prints; that a
// health check through the pinned certificate passes; that one meeting
// another certificate is refused, saying so; and that http to a computer
// on the network is refused.
func TestAComputersCertificateIsPinned(t *testing.T) {
	srv := startConsole(t, "")
	head, pin := tlsCommHead(t)
	given := add(t, srv, body(t, map[string]string{"name": "Given", "address": head.URL, "cert_sha256": strings.ToUpper(pin)}))
	presented := add(t, srv, body(t, map[string]string{"name": "Presented", "address": head.URL}))
	for _, c := range []computer{given, presented} {
		if c.CertSHA256 != pin {
			t.Errorf("%s pinned %q, want %q", c.Name, c.CertSHA256, pin)
		}
		_, got := do(t, srv, http.MethodPost, "/api/computers/"+c.ID+"/health-check", "")
		if hc := decode[struct{ Problem string }](t, got); hc.Problem != "" {
			t.Errorf("%s's health check: %s", c.Name, got)
		}
	}
	other := add(t, srv, body(t, map[string]string{"name": "Other", "address": head.URL, "cert_sha256": strings.Repeat("ab", 32)}))
	_, got := do(t, srv, http.MethodPost, "/api/computers/"+other.ID+"/health-check", "")
	if hc := decode[struct{ Problem string }](t, got); !strings.Contains(hc.Problem, "certificate") {
		t.Errorf("a computer presenting another certificate: %s", got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/computers", `{"name": "Plain", "address": "http://10.0.0.59:8080"}`); status != http.StatusBadRequest {
		t.Errorf("http on the network: %d %s", status, got)
	}
}

// TestANewAddressPausesItsTriggersUntilConfirmed checks that a computer
// given a new address has its triggers paused, the new address's
// certificate pinned, until a person confirms it, which is in the audit
// log; and that a new fingerprint at the same address pins it anew.
func TestANewAddressPausesItsTriggersUntilConfirmed(t *testing.T) {
	srv := startConsole(t, "")
	head, pin := tlsCommHead(t)
	c := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": "https://127.0.0.1:1", "cert_sha256": "abababababababababababababababababababababababababababababababab"}))
	status, got := do(t, srv, http.MethodPut, "/api/computers/"+c.ID, body(t, map[string]string{"name": "Bank AVD", "address": head.URL}))
	moved := decode[computer](t, got)
	if status != http.StatusOK || !moved.TriggersPaused || moved.CertSHA256 != pin {
		t.Errorf("moved: %d %s", status, got)
	}
	status, got = do(t, srv, http.MethodPost, "/api/computers/"+c.ID+"/confirm", "")
	if status != http.StatusOK || decode[computer](t, got).TriggersPaused {
		t.Errorf("confirmed: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(got, `"action":"computer.confirm","subject":"`+c.ID+`"`) {
		t.Errorf("the audit log: %s", got)
	}
	repin := strings.Repeat("cd", 32)
	_, got = do(t, srv, http.MethodPut, "/api/computers/"+c.ID, body(t, map[string]string{"name": "Bank AVD", "address": head.URL, "cert_sha256": repin}))
	if again := decode[computer](t, got); again.CertSHA256 != repin || !again.TriggersPaused {
		t.Errorf("pinned anew: %s", got)
	}
}

// TestAPausedComputerPlaysNoTriggersRecord checks that a trigger's records
// wait, and no session starts, on a computer given a new address until a
// person confirms it; and that once confirmed they play.
func TestAPausedComputerPlaysNoTriggersRecord(t *testing.T) {
	first, second := startCommHead(t, false, false), startCommHead(t, false, false)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": first.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	do(t, srv, http.MethodPut, "/api/computers/"+pc.ID, body(t, map[string]string{"name": "Bank AVD", "address": second.srv.URL, "access_token": token}))
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	tick(t, d)
	if _, got := do(t, srv, http.MethodGet, "/api/sessions", ""); strings.Contains(got, `"id":"s_`) {
		t.Errorf("a session started on a paused computer: %s", got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the record does not wait: %s", got)
	}
	do(t, srv, http.MethodPost, "/api/computers/"+pc.ID+"/confirm", "")
	now = now.Add(5 * time.Minute)
	tick(t, d)
	second.mu.Lock()
	took := second.took
	second.mu.Unlock()
	if took == nil {
		t.Error("once confirmed, the record did not play on the computer's new address")
	}
}

// TestAComputerKeptWithAPlainAddressIsNotCalled checks that a computer
// kept before Comm Head served https, at an http address on the network,
// is not called there, where its access token could be read, its health
// check saying to give its https address.
func TestAComputerKeptWithAPlainAddressIsNotCalled(t *testing.T) {
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	if err := p.st.PutComputer(t.Context(), computers.Computer{ID: "c_old", Name: "Old AVD", Address: "http://10.0.0.59:8080", AccessToken: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	_, got := do(t, srv, http.MethodPost, "/api/computers/c_old/health-check", "")
	if hc := decode[struct{ Problem string }](t, got); !strings.Contains(hc.Problem, "https") {
		t.Errorf("the health check: %s", got)
	}
}

// TestAnAddressIsCheckedBeforeItsCertificateIsRead checks that an address
// that breaks a rule is refused before the Console connects to it, so the
// Console is no tool to probe a network's ports with; and that a
// certificate that cannot be read is answered with no detail of the
// connection, the detail going to the log.
func TestAnAddressIsCheckedBeforeItsCertificateIsRead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var dialled atomic.Int64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			dialled.Add(1)
			conn.Close() // no TLS: as a port that is not a Comm Head's
		}
	}()
	srv := startConsole(t, "")
	address := "https://" + ln.Addr().String()
	if status, got := do(t, srv, http.MethodPost, "/api/computers", body(t, map[string]string{"name": "Probe", "address": address + "/v1"})); status != http.StatusBadRequest || dialled.Load() != 0 {
		t.Errorf("an address that breaks a rule: %d %s, %d connections", status, got, dialled.Load())
	}
	status, got := do(t, srv, http.MethodPost, "/api/computers", body(t, map[string]string{"name": "Probe", "address": address}))
	if status != http.StatusBadGateway || strings.Contains(got, ln.Addr().String()) || strings.Contains(got, "EOF") || strings.Contains(got, "tcp") {
		t.Errorf("a certificate that cannot be read: %d %s", status, got)
	}
}
