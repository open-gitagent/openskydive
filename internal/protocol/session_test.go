// Tests for decoding and checking the session payload.

package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// TestSessionExampleRoundTrips decodes the example payload and expects it to
// encode back to the same bytes.
func TestSessionExampleRoundTrips(t *testing.T) {
	assertRoundTrip(t, "testdata/session.json", func(b []byte) (Session, error) {
		return DecodeSession(bytes.NewReader(b))
	})
}

// TestDecodeSessionRefusesBrokenRules breaks one rule of the example at a
// time and expects the error to name the rule.
func TestDecodeSessionRefusesBrokenRules(t *testing.T) {
	workflow := func(m map[string]any) map[string]any { return m["workflow"].(map[string]any) }
	cases := []struct {
		name   string
		change func(m map[string]any)
		want   string
	}{
		{"an unknown version", func(m map[string]any) { m["version"] = 4 },
			"protocol version 4: this Comm Head speaks 3"},
		{"an unknown version with a field this Comm Head does not know", func(m map[string]any) {
			m["version"] = 4
			m["budget"] = 10
		}, "protocol version 4: this Comm Head speaks 3"},
		{"the version before, from a Console not updated", func(m map[string]any) { m["version"] = 2 },
			"protocol version 2: this Comm Head speaks 3"},
		{"no id", func(m map[string]any) { delete(m, "id") },
			"session has no id"},
		{"an id that climbs out of a folder", func(m map[string]any) { m["id"] = "../../etc/x" },
			`session id "../../etc/x": use lower-case letters, digits, - and _, at most 64`},
		{"an id with a space", func(m map[string]any) { m["id"] = "s 1" },
			`session id "s 1": use lower-case letters, digits, - and _, at most 64`},
		{"an id with capitals, which names the same file as without on Windows and macOS", func(m map[string]any) { m["id"] = "S1" },
			`session id "S1": use lower-case letters, digits, - and _, at most 64`},
		{"an instruction with no model for the agent", func(m map[string]any) {
			delete(m, "workflow")
			delete(m, "rows")
			m["instruction"] = "Add the bank account."
			m["agent"].(map[string]any)["model"] = ""
		}, "a session with no workflow is a chat, which needs an agent: give its model"},
		{"a workflow and an instruction", func(m map[string]any) { m["instruction"] = "Add the bank account." },
			"session has both a workflow and an instruction"},
		{"neither a workflow nor an agent", func(m map[string]any) {
			delete(m, "workflow")
			delete(m, "rows")
			m["agent"].(map[string]any)["model"] = ""
		}, "a session with no workflow is a chat, which needs an agent: give its model"},
		{"a null workflow and no agent", func(m map[string]any) {
			m["workflow"] = nil
			delete(m, "rows")
			m["agent"].(map[string]any)["model"] = ""
		}, "a session with no workflow is a chat, which needs an agent: give its model"},
		{"rows without a workflow", func(m map[string]any) { delete(m, "workflow"); m["instruction"] = "Add the bank account." },
			"rows need a workflow"},
		{"answers that are not one for each row", func(m map[string]any) { m["answers"] = []any{"Pick the CAD row.", ""} },
			`answers: 2, rows: 1; give one answer for each row, "" for none`},
		{"a permission mode for a workflow", func(m map[string]any) { m["permission_mode"] = PermissionAuto },
			"permission_mode is a chat's: leave it out for a workflow"},
		{"a watch for a workflow", func(m map[string]any) { m["watch"] = true },
			"watch is a chat's, in the live harness or Comm Head's own loop: leave it out for a workflow or gitagent"},
		{"a watch for an agent gitagent runs", func(m map[string]any) {
			delete(m, "workflow")
			delete(m, "rows")
			m["watch"] = true
		}, "watch is a chat's, in the live harness or Comm Head's own loop: leave it out for a workflow or gitagent"},
		{"a permission mode not known", func(m map[string]any) {
			delete(m, "workflow")
			delete(m, "rows")
			m["permission_mode"] = "always"
		}, `permission_mode "always": give ask or auto`},
		{"inputs without a workflow", func(m map[string]any) {
			delete(m, "workflow")
			delete(m, "rows")
			m["instruction"] = "Add the bank account."
			m["inputs"] = map[string]any{"supplier": "Acme"}
		}, "inputs need a workflow"},
		{"a workflow with no id", func(m map[string]any) { delete(workflow(m), "id") },
			"workflow has no id"},
		{"a workflow with no version", func(m map[string]any) { delete(workflow(m), "version") },
			`workflow "wf_bank_account" has no version`},
		{"a workflow with no file", func(m map[string]any) { delete(workflow(m), "file") },
			`workflow "wf_bank_account" version 3 has no file`},
		{"a workflow with a null file", func(m map[string]any) { workflow(m)["file"] = nil },
			`workflow "wf_bank_account" version 3 has no file`},
		{"a workflow file sent as JSON, not its text", func(m map[string]any) {
			workflow(m)["file"] = map[string]any{"name": "add-bank-account"}
		}, "decode session"},
		{"a list of secrets, which the workflow names itself", func(m map[string]any) { m["secrets"] = []any{"ebs-password"} },
			`unknown object member name "secrets"`},
		{"a field Comm Head does not know", func(m map[string]any) { m["secret_values"] = map[string]any{} },
			`unknown object member name "secret_values"`},
		{"a field in other capitals", func(m map[string]any) { m["Instruction"] = "Add the bank account." },
			`unknown object member name "Instruction"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeSession(bytes.NewReader(changedExample(t, c.change)))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got error %v, want one saying %q", err, c.want)
			}
		})
	}
}

// TestAWorkflowMayPlayWithNoAgent checks that a session that plays a
// workflow may come with no agent, to play as recorded.
func TestAWorkflowMayPlayWithNoAgent(t *testing.T) {
	b, err := os.ReadFile("testdata/session.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["agent"] = map[string]any{"model": "", "name": "", "version": "", "files": map[string]any{}}
	b, _ = json.Marshal(m)
	if _, err := DecodeSession(bytes.NewReader(b)); err != nil {
		t.Errorf("a workflow with no agent: %v", err)
	}
}

// TestAgentFilesStayInsideTheirFolderOnEverySystem checks the rule for agent
// file paths.
//
// Comm Head writes the agent's files to disk, so a bad path could write
// anywhere on the computer. The test sends paths that must never be allowed
// (going up with "..", absolute paths, drive letters like "C:", Windows
// device names like "nul") and checks each one is refused. Then it sends
// normal paths and checks they are accepted.
//
// The rule is the same on Windows, macOS and Linux, so a path the Console
// accepts is never refused by a Comm Head on another system.
func TestAgentFilesStayInsideTheirFolderOnEverySystem(t *testing.T) {
	refused := []string{
		"../outside.md", "/etc/hosts", `memory\MEMORY.md`, ".", "memory/../../x",
		"C:x", "C:/x", "a:b", "nul", "NUL.txt", "a/con.txt", "com1", "lpt9.log",
		"a*b", "a?b", "a|b", `a"b`, "a<b", "a>b", "tab\there", "dot.", "space ",
	}
	for _, p := range refused {
		change := func(m map[string]any) { m["agent"].(map[string]any)["files"].(map[string]any)[p] = "" }
		_, err := DecodeSession(bytes.NewReader(changedExample(t, change)))
		want := "is not inside the agent's folder"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("agent file %q: got error %v, want one saying %q", p, err, want)
		}
	}
	accepted := []string{"SOUL.md", "memory/MEMORY.md", "skills/ebs-lookups/SKILL.md", ".gitignore", "hooks/hooks.yaml", "console.md"}
	for _, p := range accepted {
		change := func(m map[string]any) { m["agent"].(map[string]any)["files"].(map[string]any)[p] = "" }
		if _, err := DecodeSession(bytes.NewReader(changedExample(t, change))); err != nil {
			t.Errorf("agent file %q: %v", p, err)
		}
	}
}

// TestAModelIsAConnectorAndAPlainName checks that an agent's model is
// refused unless it is "connector:name", the connector lower-case letters
// and digits and the name letters, digits, - _ . and /.
//
// gitagent is given the model as it is, and reads one as a provider, a
// name and, after an "@", the address to send the request to, with the
// computer's key for that provider. So a model like
// "openai:x@https://h/v1" would send the key to that host.
func TestAModelIsAConnectorAndAPlainName(t *testing.T) {
	refused := []string{"openai:x@https://h/v1", "acme:x@http://h", "gpt-5.5", ":gpt-5.5", "openai:", "OpenAI:gpt-5.5", "open ai:x", "openai:a b",
		"openai:a:b", "openai:" + strings.Repeat("a", 129), strings.Repeat("a", 33) + ":x"}
	for _, model := range refused {
		change := func(m map[string]any) { m["agent"].(map[string]any)["model"] = model }
		_, err := DecodeSession(bytes.NewReader(changedExample(t, change)))
		want := `give it as "connector:name"`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("model %q: got error %v, want one saying %q", model, err, want)
		}
	}
	accepted := map[string][2]string{
		"acme:6740c2e5f1a9b3d2e8c41f07": {"acme", "6740c2e5f1a9b3d2e8c41f07"},
		"openai:gpt-5.5":                {"openai", "gpt-5.5"},
		"openrouter:meta/llama-3_1":     {"openrouter", "meta/llama-3_1"},
		"anthropic:claude-opus-5-5":     {"anthropic", "claude-opus-5-5"},
	}
	for model, want := range accepted {
		change := func(m map[string]any) { m["agent"].(map[string]any)["model"] = model }
		if _, err := DecodeSession(bytes.NewReader(changedExample(t, change))); err != nil {
			t.Errorf("model %q: %v", model, err)
		}
		if connector, name, ok := SplitModel(model); !ok || connector != want[0] || name != want[1] {
			t.Errorf("model %q: split into %q and %q, %v", model, connector, name, ok)
		}
	}
}

// TestDecodeSessionRefusesARepeatedField sends the instruction twice and
// expects the payload refused, not the last one taken.
func TestDecodeSessionRefusesARepeatedField(t *testing.T) {
	body := `{"version":3,"id":"s1","agent":{"model":"openai:gpt-5.5","name":"operator","version":"0.1.0","files":{}},` +
		`"instruction":"Read the status.","instruction":"Delete the account."}`
	if _, err := DecodeSession(strings.NewReader(body)); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("got error %v, want one about a duplicate", err)
	}
}

// TestDecodeSessionRefusesOversizedPayload expects a payload over MaxSession
// to be refused as too large, before it is decoded.
func TestDecodeSessionRefusesOversizedPayload(t *testing.T) {
	body := append(bytes.Repeat([]byte(" "), MaxSession), changedExample(t, nil)...)
	if _, err := DecodeSession(bytes.NewReader(body)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got error %v, want ErrTooLarge", err)
	}
}

// TestDecodeSessionRefusesTwoValues expects a payload holding a second JSON
// value after the session to be refused.
func TestDecodeSessionRefusesTwoValues(t *testing.T) {
	one := changedExample(t, nil)
	if _, err := DecodeSession(bytes.NewReader(append(one, one...))); err == nil {
		t.Error("two sessions in one payload were accepted")
	}
}

// changedExample returns the example payload with change applied to it.
func changedExample(t *testing.T, change func(m map[string]any)) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/session.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(m)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestAChatMayStartWithNoTask checks that a session with an agent and
// neither a workflow nor an instruction is taken: a chat whose agent waits
// for the person's first message.
func TestAChatMayStartWithNoTask(t *testing.T) {
	body := `{"version": 3, "id": "s1", "agent": {"model":"openai:gpt-5.5", "name": "operator", "version": "1", "files": {}}}`
	s, err := DecodeSession(strings.NewReader(body))
	if err != nil || s.Workflow != nil || s.Instruction != "" {
		t.Errorf("decoded %+v, %v", s, err)
	}
}

// TestAChatTakesAPermissionMode checks that a chat may say how its agent's
// actions that may send or submit go, ask or auto, and may leave it out,
// which is ask.
func TestAChatTakesAPermissionMode(t *testing.T) {
	for _, mode := range []string{PermissionAsk, PermissionAuto, ""} {
		body := `{"version": 3, "id": "s1", "agent": {"model":"openai:gpt-5.5", "name": "operator", "version": "1", "files": {}}, "permission_mode": "` + mode + `"}`
		s, err := DecodeSession(strings.NewReader(body))
		if err != nil || s.PermissionMode != mode {
			t.Errorf("permission mode %q: decoded %+v, %v", mode, s, err)
		}
	}
}
