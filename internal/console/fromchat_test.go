// Tests for a recording made from a chat: what the chat's agent did, as
// its agent_did events keep it, made a recording's draft.

package console

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// chatRecording is a recording made from a chat as the Console answers it.
type chatRecording struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Computer string `json:"computer"`
	Stopped  bool   `json:"stopped"`
	FromChat string `json:"from_chat"`
	Steps    []struct {
		Action string `json:"action"`
	} `json:"steps"`
	Draft *struct {
		Text string `json:"text"`
	} `json:"draft"`
}

// paidSupplier is what a chat's agent did for a person's task, as Comm
// Head keeps it: the Bank app opened from the launcher, the IBAN the
// guard sealed typed as its reference, and Pay pressed.
var paidSupplier = []protocol.Captured{
	{Kind: protocol.CapturedClick, Launcher: true, Target: protocol.Target{Name: "Bank"}, Matches: 1},
	{Kind: protocol.CapturedSet, Target: protocol.Target{Window: "Payments", App: "Bank", Role: "textbox", Name: "IBAN", Label: "Supplier IBAN"},
		Matches: 1, Value: "⟪found_1⟫"},
	{Kind: protocol.CapturedClick, Target: protocol.Target{Window: "Payments", App: "Bank", Role: "button", Name: "Pay", ID: "pay"},
		Matches: 1, Submits: true},
}

// keptSession keeps session s in st with events, numbered from 1, and
// ends it as outcome says, "" leaving it running.
func keptSession(t *testing.T, st keeper, s store.Session, outcome string, events ...protocol.Event) {
	t.Helper()
	ctx := context.Background()
	if err := st.AddSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	for i, e := range events {
		e.ID = int64(i + 1)
		raw, _ := json.Marshal(e)
		if err := st.AddEvent(ctx, s.ID, store.Event{ID: e.ID, Kind: e.Kind, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if outcome != "" {
		if err := st.EndSession(ctx, s.ID, outcome, "ended"); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAChatIsSavedAsARecording checks that a chat waiting for the person
// becomes a stopped recording on the chat's computer, named as asked or
// after the chat, whose draft has a step for each thing its agent did, in
// order, as a person's recording would: the app opened, the IBAN the guard
// sealed a sealed input of the draft, never its reference, and Pay
// pressed; that it is listed and kept, saying it came from that chat, and
// audited; and that a workflow's run, a chat whose agent did nothing a
// step can say, one whose agent is at a task, and a session the Console
// has not are refused.
func TestAChatIsSavedAsARecording(t *testing.T) {
	st := store.NewMemory()
	_, srv := consoleOn(t, st)
	c := startCommHead(t, false, false)
	c.health = &protocol.Health{Build: "v1", Protocols: []int{protocol.Version}, System: "windows", Driver: "running"}
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	did := protocol.Event{Kind: protocol.KindAgentDid, Did: paidSupplier}
	started := protocol.Event{Kind: protocol.KindSessionStarted}
	asked := protocol.Event{Kind: protocol.KindPersonMessage, Text: "Pay the supplier."}
	waiting := protocol.Event{Kind: protocol.KindAgentWaiting}
	keptSession(t, st, store.Session{ID: "s_chat", ComputerID: pc.ID, PermissionMode: protocol.PermissionAsk}, "", started, asked, did, waiting)
	keptSession(t, st, store.Session{ID: "s_ended", ComputerID: pc.ID, PermissionMode: protocol.PermissionAuto}, protocol.OutcomeDone,
		started, asked, did, waiting, protocol.Event{Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeDone})
	keptSession(t, st, store.Session{ID: "s_run", ComputerID: pc.ID, WorkflowID: "w_1", WorkflowVersion: 1}, protocol.OutcomeDone,
		started, protocol.Event{Kind: protocol.KindAgentDid, Row: 1, Step: "pay", Did: paidSupplier})
	keptSession(t, st, store.Session{ID: "s_idle", ComputerID: pc.ID, PermissionMode: protocol.PermissionAsk}, "", started, asked, waiting)
	keptSession(t, st, store.Session{ID: "s_busy", ComputerID: pc.ID, PermissionMode: protocol.PermissionAsk}, "", started, asked, did, waiting,
		protocol.Event{Kind: protocol.KindPersonMessage, Text: "Now pay the next."},
		protocol.Event{Kind: protocol.KindToolCall, Tool: "read_window", Decision: protocol.DecisionAllow})

	status, got := do(t, srv, http.MethodPost, "/api/sessions/s_chat/recording", body(t, map[string]string{"name": "Pay a supplier"}))
	if status != http.StatusCreated {
		t.Fatalf("save the chat: %d %s", status, got)
	}
	rec := decode[chatRecording](t, got)
	var actions []string
	for _, s := range rec.Steps {
		actions = append(actions, s.Action)
	}
	if rec.Name != "Pay a supplier" || rec.Computer != pc.ID || !rec.Stopped || rec.FromChat != "s_chat" || len(rec.Steps) != 3 || rec.Draft == nil {
		t.Fatalf("the recording made: %s", got)
	}
	if !strings.HasPrefix(actions[0], "Open Bank") || !strings.Contains(actions[2], "Pay") {
		t.Errorf("its steps: %q", actions)
	}
	if text := rec.Draft.Text; !strings.Contains(text, "system: windows") || !strings.Contains(text, "type: sealed") ||
		!strings.Contains(text, "inputs.iban") || strings.Contains(text, "found_1") {
		t.Errorf("its draft:\n%s", text)
	}
	_, got = do(t, srv, http.MethodGet, "/api/recordings", "")
	type listed struct {
		ID       string `json:"id"`
		FromChat string `json:"from_chat"`
	}
	if list := decode[[]listed](t, got); len(list) != 1 || list[0].ID != rec.ID || list[0].FromChat != "s_chat" {
		t.Errorf("the recordings listed: %s", got)
	}
	if kept, err := st.Recording(context.Background(), rec.ID); err != nil || kept.FromSession != "s_chat" {
		t.Errorf("the recording kept: %+v, %v", kept, err)
	}
	_, got = do(t, srv, http.MethodGet, "/api/audit", "")
	if !strings.Contains(got, `"action":"recording.from_chat","subject":"s_chat","detail":"Pay a supplier"`) {
		t.Errorf("the audit log: %s", got)
	}

	status, got = do(t, srv, http.MethodPost, "/api/sessions/s_ended/recording", "{}")
	if status != http.StatusCreated || decode[chatRecording](t, got).Name != "From chat s_ended" {
		t.Errorf("an ended chat saved with no name: %d %s", status, got)
	}
	for id, want := range map[string]int{"s_run": http.StatusConflict, "s_idle": http.StatusConflict, "s_busy": http.StatusConflict,
		"s_none": http.StatusNotFound} {
		if status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/recording", "{}"); status != want {
			t.Errorf("%s: %d %s, want %d", id, status, got, want)
		}
	}
}

// TestAChatInAPageOpenAlreadyOpensItFirst checks that a recording made of
// a chat whose agent acted in a browser's page it did not open, its
// actions keeping the page's address, starts by opening the browser at
// the start page, that address, as a person's recording does; and that a
// page whose address holds a value the guard sealed opens nothing.
func TestAChatInAPageOpenAlreadyOpensItFirst(t *testing.T) {
	st := store.NewMemory()
	_, srv := consoleOn(t, st)
	c := startCommHead(t, false, false)
	c.health = &protocol.Health{Build: "v1", Protocols: []int{protocol.Version}, System: "windows", Driver: "running"}
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	search := func(page string) protocol.Event {
		return protocol.Event{Kind: protocol.KindAgentDid, Did: []protocol.Captured{
			{Kind: protocol.CapturedSet, Target: protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "textbox", Name: "Account Name"},
				Matches: 1, Value: "Reserve USD", Page: page},
		}}
	}
	started, waiting := protocol.Event{Kind: protocol.KindSessionStarted}, protocol.Event{Kind: protocol.KindAgentWaiting}
	keptSession(t, st, store.Session{ID: "s_page", ComputerID: pc.ID, PermissionMode: protocol.PermissionAuto}, "",
		started, search("https://bank.example/accounts"), waiting)
	keptSession(t, st, store.Session{ID: "s_sealed", ComputerID: pc.ID, PermissionMode: protocol.PermissionAuto}, "",
		started, search("https://bank.example/⟪account_number⟫"), waiting)

	for id, want := range map[string][]string{
		"s_page":   {"Open msedge at the start page.", `Put "Reserve USD" in "Account Name".`},
		"s_sealed": {`Put "Reserve USD" in "Account Name".`},
	} {
		status, got := do(t, srv, http.MethodPost, "/api/sessions/"+id+"/recording", "{}")
		if status != http.StatusCreated {
			t.Fatalf("save %s: %d %s", id, status, got)
		}
		rec := decode[chatRecording](t, got)
		var actions []string
		for _, s := range rec.Steps {
			actions = append(actions, s.Action)
		}
		if !slices.Equal(actions, want) {
			t.Errorf("%s: steps %q, want %q", id, actions, want)
		}
		if id == "s_page" && !strings.Contains(rec.Draft.Text, "default: https://bank.example/accounts") {
			t.Errorf("%s: its draft:\n%s", id, rec.Draft.Text)
		}
	}
}
