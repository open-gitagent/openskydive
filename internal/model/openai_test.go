// Tests for the OpenAI connector, against a pretend service: its models
// listed, a completion asked of one, and its refusals.

package model

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// pretendOpenAI answers the key k: its models at GET /v1/models, and at
// POST /v1/chat/completions a completion that says which model was asked.
// Any other key is refused as the service refuses one, repeating it.
func pretendOpenAI(t *testing.T, k string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case key != k:
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Incorrect API key provided: " + key + ".\nSee the docs."}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			io.WriteString(w, `{"object":"list","data":[{"id":"gpt-5.5","owned_by":"openai"},{"id":"gpt-4.1","owned_by":"openai"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			var body struct {
				Model string `json:"model"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{"content": "asked " + body.Model}, "finish_reason": "stop"}},
				"usage":   map[string]int{"prompt_tokens": 12, "completion_tokens": 3}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestOpenAIsModelsAreListed checks Models on the OpenAI connector: each
// model by its id, in the order of their names, as a person picks one from
// a long list.
func TestOpenAIsModelsAreListed(t *testing.T) {
	srv := pretendOpenAI(t, "oa-k3y")
	got, err := OpenAI(srv.URL, "oa-k3y").Models(t.Context())
	if err != nil || len(got) != 2 || got[0] != (Listed{ID: "gpt-4.1", Name: "gpt-4.1"}) || got[1] != (Listed{ID: "gpt-5.5", Name: "gpt-5.5"}) {
		t.Errorf("got %+v, %v", got, err)
	}
}

// TestAnOpenAIModelIsAskedByName checks Complete on the OpenAI connector:
// the model is asked at the service's own path, and its words and usage
// come back.
func TestAnOpenAIModelIsAskedByName(t *testing.T) {
	srv := pretendOpenAI(t, "oa-k3y")
	reply, err := OpenAI(srv.URL, "oa-k3y").Complete(t.Context(), "gpt-5.5", []Message{{Role: "user", Content: "hello"}})
	if err != nil || reply.Text != "asked gpt-5.5" || reply.Usage != (Usage{In: 12, Out: 3, Known: true}) {
		t.Errorf("got %+v, %v", reply, err)
	}
}

// TestOpenAIsRefusalSaysWhyWithoutTheKey checks a key the service refuses:
// the error names the call, the status and the first line of the service's
// reason, with the key hidden where the service repeats it.
func TestOpenAIsRefusalSaysWhyWithoutTheKey(t *testing.T) {
	srv := pretendOpenAI(t, "oa-k3y")
	c := OpenAI(srv.URL, "old-k3y")
	_, err := c.Complete(t.Context(), "gpt-5.5", []Message{{Role: "user", Content: "hello"}})
	if want := "ask OpenAI's model gpt-5.5: the answer was 401 Unauthorized: Incorrect API key provided: ⟪the OpenAI key⟫."; err == nil || err.Error() != want {
		t.Errorf("complete: got %v, want %s", err, want)
	}
	_, err = c.Models(t.Context())
	if want := "list OpenAI's models: the answer was 401 Unauthorized: Incorrect API key provided: ⟪the OpenAI key⟫."; err == nil || err.Error() != want {
		t.Errorf("models: got %v, want %s", err, want)
	}
}

// TestAConnectorIsFoundByItsName checks For: a client for each connector's
// name, and none for a name that is no connector.
func TestAConnectorIsFoundByItsName(t *testing.T) {
	for name, want := range map[string]bool{"openai": true, "lyzr": true, "anthropic": true, "": false, "OpenAI": false, "other": false} {
		if c, ok := For(name, "https://service.example", "k"); ok != want || (c != nil) != want {
			t.Errorf("%q: %v", name, ok)
		}
	}
}

// TestAQuickClientAsksAGPT5ModelNotToReason checks Quick on the OpenAI
// connector: a GPT-5 model is asked with its hidden reasoning off, which
// answers a step in a second or two, and another model, which has no
// such setting, is asked as before.
func TestAQuickClientAsksAGPT5ModelNotToReason(t *testing.T) {
	var asked []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, body)
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)
	quick := OpenAI(srv.URL, "oa-k3y").Quick()
	for _, name := range []string{"gpt-5.5", "gpt-4.1"} {
		if _, err := quick.Converse(t.Context(), name, []Message{{Role: "user", Content: "hello"}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := OpenAI(srv.URL, "oa-k3y").Converse(t.Context(), "gpt-5.5", []Message{{Role: "user", Content: "hello"}}, nil); err != nil {
		t.Fatal(err)
	}
	if asked[0]["reasoning_effort"] != "none" || asked[1]["reasoning_effort"] != nil || asked[2]["reasoning_effort"] != nil {
		t.Errorf("asked with %v, %v and %v", asked[0]["reasoning_effort"], asked[1]["reasoning_effort"], asked[2]["reasoning_effort"])
	}
}
