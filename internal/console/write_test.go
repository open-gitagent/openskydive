// Tests for the agent that improves a recording's draft: what it is sent,
// its answer read as operations code checks, each applied one undone by a
// person, and nothing secret sent.

package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// pastedKey is a value that looks like a key, typed into a plain field.
const pastedKey = "sk-live-4f9a8b7c6d5e4f3a2b1c"

// evidencedEvents are a recording's events with the evidence a page
// gives: the account's name and its sealed number typed, then after the
// stop a key pasted into a notes field and a search.
func evidencedEvents() []protocol.Event {
	at := func(role, name string) protocol.Target {
		return protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: role, Name: name}
	}
	did := func(id int64, kind string, target protocol.Target, value string, changes ...string) protocol.Event {
		c := &protocol.Captured{Kind: kind, Target: target, Matches: 1, Value: value,
			Evidence: &protocol.Evidence{Around: `form "Manage Bank Accounts"` + "\n  textbox \"Account Number\" = \"4410003\"", Changes: changes}}
		if kind == protocol.CapturedClick {
			c.Button, c.Count = "left", 1
		}
		return protocol.Event{ID: id, Kind: protocol.KindCaptured, Captured: c}
	}
	return []protocol.Event{
		did(1, protocol.CapturedSet, at("textbox", "Account Name"), "Payroll USD", `~ textbox "Account Name": "" → "Payroll USD"`),
		did(2, protocol.CapturedSet, at("textbox", "Account Number"), "4410003", `~ textbox "Account Number": "" → "4410003"`),
		did(3, protocol.CapturedSet, at("textbox", "Notes"), pastedKey, `~ textbox "Notes": "" → "`+pastedKey+`"`),
		did(4, protocol.CapturedClick, at("button", "Search"), "", `+ text "1 result"`),
		{ID: 5, Kind: protocol.KindRecordingEnded},
	}
}

// sealedAsideEvents are a recording's events whose sealed sample value,
// 4410003, is never typed but shows in the page's address, in an
// element's id, and in the id and the row of the label pressed for it: the
// account's name typed twice, then after the stop a search.
func sealedAsideEvents() []protocol.Event {
	page := "https://bank.example.com/accounts/4410003/edit"
	name := protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "textbox", Name: "Account Name", ID: "name-4410003"}
	search := protocol.Target{Window: "Manage Bank Accounts", App: "msedge", Role: "button", Name: "Search", ID: "search-4410003",
		Via: &protocol.Target{Role: "label", Name: "Find", ID: "find-4410003", Row: []string{"Branch 4410003"}}}
	return []protocol.Event{
		{ID: 1, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedSet, Target: name, Matches: 1, Value: "Payroll", Page: page}},
		{ID: 2, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedSet, Target: name, Matches: 1, Value: "Payroll USD", Page: page}},
		{ID: 3, Kind: protocol.KindCaptured, Captured: &protocol.Captured{Kind: protocol.CapturedClick, Target: search, Matches: 1, Button: "left", Count: 1, Page: page}},
		{ID: 4, Kind: protocol.KindRecordingEnded},
	}
}

// written is a recording as the Console answers it, with what the agent
// wrote.
type written struct {
	DraftVersion int `json:"draft_version"`
	Steps        []struct {
		ID    string `json:"id"`
		Guide string `json:"guide"`
	} `json:"steps"`
	Written []struct {
		Op struct {
			Op   string `json:"op"`
			Step string `json:"step"`
		} `json:"op"`
		N int `json:"n"`
	} `json:"written"`
}

// TestAnAgentImprovesADraftOnlyThroughCheckedOperations checks that the
// agent is sent the draft's steps, the columns with the sample's plain
// cells, and each step's evidence, and told the operations it may answer;
// that of its answer the operations code can prove are applied, each with
// its number, one it cannot is skipped saying why, and one code does not
// have is dropped; that the draft's version goes up once; that a person
// undoes one by its number; and that the write is in the audit log.
func TestAnAgentImprovesADraftOnlyThroughCheckedOperations(t *testing.T) {
	lz := startDrafting(t, "Here is what I would change [see below].\n```json\n["+
		`{"op":"note","step":"click-search","text":"Check the search finds the account."},`+
		`{"op":"delete","step":"set-notes","why":"The notes are no part of the task."},`+
		`{"op":"check","step":"click-search","shows":{"line":"+ text \"made up\""},"why":"It should show this."},`+
		`{"op":"invent","step":"click-search","why":"A step I thought of."}`+
		"]\n```")
	c := startRecordingCommHeadWith(t, evidencedEvents())
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	id := recordedBankOn(t, srv, c)
	ask := body(t, map[string]string{"model": "openai:gpt-5.5"})
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write", ask); status != http.StatusBadRequest {
		t.Errorf("a write while it records: %d %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	_, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
	before := decode[written](t, got)
	if len(before.Steps) != 4 || before.DraftVersion != 1 || len(before.Written) != 0 {
		t.Fatalf("before the agent: %s", got)
	}
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write", ask)
	var out struct {
		Applied []struct {
			Op struct{ Op, Step string }
			N  int
		}
		Skipped []struct {
			Op      struct{ Op string }
			Skipped string
		}
	}
	if err := json.Unmarshal([]byte(got), &out); err != nil || status != http.StatusOK || len(out.Applied) != 2 || len(out.Skipped) != 1 ||
		out.Applied[0].Op.Op != "note" || out.Applied[0].N != 1 || out.Applied[1].Op.Op != "delete" || out.Applied[1].N != 2 ||
		out.Skipped[0].Op.Op != "check" || out.Skipped[0].Skipped == "" {
		t.Fatalf("the write: %d %s", status, got)
	}
	_, got = do(t, srv, http.MethodGet, "/api/recordings/"+id, "")
	after := decode[written](t, got)
	if len(after.Steps) != 3 || after.DraftVersion != 2 || len(after.Written) != 2 || after.Written[1].Op.Step != "set-notes" ||
		after.Steps[2].Guide != "Check the search finds the account." {
		t.Errorf("the recording once written: %s", got)
	}
	lz.mu.Lock()
	asked := lz.asked[0]
	lz.mu.Unlock()
	rules, sent := asked[0].Content, asked[len(asked)-1].Content
	for _, want := range []string{"click-search", "set-account-name", `account_name = "Payroll USD"`, `~ textbox \"Account Name\": \"\" → \"Payroll USD\"`} {
		if !strings.Contains(sent, want) {
			t.Errorf("the agent was not sent %q:\n%s", want, sent)
		}
	}
	for _, want := range []string{`"merge"`, `"bind"`, `"check"`, `"restart"`, `"note"`, `"delete"`, "at most 30", "every row"} {
		if !strings.Contains(rules, want) {
			t.Errorf("the agent's rules lack %q:\n%s", want, rules)
		}
	}
	status, got = do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write/2/undo", "")
	if undone := decode[written](t, got); status != http.StatusOK || len(undone.Steps) != 4 || len(undone.Written) != 1 || undone.DraftVersion != 3 {
		t.Errorf("the delete undone: %d %s", status, got)
	}
	for _, n := range []string{"2", "9", "x"} {
		if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write/"+n+"/undo", ""); status != http.StatusBadRequest {
			t.Errorf("undo %s: %d %s", n, status, got)
		}
	}
	if _, log := do(t, srv, http.MethodGet, "/api/audit", ""); !strings.Contains(log, `"action":"recording.write","subject":"`+id+`","detail":"2 changes made, 1 refused"`) ||
		!strings.Contains(log, `"action":"recording.undo","subject":"`+id+`"`) {
		t.Errorf("the audit log: %s", log)
	}
}

// TestNothingSecretGoesToTheAgentThatWrites checks that neither a sealed
// column's sample value nor a value that looks like a key, typed while
// recording, is in what the agent is sent: not in the steps' words, the
// sample row or the evidence; nor the sealed value where a page shows it
// untyped, in its address, an element's id, or the id and row of the
// label pressed for it.
func TestNothingSecretGoesToTheAgentThatWrites(t *testing.T) {
	for what, events := range map[string][]protocol.Event{"typed": evidencedEvents(), "aside": sealedAsideEvents()} {
		lz := startDrafting(t, "[]")
		c := startRecordingCommHeadWith(t, events)
		srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
		t.Cleanup(srv.Close)
		id := recordedBankOn(t, srv, c)
		do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
		recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
		if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write", body(t, map[string]string{"model": "openai:gpt-5.5"})); status != http.StatusOK {
			t.Fatalf("%s: the write: %d %s", what, status, got)
		}
		lz.mu.Lock()
		for _, m := range lz.asked[0] {
			if strings.Contains(m.Content, "4410003") || strings.Contains(m.Content, pastedKey) {
				t.Errorf("%s: a secret was sent to the agent:\n%s", what, m.Content)
			}
		}
		if sent := lz.asked[0][len(lz.asked[0])-1].Content; !strings.Contains(sent, "account_number") || what == "typed" && !strings.Contains(sent, "Account Number") {
			t.Errorf("%s: the sealed column was not named by its reference:\n%s", what, sent)
		}
		lz.mu.Unlock()
	}
}

// TestAWriteNeedsAModelADraftAndItsKey checks that a write names its model,
// that a Console with no key for it says how to give it one, 503, and that
// an answer with no list the Console can read is the model's failure, 502,
// saying how it begins and changing nothing.
func TestAWriteNeedsAModelADraftAndItsKey(t *testing.T) {
	lz := startDrafting(t, "I would rather not say.")
	c := startRecordingCommHeadWith(t, evidencedEvents())
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	id := recordedBankOn(t, srv, c)
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write", `{}`); status != http.StatusBadRequest {
		t.Errorf("no agent: %d %s", status, got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/write", body(t, map[string]string{"model": "openai:gpt-5.5"})); status != http.StatusBadGateway || !strings.Contains(got, `it begins \"I would rather not say.\"`) {
		t.Errorf("an answer with no list: %d %s; want 502 quoting how it begins", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/recordings/"+id, ""); decode[written](t, got).DraftVersion != 1 {
		t.Errorf("an unreadable answer changed the draft: %s", got)
	}
	c2 := startRecordingCommHeadWith(t, evidencedEvents())
	bare := startConsole(t, "")
	id2 := recordedBankOn(t, bare, c2)
	do(t, bare, http.MethodPost, "/api/recordings/"+id2+"/stop", "")
	if status, got := do(t, bare, http.MethodPost, "/api/recordings/"+id2+"/write", body(t, map[string]string{"model": "openai:gpt-5.5"})); status != http.StatusServiceUnavailable {
		t.Errorf("with no key: %d %s", status, got)
	}
}
