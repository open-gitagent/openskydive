// The real-time conversation: one open connection to a model, which takes
// words, speech and pictures as they come and answers with text and tool
// calls.

package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
)

// ErrCancelled is what Respond returns for a response that Cancel ended.
var ErrCancelled = errors.New("the response was cancelled")

const (
	// ClipRate is the rate of a clip given to Hear, in samples a second.
	ClipRate = 24000
	// clipPart is the most of a clip sent in one message, in bytes: one
	// second of sound.
	clipPart = 2 * ClipRate
	// noResponse is the service's code for a cancel that found no response
	// under way.
	noResponse = "response_cancel_not_active"
)

// Live is one open conversation with a real-time model. What is said,
// heard and shown is added to the conversation in the order it is sent;
// Respond asks the model to answer all of it. The methods may be called
// from several goroutines, but only one Respond at a time.
type Live struct {
	c    *Client
	what string
	conn *websocket.Conn
	// events are the service's events a caller waits for; closed when the
	// connection ends, with ended saying why.
	events chan liveEvent
	ended  error
	// heard carries the words the service heard in each clip, once it has
	// written them down; closed when the connection ends.
	heard chan string
	// watched are the ids of the pictures of the screen Watch gave that
	// the conversation still holds, oldest first.
	watched []string
	watches int
}

// liveEvent is an event the service sends, as far as it is read: an
// error, or a response that is done, with what it holds.
type liveEvent struct {
	Type string `json:"type"`
	// Transcript is the words heard in a clip, in the event that says them.
	Transcript string `json:"transcript"`
	Error      struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Response struct {
		Status        string `json:"status"`
		StatusDetails struct {
			Reason string `json:"reason"`
			Error  struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"status_details"`
		Output []struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			CallID    string `json:"call_id"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			In  int `json:"input_tokens"`
			Out int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"response"`
}

// hearModel is the model that writes down the words of a clip, for the
// person to read; the real-time model hears the clip itself.
const hearModel = "gpt-4o-mini-transcribe"

// wroteDown is the event that carries the words heard in a clip.
const wroteDown = "conversation.item.input_audio_transcription.completed"

// Live opens a conversation with the real-time model name, such as
// "gpt-realtime-2.1", given its instructions and the tools it may call. It
// answers in text only. The caller closes it.
func (c *Client) Live(ctx context.Context, name, instructions string, tools []Tool) (*Live, error) {
	what := "talk to " + c.asks + " " + name
	if c.live == "" {
		return nil, c.fail(what, errors.New(c.title+" has no real-time service"))
	}
	conn, res, err := websocket.Dial(ctx, c.address+c.live+"?model="+url.QueryEscape(name),
		&websocket.DialOptions{HTTPClient: c.http, HTTPHeader: http.Header{"Authorization": {"Bearer " + c.key}}})
	if err != nil {
		return nil, c.fail(what, refused(c.title, res, err))
	}
	conn.SetReadLimit(maxAnswer)
	l := &Live{c: c, what: what, conn: conn, events: make(chan liveEvent, 16), heard: make(chan string, 16)}
	go l.read()

	offered := make([]any, len(tools))
	for i, t := range tools {
		f := map[string]any{"type": "function", "name": t.Name, "description": t.Description}
		if len(t.Parameters) > 0 {
			f["parameters"] = t.Parameters
		}
		offered[i] = f
	}
	// The service is not left to decide when a person has stopped
	// speaking: a clip is whole when Hear gives it.
	err = l.send(ctx, map[string]any{"type": "session.update", "session": map[string]any{
		"type": "realtime", "instructions": instructions, "output_modalities": []string{"text"},
		"tools": offered, "tool_choice": "auto",
		"audio": map[string]any{"input": map[string]any{
			"format": map[string]any{"type": "audio/pcm", "rate": ClipRate}, "turn_detection": nil,
			"transcription": map[string]string{"model": hearModel}}}}})
	if err == nil {
		_, err = l.wait(ctx, "session.updated")
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// refused is why a conversation was not opened: the service's status and
// reason when it answered, or that it was not reached.
func refused(title string, res *http.Response, err error) error {
	if res != nil && res.StatusCode != http.StatusSwitchingProtocols {
		b, _ := io.ReadAll(res.Body)
		if why := reason(b); why != "" {
			return fmt.Errorf("the answer was %s: %s", res.Status, why)
		}
		return fmt.Errorf("the answer was %s", res.Status)
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return fmt.Errorf("reach %s: %w", title, err)
}

// read passes on the events a caller waits for, until the connection
// ends. It reads all the time, also between responses, so that the
// service's pings are answered and the connection stays open.
func (l *Live) read() {
	defer close(l.events)
	defer close(l.heard)
	for {
		_, b, err := l.conn.Read(context.Background())
		if err != nil {
			l.ended = err
			return
		}
		var e liveEvent
		if json.Unmarshal(b, &e) != nil {
			continue
		}
		switch e.Type {
		case "session.updated", "response.done", "error":
			l.events <- e
		case wroteDown:
			// Words nobody reads are dropped, not waited for.
			select {
			case l.heard <- e.Transcript:
			default:
			}
		}
	}
}

// wait returns the next event of the type kind, or the error the service
// sends first. A cancel that came after its response was done is no
// error.
func (l *Live) wait(ctx context.Context, kind string) (liveEvent, error) {
	for {
		select {
		case <-ctx.Done():
			return liveEvent{}, l.c.fail(l.what, ctx.Err())
		case e, ok := <-l.events:
			switch {
			case !ok:
				return liveEvent{}, l.c.fail(l.what, fmt.Errorf("the connection ended: %w", l.ended))
			case e.Type == "error" && e.Error.Code != noResponse:
				why, _, _ := strings.Cut(strings.TrimSpace(e.Error.Message), "\n")
				return liveEvent{}, l.c.fail(l.what, errors.New(why))
			case e.Type == kind:
				return e, nil
			}
		}
	}
}

// send sends the service one event.
func (l *Live) send(ctx context.Context, event map[string]any) error {
	b, err := json.Marshal(event)
	if err == nil {
		err = l.conn.Write(ctx, websocket.MessageText, b)
	}
	if err != nil {
		return l.c.fail(l.what, err)
	}
	return nil
}

// Heard gives the words the service heard in each clip Hear gave it, for
// a person to read what they said. They come a moment after the clip,
// and the model does not wait for them. It is closed when the connection
// ends.
func (l *Live) Heard() <-chan string {
	return l.heard
}

// said sends what a person gave, as one turn of theirs.
func (l *Live) said(ctx context.Context, content ...any) error {
	return l.send(ctx, map[string]any{"type": "conversation.item.create",
		"item": map[string]any{"type": "message", "role": "user", "content": content}})
}

// Say adds a person's words to the conversation.
func (l *Live) Say(ctx context.Context, text string) error {
	return l.said(ctx, map[string]string{"type": "input_text", "text": text})
}

// Show adds a picture to the conversation, with the words that say what
// it is.
func (l *Live) Show(ctx context.Context, text string, picture Image) error {
	return l.said(ctx, map[string]string{"type": "input_text", "text": text},
		map[string]string{"type": "input_image", "image_url": "data:" + picture.MediaType + ";base64," + picture.Data})
}

// watchKept is how many pictures of the screen a conversation holds.
const watchKept = 2

// Watch adds a picture of the screen as it is now to the conversation,
// and takes out the oldest one it gave once more than watchKept are
// held: the model needs the screen as it is, and an old picture costs as
// much as a new one.
func (l *Live) Watch(ctx context.Context, picture Image) error {
	l.watches++
	id := fmt.Sprintf("screen_%d", l.watches)
	err := l.send(ctx, map[string]any{"type": "conversation.item.create",
		"item": map[string]any{"id": id, "type": "message", "role": "user", "content": []any{
			map[string]string{"type": "input_text", "text": "The screen as it is now:"},
			map[string]string{"type": "input_image", "image_url": "data:" + picture.MediaType + ";base64," + picture.Data}}}})
	if err != nil {
		return err
	}
	l.watched = append(l.watched, id)
	if len(l.watched) <= watchKept {
		return nil
	}
	oldest := l.watched[0]
	l.watched = l.watched[1:]
	return l.send(ctx, map[string]any{"type": "conversation.item.delete", "item_id": oldest})
}

// Hear adds a clip of a person's speech to the conversation: one channel
// of 16-bit samples, ClipRate of them a second.
func (l *Live) Hear(ctx context.Context, clip []byte) error {
	for len(clip) > 0 {
		part := clip[:min(len(clip), clipPart)]
		clip = clip[len(part):]
		if err := l.send(ctx, map[string]any{"type": "input_audio_buffer.append", "audio": base64.StdEncoding.EncodeToString(part)}); err != nil {
			return err
		}
	}
	return l.send(ctx, map[string]any{"type": "input_audio_buffer.commit"})
}

// Result adds the result of the tool call id to the conversation.
func (l *Live) Result(ctx context.Context, id, result string) error {
	return l.send(ctx, map[string]any{"type": "conversation.item.create",
		"item": map[string]any{"type": "function_call_output", "call_id": id, "output": result}})
}

// Respond asks the model to answer the conversation so far and waits for
// its answer: its text, the tool calls it asks for, or both. A response
// that Cancel ended is ErrCancelled; one that failed, was cut off, or
// holds neither text nor a call is an error.
func (l *Live) Respond(ctx context.Context) (Reply, error) {
	if err := l.send(ctx, map[string]any{"type": "response.create"}); err != nil {
		return Reply{}, err
	}
	e, err := l.wait(ctx, "response.done")
	if err != nil {
		return Reply{}, err
	}
	r := e.Response
	switch r.Status {
	case "completed":
	case "cancelled":
		return Reply{}, ErrCancelled
	case "failed":
		return Reply{}, l.c.fail(l.what, errors.New("the response failed: "+r.StatusDetails.Error.Message))
	default:
		return Reply{}, l.c.fail(l.what, fmt.Errorf("the response was %s: %s", r.Status, r.StatusDetails.Reason))
	}
	reply := Reply{Usage: Usage{In: r.Usage.In, Out: r.Usage.Out, Known: r.Usage.In > 0 && r.Usage.Out > 0}}
	for _, o := range r.Output {
		if o.Type == "function_call" {
			reply.Calls = append(reply.Calls, Call{ID: o.CallID, Name: o.Name, Arguments: o.Arguments})
		}
		for _, part := range o.Content {
			reply.Text += part.Text
		}
	}
	if strings.TrimSpace(reply.Text) == "" && len(reply.Calls) == 0 {
		return Reply{}, l.c.fail(l.what, errors.New("the answer held no text"))
	}
	return reply, nil
}

// Cancel ends the response under way, if there is one: the Respond that
// waits for it returns ErrCancelled.
func (l *Live) Cancel(ctx context.Context) error {
	return l.send(ctx, map[string]any{"type": "response.cancel"})
}

// Close ends the conversation.
func (l *Live) Close() error {
	return l.conn.Close(websocket.StatusNormalClosure, "")
}
