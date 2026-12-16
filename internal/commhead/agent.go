// The session's agent, whichever harness runs it: which one a session
// gets, the rules it is given, and what both harnesses share: the guarded
// tool answers, a person's stop, and a chat's loop.

package commhead

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/open-gitagent/openskydive/internal/agents"
	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// agentRules are what the harness adds to the agent's own instructions for a step
// handed over: one step, through the tools, sealed values as written, and
// the RESULT line that says how it went. What they say the computer
// refuses, the guard's agent view refuses in code (guard.Agent).
const agentRules = `You are doing one step of a recorded workflow on this computer's desktop, with the desktop tools. The workflow could not do it as recorded.
Read the recorded steps you are given around it first. If the screen is not yet where this step can be done, as a form not moved on to the page the step is on, or a field the form needs before it moves on, first do what a person must to get there, then the step. Use only values the step, the recorded steps or a person gives: never make one up; when one is needed that none of them gives, stop and say a person must give it. Never do a step listed as still to come, nor any that would come after them: the workflow plays those itself. A button that only moves a form on to its next page, as Next or Save and Next, you may press; never one that ends the whole task, as Finish, Submit or Send, nor a delete, unless that is your step: the computer refuses such an action anywhere else, and never opens a shell or a terminal, nor types into one. In your last reply, say each thing you did besides the step.
Read the window before you act on it; in a browser, where its read does not tell elements apart, outline_page gives the page's own code.
A value written like ⟪name⟫ is sealed: type it exactly as written; the computer puts the real value in.
End your last reply with one line, and nothing after it:
RESULT {"status": "done"}
or, when a person must decide something first:
RESULT {"status": "needs_person", "why": "<what a person must decide>"}`

// chatRules are what the harness adds to the agent's own instructions in a
// chat: a person's tasks in turn, through the tools, a short word when each
// is done and none before, this computer's own apps, a page opened in one
// call, the picture of the screen first where the chat gives one and the
// window's text where the picture is not enough, expect on what may send or submit, which a person may approve
// first, and nothing deleted, which the guard refuses in a chat whatever
// the agent says. A chat holds no sealed values, so they say nothing of
// them.
const chatRules = `You are working on this computer's desktop for a person, with the desktop tools.
Do the task the person gives you, then stop and say in a sentence or two what you did, or what you need from them. Act at once: never say what you are about to do, and say nothing between tool calls. Instead give every action its why, a few plain words the person reads beside it, such as "to start a new document".
Use this computer's own apps. A remote desktop or a virtual machine in a window is another computer: work inside one only when the person names it. When the person names an app this computer does not have, open the one like it that it has, and say which.
The window named OpenSkydive is how the person talks to you: never read it, click it, move it or close it. Its small panel at the top of the screen is never in your way: do not ask the person to move it, and reach what is under it with the keyboard.
Where a keyboard shortcut does the thing (a new tab, closing a tab, find), use the shortcut and not a click. An app that opens on its Open window, as TextEdit does, starts a new document with the new-document shortcut (cmd+N on a Mac, ctrl+N elsewhere), never a click in that window.
What the person says is heard by a microphone, which also hears a stray word, another language or talk meant for someone else. Act only on a clear instruction; on anything else do nothing and say in a few words that you did not get an instruction.
To open a web page or to search the web, call open_app once with the browser and urls, a search as its address, such as "https://www.google.com/search?q=desktop+agents", also when the browser is open already: never type an address or a search into its address bar.
When you are given the screen as a picture with its open windows, that is the screen as it is now: act from it at once. Click the point you read off the picture, with click_element and x and y alone; type with type_keys and press keys with send_key or send_shortcut on the window's id from the list. Never call find_windows or read_screen then, and never read a window to check an action: the next picture shows what it did. Actions that need no look in between go together in one run_batch. Read a window as text with read_window only when a click at a point missed, or you need words too small to read in the picture, and then act on the elements it names.
With no picture, read the window before you act on it; in a browser, where the read does not tell elements apart, outline_page gives the page's own code.
After you click a field or a search box the keyboard is in it: type there with type_keys on the window, and press Enter with send_key on the window. A field may complete what you type: never type the words again. In a search box or an address bar, press Delete before Enter, which drops what the box added, so Enter looks up what you typed; in a form, leave what the field adds. To add to writing that is already there, first go to its end with send_shortcut (ctrl+End on Windows and Linux, cmd+Down on a Mac), so the new words do not land in the middle. When type_keys answers that it typed the characters, they are typed, even if the picture taken a moment later does not show them all yet: never type any of them again.
An action that may send, submit, save or close (Enter in a message or form box, a Send, Submit or Save button, Ctrl+S, closing a window) goes alone, not in a batch, and without expect: the computer asks the person to approve it. Only if the computer answers that it needs expect, read the window with read_window and give the fields by the element_token it shows. If the person refuses it, do not try it another way: say what you would have done.
When the computer refuses the same action twice, stop: say in a sentence what blocks you, and let the person decide.
Never delete anything: the computer refuses it in a chat, and never opens a shell or a terminal, nor types into one. When a task needs one, stop and say so, and the person does it.`

// chatIdle is how long a chat waits for the person after a turn before it
// ends: a chat holds the computer, which runs one session at a time.
const chatIdle = 30 * time.Minute

// turnLimit is the longest one turn of a chat may take, the time it waits
// for a person's approval left out. A variable, so a test can shorten it.
var turnLimit = 15 * time.Minute

// stepLimit is the longest the agent may take over one step.
const stepLimit = 90 * time.Second

// agentSetup is what Comm Head gives a session's agent: gitagent's
// program, the model services' addresses, and the driver's tools. With no
// program, an agent runs in Comm Head's own loop.
type agentSetup struct {
	command []string
	// addresses holds, by connector, the address of a model service that
	// is not at its usual place, as gitagent asks it: with the version
	// after it, such as "https://models.example/v1".
	addresses map[string]string
	tools     func(ctx context.Context) ([]Tool, error)
	idle      time.Duration // how long a chat waits for the person
	lg        *log.Logger
	// sinceInput is how long ago the computer's mouse or keyboard was last
	// used, false when the system does not say; nil never hands a chat
	// back for it.
	sinceInput func() (time.Duration, bool)
}

// sessionAgent is a session's agent: gitagent, or the loop Comm Head
// runs itself.
type sessionAgent interface {
	runner.Agent
	Chat(ctx context.Context, first string, next func(context.Context) ([]string, error)) (outcome, why string)
}

// agentFor is the agent of session s, run by the model its definition
// names with that model's key, read from the vault, or noKey saying why
// there is none: gitagent, in a folder of its own that holds the
// session's agent definition and gitagent's settings; or Comm Head's own
// loop, when the agent asks for it or gitagent is not installed, which a
// message then says. told gives what a person told the agent, and unread
// whether there is any of it. stop reports a person's stop of a chat's task, nil
// outside a chat; waited how long the chat has waited for a person's
// approvals, nil outside a chat. It is nil, with why, when the session was
// sent with none, the computer cannot run one, or the definition breaks a
// rule. done removes gitagent's folder once the session has ended.
func (ag agentSetup) agentFor(ctx context.Context, s protocol.Session, key, noKey string, g *guard.Guard, told func() []string, unread, stop func() bool,
	waited func() time.Duration, clips func() [][]byte, look func(context.Context) (model.Image, error), windows func(context.Context) string) (a sessionAgent, why string, done func()) {
	done = func() {}
	harness := s.Agent.Harness
	connector, name, _ := protocol.SplitModel(s.Agent.Model)
	switch {
	case s.Agent.Model == "":
		return nil, "it plays as recorded", done
	case !protocol.KnownHarness(harness):
		return nil, fmt.Sprintf("its harness %q is none Comm Head runs", harness), done
	case key == "":
		return nil, noKey, done
	}
	if _, err := agents.Check(s.Agent.Files); err != nil {
		return nil, "its definition breaks a rule: " + strings.ReplaceAll(err.Error(), "\n", "; "), done
	}
	common := agentSession{guard: g, tools: ag.tools, limit: stepLimit, idle: ag.idle, lg: ag.lg,
		told: told, unread: unread, clips: clips, look: look, windows: windows, stopAsked: stop, waited: waited, answers: s.Answers}
	if stop != nil {
		common.sinceInput = ag.sinceInput
	}
	asked := harness == protocol.HarnessOwn || harness == protocol.HarnessLive
	if asked || len(ag.command) == 0 {
		client, ok := model.For(connector, serviceBase(ag.addresses[connector]), key)
		if !ok {
			return nil, fmt.Sprintf("Comm Head's own loop has no connector %q: only gitagent can run this agent", connector), done
		}
		if !asked {
			if _, err := g.Emit(protocol.Event{Kind: protocol.KindMessage, Text: "gitagent is not installed beside Comm Head, so the agent runs in Comm Head's own loop."}); err != nil {
				ag.lg.Printf("session %s: say which harness runs the agent: %v", s.ID, err)
			}
		}
		instructions := s.Agent.Files["SOUL.md"] + "\n\n" + s.Agent.Files["RULES.md"]
		if look != nil && !s.Think {
			// A chat that watches has a person waiting on each step, unless
			// they asked its model to think.
			client = client.Quick()
		}
		return &ownAgent{agentSession: common, client: client, model: name, instructions: strings.TrimSpace(instructions),
			live: harness == protocol.HarnessLive}, "", done
	}
	root, err := os.MkdirTemp("", "commhead-agent-")
	if err != nil {
		return nil, "make the agent's folder: " + err.Error(), done
	}
	done = func() {
		if err := os.RemoveAll(root); err != nil {
			ag.lg.Printf("session %s: remove the agent's folder: %v", s.ID, err)
		}
	}
	dir, home := filepath.Join(root, "agent"), filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		done()
		return nil, "make the agent's home folder: " + err.Error(), func() {}
	}
	files := map[string]string{}
	maps.Copy(files, s.Agent.Files)
	files[".gitagent/gitagent.yaml"] = gitagentSettings
	for path, content := range files {
		if err := writeFile(filepath.Join(dir, filepath.FromSlash(path)), content); err != nil {
			done()
			return nil, fmt.Sprintf("write the agent's file %s: %v", path, err), func() {}
		}
	}
	// gitagent writes what it keeps of a run to a folder of its own, by
	// default /tmp/gitagent, which Windows has not.
	command := append(slices.Clone(ag.command), "--out-dir", filepath.Join(root, "out"))
	return &gitagent{agentSession: common, command: command, dir: dir, env: agentEnv(os.Environ(), home, connector, ag.addresses[connector], key),
		model: s.Agent.Model}, "", done
}

// serviceBase is a model service's address with no version after it, as
// the model client adds its own path: Comm Head's setting names the
// address gitagent asks, which ends in the service's version, /v1 or /v4.
func serviceBase(address string) string {
	address = strings.TrimSuffix(address, "/")
	return strings.TrimSuffix(strings.TrimSuffix(address, "/v4"), "/v1")
}

// agentSession is what a session's agent works with, whichever harness
// runs it: the guard every call and event passes, which hides the
// model's key, the driver's tools, its limits, and what a person tells it.
type agentSession struct {
	guard *guard.Guard
	// tools lists the driver's tools, which the agent is offered.
	tools func(ctx context.Context) ([]Tool, error)
	limit time.Duration // the longest a step may take
	idle  time.Duration // how long a chat waits for the person
	lg    *log.Logger
	// told gives what a person told the agent since it last asked, which
	// stops its next tool call, whose answer gives it; nil when nobody can
	// tell it.
	told func() []string
	// clips gives what a person said to the agent as sound since it last
	// asked, each clip's place in told held by a note; nil when the
	// session takes none.
	clips func() [][]byte
	// look takes a picture of the screen as it is now, for a live agent's
	// model to watch it; nil when the chat does not let it.
	look func(context.Context) (model.Image, error)
	// windows lists the open windows as the driver's find_windows says
	// them, to go with that picture; nil when the chat does not watch.
	windows func(context.Context) string
	// unread reports whether told has something to give; nil when nobody
	// can tell the agent anything.
	unread func() bool
	// stopAsked reports, once, that a person stopped a chat's task; nil
	// outside a chat.
	stopAsked func() bool
	// waited is how long a chat has waited for a person's approvals, which
	// a turn's limit leaves out; nil counts none.
	waited func() time.Duration
	// answers are a person's answers to the questions rows stopped at
	// before, one for each row by its place, "" for none.
	answers []string
	// steps is what the agent did for the step it was last given, or for
	// the chat's task it does now.
	steps did
	// sinceInput is how long ago the mouse or keyboard was last used; nil
	// outside a chat. acted is when the agent's last tool call ended, or
	// its task began, as nanoseconds: input after it is the person's.
	sinceInput func() (time.Duration, bool)
	acted      int64
}

// inputMargin is how long after an action of the agent's the mouse and
// keyboard may still move by it: input later than that is the person's. A
// variable, so a test can shorten it.
var inputMargin = 300 * time.Millisecond

// How the agent gives way to a person at the computer. Variables, so a
// test can shorten them.
var (
	// handsOff is how long the mouse and keyboard must be still before
	// the agent acts again.
	handsOff = 1500 * time.Millisecond
	// handBack is how long the agent waits for that: a person who uses
	// the computer that long has taken it back.
	handBack = 30 * time.Second
	// handsEvery is how often it looks while it waits.
	handsEvery = 100 * time.Millisecond
	// handsSaid is how long it waits before it says that it does.
	handsSaid = 3 * time.Second
)

// inUse reports whether the person's hands are on the mouse or keyboard
// now: they used one within handsOff, and after the agent's last action,
// or the task's start, so what they did to give the task is not counted.
func (c *agentSession) inUse() bool {
	if c.sinceInput == nil {
		return false
	}
	ago, ok := c.sinceInput()
	if !ok || ago >= handsOff {
		return false
	}
	return time.Now().Add(-ago).After(time.Unix(0, atomic.LoadInt64(&c.acted)).Add(inputMargin))
}

// yield waits while the person uses the mouse or keyboard, so the agent
// never acts under their hands, and goes on once they are still.
//
// A person at the computer itself scrolls the chat, clicks its microphone
// and looks at other windows while the agent works, so their input alone
// ends no task. taken is true when they kept at it for handBack: the
// computer is theirs again. asked is true when they asked for the task to
// stop meanwhile. A wait of handsSaid or more is said in the chat.
func (c *agentSession) yield(ctx context.Context) (taken, asked bool) {
	said := false
	for began := time.Now(); c.inUse(); {
		waited := time.Since(began)
		if waited >= handBack {
			return true, false
		}
		if waited >= handsSaid && !said {
			said = true
			if _, err := c.guard.Emit(protocol.Event{Kind: protocol.KindMessage, Text: "I'll go on once your hands are off the mouse and keyboard."}); err != nil {
				c.lg.Printf("say that the agent waits for the person: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return false, false // the call that follows says the session ended
		case <-time.After(handsEvery):
		}
		if c.stopAsked != nil && c.stopAsked() {
			return false, true
		}
	}
	return false, false
}

// hide is text as it may leave the computer: scrubbed by the guard, which
// hides the model's key too, should the harness or the model ever repeat
// it.
func (c *agentSession) hide(text string) string {
	return c.guard.Scrub(text)
}

// task is step t in words as the agent is given it, with a person's
// answer to its row's question when there is one. What the agent did for
// the step before is forgotten.
func (c *agentSession) task(t runner.Task) string {
	c.steps = did{on: true, scrub: c.hide}
	if t.Row > 0 && t.Row <= len(c.answers) && c.answers[t.Row-1] != "" {
		return t.Text + "\n\nA person answered this row's question: " + c.guard.Scrub(c.answers[t.Row-1])
	}
	return t.Text
}

// stopped reports whether a person stopped the task the agent works on,
// before its call of tool: if so, that is written as a task_stopped
// event, and the call's answer tells the agent to stop. What the person
// told it for the task it no longer does is left unread, so it never
// starts as a task of its own.
//
// In a chat, the call waits while a person uses the mouse or keyboard
// (yield). One who keeps using them stops the task the same way: the
// computer is theirs again. What they told the agent meanwhile is then
// its next task.
func (c *agentSession) stopped(ctx context.Context, tool string) (toolAnswer, bool, error) {
	asked := c.stopAsked != nil && c.stopAsked()
	taken := false
	if !asked {
		taken, asked = c.yield(ctx)
	}
	if !asked && !taken {
		return toolAnswer{}, false, nil
	}
	e := protocol.Event{Kind: protocol.KindTaskStopped, Tool: tool}
	switch {
	case taken:
		e.Text = "you kept using the mouse or keyboard, so the computer is yours again"
	case c.told != nil && len(c.told()) > 0:
		e.Text = "what the person told it since its last action was left unread"
	}
	if _, err := c.guard.Emit(e); err != nil {
		return toolAnswer{}, true, err
	}
	return toolAnswer{text: "The person stopped this task: do nothing more for it. Their next message is a new task, which you do as usual.", failed: true}, true, nil
}

// answer makes one tool call the agent asked for, through the guard, as
// answerTool does. When a person told the agent something since its last
// call, the call is not made: its answer gives what they said, so the
// agent reads it before it acts again rather than one action late, and
// decides whether the call still fits.
func (c *agentSession) answer(ctx context.Context, tool string, input json.RawMessage) toolAnswer {
	if c.told != nil {
		if t := c.told(); len(t) > 0 {
			return toolAnswer{text: "This call was not made. A person watching this run says: " + c.hide(strings.Join(t, "\n")) +
				"\nDo as they say; make the call again only if it still fits.", failed: true}
		}
	}
	if c.look != nil {
		input = onScreen(input)
	}
	ans := answerTool(ctx, c.guard, c.hide, c.told, tool, input)
	atomic.StoreInt64(&c.acted, time.Now().UnixNano())
	c.steps.keep(tool, input, ans.structured, ans.failed)
	return ans
}

// answerCalls answers the tool calls of one reply of the model's through
// the guard, in order, and returns each call's answer as the model reads
// it, with the pictures the tools gave. A person's stop of the task
// refuses the call it comes before and each one after it.
func (c *agentSession) answerCalls(ctx context.Context, calls []model.Call) (answers []string, pictures []model.Image, stopped bool, err error) {
	for _, call := range calls {
		ans := toolAnswer{text: "Not made: a person stopped this task.", failed: true}
		if !stopped {
			if ans, stopped, err = c.stopped(ctx, call.Name); err != nil {
				return nil, nil, true, err
			}
			if !stopped {
				ans = c.answer(ctx, call.Name, json.RawMessage(call.Arguments))
			}
		}
		if ans.failed {
			ans.text = "The call failed: " + ans.text
		}
		answers = append(answers, ans.text)
		for _, p := range ans.pictures {
			pictures = append(pictures, model.Image{MediaType: p.mediaType, Data: p.data})
		}
	}
	return answers, pictures, stopped, nil
}

// chatLoop plays a chat: the person's first task, or with first "" their
// first message, then each thing they tell the agent, a turn each, played
// by turn. After each turn it writes what the agent did (writeDid), then
// agent_waiting, and asks next for what
// the person says, unless they said something after the agent's last tool
// call, which is its next task at once. A turn past turnLimit, the time
// it waited for a person's approval left out, ends it failed, through
// stop; a person who says nothing for its idle time ends it done.
func (c *agentSession) chatLoop(ctx context.Context, stop context.CancelCauseFunc, first string, next func(context.Context) ([]string, error),
	turn func(ctx context.Context, text string) error) (outcome, why string) {
	for text := first; ; {
		// With no task, the agent takes what the person said meanwhile, or
		// else waits, and says so, for their next message: before the first
		// turn when the chat starts with none, and after a turn when
		// nothing was told during it.
		if text == "" {
			text = strings.Join(c.told(), "\n")
		}
		if text == "" {
			if _, err := c.guard.Emit(protocol.Event{Kind: protocol.KindAgentWaiting}); err != nil {
				return protocol.OutcomeFailed, err.Error()
			}
			wait, cancel := context.WithTimeout(ctx, c.idle)
			told, err := next(wait)
			cancel()
			switch {
			case ctx.Err() != nil:
				return protocol.OutcomeFailed, context.Cause(ctx).Error()
			case err != nil:
				return protocol.OutcomeDone, fmt.Sprintf("the person said nothing for %s, so the chat ended", inWords(c.idle))
			}
			text = strings.Join(told, "\n")
		}
		c.steps = did{on: true, chat: true, scrub: c.hide}
		end := c.limitTurn(stop)
		atomic.StoreInt64(&c.acted, time.Now().UnixNano())
		err := turn(ctx, text)
		end()
		c.writeDid()
		switch {
		case ctx.Err() != nil:
			return protocol.OutcomeFailed, context.Cause(ctx).Error()
		case err != nil:
			return protocol.OutcomeFailed, err.Error()
		}
		// What the person said after the agent's last tool call is its next
		// task at once. A stop asked after that last call was of the task
		// that has ended.
		told := c.told()
		if len(told) > 0 && c.stopAsked != nil {
			c.stopAsked()
		}
		text = strings.Join(told, "\n")
	}
}

// writeDid writes what the agent did for the chat's task just ended as an
// agent_did event of no step, for a person to make a workflow of; a task
// that acted on nothing writes none. A task cut short writes what it did
// all the same, as those actions were made. An event that cannot be
// written is logged: the chat goes on, as it does without a usage event.
func (c *agentSession) writeDid() {
	if len(c.steps.actions) == 0 {
		return
	}
	if _, err := c.guard.Emit(protocol.Event{Kind: protocol.KindAgentDid, Did: c.steps.actions}); err != nil {
		c.lg.Printf("write what the agent did for the chat's task: %v", err)
	}
}

// limitTurn stops a turn that starts now through stop once it has taken
// turnLimit, the time the chat waits meanwhile for a person's approval
// (waited) left out: a person slow to answer is no agent running long.
// end stops the watch, once the turn is over.
func (c *agentSession) limitTurn(stop context.CancelCauseFunc) (end func()) {
	waited := func() time.Duration { return 0 }
	if c.waited != nil {
		waited = c.waited
	}
	limit, start, before := turnLimit, time.Now(), waited()
	var mu sync.Mutex
	ended := false
	var timer *time.Timer
	var check func()
	check = func() {
		mu.Lock()
		defer mu.Unlock()
		if ended {
			return
		}
		if used := time.Since(start) - (waited() - before); used < limit {
			timer = time.AfterFunc(limit-used, check)
			return
		}
		stop(fmt.Errorf("the agent ran past %s on one task", limit))
	}
	mu.Lock()
	timer = time.AfterFunc(limit, check)
	mu.Unlock()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		ended = true
		timer.Stop()
	}
}

// inWords is a wait as a person says it: whole minutes, such as "30
// minutes", or else as Go writes it, such as "200ms" in a test.
func inWords(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}

// toolAnswer is a tool call's answer as an agent reads it: the driver's
// words as the guard lets them leave, whether the call failed, and its
// pictures.
type toolAnswer struct {
	text     string
	failed   bool
	pictures []picture
	// structured is the driver's answer for a program to read, as a
	// read's elements.
	structured json.RawMessage
}

// picture is a picture a tool gave: its media type and its bytes in base64.
type picture struct{ mediaType, data string }

// onScreen marks a call's arguments for the driver to read x and y as a
// point on the screen: an agent that watches is shown the whole screen,
// and reads its points off that, even when it names the window they are
// in. Arguments that are no JSON object are left for the guard to refuse.
func onScreen(input json.RawMessage) json.RawMessage {
	var args map[string]json.RawMessage
	if json.Unmarshal(input, &args) != nil || args == nil {
		return input
	}
	args["_points"] = json.RawMessage(`"screen"`)
	marked, err := json.Marshal(args)
	if err != nil {
		return input
	}
	return marked
}

// answerTool makes one tool call an agent asked for through guard g and
// gives its answer: the driver's words, hidden by hide, its pictures (the
// guard lets one leave only while the computer's screenshots are on), and
// whether the call failed; with what a person told the agent since its
// last call, hidden as the rest is, when told is not nil.
func answerTool(ctx context.Context, g *guard.Guard, hide func(string) string, told func() []string, tool string, input json.RawMessage) toolAnswer {
	ans := guardedCall(ctx, g, hide, tool, input)
	if told != nil {
		if t := told(); len(t) > 0 {
			ans.text += "\n\nA person watching this run says: " + hide(strings.Join(t, "\n"))
		}
	}
	return ans
}

// guardedCall makes one tool call through guard g: its arguments must be
// a JSON object, and an answer not in the driver's usual shape is given
// as it came, as the guard let it leave.
func guardedCall(ctx context.Context, g *guard.Guard, hide func(string) string, tool string, input json.RawMessage) toolAnswer {
	var args map[string]any
	if err := json.Unmarshal(input, &args); err != nil {
		return toolAnswer{text: "the arguments are not a JSON object: " + err.Error(), failed: true}
	}
	res, err := g.Call(ctx, tool, args)
	if err != nil {
		return toolAnswer{text: hide(err.Error()), failed: true}
	}
	r, err := readResult(res)
	if err != nil {
		return toolAnswer{text: hide(string(res))}
	}
	var pictures []picture
	for _, c := range r.Content {
		if c.Type == "image" {
			pictures = append(pictures, picture{mediaType: c.MimeType, data: c.Data})
		}
	}
	return toolAnswer{text: hide(r.text("\n")), failed: r.IsError, pictures: pictures, structured: r.Structured}
}

// result reads the agent's answer from its last words: the last line that
// starts "RESULT ", a JSON object whose status is "done" or "needs_person".
// Words with no such line, or one that cannot be read, are not a step done;
// the reason then quotes their first line, which is where an agent says
// what went wrong ("I couldn't pick the country: …").
func result(said string) runner.Taken {
	lines := strings.Split(strings.TrimSpace(said), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		rest, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "RESULT ")
		if !ok {
			continue
		}
		var r struct {
			Status string `json:"status"`
			Why    string `json:"why"`
		}
		if json.Unmarshal([]byte(rest), &r) != nil {
			break
		}
		switch r.Status {
		case "done":
			return runner.Taken{Done: true}
		case "needs_person":
			return runner.Taken{Person: true, Why: r.Why}
		}
		break
	}
	why := "the agent did not say whether it did the step"
	if first, _, _ := strings.Cut(strings.TrimSpace(said), "\n"); first != "" {
		why += fmt.Sprintf("; it said %q", clipWords(first, 200))
	}
	return runner.Taken{Why: why}
}

// clipWords cuts s to at most n characters, ending it with "…" when cut.
func clipWords(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
