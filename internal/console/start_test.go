// Tests for starting a session on a computer: what the trigger dispatcher
// and a person are told when Comm Head took it, never got it, or asked to
// be called later.

package console

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/store"
)

// flakyStore is a store whose sessions cannot be read while failing is
// set, as a database that just went away.
type flakyStore struct {
	keeper
	failing *atomic.Bool
}

// Session fails while failing is set.
func (u flakyStore) Session(ctx context.Context, id string) (store.Session, error) {
	if u.failing.Load() {
		return store.Session{}, errors.New("the database went away")
	}
	return u.keeper.Session(ctx, id)
}

// TestASessionCommHeadTookIsNeverStartedAgain checks that once Comm Head
// has taken a trigger's session, a store that fails to read it back does
// not make the dispatcher queue its records again, which would play them
// twice: they stay with that session.
func TestASessionCommHeadTookIsNeverStartedAgain(t *testing.T) {
	c := startCommHead(t, false, false)
	c.mu.Lock()
	c.endless = true
	c.mu.Unlock()
	var failing atomic.Bool
	p := newParts(t.Context(), flakyStore{store.NewMemory(), &failing}, nil, log.New(io.Discard, "", 0))
	p.f.retry = 20 * time.Millisecond
	t.Cleanup(p.f.wait)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "access_token": token}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	d := newDispatcher(p, func() time.Time { return now })
	failing.Store(true)
	tick(t, d)
	failing.Store(false)
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"running"`) {
		t.Errorf("the record of a session Comm Head took: %s", got)
	}
}

// TestASessionNeverSentEndsAtOnce checks that a session the Console could
// not send at all, as its computer presents another certificate than the
// one pinned, ends at once, failed, its computer free, and is answered
// 502 saying why; not followed for a quarter of an hour as one Comm Head
// may have taken.
func TestASessionNeverSentEndsAtOnce(t *testing.T) {
	c := startCommHead(t, false, false)
	srv := startConsole(t, "")
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL, "cert_sha256": strings.Repeat("ab", 32)}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	status, got := do(t, srv, http.MethodPost, "/api/sessions", body(t, map[string]any{"computer": pc.ID, "workflow": decode[workflow](t, got).ID, "mode": "as_recorded", "rows_csv": oneRow}))
	if status != http.StatusBadGateway || !strings.Contains(got, "certificate") {
		t.Errorf("started: %d %s", status, got)
	}
	_, list := do(t, srv, http.MethodGet, "/api/sessions", "")
	if sessions := decode[[]session](t, list); len(sessions) != 1 || sessions[0].EndedAt == nil {
		t.Errorf("the session never sent: %s", list)
	}
	if _, one := do(t, srv, http.MethodGet, "/api/computers/"+pc.ID, ""); strings.Contains(one, `"in_use"`) {
		t.Errorf("the computer: %s", one)
	}
}

// TestACommHeadAskingToBeCalledLaterHoldsItsRecords checks that a Comm
// Head answering 429, too many calls, keeps a trigger's records queued for
// the next try, as a busy one does, and fails none.
func TestACommHeadAskingToBeCalledLaterHoldsItsRecords(t *testing.T) {
	later := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		http.Error(w, `{"error": "too many wrong access tokens: wait and try again"}`, http.StatusTooManyRequests)
	}))
	t.Cleanup(later.Close)
	p := testParts(t, nil)
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": later.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking}))
	tr := makeTrigger(t, srv, decode[workflow](t, got).ID, pc.ID, "https://hooks.example.com/bank")
	now := time.Now()
	call(t, srv, http.MethodPost, tr.CallPath, tr.Secret, oneRecord, now)
	tick(t, newDispatcher(p, func() time.Time { return now }))
	if _, got := do(t, srv, http.MethodGet, "/api/triggers/"+tr.ID+"/records", ""); !strings.Contains(got, `"status":"queued"`) {
		t.Errorf("the record: %s", got)
	}
}
