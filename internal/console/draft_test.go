// Tests for POST /api/workflows/draft against a pretend model service: a workflow
// file drafted from a person's description, read by the format before it
// is answered.

package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// drafting is a pretend model service whose model answers each completion with the
// next of its answers, and keeps what it was asked.
type drafting struct {
	srv     *httptest.Server
	mu      sync.Mutex
	answers []string
	asked   [][]model.Message
}

// startDrafting starts a pretend model service that gives answers in turn.
func startDrafting(t *testing.T, answers ...string) *drafting {
	t.Helper()
	d := &drafting{answers: answers}
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []model.Message `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		d.mu.Lock()
		d.asked = append(d.asked, in.Messages)
		text := d.answers[min(len(d.asked), len(d.answers))-1]
		d.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}, "finish_reason": "stop"}}})
	}))
	t.Cleanup(d.srv.Close)
	return d
}

// notesDraft is a workflow a model might write, in a code fence, as models
// do.
const notesDraft = "Here is the workflow.\n```yaml\nname: Save a note\nsystem: windows\nsteps:\n" +
	"  - {id: open, action: Open Notes., open: {app: Notes}}\n" +
	"  - {id: save, action: Save it., click: {window: Notes, role: button, name: Save}}\n```\n"

// TestAWorkflowIsDraftedFromADescription checks that a description goes to
// the model named, with the format's own example and the system to
// write for; that the file comes back out of its code fence, read by the
// format, with no problem; that a draft the format refuses is sent back
// once with its problems, and the better one answered; and that a draft
// still refused is answered with its problems, for the person to fix.
func TestAWorkflowIsDraftedFromADescription(t *testing.T) {
	lz := startDrafting(t, notesDraft)
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ask := body(t, map[string]string{"description": "Open Notes and press Save.", "system": "windows", "model": "openai:gpt-5.5"})
	status, got := do(t, srv, http.MethodPost, "/api/workflows/draft", ask)
	if status != http.StatusOK {
		t.Fatalf("answered %d %s", status, got)
	}
	d := decode[struct {
		File     string   `json:"file"`
		Problems []string `json:"problems"`
	}](t, got)
	if w, err := workflows.Parse([]byte(d.File)); err != nil || w.Name != "Save a note" || len(d.Problems) != 0 || strings.Contains(d.File, "```") {
		t.Errorf("the draft: %v, problems %q:\n%s", err, d.Problems, d.File)
	}
	first := lz.asked[0]
	if len(lz.asked) != 1 || first[0].Role != "system" || !strings.Contains(first[0].Content, "for_each") ||
		!strings.Contains(first[len(first)-1].Content, "Open Notes and press Save.") || !strings.Contains(first[len(first)-1].Content, "windows") {
		t.Errorf("the agent was asked %+v", lz.asked)
	}

	// A draft the format refuses, then a better one.
	lz = startDrafting(t, "name: Save a note\nsystem: windows\nsteps:\n  - {id: save, click: {window: Notes, role: button, name: Save}}\n", notesDraft)
	srv2 := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv2.Close)
	status, got = do(t, srv2, http.MethodPost, "/api/workflows/draft", ask)
	if status != http.StatusOK || !strings.Contains(got, "Save a note") || !strings.Contains(got, `"problems":[]`) {
		t.Errorf("after one refusal: %d %s", status, got)
	}
	if again := lz.asked[len(lz.asked)-1]; len(lz.asked) != 2 || !strings.Contains(again[len(again)-1].Content, "action") {
		t.Errorf("the second ask did not carry the format's problems: %+v", lz.asked)
	}

	// A draft still refused comes back with its problems.
	lz = startDrafting(t, "name: x\nsteps: [}")
	srv3 := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv3.Close)
	status, got = do(t, srv3, http.MethodPost, "/api/workflows/draft", ask)
	if status != http.StatusOK || strings.Contains(got, `"problems":[]`) || !strings.Contains(got, `"file":"name: x`) {
		t.Errorf("a draft still refused: %d %s", status, got)
	}
}

// TestADraftIsToldTheScreensWordsAndOffersTheTargetCheck checks that the
// agent drafting is told the roles a read gives elements, a document's
// editing area among them, and not to make rows of a value given once,
// as today's date; and that the draft comes with how to check its targets
// on a computer before it plays, as they are guesses.
func TestADraftIsToldTheScreensWordsAndOffersTheTargetCheck(t *testing.T) {
	lz := startDrafting(t, notesDraft)
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	ask := body(t, map[string]string{"description": "Type today's date in Notepad.", "system": "windows", "model": "openai:gpt-5.5"})
	status, got := do(t, srv, http.MethodPost, "/api/workflows/draft", ask)
	if status != http.StatusOK {
		t.Fatalf("answered %d %s", status, got)
	}
	rules := lz.asked[0][0].Content
	for _, want := range []string{`document "Text editor"`, "combobox", "menuitem", "cell", "today's date", "inputs."} {
		if !strings.Contains(rules, want) {
			t.Errorf("the agent is not told %q:\n%s", want, rules)
		}
	}
	if check := decode[struct {
		Check string `json:"check"`
	}](t, got).Check; !strings.Contains(check, "Check the targets") {
		t.Errorf("the draft offers no target check: %s", got)
	}
}

// TestADraftNeedsADescriptionAModelAndItsKey checks that a draft with no
// description, no model, a model not named as a connector and a name, one
// of a connector the Console does not call, or another system is refused;
// that a description is limited in characters, not bytes; and that a
// Console with no key for the model's service says which setting gives
// it one.
func TestADraftNeedsADescriptionAModelAndItsKey(t *testing.T) {
	lz := startDrafting(t, notesDraft)
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	for name, b := range map[string]map[string]string{
		"no description":                        {"description": " ", "system": "windows", "model": "openai:gpt-5.5"},
		"no model":                              {"description": "Open Notes.", "system": "windows"},
		"no connector":                          {"description": "Open Notes.", "system": "windows", "model": "gpt-5.5"},
		"a connector the Console does not call": {"description": "Open Notes.", "system": "windows", "model": "openrouter:meta/llama-4"},
		"another system":                        {"description": "Open Notes.", "system": "amiga", "model": "openai:gpt-5.5"},
	} {
		if status, got := do(t, srv, http.MethodPost, "/api/workflows/draft", body(t, b)); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
	long := map[string]string{"system": "windows", "model": "openai:gpt-5.5", "description": strings.Repeat("खाता", 1000)} // 4,000 characters, 12,000 bytes
	if status, got := do(t, srv, http.MethodPost, "/api/workflows/draft", body(t, long)); status != http.StatusOK {
		t.Errorf("4,000 characters of Hindi: %d %s", status, got)
	}
	long["description"] = strings.Repeat("a", 8001)
	if status, got := do(t, srv, http.MethodPost, "/api/workflows/draft", body(t, long)); status != http.StatusBadRequest {
		t.Errorf("8,001 characters: %d %s", status, got)
	}
	bare := httptest.NewServer(routes(testParts(t, nil), "", fstest.MapFS{}))
	t.Cleanup(bare.Close)
	ask := body(t, map[string]string{"description": "Open Notes.", "system": "windows", "model": "openai:gpt-5.5"})
	if status, got := do(t, bare, http.MethodPost, "/api/workflows/draft", ask); status != http.StatusServiceUnavailable || !strings.Contains(got, "set CONSOLE_OPENAI_KEY") {
		t.Errorf("with no key: %d %s", status, got)
	}
}
