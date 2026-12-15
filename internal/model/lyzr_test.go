// Tests for the Lyzr connector, against a pretend Lyzr that answers as Lyzr's
// documentation says it does.

package model_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/model"
)

// key is the account's key the pretend Lyzr takes.
const key = "lyzr-acct-k3y"

// pretendLyzr answers GET /v3/agents/ with the key in x-api-key, and POST
// /v4/chat/completions with it as a Bearer token, for the Studio agent
// "agent-1". usage is what a completion says it used; nil for nothing.
type pretendLyzr struct {
	usage map[string]int
	asked []map[string]any // each completion's body
}

// ServeHTTP answers one call as Lyzr would.
func (p *pretendLyzr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v3/agents/":
		if r.Header.Get("x-api-key") != key {
			http.Error(w, `{"detail":"Invalid API key"}`, http.StatusUnauthorized)
			return
		}
		// Lyzr answers a bare list, each agent's id in _id.
		json.NewEncoder(w).Encode([]map[string]string{
			{"_id": "agent-1", "name": "Operator", "description": "Works the finance apps.", "model": "gpt-4.1"},
			{"_id": "agent-2", "name": "Drafter", "description": "Drafts workflows.", "model": "gpt-4.1"},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/v4/chat/completions":
		var body map[string]any
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, `{"detail":"Invalid API key"}`, http.StatusUnauthorized)
			return
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "agent-1" {
			http.Error(w, `{"detail":"Agent not found"}`, http.StatusNotFound)
			return
		}
		p.asked = append(p.asked, body)
		reply := map[string]any{"id": "c1", "object": "chat.completion", "model": "agent-1",
			"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
				"message": map[string]string{"role": "assistant", "content": "steps:\n  - id: open"}}}}
		if p.usage != nil {
			reply["usage"] = p.usage
		}
		json.NewEncoder(w).Encode(reply)
	default:
		http.NotFound(w, r)
	}
}

// start starts p and returns a client of it with key k.
func start(t *testing.T, p *pretendLyzr, k string) *model.Client {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return model.Lyzr(srv.URL, k)
}

// TestAgentsListsTheStudioAgents checks that Agents gives the account's
// Studio agents, each with its id, name, description and model.
func TestAgentsListsTheStudioAgents(t *testing.T) {
	agents, err := start(t, &pretendLyzr{}, key).Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Listed{{ID: "agent-1", Name: "Operator", Description: "Works the finance apps.", Model: "gpt-4.1"},
		{ID: "agent-2", Name: "Drafter", Description: "Drafts workflows.", Model: "gpt-4.1"}}
	if !slices.Equal(agents, want) {
		t.Errorf("agents %+v", agents)
	}
}

// TestCompleteAsksTheStudioAgent checks that Complete asks the Studio agent
// named as the model, with the conversation as messages, and gives its
// reply's text and the tokens it used; and that a reply without usage, or
// with zeros in either count, says its usage is not known.
func TestCompleteAsksTheStudioAgent(t *testing.T) {
	p := &pretendLyzr{usage: map[string]int{"prompt_tokens": 120, "completion_tokens": 30, "total_tokens": 150}}
	reply, err := start(t, p, key).Complete(context.Background(), "agent-1", []model.Message{
		{Role: "system", Content: "Draft a workflow."}, {Role: "user", Content: "The recording: ..."}})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Text != "steps:\n  - id: open" || reply.Usage != (model.Usage{In: 120, Out: 30, Known: true}) {
		t.Errorf("reply %+v", reply)
	}
	sent, _ := json.Marshal(p.asked[0]["messages"])
	if string(sent) != `[{"content":"Draft a workflow.","role":"system"},{"content":"The recording: ...","role":"user"}]` {
		t.Errorf("messages sent %s", sent)
	}
	for _, usage := range []map[string]int{nil, {"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}, {"prompt_tokens": 5, "completion_tokens": 0}} {
		reply, err := start(t, &pretendLyzr{usage: usage}, key).Complete(context.Background(), "agent-1", []model.Message{{Role: "user", Content: "x"}})
		if err != nil || reply.Usage.Known {
			t.Errorf("usage %v: reply %+v, %v", usage, reply, err)
		}
	}
}

// TestAFailedCallSaysWhy checks that a key Lyzr refuses, an agent it does
// not know, and Lyzr not reached each say which call failed and why, on one
// line, never showing the key.
func TestAFailedCallSaysWhy(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for _, c := range []struct {
		why  string
		call func() error
		want string
	}{
		{"a key Lyzr refuses", func() error { _, err := start(t, &pretendLyzr{}, "old-k3y").Models(context.Background()); return err },
			"list Lyzr's agents: the answer was 401 Unauthorized: Invalid API key"},
		{"an agent Lyzr does not know", func() error {
			_, err := start(t, &pretendLyzr{}, key).Complete(context.Background(), "agent-9", []model.Message{{Role: "user", Content: "x"}})
			return err
		}, "ask Lyzr's agent agent-9: the answer was 404 Not Found: Agent not found"},
		{"Lyzr not reached", func() error {
			_, err := model.Lyzr(gone.URL, key).Models(context.Background())
			return err
		}, "list Lyzr's agents: reach Lyzr: "},
	} {
		err := c.call()
		if err == nil || !strings.HasPrefix(err.Error(), c.want) || strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "old-k3y") {
			t.Errorf("%s: %v, want %q", c.why, err, c.want)
		}
	}
}

// answering is a pretend Lyzr that answers every call with status and body.
func answering(t *testing.T, status int, body string) *model.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return model.Lyzr(srv.URL, key)
}

// TestAnAnswerThatIsNotOneSaysWhy checks the answers Lyzr may give that are
// not a list or a completion: each says what is wrong, on one short line,
// never the key, though a validation error repeats what was sent.
func TestAnAnswerThatIsNotOneSaysWhy(t *testing.T) {
	ask := func(c *model.Client) error {
		_, err := c.Complete(context.Background(), "agent-1", []model.Message{{Role: "user", Content: "x"}})
		return err
	}
	list := func(c *model.Client) error { _, err := c.Models(context.Background()); return err }
	for _, c := range []struct {
		why    string
		status int
		body   string
		call   func(*model.Client) error
		want   string
	}{
		{"no choices", 200, `{"choices":[]}`, ask, "ask Lyzr's agent agent-1: the answer held no completion"},
		{"no text", 200, `{"choices":[{"message":{"role":"assistant","content":null},"finish_reason":"tool_calls"}]}`, ask,
			"ask Lyzr's agent agent-1: the answer held no text"},
		{"empty text", 200, `{"choices":[{"message":{"role":"assistant","content":"  "},"finish_reason":"stop"}]}`, ask,
			"ask Lyzr's agent agent-1: the answer held no text"},
		{"cut at its length limit", 200, `{"choices":[{"message":{"content":"steps:"},"finish_reason":"length"}]}`, ask,
			"ask Lyzr's agent agent-1: the answer was cut off at its length limit"},
		{"a list in another shape", 200, `{"data":[]}`, list, "list Lyzr's agents: the answer held no list of agents"},
		{"a validation error repeating the key", 422,
			`{"detail":[{"loc":["header","x-api-key"],"msg":"Field required","type":"missing","input":"` + key + `"}]}`, list,
			"list Lyzr's agents: the answer was 422 Unprocessable Entity: header.x-api-key: Field required"},
		{"a page that is not JSON", 502, "<html>Bad gateway</html>\nmore", list,
			"list Lyzr's agents: the answer was 502 Bad Gateway: <html>Bad gateway</html>"},
		{"an empty error", 504, "", list, "list Lyzr's agents: the answer was 504 Gateway Timeout"},
		{"a long error", 500, strings.Repeat("x", 1<<20), list, "list Lyzr's agents: the answer was 500 Internal Server Error: " + strings.Repeat("x", 200) + "…"},
		{"an answer too big", 200, `[` + strings.Repeat(" ", 5<<20) + `]`, list, "list Lyzr's agents: the answer is over 4 MiB"},
	} {
		err := c.call(answering(t, c.status, c.body))
		if err == nil || err.Error() != c.want || strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v\nwant %s", c.why, err, c.want)
		}
	}
}

// TestTheKeyFollowsNoRedirect checks that a call Lyzr redirects elsewhere
// fails, and the key never reaches the other address.
func TestTheKeyFollowsNoRedirect(t *testing.T) {
	got := ""
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("x-api-key") + r.Header.Get("Authorization")
	}))
	defer elsewhere.Close()
	lz := httptest.NewServer(http.RedirectHandler(elsewhere.URL+"/v3/agents/", http.StatusTemporaryRedirect))
	defer lz.Close()
	_, err := model.Lyzr(lz.URL, key).Models(context.Background())
	if err == nil || got != "" {
		t.Errorf("err %v; the other address got %q", err, got)
	}
}

// TestConverseOffersToolsAndReadsTheCallsAsked checks that a turn with
// tools offers them as functions, sends the calls the model made and
// their results, and a picture as an image part of a user message, as
// Lyzr's Chat Completions read them; and that a reply asking for calls,
// with no text, gives the calls.
func TestConverseOffersToolsAndReadsTheCallsAsked(t *testing.T) {
	var asked map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || json.NewDecoder(r.Body).Decode(&asked) != nil {
			http.Error(w, `{"detail":"bad call"}`, http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "tool_calls",
			"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{
				"id": "call-2", "type": "function", "function": map[string]string{"name": "click", "arguments": `{"name":"Save"}`}}}}}},
			"usage": map[string]int{"prompt_tokens": 40, "completion_tokens": 7}})
	}))
	t.Cleanup(srv.Close)
	c := model.Lyzr(srv.URL, key)
	tools := []model.Tool{{Name: "click", Description: "Clicks an element.", Parameters: json.RawMessage(`{"type":"object"}`)}}
	messages := []model.Message{
		{Role: "system", Content: "You work the desktop."},
		{Role: "user", Content: "Click Save."},
		{Role: "assistant", Calls: []model.Call{{ID: "call-1", Name: "read_window", Arguments: `{}`}}},
		{Role: "tool", CallID: "call-1", Content: "button Save"},
		{Role: "user", Content: "The screen:", Images: []model.Image{{MediaType: "image/png", Data: "iVBOR"}}},
	}
	reply, err := c.Converse(context.Background(), "agent-1", messages, tools)
	if err != nil {
		t.Fatal(err)
	}
	if reply.Text != "" || len(reply.Calls) != 1 || reply.Calls[0] != (model.Call{ID: "call-2", Name: "click", Arguments: `{"name":"Save"}`}) || reply.Usage.In != 40 {
		t.Errorf("the reply: %+v", reply)
	}
	sent, _ := json.Marshal(asked)
	for _, want := range []string{
		`"tools":[{"function":{"description":"Clicks an element.","name":"click","parameters":{"type":"object"}},"type":"function"}]`,
		`"tool_calls":[{"function":{"arguments":"{}","name":"read_window"},"id":"call-1","type":"function"}]`,
		`{"content":"button Save","role":"tool","tool_call_id":"call-1"}`,
		`{"content":[{"text":"The screen:","type":"text"},{"image_url":{"url":"data:image/png;base64,iVBOR"},"type":"image_url"}],"role":"user"}`,
	} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("the call did not hold %s:\n%s", want, sent)
		}
	}
}
