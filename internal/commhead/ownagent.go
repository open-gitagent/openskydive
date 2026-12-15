// The session's agent in Comm Head's own loop: each turn a completion
// from the agent's model, offered the driver's tools, each call answered
// through the guard, for a computer without gitagent or an agent that
// asks for it.

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// maxRounds is the most completions one task of the agent's takes: a
// model that keeps calling tools is stopped there, as gitagent stops at
// its own limit.
const maxRounds = 60

// keptToolText is how many bytes of the tools' answers each completion is
// sent, the newest first: past it, an older answer is sent as leftOut, so
// a long turn or chat stays within what the model takes. A variable, so a test
// can shorten it.
var keptToolText = 256 << 10

// leftOut stands in for a tool's answer the conversation no longer sends.
const leftOut = "(an earlier answer, left out to keep the conversation short: read again what you need)"

// pictureLeftOut stands in for pictures the conversation no longer sends.
const pictureLeftOut = "(an earlier picture, left out: only the newest is sent)"

// ownAgent is the agent of one session in Comm Head's own loop: a
// conversation with its model, kept for a whole chat, or one for each
// step handed over.
type ownAgent struct {
	agentSession
	client       *model.Client
	model        string // the model's name, as its connector knows it
	instructions string // the definition's own: its SOUL.md, then its RULES.md
}

// Take asks the agent to do the one step t puts in words, in a
// conversation of its own, and reads its RESULT line once it calls no
// more tools. Past its limit it is stopped.
func (a *ownAgent) Take(ctx context.Context, t runner.Task) (runner.Taken, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, a.limit, fmt.Errorf("the agent ran past its %s", a.limit))
	defer cancel()
	talk, err := a.begin(ctx, agentRules)
	if err != nil {
		return runner.Taken{}, err
	}
	said, err := talk.turn(ctx, a.task(t), t.Row, t.Step)
	switch {
	case ctx.Err() != nil:
		return runner.Taken{}, context.Cause(ctx)
	case err != nil:
		return runner.Taken{}, err
	}
	taken := result(said)
	taken.Did = a.steps.actions
	return taken, nil
}

// Chat is a chat with the agent in one conversation, so it remembers the
// turns before, as chatLoop plays it. A person's stop of the task refuses
// the agent's next tool call and ends its turn there.
func (a *ownAgent) Chat(ctx context.Context, first string, next func(context.Context) ([]string, error)) (outcome, why string) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	talk, err := a.begin(ctx, chatRules)
	if err != nil {
		return protocol.OutcomeFailed, err.Error()
	}
	return a.chatLoop(ctx, stop, first, next,
		func(ctx context.Context, text string) error {
			_, err := talk.turn(ctx, text, 0, "")
			return err
		})
}

// conversation is one conversation with the agent's model: what was said
// so far, and the tools offered.
type conversation struct {
	a        *ownAgent
	messages []model.Message
	tools    []model.Tool
}

// begin starts a conversation whose instructions are the definition's
// with rules after them, offering the driver's tools.
func (a *ownAgent) begin(ctx context.Context, rules string) (*conversation, error) {
	tools, err := a.tools(ctx)
	if err != nil {
		return nil, err
	}
	offered := make([]model.Tool, len(tools))
	for i, t := range tools {
		offered[i] = model.Tool{Name: t.Name, Description: t.Description, Parameters: t.InputSchema}
	}
	system := strings.TrimSpace(a.instructions + "\n\n" + rules)
	return &conversation{a: a, messages: []model.Message{{Role: "system", Content: system}}, tools: offered}, nil
}

// trim keeps what each completion is sent within bounds: the newest
// picture alone, as every picture is sent again with every completion and
// is a few MiB; and the tools' answers, newest first, up to keptToolText
// bytes, the newest answer always whole.
func (c *conversation) trim() {
	pictured, kept, newest := false, 0, true
	for i := len(c.messages) - 1; i >= 0; i-- {
		m := &c.messages[i]
		if len(m.Images) > 0 {
			if pictured {
				m.Images, m.Content = nil, pictureLeftOut
			}
			pictured = true
		}
		if m.Role != "tool" || m.Content == leftOut {
			continue
		}
		kept += len(m.Content)
		if kept > keptToolText && !newest {
			m.Content = leftOut
		}
		newest = false
	}
}

// turn gives the agent the user message text and answers each tool call
// it asks for through the guard, writing what it says as message events
// of row and step, until it calls no more tools; then what the turn used
// of the model as one usage event. It returns the agent's last words.
func (c *conversation) turn(ctx context.Context, text string, row int, step string) (string, error) {
	a := c.a
	c.messages = append(c.messages, model.Message{Role: "user", Content: text})
	var used protocol.Usage
	defer func() {
		if used.Requests > 0 {
			if _, err := a.guard.Emit(protocol.Event{Kind: protocol.KindUsage, Row: row, Step: step, Usage: &used}); err != nil {
				a.lg.Printf("write the agent's usage: %v", err)
			}
		}
	}()
	said := ""
	for range maxRounds {
		reply, err := a.client.Converse(ctx, a.model, c.messages, c.tools)
		if err != nil {
			return "", errors.New(a.hide(err.Error()))
		}
		used.Requests++
		used.InputTokens += int64(reply.Usage.In)
		used.OutputTokens += int64(reply.Usage.Out)
		if reply.Text != "" {
			said = reply.Text
			if _, err := a.guard.Emit(protocol.Event{Kind: protocol.KindMessage, Row: row, Step: step, Text: a.hide(reply.Text)}); err != nil {
				return "", err
			}
		}
		c.messages = append(c.messages, model.Message{Role: "assistant", Content: reply.Text, Calls: reply.Calls})
		if len(reply.Calls) == 0 {
			return said, nil
		}
		var pictures []model.Image
		stopped := false
		for _, call := range reply.Calls {
			ans := toolAnswer{text: "Not made: a person stopped this task.", failed: true}
			if !stopped {
				var err error
				if ans, stopped, err = a.stopped(call.Name); err != nil {
					return "", err
				}
				if !stopped {
					ans = a.answer(ctx, call.Name, json.RawMessage(call.Arguments))
				}
			}
			content := ans.text
			if ans.failed {
				content = "The call failed: " + content
			}
			c.messages = append(c.messages, model.Message{Role: "tool", CallID: call.ID, Content: content})
			for _, p := range ans.pictures {
				pictures = append(pictures, model.Image{MediaType: p.mediaType, Data: p.data})
			}
		}
		if len(pictures) > 0 {
			// Chat Completions take a picture only in a user's message, so the
			// tool's picture follows its result in one.
			c.messages = append(c.messages, model.Message{Role: "user", Content: "The picture the tools gave last:", Images: pictures[len(pictures)-1:]})
		}
		c.trim()
		if stopped {
			return said, nil
		}
	}
	return "", fmt.Errorf("the agent called tools %d times without an answer", maxRounds)
}
