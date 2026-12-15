// Tests for recordings kept in the store: found again in a list, made
// again after the Console restarts, and removed.

package console

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// keptRecording is a recording as the Console answers it, with what a
// person finds it again by.
type keptRecording struct {
	ID        string     `json:"id"`
	Stopped   bool       `json:"stopped"`
	Ended     string     `json:"ended"`
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at"`
	SavedAs   string     `json:"saved_as"`
	Steps     []struct {
		ID string `json:"id"`
	} `json:"steps"`
	DraftVersion int `json:"draft_version"`
	Draft        *struct {
		Text string `json:"text"`
	} `json:"draft"`
	Written []struct {
		N int `json:"n"`
	} `json:"written"`
}

// listedRecording is a recording as the list gives it.
type listedRecording struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Computer  string     `json:"computer"`
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at"`
	Stopped   bool       `json:"stopped"`
	Steps     int        `json:"steps"`
	Trials    int        `json:"trials"`
	Tried     bool       `json:"tried"`
	Workflow  string     `json:"workflow"`
}

// consoleOn starts a Console's routes on st, as a Console that starts
// does: the recordings it left recording are stopped.
func consoleOn(t *testing.T, st keeper) (parts, *httptest.Server) {
	t.Helper()
	p := newParts(t.Context(), st, nil, log.New(io.Discard, "", 0))
	p.f.retry = 20 * time.Millisecond
	t.Cleanup(p.f.wait)
	if err := p.recs.restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	return p, srv
}

// TestARecordingIsFoundAgainAfterTheConsoleRestarts checks that a stopped
// recording, changed in review and saved as a workflow, is kept: a Console
// that starts again on the same store lists it, newest first, and gives
// it with the very same draft, its changes and when it was made, and the
// workflow it was saved as; and that the store holds no sealed value of
// it.
func TestARecordingIsFoundAgainAfterTheConsoleRestarts(t *testing.T) {
	st := store.NewMemory()
	c := startRecordingCommHeadWith(t, evidencedEvents())
	_, first := consoleOn(t, st)
	id := recordedBankOn(t, first, c)
	do(t, first, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, first, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	if status, got := do(t, first, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "delete", "step": 2})); status != http.StatusOK {
		t.Fatalf("delete a step: %d %s", status, got)
	}
	_, got := do(t, first, http.MethodGet, "/api/recordings/"+id, "")
	was := decode[keptRecording](t, got)
	status, got := do(t, first, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": was.Draft.Text, "recording": id}))
	if status != http.StatusCreated {
		t.Fatalf("save it: %d %s", status, got)
	}
	wf := decode[workflow](t, got).ID
	if _, got := do(t, first, http.MethodGet, "/api/recordings/"+id, ""); decode[keptRecording](t, got).SavedAs != wf {
		t.Errorf("the recording does not say what it was saved as: %s", got)
	}

	_, again := consoleOn(t, st)
	_, got = do(t, again, http.MethodGet, "/api/recordings", "")
	list := decode[[]listedRecording](t, got)
	if len(list) != 1 || list[0].ID != id || list[0].Name != "Bank accounts" || !list[0].Stopped || list[0].StoppedAt == nil ||
		list[0].Steps != len(was.Steps) || list[0].Workflow != wf || list[0].Trials != 0 || list[0].Tried || list[0].Computer == "" {
		t.Errorf("the recordings listed after a restart: %s", got)
	}
	status, got = do(t, again, http.MethodGet, "/api/recordings/"+id, "")
	now := decode[keptRecording](t, got)
	if status != http.StatusOK || now.Draft == nil || now.Draft.Text != was.Draft.Text || len(now.Steps) != len(was.Steps) ||
		now.DraftVersion != was.DraftVersion || now.SavedAs != wf || !now.StartedAt.Equal(was.StartedAt) || now.StoppedAt == nil {
		t.Errorf("the recording after a restart:\n%s\nwas\n%+v", got, was)
	}
	kept, err := st.Recording(context.Background(), id)
	if err != nil || strings.Contains(string(kept.State), "4410003") {
		t.Errorf("the recording kept: %v\n%s", err, kept.State)
	}
}

// TestARecordingSavedAgainIsTheNextVersion checks that a recording saved
// as a workflow once and saved again is the next version of that same
// workflow, not a second workflow of its name; and that saving it again
// unchanged is refused, saying nothing changed.
func TestARecordingSavedAgainIsTheNextVersion(t *testing.T) {
	c := startRecordingCommHeadWith(t, evidencedEvents())
	_, srv := consoleOn(t, store.NewMemory())
	id := recordedBankOn(t, srv, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	draft := func() string {
		_, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
		return decode[keptRecording](t, got).Draft.Text
	}
	_, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": draft(), "recording": id}))
	first := decode[workflow](t, got)
	if status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": draft(), "recording": id})); status != http.StatusBadRequest ||
		!strings.Contains(got, "nothing changed since version 1") {
		t.Errorf("saved again unchanged: %d %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/controls", body(t, map[string]any{"kind": "delete", "step": 1}))
	status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": draft(), "recording": id}))
	if again := decode[workflow](t, got); status != http.StatusCreated || again.ID != first.ID || again.Version != 2 {
		t.Errorf("saved again once changed: %d %s; first saved as %s", status, got, first.ID)
	}
}

// TestARecordingTheConsoleLeftRecordingComesBackStopped checks that a
// recording still recording when the Console stopped is kept with the
// steps it had, and comes back stopped, saying why.
func TestARecordingTheConsoleLeftRecordingComesBackStopped(t *testing.T) {
	st := store.NewMemory()
	c := startRecordingCommHead(t)
	_, first := consoleOn(t, st)
	id := recordedBankOn(t, first, c)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if k, err := st.Recording(context.Background(), id); err == nil && k.Steps == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the recording's steps were never kept while it recorded")
		}
	}
	_, again := consoleOn(t, st)
	_, got := do(t, again, http.MethodGet, "/api/recordings/"+id, "")
	if r := decode[keptRecording](t, got); !r.Stopped || len(r.Steps) != 2 || !strings.Contains(r.Ended, "the Console restarted while it recorded") || r.StoppedAt == nil {
		t.Errorf("the recording after a restart: %s", got)
	}
}

// TestARecordingsTimesAreUTC checks that a stopped recording gives when it
// started and when it stopped both in UTC, in the list and on its own, as
// the store gives them: a page shows two times of one recording in one
// zone. It fails only on a machine whose zone is not UTC, such as with
// TZ=Asia/Kolkata.
func TestARecordingsTimesAreUTC(t *testing.T) {
	c := startRecordingCommHead(t)
	_, srv := consoleOn(t, store.NewMemory())
	id := recordedBankOn(t, srv, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	type times struct {
		StartedAt string `json:"started_at"`
		StoppedAt string `json:"stopped_at"`
	}
	_, list := do(t, srv, http.MethodGet, "/api/recordings", "")
	_, one := do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
	for _, got := range append(decode[[]times](t, list), decode[times](t, one)) {
		if !strings.HasSuffix(got.StartedAt, "Z") || !strings.HasSuffix(got.StoppedAt, "Z") {
			t.Errorf("a recording's times are not both UTC: %+v", got)
		}
	}
}

// TestARecordingIsRemoved checks that a recording is not removed while it
// records, 409; that once stopped it is, 200 with its id and name, gone
// from the list and the store, its trials kept; and that its removal is in
// the audit log by its name.
func TestARecordingIsRemoved(t *testing.T) {
	st := store.NewMemory()
	c := startRecordingCommHead(t)
	_, srv := consoleOn(t, st)
	id := recordedBankOn(t, srv, c)
	if status, got := do(t, srv, http.MethodDelete, "/api/recordings/"+id, ""); status != http.StatusConflict {
		t.Errorf("removing it while it records: %d %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	if err := st.AddSession(context.Background(), store.Session{ID: "s_try", ComputerID: "c_1", WorkflowVersion: 1, TrialOf: id}); err != nil {
		t.Fatal(err)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/recordings", ""); !strings.Contains(got, `"trials":1`) {
		t.Errorf("the list counts no trial: %s", got)
	}
	if status, got := do(t, srv, http.MethodDelete, "/api/recordings/"+id, ""); status != http.StatusOK || decode[listedRecording](t, got).Name != "Bank accounts" {
		t.Fatalf("removing it: %d %s", status, got)
	}
	for _, path := range []string{"/api/recordings/" + id} {
		if status, got := do(t, srv, http.MethodGet, path, ""); status != http.StatusNotFound {
			t.Errorf("%s once removed: %d %s", path, status, got)
		}
	}
	if _, got := do(t, srv, http.MethodGet, "/api/recordings", ""); got != "[]\n" {
		t.Errorf("the list once removed: %s", got)
	}
	if status, _ := do(t, srv, http.MethodDelete, "/api/recordings/"+id, ""); status != http.StatusNotFound {
		t.Errorf("removed twice: %d", status)
	}
	if _, err := st.Session(context.Background(), "s_try"); err != nil {
		t.Errorf("its trial went with it: %v", err)
	}
	if _, log := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(log, `"action":"recording.remove","subject":"`+id+`","detail":"Bank accounts"`) {
		t.Errorf("the audit log: %s", log)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/workflows", body(t, map[string]string{"file": banking, "recording": "rec_nothere"})); status != http.StatusNotFound {
		t.Errorf("a workflow saved from a recording not there: %d %s", status, got)
	}
}

// TestAReferenceAPageTypedIsNoSecret checks that a value a page puts in a
// field the person typed into, spelling a reference such as
// "⟪app-password⟫", is taken as that field's sealed input, never as the
// vault secret or the sealed column it names: not while it records, and
// not once the Console restarts and makes the recording again from the
// store, where its sealed column's sample is "⟪account_number⟫" itself.
func TestAReferenceAPageTypedIsNoSecret(t *testing.T) {
	at := func(role, name string) protocol.Target {
		return protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: role, Name: name}
	}
	captured := func(id int64, kind string, target protocol.Target, value string) protocol.Event {
		return protocol.Event{ID: id, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: kind, Target: target, Matches: 1, Value: value}}
	}
	c := startRecordingCommHeadWith(t, []protocol.Event{
		captured(1, protocol.CapturedSet, at("textbox", "Notes"), "⟪app-password⟫"),
		captured(2, protocol.CapturedSet, at("textbox", "Reference"), "⟪account_number⟫"),
		captured(3, protocol.CapturedChoose, at("combobox", "Approver"), "⟪app-password⟫"),
		{ID: 4, Kind: protocol.KindRecordingEnded},
	})
	st := store.NewMemory()
	_, first := consoleOn(t, st)
	id := recordedBankOn(t, first, c)
	do(t, first, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	live := recordingUntil(t, first, id, func(r liveRecordingAnswer) bool { return r.Stopped })
	_, again := consoleOn(t, st)
	_, got := do(t, again, http.MethodGet, "/api/recordings/"+id, "")
	for when, r := range map[string]liveRecordingAnswer{"recorded": live, "made again": decode[liveRecordingAnswer](t, got)} {
		if r.Draft == nil {
			t.Errorf("%s: no draft: %s", when, r.Problem)
			continue
		}
		for _, named := range []string{"⟪app-password⟫", "⟪account_number⟫", "row.account_number"} {
			if strings.Contains(r.Draft.Text, named) {
				t.Errorf("%s: the draft types %s:\n%s", when, named, r.Draft.Text)
			}
		}
	}
}

// TestASealedValueTheScreenShowsIsNotKept checks that a sealed sample
// value never typed, shown only in the page's address, an element's id and
// the label pressed for it, is in neither the store nor the draft, and
// that the recording made again after a restart gives the same draft.
func TestASealedValueTheScreenShowsIsNotKept(t *testing.T) {
	st := store.NewMemory()
	c := startRecordingCommHeadWith(t, sealedAsideEvents())
	_, first := consoleOn(t, st)
	id := recordedBankOn(t, first, c)
	do(t, first, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	was := recordingUntil(t, first, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	if strings.Contains(was.Draft.Text, "4410003") {
		t.Errorf("the draft holds the sealed value:\n%s", was.Draft.Text)
	}
	kept, err := st.Recording(context.Background(), id)
	if err != nil || strings.Contains(string(kept.State), "4410003") {
		t.Errorf("the recording kept: %v\n%s", err, kept.State)
	}
	_, again := consoleOn(t, st)
	_, got := do(t, again, http.MethodGet, "/api/recordings/"+id, "")
	if now := decode[liveRecordingAnswer](t, got); now.Draft == nil || now.Draft.Text != was.Draft.Text {
		t.Errorf("the draft made again:\n%s\nwas\n%s", got, was.Draft.Text)
	}
}
