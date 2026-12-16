// Tests for the real-time conversation, against a pretend service that
// keeps what it is sent and answers from a list.

package model_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/open-gitagent/openskydive/internal/model"
)

// liveKey is the account's key the pretend service takes.
const liveKey = "live-acct-k3y"

// pretendLive is a pretend real-time service at /v1/realtime. It keeps
// each event it is sent and answers a request for a response with the
// next of answers: its events as JSON, one a line, "hold" to say nothing
// until the response is cancelled, or "drop" to end the connection.
type pretendLive struct {
	answers []string
	// asked is sent to each time a response is asked for.
	asked chan struct{}

	mu    sync.Mutex
	model string
	got   []map[string]any
}

// ServeHTTP refuses a wrong key as the service does, repeating it, and
// otherwise holds one conversation.
func (p *pretendLive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); r.URL.Path != "/v1/realtime" || key != liveKey {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Incorrect API key provided: " + key + "."}})
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	say := func(event string) { conn.Write(r.Context(), websocket.MessageText, []byte(event)) }
	for {
		_, b, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var e map[string]any
		json.Unmarshal(b, &e)
		p.mu.Lock()
		p.model = r.URL.Query().Get("model")
		p.got = append(p.got, e)
		var answer string
		if e["type"] == "response.create" && len(p.answers) > 0 {
			answer, p.answers = p.answers[0], p.answers[1:]
		}
		p.mu.Unlock()
		switch e["type"] {
		case "session.update":
			say(`{"type":"session.created"}`)
			say(`{"type":"session.updated"}`)
		case "response.create":
			p.asked <- struct{}{}
			switch answer {
			case "hold":
			case "drop":
				return
			default:
				say(`{"type":"response.created"}`)
				for event := range strings.SplitSeq(answer, "\n") {
					say(event)
				}
			}
		case "response.cancel":
			say(`{"type":"response.done","response":{"status":"cancelled"}}`)
		}
	}
}

// sent returns the events the service was sent of the type kind.
func (p *pretendLive) sent(kind string) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var of []map[string]any
	for _, e := range p.got {
		if e["type"] == kind {
			of = append(of, e)
		}
	}
	return of
}

// openLive starts a pretend service that gives answers, and opens a
// conversation with it that offers one tool.
func openLive(t *testing.T, answers ...string) (*pretendLive, *model.Live) {
	t.Helper()
	p := &pretendLive{answers: answers, asked: make(chan struct{}, 8)}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	l, err := model.OpenAI(srv.URL, liveKey).Live(t.Context(), "gpt-realtime-2.1", "Act at once.",
		[]model.Tool{{Name: "click", Description: "Click an element.", Parameters: json.RawMessage(`{"type":"object"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return p, l
}

// done is a finished response holding output, a JSON list of its items.
func done(output string) string {
	return `{"type":"response.done","response":{"status":"completed","output":` + output + `,"usage":{"input_tokens":40,"output_tokens":7}}}`
}

// TestALiveConversationOpensWithItsInstructionsAndTools checks Live: the
// model is named in the address, and the service is told the
// instructions, the tools as functions, to answer in text, and not to
// decide by itself when a person has stopped speaking.
func TestALiveConversationOpensWithItsInstructionsAndTools(t *testing.T) {
	p, _ := openLive(t)
	updates := p.sent("session.update")
	if len(updates) != 1 || p.model != "gpt-realtime-2.1" {
		t.Fatalf("got %d updates for the model %q", len(updates), p.model)
	}
	got, _ := json.Marshal(updates[0]["session"])
	want := `{"audio":{"input":{"format":{"rate":24000,"type":"audio/pcm"},"transcription":{"model":"gpt-4o-mini-transcribe"},"turn_detection":null}},"instructions":"Act at once.","output_modalities":["text"],` +
		`"tool_choice":"auto","tools":[{"description":"Click an element.","name":"click","parameters":{"type":"object"},"type":"function"}],"type":"realtime"}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestWordsAreAnsweredWithAToolCallThenText checks a turn that calls a
// tool: the words are sent as the person's, the call asked for comes
// back with its usage, its result is sent under the call's id, and the
// next response's text comes back.
func TestWordsAreAnsweredWithAToolCallThenText(t *testing.T) {
	p, l := openLive(t,
		done(`[{"type":"function_call","name":"click","call_id":"call_1","arguments":"{\"element\":\"e3\"}"}]`),
		done(`[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Saved."}]}]`))
	if err := l.Say(t.Context(), "Press Save."); err != nil {
		t.Fatal(err)
	}
	reply, err := l.Respond(t.Context())
	want := model.Call{ID: "call_1", Name: "click", Arguments: `{"element":"e3"}`}
	if err != nil || len(reply.Calls) != 1 || reply.Calls[0] != want || reply.Usage != (model.Usage{In: 40, Out: 7, Known: true}) {
		t.Fatalf("got %+v, %v", reply, err)
	}
	if err := l.Result(t.Context(), "call_1", "pressed"); err != nil {
		t.Fatal(err)
	}
	reply, err = l.Respond(t.Context())
	if err != nil || reply.Text != "Saved." || len(reply.Calls) != 0 {
		t.Fatalf("got %+v, %v", reply, err)
	}
	items, _ := json.Marshal(p.sent("conversation.item.create"))
	if want := `[{"item":{"content":[{"text":"Press Save.","type":"input_text"}],"role":"user","type":"message"},"type":"conversation.item.create"},` +
		`{"item":{"call_id":"call_1","output":"pressed","type":"function_call_output"},"type":"conversation.item.create"}]`; string(items) != want {
		t.Errorf("got  %s\nwant %s", items, want)
	}
}

// TestAClipIsSentInPartsThenClosed checks Hear: a clip longer than one
// second goes as several parts that hold all its bytes in order, and is
// then closed, since the service does not decide where speech ends.
func TestAClipIsSentInPartsThenClosed(t *testing.T) {
	p, l := openLive(t, done(`[{"type":"message","content":[{"type":"output_text","text":"Heard."}]}]`))
	clip := bytes.Repeat([]byte{1, 2, 3, 4, 5}, 20000) // a little over two seconds
	if err := l.Hear(t.Context(), clip); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Respond(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got []byte
	parts := p.sent("input_audio_buffer.append")
	for _, e := range parts {
		b, _ := base64.StdEncoding.DecodeString(e["audio"].(string))
		got = append(got, b...)
	}
	if len(parts) != 3 || !bytes.Equal(got, clip) || len(p.sent("input_audio_buffer.commit")) != 1 {
		t.Errorf("got %d parts holding %d bytes, closed %d times", len(parts), len(got), len(p.sent("input_audio_buffer.commit")))
	}
}

// TestOnlyTheNewestPicturesOfTheScreenAreKept checks Watch: each picture
// of the screen is added under its own id, and once a third is given the
// oldest is taken out of the conversation.
func TestOnlyTheNewestPicturesOfTheScreenAreKept(t *testing.T) {
	p, l := openLive(t, done(`[{"type":"message","content":[{"type":"output_text","text":"Seen."}]}]`))
	for range 3 {
		if err := l.Watch(t.Context(), model.Image{MediaType: "image/jpeg", Data: "aGVsbG8="}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Respond(t.Context()); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range p.sent("conversation.item.create") {
		item := e["item"].(map[string]any)
		ids = append(ids, item["id"].(string))
		if got, _ := json.Marshal(item["content"]); !strings.Contains(string(got), `"image_url":"data:image/jpeg;base64,aGVsbG8="`) {
			t.Errorf("the picture was sent as %s", got)
		}
	}
	taken, _ := json.Marshal(p.sent("conversation.item.delete"))
	if !slices.Equal(ids, []string{"screen_1", "screen_2", "screen_3"}) || string(taken) != `[{"item_id":"screen_1","type":"conversation.item.delete"}]` {
		t.Errorf("pictures %q were added and %s taken out", ids, taken)
	}
}

// TestTheWordsHeardInAClipAreGiven checks Heard: the words the service
// wrote down for a clip are given to whoever reads them, and the answer
// does not wait for them.
func TestTheWordsHeardInAClipAreGiven(t *testing.T) {
	_, l := openLive(t, `{"type":"conversation.item.input_audio_transcription.completed","transcript":"Press Save."}`+"\n"+
		done(`[{"type":"message","content":[{"type":"output_text","text":"Saved."}]}]`))
	if err := l.Hear(t.Context(), []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Respond(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-l.Heard():
		if got != "Press Save." {
			t.Errorf("heard %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the words heard never came")
	}
}

// TestAPictureIsSentWithItsWords checks Show: the picture goes in the
// person's turn after the words that say what it is.
func TestAPictureIsSentWithItsWords(t *testing.T) {
	p, l := openLive(t, done(`[{"type":"message","content":[{"type":"output_text","text":"Seen."}]}]`))
	if err := l.Show(t.Context(), "The screen now.", model.Image{MediaType: "image/jpeg", Data: "aGVsbG8="}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Respond(t.Context()); err != nil {
		t.Fatal(err)
	}
	items, _ := json.Marshal(p.sent("conversation.item.create"))
	if want := `[{"item":{"content":[{"text":"The screen now.","type":"input_text"},{"image_url":"data:image/jpeg;base64,aGVsbG8=","type":"input_image"}],` +
		`"role":"user","type":"message"},"type":"conversation.item.create"}]`; string(items) != want {
		t.Errorf("got  %s\nwant %s", items, want)
	}
}

// TestACancelledResponseSaysSo checks Cancel: the Respond that waits for
// the response returns ErrCancelled, and the conversation can go on.
func TestACancelledResponseSaysSo(t *testing.T) {
	p, l := openLive(t, "hold", done(`[{"type":"message","content":[{"type":"output_text","text":"The new plan."}]}]`))
	failed := make(chan error)
	go func() {
		_, err := l.Respond(t.Context())
		failed <- err
	}()
	<-p.asked
	if err := l.Cancel(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-failed; !errors.Is(err, model.ErrCancelled) {
		t.Fatalf("got %v", err)
	}
	if reply, err := l.Respond(t.Context()); err != nil || reply.Text != "The new plan." {
		t.Errorf("got %+v, %v", reply, err)
	}
}

// TestALateCancelIsNoError checks a cancel that reached the service after
// its response was done: the service's complaint about it is not taken
// for the next response's failure.
func TestALateCancelIsNoError(t *testing.T) {
	_, l := openLive(t,
		`{"type":"error","error":{"code":"response_cancel_not_active","message":"Cancellation failed: no active response found"}}`+"\n"+
			done(`[{"type":"message","content":[{"type":"output_text","text":"Still here."}]}]`))
	if reply, err := l.Respond(t.Context()); err != nil || reply.Text != "Still here." {
		t.Errorf("got %+v, %v", reply, err)
	}
}

// TestALiveConversationsFailuresSayWhy checks what Respond says of a
// response with no answer in it: the service's own error with the key
// hidden, a response that failed or was cut off, one that holds nothing,
// and a connection that ended.
func TestALiveConversationsFailuresSayWhy(t *testing.T) {
	const what = "talk to OpenAI's model gpt-realtime-2.1: "
	for answer, want := range map[string]string{
		`{"type":"error","error":{"code":"invalid_value","message":"The key ` + liveKey + ` may not use this model.\nSee the docs."}}`: "The key ⟪the OpenAI key⟫ may not use this model.",
		`{"type":"response.done","response":{"status":"failed","status_details":{"error":{"message":"The server had an error."}}}}`:    "the response failed: The server had an error.",
		`{"type":"response.done","response":{"status":"incomplete","status_details":{"reason":"max_output_tokens"}}}`:                  "the response was incomplete: max_output_tokens",
		done(`[{"type":"message","content":[{"type":"output_text","text":" "}]}]`):                                                     "the answer held no text",
		"drop": "the connection ended: ",
	} {
		_, l := openLive(t, answer)
		_, err := l.Respond(t.Context())
		if err == nil || !strings.HasPrefix(err.Error(), what+want) || strings.Contains(err.Error(), liveKey) {
			t.Errorf("%s:\ngot  %v\nwant %s", answer, err, what+want)
		}
	}
}

// TestALiveConversationIsNotOpenedWithoutTheServicesLeave checks Live's
// refusals: a key the service refuses says its reason with the key
// hidden, a service that is not there says it was not reached, and a
// connector with no real-time service says so.
func TestALiveConversationIsNotOpenedWithoutTheServicesLeave(t *testing.T) {
	srv := httptest.NewServer(&pretendLive{})
	defer srv.Close()
	_, err := model.OpenAI(srv.URL, "old-k3y").Live(t.Context(), "gpt-realtime-2.1", "", nil)
	if want := "talk to OpenAI's model gpt-realtime-2.1: the answer was 401 Unauthorized: Incorrect API key provided: ⟪the OpenAI key⟫."; err == nil || err.Error() != want {
		t.Errorf("refused key:\ngot  %v\nwant %s", err, want)
	}
	_, err = model.OpenAI("http://127.0.0.1:1", liveKey).Live(t.Context(), "gpt-realtime-2.1", "", nil)
	if want := "talk to OpenAI's model gpt-realtime-2.1: reach OpenAI: "; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("no service:\ngot  %v\nwant %s", err, want)
	}
	_, err = model.Lyzr(srv.URL, liveKey).Live(t.Context(), "agent-1", "", nil)
	if want := "talk to Lyzr's agent agent-1: Lyzr has no real-time service"; err == nil || err.Error() != want {
		t.Errorf("no real-time service:\ngot  %v\nwant %s", err, want)
	}
}
