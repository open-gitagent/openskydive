// The session's agent in Comm Head's own loop: each turn a completion
// from the agent's model, offered the driver's tools, each call answered
// through the guard, for a computer without gitagent or an agent that
// asks for it. A live agent's turns go over one open connection instead
// (livetalk.go).

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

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

// screenNow goes with the picture of the screen a chat that watches gives
// the model before a completion.
const screenNow = "The screen as it is now. x and y read off it are points on the screen."

// repeatedCall answers a call the model makes a third time running.
const repeatedCall = "Not made: you made this same call twice just now, and it changes nothing. Act another way, or say what stops you."

// spokenEvery is how often a completion under way checks whether the
// person said something new.
const spokenEvery = 100 * time.Millisecond

// errSpoken ends a completion the person spoke over.
var errSpoken = errors.New("the person said something new")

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
	// live says the model is a real-time one, talked to over one open
	// connection (the live harness).
	live bool
}

// modelTalk is one conversation with the agent's model, over its
// completions or over one open connection.
type modelTalk interface {
	// turn gives the agent the user message text and answers each tool
	// call it asks for through the guard, writing what it says as message
	// events of row and step, until it calls no more tools; then what the
	// turn used of the model as one usage event. It returns the agent's
	// last words.
	turn(ctx context.Context, text string, row int, step string) (string, error)
	// end closes the conversation.
	end()
}

// Take asks the agent to do the one step t puts in words, in a
// conversation of its own, and reads its RESULT line once it calls no
// more tools. Past its limit it is stopped.
func (a *ownAgent) Take(ctx context.Context, t runner.Task) (runner.Taken, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, a.limit, fmt.Errorf("the agent ran past its %s", a.limit))
	defer cancel()
	talk, err := a.begin(ctx, agentRules, false)
	if err != nil {
		return runner.Taken{}, err
	}
	defer talk.end()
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
	talk, err := a.begin(ctx, chatRules, true)
	if err != nil {
		return protocol.OutcomeFailed, err.Error()
	}
	defer talk.end()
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
	// shown is the last picture of the screen the model was given, in a
	// chat that lets it watch.
	shown string
}

// thisSystem tells the agent which system the computer runs, where its
// shortcuts differ from the ones a model reaches for first: on a Mac the
// address bar is cmd+L, not ctrl+L.
func thisSystem() string {
	if runtime.GOOS == "darwin" {
		return "\nThis computer is a Mac: its shortcuts use cmd where Windows uses ctrl, as cmd+L, cmd+T and cmd+W."
	}
	return ""
}

// whyArg is the argument a chat's agent gives with each action: a few
// plain words saying why, which the person sees beside the action and in
// an approval. The driver takes no notice of it.
const whyArg = `{"type": "string", "description": "A few plain words for the person watching: why this action, such as \"to start a new document\"."}`

// withWhy is a tool's input schema with whyArg among its properties; a
// tool that gives no schema takes an object.
func withWhy(schema json.RawMessage) (json.RawMessage, error) {
	s := map[string]any{"type": "object"}
	if len(schema) > 0 {
		if err := json.Unmarshal(schema, &s); err != nil {
			return nil, fmt.Errorf("read its schema: %w", err)
		}
	}
	props, _ := s["properties"].(map[string]any)
	if props == nil {
		props = map[string]any{}
	}
	props["why"] = json.RawMessage(whyArg)
	s["properties"] = props
	return json.Marshal(s)
}

// begin starts a conversation whose instructions are the definition's
// with rules after them, offering the driver's tools; in a chat, where a
// person watches each action, each with why (withWhy).
func (a *ownAgent) begin(ctx context.Context, rules string, why bool) (modelTalk, error) {
	tools, err := a.tools(ctx)
	if err != nil {
		return nil, err
	}
	offered := make([]model.Tool, len(tools))
	for i, t := range tools {
		offered[i] = model.Tool{Name: t.Name, Description: t.Description, Parameters: t.InputSchema}
		if why {
			if offered[i].Parameters, err = withWhy(t.InputSchema); err != nil {
				return nil, fmt.Errorf("offer %s: %w", t.Name, err)
			}
		}
	}
	system := strings.TrimSpace(a.instructions + "\n\n" + rules + thisSystem())
	if a.live {
		open, err := a.client.Live(ctx, a.model, system+"\n"+liveRules, offered)
		if err != nil {
			return nil, errors.New(a.hide(err.Error()))
		}
		t := &liveTalk{a: a, open: open}
		go t.written()
		return t, nil
	}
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

// end closes nothing: each completion is a call of its own.
func (c *conversation) end() {}

// heard writes what one reply of the model's said as a message event of
// row and step, and adds what it used to used.
func (a *ownAgent) heard(reply model.Reply, used *protocol.Usage, row int, step string) error {
	used.Requests++
	used.InputTokens += int64(reply.Usage.In)
	used.OutputTokens += int64(reply.Usage.Out)
	if reply.Text == "" {
		return nil
	}
	_, err := a.guard.Emit(protocol.Event{Kind: protocol.KindMessage, Row: row, Step: step, Text: a.hide(reply.Text)})
	return err
}

// spent writes what a turn used of the model as one usage event of row
// and step; none for a turn that reached no reply.
func (a *ownAgent) spent(used *protocol.Usage, row int, step string) {
	if used.Requests == 0 {
		return
	}
	if _, err := a.guard.Emit(protocol.Event{Kind: protocol.KindUsage, Row: row, Step: step, Usage: used}); err != nil {
		a.lg.Printf("write the agent's usage: %v", err)
	}
}

// show adds the screen as it is now to the conversation, in a chat that
// lets its agent watch, when it has changed since the picture last given:
// the agent sees where things are with every completion, and takes no
// picture itself. The picture before it is taken out whole, message and
// all: a row of messages standing in for old pictures reads to the model
// as a row of new turns. With the picture go the open windows, so the
// agent need not ask for them. A picture that cannot be taken stops no
// answer: the agent still has its tools.
func (c *conversation) show(ctx context.Context) {
	if c.a.look == nil {
		return
	}
	picture, err := c.a.look(ctx)
	if err != nil {
		c.a.lg.Printf("take a picture of the screen for the agent: %v", err)
		return
	}
	if picture.Data == c.shown {
		return
	}
	c.shown = picture.Data
	c.messages = slices.DeleteFunc(c.messages, func(m model.Message) bool { return m.Role == "user" && strings.HasPrefix(m.Content, screenNow) })
	text := screenNow
	if c.a.windows != nil {
		if open := c.a.windows(ctx); open != "" {
			text += "\nThe open windows, the one in front marked focused:\n" + c.a.hide(open)
		}
	}
	c.messages = append(c.messages, model.Message{Role: "user", Content: text, Images: []model.Image{picture}})
	c.trim()
}

// ask asks the model for its next reply. What the person says meanwhile
// ends the asking with errSpoken, so their words go to the model at once
// and not after a step they no longer want.
func (c *conversation) ask(ctx context.Context) (model.Reply, error) {
	a := c.a
	if a.unread == nil {
		return a.client.Converse(ctx, a.model, c.messages, c.tools)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var spoken atomic.Bool
	go func() {
		tick := time.NewTicker(spokenEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if a.unread() {
					spoken.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	reply, err := a.client.Converse(ctx, a.model, c.messages, c.tools)
	if err != nil && spoken.Load() {
		return model.Reply{}, errSpoken
	}
	return reply, err
}

// asked names the calls of one reply by their tools and arguments, and
// not their ids, which differ each time the model asks.
func asked(calls []model.Call) string {
	var b strings.Builder
	for _, c := range calls {
		b.WriteString(c.Name + "\x00" + c.Arguments + "\x00")
	}
	return b.String()
}

// turn plays one turn over the model's completions, as modelTalk says.
// In a chat, words that are an instant command are done at once instead.
func (c *conversation) turn(ctx context.Context, text string, row int, step string) (string, error) {
	a := c.a
	if row == 0 && step == "" && c.instant(ctx, text) {
		return "", nil
	}
	c.messages = append(c.messages, model.Message{Role: "user", Content: text})
	var used protocol.Usage
	defer a.spent(&used, row, step)
	said, last, repeats := "", "", 0
	for range maxRounds {
		c.show(ctx)
		reply, err := c.ask(ctx)
		if errors.Is(err, errSpoken) {
			c.messages = append(c.messages, model.Message{Role: "user", Content: "The person says now: " + a.hide(strings.Join(a.told(), "\n"))})
			continue
		}
		if err != nil {
			return "", errors.New(a.hide(err.Error()))
		}
		if err := a.heard(reply, &used, row, step); err != nil {
			return "", err
		}
		if reply.Text != "" {
			said = reply.Text
		}
		c.messages = append(c.messages, model.Message{Role: "assistant", Content: reply.Text, Calls: reply.Calls})
		if len(reply.Calls) == 0 {
			return said, nil
		}
		if made := asked(reply.Calls); made == last {
			repeats++
		} else {
			last, repeats = made, 0
		}
		var answers []string
		var pictures []model.Image
		stopped := false
		if repeats >= 2 {
			answers = slices.Repeat([]string{repeatedCall}, len(reply.Calls))
		} else if answers, pictures, stopped, err = a.answerCalls(ctx, reply.Calls); err != nil {
			return "", err
		}
		for i, call := range reply.Calls {
			c.messages = append(c.messages, model.Message{Role: "tool", CallID: call.ID, Content: answers[i]})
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
