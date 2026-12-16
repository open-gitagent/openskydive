// Tests for the Console's model services: what each connector offers,
// listed against a pretend service, one that refuses its key, and a
// Console with no key.

package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/open-gitagent/openskydive/internal/model"
)

// pretendServices answers as both model services do, to the key k: GET
// /v1/models with one model, as OpenAI does, and GET /v3/agents/ with one
// agent, as Lyzr does; and 401 to any other key.
func pretendServices(t *testing.T, k string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer "+k:
			json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "gpt-5.5"}}})
		case r.URL.Path == "/v3/agents/" && r.Header.Get("x-api-key") == k:
			json.NewEncoder(w).Encode([]map[string]string{{"_id": "agent-1", "name": "Operator", "description": "Works apps.", "model": "gpt-4.1"}})
		default:
			http.Error(w, `{"error":{"message":"Invalid API key"}}`, http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestWhatEachModelServiceOffersIsListed checks GET /api/models: each
// connector the Console has a key for, with what its service offers; a
// service that refuses the key says why in its place, without the key,
// while the other is still listed; and a Console with no key answers 503,
// saying how to give it one.
func TestWhatEachModelServiceOffersIsListed(t *testing.T) {
	svc := pretendServices(t, "acct-k3y")
	const agent = `{"connector":"lyzr","models":[{"id":"agent-1","name":"Operator","description":"Works apps.","model":"gpt-4.1"}]}`
	for _, c := range []struct {
		why    string
		m      models
		status int
		want   []string
	}{
		{"keys both take", models{"openai": model.OpenAI(svc.URL, "acct-k3y"), "lyzr": model.Lyzr(svc.URL, "acct-k3y")}, http.StatusOK,
			[]string{"[" + agent + `,{"connector":"openai","models":[{"id":"gpt-5.5","name":"gpt-5.5","description":"","model":""}]}]`}},
		{"a key one refuses", models{"openai": model.OpenAI(svc.URL, "old-k3y"), "lyzr": model.Lyzr(svc.URL, "acct-k3y")}, http.StatusOK,
			[]string{agent, `{"connector":"openai","models":[],"problem":"list OpenAI's models: the answer was 401 Unauthorized: Invalid API key"}`}},
		{"no key", nil, http.StatusServiceUnavailable, []string{"the Console has no key for the model service: set one of CONSOLE_ANTHROPIC_KEY, CONSOLE_LYZR_KEY, CONSOLE_OPENAI_KEY"}},
	} {
		srv := httptest.NewServer(routes(testParts(t, c.m), "", fstest.MapFS{}))
		status, body := do(t, srv, http.MethodGet, "/api/models", "")
		srv.Close()
		if status != c.status || strings.Contains(body, "k3y") {
			t.Errorf("%s: %d %s", c.why, status, body)
		}
		for _, want := range c.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %s\nwant in it: %s", c.why, body, want)
			}
		}
	}
}
