// The model client: what a connector's service offers to run an agent, and
// a completion from one of them, with tools it may call.

// Package model is the only package that calls a model or agent service.
// A connector is one such service: "openai", which is also any service
// that speaks its API, "anthropic", and "lyzr", whose Studio agents stand
// in for models. A client lists what its service offers and asks one of them for
// a completion, offering it tools to call. The Console uses it, and Comm
// Head for an agent it runs itself rather than through gitagent, which
// calls the service on its own.
//
// An agent definition names what runs it as "connector:name", such as
// "openai:gpt-5.5" (protocol.SplitModel).
package model

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// maxAnswer is the most of an answer read: a completion that drafts a
	// workflow is long, but never this long.
	maxAnswer = 4 << 20
	// maxReason is the most of a service's reason for an error kept, in
	// bytes.
	maxReason = 200
)

// Client calls one connector's service with an account's key.
type Client struct {
	// title names the service in errors, as "OpenAI"; asks names what a
	// completion is asked of, as "OpenAI's model".
	title, asks  string
	address, key string
	// chat is the path a completion is asked at, after address.
	chat string
	// converse asks for a completion in the service's own form; nil for a
	// service that takes Chat Completions.
	converse func(ctx context.Context, c *Client, name string, messages []Message, tools []Tool) (Reply, error)
	// live is the path of its real-time service; "" when it has none.
	live string
	// list reads what the service offers, each service in its own way.
	list func(ctx context.Context, c *Client) ([]Listed, error)
	// quick says completions are asked without the model's hidden
	// reasoning, where the model has that setting (Quick).
	quick bool
	http  *http.Client
}

// client returns a client of the service title at address with the
// account's key. A drafting pass can take minutes, so a call gives up only
// after five, unless its context ends first. It follows no redirect: one
// would take the key to another address, as Go keeps a key's header on
// one.
func client(title, asks, address, key, chat string, list func(context.Context, *Client) ([]Listed, error)) *Client {
	return &Client{title: title, asks: asks, address: strings.TrimSuffix(address, "/"), key: key, chat: chat, list: list,
		http: &http.Client{Timeout: 5 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// For returns a client of the connector named connector, "openai",
// "anthropic" or "lyzr", with the account's key, at address, or at the service's own
// address when address is ""; false for a name that is no connector.
func For(connector, address, key string) (*Client, bool) {
	switch connector {
	case OpenAIConnector:
		return OpenAI(cmp.Or(address, OpenAIAddress), key), true
	case AnthropicConnector:
		return Anthropic(cmp.Or(address, AnthropicAddress), key), true
	case LyzrConnector:
		return Lyzr(cmp.Or(address, LyzrAddress), key), true
	}
	return nil, false
}

// Quick is the client asking for answers without the model's hidden
// reasoning, for a person who waits on each step of a chat: a GPT-5 model
// then answers a step in a second or two, where its reasoning took ten or
// twenty. Only those models have the setting; another is asked as before.
func (c *Client) Quick() *Client {
	q := *c
	q.quick = true
	return &q
}

// Listed is one thing a service offers to run an agent: a model, or on
// Lyzr a Studio agent.
type Listed struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Model is the model a Studio agent answers with, such as "gpt-4.1";
	// "" for a model itself.
	Model string `json:"model"`
}

// Models lists what the service offers to run an agent.
func (c *Client) Models(ctx context.Context) ([]Listed, error) {
	return c.list(ctx, c)
}

// Message is one turn of a conversation: its role ("system", "user",
// "assistant" or "tool") and its content, its text. An assistant's turn
// may hold the tool calls the model made (Calls), a tool's turn is the
// result of the call CallID, and a user's turn may hold pictures.
type Message struct {
	Role    string
	Content string
	Calls   []Call
	CallID  string
	Images  []Image
}

// Call is a tool call the model asked for: its id, the tool's name, and
// its arguments as the JSON text the model wrote.
type Call struct {
	ID, Name, Arguments string
}

// Image is a picture given to the model: its media type, such as
// "image/png", and its bytes in base64.
type Image struct {
	MediaType, Data string
}

// Tool is a function the model may call: its name, what it does, and the
// JSON schema of its arguments.
type Tool struct {
	Name, Description string
	Parameters        json.RawMessage
}

// MarshalJSON writes m as Chat Completions read a message: a picture as an
// image part after the text, calls as functions.
func (m Message) MarshalJSON() ([]byte, error) {
	out := map[string]any{"role": m.Role, "content": m.Content}
	if len(m.Images) > 0 {
		parts := []any{map[string]string{"type": "text", "text": m.Content}}
		for _, im := range m.Images {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + im.MediaType + ";base64," + im.Data}})
		}
		out["content"] = parts
	}
	if len(m.Calls) > 0 {
		calls := make([]any, len(m.Calls))
		for i, c := range m.Calls {
			calls[i] = map[string]any{"id": c.ID, "type": "function", "function": map[string]string{"name": c.Name, "arguments": c.Arguments}}
		}
		out["tool_calls"] = calls
	}
	if m.CallID != "" {
		out["tool_call_id"] = m.CallID
	}
	return json.Marshal(out)
}

// Reply is a completion: its text, the tool calls it asked for, and the
// tokens it used.
type Reply struct {
	Text  string
	Calls []Call
	Usage Usage
}

// Usage is the tokens a completion read (In) and wrote (Out). Known is
// false when the service gave none, or a zero, which Lyzr gives for
// tokens it did not count.
type Usage struct {
	In, Out int
	Known   bool
}

// Complete asks the model name, on Lyzr a Studio agent, for one completion
// of messages (the service's Chat Completions, name given as the model).
// The messages' system text stands in for a Studio agent's own
// instructions. A completion with no text, or one cut off at its length
// limit, is an error.
func (c *Client) Complete(ctx context.Context, name string, messages []Message) (Reply, error) {
	return c.Converse(ctx, name, messages, nil)
}

// Converse asks the model name for the next turn of messages, as
// Complete does, offering it tools when there are any: the reply is its
// text, the calls it asked for, or both. A reply with neither, as one whose
// text is empty or blank and asks for no call, or one cut off at its length
// limit, is an error.
func (c *Client) Converse(ctx context.Context, name string, messages []Message, tools []Tool) (Reply, error) {
	if c.converse != nil {
		return c.converse(ctx, c, name, messages, tools)
	}
	what := "ask " + c.asks + " " + name
	call := map[string]any{"model": name, "messages": messages}
	if len(tools) > 0 {
		offered := make([]any, len(tools))
		for i, t := range tools {
			f := map[string]any{"name": t.Name, "description": t.Description}
			if len(t.Parameters) > 0 {
				f["parameters"] = t.Parameters // a tool with no arguments may give no schema
			}
			offered[i] = map[string]any{"type": "function", "function": f}
		}
		call["tools"] = offered
	}
	if c.quick && strings.HasPrefix(name, "gpt-5") {
		call["reasoning_effort"] = "none"
	}
	body, err := json.Marshal(call)
	if err != nil {
		return Reply{}, c.fail(what, err) // a tool's schema that is not JSON
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.address+c.chat, bytes.NewReader(body))
	if err != nil {
		return Reply{}, c.fail(what, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	var out struct {
		Choices []struct {
			Message struct {
				Content   *string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := c.do(req, &out); err != nil {
		return Reply{}, c.fail(what, err)
	}
	if len(out.Choices) == 0 {
		return Reply{}, c.fail(what, errors.New("the answer held no completion"))
	}
	m := out.Choices[0].Message
	var calls []Call
	for _, tc := range m.ToolCalls {
		calls = append(calls, Call{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	switch {
	case (m.Content == nil || strings.TrimSpace(*m.Content) == "") && len(calls) == 0:
		return Reply{}, c.fail(what, errors.New("the answer held no text"))
	case out.Choices[0].FinishReason == "length":
		return Reply{}, c.fail(what, errors.New("the answer was cut off at its length limit"))
	}
	u := out.Usage
	reply := Reply{Calls: calls, Usage: Usage{In: u.Prompt, Out: u.Completion, Known: u.Prompt > 0 && u.Completion > 0}}
	if m.Content != nil {
		reply.Text = *m.Content
	}
	return reply, nil
}

// fail is the error of the call what: err, with the key hidden should
// the service ever repeat it.
func (c *Client) fail(what string, err error) error {
	text := err.Error()
	if c.key != "" && strings.Contains(text, c.key) {
		return fmt.Errorf("%s: %s", what, strings.ReplaceAll(text, c.key, "⟪the "+c.title+" key⟫"))
	}
	return fmt.Errorf("%s: %w", what, err)
}

// do sends req and reads a good answer into out, or says why there is
// none: the service not reached, an answer too big, or its status and
// reason.
func (c *Client) do(req *http.Request, out any) error {
	res, err := c.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("reach %s: %w", c.title, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	switch {
	case err != nil:
		return fmt.Errorf("read %s's answer: %w", c.title, err)
	case len(b) > maxAnswer:
		return fmt.Errorf("the answer is over %d MiB", maxAnswer>>20)
	case res.StatusCode != http.StatusOK && reason(b) == "":
		return fmt.Errorf("the answer was %s", res.Status)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("the answer was %s: %s", res.Status, reason(b))
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("read %s's answer: %w", c.title, err)
	}
	return nil
}

// reason is a service's reason for an error answer, on one short line:
// the first line of its error's message, as OpenAI gives one; Lyzr's
// detail, which for a validation error is each problem's field and
// message, not what was sent, which it would repeat; or the answer's first
// line.
func reason(b []byte) string {
	var e struct {
		Detail json.RawMessage `json:"detail"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	var why string
	if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
		why, _, _ = strings.Cut(strings.TrimSpace(e.Error.Message), "\n")
	} else if json.Unmarshal(b, &e) == nil && len(e.Detail) > 0 {
		var text string
		var problems []struct {
			Loc []any  `json:"loc"`
			Msg string `json:"msg"`
		}
		switch {
		case json.Unmarshal(e.Detail, &text) == nil:
			why = text
		case json.Unmarshal(e.Detail, &problems) == nil:
			var each []string
			for _, p := range problems {
				loc := make([]string, len(p.Loc))
				for i, l := range p.Loc {
					loc[i] = fmt.Sprint(l)
				}
				each = append(each, strings.Join(loc, ".")+": "+p.Msg)
			}
			why = strings.Join(each, "; ")
		}
	} else {
		why, _, _ = strings.Cut(strings.TrimSpace(string(b)), "\n")
	}
	if len(why) > maxReason {
		why = why[:maxReason] + "…"
	}
	return why
}
