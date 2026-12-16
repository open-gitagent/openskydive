// Tests for the Setup screen's routes: which model services the Console
// has a key for, and a key a person enters there.

package console

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// pretendKeyed is a model service that lists one model for the key
// "g00d-k3y" and refuses any other, repeating it, as the real ones do.
func pretendKeyed(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + r.Header.Get("x-api-key")
		if key != "g00d-k3y" {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Incorrect API key provided: " + key}})
			return
		}
		io.WriteString(w, `{"data":[{"id":"m-1","display_name":"M 1"}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestAKeyEnteredIsCheckedKeptAndUsedAtOnce checks PUT
// /api/setup/keys/{id}. A key the service takes is kept in the key file,
// which only its owner reads, under the name Comm Head's vault reads it
// by, beside the keys already there, and the Console lists that service's
// models with it from then on. A key the service refuses is not kept, and
// the answer says why without the key.
func TestAKeyEnteredIsCheckedKeptAndUsedAtOnce(t *testing.T) {
	svc := pretendKeyed(t)
	file := filepath.Join(t.TempDir(), "keys.json")
	os.WriteFile(file, []byte(`{"other-secret":"kept"}`), 0o600)
	p := testParts(t, nil)
	p.entered = &entered{file: file, urls: map[string]string{"openai": svc.URL, "anthropic": svc.URL}}
	srv := httptest.NewServer(routes(p, "", fstest.MapFS{}))
	defer srv.Close()

	if status, body := do(t, srv, http.MethodGet, "/api/setup", ""); status != http.StatusOK || body != `{"enter":true,"keys":{"anthropic":false,"openai":false}}`+"\n" {
		t.Errorf("before: %d %s", status, body)
	}
	status, body := do(t, srv, http.MethodPut, "/api/setup/keys/openai", `{"key":"old-k3y"}`)
	if status != http.StatusBadRequest || !strings.Contains(body, "401 Unauthorized") || strings.Contains(body, "k3y") {
		t.Errorf("a key refused: %d %s", status, body)
	}
	status, body = do(t, srv, http.MethodPut, "/api/setup/keys/anthropic", `{"key":" g00d-k3y\n"}`)
	if status != http.StatusOK || body != `{"enter":true,"keys":{"anthropic":true,"openai":false}}`+"\n" {
		t.Errorf("a key taken: %d %s", status, body)
	}
	kept, _ := os.ReadFile(file)
	if string(kept) != `{"anthropic-api-key":"g00d-k3y","other-secret":"kept"}` {
		t.Errorf("the key file: %s", kept)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Errorf("the key file's mode: %v, %v", info.Mode(), err)
	}
	if status, body := do(t, srv, http.MethodGet, "/api/models", ""); status != http.StatusOK || !strings.Contains(body, `"connector":"anthropic","models":[{"id":"m-1","name":"M 1"`) {
		t.Errorf("models after: %d %s", status, body)
	}
	for body, want := range map[string]string{`{"key":""}`: "the key is empty", `{"key":"two words"}`: "a key holds no space"} {
		if status, got := do(t, srv, http.MethodPut, "/api/setup/keys/openai", body); status != http.StatusBadRequest || !strings.Contains(got, want) {
			t.Errorf("%s: %d %s", body, status, got)
		}
	}
	if status, body := do(t, srv, http.MethodPut, "/api/setup/keys/other", `{"key":"g00d-k3y"}`); status != http.StatusBadRequest || !strings.Contains(body, "anthropic and openai") {
		t.Errorf("a connector not entered here: %d %s", status, body)
	}
}

// TestAConsoleWithNoKeyFileTakesNoKey checks a Console whose keys come
// from its settings alone: the Setup screen is told keys are not entered
// here, and a key sent is refused, saying which setting gives the file.
func TestAConsoleWithNoKeyFileTakesNoKey(t *testing.T) {
	srv := startConsole(t, "")
	if status, body := do(t, srv, http.MethodGet, "/api/setup", ""); status != http.StatusOK || body != `{"enter":false,"keys":{"anthropic":false,"openai":false}}`+"\n" {
		t.Errorf("setup: %d %s", status, body)
	}
	if status, body := do(t, srv, http.MethodPut, "/api/setup/keys/openai", `{"key":"g00d-k3y"}`); status != http.StatusConflict || !strings.Contains(body, "CONSOLE_KEYS_FILE") {
		t.Errorf("a key sent: %d %s", status, body)
	}
}

// TestKeysEnteredBeforeAreReadAtStart checks keysFrom: the keys in the
// key file win over the settings', as they are what the person entered
// last; no file changes nothing; a file that is not one stops the start.
func TestKeysEnteredBeforeAreReadAtStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "keys.json")
	cfg := Config{KeysFile: file, OpenAIKey: "from-settings", Addr: "127.0.0.1:1"}
	if got, err := keysFrom(cfg); err != nil || got.OpenAIKey != "from-settings" || got.AnthropicKey != "" {
		t.Errorf("no file: %+v, %v", got, err)
	}
	os.WriteFile(file, []byte(`{"openai-api-key":"entered","anthropic-api-key":"an"}`), 0o600)
	got, err := keysFrom(cfg)
	if err != nil || got.OpenAIKey != "entered" || got.AnthropicKey != "an" || got.Addr != "127.0.0.1:1" {
		t.Errorf("a file: %+v, %v", got, err)
	}
	os.WriteFile(file, []byte(`[]`), 0o600)
	if _, err := keysFrom(cfg); err == nil || !strings.Contains(err.Error(), "CONSOLE_KEYS_FILE") {
		t.Errorf("a file that is not one: %v", err)
	}
}
