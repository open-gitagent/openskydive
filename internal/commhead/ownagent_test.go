// Tests for the agent Comm Head runs itself, in Comm Head's own loop: a step
// taken and a chat held over its model's completions, against a pretend model service
// that plays a script of replies.

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// modelReply is one reply of the pretend model service: words, or a tool call,
// given after Delay.
type modelReply struct {
	Say   string
	Call  string
	Args  string
	Delay time.Duration
}

// pretendModel answers each completion with the next reply of its script,
// and keeps each call's body.
type pretendModel struct {
	mu     sync.Mutex
	script []modelReply
	asked  []map[string]any
}

// ServeHTTP answers one completion, for the model gpt-5.5 with the key
// model-k3y, as Chat Completions do.
func (p *pretendModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer model-k3y" ||
		json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "gpt-5.5" {
		http.Error(w, `{"detail":"bad call"}`, http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	p.asked = append(p.asked, body)
	next := modelReply{Say: "RESULT {\"status\": \"done\"}"}
	if len(p.script) > 0 {
		next, p.script = p.script[0], p.script[1:]
	}
	p.mu.Unlock()
	select {
	case <-time.After(next.Delay):
	case <-r.Context().Done():
		return
	}
	message := map[string]any{"role": "assistant", "content": next.Say}
	if next.Call != "" {
		message["content"] = nil
		message["tool_calls"] = []any{map[string]any{"id": "call-" + next.Call, "type": "function",
			"function": map[string]string{"name": next.Call, "arguments": next.Args}}}
	}
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": message}},
		"usage": map[string]int{"prompt_tokens": 300, "completion_tokens": 20}})
}

// modelRig is Comm Head's own agent on a pretend driver and a pretend
// model service, with the events it wrote.
type modelRig struct {
	lz     *pretendModel
	driver *signInDriver
	agent  *ownAgent
	events []protocol.Event
}

// newModelRig makes one whose model service replies with script.
func newModelRig(t *testing.T, script []modelReply) *modelRig {
	t.Helper()
	r := &modelRig{lz: &pretendModel{script: script}, driver: &signInDriver{}}
	srv := httptest.NewServer(r.lz)
	t.Cleanup(srv.Close)
	g, err := guard.New(r.driver, guard.Rules{Sealed: map[string]string{"erp-pin": "4412-9"}, Hidden: map[string]string{"openai-api-key": "model-k3y"}},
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
	r.agent = &ownAgent{client: model.OpenAI(srv.URL, "model-k3y"), model: "gpt-5.5",
		instructions: "You are the bank's operator.",
		tools: func(context.Context) ([]Tool, error) {
			return []Tool{{Name: "fill_field", Description: "Types into a field.", InputSchema: json.RawMessage(`{"type":"object"}`)}, {Name: "read_screen"}}, nil
		},
		guard: g, limit: 10 * time.Second, idle: 100 * time.Millisecond, lg: discard, told: func() []string { return nil }}
	return r
}

// TestAStepIsTakenInItsOwnLoop checks that Comm Head's own agent asks
// its model with the definition's instructions and the step's
// rules, offering the driver's tools; that a call it asks for reaches the
// driver through the guard, a sealed value swapped in, its answer going
// back scrubbed, and a picture as an image; that what it says is a
// message event and what it used a usage event; and that its RESULT line
// says the step is done.
func TestAStepIsTakenInItsOwnLoop(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪erp-pin⟫"}`},
		{Call: "read_screen", Args: `{}`},
		{Say: "I typed the PIN, 4412-9.\nRESULT {\"status\": \"done\"}"},
	})
	taken, err := r.agent.Take(context.Background(), runner.Task{Row: 2, Step: "pin", Text: "Step pin of a workflow: Type the PIN."})
	if err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	if !slices.Equal(r.driver.filled, []string{"4412-9"}) {
		t.Errorf("the driver typed %q, want the sealed value", r.driver.filled)
	}
	first, _ := json.Marshal(r.lz.asked[0])
	for _, want := range []string{"You are the bank's operator.", "Never do a step listed as still to come", "as Finish, Submit or Send", "Step pin of a workflow: Type the PIN.", `"name":"fill_field"`} {
		if !strings.Contains(string(first), want) {
			t.Errorf("the first call did not hold %q:\n%s", want, first)
		}
	}
	last, _ := json.Marshal(r.lz.asked[2])
	if strings.Contains(string(last), "4412-9") || !strings.Contains(string(last), `"tool_call_id":"call-fill_field"`) ||
		!strings.Contains(string(last), "data:image/png;base64,iVBORw0KGgoPICTURE") {
		t.Errorf("the last call:\n%s", last)
	}
	var kinds []string
	for _, e := range r.events {
		if strings.Contains(e.Text, "4412-9") {
			t.Errorf("an event shows the PIN: %+v", e)
		}
		if e.Kind == protocol.KindMessage || e.Kind == protocol.KindUsage {
			kinds = append(kinds, e.Kind)
		}
	}
	if !slices.Equal(kinds, []string{protocol.KindMessage, protocol.KindUsage}) {
		t.Errorf("events %q, want what it said, then what it used", kinds)
	}
	if u := r.events[len(r.events)-1].Usage; u == nil || u.InputTokens != 900 || u.Requests != 3 {
		t.Errorf("usage %+v, want the three calls' tokens", u)
	}
}

// TestAChatIsHeldInItsOwnLoop checks that a chat in Comm Head's own loop
// keeps its turns in one conversation: the person's second task comes
// after the agent's first answer, then the chat waits and ends done.
func TestAChatIsHeldInItsOwnLoop(t *testing.T) {
	r := newModelRig(t, []modelReply{{Say: "I opened the bank app."}, {Say: "I searched for Payroll."}})
	told := [][]string{{"Search for Payroll."}}
	outcome, why := r.agent.Chat(context.Background(), "Open the bank app.", func(context.Context) ([]string, error) {
		if len(told) == 0 {
			return nil, context.DeadlineExceeded
		}
		next := told[0]
		told = told[1:]
		return next, nil
	})
	if outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s", outcome, why)
	}
	second, _ := json.Marshal(r.lz.asked[1]["messages"])
	if !strings.Contains(string(second), "Open the bank app.") || !strings.Contains(string(second), "I opened the bank app.") ||
		!strings.Contains(string(second), "Search for Payroll.") {
		t.Errorf("the second turn's conversation:\n%s", second)
	}
}

// TestWhatTheAgentDidIsKeptAsARecordingKeepsIt checks that the actions the
// agent makes are kept, in order, as a recording keeps a person's: each
// element by what the agent's read of its window named it, a sealed value
// as its reference, a click's button and count as it gave them; and that a
// call the guard refused, which did nothing, is not kept.
func TestWhatTheAgentDidIsKeptAsARecordingKeepsIt(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "read_window", Args: `{"window_id":7}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪no-such-pin⟫"}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪erp-pin⟫"}`},
		{Call: "click_element", Args: `{"element_token":"s1:1","button":"right","count":2}`},
		{Call: "send_key", Args: `{"element_token":"s1:1","key":"enter"}`},
		{Say: "Done.\nRESULT {\"status\": \"done\"}"},
	})
	taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."})
	if err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	password := protocol.Target{Window: "Sign In", App: "Finance", Role: "textbox", Name: "Password"}
	want := []protocol.Captured{
		{Kind: protocol.CapturedSet, Target: password, Matches: 1, Value: "⟪erp-pin⟫"},
		{Kind: protocol.CapturedClick, Target: password, Matches: 1, Button: "right", Count: 2},
		{Kind: protocol.CapturedPress, Target: password, Matches: 1, Value: "enter"},
	}
	got, _ := json.Marshal(taken.Did)
	wanted, _ := json.Marshal(want)
	if string(got) != string(wanted) {
		t.Errorf("the agent did\n%s\nwant\n%s", got, wanted)
	}
}

// TestWhatTheAgentDidIsKeptWholeOrNotAtAll checks that once the agent
// makes an action no step can say, such as keys typed with type_keys, a
// batch, or an action on an element no read named, nothing it did for that
// step is kept, so no fix leaves out a step the agent needed; and that the
// next step it takes is kept afresh.
func TestWhatTheAgentDidIsKeptWholeOrNotAtAll(t *testing.T) {
	for _, unsaid := range []modelReply{
		{Call: "type_keys", Args: `{"element_token":"s1:1","text":"x"}`},
		{Call: "run_batch", Args: `{"steps":[{"tool":"click_element","args":{"element_token":"s1:1"}}]}`},
		{Call: "fill_field", Args: `{"element_token":"s9:9","value":"x"}`},
		{Call: "click_element", Args: `{"element_token":"s1:1","modifiers":["ctrl"]}`},
	} {
		r := newModelRig(t, []modelReply{
			{Call: "read_window", Args: `{"window_id":7}`},
			{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪erp-pin⟫"}`},
			unsaid,
			{Call: "send_key", Args: `{"element_token":"s1:1","key":"enter"}`},
			{Say: "RESULT {\"status\": \"done\"}"},
			{Call: "read_window", Args: `{"window_id":7}`},
			{Call: "send_key", Args: `{"element_token":"s1:1","key":"tab"}`},
			{Say: "RESULT {\"status\": \"done\"}"},
		})
		taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."})
		if err != nil || !taken.Done || taken.Did != nil {
			t.Errorf("after %s: taken %+v, %v; want done, with nothing kept", unsaid.Call, taken, err)
		}
		taken, err = r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "next", Text: "Step next: Go on."})
		if err != nil || len(taken.Did) != 1 || taken.Did[0].Value != "tab" {
			t.Errorf("the next step, after %s: taken %+v, %v", unsaid.Call, taken, err)
		}
	}
}

// TestALongConversationKeepsItsLastPictureAndItsNewestToolAnswers checks
// that Comm Head's own loop sends each completion the newest picture alone, and
// the tools' answers only as far back as its budget for them, an older
// answer then saying it was left out, so a long turn or chat does not
// grow until the model refuses it.
func TestALongConversationKeepsItsLastPictureAndItsNewestToolAnswers(t *testing.T) {
	was := keptToolText
	keptToolText = 10
	t.Cleanup(func() { keptToolText = was })
	r := newModelRig(t, []modelReply{
		{Call: "read_screen", Args: `{}`},
		{Call: "read_screen", Args: `{}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"a"}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"b"}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"c"}`},
		{Say: "RESULT {\"status\": \"done\"}"},
	})
	if taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	last, _ := json.Marshal(r.lz.asked[len(r.lz.asked)-1]["messages"])
	if n := strings.Count(string(last), "data:image/png"); n != 1 {
		t.Errorf("the last call sent %d pictures, want the newest alone:\n%s", n, last)
	}
	if !strings.Contains(string(last), leftOut) || !strings.Contains(string(last), `"content":"done","role":"tool","tool_call_id":"call-fill_field"`) {
		t.Errorf("the last call's tool answers:\n%s", last)
	}
	if first, _ := json.Marshal(r.lz.asked[2]["messages"]); strings.Count(string(first), "data:image/png") != 1 {
		t.Errorf("the picture was not sent while it was the newest:\n%s", first)
	}
}

// TestTheOwnLoopAnswersACallItCannotMake checks that a call whose
// arguments are not JSON, and a call of a tool the driver does not have,
// go back to the agent as failed calls saying why, the second recorded as
// refused, and the step goes on.
func TestTheOwnLoopAnswersACallItCannotMake(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":`},
		{Call: "format_disk", Args: `{}`},
		{Say: "RESULT {\"status\": \"done\"}"},
	})
	if taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	last, _ := json.Marshal(r.lz.asked[2]["messages"])
	for _, want := range []string{"The call failed: the arguments are not a JSON object", "The call failed: refused by the guard: format_disk is not one of the driver's tools"} {
		if !strings.Contains(string(last), want) {
			t.Errorf("the agent was not told %q:\n%s", want, last)
		}
	}
	if !slices.ContainsFunc(r.events, func(e protocol.Event) bool {
		return e.Kind == protocol.KindToolCall && e.Tool == "format_disk" && e.Decision == protocol.DecisionRefuse
	}) {
		t.Errorf("the refused call is not recorded: %+v", r.events)
	}
	if len(r.driver.filled) != 0 {
		t.Errorf("the driver was called: %q", r.driver.filled)
	}
}

// TestTheOwnLoopStopsAModelThatNeverAnswers checks that a model that
// keeps calling tools is stopped after maxRounds completions, saying so.
func TestTheOwnLoopStopsAModelThatNeverAnswers(t *testing.T) {
	script := make([]modelReply, maxRounds+1)
	for i := range script {
		script[i] = modelReply{Call: "find_windows", Args: `{}`}
	}
	r := newModelRig(t, script)
	_, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."})
	if err == nil || !strings.Contains(err.Error(), "called tools 60 times without an answer") || len(r.lz.asked) != maxRounds {
		t.Errorf("after %d completions: %v", len(r.lz.asked), err)
	}
}

// TestTheOwnLoopStopsAStepPastItsLimit checks that a step whose model
// is still thinking past the step's limit is stopped, saying so.
func TestTheOwnLoopStopsAStepPastItsLimit(t *testing.T) {
	r := newModelRig(t, []modelReply{{Say: "RESULT {\"status\": \"done\"}", Delay: 5 * time.Second}})
	r.agent.limit = 200 * time.Millisecond
	start := time.Now()
	_, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."})
	if err == nil || !strings.Contains(err.Error(), "the agent ran past its 200ms") || time.Since(start) > 3*time.Second {
		t.Errorf("after %s: %v", time.Since(start), err)
	}
}

// TestAPersonStopsTheAgentsTaskInItsOwnLoop checks that a person's stop
// of a chat's task in Comm Head's own loop refuses the agent's next call, writes
// task_stopped, ends the turn there, and leaves the chat waiting for the
// person's next task, as in gitagent.
func TestAPersonStopsTheAgentsTaskInItsOwnLoop(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"first"}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"second"}`},
		{Say: "I stopped."},
	})
	calls := 0
	r.agent.stopAsked = func() bool { calls++; return calls == 2 }
	outcome, why := r.agent.Chat(context.Background(), "Fill the form.", func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded // the person says nothing more
	})
	if outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s", outcome, why)
	}
	if !slices.Equal(r.driver.filled, []string{"first"}) {
		t.Errorf("the driver typed %q, want the first value alone", r.driver.filled)
	}
	var kinds []string
	for _, e := range r.events {
		if e.Kind == protocol.KindTaskStopped || e.Kind == protocol.KindAgentWaiting {
			kinds = append(kinds, e.Kind)
		}
	}
	if !slices.Equal(kinds, []string{protocol.KindTaskStopped, protocol.KindAgentWaiting}) {
		t.Errorf("events %q, want the stop, then the chat waiting", kinds)
	}
	// The turn ends at the stop: the model is not asked again until the next task.
	if len(r.lz.asked) != 2 {
		t.Errorf("the model was asked %d times, want 2", len(r.lz.asked))
	}
}

// handsRig is a chat whose agent types "one", then "two", with the
// person's hands on the mouse or keyboard, as used says, from the first
// value typed on. The waits are shortened to milliseconds.
func handsRig(t *testing.T, used func(checks int) bool) *modelRig {
	t.Helper()
	margin, off, back, every := inputMargin, handsOff, handBack, handsEvery
	inputMargin, handsOff, handBack, handsEvery = 0, time.Second, 60*time.Millisecond, 2*time.Millisecond
	t.Cleanup(func() { inputMargin, handsOff, handBack, handsEvery = margin, off, back, every })
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"one"}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"two"}`},
		{Say: "Typed."},
	})
	r.agent.stopAsked = func() bool { return false }
	checks := 0
	r.agent.sinceInput = func() (time.Duration, bool) {
		r.driver.mu.Lock()
		defer r.driver.mu.Unlock()
		if len(r.driver.filled) != 1 {
			return time.Hour, true
		}
		checks++
		if used(checks) {
			return 0, true
		}
		return time.Hour, true
	}
	return r
}

// TestTheAgentWaitsWhileThePersonUsesTheComputer checks that in a chat a
// person's click, key or scroll does not end the agent's task: the agent
// waits while their hands are on the mouse or keyboard, and goes on with
// its next action once they are still. A person at the computer itself
// scrolls the chat and clicks its microphone while the agent works.
func TestTheAgentWaitsWhileThePersonUsesTheComputer(t *testing.T) {
	r := handsRig(t, func(checks int) bool { return checks <= 5 })
	outcome, why := r.agent.Chat(context.Background(), "Type one, then two.", func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded
	})
	if outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s", outcome, why)
	}
	if !slices.Equal(r.driver.filled, []string{"one", "two"}) {
		t.Errorf("the driver typed %q, want both values", r.driver.filled)
	}
	if slices.ContainsFunc(r.events, func(e protocol.Event) bool { return e.Kind == protocol.KindTaskStopped }) {
		t.Errorf("the task was stopped: %+v", r.events)
	}
}

// TestAPersonWhoKeepsTheComputerTakesItBack checks that a person who goes
// on using the mouse or keyboard for as long as the agent waits has the
// computer back: the next call is not made, and a task_stopped event says
// why.
func TestAPersonWhoKeepsTheComputerTakesItBack(t *testing.T) {
	r := handsRig(t, func(int) bool { return true })
	outcome, why := r.agent.Chat(context.Background(), "Type one, then two.", func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded
	})
	if outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s", outcome, why)
	}
	if !slices.Equal(r.driver.filled, []string{"one"}) {
		t.Errorf("the driver typed %q, want the first value alone", r.driver.filled)
	}
	if !slices.ContainsFunc(r.events, func(e protocol.Event) bool {
		return e.Kind == protocol.KindTaskStopped && strings.Contains(e.Text, "you kept using the mouse or keyboard")
	}) {
		t.Errorf("no event says the person took the computer back: %+v", r.events)
	}
}

// TestTheModelsKeyStaysInTheOwnLoop checks that the model's key, should the
// model ever say it, is in no event.
func TestTheModelsKeyStaysInTheOwnLoop(t *testing.T) {
	r := newModelRig(t, []modelReply{{Say: "My key is model-k3y.\nRESULT {\"status\": \"done\"}"}})
	if _, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil {
		t.Fatal(err)
	}
	for _, e := range r.events {
		if strings.Contains(e.Text, "model-k3y") {
			t.Errorf("an event shows the key: %+v", e)
		}
	}
}

// TestTimeWaitedForAPersonIsNotPartOfATasksLimit checks that a chat's
// task waiting for a person's approval longer than the task may take is
// not stopped for it: only the agent's own time counts, the time the
// session waited (waited) left out.
func TestTimeWaitedForAPersonIsNotPartOfATasksLimit(t *testing.T) {
	was := turnLimit
	turnLimit = 300 * time.Millisecond
	t.Cleanup(func() { turnLimit = was })
	r := newModelRig(t, []modelReply{
		{Call: "fill_file_path", Args: `{"element_token":"s1:1","path":"C:\\Reports\\q3.pdf"}`},
		{Say: "I chose the report."},
	})
	// The session counts the wait going on, as Session.Waited does.
	var mu sync.Mutex
	var asked time.Time
	g, err := guard.New(r.driver, guard.Rules{PermissionMode: protocol.PermissionAsk},
		func(context.Context, string, string) (protocol.Approval, error) {
			mu.Lock()
			asked = time.Now()
			mu.Unlock()
			time.Sleep(600 * time.Millisecond) // the person takes their time
			return protocol.Approval{Decision: protocol.DecisionApprove}, nil
		},
		func(e protocol.Event) (protocol.Event, error) { return e, nil })
	if err != nil {
		t.Fatal(err)
	}
	r.agent.guard = g.Agent()
	r.agent.waited = func() time.Duration {
		mu.Lock()
		defer mu.Unlock()
		if asked.IsZero() {
			return 0
		}
		return min(time.Since(asked), 600*time.Millisecond)
	}
	outcome, why := r.agent.Chat(context.Background(), "Upload the report.", func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded // the person says nothing more
	})
	if outcome != protocol.OutcomeDone {
		t.Errorf("the chat ended %s: %s", outcome, why)
	}
}

// TestAChatThatWatchesGivesTheOwnLoopTheScreenBeforeEachStep checks that
// in a chat that lets its agent watch, Comm Head's own loop gives the
// model the screen as it is with every completion, the newest picture
// alone, so the agent sees where things are without a call to take a
// picture.
func TestAChatThatWatchesGivesTheOwnLoopTheScreenBeforeEachStep(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"a"}`},
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"b"}`},
		{Say: "RESULT {\"status\": \"done\"}"},
	})
	frames := 0
	r.agent.look = func(context.Context) (model.Image, error) {
		frames++
		return model.Image{MediaType: "image/jpeg", Data: "frame" + strconv.Itoa(frames)}, nil
	}
	if taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	first, _ := json.Marshal(r.lz.asked[0]["messages"])
	if !strings.Contains(string(first), "data:image/jpeg;base64,frame1") {
		t.Errorf("the first call was not given the screen:\n%s", first)
	}
	last, _ := json.Marshal(r.lz.asked[2]["messages"])
	if n := strings.Count(string(last), "data:image/jpeg"); n != 1 || !strings.Contains(string(last), "base64,frame3") || strings.Count(string(last), screenNow) != 1 {
		t.Errorf("the last call sent %d pictures, want the screen as it is now alone:\n%s", n, last)
	}
	// The model reads x and y off a picture of the whole screen, so the
	// driver is told to take them as points on the screen, even when the
	// model names the window they are in.
	if !slices.Equal(r.driver.points, []string{"screen", "screen"}) {
		t.Errorf("the driver was told to read points as %q, want screen for each action", r.driver.points)
	}
}

// TestAnInstantCommandIsDoneWithoutTheModel checks that a chat's words
// that name a shortcut, as "New tab.", are done at once on the window in
// front, through the guard, with no model call and the agent saying what
// it did; and that the model is told of it with what is said next.
func TestAnInstantCommandIsDoneWithoutTheModel(t *testing.T) {
	r := newModelRig(t, []modelReply{{Say: "Done."}})
	next := []string{"Type a."}
	r.agent.Chat(context.Background(), "New tab.", func(context.Context) ([]string, error) {
		if len(next) == 0 {
			return nil, errors.New("the person said nothing more")
		}
		said := next
		next = nil
		return said, nil
	})
	mod := "ctrl"
	if runtime.GOOS == "darwin" {
		mod = "cmd"
	}
	if !slices.Equal(r.driver.acts, []string{"send_shortcut " + mod + "+t 7"}) {
		t.Errorf("the driver was asked %q, want %s+t on window 7", r.driver.acts, mod)
	}
	if !slices.ContainsFunc(r.events, func(e protocol.Event) bool { return e.Kind == protocol.KindMessage && e.Text == "Opened a new tab." }) {
		t.Errorf("the agent did not say what it did: %+v", r.events)
	}
	if len(r.lz.asked) != 1 {
		t.Fatalf("the model was asked %d times, want once, for what was said next", len(r.lz.asked))
	}
	if first, _ := json.Marshal(r.lz.asked[0]["messages"]); !strings.Contains(string(first), "New tab.") || !strings.Contains(string(first), "Opened a new tab.") {
		t.Errorf("the model was not told of the instant command:\n%s", first)
	}
}

// TestOnlyWordsThatAreAnInstantCommandAreDoneAtOnce checks which words
// are an instant command: the command alone, said politely or not; never a
// longer task that starts with one, or a stray word.
func TestOnlyWordsThatAreAnInstantCommandAreDoneAtOnce(t *testing.T) {
	for words, want := range map[string]bool{
		"New tab.": true, "please scroll down": true, "Can you reload the page?": true, "Go back, please.": true,
		"Go to the previous tab.": true, "Switch to the next tab": true, "Go to the shop.": false,
		"Open a new tab and search for shoes.": false, "back": false, "regard.": false, "": false,
	} {
		if _, got := instantOf(words); got != want {
			t.Errorf("%q is an instant command: %v, want %v", words, got, want)
		}
	}
}

// TestACallMadeAgainAndAgainIsNotMadeAThirdTime checks that Comm Head's
// own loop does not make the same call a third time running, and tells
// the model so: a model that repeats a call learns nothing new from it,
// and a chat once went round one twenty times.
func TestACallMadeAgainAndAgainIsNotMadeAThirdTime(t *testing.T) {
	same := modelReply{Call: "fill_field", Args: `{"element_token":"s1:1","value":"a"}`}
	r := newModelRig(t, []modelReply{same, same, same, {Say: "RESULT {\"status\": \"done\"}"}})
	if taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	if len(r.driver.filled) != 2 {
		t.Errorf("the driver was called %d times, want 2: %q", len(r.driver.filled), r.driver.filled)
	}
	if last, _ := json.Marshal(r.lz.asked[3]["messages"]); !strings.Contains(string(last), repeatedCall) {
		t.Errorf("the model was not told it repeats itself:\n%s", last)
	}
}

// TestWordsSaidWhileTheModelThinksReachItAtOnce checks that what a person
// says while the model works on its next step ends that completion and
// goes to the model in the next, so the agent answers a change of mind
// without first finishing a step nobody wants.
func TestWordsSaidWhileTheModelThinksReachItAtOnce(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"a"}`, Delay: 3 * time.Second},
		{Say: "RESULT {\"status\": \"done\"}"},
	})
	var mu sync.Mutex
	said := []string{"Open Notes instead."}
	began := time.Now()
	r.agent.unread = func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(said) > 0 && time.Since(began) > 200*time.Millisecond
	}
	r.agent.told = func() []string {
		mu.Lock()
		defer mu.Unlock()
		t := said
		said = nil
		return t
	}
	if taken, err := r.agent.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the turn took %s: the completion under way was not ended", took)
	}
	if next, _ := json.Marshal(r.lz.asked[1]["messages"]); !strings.Contains(string(next), "Open Notes instead.") || len(r.driver.filled) != 0 {
		t.Errorf("the words did not reach the model, or the old step was made (%q):\n%s", r.driver.filled, next)
	}
}

// TestAWatchingChatThinksOnlyWhenAskedTo checks that the model of a chat
// that watches the screen answers without thinking first, as a person
// waits on each step, unless the chat asks it to think: then it is asked
// as the model usually is, slower and more careful.
func TestAWatchingChatThinksOnlyWhenAskedTo(t *testing.T) {
	for _, think := range []bool{false, true} {
		lz := &pretendModel{script: []modelReply{{Say: "RESULT {\"status\": \"done\"}"}}}
		srv := httptest.NewServer(lz)
		defer srv.Close()
		g, err := guard.New(&signInDriver{}, guard.Rules{}, nil, func(e protocol.Event) (protocol.Event, error) { return e, nil })
		if err != nil {
			t.Fatal(err)
		}
		setup := agentSetup{addresses: map[string]string{"openai": srv.URL}, lg: discard, idle: 100 * time.Millisecond,
			tools: func(context.Context) ([]Tool, error) { return []Tool{{Name: "read_screen"}}, nil }}
		s := protocol.Session{ID: "s1", Think: think, Watch: true,
			Agent: protocol.Agent{Model: "openai:gpt-5.5", Harness: protocol.HarnessOwn, Files: map[string]string{
				"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n", "SOUL.md": "Work carefully.\n"}}}
		look := func(context.Context) (model.Image, error) {
			return model.Image{MediaType: "image/jpeg", Data: "frame"}, nil
		}
		a, why, _ := setup.agentFor(context.Background(), s, "model-k3y", "", g, func() []string { return nil }, func() bool { return false }, nil, nil, nil, look, nil)
		if a == nil {
			t.Fatalf("no agent: %s", why)
		}
		if _, err := a.Take(context.Background(), runner.Task{Row: 1, Step: "pin", Text: "Step pin: Type the PIN."}); err != nil {
			t.Fatal(err)
		}
		if effort := lz.asked[0]["reasoning_effort"]; (effort == "none") == think {
			t.Errorf("a chat that asks to think: %v, was asked with reasoning_effort %v", think, effort)
		}
	}
}

// TestAChatsActionsCarryAReasonAPersonReads checks that in a chat each
// tool is offered with why, a few words a person reads, and that the
// reason the model gives goes with its action into the events, where the
// person sees it beside the action and in an approval.
func TestAChatsActionsCarryAReasonAPersonReads(t *testing.T) {
	r := newModelRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"a","why":"to type the name"}`},
		{Say: "Done."},
	})
	r.agent.Chat(context.Background(), "Type a.", func(context.Context) ([]string, error) {
		return nil, errors.New("the person said nothing more")
	})
	if tools, _ := json.Marshal(r.lz.asked[0]["tools"]); strings.Count(string(tools), `"why"`) != 2 {
		t.Errorf("the tools were not each offered with why:\n%s", tools)
	}
	if !slices.ContainsFunc(r.events, func(e protocol.Event) bool {
		return e.Kind == protocol.KindToolCall && strings.Contains(string(e.Input), "to type the name")
	}) {
		t.Errorf("the reason did not go with the action: %+v", r.events)
	}
}
