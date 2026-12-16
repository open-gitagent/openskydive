// The agent's conversation with a real-time model: the live harness. One
// connection stays open for a whole chat, so the model takes each thing a
// person says the moment it comes, with what was said before already
// there.

package commhead

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// liveRules are what a live agent is told after its other rules: a
// real-time model tends to say what it is about to do before each action,
// which a person waits through.
const liveRules = `Act at once: call the tool, and never say beforehand what you are about to do. Say nothing between tool calls either. Speak only when the task is done or you need the person, in one short sentence.`

// liveTalk is one open conversation of agent a with its real-time model.
// The service keeps what was said, and drops the oldest of it by itself
// when the conversation grows past what the model takes.
type liveTalk struct {
	a    *ownAgent
	open *model.Live
	// shown is the last picture of the screen the model was given, in a
	// chat that lets it watch.
	shown string
}

// written writes each clip's words into the session's events once the
// service has written them down, so the person reads what was heard. It
// returns when the connection ends.
func (t *liveTalk) written() {
	for words := range t.open.Heard() {
		if words = strings.TrimSpace(words); words == "" {
			continue
		}
		if _, err := t.a.guard.Emit(protocol.Event{Kind: protocol.KindPersonMessage, Text: t.a.hide(words)}); err != nil {
			t.a.lg.Printf("write what the person said: %v", err)
		}
	}
}

// show gives the model the screen as it is now, in a chat that lets it
// watch, when the screen has changed since the picture it was last
// given. A picture that cannot be taken stops no answer: the agent still
// has its tools to read the screen with.
func (t *liveTalk) show(ctx context.Context) error {
	if t.a.look == nil {
		return nil
	}
	picture, err := t.a.look(ctx)
	if err != nil {
		t.a.lg.Printf("take a picture of the screen for the agent: %v", err)
		return nil
	}
	if picture.Data == t.shown {
		return nil
	}
	t.shown = picture.Data
	return t.open.Watch(ctx, picture)
}

// hear gives the model the clips the person said since the agent last
// asked, as sound: the model hears them itself, with no speech-to-text
// first.
func (t *liveTalk) hear(ctx context.Context) error {
	if t.a.clips == nil {
		return nil
	}
	for _, clip := range t.a.clips() {
		if err := t.open.Hear(ctx, clip); err != nil {
			return err
		}
	}
	return nil
}

// end closes the connection.
func (t *liveTalk) end() {
	if err := t.open.Close(); err != nil {
		t.a.lg.Printf("close the agent's live conversation: %v", err)
	}
}

// turn plays one turn over the open connection, as modelTalk says.
func (t *liveTalk) turn(ctx context.Context, text string, row int, step string) (string, error) {
	a := t.a
	var used protocol.Usage
	defer a.spent(&used, row, step)
	err := t.open.Say(ctx, text)
	if err == nil {
		err = t.hear(ctx)
	}
	if err != nil {
		return "", errors.New(a.hide(err.Error()))
	}
	said := ""
	for range maxRounds {
		reply, err := t.respond(ctx)
		if err != nil {
			return "", errors.New(a.hide(err.Error()))
		}
		if err := a.heard(reply, &used, row, step); err != nil {
			return "", err
		}
		if reply.Text != "" {
			said = reply.Text
		}
		if len(reply.Calls) == 0 {
			return said, nil
		}
		answers, pictures, stopped, err := a.answerCalls(ctx, reply.Calls)
		if err != nil {
			return "", err
		}
		if err := t.give(ctx, reply.Calls, answers, pictures); err != nil {
			return "", errors.New(a.hide(err.Error()))
		}
		if stopped {
			return said, nil
		}
	}
	return "", fmt.Errorf("the agent called tools %d times without an answer", maxRounds)
}

// heardEvery is how often a live agent looks, while its model answers,
// for something the person said meanwhile.
const heardEvery = 50 * time.Millisecond

// respond waits for the model's answer. When the person says something
// while it is being made, the answer is cancelled, their words are added
// to the conversation and a new answer is asked for: a change of mind
// does not wait for the action the model was about to ask for.
func (t *liveTalk) respond(ctx context.Context) (model.Reply, error) {
	for {
		if err := t.show(ctx); err != nil {
			return model.Reply{}, err
		}
		answered := make(chan struct{})
		go t.cancelWhenTold(ctx, answered)
		reply, err := t.open.Respond(ctx)
		close(answered)
		if !errors.Is(err, model.ErrCancelled) {
			return reply, err
		}
		if err := t.open.Say(ctx, "While you were answering, the person said: "+t.a.hide(strings.Join(t.a.told(), "\n"))+"\nDo as they say."); err != nil {
			return model.Reply{}, err
		}
		if err := t.hear(ctx); err != nil {
			return model.Reply{}, err
		}
	}
}

// cancelWhenTold cancels the answer under way once the person has said
// something the agent has not read, and returns when the answer is there.
func (t *liveTalk) cancelWhenTold(ctx context.Context, answered <-chan struct{}) {
	if t.a.unread == nil {
		return
	}
	tick := time.NewTicker(heardEvery)
	defer tick.Stop()
	for {
		select {
		case <-answered:
			return
		case <-tick.C:
			if t.a.unread() {
				if err := t.open.Cancel(ctx); err != nil {
					t.a.lg.Printf("cancel the agent's answer: %v", err)
				}
				return
			}
		}
	}
}

// give adds the answers of calls to the conversation, then the newest of
// the pictures the tools gave: a result holds text alone, so a picture
// follows as something the person shows. Clips the person said meanwhile
// come last.
func (t *liveTalk) give(ctx context.Context, calls []model.Call, answers []string, pictures []model.Image) error {
	for i, call := range calls {
		if err := t.open.Result(ctx, call.ID, answers[i]); err != nil {
			return err
		}
	}
	if len(pictures) > 0 {
		if err := t.open.Show(ctx, "The picture the tools gave last:", pictures[len(pictures)-1]); err != nil {
			return err
		}
	}
	// A tool's answer carries the note of what the person said meanwhile;
	// the sound itself follows it.
	return t.hear(ctx)
}
