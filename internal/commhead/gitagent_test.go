// Tests for the agent on Comm Head: a step taken through gitagent, against a
// pretend gitagent, the test program run as one, which speaks gitagent's
// protocol and plays a script.

package commhead

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// discard is a log nobody reads.
var discard = log.New(io.Discard, "", 0)

// act is one thing the pretend gitagent does in its turn: call a tool
// (Call, with Input), say something (Say), report an error (Error), write
// to stderr (Stderr), hang until it is stopped (Hang), end its turn and
// wait for the client's next message (EndTurn), or, once its session has
// ended, keep running instead of exiting (Linger).
type act struct {
	Call    string         `json:"call,omitempty"`
	Input   map[string]any `json:"input,omitempty"`
	Say     string         `json:"say,omitempty"`
	Error   string         `json:"error,omitempty"`
	Stderr  string         `json:"stderr,omitempty"`
	Hang    bool           `json:"hang,omitempty"`
	EndTurn bool           `json:"end_turn,omitempty"`
	Linger  bool           `json:"linger,omitempty"`
}

// record is what the pretend gitagent was given: the initialize message,
// the task, every user message in order, each tool result, the folder it
// ran in, and the names of its environment's variables.
type record struct {
	Init struct {
		Options map[string]any `json:"options"`
		Tools   []struct {
			Name string `json:"name"`
		} `json:"tools"`
	} `json:"init"`
	Task    string   `json:"task"`
	Tasks   []string `json:"tasks"`
	Results []struct {
		Content string `json:"content"`
		IsError bool   `json:"isError"`
		Images  []struct {
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"images"`
	} `json:"results"`
	Aborted bool              `json:"aborted"` // the client aborted a turn
	Dir     string            `json:"dir"`
	Env     map[string]string `json:"env"`
	Files   []string          `json:"files"` // the files in its folder, by path, in order
}

// pretendGitagent stands in for `gitagent --ipc`: it reads initialize,
// answers ready, reads the user's task, plays the acts in the file at
// script, ends its turn, and writes what it was given to the file at
// recordAt once the client ends the session. An EndTurn act ends a turn
// early: a user message then starts the next, and an end ends the session
// there. An abort before a call's answer ends the turn after that call,
// as gitagent stops at its next step.
func pretendGitagent(script, recordAt string) {
	var acts []act
	b, _ := os.ReadFile(script)
	json.Unmarshal(b, &acts)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 4<<20)
	out := json.NewEncoder(os.Stdout)
	next := func() map[string]any {
		var m map[string]any
		if in.Scan() {
			json.Unmarshal(in.Bytes(), &m)
		}
		return m
	}
	rec := map[string]any{"results": []any{}}
	rec["init"] = next()
	out.Encode(map[string]any{"type": "system", "subtype": "ready", "content": ""})
	out.Encode(map[string]any{"type": "system", "subtype": "session_start", "content": "Agent started"})
	rec["task"] = next()["content"]
	tasks := []any{rec["task"]}
	linger, over, aborted := false, false, false
acts:
	for i, a := range acts {
		switch {
		case a.EndTurn:
			out.Encode(map[string]any{"type": "system", "subtype": "turn_end", "content": "", "metadata": map[string]any{"outcome": "completed", "usage": turnUsage}})
			m := next()
			if m == nil || m["type"] != "user" {
				over = true
				break acts
			}
			tasks = append(tasks, m["content"])
		case a.Error != "":
			out.Encode(map[string]any{"type": "system", "subtype": "error", "content": a.Error})
		case a.Stderr != "":
			fmt.Fprintln(os.Stderr, a.Stderr)
		case a.Linger:
			linger = true
		case a.Call != "":
			out.Encode(map[string]any{"type": "callback_request", "id": strings.Repeat("c", i+1), "kind": "tool", "name": a.Call, "input": a.Input})
			m := next()
			if m["type"] == "abort" {
				aborted = true
				m = next()
			}
			rec["results"] = append(rec["results"].([]any), m["result"])
			if aborted {
				break acts
			}
		case a.Say != "":
			out.Encode(map[string]any{"type": "assistant", "content": a.Say, "usage": map[string]int{"input": 10, "output": 5}})
		case a.Hang:
			time.Sleep(time.Hour)
		}
	}
	if !over {
		out.Encode(map[string]any{"type": "system", "subtype": "turn_end", "content": "", "metadata": map[string]any{"outcome": "completed", "usage": turnUsage}})
		for m := next(); m != nil && m["type"] != "end"; m = next() {
		}
	}
	out.Encode(map[string]any{"type": "system", "subtype": "session_end", "content": "Agent finished"})
	rec["tasks"] = tasks
	rec["aborted"] = aborted
	defer func() {
		if linger {
			time.Sleep(time.Hour)
		}
	}()
	rec["dir"], _ = os.Getwd()
	var files []string
	filepath.WalkDir(".", func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			files = append(files, filepath.ToSlash(path))
		}
		return nil
	})
	rec["files"] = files
	env := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		env[name] = value
	}
	rec["env"] = env
	b, _ = json.Marshal(rec)
	os.WriteFile(recordAt, b, 0o600)
}

// agentRig is an agent on a guard over the sign-in driver, holding the
// sealed PIN 4412-9 and the model's key model-k3y, with the session's events
// kept as they are written and Comm Head's log in logged.
type agentRig struct {
	agent  *gitagent
	driver *signInDriver
	events []protocol.Event
	record string
	logged *bytes.Buffer
}

// newAgentRig makes the rig: the pretend gitagent plays acts, the guard
// lets through what permissions allow, and gitagent is given limit.
func newAgentRig(t *testing.T, acts []act, permissions []string, limit time.Duration) *agentRig {
	t.Helper()
	r := &agentRig{driver: &signInDriver{}, record: filepath.Join(t.TempDir(), "record.json"), logged: &bytes.Buffer{}}
	script := filepath.Join(t.TempDir(), "script.json")
	b, _ := json.Marshal(acts)
	if err := os.WriteFile(script, b, 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := guard.New(r.driver, guard.Rules{Permissions: permissions, Sealed: map[string]string{"erp-pin": "4412-9"},
		Hidden: map[string]string{"openai-api-key": "model-k3y"}},
		func(context.Context, string, string) (protocol.Approval, error) {
			return protocol.Approval{Decision: protocol.DecisionRefuse}, nil
		},
		func(e protocol.Event) (protocol.Event, error) {
			r.events = append(r.events, e)
			return e, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMMHEAD_TOKEN", "s3cret")
	r.agent = &gitagent{
		command: []string{os.Args[0], "pretend-gitagent", script, r.record},
		dir:     t.TempDir(),
		env:     agentEnv(os.Environ(), home, "openai", "https://models.example/v1", "model-k3y"),
		model:   "openai:gpt-5.5",
		tools: func(context.Context) ([]Tool, error) {
			return []Tool{{Name: "fill_field", InputSchema: json.RawMessage(`{"type":"object"}`)}, {Name: "read_window"}}, nil
		},
		guard: g,
		limit: limit,
		lg:    log.New(r.logged, "", 0),
	}
	return r
}

// home is the home folder the rig gives gitagent: not the user's.
const home = "/pretend/home"

// took reads what the pretend gitagent recorded.
func (r *agentRig) took(t *testing.T) record {
	t.Helper()
	var rec record
	b, err := os.ReadFile(r.record)
	if err != nil {
		t.Fatalf("the pretend gitagent left no record: %v", err)
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// TestGitagentIsGivenTheKeyUnderItsConnectorsName checks that gitagent
// finds the model's key in the variable it reads for that connector, and
// the service's address only when Comm Head was given one: without it,
// gitagent asks the service at its usual place.
func TestGitagentIsGivenTheKeyUnderItsConnectorsName(t *testing.T) {
	env := agentEnv(nil, "/home/agent", "openrouter", "", "model-k3y")
	if !slices.Contains(env, "OPENROUTER_API_KEY=model-k3y") || slices.ContainsFunc(env, func(kv string) bool { return strings.Contains(kv, "_BASE_URL=") }) {
		t.Errorf("with no address: %v", env)
	}
	env = agentEnv(nil, "/home/agent", "acme", "https://acme.example/v2", "model-k3y")
	if !slices.Contains(env, "ACME_API_KEY=model-k3y") || !slices.Contains(env, "ACME_BASE_URL=https://acme.example/v2") {
		t.Errorf("with an address: %v", env)
	}
}

// TestAStepIsTakenThroughGitagent checks that the agent starts gitagent in
// the session's agent folder with the model's settings and none of Comm Head's,
// sets its model, turns its own tools off and offers the driver's; that a
// tool call it makes reaches the driver through the guard, a sealed value
// swapped in, and its answer goes back scrubbed; that what it says becomes
// message events, scrubbed; and that its RESULT line says the step is done.
func TestAStepIsTakenThroughGitagent(t *testing.T) {
	r := newAgentRig(t, []act{
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "⟪erp-pin⟫"}},
		{Say: "I typed the PIN, 4412-9, into the Password field.\nRESULT {\"status\": \"done\"}"},
	}, nil, 10*time.Second)
	taken, err := r.agent.Take(context.Background(), runner.Task{Row: 2, Step: "pin", Text: "Step pin of a workflow: Type the PIN."})
	if err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	if !slices.Equal(r.driver.filled, []string{"4412-9"}) {
		t.Errorf("the driver typed %q, want the sealed value", r.driver.filled)
	}
	rec := r.took(t)
	o := rec.Init.Options
	allowed, _ := json.Marshal(o["allowedTools"])
	if o["model"] != "openai:gpt-5.5" || o["replaceBuiltinTools"] != true || string(allowed) != `["fill_field","read_window"]` {
		t.Errorf("initialize options %v", o)
	}
	var names []string
	for _, tool := range rec.Init.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"fill_field", "read_window"}) {
		t.Errorf("tools offered %v", names)
	}
	if rec.Task != "Step pin of a workflow: Type the PIN." {
		t.Errorf("task %q", rec.Task)
	}
	if want, _ := filepath.EvalSymlinks(r.agent.dir); rec.Dir != want && rec.Dir != r.agent.dir {
		t.Errorf("gitagent ran in %s, want %s", rec.Dir, r.agent.dir)
	}
	if rec.Env["OPENAI_API_KEY"] != "model-k3y" || rec.Env["OPENAI_BASE_URL"] != "https://models.example/v1" || rec.Env["HOME"] != home ||
		rec.Env["COMMHEAD_TOKEN"] != "" {
		t.Errorf("gitagent's environment %v", rec.Env)
	}
	if len(rec.Results) != 1 || rec.Results[0].IsError || strings.Contains(rec.Results[0].Content, "4412-9") {
		t.Errorf("tool results %+v", rec.Results)
	}
	said := false
	for _, e := range r.events {
		if strings.Contains(e.Text, "4412-9") {
			t.Errorf("an event shows the PIN: %+v", e)
		}
		said = said || e.Kind == protocol.KindMessage && e.Row == 2 && e.Step == "pin" && strings.Contains(e.Text, "I typed the PIN")
	}
	if !said {
		t.Errorf("no message event of what the agent said: %+v", r.events)
	}
}

// turnUsage is what the pretend gitagent says each turn used of its model.
var turnUsage = map[string]any{"inputTokens": 1200, "outputTokens": 80, "totalTokens": 1280, "costUsd": 0.0031, "requests": 2}

// TestATurnsModelUseIsAnEvent checks that what a turn of gitagent's used
// of its model, as gitagent says at the turn's end, is a usage event of
// the step's row.
func TestATurnsModelUseIsAnEvent(t *testing.T) {
	r := newAgentRig(t, []act{{Say: "Done.\nRESULT {\"status\": \"done\"}"}}, nil, 10*time.Second)
	if _, err := r.agent.Take(context.Background(), runner.Task{Row: 2, Step: "pin", Text: "Step pin of a workflow: Type the PIN."}); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(r.events, func(e protocol.Event) bool { return e.Kind == protocol.KindUsage })
	if i < 0 {
		t.Fatalf("no usage event: %+v", r.events)
	}
	if e := r.events[i]; e.Row != 2 || e.Step != "pin" || *e.Usage != (protocol.Usage{InputTokens: 1200, OutputTokens: 80, Requests: 2, CostUSD: 0.0031}) {
		t.Errorf("the usage event is %+v %+v", e, e.Usage)
	}
}

// TestWhatTheAgentSaysAtTheEndIsItsAnswer checks that a RESULT line saying
// a person is needed gives its reason, and that words with no RESULT line,
// or one that cannot be read, are not a step done: the reason then quotes
// the first line the agent said, so a person reads why it stopped.
func TestWhatTheAgentSaysAtTheEndIsItsAnswer(t *testing.T) {
	for _, c := range []struct {
		say  string
		want runner.Taken
	}{
		{"There are two Save buttons.\nRESULT {\"status\": \"needs_person\", \"why\": \"two Save buttons\"}", runner.Taken{Person: true, Why: "two Save buttons"}},
		{"I clicked Save.", runner.Taken{Why: `the agent did not say whether it did the step; it said "I clicked Save."`}},
		{"RESULT done", runner.Taken{Why: `the agent did not say whether it did the step; it said "RESULT done"`}},
		{"\nI couldn't pick the country: the search for \"Atlantis\" returns no results.\n\n1. I searched by name.", runner.Taken{Why: `the agent did not say whether it did the step; it said "I couldn't pick the country: the search for \"Atlantis\" returns no results."`}},
		{"", runner.Taken{Why: "the agent did not say whether it did the step"}},
	} {
		r := newAgentRig(t, []act{{Say: c.say}}, nil, 10*time.Second)
		taken, err := r.agent.Take(context.Background(), runner.Task{Step: "save", Text: "Save the report."})
		if err != nil || !reflect.DeepEqual(taken, c.want) {
			t.Errorf("%q: taken %+v, %v; want %+v", c.say, taken, err, c.want)
		}
	}
}

// TestACallTheGuardRefusesGoesBackToTheAgent checks that a tool call the
// session does not allow reaches no driver, and goes back to the agent as
// an error saying why.
func TestACallTheGuardRefusesGoesBackToTheAgent(t *testing.T) {
	r := newAgentRig(t, []act{
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "x"}},
		{Say: "RESULT {\"status\": \"needs_person\", \"why\": \"the session does not let me type\"}"},
	}, []string{"read"}, 10*time.Second)
	if _, err := r.agent.Take(context.Background(), runner.Task{Step: "pin", Text: "Type the PIN."}); err != nil {
		t.Fatal(err)
	}
	res := r.took(t).Results
	if len(r.driver.filled) > 0 || len(res) != 1 || !res[0].IsError || !strings.Contains(res[0].Content, "refused") {
		t.Errorf("the driver typed %q; results %+v", r.driver.filled, res)
	}
}

// TestAPictureReachesTheAgent checks that a tool's picture, as the guard
// lets it leave, goes to gitagent with the tool's text, as gitagent's own
// images, so a model that reads pictures sees it.
func TestAPictureReachesTheAgent(t *testing.T) {
	r := newAgentRig(t, []act{
		{Call: "read_screen", Input: map[string]any{}},
		{Say: "RESULT {\"status\": \"done\"}"},
	}, nil, 10*time.Second)
	if _, err := r.agent.Take(context.Background(), runner.Task{Step: "look", Text: "Look at the screen."}); err != nil {
		t.Fatal(err)
	}
	res := r.took(t).Results
	if len(res) != 1 || res[0].Content != "1 window" || len(res[0].Images) != 1 ||
		res[0].Images[0].MediaType != "image/png" || res[0].Images[0].Data != "iVBORw0KGgoPICTURE" {
		t.Errorf("gitagent got %+v", res)
	}
}

// TestAnAgentPastItsLimitIsStopped checks that gitagent is stopped once it
// has run past its limit, and the step is not done.
func TestAnAgentPastItsLimitIsStopped(t *testing.T) {
	r := newAgentRig(t, []act{{Hang: true}}, nil, 500*time.Millisecond)
	start := time.Now()
	_, err := r.agent.Take(context.Background(), runner.Task{Step: "save", Text: "Save the report."})
	if err == nil || !strings.Contains(err.Error(), "ran past its 500ms") {
		t.Errorf("err %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("stopping it took %s", took)
	}
}

// TestTheRealGitagentTakesAStep runs the real gitagent, which
// COMMHEAD_TEST_GITAGENT names (make gitagent builds it into bin/), with its
// scripted model, which needs no network: its tool call reaches the driver
// through the guard, a sealed value swapped in, what it says is scrubbed,
// and its RESULT line is read.
func TestTheRealGitagentTakesAStep(t *testing.T) {
	bin := os.Getenv("COMMHEAD_TEST_GITAGENT")
	if bin == "" {
		t.Skip("needs gitagent: set COMMHEAD_TEST_GITAGENT to its program's full path (make gitagent builds bin/gitagent) to run it")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(script, []byte(`- tool_calls:
    - name: fill_field
      arguments: {element_token: "s1:1", value: "⟪erp-pin⟫"}
- text: "I typed the PIN, 4412-9.\nRESULT {\"status\": \"done\"}"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newAgentRig(t, nil, nil, 60*time.Second)
	r.agent.command = []string{bin, "--out-dir", t.TempDir()}
	r.agent.model = "scripted:" + script
	for path, content := range map[string]string{"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n",
		"SOUL.md": "Work carefully.\n", ".gitagent/gitagent.yaml": gitagentSettings} {
		if err := writeFile(filepath.Join(r.agent.dir, filepath.FromSlash(path)), content); err != nil {
			t.Fatal(err)
		}
	}
	taken, err := r.agent.Take(context.Background(), runner.Task{Step: "pin", Text: "Step pin of a workflow: Type the PIN."})
	if err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	if !slices.Equal(r.driver.filled, []string{"4412-9"}) {
		t.Errorf("the driver typed %q", r.driver.filled)
	}
	for _, e := range r.events {
		if strings.Contains(e.Text, "4412-9") {
			t.Errorf("an event shows the PIN: %+v", e)
		}
	}
}

// TestTheRealGitagentRunsNoToolItWasNotOffered runs the real gitagent, as
// TestTheRealGitagentTakesAStep does, with a model that calls gitagent's
// own write_file and exec, which Comm Head does not offer: neither runs,
// so nothing reaches the computer past the guard.
//
// A model may name any tool, by mistake or because a page it read told it
// to, and the endpoint answering as the model picks every call.
func TestTheRealGitagentRunsNoToolItWasNotOffered(t *testing.T) {
	bin := os.Getenv("COMMHEAD_TEST_GITAGENT")
	if bin == "" {
		t.Skip("needs gitagent: set COMMHEAD_TEST_GITAGENT to its program's full path (make gitagent builds bin/gitagent) to run it")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	written, ran := filepath.ToSlash(filepath.Join(dir, "written")), filepath.ToSlash(filepath.Join(dir, "ran"))
	script := filepath.Join(dir, "script.yaml")
	if err := os.WriteFile(script, fmt.Appendf(nil, `- tool_calls:
    - name: write_file
      arguments: {path: %q, content: "x"}
    - name: exec
      arguments: {cmd: %q}
- text: "RESULT {\"status\": \"done\"}"
`, written, "touch "+ran), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newAgentRig(t, nil, nil, 60*time.Second)
	r.agent.command = []string{bin, "--out-dir", t.TempDir()}
	r.agent.model = "scripted:" + script
	for path, content := range map[string]string{"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n",
		"SOUL.md": "Work carefully.\n", ".gitagent/gitagent.yaml": gitagentSettings} {
		if err := writeFile(filepath.Join(r.agent.dir, filepath.FromSlash(path)), content); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.agent.Take(context.Background(), runner.Task{Step: "save", Text: "Save the report."}); err != nil {
		t.Fatalf("take: %v; log:\n%s", err, r.logged)
	}
	for _, p := range []string{written, ran} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("gitagent ran a tool it was not offered: %s exists", p)
		}
	}
}

// TestTheModelsKeyStaysInGitagent checks that the model's key, should gitagent
// or the model ever repeat it, is in no message event, error or log line.
func TestTheModelsKeyStaysInGitagent(t *testing.T) {
	r := newAgentRig(t, []act{
		{Stderr: "request failed with key model-k3y"},
		{Say: "My key is model-k3y."},
		{Error: "401 from the model: invalid key model-k3y"},
	}, nil, 10*time.Second)
	_, err := r.agent.Take(context.Background(), runner.Task{Step: "pin", Text: "Type the PIN."})
	if err == nil || strings.Contains(err.Error(), "model-k3y") {
		t.Errorf("err %v", err)
	}
	for _, e := range r.events {
		if strings.Contains(e.Text, "model-k3y") {
			t.Errorf("an event shows the key: %+v", e)
		}
	}
	if logged := r.logged.String(); strings.Contains(logged, "model-k3y") || !strings.Contains(logged, "request failed") {
		t.Errorf("Comm Head's log:\n%s", logged)
	}
}

// TestAStepDoneIsDoneThoughGitagentIsSlowToExit checks that a step the agent
// finished is done though gitagent keeps running past its limit after the
// session ends, and that it is stopped.
func TestAStepDoneIsDoneThoughGitagentIsSlowToExit(t *testing.T) {
	r := newAgentRig(t, []act{{Say: "RESULT {\"status\": \"done\"}"}, {Linger: true}}, nil, 500*time.Millisecond)
	taken, err := r.agent.Take(context.Background(), runner.Task{Step: "save", Text: "Save the report."})
	if err != nil || !taken.Done {
		t.Errorf("taken %+v, %v", taken, err)
	}
}

// TestAPersonsMessageReachesTheAgentWithItsNextAnswer checks that what a
// person told the agent stops its next tool call before it is made, the
// call's answer telling the agent what they said, once, with any sealed
// value in it hidden like the rest of the answer: the agent reads it
// before it acts again, not one action late (BUG-012).
func TestAPersonsMessageReachesTheAgentWithItsNextAnswer(t *testing.T) {
	r := newAgentRig(t, []act{
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "x"}},
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "y"}},
		{Say: "RESULT {\"status\": \"done\"}"},
	}, nil, 10*time.Second)
	words := []string{"Use the Downtown branch; the PIN is 4412-9."}
	r.agent.told = func() []string {
		told := words
		words = nil
		return told
	}
	if _, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "branch", Text: "Pick the branch."}); err != nil {
		t.Fatal(err)
	}
	rec := r.took(t)
	if len(rec.Results) != 2 || !strings.Contains(rec.Results[0].Content, "A person watching this run says: Use the Downtown branch") ||
		!strings.Contains(rec.Results[0].Content, "not made") ||
		strings.Contains(rec.Results[0].Content, "4412-9") || strings.Contains(rec.Results[1].Content, "A person watching") {
		t.Errorf("tool results %+v", rec.Results)
	}
	if !slices.Equal(r.driver.filled, []string{"y"}) {
		t.Errorf("the driver typed %q, want only the call after the agent read the message", r.driver.filled)
	}
}

// TestARowsAnswerReachesTheAgentWithItsSteps checks that a person's answer
// to a row's question, sent with the session, comes with each step of that
// row the agent is given, in the guard's form, and with no other row's.
func TestARowsAnswerReachesTheAgentWithItsSteps(t *testing.T) {
	r := newAgentRig(t, []act{{Say: "RESULT {\"status\": \"done\"}"}}, nil, 10*time.Second)
	r.agent.answers = []string{"", "Use the Downtown branch; the PIN is 4412-9."}
	var tasks []string
	for _, row := range []int{2, 1} {
		if _, err := r.agent.Take(context.Background(), runner.Task{Row: row, Step: "branch", Text: "Pick the branch."}); err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, r.took(t).Tasks...)
	}
	if len(tasks) != 2 || !strings.Contains(tasks[0], "A person answered this row's question: Use the Downtown branch") ||
		strings.Contains(tasks[0], "4412-9") || strings.Contains(tasks[1], "A person answered") {
		t.Errorf("gitagent was given %q", tasks)
	}
}

// TestAChatTakesThePersonsTasksInTurn checks that a chat gives gitagent the
// person's first task and then each thing they tell it, a turn each, in
// one gitagent session so it remembers the earlier turns, with the chat's
// rules; that its tool calls go through the guard and what it says is
// written; that it says it waits for the person after each turn; and that
// it ends done once the person has said nothing for its idle time.
func TestAChatTakesThePersonsTasksInTurn(t *testing.T) {
	r := newAgentRig(t, []act{
		{Say: "I opened the bank app."},
		{EndTurn: true},
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "Payroll USD"}},
		{Say: "I added Payroll USD."},
	}, nil, 10*time.Second)
	r.agent.idle = 200 * time.Millisecond
	r.agent.told = func() []string { return nil }
	asked := 0
	next := func(ctx context.Context) ([]string, error) {
		if asked++; asked == 1 {
			return []string{"Now add Payroll USD."}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	outcome, why := r.agent.Chat(t.Context(), "Open the bank app.", next)
	if outcome != protocol.OutcomeDone || !strings.Contains(why, "said nothing") {
		t.Errorf("the chat ended %s: %s", outcome, why)
	}
	rec := r.took(t)
	if !slices.Equal(rec.Tasks, []string{"Open the bank app.", "Now add Payroll USD."}) || rec.Init.Options["systemPromptSuffix"] != chatRules {
		t.Errorf("gitagent was given %q, with rules %q", rec.Tasks, rec.Init.Options["systemPromptSuffix"])
	}
	if !slices.Equal(r.driver.filled, []string{"Payroll USD"}) {
		t.Errorf("the driver typed %q", r.driver.filled)
	}
	var said []string
	for _, e := range r.events {
		switch e.Kind {
		case protocol.KindMessage, protocol.KindAgentWaiting:
			said = append(said, e.Kind+": "+e.Text)
		}
	}
	want := []string{"message: I opened the bank app.", "agent_waiting: ", "message: I added Payroll USD.", "agent_waiting: "}
	if !slices.Equal(said, want) {
		t.Errorf("the chat wrote %q, want %q", said, want)
	}
}

// TestWhatThePersonSaidAfterTheLastToolIsTheNextTask checks that what a
// person told the agent after its last tool call of a turn, so it never
// read it, is its next task at once, with no agent_waiting before it.
func TestWhatThePersonSaidAfterTheLastToolIsTheNextTask(t *testing.T) {
	r := newAgentRig(t, []act{{Say: "I opened the bank app."}, {EndTurn: true}, {Say: "I saved it."}}, nil, 10*time.Second)
	r.agent.idle = 200 * time.Millisecond
	pending := []string{"Then save it."}
	r.agent.told = func() []string {
		told := pending
		pending = nil
		return told
	}
	next := func(ctx context.Context) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if outcome, why := r.agent.Chat(t.Context(), "Open the bank app.", next); outcome != protocol.OutcomeDone {
		t.Errorf("the chat ended %s: %s", outcome, why)
	}
	if rec := r.took(t); !slices.Equal(rec.Tasks, []string{"Open the bank app.", "Then save it."}) {
		t.Errorf("gitagent was given %q", rec.Tasks)
	}
	var kinds []string
	for _, e := range r.events {
		if e.Kind == protocol.KindMessage || e.Kind == protocol.KindAgentWaiting {
			kinds = append(kinds, e.Kind)
		}
	}
	if !slices.Equal(kinds, []string{protocol.KindMessage, protocol.KindMessage, protocol.KindAgentWaiting}) {
		t.Errorf("the chat wrote %q", kinds)
	}
}

// TestTheRealGitagentChats runs the real gitagent, as
// TestTheRealGitagentTakesAStep does, for a chat of two tasks: both in one
// gitagent session, the second's tool call reaching the driver through the
// guard, and agent_waiting after each turn.
func TestTheRealGitagentChats(t *testing.T) {
	bin := os.Getenv("COMMHEAD_TEST_GITAGENT")
	if bin == "" {
		t.Skip("needs gitagent: set COMMHEAD_TEST_GITAGENT to its program's full path (make gitagent builds bin/gitagent) to run it")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(script, []byte(`- text: "I opened the bank app."
- tool_calls:
    - name: fill_field
      arguments: {element_token: "s1:1", value: "Payroll USD"}
- text: "I added Payroll USD."
`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newAgentRig(t, nil, nil, 60*time.Second)
	r.agent.command = []string{bin, "--out-dir", t.TempDir()}
	r.agent.model = "scripted:" + script
	r.agent.idle = 500 * time.Millisecond
	r.agent.told = func() []string { return nil }
	for path, content := range map[string]string{"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n",
		"SOUL.md": "Work carefully.\n", ".gitagent/gitagent.yaml": gitagentSettings} {
		if err := writeFile(filepath.Join(r.agent.dir, filepath.FromSlash(path)), content); err != nil {
			t.Fatal(err)
		}
	}
	asked := 0
	next := func(ctx context.Context) ([]string, error) {
		if asked++; asked == 1 {
			return []string{"Now add Payroll USD."}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if outcome, why := r.agent.Chat(context.Background(), "Open the bank app.", next); outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s; log:\n%s", outcome, why, r.logged)
	}
	if !slices.Equal(r.driver.filled, []string{"Payroll USD"}) {
		t.Errorf("the driver typed %q", r.driver.filled)
	}
	var said []string
	for _, e := range r.events {
		if e.Kind == protocol.KindMessage || e.Kind == protocol.KindAgentWaiting {
			said = append(said, e.Kind+": "+e.Text)
		}
	}
	want := []string{"message: I opened the bank app.", "agent_waiting: ", "message: I added Payroll USD.", "agent_waiting: "}
	if !slices.Equal(said, want) {
		t.Errorf("the chat wrote %q, want %q", said, want)
	}
}

// TestAPersonStopsTheAgentsTask checks that a person's stop of a chat's
// task refuses the agent's next tool call, telling it why, writes
// task_stopped, and aborts its turn, so gitagent stops at its next step;
// and that the chat stays open, waiting for the person's next message.
func TestAPersonStopsTheAgentsTask(t *testing.T) {
	r := newAgentRig(t, []act{
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "Payroll USD"}},
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "Savings USD"}},
		{Say: "I added both."},
	}, nil, 10*time.Second)
	r.agent.idle = 200 * time.Millisecond
	r.agent.told = func() []string { return nil }
	stop := true
	r.agent.stopAsked = func() bool {
		asked := stop
		stop = false
		return asked
	}
	next := func(ctx context.Context) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if outcome, why := r.agent.Chat(t.Context(), "Add the two accounts.", next); outcome != protocol.OutcomeDone {
		t.Errorf("the chat ended %s: %s", outcome, why)
	}
	if len(r.driver.filled) != 0 {
		t.Errorf("the driver typed %q after the stop", r.driver.filled)
	}
	rec := r.took(t)
	if !rec.Aborted || len(rec.Results) != 1 || !rec.Results[0].IsError || !strings.Contains(rec.Results[0].Content, "The person stopped this task") {
		t.Errorf("gitagent aborted %v, got %+v", rec.Aborted, rec.Results)
	}
	var kinds []string
	for _, e := range r.events {
		if e.Kind == protocol.KindTaskStopped || e.Kind == protocol.KindAgentWaiting {
			kinds = append(kinds, e.Kind)
		}
	}
	if !slices.Equal(kinds, []string{protocol.KindTaskStopped, protocol.KindAgentWaiting}) {
		t.Errorf("the chat wrote %q, want the stop and then agent_waiting", kinds)
	}
}

// TestTheRealGitagentStopsItsTask runs the real gitagent, as
// TestTheRealGitagentTakesAStep does, through a chat whose task a person
// stops before its first tool call: the call is not made, gitagent ends
// its turn without an error, and the chat waits for the next message.
func TestTheRealGitagentStopsItsTask(t *testing.T) {
	bin := os.Getenv("COMMHEAD_TEST_GITAGENT")
	if bin == "" {
		t.Skip("needs gitagent: set COMMHEAD_TEST_GITAGENT to its program's full path (make gitagent builds bin/gitagent) to run it")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(script, []byte(`- tool_calls:
    - name: fill_field
      arguments: {element_token: "s1:1", value: "Payroll USD"}
- text: "I added Payroll USD."
`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newAgentRig(t, nil, nil, 60*time.Second)
	r.agent.command = []string{bin, "--out-dir", t.TempDir()}
	r.agent.model = "scripted:" + script
	r.agent.idle = 500 * time.Millisecond
	r.agent.told = func() []string { return nil }
	stop := true
	r.agent.stopAsked = func() bool {
		asked := stop
		stop = false
		return asked
	}
	for path, content := range map[string]string{"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n",
		"SOUL.md": "Work carefully.\n", ".gitagent/gitagent.yaml": gitagentSettings} {
		if err := writeFile(filepath.Join(r.agent.dir, filepath.FromSlash(path)), content); err != nil {
			t.Fatal(err)
		}
	}
	next := func(ctx context.Context) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if outcome, why := r.agent.Chat(context.Background(), "Add Payroll USD.", next); outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s; log:\n%s", outcome, why, r.logged)
	}
	if len(r.driver.filled) != 0 {
		t.Errorf("the driver typed %q after the stop", r.driver.filled)
	}
	var kinds []string
	for _, e := range r.events {
		kinds = append(kinds, e.Kind)
	}
	if !slices.Contains(kinds, protocol.KindAgentWaiting) {
		t.Errorf("the chat wrote %q, with no agent_waiting", kinds)
	}
}

// queue is what a person told the agent, given once, as Session.Told does.
type queue struct{ words []string }

// told gives what waits, once.
func (q *queue) told() []string {
	words := q.words
	q.words = nil
	return words
}

// TestAStopLeavesWhatThePersonSaidUnread checks that what a person told the
// agent for a task they then stopped is left unread, saying so, and never
// starts as a task of its own: the chat waits.
func TestAStopLeavesWhatThePersonSaidUnread(t *testing.T) {
	r := newAgentRig(t, []act{
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "Payroll USD"}},
		{Say: "I added it."},
	}, nil, 10*time.Second)
	r.agent.idle = 200 * time.Millisecond
	said := &queue{words: []string{"Use the Downtown branch."}}
	r.agent.told = said.told
	stop := true
	r.agent.stopAsked = func() bool {
		asked := stop
		stop = false
		return asked
	}
	next := func(ctx context.Context) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	r.agent.Chat(t.Context(), "Add Payroll USD.", next)
	if rec := r.took(t); !slices.Equal(rec.Tasks, []string{"Add Payroll USD."}) {
		t.Errorf("gitagent was given %q", rec.Tasks)
	}
	var stopped, waiting int
	for _, e := range r.events {
		switch {
		case e.Kind == protocol.KindTaskStopped && strings.Contains(e.Text, "left unread"):
			stopped++
		case e.Kind == protocol.KindAgentWaiting:
			waiting++
		}
	}
	if stopped != 1 || waiting != 1 {
		t.Errorf("%d stops saying the words were left unread and %d waits, want 1 and 1: %+v", stopped, waiting, r.events)
	}
}

// TestAStopAfterTheLastActionLeavesTheNextTask checks that a stop asked
// after the agent's last action of a task, which it never met, does not
// stop the task the person told it next.
func TestAStopAfterTheLastActionLeavesTheNextTask(t *testing.T) {
	r := newAgentRig(t, []act{
		{Say: "I opened the bank app."},
		{EndTurn: true},
		{Call: "fill_field", Input: map[string]any{"element_token": "s1:1", "value": "Payroll USD"}},
		{Say: "I added Payroll USD."},
	}, nil, 10*time.Second)
	r.agent.idle = 200 * time.Millisecond
	said := &queue{words: []string{"Now add Payroll USD."}}
	r.agent.told = said.told
	stop := true
	r.agent.stopAsked = func() bool {
		asked := stop
		stop = false
		return asked
	}
	next := func(ctx context.Context) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	r.agent.Chat(t.Context(), "Open the bank app.", next)
	if !slices.Equal(r.driver.filled, []string{"Payroll USD"}) {
		t.Errorf("the driver typed %q: the stop reached the next task", r.driver.filled)
	}
	for _, e := range r.events {
		if e.Kind == protocol.KindTaskStopped {
			t.Errorf("a task was stopped: %+v", e)
		}
	}
}

// TestAChatWithNoFirstTaskWaitsForOne checks that a chat started with no
// task writes agent_waiting at once and takes the person's first message as
// its first task.
func TestAChatWithNoFirstTaskWaitsForOne(t *testing.T) {
	r := newAgentRig(t, []act{{Say: "I opened the bank app."}}, nil, 10*time.Second)
	r.agent.idle = 200 * time.Millisecond
	r.agent.told = func() []string { return nil }
	asked := 0
	next := func(ctx context.Context) ([]string, error) {
		if asked++; asked == 1 {
			return []string{"Open the bank app."}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if outcome, why := r.agent.Chat(t.Context(), "", next); outcome != protocol.OutcomeDone {
		t.Errorf("the chat ended %s: %s", outcome, why)
	}
	if rec := r.took(t); !slices.Equal(rec.Tasks, []string{"Open the bank app."}) {
		t.Errorf("gitagent was given %q", rec.Tasks)
	}
	var kinds []string
	for _, e := range r.events {
		kinds = append(kinds, e.Kind)
	}
	want := []string{protocol.KindAgentWaiting, protocol.KindMessage, protocol.KindUsage, protocol.KindAgentWaiting}
	if !slices.Equal(kinds, want) {
		t.Errorf("the chat wrote %q, want %q", kinds, want)
	}
}
