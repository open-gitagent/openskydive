// Tests for the review agent: a stopped recording's draft read by a
// model, whose suggestions the Console keeps only when they are a delete
// of a step the recording has, or a note.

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

// TestADraftIsReviewedByAnAgent checks that a stopped recording's draft
// goes to the model named, with what the draft already finds wrong;
// that of its suggestions only a delete of a step the recording has, and a
// note, are answered, each with its step's place; and that one changing a
// value, which could be made up, or naming no step of it, is left out.
func TestADraftIsReviewedByAnAgent(t *testing.T) {
	lz := startDrafting(t, "```json\n["+
		`{"step":"click-create","kind":"delete","why":"Create is clicked before the search shows none."},`+
		`{"step":"click-search","kind":"note","why":"Check the search finds the account first."},`+
		`{"step":"set-account-name","kind":"value","value":"Payroll","why":"a better value"},`+
		`{"step":"no-such-step","kind":"delete","why":"gone"}`+
		"]\n```")
	c := startRecordingCommHead(t)
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return len(r.Steps) == 2 })
	if status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/review", body(t, map[string]string{"model": "openai:gpt-5.5"})); status != http.StatusBadRequest {
		t.Errorf("a review while recording answered %d: %s", status, got)
	}
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/review", body(t, map[string]string{"model": "openai:gpt-5.5"}))
	var r struct {
		Suggestions []struct {
			Step  string `json:"step"`
			At    int    `json:"at"`
			Kind  string `json:"kind"`
			Why   string `json:"why"`
			Value string `json:"value"`
		} `json:"suggestions"`
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil || status != http.StatusOK || len(r.Suggestions) != 2 ||
		r.Suggestions[0].Kind != "delete" || r.Suggestions[0].Step != "click-create" || r.Suggestions[0].At != 2 ||
		r.Suggestions[1].Kind != "note" || r.Suggestions[1].At != 1 {
		t.Fatalf("the review: %d %s", status, got)
	}
	asked := lz.asked[0]
	if asked[0].Role != "system" || !strings.Contains(asked[len(asked)-1].Content, "click-create") || !strings.Contains(asked[len(asked)-1].Content, "matched 2 elements") {
		t.Errorf("the agent was asked %+v", asked)
	}
}

// reviewOf records a recording on a pretend Comm Head whose actions are
// events, stops it, and has the pretend model service answering answer review its
// draft; it returns the review's status and body and what the model was asked.
func reviewOf(t *testing.T, events []protocol.Event, answer string) (int, string, string) {
	t.Helper()
	lz := startDrafting(t, answer)
	c := startRecordingCommHeadWith(t, events)
	srv := httptest.NewServer(routes(testParts(t, models{"openai": model.OpenAI(lz.srv.URL, "acct-k3y")}), "", fstest.MapFS{}))
	t.Cleanup(srv.Close)
	pc := add(t, srv, body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL}))
	_, got := do(t, srv, http.MethodPost, "/api/recordings", body(t, map[string]any{"computer": pc.ID, "name": "Bank accounts"}))
	id := decode[liveRecordingAnswer](t, got).ID
	do(t, srv, http.MethodPost, "/api/recordings/"+id+"/stop", "")
	recordingUntil(t, srv, id, func(r liveRecordingAnswer) bool { return r.Draft != nil })
	status, got := do(t, srv, http.MethodPost, "/api/recordings/"+id+"/review", body(t, map[string]string{"model": "openai:gpt-5.5"}))
	lz.mu.Lock()
	defer lz.mu.Unlock()
	asked := ""
	if len(lz.asked) > 0 {
		asked = lz.asked[0][len(lz.asked[0])-1].Content
	}
	return status, got, asked
}

// TestAReviewsAnswerIsReadWhateverItsWords checks that the agent's list is
// found among words holding brackets of their own; that an answer with no
// list that can be read is the model's failure, 502, never "nothing found"; and
// that at most ten suggestions are kept.
func TestAReviewsAnswerIsReadWhateverItsWords(t *testing.T) {
	status, got, _ := reviewOf(t, recordedEvents(),
		`Steps [3] and [5] look fine. [{"step":"click-search","kind":"note","why":"Check the search finds it [first]."}] That is all [end].`)
	if status != http.StatusOK || !strings.Contains(got, `"step":"click-search"`) {
		t.Errorf("a list among bracketed words: %d %s", status, got)
	}
	if status, got, _ := reviewOf(t, recordedEvents(), "I could not read the workflow [sorry]."); status != http.StatusBadGateway {
		t.Errorf("an answer with no list: %d %s", status, got)
	}
	many := "[" + strings.Repeat(`{"step":"click-search","kind":"note","why":"Look again."},`, 12) + `{"step":"click-search","kind":"note","why":"Last."}]`
	if status, got, _ := reviewOf(t, recordedEvents(), many); status != http.StatusOK || strings.Count(got, `"kind":"note"`) != 10 {
		t.Errorf("thirteen notes: %d %s; want ten kept", status, got)
	}
}

// TestAReviewsAnswerIsReadInTheShapesAModelGives checks that the list is
// read as a real model answers it: in a code fence under a key of an
// object, as a string escaped inside an object, after an empty list its
// words mention, and with an item that is no suggestion left out; that
// the agent is told the exact shape to answer; and that an answer none of
// whose items can be read says what was wrong.
func TestAReviewsAnswerIsReadInTheShapesAModelGives(t *testing.T) {
	note := `{"step":"click-search","kind":"note","why":"Check it."}`
	escaped, _ := json.Marshal("[" + note + "]")
	for _, answer := range []string{
		"```json\n{\"suggestions\": [" + note + "]}\n```",
		`{"response": ` + string(escaped) + `}`,
		"Normally I would answer [] here, but:\n[" + note + "]",
		`[{"step": 7, "kind": "note", "why": "A number for an id."}, ` + note + `]`,
	} {
		status, got, _ := reviewOf(t, recordedEvents(), answer)
		if status != http.StatusOK || !strings.Contains(got, `"step":"click-search"`) || strings.Contains(got, "A number") {
			t.Errorf("answer %s: %d %s", answer, status, got)
		}
	}
	status, got, _ := reviewOf(t, recordedEvents(), `[{"step": 7, "kind": "note", "why": "A number for an id."}]`)
	if status != http.StatusBadGateway || !strings.Contains(got, "item 1") || !strings.Contains(got, "step") {
		t.Errorf("a list of no suggestion: %d %s; want 502 naming the item and the field", status, got)
	}
	status, got, _ = reviewOf(t, recordedEvents(), "Everything looks fine to me.")
	if status != http.StatusBadGateway || !strings.Contains(got, "Everything looks fine") {
		t.Errorf("an answer with no list: %d %s; want 502 quoting how it begins", status, got)
	}
	if !strings.Contains(reviewRules, "starting with [ and ending with ]") {
		t.Errorf("the review agent is not told the exact shape of its answer:\n%s", reviewRules)
	}
}

// TestAValueThatLooksSecretIsNotSentForReview checks that a value typed
// into a field the screen did not mark as a password, which looks like a
// key, is put in the draft sent to the review agent as a mark, not as
// itself.
func TestAValueThatLooksSecretIsNotSentForReview(t *testing.T) {
	key := "sk-live-4f9a8b7c6d5e4f3a2b1c"
	events := recordedEvents()
	events[0].Captured.Value = key
	_, _, asked := reviewOf(t, events, "[]")
	if asked == "" || strings.Contains(asked, key) || !strings.Contains(asked, "Account Name") {
		t.Errorf("the review agent was asked:\n%s", asked)
	}
}

// TestEverySecretInTheReviewTextIsHidden checks that what is sent to the
// review agent has every value that looks secret hidden wherever it is: on
// a line of its own, as YAML writes a long value, inside a sentence, and
// as a card number split by spaces, not only after a "key: ".
func TestEverySecretInTheReviewTextIsHidden(t *testing.T) {
	text := "The workflow:\nsteps:\n- id: set-notes\n  set:\n    value: |-\n      first line\n      sk-live-4f9a8b7c6d5e4f3a2b1c\n" +
		"What its own checks found already:\n- set-card: the card 4111 1111 1111 1111 was typed where a name goes\n"
	got := unsecret(text)
	for _, secret := range []string{"sk-live-4f9a8b7c6d5e4f3a2b1c", "4111 1111 1111 1111"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q was sent:\n%s", secret, got)
		}
	}
	if !strings.Contains(got, "first line") || !strings.Contains(got, "was typed where a name goes") {
		t.Errorf("more than the secrets was hidden:\n%s", got)
	}
}
