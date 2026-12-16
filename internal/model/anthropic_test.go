// Tests for the Anthropic connector, against a pretend service: its models
// listed, a conversation with tools and pictures sent as its Messages API
// reads one, and the answers that are none.

package model

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// pretendAnthropic answers the key k as the service does: its models at
// GET /v1/models, and at POST /v1/messages the answer given, keeping what
// was asked in asked. A call with another key, or with no API version, is
// refused, the key repeated.
func pretendAnthropic(t *testing.T, k, answer string, asked *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("x-api-key")
		switch {
		case key != k || r.Header.Get("anthropic-version") == "":
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": "authentication_error", "message": "invalid x-api-key " + key}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models" && r.URL.Query().Get("limit") == "1000":
			io.WriteString(w, `{"data":[{"type":"model","id":"claude-opus-5-5","display_name":"Claude Opus 5.5"},{"type":"model","id":"claude-haiku-5-5","display_name":"Claude Haiku 5.5"}],"has_more":false}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
			if asked != nil {
				json.NewDecoder(r.Body).Decode(asked)
			}
			io.WriteString(w, answer)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestAnthropicsModelsAreListed checks Models on the Anthropic connector:
// each model by its id and the name the service shows for it, in the
// service's order, which is the newest first.
func TestAnthropicsModelsAreListed(t *testing.T) {
	srv := pretendAnthropic(t, "an-k3y", "", nil)
	got, err := Anthropic(srv.URL, "an-k3y").Models(t.Context())
	want := []Listed{{ID: "claude-opus-5-5", Name: "Claude Opus 5.5"}, {ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

// TestAConversationIsSentAsAnthropicReadsOne checks Converse on the
// Anthropic connector. The instructions go beside the messages; a call the
// model made and the tools' answers to it are blocks of an assistant's and
// a user's message; the answers and the picture after them are one user's
// message, as two in a row are not taken. Of the answer, the text and the
// calls come back, and the model's thinking is left out.
func TestAConversationIsSentAsAnthropicReadsOne(t *testing.T) {
	var asked map[string]any
	srv := pretendAnthropic(t, "an-k3y", `{"content":[
		{"type":"thinking","thinking":"","signature":"s1g"},
		{"type":"text","text":"Pressing it."},
		{"type":"tool_use","id":"toolu_2","name":"press","input":{"element":"e7"}}],
		"stop_reason":"tool_use","usage":{"input_tokens":40,"output_tokens":9}}`, &asked)
	reply, err := Anthropic(srv.URL, "an-k3y").Converse(t.Context(), "claude-opus-5-5", []Message{
		{Role: "system", Content: "You drive a computer."},
		{Role: "user", Content: "Open the form."},
		{Role: "assistant", Content: "Looking.", Calls: []Call{{ID: "toolu_1", Name: "look", Arguments: `{"window":"w1"}`}, {ID: "toolu_0", Name: "list"}}},
		{Role: "tool", CallID: "toolu_1", Content: "a form"},
		{Role: "tool", CallID: "toolu_0", Content: "one window"},
		{Role: "user", Content: "The picture the tools gave last:", Images: []Image{{MediaType: "image/png", Data: "cGljdHVyZQ=="}}},
	}, []Tool{
		{Name: "look", Description: "Reads a window.", Parameters: json.RawMessage(`{"type":"object","properties":{"window":{"type":"string"}}}`)},
		{Name: "list", Description: "Lists the windows."},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := Reply{Text: "Pressing it.", Calls: []Call{{ID: "toolu_2", Name: "press", Arguments: `{"element":"e7"}`}}, Usage: Usage{In: 40, Out: 9, Known: true}}
	if !reflect.DeepEqual(reply, want) {
		t.Errorf("reply: got %+v, want %+v", reply, want)
	}
	var sent map[string]any
	json.Unmarshal([]byte(`{
		"model": "claude-opus-5-5",
		"max_tokens": 16000,
		"system": "You drive a computer.",
		"tools": [
			{"name": "look", "description": "Reads a window.", "input_schema": {"type":"object","properties":{"window":{"type":"string"}}}},
			{"name": "list", "description": "Lists the windows.", "input_schema": {"type":"object"}}],
		"messages": [
			{"role": "user", "content": [{"type": "text", "text": "Open the form."}]},
			{"role": "assistant", "content": [
				{"type": "text", "text": "Looking."},
				{"type": "tool_use", "id": "toolu_1", "name": "look", "input": {"window": "w1"}},
				{"type": "tool_use", "id": "toolu_0", "name": "list", "input": {}}]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "toolu_1", "content": "a form"},
				{"type": "tool_result", "tool_use_id": "toolu_0", "content": "one window"},
				{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "cGljdHVyZQ=="}},
				{"type": "text", "text": "The picture the tools gave last:"}]}]}`), &sent)
	if !reflect.DeepEqual(asked, sent) {
		got, _ := json.MarshalIndent(asked, "", " ")
		t.Errorf("asked:\n%s", got)
	}
}

// TestAnAnthropicAnswerThatIsNoneSaysWhy checks the answers Converse
// refuses: one the model declined, one cut off at its length limit, one
// with only thinking in it, and a key the service refuses, which is hidden
// where the service repeats it.
func TestAnAnthropicAnswerThatIsNoneSaysWhy(t *testing.T) {
	for answer, want := range map[string]string{
		`{"content":[],"stop_reason":"refusal"}`:                                                   "the model declined to answer",
		`{"content":[{"type":"text","text":"It was a d"}],"stop_reason":"max_tokens"}`:             "the answer was cut off at its length limit",
		`{"content":[{"type":"thinking","thinking":"","signature":"s"}],"stop_reason":"end_turn"}`: "the answer held no text",
	} {
		srv := pretendAnthropic(t, "an-k3y", answer, nil)
		_, err := Anthropic(srv.URL, "an-k3y").Complete(t.Context(), "claude-opus-5-5", []Message{{Role: "user", Content: "hello"}})
		if full := "ask Anthropic's model claude-opus-5-5: " + want; err == nil || err.Error() != full {
			t.Errorf("%s: got %v, want %s", answer, err, full)
		}
	}
	srv := pretendAnthropic(t, "an-k3y", "", nil)
	c := Anthropic(srv.URL, "old-k3y")
	_, err := c.Complete(t.Context(), "claude-opus-5-5", []Message{{Role: "user", Content: "hello"}})
	if want := "ask Anthropic's model claude-opus-5-5: the answer was 401 Unauthorized: invalid x-api-key ⟪the Anthropic key⟫"; err == nil || err.Error() != want {
		t.Errorf("complete: got %v, want %s", err, want)
	}
	_, err = c.Models(t.Context())
	if want := "list Anthropic's models: the answer was 401 Unauthorized: invalid x-api-key ⟪the Anthropic key⟫"; err == nil || err.Error() != want {
		t.Errorf("models: got %v, want %s", err, want)
	}
}
