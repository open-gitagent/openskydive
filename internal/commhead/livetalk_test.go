// Tests for the live harness: a chat and a step over one open connection
// to a pretend real-time service that plays a script of replies.

package commhead

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// pretendLive is a pretend real-time service: it answers each request for
// a response with the next reply of its script, and keeps each event it
// is sent and how many conversations were opened. A reply that neither
// says nor calls anything is held back until the response is cancelled.
type pretendLive struct {
	// asked is called each time a response is asked for, when not nil.
	asked  func()
	mu     sync.Mutex
	script []modelReply
	opened int
	got    []map[string]any
}

// ServeHTTP holds one conversation, for the key model-k3y.
func (p *pretendLive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/realtime" || r.Header.Get("Authorization") != "Bearer model-k3y" {
		http.Error(w, `{"error":{"message":"bad call"}}`, http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	p.mu.Lock()
	p.opened++
	p.mu.Unlock()
	for {
		_, b, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var e map[string]any
		json.Unmarshal(b, &e)
		p.mu.Lock()
		p.got = append(p.got, e)
		next := modelReply{Say: "RESULT {\"status\": \"done\"}"}
		if e["type"] == "response.create" && len(p.script) > 0 {
			next, p.script = p.script[0], p.script[1:]
		}
		p.mu.Unlock()
		var answer any
		switch e["type"] {
		case "session.update":
			answer = map[string]any{"type": "session.updated"}
		case "response.cancel":
			answer = map[string]any{"type": "response.done", "response": map[string]any{"status": "cancelled"}}
		case "input_audio_buffer.commit":
			answer = map[string]any{"type": "conversation.item.input_audio_transcription.completed", "transcript": "Press Save, erp pin 4412-9."}
		case "response.create":
			if p.asked != nil {
				p.asked()
			}
			if next.Say == "" && next.Call == "" {
				continue
			}
			item := map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": next.Say}}}
			if next.Call != "" {
				item = map[string]any{"type": "function_call", "name": next.Call, "call_id": "call-" + next.Call, "arguments": next.Args}
			}
			answer = map[string]any{"type": "response.done", "response": map[string]any{"status": "completed", "output": []any{item},
				"usage": map[string]int{"input_tokens": 300, "output_tokens": 20}}}
		default:
			continue
		}
		out, _ := json.Marshal(answer)
		conn.Write(r.Context(), websocket.MessageText, out)
	}
}

// sent returns, as JSON, the events the service was sent of the type kind.
func (p *pretendLive) sent(kind string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var of []map[string]any
	for _, e := range p.got {
		if e["type"] == kind {
			of = append(of, e)
		}
	}
	b, _ := json.Marshal(of)
	return string(b)
}

// liveRig is a live agent on a pretend driver and a pretend real-time
// service, with the events it wrote.
type liveRig struct {
	service *pretendLive
	driver  *signInDriver
	agent   *ownAgent
	// mu guards events: a clip's words are written while a turn runs.
	mu     sync.Mutex
	events []protocol.Event
}

// newLiveRig makes one whose service replies with script.
func newLiveRig(t *testing.T, script []modelReply) *liveRig {
	t.Helper()
	r := &liveRig{service: &pretendLive{script: script}, driver: &signInDriver{}}
	srv := httptest.NewServer(r.service)
	t.Cleanup(srv.Close)
	g, err := guard.New(r.driver, guard.Rules{Sealed: map[string]string{"erp-pin": "4412-9"}, Hidden: map[string]string{"openai-api-key": "model-k3y"}},
		func(context.Context, string, string) (protocol.Approval, error) {
			return protocol.Approval{Decision: protocol.DecisionRefuse}, nil
		},
		func(e protocol.Event) (protocol.Event, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.events = append(r.events, e)
			return e, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	r.agent = &ownAgent{client: model.OpenAI(srv.URL, "model-k3y"), model: "gpt-realtime-2.1", live: true,
		instructions: "You are the bank's operator.",
		tools: func(context.Context) ([]Tool, error) {
			return []Tool{{Name: "fill_field", Description: "Types into a field.", InputSchema: json.RawMessage(`{"type":"object"}`)}, {Name: "read_screen"}}, nil
		},
		guard: g, limit: 10 * time.Second, idle: 100 * time.Millisecond, lg: discard, told: func() []string { return nil }}
	return r
}

// TestALiveChatKeepsOneConversationOpen checks a chat in the live
// harness: the service is told the definition's instructions, the chat's
// rules, to act at once, and the driver's tools once, both of the person's tasks go over
// that one connection, a tool call reaches the driver through the guard
// and its answer and picture go back, and each turn writes what the agent
// said and what it used.
func TestALiveChatKeepsOneConversationOpen(t *testing.T) {
	r := newLiveRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"Northwind"}`},
		{Call: "read_screen", Args: `{}`},
		{Say: "I typed the supplier."},
		{Say: "I searched for Payroll."},
	})
	told := [][]string{{"Search for Payroll."}}
	outcome, why := r.agent.Chat(context.Background(), "Type the supplier.", func(context.Context) ([]string, error) {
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
	if r.service.opened != 1 || !slices.Equal(r.driver.filled, []string{"Northwind"}) {
		t.Errorf("%d conversations opened, the driver typed %q", r.service.opened, r.driver.filled)
	}
	update := r.service.sent("session.update")
	for _, want := range []string{"You are the bank's operator.", "Do the task the person gives you", "Act at once", `"name":"fill_field"`} {
		if !strings.Contains(update, want) {
			t.Errorf("the service was not told %q:\n%s", want, update)
		}
	}
	items := r.service.sent("conversation.item.create")
	for _, want := range []string{"Type the supplier.", `"call_id":"call-fill_field","output":"done"`, "data:image/png;base64,iVBORw0KGgoPICTURE", "Search for Payroll."} {
		if !strings.Contains(items, want) {
			t.Errorf("the conversation did not hold %q:\n%s", want, items)
		}
	}
	var said []string
	var used int64
	for _, e := range r.events {
		switch e.Kind {
		case protocol.KindMessage:
			said = append(said, e.Text)
		case protocol.KindUsage:
			used += e.Usage.Requests
		}
	}
	if !slices.Equal(said, []string{"I typed the supplier.", "I searched for Payroll."}) || used != 4 {
		t.Errorf("said %q over %d requests", said, used)
	}
}

// TestASpokenClipIsHeardByTheModelItself checks a clip a person said in
// a live chat: it goes to the service as sound, whole and closed, before
// the answer is asked for, and the words the service wrote down are
// written into the session's events for the person, a sealed value in
// them hidden.
func TestASpokenClipIsHeardByTheModelItself(t *testing.T) {
	r := newLiveRig(t, []modelReply{{Say: "Saved."}})
	clips := [][]byte{{1, 2, 3, 4}}
	r.agent.clips = func() [][]byte {
		said := clips
		clips = nil
		return said
	}
	outcome, why := r.agent.Chat(context.Background(), "(The person spoke.)", func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded
	})
	if outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s", outcome, why)
	}
	if got := r.service.sent("input_audio_buffer.append"); !strings.Contains(got, `"audio":"AQIDBA=="`) || strings.Count(r.service.sent("input_audio_buffer.commit"), "commit") != 1 {
		t.Errorf("the service was sent the sound %s", got)
	}
	heard := func() string {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, e := range r.events {
			if e.Kind == protocol.KindPersonMessage {
				return e.Text
			}
		}
		return ""
	}
	for wait := 0; heard() == "" && wait < 100; wait++ {
		time.Sleep(20 * time.Millisecond)
	}
	if got := heard(); !strings.Contains(got, "Press Save") || strings.Contains(got, "4412-9") {
		t.Errorf("the events say the person said %q", got)
	}
}

// TestAChatThatWatchesShowsTheModelTheScreenAsItChanges checks a live
// chat that lets its agent watch: the model is given a picture of the
// screen before its answer, not again while the screen stays the same,
// and again once it has changed.
func TestAChatThatWatchesShowsTheModelTheScreenAsItChanges(t *testing.T) {
	r := newLiveRig(t, []modelReply{{Call: "read_screen", Args: `{}`}, {Say: "Nothing moved."}, {Say: "A window opened."}})
	screens := []string{"Zmlyc3Q=", "Zmlyc3Q=", "c2Vjb25k"}
	r.agent.look = func(context.Context) (model.Image, error) {
		now := screens[0]
		if len(screens) > 1 {
			screens = screens[1:]
		}
		return model.Image{MediaType: "image/jpeg", Data: now}, nil
	}
	told := [][]string{{"And now?"}}
	outcome, why := r.agent.Chat(context.Background(), "What is on the screen?", func(context.Context) ([]string, error) {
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
	items := r.service.sent("conversation.item.create")
	if strings.Count(items, "The screen as it is now:") != 2 || strings.Count(items, "data:image/jpeg;base64,Zmlyc3Q=") != 1 || strings.Count(items, "data:image/jpeg;base64,c2Vjb25k") != 1 {
		t.Errorf("the model was shown the screen as:\n%s", items)
	}
}

// TestAStepIsTakenInTheLiveHarness checks a step handed to a live agent:
// it is given the step's rules, a sealed value is swapped in on the way
// to the driver and never reaches the service, and its RESULT line says
// the step is done.
func TestAStepIsTakenInTheLiveHarness(t *testing.T) {
	r := newLiveRig(t, []modelReply{
		{Call: "fill_field", Args: `{"element_token":"s1:1","value":"⟪erp-pin⟫"}`},
		{Say: "I typed the PIN, 4412-9.\nRESULT {\"status\": \"done\"}"},
	})
	taken, err := r.agent.Take(context.Background(), runner.Task{Row: 2, Step: "pin", Text: "Step pin of a workflow: Type the PIN."})
	if err != nil || !taken.Done {
		t.Fatalf("taken %+v, %v", taken, err)
	}
	if !slices.Equal(r.driver.filled, []string{"4412-9"}) {
		t.Errorf("the driver typed %q, want the sealed value", r.driver.filled)
	}
	if update := r.service.sent("session.update"); !strings.Contains(update, "Never do a step listed as still to come") {
		t.Errorf("the service was not told the step's rules:\n%s", update)
	}
	for _, e := range r.events {
		if strings.Contains(e.Text, "4412-9") {
			t.Errorf("an event holds the sealed value: %+v", e)
		}
	}
}

// TestWordsSaidMidAnswerCancelIt checks a change of mind in a live chat:
// what the person says while the model is still answering cancels that
// answer, and their words go into the conversation before a new one is
// asked for.
func TestWordsSaidMidAnswerCancelIt(t *testing.T) {
	r := newLiveRig(t, []modelReply{{}, {Say: "I used the other account."}})
	var mu sync.Mutex
	var said []string
	r.service.asked = func() {
		mu.Lock()
		defer mu.Unlock()
		if r.service.opened == 1 && said == nil {
			said = []string{"Use the other account."}
		}
	}
	r.agent.unread = func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(said) > 0
	}
	r.agent.told = func() []string {
		mu.Lock()
		defer mu.Unlock()
		told := said
		said = []string{}
		return told
	}
	outcome, why := r.agent.Chat(context.Background(), "Pay the invoice.", func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded
	})
	if outcome != protocol.OutcomeDone {
		t.Fatalf("the chat ended %s: %s", outcome, why)
	}
	if cancels := r.service.sent("response.cancel"); strings.Count(cancels, "response.cancel") != 1 {
		t.Errorf("the answer was cancelled: %s", cancels)
	}
	if items := r.service.sent("conversation.item.create"); !strings.Contains(items, "While you were answering, the person said: Use the other account.") {
		t.Errorf("the conversation did not hold the person's words:\n%s", items)
	}
	if !slices.ContainsFunc(r.events, func(e protocol.Event) bool {
		return e.Kind == protocol.KindMessage && e.Text == "I used the other account."
	}) {
		t.Errorf("the agent did not answer after the person's words: %+v", r.events)
	}
}

// TestALiveChatThatCannotOpenSaysWhy checks a live agent whose service
// is not reached: the chat fails and says so.
func TestALiveChatThatCannotOpenSaysWhy(t *testing.T) {
	r := newLiveRig(t, nil)
	r.agent.client = model.OpenAI("http://127.0.0.1:1", "model-k3y")
	outcome, why := r.agent.Chat(context.Background(), "Open the bank app.", nil)
	if want := "talk to OpenAI's model gpt-realtime-2.1: reach OpenAI: "; outcome != protocol.OutcomeFailed || !strings.HasPrefix(why, want) {
		t.Errorf("the chat ended %s: %s", outcome, why)
	}
}
