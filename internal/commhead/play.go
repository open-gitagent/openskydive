// What a session plays on the computer: its workflow, through the guard,
// on the driver, with its agent when the computer can run one; or its
// instruction, as a chat with its agent.

package commhead

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"runtime"
	"strings"
	"sync"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
	"github.com/open-gitagent/openskydive/internal/sessions"
	"github.com/open-gitagent/openskydive/internal/vault"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// play is what a session plays with driver d, vault v (nil when the
// computer has none) and the agent ag sets up. It parses the workflow,
// fits the session's values to it, reads the secrets it names from v, and
// has the runner play it through the guard, handing a step whose target
// is lost to the session's agent. The guard holds every sealed value, the
// secrets among them, and hides the model's key, so no event shows one, the
// session's last included. The agent calls through the guard's agent view
// (guard.Agent), which knows the step it was handed.
//
// A session the computer cannot play ends failed before its first step,
// saying why: a secret needs a vault, and a chat needs the agent. A
// workflow's session with no agent says why in a message and plays on.
func play(d guard.Driver, hv *heldVault, pictures func() bool, ag agentSetup) sessions.Player {
	return func(ctx context.Context, session *sessions.Session) (string, string) {
		v := hv.get() // the vault the session starts with, kept to its end
		s := session.Sent
		if s.Workflow == nil {
			return chat(ctx, session, d, v, pictures, ag)
		}
		w, b, err := fitted(ctx, *s.Workflow, s.Inputs, s.Rows, v)
		if err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
		key, noKey := modelKeyFor(ctx, s, v)
		step := &handedStep{}
		g, err := guard.New(d, guard.Rules{Permissions: s.Permissions, Sealed: b.Sealed, Hidden: hidden(s, key), Pictures: pictures, Handed: step.get},
			session.Ask, session.Emit)
		if err != nil {
			return protocol.OutcomeFailed, fmt.Sprintf("the guard cannot take the session: %v", err)
		}
		sa, why, done := ag.agentFor(ctx, s, key, noKey, g.Agent(), session.Told, session.Unread, nil, nil, nil, nil, nil)
		defer done()
		// A nil agent in the runner's interface would not be nil, so the
		// runner is given no agent at all when there is none.
		var a runner.Agent
		if sa != nil {
			a = handing{Agent: sa, step: step}
			session.Listen(g.Scrub)
		} else if _, err := g.Emit(protocol.Event{Kind: protocol.KindMessage, Text: "This session has no agent: " + why}); err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
		outcome, why := runner.Play(ctx, g, a, w, b, s.From, g.Emit, session)
		return outcome, g.Scrub(why)
	}
}

// noFit is a workflow this computer cannot play as it was sent, and why:
// it does not parse, was recorded on another system, or the values given
// do not fit it.
type noFit struct{ why string }

// Error says why the workflow does not fit.
func (e *noFit) Error() string { return e.why }

// fitted parses the workflow wf, fits the values inputs and rows to it,
// and reads the secrets it names from vault v (nil when the computer has
// none) into the sealed values: what a session and a target check both
// need before the guard takes the workflow. Its error says why in words,
// and is a *noFit when the fault is in what was sent.
func fitted(ctx context.Context, wf protocol.Workflow, inputs map[string]string, rows []map[string]string, v vault.Vault) (*workflows.Workflow, *workflows.Bound, error) {
	w, err := workflows.Parse([]byte(wf.File))
	if err != nil {
		return nil, nil, &noFit{fmt.Sprintf("workflow %s version %d does not parse: %v", wf.ID, wf.Version, err)}
	}
	if w.System != runtime.GOOS {
		return nil, nil, &noFit{fmt.Sprintf("workflow %s plays on %s, and this computer runs %s", wf.ID, w.System, runtime.GOOS)}
	}
	b, err := w.Bind(inputs, rows)
	if err != nil {
		return nil, nil, &noFit{fmt.Sprintf("the values do not fit workflow %s: %v", wf.ID, err)}
	}
	if names := w.Secrets(); len(names) > 0 {
		if v == nil {
			return nil, nil, fmt.Errorf("workflow %s needs the vault's %s, and this computer has no vault", wf.ID, strings.Join(names, ", "))
		}
		secrets, err := v.Read(ctx, names)
		if err != nil {
			return nil, nil, fmt.Errorf("workflow %s needs the vault's %s: %v", wf.ID, strings.Join(names, ", "), err)
		}
		maps.Copy(b.Sealed, secrets)
	}
	return w, b, nil
}

// chat plays a session's instruction as a chat with its agent, through the
// guard's agent view on driver d, with vault v for its model's key: the
// instruction is the person's first message, when it has one, and each
// thing they tell the agent after is its next task. No step is handed in a
// chat, so what the agent may send or submit goes as the chat's permission
// mode says, ask when it says none. A person asked to approve an action is
// waited for up to the chat's idle time, as for their next message. A chat
// with no agent ends failed, saying why.
func chat(ctx context.Context, session *sessions.Session, d guard.Driver, v vault.Vault, pictures func() bool, ag agentSetup) (string, string) {
	s := session.Sent
	key, noKey := modelKeyFor(ctx, s, v)
	ask := func(ctx context.Context, id, question string) (protocol.Approval, error) {
		ctx, cancel := context.WithTimeout(ctx, ag.idle)
		defer cancel()
		return session.Ask(ctx, id, question)
	}
	g, err := guard.New(d, guard.Rules{Permissions: s.Permissions, Sealed: map[string]string{}, Hidden: hidden(s, key), Pictures: pictures,
		PermissionMode: cmp.Or(s.PermissionMode, protocol.PermissionAsk)}, ask, session.Emit)
	if err != nil {
		return protocol.OutcomeFailed, fmt.Sprintf("the guard cannot take the session: %v", err)
	}
	// A chat that lets its agent watch gives the model the screen as it
	// is, not through the guard: a chat holds no sealed value a picture
	// could show, and the computer's own setting still turns pictures off.
	var look func(context.Context) (model.Image, error)
	var windows func(context.Context) string
	if s.Watch {
		if !pictures() {
			return protocol.OutcomeFailed, "the agent cannot watch the screen: " + errScreenshotsOff.Error()
		}
		look = func(ctx context.Context) (model.Image, error) { return lookAt(ctx, d) }
		windows = func(ctx context.Context) string { return windowsAt(ctx, d, g) }
	}
	a, why, done := ag.agentFor(ctx, s, key, noKey, g.Agent(), session.Told, session.Unread, session.StopAsked, session.Waited, session.Clips, look, windows)
	defer done()
	if a == nil {
		return protocol.OutcomeFailed, "a chat needs the agent: " + why
	}
	session.Listen(g.Scrub)
	if s.Agent.Harness == protocol.HarnessLive {
		session.TakeClips()
	}
	if s.Instruction != "" {
		if _, err := g.Emit(protocol.Event{Kind: protocol.KindPersonMessage, Text: s.Instruction}); err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
	}
	outcome, why := a.Chat(ctx, s.Instruction, session.Next)
	return outcome, g.Scrub(why)
}

// lookAt takes a picture of the whole screen from driver d for a model to
// see: a JPEG, as the screen's stream sends.
func lookAt(ctx context.Context, d guard.Driver) (model.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, screenLimit)
	defer cancel()
	res, err := d.Call(ctx, "read_screen", map[string]any{})
	if err != nil {
		return model.Image{}, err
	}
	picture, err := pictureIn(res)
	if err != nil {
		return model.Image{}, err
	}
	frame, err := frameOf(picture)
	if err != nil {
		return model.Image{}, err
	}
	return model.Image{MediaType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(frame)}, nil
}

// windowsAt lists the open windows as driver d's find_windows says them,
// to go with a picture of the screen; "" when it cannot. Guard g is shown
// them too, so the agent may send keys to a window of the list.
func windowsAt(ctx context.Context, d guard.Driver, g *guard.Guard) string {
	ctx, cancel := context.WithTimeout(ctx, screenLimit)
	defer cancel()
	res, err := d.Call(ctx, "find_windows", map[string]any{})
	if err != nil {
		return ""
	}
	r, err := readResult(res)
	if err != nil || r.IsError {
		return ""
	}
	g.Shown(res)
	return r.text("\n")
}

// modelKeyFor reads the key of the model session s's agent runs on from
// vault v (nil when the computer has none), by the name its connector
// gives it, such as "openai-api-key". It returns "" with why when the key
// cannot be read, and "" and "" when s has no agent, so nothing is read.
func modelKeyFor(ctx context.Context, s protocol.Session, v vault.Vault) (key, why string) {
	connector, _, _ := protocol.SplitModel(s.Agent.Model)
	switch {
	case s.Agent.Model == "":
		return "", ""
	case v == nil:
		return "", "this computer has no vault to read the model's key from"
	}
	name := workflows.ModelKey(connector)
	keys, err := v.Read(ctx, []string{name})
	if err != nil {
		return "", "the vault cannot give the model's key: " + err.Error()
	}
	return keys[name], ""
}

// hidden is the key of the model session s's agent runs on, as the guard
// hides it, by its vault name; none when key is "".
func hidden(s protocol.Session, key string) map[string]string {
	if key == "" {
		return nil
	}
	connector, _, _ := protocol.SplitModel(s.Agent.Model)
	return map[string]string{workflows.ModelKey(connector): key}
}

// handedStep is the target and value of the step the session's agent takes
// now, which the guard asks before an agent's action that may finish or
// types a sealed value.
type handedStep struct {
	mu     sync.Mutex
	target protocol.Target
	value  string
	on     bool
}

// get returns the target and value of the step handed now, and false when
// none is.
func (h *handedStep) get() (protocol.Target, string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.target, h.value, h.on
}

// set makes the step with target t and value the step handed now, or none
// when on is false.
func (h *handedStep) set(t workflows.Target, value string, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.target, h.value, h.on = protocol.Target{Window: t.Window, App: t.App, Role: t.Role, Name: t.Name, Row: t.Row, ID: t.ID}, value, on
	for _, c := range t.In {
		h.target.In = append(h.target.In, protocol.Container{Role: c.Role, Name: c.Name})
	}
}

// handing is a session's agent that tells step, while it takes one, which
// step it was handed.
type handing struct {
	runner.Agent
	step *handedStep
}

// Take has the agent take t's step, the step handed until it is done.
func (h handing) Take(ctx context.Context, t runner.Task) (runner.Taken, error) {
	h.step.set(t.Target, t.Value, true)
	defer h.step.set(workflows.Target{}, "", false)
	return h.Agent.Take(ctx, t)
}
