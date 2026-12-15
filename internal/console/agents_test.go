// Tests for /api/agents: an agent definition saved in versions, bound to
// the model that runs it, and one that breaks a rule not saved.

package console

import (
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/agents"
)

// operatorFiles are the operator agent's files, as the repo keeps them.
func operatorFiles(t *testing.T) map[string]string {
	t.Helper()
	files, err := agents.Load(os.DirFS("../../agents/operator"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// agent is an agent definition's version as the Console answers it.
type agent struct {
	ID      string            `json:"id"`
	Version int               `json:"version"`
	Name    string            `json:"name"`
	Model   string            `json:"model"`
	Harness string            `json:"harness"`
	Files   map[string]string `json:"files"`
}

// TestAnAgentSaysWhichHarnessRunsIt checks that an agent saved with no
// harness runs in gitagent, one may ask for Comm Head's own loop and keeps it
// in its next version unless changed, one may ask for the live harness,
// and one naming a harness there is not is refused.
func TestAnAgentSaysWhichHarnessRunsIt(t *testing.T) {
	srv := startConsole(t, "")
	files := operatorFiles(t)
	_, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": files}))
	if a := decode[agent](t, got); a.Harness != "gitagent" {
		t.Errorf("saved with no harness: %s", got)
	}
	_, got = do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "harness": "own", "files": files}))
	own := decode[agent](t, got)
	if _, got := do(t, srv, http.MethodGet, "/api/agents/"+own.ID, ""); decode[agent](t, got).Harness != "own" {
		t.Errorf("read back: %s", got)
	}
	_, got = do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-realtime-2.1", "harness": "live", "files": files}))
	if a := decode[agent](t, got); a.Harness != "live" {
		t.Errorf("saved with the live harness: %s", got)
	}
	if status, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "harness": "codex", "files": files})); status != http.StatusBadRequest || !strings.Contains(got, "harness") {
		t.Errorf("an unknown harness: %d %s", status, got)
	}
}

// TestAnAgentIsSavedInVersions checks that an agent's definition is saved
// as version 1 with the name its agent.yaml gives and its model,
// then a change as version 2, and that it lists and reads back with its
// files.
func TestAnAgentIsSavedInVersions(t *testing.T) {
	srv := startConsole(t, "")
	files := operatorFiles(t)
	status, got := do(t, srv, http.MethodPost, "/api/agents", body(t, map[string]any{"model": "openai:gpt-5.5", "files": files}))
	first := decode[agent](t, got)
	if status != http.StatusCreated || first.Version != 1 || first.Name != "operator" || first.Model != "openai:gpt-5.5" {
		t.Fatalf("saved: %d %s", status, got)
	}
	changed := maps.Clone(files)
	changed["RULES.md"] += "\n- Never close a window you did not open.\n"
	status, got = do(t, srv, http.MethodPut, "/api/agents/"+first.ID, body(t, map[string]any{"from": 1, "model": "openai:gpt-6.1-terra", "files": changed}))
	if status != http.StatusCreated || decode[agent](t, got).Version != 2 {
		t.Errorf("changed: %d %s", status, got)
	}
	status, got = do(t, srv, http.MethodGet, "/api/agents/"+first.ID, "")
	if a := decode[agent](t, got); status != http.StatusOK || a.Version != 2 || a.Model != "openai:gpt-6.1-terra" || a.Files["RULES.md"] != changed["RULES.md"] {
		t.Errorf("read back: %d %s", status, got)
	}
	if _, got := do(t, srv, http.MethodGet, "/api/agents", ""); len(decode[[]agent](t, got)) != 1 {
		t.Errorf("listed: %s", got)
	}
}

// TestAnAgentThatBreaksARuleIsNotSaved checks that a definition holding a
// hook, or one bound to no model or to one not named as a connector and
// a plain name, is answered 400.
//
// gitagent reads a name like "x@https://h/v1" as the address to send the
// model's key to, so such a name is refused when it is saved.
func TestAnAgentThatBreaksARuleIsNotSaved(t *testing.T) {
	srv := startConsole(t, "")
	hooked := operatorFiles(t)
	hooked["hooks/hooks.yaml"] = "pre_tool_use: []\n"
	for name, b := range map[string]map[string]any{
		"a hook":                        {"model": "openai:gpt-5.5", "files": hooked},
		"no model":                      {"files": operatorFiles(t)},
		"a name naming another address": {"model": "openai:x@https://h/v1", "files": operatorFiles(t)},
		"a name with a colon":           {"model": "openai:x:y", "files": operatorFiles(t)},
		"no connector":                  {"model": "gpt-5.5", "files": operatorFiles(t)},
	} {
		status, got := do(t, srv, http.MethodPost, "/api/agents", body(t, b))
		if status != http.StatusBadRequest || !strings.Contains(got, "error") {
			t.Errorf("%s: %d %s", name, status, got)
		}
	}
}
