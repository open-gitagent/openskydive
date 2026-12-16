// Tests for what a session plays: a secret read from the vault and typed,
// and the sessions this computer cannot play, which end failed, saying
// why, before anything reaches the driver.

package commhead

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/vault"
)

// noDriver is a driver no test here should reach: it fails the test.
type noDriver struct{ t *testing.T }

// Call fails the test, as no call should reach the driver.
func (d noDriver) Call(_ context.Context, tool string, _ any) (json.RawMessage, error) {
	d.t.Errorf("%s reached the driver", tool)
	return nil, nil
}

// signInDriver is a driver showing one window, Sign In, with a Password
// field, that keeps each value an action put in the field and shows the
// last as the field's value.
type signInDriver struct {
	mu     sync.Mutex
	filled []string
	points []string // each action's _points: how its x and y are read
	acts   []string // each action's tool, keys and window
}

// Call answers as the driver would, for that one window.
func (d *signInDriver) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	switch tool {
	case "find_windows":
		return json.RawMessage(`{"content":[],"structuredContent":{"windows":[{"window_id":7,"app":"Finance","title":"Sign In","focused":true,"bounds":{"x":100,"y":50,"width":800,"height":600}}]}}`), nil
	case "read_screen":
		return json.RawMessage(`{"content":[{"type":"text","text":"1 window"},{"type":"image","data":"iVBORw0KGgoPICTURE","mimeType":"image/png"}]}`), nil
	case "read_window":
		d.mu.Lock()
		value := ""
		if len(d.filled) > 0 {
			value = d.filled[len(d.filled)-1]
		}
		d.mu.Unlock()
		v, _ := json.Marshal(value)
		return json.RawMessage(`{"content":[],"structuredContent":{"snapshot":"s1","window_id":7,"omitted":0,"app":"Finance","named":"Sign In","items":[` +
			`{"token":"s1:1","role":"textbox","name":"Password","value":` + string(v) + `,"states":["focusable"],"depth":0,"parent":-1}]}}`), nil
	}
	b, _ := json.Marshal(args)
	var a struct {
		Value    string   `json:"value"`
		Points   string   `json:"_points"`
		Keys     []string `json:"keys"`
		WindowID int64    `json:"window_id"`
	}
	json.Unmarshal(b, &a)
	d.mu.Lock()
	d.filled = append(d.filled, a.Value)
	d.points = append(d.points, a.Points)
	d.acts = append(d.acts, fmt.Sprintf("%s %s %d", tool, strings.Join(a.Keys, "+"), a.WindowID))
	d.mu.Unlock()
	return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
}

// played plays s with driver d and vault v, nil for none, on a computer of
// its own, with no agent, and returns its events once it has ended.
func played(t *testing.T, s protocol.Session, d guard.Driver, v vault.Vault) []protocol.Event {
	t.Helper()
	return playedWith(t, s, d, v, agentSetup{})
}

// playedWith is played with the agent setup ag, until it ends. It waits up
// to a minute, as a slow machine running the race checker and several
// sessions at once, as CI's Windows runner, takes more than ten seconds
// over a session whose window is not found; one that has not ended then
// fails the test, saying so.
func playedWith(t *testing.T, s protocol.Session, d guard.Driver, v vault.Vault, ag agentSetup) []protocol.Event {
	t.Helper()
	c := computerWith(t, play(d, holdVault(v), nil, ag))
	if _, err := c.Start(s); err != nil {
		t.Fatal(err)
	}
	l, _ := c.Log(s.ID)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for !l.Ended() && ctx.Err() == nil {
		l.Wait(ctx, 1<<62)
	}
	if !l.Ended() {
		t.Fatalf("session %s did not end within a minute", s.ID)
	}
	events, _, _ := l.After(0)
	return events
}

// workflowSession is a session playing the workflow text file.
func workflowSession(file string) protocol.Session {
	return protocol.Session{Version: protocol.Version, ID: "s1", Agent: protocol.Agent{Model: "openai:gpt-5.5"},
		Workflow: &protocol.Workflow{ID: "wf_bank", Version: 1, File: file}}
}

// TestASecretIsTypedWhileOnlyItsReferenceShows checks that a session reads
// the secret its workflow names from the vault and the driver types it,
// while every event shows only its reference.
func TestASecretIsTypedWhileOnlyItsReferenceShows(t *testing.T) {
	d := &signInDriver{}
	events := played(t, workflowSession("name: sign-in\nsystem: "+runtime.GOOS+"\nsteps:\n  - id: pin\n    action: Type the PIN.\n"+
		"    set: {window: Sign In, role: textbox, name: Password, value: ⟪erp-pin⟫}\n"), d, pretendVault{secrets: map[string]string{"erp-pin": "4412-9"}})
	if end := events[len(events)-1]; end.Outcome != protocol.OutcomeDone {
		t.Fatalf("the session ended %+v", end)
	}
	if !slices.Equal(d.filled, []string{"4412-9"}) {
		t.Errorf("the driver typed %q, want the secret", d.filled)
	}
	b, _ := json.Marshal(events)
	if strings.Contains(string(b), "4412-9") || !strings.Contains(string(b), "⟪erp-pin⟫") {
		t.Errorf("the events show the secret, or not its reference:\n%s", b)
	}
}

// TestASessionThisComputerCannotPlayEndsSayingWhy checks that a session
// with an instruction, a workflow that does not parse, one recorded on
// another system, one with a permission the guard does not know, one
// naming a secret on a computer with no vault, and one naming a secret the
// vault does not hold each end failed with the reason, and that none
// reaches the driver.
func TestASessionThisComputerCannotPlayEndsSayingWhy(t *testing.T) {
	other := map[string]string{"darwin": "windows", "windows": "linux", "linux": "darwin"}[runtime.GOOS]
	open := func(system, value string) string {
		return "name: open-it\nsystem: " + system + "\nsteps:\n  - id: open\n    action: Open the form.\n" +
			"    set: {window: Form, role: textbox, name: Name, value: \"" + value + "\"}\n"
	}
	instruction := protocol.Session{Version: protocol.Version, ID: "s1", Agent: protocol.Agent{Model: "openai:gpt-5.5"}, Instruction: "Add the bank account."}
	badPermission := workflowSession(open(runtime.GOOS, "Ada"))
	badPermission.Permissions = []string{"fly"}
	for _, c := range []struct {
		name string
		s    protocol.Session
		v    vault.Vault
		want string
	}{
		{"an instruction", instruction, nil, "needs the agent"},
		{"a broken workflow", workflowSession("name: x\nsteps: [}"), nil, "does not parse"},
		{"another system's workflow", workflowSession(open(other, "Ada")), nil, "plays on " + other},
		{"an unknown permission", badPermission, nil, "the guard cannot take the session: unknown permissions"},
		{"a secret, with no vault", workflowSession(open(runtime.GOOS, "⟪ebs-password⟫")), nil,
			"workflow wf_bank needs the vault's ebs-password, and this computer has no vault"},
		{"a secret the vault does not hold", workflowSession(open(runtime.GOOS, "⟪ebs-password⟫")), pretendVault{},
			`workflow wf_bank needs the vault's ebs-password: secret "ebs-password": no such secret in the vault`},
		{"a vault that refuses the sign-in", workflowSession(open(runtime.GOOS, "⟪ebs-password⟫")), pretendVault{signIn: errors.New("sign in to Azure: invalid_client")},
			"workflow wf_bank needs the vault's ebs-password: sign in to Azure: invalid_client"},
	} {
		events := played(t, c.s, noDriver{t}, c.v)
		end := events[len(events)-1]
		if end.Kind != protocol.KindSessionEnded || end.Outcome != protocol.OutcomeFailed || !strings.Contains(end.Text, c.want) {
			t.Errorf("%s: ended %+v; want failed, saying %q", c.name, end, c.want)
		}
	}
}

// lostPIN is a session whose one step types the sealed PIN into the
// Password field of a window titled Log In, which the screen does not
// show: it shows Sign In.
func lostPIN() protocol.Session {
	s := workflowSession("name: sign-in\nsystem: " + runtime.GOOS + "\nsteps:\n  - id: pin\n    action: Type the PIN.\n" +
		"    set: {window: Log In, role: textbox, name: Password, value: ⟪erp-pin⟫}\n")
	s.Agent.Files = map[string]string{"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n", "SOUL.md": "Work carefully.\n"}
	return s
}

// TestALostStepIsTakenByTheSessionsAgent checks that a session whose step
// cannot find its window has an agent: gitagent, run in a folder holding
// the session's agent definition and gitagent's settings, with the
// definition's model and that model's key from the vault; that the agent
// types the sealed PIN through the guard; and that the session is done once the
// runner has checked the field holds it; and that the agent's folder is
// gone once the session has ended.
func TestALostStepIsTakenByTheSessionsAgent(t *testing.T) {
	d := &signInDriver{}
	r := newAgentRig(t, []act{
		{Call: "read_window", Input: map[string]any{"window_id": 7}},
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "⟪erp-pin⟫"}},
		{Say: "The window is titled Sign In; I typed the PIN there.\nRESULT {\"status\": \"done\"}"},
	}, nil, 10*time.Second)
	ag := agentSetup{command: r.agent.command, addresses: map[string]string{"openai": "https://models.example/v1"}, lg: discard,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "fill_field"}, {Name: "read_window"}}, nil }}
	events := playedWith(t, lostPIN(), d, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}}, ag)
	if end := events[len(events)-1]; end.Outcome != protocol.OutcomeDone {
		t.Fatalf("the session ended %+v", end)
	}
	if !slices.Equal(d.filled, []string{"4412-9"}) {
		t.Errorf("the driver typed %q", d.filled)
	}
	rec := r.took(t)
	if rec.Init.Options["model"] != "openai:gpt-5.5" || !slices.Equal(rec.Files, []string{".gitagent/gitagent.yaml", "SOUL.md", "agent.yaml"}) {
		t.Errorf("gitagent's model %v, its folder %v", rec.Init.Options["model"], rec.Files)
	}
	b, _ := json.Marshal(events)
	if strings.Contains(string(b), "4412-9") || strings.Contains(string(b), "model-k3y") {
		t.Errorf("the events show the PIN or the model's key:\n%s", b)
	}
	if _, err := os.Stat(filepath.Dir(rec.Dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the agent's folder is still there once the session ended: %v", err)
	}
}

// TestASessionWithoutGitagentRunsItsAgentInItsOwnLoop checks that on a
// computer without gitagent, and for an agent that asks for it, the
// session's agent runs in Comm Head's own loop, on the service's address
// with no /v1 twice, with the definition's instructions, and types the sealed PIN
// through the guard; and that a session without gitagent says so.
func TestASessionWithoutGitagentRunsItsAgentInItsOwnLoop(t *testing.T) {
	for _, c := range []struct {
		name    string
		command []string
		harness string
		said    bool
	}{
		{"without gitagent", nil, "", true},
		{"asked for", []string{os.Args[0], "pretend-gitagent"}, protocol.HarnessOwn, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			lz := &pretendModel{script: []modelReply{
				{Call: "read_window", Args: `{"window_id":7}`},
				{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪erp-pin⟫"}`},
				{Say: "I typed the PIN.\nRESULT {\"status\": \"done\"}"},
			}}
			srv := httptest.NewServer(lz)
			t.Cleanup(srv.Close)
			d := &signInDriver{}
			ag := agentSetup{command: c.command, addresses: map[string]string{"openai": srv.URL + "/v1"}, lg: discard,
				tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "fill_field"}, {Name: "read_window"}}, nil }}
			s := lostPIN()
			s.Agent.Harness = c.harness
			events := playedWith(t, s, d, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}}, ag)
			if end := events[len(events)-1]; end.Outcome != protocol.OutcomeDone || !slices.Equal(d.filled, []string{"4412-9"}) {
				t.Fatalf("the session ended %+v, the driver typed %q", end, d.filled)
			}
			if first, _ := json.Marshal(lz.asked[0]); !strings.Contains(string(first), "Work carefully.") {
				t.Errorf("the definition's instructions were not given:\n%s", first)
			}
			said := slices.ContainsFunc(events, func(e protocol.Event) bool { return strings.Contains(e.Text, "runs in Comm Head's own loop") })
			if said != c.said {
				t.Errorf("said which harness runs it: %v, want %v", said, c.said)
			}
		})
	}
}

// keyShowing is the sign-in driver on a computer whose app list shows the
// model's key, and that keeps the tools called.
type keyShowing struct {
	signInDriver
	tools []string
}

// Call keeps the tool, and answers find_apps with the key in its text.
func (d *keyShowing) Call(ctx context.Context, tool string, args any) (json.RawMessage, error) {
	d.mu.Lock()
	d.tools = append(d.tools, tool)
	d.mu.Unlock()
	if tool == "find_apps" {
		return json.RawMessage(`{"content":[{"type":"text","text":"Notes: notes.exe --key model-k3y"}]}`), nil
	}
	return d.signInDriver.Call(ctx, tool, args)
}

// TestTheSessionsAgentCallsThroughTheGuardsAgentView checks that a
// session's agent is held to the agent's own rules and the workflow is
// not: the agent's start of a program by its launch path is refused and
// recorded so, never reaching the driver; and that the model's key the
// driver shows in a result is hidden in the session's events.
func TestTheSessionsAgentCallsThroughTheGuardsAgentView(t *testing.T) {
	lz := &pretendModel{script: []modelReply{
		{Call: "open_app", Args: `{"launch_path":"cmd /c calc"}`},
		{Call: "find_apps", Args: `{}`},
		{Call: "read_window", Args: `{"window_id":7}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪erp-pin⟫"}`},
		{Say: "I typed the PIN.\nRESULT {\"status\": \"done\"}"},
	}}
	srv := httptest.NewServer(lz)
	t.Cleanup(srv.Close)
	d := &keyShowing{}
	ag := agentSetup{addresses: map[string]string{"openai": srv.URL + "/v1"}, lg: discard,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "fill_field"}, {Name: "read_window"}}, nil }}
	events := playedWith(t, lostPIN(), d, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}}, ag)
	if end := events[len(events)-1]; end.Outcome != protocol.OutcomeDone || !slices.Equal(d.filled, []string{"4412-9"}) {
		t.Fatalf("the session ended %+v, the driver typed %q", end, d.filled)
	}
	if slices.Contains(d.tools, "open_app") {
		t.Errorf("the agent's launch path reached the driver: %q", d.tools)
	}
	refused := slices.ContainsFunc(events, func(e protocol.Event) bool {
		return e.Kind == protocol.KindToolCall && e.Tool == "open_app" && e.Decision == protocol.DecisionRefuse && strings.Contains(e.Text, "launch path")
	})
	if !refused {
		t.Errorf("the agent's launch path is not recorded as refused")
	}
	b, _ := json.Marshal(events)
	if strings.Contains(string(b), "model-k3y") || !strings.Contains(string(b), "⟪openai-api-key⟫") {
		t.Errorf("the events show the model's key, or not its reference:\n%s", b)
	}
}

// TestASessionWithNoAgentSaysWhy checks that a session the computer cannot
// give an agent says why in a message, and plays on: its lost step fails
// as it would with no agent. A session sent with no agent plays as
// recorded, and a definition that breaks a rule, one with no files among
// them, a harness Comm Head does not run, or a model its own loop has no
// connector for, gives no agent either.
func TestASessionWithNoAgentSaysWhy(t *testing.T) {
	ag := agentSetup{command: []string{os.Args[0], "pretend-gitagent"}, addresses: map[string]string{"openai": "https://models.example/v1"}, lg: discard,
		tools: func(context.Context) ([]Tool, error) { return nil, nil }}
	for _, c := range []struct {
		why    string
		ag     agentSetup
		v      vault.Vault
		change func(*protocol.Session)
	}{
		{"it plays as recorded", ag, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}},
			func(s *protocol.Session) { s.Agent = protocol.Agent{} }},
		{`its harness "codex" is none Comm Head runs`, ag, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}},
			func(s *protocol.Session) { s.Agent.Harness = "codex" }},
		{"this computer has no vault to read the model's key from", ag, nil, func(s *protocol.Session) {
			s.Workflow.File = strings.Replace(s.Workflow.File, "⟪erp-pin⟫", "Ada", 1)
		}},
		{`the vault cannot give the model's key: secret "openai-api-key": no such secret in the vault`, ag, pretendVault{secrets: map[string]string{"erp-pin": "4412-9"}}, nil},
		{"its definition breaks a rule: agent.yaml is missing; SOUL.md is missing", ag, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}},
			func(s *protocol.Session) { s.Agent.Files = nil }},
		{"its definition breaks a rule: hooks/hooks.yaml: an agent's folder holds agent.yaml, SOUL.md and RULES.md only", ag, pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openai-api-key": "model-k3y"}},
			func(s *protocol.Session) { s.Agent.Files["hooks/hooks.yaml"] = "pre_tool_use: []\n" }},
		{`Comm Head's own loop has no connector "openrouter": only gitagent can run this agent`, ag,
			pretendVault{secrets: map[string]string{"erp-pin": "4412-9", "openrouter-api-key": "model-k3y"}},
			func(s *protocol.Session) {
				s.Agent.Model, s.Agent.Harness = "openrouter:meta/llama-4", protocol.HarnessOwn
			}},
	} {
		t.Run(c.why, func(t *testing.T) {
			t.Parallel()
			s := lostPIN()
			if c.change != nil {
				c.change(&s)
			}
			noAgent(t, s, c.why, c.ag, c.v)
		})
	}
}

// noAgent plays session s with agent setup ag and vault v, and checks it
// says it has no agent, for why, and fails as it would with none.
func noAgent(t *testing.T, s protocol.Session, why string, ag agentSetup, v vault.Vault) {
	t.Helper()
	events := playedWith(t, s, &signInDriver{}, v, ag)
	said := slices.ContainsFunc(events, func(e protocol.Event) bool {
		return e.Kind == protocol.KindMessage && e.Text == "This session has no agent: "+why
	})
	if end := events[len(events)-1]; !said || end.Outcome != protocol.OutcomeFailed || !strings.Contains(end.Text, "no window") {
		t.Errorf("%s: said it %v; ended %+v", why, said, end)
	}
}

// TestAnInstructionIsAChatWithTheSessionsAgent checks that a session with
// an instruction is a chat with its agent: the instruction written as the
// person's first message and given to gitagent as its task, what the agent
// says written, what its turn used, then agent_waiting; and that the chat
// ends done once the person has said nothing for its idle time.
func TestAnInstructionIsAChatWithTheSessionsAgent(t *testing.T) {
	r := newAgentRig(t, []act{{Say: "I opened the bank app."}}, nil, 10*time.Second)
	ag := agentSetup{command: r.agent.command, addresses: map[string]string{"openai": "https://models.example/v1"}, lg: discard, idle: 100 * time.Millisecond,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "read_window"}}, nil }}
	s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: lostPIN().Agent, Instruction: "Open the bank app."}
	events := playedWith(t, s, &signInDriver{}, pretendVault{secrets: map[string]string{"openai-api-key": "model-k3y"}}, ag)
	var got []string
	for _, e := range events {
		got = append(got, e.Kind+": "+e.Text)
	}
	end := events[len(events)-1]
	want := []string{"session_started: ", "person_message: Open the bank app.", "message: I opened the bank app.", "usage: ", "agent_waiting: "}
	if len(got) != 6 || !slices.Equal(got[:5], want) || end.Outcome != protocol.OutcomeDone {
		t.Errorf("the chat wrote %q, ending %s", got, end.Outcome)
	}
	if rec := r.took(t); !slices.Equal(rec.Tasks, []string{"Open the bank app."}) {
		t.Errorf("gitagent was given %q", rec.Tasks)
	}
}

// TestAChatWithNoInstructionWaitsFirst checks that a chat sent with no
// instruction writes no person_message for one, and that its agent waits
// for the person's first message before anything else.
func TestAChatWithNoInstructionWaitsFirst(t *testing.T) {
	r := newAgentRig(t, nil, nil, 10*time.Second)
	ag := agentSetup{command: r.agent.command, addresses: map[string]string{"openai": "https://models.example/v1"}, lg: discard, idle: 100 * time.Millisecond,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "read_window"}}, nil }}
	s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: lostPIN().Agent}
	events := playedWith(t, s, &signInDriver{}, pretendVault{secrets: map[string]string{"openai-api-key": "model-k3y"}}, ag)
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	want := []string{protocol.KindSessionStarted, protocol.KindAgentWaiting, protocol.KindSessionEnded}
	if !slices.Equal(kinds, want) || events[len(events)-1].Outcome != protocol.OutcomeDone {
		t.Errorf("the chat wrote %q, ending %s; want %q, done", kinds, events[len(events)-1].Outcome, want)
	}
}

// outwardDriver is a driver that keeps the _outward each click it is sent
// goes with, and answers every call done.
type outwardDriver struct {
	mu      sync.Mutex
	outward []any
}

// Call keeps a click's _outward and answers done.
func (d *outwardDriver) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	if tool == "click_element" {
		b, _ := json.Marshal(args)
		var a map[string]any
		json.Unmarshal(b, &a)
		d.mu.Lock()
		d.outward = append(d.outward, a["_outward"])
		d.mu.Unlock()
	}
	return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
}

// TestAChatsAgentActsAsItsPermissionModeSays checks that a chat's agent's
// actions go to the driver as the chat's permission mode says: held for a
// person in ask, as when it is left out, and as on a workflow's step in
// auto.
func TestAChatsAgentActsAsItsPermissionModeSays(t *testing.T) {
	for mode, want := range map[string]any{"": "hold", protocol.PermissionAsk: "hold", protocol.PermissionAuto: nil} {
		r := newAgentRig(t, []act{{Call: "click_element", Input: map[string]any{"x": 10, "y": 20}}, {Say: "I pressed it."}}, nil, 10*time.Second)
		ag := agentSetup{command: r.agent.command, addresses: map[string]string{"openai": "https://models.example/v1"}, lg: discard, idle: 100 * time.Millisecond,
			tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "click_element"}}, nil }}
		s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: lostPIN().Agent, Instruction: "Press Send.", PermissionMode: mode}
		d := &outwardDriver{}
		playedWith(t, s, d, pretendVault{secrets: map[string]string{"openai-api-key": "model-k3y"}}, ag)
		if len(d.outward) != 1 || d.outward[0] != want {
			t.Errorf("permission mode %q: the clicks went with _outward %v, want %v", mode, d.outward, want)
		}
	}
}

// paymentsDriver is a driver showing one window, Payments in the Bank app,
// with an IBAN field, a Pay and a Broken button and a More menu; a click
// on Broken fails, and every other action is done.
type paymentsDriver struct{}

// Call answers as the driver would, for that one window.
func (paymentsDriver) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	b, _ := json.Marshal(args)
	switch {
	case tool == "read_window":
		return json.RawMessage(`{"content":[],"structuredContent":{"snapshot":"s1","window_id":7,"omitted":0,"app":"Bank","named":"Payments","items":[` +
			`{"token":"s1:1","role":"textbox","name":"IBAN","label":"Supplier IBAN","depth":0,"parent":-1},` +
			`{"token":"s1:2","role":"button","name":"Pay","id":"pay","depth":0,"parent":-1},` +
			`{"token":"s1:3","role":"button","name":"Broken","depth":0,"parent":-1},` +
			`{"token":"s1:4","role":"menuitem","name":"More","depth":0,"parent":-1}]}}`), nil
	case tool == "click_element" && strings.Contains(string(b), `"s1:3"`):
		return json.RawMessage(`{"content":[{"type":"text","text":"the element is gone"}],"isError":true}`), nil
	}
	return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
}

// TestAChatKeepsWhatItsAgentDidAsARecordingKeepsIt checks that a chat
// writes, after its task, an agent_did event with no step holding each
// action of the agent's that acted on the screen, in order, as a
// recording keeps a person's: an app opened, a field filled with the
// value the guard sealed as its reference, never the value, a pointer
// rested on a menu with the window as the agent last read it, and a
// click that may submit; and that a call the guard refused, one the
// driver failed, and a read are left out.
func TestAChatKeepsWhatItsAgentDidAsARecordingKeepsIt(t *testing.T) {
	const iban = "GB29 NWBK 6016 1331 9268 19"
	lz := &pretendModel{script: []modelReply{
		{Call: "open_app", Args: `{"name":"Bank"}`},
		{Call: "read_window", Args: `{"window_id":7}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"` + iban + `"}`},
		{Call: "send_shortcut", Args: `{"element_token":"s1:1","keys":["ctrl","s"]}`},
		{Call: "click_element", Args: `{"element_token":"s1:3"}`},
		{Call: "hover_element", Args: `{"element_token":"s1:4"}`},
		{Call: "click_element", Args: `{"element_token":"s1:2","expect":[{"element_token":"s1:1","value":"` + iban + `"}]}`},
		{Say: "I paid the supplier."},
	}}
	srv := httptest.NewServer(lz)
	t.Cleanup(srv.Close)
	ag := agentSetup{addresses: map[string]string{"openai": srv.URL + "/v1"}, lg: discard, idle: 100 * time.Millisecond,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "read_window"}}, nil }}
	s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: lostPIN().Agent, Instruction: "Pay the supplier " + iban + ".",
		PermissionMode: protocol.PermissionAuto, Permissions: []string{"read", "open_app", "fill_field", "click_element", "hover_element"}}
	s.Agent.Harness = protocol.HarnessOwn
	events := playedWith(t, s, paymentsDriver{}, pretendVault{secrets: map[string]string{"openai-api-key": "model-k3y"}}, ag)
	var did []protocol.Event
	for i, e := range events {
		if e.Kind != protocol.KindAgentDid {
			continue
		}
		did = append(did, e)
		if next := events[i+1].Kind; next != protocol.KindAgentWaiting {
			t.Errorf("agent_did is followed by %s, want agent_waiting", next)
		}
	}
	if len(did) != 1 || did[0].Step != "" || did[0].Row != 0 {
		t.Fatalf("agent_did events %+v, want one, of no step", did)
	}
	field := protocol.Target{Window: "Payments", App: "Bank", Role: "textbox", Name: "IBAN", Label: "Supplier IBAN"}
	pay := protocol.Target{Window: "Payments", App: "Bank", Role: "button", Name: "Pay", ID: "pay"}
	more := protocol.Target{Window: "Payments", App: "Bank", Role: "menuitem", Name: "More"}
	got := did[0].Did
	if len(got) != 4 {
		t.Fatalf("the agent did %+v, want 4 actions", got)
	}
	for i, want := range []protocol.Captured{
		{Kind: protocol.CapturedClick, Launcher: true, Target: protocol.Target{Name: "Bank"}, Matches: 1},
		{Kind: protocol.CapturedSet, Target: field, Matches: 1, Value: "⟪found_1⟫"},
		{Kind: protocol.CapturedHover, Target: more, Matches: 1},
		{Kind: protocol.CapturedClick, Target: pay, Matches: 1, Submits: true},
	} {
		g := got[i]
		g.Evidence = nil
		if w, _ := json.Marshal(want); string(w) != mustJSON(g) {
			t.Errorf("action %d: %s, want %s", i+1, mustJSON(g), w)
		}
	}
	if ev := got[2].Evidence; ev == nil || !strings.Contains(ev.Around, `button "Pay"`) {
		t.Errorf("the hover's evidence %+v, want the window as the agent last read it", ev)
	}
	if b, _ := json.Marshal(events); strings.Contains(string(b), iban) {
		t.Errorf("an event shows the IBAN:\n%s", b)
	}
}

// mustJSON is v as JSON.
func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// calculatorDriver is a driver showing one window, Calculator, with a Two,
// a Plus and an Equals button and a Memo field that has the focus; a
// batch with a step on an element of no read (s9:1) fails at that step,
// and every other call is done.
type calculatorDriver struct{}

// Call answers as the driver would, for that one window.
func (calculatorDriver) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	b, _ := json.Marshal(args)
	switch {
	case tool == "read_window":
		return json.RawMessage(`{"content":[],"structuredContent":{"snapshot":"s1","window_id":7,"omitted":0,"app":"Calculator","named":"Calculator","items":[` +
			`{"token":"s1:1","role":"button","name":"Two","depth":0,"parent":-1},` +
			`{"token":"s1:2","role":"button","name":"Plus","depth":0,"parent":-1},` +
			`{"token":"s1:3","role":"button","name":"Equals","depth":0,"parent":-1},` +
			`{"token":"s1:4","role":"textbox","name":"Memo","states":["focusable","focused"],"depth":0,"parent":-1}]}}`), nil
	case tool == "run_batch" && strings.Contains(string(b), `"s9:1"`):
		return json.RawMessage(`{"content":[{"type":"text","text":"step 3 (click_element) failed, so the rest did not run; steps 1-2 ran"}],"isError":true,` +
			`"structuredContent":{"steps":3,"stopped_at":3}}`), nil
	}
	return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
}

// TestAChatKeepsEachActionOfABatchAndKeysTypedIntoAField checks that a
// chat keeps each action of a batch its agent ran, in order, as it keeps
// a single call; of a batch that stopped part-way, those before the step
// it stopped at, a read among them doing nothing; and keys typed into a
// window as a set of the field the window's read or the agent's last
// action gave the focus, left out when that is no field, as a button the
// agent pressed last.
func TestAChatKeepsEachActionOfABatchAndKeysTypedIntoAField(t *testing.T) {
	click := func(token string) string {
		return `{"tool":"click_element","args":{"element_token":"` + token + `"}}`
	}
	lz := &pretendModel{script: []modelReply{
		{Call: "read_window", Args: `{"window_id":7}`},
		{Call: "run_batch", Args: `{"steps":[` + click("s1:1") + `,` + click("s1:2") + `,` + click("s1:1") + `,` + click("s1:3") + `]}`},
		{Call: "run_batch", Args: `{"steps":[` + click("s1:1") + `,{"tool":"read_window","args":{"window_id":7}},` + click("s9:1") + `,` + click("s1:3") + `]}`},
		{Call: "type_keys", Args: `{"window_id":7,"text":"lost"}`},
		{Call: "read_window", Args: `{"window_id":7}`},
		{Call: "type_keys", Args: `{"window_id":7,"text":"hello"}`},
		{Call: "click_element", Args: `{"element_token":"s1:1"}`},
		{Call: "type_keys", Args: `{"window_id":7,"text":"2+2"}`},
		{Say: "Four."},
	}}
	srv := httptest.NewServer(lz)
	t.Cleanup(srv.Close)
	ag := agentSetup{addresses: map[string]string{"openai": srv.URL + "/v1"}, lg: discard, idle: 100 * time.Millisecond,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "read_window"}}, nil }}
	s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: lostPIN().Agent, Instruction: "Add two and two.", PermissionMode: protocol.PermissionAuto}
	s.Agent.Harness = protocol.HarnessOwn
	events := playedWith(t, s, calculatorDriver{}, pretendVault{secrets: map[string]string{"openai-api-key": "model-k3y"}}, ag)
	var got []string
	for _, e := range events {
		for _, a := range e.Did {
			got = append(got, a.Kind+" "+a.Target.Name+" "+a.Value+fmt.Sprint(a.Typed))
		}
	}
	want := []string{"click Two false", "click Plus false", "click Two false", "click Equals false", "click Two false", "set Memo hellotrue", "click Two false"}
	if !slices.Equal(got, want) {
		t.Errorf("the agent did %q, want %q", got, want)
	}
}

// pagesDriver is a driver showing two windows: 7, Edge showing a bank's
// page, its document's value the page's address with a query and a
// fragment; and 8, Notepad, whose document holds an address typed into it.
type pagesDriver struct{}

// Call answers as the driver would, for those two windows.
func (pagesDriver) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	b, _ := json.Marshal(args)
	switch {
	case tool == "read_window" && strings.Contains(string(b), `"window_id":8`):
		return json.RawMessage(`{"content":[],"structuredContent":{"snapshot":"s2","window_id":8,"omitted":0,"app":"Notepad","named":"Notepad","items":[` +
			`{"token":"s2:1","role":"document","name":"Text editor","value":"https://typed.example/","depth":0,"parent":-1}]}}`), nil
	case tool == "read_window":
		return json.RawMessage(`{"content":[],"structuredContent":{"snapshot":"s1","window_id":7,"omitted":0,"app":"msedge","named":"Manage Bank Accounts","items":[` +
			`{"role":"document","name":"Manage Bank Accounts","value":"https://bank.example/accounts?user=ada#top","depth":0,"parent":-1},` +
			`{"token":"s1:1","role":"textbox","name":"Account Name","depth":1,"parent":0}]}}`), nil
	}
	return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
}

// TestAChatKeepsThePageEachActionWasIn checks that an action of a chat's
// agent in a browser keeps the address of the page it was in, as its
// window's read gave it, without its query or fragment, so a recording
// made of the chat opens that page first, as it does for a person's; and
// that an address held by another app's document, as text in Notepad, is
// no page.
func TestAChatKeepsThePageEachActionWasIn(t *testing.T) {
	lz := &pretendModel{script: []modelReply{
		{Call: "read_window", Args: `{"window_id":7}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"Reserve USD"}`},
		{Call: "read_window", Args: `{"window_id":8}`},
		{Call: "fill_field", Args: `{"element_token":"s2:1","value":"note"}`},
		{Say: "Done."},
	}}
	srv := httptest.NewServer(lz)
	t.Cleanup(srv.Close)
	ag := agentSetup{addresses: map[string]string{"openai": srv.URL + "/v1"}, lg: discard, idle: 100 * time.Millisecond,
		tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "read_window"}}, nil }}
	s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: lostPIN().Agent, Instruction: "Search the account.", PermissionMode: protocol.PermissionAuto}
	s.Agent.Harness = protocol.HarnessOwn
	events := playedWith(t, s, pagesDriver{}, pretendVault{secrets: map[string]string{"openai-api-key": "model-k3y"}}, ag)
	var got []string
	for _, e := range events {
		for _, a := range e.Did {
			got = append(got, a.Target.Name+" in "+cmp.Or(a.Page, "no page"))
		}
	}
	want := []string{"Account Name in https://bank.example/accounts", "Text editor in no page"}
	if !slices.Equal(got, want) {
		t.Errorf("the agent did %q, want %q", got, want)
	}
}
