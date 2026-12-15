// Tests for how many reads of the store a page of the Console costs: the
// events of a list's sessions read in one go, not one read per session.

package console

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// counting is a store that counts its reads of sessions' events.
type counting struct {
	keeper
	one, many *atomic.Int64
}

// EventsOfKind counts a read of one session's events.
func (c counting) EventsOfKind(ctx context.Context, session string, kinds ...string) ([]store.Event, error) {
	c.one.Add(1)
	return c.keeper.EventsOfKind(ctx, session, kinds...)
}

// EventsOfKindIn counts a read of many sessions' events.
func (c counting) EventsOfKindIn(ctx context.Context, sessions []string, kinds ...string) (map[string][]store.Event, error) {
	c.many.Add(1)
	return c.keeper.EventsOfKindIn(ctx, sessions, kinds...)
}

// TestAListReadsItsSessionsEventsInOneGo checks that the runs list reads
// its sessions' events once for the whole list, and a workflow's
// suggested fixes twice (what the agent did, and the steps found another
// way), never once per session, and still count each run's rows.
func TestAListReadsItsSessionsEventsInOneGo(t *testing.T) {
	var one, many atomic.Int64
	st := counting{store.NewMemory(), &one, &many}
	p := newParts(t.Context(), st, nil, log.New(io.Discard, "", 0))
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ctx := t.Context()
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": cashFile}))
	wf := decode[workflow](t, got)
	for i := range 5 {
		id := fmt.Sprintf("s_%d", i)
		if err := st.AddSession(ctx, store.Session{ID: id, ComputerID: "c_1", WorkflowID: wf.ID, WorkflowVersion: 1, Rows: []map[string]string{{"a": "1"}}}); err != nil {
			t.Fatal(err)
		}
		if err := st.AddEvent(ctx, id, store.Event{ID: 1, Kind: protocol.KindRowDone, Raw: []byte(`{"id":1,"kind":"row_done","row":1,"outcome":"done"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	one.Store(0)
	_, got = do(t, srv, http.MethodGet, "/api/sessions", "")
	if list := decode[[]session](t, got); len(list) != 5 || list[0].RowsDone != 1 || one.Load() != 0 || many.Load() != 1 {
		t.Errorf("the runs list read the events %d times one by one and %d in one go: %s", one.Load(), many.Load(), got)
	}
	one.Store(0)
	many.Store(0)
	// Two reads: what the agent did, and the steps found another way.
	if status, got := do(t, srv, http.MethodGet, "/api/workflows/"+wf.ID+"/fixes", ""); status != http.StatusOK || one.Load() != 0 || many.Load() != 2 {
		t.Errorf("the fixes read the events %d times one by one and %d in one go: %d %s", one.Load(), many.Load(), status, got)
	}
}
