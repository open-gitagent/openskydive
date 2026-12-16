// The Anthropic connector: its models, and a conversation asked of one
// through its Messages API, which reads a conversation in its own form.

package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

const (
	// AnthropicConnector is the connector's name, as a definition's model
	// gives it before the colon: "anthropic:claude-opus-5-5".
	AnthropicConnector = "anthropic"
	// AnthropicAddress is the service's own address.
	AnthropicAddress = "https://api.anthropic.com"
	// anthropicVersion is the version of the API every call names.
	anthropicVersion = "2026-10-21"
	// anthropicMost is the most tokens one answer may be: the service
	// takes no call that sets no limit. An answer that reaches it is an
	// error, as one cut off is.
	anthropicMost = 16000
)

// Anthropic returns a client of the Anthropic connector at address, such
// as AnthropicAddress, with the account's key.
func Anthropic(address, key string) *Client {
	c := client("Anthropic", "Anthropic's model", address, key, "/v1/messages", anthropicModels)
	c.converse = anthropicConverse
	return c
}

// anthropicCall is a call to c's service at path, carrying the key and
// the API's version as the service reads them.
func anthropicCall(ctx context.Context, c *Client, method, path string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.address+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", c.key)
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// anthropicModels lists the account's models (GET /v1/models), each by
// its id and the name the service shows for it, in the service's order:
// the newest first. One page of a thousand holds them all.
func anthropicModels(ctx context.Context, c *Client) ([]Listed, error) {
	const what = "list Anthropic's models"
	req, err := anthropicCall(ctx, c, http.MethodGet, "/v1/models?limit=1000", nil)
	if err != nil {
		return nil, c.fail(what, err)
	}
	var out struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"display_name"`
		} `json:"data"`
	}
	if err := c.do(req, &out); err != nil {
		return nil, c.fail(what, err)
	}
	if out.Data == nil {
		return nil, c.fail(what, errors.New("the answer held no list of models"))
	}
	models := make([]Listed, 0, len(out.Data))
	for _, m := range out.Data {
		models = append(models, Listed{ID: m.ID, Name: m.Name})
	}
	return models, nil
}

// anthropicBlocks is m's content as the Messages API reads it. A picture
// comes before the words about it. A call's arguments are sent as the
// JSON they are, "{}" for none; a tool's turn is the result of its call.
func anthropicBlocks(m Message) []any {
	if m.Role == "tool" {
		return []any{map[string]any{"type": "tool_result", "tool_use_id": m.CallID, "content": m.Content}}
	}
	var blocks []any
	for _, im := range m.Images {
		blocks = append(blocks, map[string]any{"type": "image",
			"source": map[string]string{"type": "base64", "media_type": im.MediaType, "data": im.Data}})
	}
	// The service refuses a block of no text.
	if strings.TrimSpace(m.Content) != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
	}
	for _, call := range m.Calls {
		input := json.RawMessage(call.Arguments)
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		blocks = append(blocks, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Name, "input": input})
	}
	return blocks
}

// anthropicConverse asks the model name for the next turn of messages
// through the Messages API (POST /v1/messages), as Converse says.
//
// The API reads a conversation in its own form. The system's text goes
// beside the messages. The tools' answers are a user's message, and
// turns of one role that follow each other are sent as one message: the
// answers to calls made together must come back together.
//
// The model's thinking is not kept, so none is sent back with a later
// turn. The service checks thinking it is given again against the
// conversation it came from, and Comm Head shortens an old conversation.
func anthropicConverse(ctx context.Context, c *Client, name string, messages []Message, tools []Tool) (Reply, error) {
	what := "ask " + c.asks + " " + name
	type turn struct {
		Role    string `json:"role"`
		Content []any  `json:"content"`
	}
	var system []string
	turns := []turn{}
	for _, m := range messages {
		if m.Role == "system" {
			system = append(system, m.Content)
			continue
		}
		role := m.Role
		if role == "tool" {
			role = "user"
		}
		if n := len(turns); n > 0 && turns[n-1].Role == role {
			turns[n-1].Content = append(turns[n-1].Content, anthropicBlocks(m)...)
			continue
		}
		turns = append(turns, turn{Role: role, Content: anthropicBlocks(m)})
	}
	call := map[string]any{"model": name, "max_tokens": anthropicMost, "messages": turns}
	if len(system) > 0 {
		call["system"] = strings.Join(system, "\n\n")
	}
	if len(tools) > 0 {
		offered := make([]any, len(tools))
		for i, t := range tools {
			schema := t.Parameters
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object"}`) // the service takes no tool without one
			}
			offered[i] = map[string]any{"name": t.Name, "description": t.Description, "input_schema": schema}
		}
		call["tools"] = offered
	}
	body, err := json.Marshal(call)
	if err != nil {
		return Reply{}, c.fail(what, err) // a tool's schema or a call's arguments that are not JSON
	}
	req, err := anthropicCall(ctx, c, http.MethodPost, c.chat, body)
	if err != nil {
		return Reply{}, c.fail(what, err)
	}
	var out struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			In  int `json:"input_tokens"`
			Out int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := c.do(req, &out); err != nil {
		return Reply{}, c.fail(what, err)
	}
	reply := Reply{Usage: Usage{In: out.Usage.In, Out: out.Usage.Out, Known: out.Usage.In > 0 && out.Usage.Out > 0}}
	var text []string
	for _, b := range out.Content {
		switch b.Type {
		case "text":
			text = append(text, b.Text)
		case "tool_use":
			reply.Calls = append(reply.Calls, Call{ID: b.ID, Name: b.Name, Arguments: string(b.Input)})
		}
	}
	reply.Text = strings.Join(text, "")
	switch {
	case out.StopReason == "refusal":
		return Reply{}, c.fail(what, errors.New("the model declined to answer"))
	case out.StopReason == "max_tokens":
		return Reply{}, c.fail(what, errors.New("the answer was cut off at its length limit"))
	case strings.TrimSpace(reply.Text) == "" && len(reply.Calls) == 0:
		return Reply{}, c.fail(what, errors.New("the answer held no text"))
	}
	return reply, nil
}
