// Tests for the Console's speech route: a clip a person spoke turned into
// its words, against a pretend speech service, and a Console with no
// speech key.

package console

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/open-gitagent/openskydive/internal/speech"
)

// pretendSpeech answers a clip sent with the key k with what was said in
// it, taken to be the clip's own bytes, with the language it was told in
// brackets after them, and 401 to any other key.
func pretendSpeech(t *testing.T, k string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); key != k {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Incorrect API key provided: " + key}})
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(f)
		text := string(b)
		if told := r.FormValue("language"); told != "" {
			text += " (" + told + ")"
		}
		json.NewEncoder(w).Encode(map[string]string{"text": text})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestASpokenClipIsTurnedIntoText checks POST /api/speech: the words of
// the clip; a clip that is no sound, or none at all, as 400; the speech
// service's refusal as 502, with its reason and never the key; and, on a
// Console with no speech key, 503 saying how to give it one.
func TestASpokenClipIsTurnedIntoText(t *testing.T) {
	sp := pretendSpeech(t, "sp-k3y")
	// "c3RvcCB0aGVyZQ==" is "stop there" in base64, as JSON carries bytes.
	const clip = `{"kind":"audio/webm;codecs=opus","clip":"c3RvcCB0aGVyZQ=="}`
	for _, c := range []struct {
		why    string
		client *speech.Client
		body   string
		status int
		want   string
	}{
		{"a clip", speech.New(sp.URL, "sp-k3y"), clip, http.StatusOK, `{"text":"stop there"}`},
		{"a clip with the person's language", speech.New(sp.URL, "sp-k3y"), `{"kind":"audio/wav","clip":"c3RvcCB0aGVyZQ==","language":"en-IN"}`, http.StatusOK, `{"text":"stop there (en)"}`},
		{"a clip with no language a service takes", speech.New(sp.URL, "sp-k3y"), `{"kind":"audio/wav","clip":"c3RvcCB0aGVyZQ==","language":"x1; y"}`, http.StatusOK, `{"text":"stop there"}`},
		{"a clip that is no sound", speech.New(sp.URL, "sp-k3y"), `{"kind":"text/plain","clip":"c3RvcCB0aGVyZQ=="}`, http.StatusBadRequest, "not a sound the speech service reads"},
		{"no clip", speech.New(sp.URL, "sp-k3y"), `{"kind":"audio/webm","clip":""}`, http.StatusBadRequest, "the clip is empty"},
		{"a key the service refuses", speech.New(sp.URL, "old-k3y"), clip, http.StatusBadGateway, "the answer was 401 Unauthorized: Incorrect API key provided"},
		{"no key", nil, clip, http.StatusServiceUnavailable, "the Console has no speech key: set CONSOLE_OPENAI_KEY"},
	} {
		p := testParts(t, nil)
		p.models.speech = c.client
		srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
		status, body := do(t, srv, http.MethodPost, "/api/speech", c.body)
		srv.Close()
		if status != c.status || !strings.Contains(body, c.want) || strings.Contains(body, "k3y") {
			t.Errorf("%s: %d %s", c.why, status, body)
		}
	}
}
