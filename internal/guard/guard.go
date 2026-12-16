// The guard: what every call to the driver passes through on its way out,
// and what its result passes through on the way back.

// Package guard stands between the driver and whoever calls it, the
// workflow runner or the agent. On each call it applies the session's
// permissions, asks a person first where they say so, records the call,
// puts each sealed value in place of its reference, and has the driver
// check an action that may submit. On the way back it takes every value out
// of the result, and pictures too unless the session allows them.
package guard

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// ErrRefused is the error of a call the guard did not let go: a permission
// is missing, a person refused it, or it names a value the session does not
// hold.
var ErrRefused = errors.New("refused by the guard")

// Driver is what the guard sends a call to: Comm Head's driver, or a fake
// in tests.
type Driver interface {
	Call(ctx context.Context, tool string, args any) (json.RawMessage, error)
}

// Rules are what a session lets through the guard.
type Rules struct {
	// Permissions are the session's permission words: tool names, the
	// groups read and act, screenshots, and approve: before a tool or a
	// group. An empty list allows every reading and acting tool and
	// pictures, and asks for no approval; an agent's call keeps to the
	// agent's own rules whatever the list says (Agent).
	Permissions []string
	// Sealed are the values the model never sees, by name: the workflow's
	// sealed inputs and columns, and the vault's secrets.
	Sealed map[string]string
	// Pictures says whether the computer's screenshots setting lets a
	// picture of its screen be taken, asked on each call; nil for always.
	Pictures func() bool
	// Hidden are values the guard scrubs from all it gives back and
	// emits, by name, as it does a sealed value, but never swaps in: the
	// key of the agent's model, which no call may type.
	Hidden map[string]string
	// Handed gives the step handed to the agent now: its target, where an
	// action of the agent's that may send or submit goes only (Agent), and
	// its own value as the guard scrubs it, "" for a step with none: the
	// sealed values its references name are the only ones the agent may
	// type, and only into that target. It reports false in a chat, or
	// while no step is handed; nil for never.
	Handed func() (target protocol.Target, value string, ok bool)
	// PermissionMode is a chat's, "" outside one: how the agent's actions
	// that may send, submit, save or close go, as no step is handed in a
	// chat. protocol.PermissionAsk has the driver hold each for a person's
	// approval; protocol.PermissionAuto lets each go as an action on the
	// agent's own step would (Agent).
	PermissionMode string
}

// Guard guards one session's calls to the driver. It is safe for use by
// more than one goroutine.
type Guard struct {
	driver   Driver
	perms    permissions
	pictures func() bool // the computer's screenshots setting, nil for always
	ask      func(ctx context.Context, id, question string) (protocol.Approval, error)
	emit     func(protocol.Event) (protocol.Event, error)
	handed   func() (protocol.Target, string, bool) // the agent's step's target and value; nil for never
	chat     string                                 // a chat's permission mode, "" outside one
	// agent says the calls come from the session's agent, whose own rules
	// apply to each (Agent).
	agent bool
	*held
}

// held is what a session's guard keeps as the session goes, shared by the
// workflow's calls and the agent's.
type held struct {
	mu     sync.Mutex
	values map[string]string // the sealed and hidden values by name, and those found since
	hidden map[string]bool   // the names of the values never swapped in
	found  int               // the number in the last found value's name
	finder *finder           // finds values in a text
	screen screen            // what the reads showed of the windows
}

// New returns a guard that sends calls to d as r allows. ask asks a person
// to approve a call and waits for the answer; emit records an event of the
// session. New refuses a permission word it does not know, a sealed or
// hidden value's name that cannot be a reference or is given twice, and a
// value too short to tell from ordinary text, and a permission mode it
// does not know.
func New(d Driver, r Rules, ask func(ctx context.Context, id, question string) (protocol.Approval, error), emit func(protocol.Event) (protocol.Event, error)) (*Guard, error) {
	perms, err := readPermissions(r.Permissions)
	if err != nil {
		return nil, err
	}
	switch r.PermissionMode {
	case "", protocol.PermissionAsk, protocol.PermissionAuto:
	default:
		return nil, fmt.Errorf("permission mode %q: ask or auto", r.PermissionMode)
	}
	values := make(map[string]string, len(r.Sealed)+len(r.Hidden))
	hidden := make(map[string]bool, len(r.Hidden))
	for _, name := range slices.Sorted(maps.Keys(r.Sealed)) {
		if err := checkSealed(name, r.Sealed[name]); err != nil {
			return nil, err
		}
		values[name] = r.Sealed[name]
	}
	for _, name := range slices.Sorted(maps.Keys(r.Hidden)) {
		if _, ok := values[name]; ok {
			return nil, fmt.Errorf("%s is both a sealed value and a hidden one", ref(name))
		}
		if err := checkSealed(name, r.Hidden[name]); err != nil {
			return nil, err
		}
		values[name], hidden[name] = r.Hidden[name], true
	}
	h := &held{values: values, hidden: hidden, finder: newFinder(values), screen: newScreen()}
	return &Guard{driver: d, perms: perms, pictures: r.Pictures, ask: ask, emit: emit, handed: r.Handed, chat: r.PermissionMode, held: h}, nil
}

// Call sends the driver a call of tool with args, if the session allows it,
// and returns the driver's result with every value scrubbed out.
//
// The arguments name a sealed value only by its reference, ⟪name⟫: the
// driver is sent the value, where the call types it into an element or
// expects a field to hold it, while the events and the result only ever
// hold the reference. Every action goes with _verify "required", so the
// driver refuses one that may submit unless the call says what the fields
// must show; an agent's action that is not on its own step goes with
// _outward "refuse" too, so the driver refuses it outright if it may
// submit (Agent). In a chat that asks first, an agent's action goes with
// _outward "hold": one the driver holds as one that may send or submit is
// asked about, and goes again without _outward once a person approves it.
//
// The call is recorded as a tool_call event before it goes, with its
// arguments as given and the guard's allow or refuse, so a refused call is
// recorded too; then as a tool_result event with the result, or the
// driver's error. A refused call's error wraps ErrRefused. The driver's
// error comes back with its text scrubbed, and errors.Is still finds what
// it wraps.
func (g *Guard) Call(ctx context.Context, tool string, args any) (json.RawMessage, error) {
	given, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("encode the arguments of %s: %w", tool, err)
	}
	doc, err := decode(given)
	if err != nil {
		return nil, fmt.Errorf("read the arguments of %s: %w", tool, err)
	}
	input, err := g.scrubJSON(doc, given)
	if err != nil {
		return nil, fmt.Errorf("scrub the arguments of %s: %w", tool, err)
	}
	sent, why := g.judge(ctx, tool, doc, input)
	e := protocol.Event{Kind: protocol.KindToolCall, Tool: tool, Input: input, Decision: protocol.DecisionAllow}
	if why != "" {
		why = g.scrub(why)
		e.Decision, e.Text = protocol.DecisionRefuse, why
	}
	if _, err := g.emit(e); err != nil {
		return nil, fmt.Errorf("record the call of %s: %w", tool, err)
	}
	if why != "" {
		return nil, fmt.Errorf("%w: %s", ErrRefused, why)
	}

	res, err := g.driver.Call(ctx, tool, sent)
	if what := heldAs(res); err == nil && what != "" && tool != "run_batch" {
		res, err = g.approveHeld(ctx, tool, input, sent, what)
	}
	if err == nil {
		g.saw(tool, res)
		res, err = g.scrubResult(res)
	}
	if err != nil {
		err = &scrubbedError{text: g.scrub(err.Error()), err: err}
		if rerr := g.record(tool, "failed: "+err.Error()); rerr != nil {
			return nil, errors.Join(err, rerr)
		}
		return nil, err
	}
	if err := g.record(tool, cut(withoutPictures(res))); err != nil {
		return nil, err
	}
	return res, nil
}

// withoutPictures is a result as its event records it: each picture's data
// replaced by a note of its size, as a picture is the caller's to see, not
// a record's to keep. A result that is not the driver's usual answer is
// recorded as it is.
func withoutPictures(res json.RawMessage) string {
	var r map[string]any
	if json.Unmarshal(res, &r) != nil {
		return string(res)
	}
	content, _ := r["content"].([]any)
	found := false
	for i, c := range content {
		part, _ := c.(map[string]any)
		if part["type"] != "image" {
			continue
		}
		data, _ := part["data"].(string)
		content[i] = map[string]any{"type": "text", "text": fmt.Sprintf("(a picture of the screen, %d bytes, not kept)", len(data))}
		found = true
	}
	if !found {
		return string(res)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return string(res)
	}
	return string(b)
}

// Emit writes an event of the session through the emit New was given, with
// its text scrubbed as Scrub scrubs it, and returns the event as written.
// It is for the events the guard does not write itself, such as the
// runner's step_failed and row_done, whose text may quote what a step typed
// or what a screen showed.
func (g *Guard) Emit(e protocol.Event) (protocol.Event, error) {
	e.Text = g.Scrub(e.Text)
	if len(e.Did) > 0 {
		// What the agent did holds the values it typed and the names it
		// read: a value the guard holds shows only as its reference.
		did := make([]protocol.Captured, len(e.Did))
		for i, c := range e.Did {
			c.Value = g.Scrub(c.Value)
			c.Target.Window, c.Target.Name = g.Scrub(c.Target.Window), g.Scrub(c.Target.Name)
			did[i] = c
		}
		e.Did = did
	}
	return g.emit(e)
}

// judge decides whether a call of tool may go, and returns the arguments to
// send it with, or why it may not. doc is the arguments as given, decoded;
// input is them as the events show them, for a person asked to approve.
//
// A run_batch call is judged with each of its steps, as each step is a call
// of its own tool: otherwise a batch would get past a permission, or an
// approval, its steps need.
func (g *Guard) judge(ctx context.Context, tool string, doc any, input json.RawMessage) (json.RawMessage, string) {
	tools := []string{tool}
	if tool == "run_batch" {
		for _, s := range batchSteps(doc) {
			tools = append(tools, s.tool)
		}
	}
	if g.pictures != nil && takesPicture(tool, doc) && !g.pictures() {
		return nil, "this computer's screenshots are off, so no picture of its screen is taken: read a window as text (read_window, without include_screenshot) or list the windows (find_windows)"
	}
	approve, note := false, ""
	for i, t := range tools {
		if why := g.perms.refusal(t); why != "" {
			if i > 0 {
				why = fmt.Sprintf("step %d: %s", i, why)
			}
			return nil, why
		}
		approve = approve || g.perms.approve[t] || g.agent && fileAction(t)
	}

	args, ok := doc.(map[string]any)
	switch {
	case doc == nil:
		args = map[string]any{}
	case !ok:
		return nil, "its arguments are not a JSON object"
	}
	if g.agent {
		if why := g.agentRefusal(tool, args); why != "" {
			return nil, why
		}
		dialog, inDialog := g.fileDialog(tool, args)
		if inDialog {
			approve, note = true, dialogNote(dialog)
		}
		approve = approve || g.chat == "" && g.asksFirst(tool, args)
	}
	swapped, err := g.swap(tool, args)
	if err != nil {
		return nil, err.Error()
	}
	// An action that may send needs expect, except in a chat whose person
	// chose that the agent goes on without asking: the agent, reading a
	// picture, cannot always name the fields, and would be stuck.
	if groupOf(tool) == permAct && g.chat != protocol.PermissionAuto {
		swapped["_verify"] = "required"
	}
	if g.agent {
		g.markOutward(tool, swapped)
	}
	if approve && swapped["_outward"] == "hold" {
		delete(swapped, "_outward") // the person is asked now, not again once it is held
	}
	sent, err := json.Marshal(swapped)
	if err != nil {
		return nil, fmt.Sprintf("encode its arguments: %v", err)
	}

	if approve {
		if why := g.approval(ctx, fmt.Sprintf("Allow %s with %s?%s", tool, cut(string(input)), note)); why != "" {
			return nil, why
		}
	}
	return sent, ""
}

// approval asks a person question and says why the call may not go, or
// "" once they approve it.
func (g *Guard) approval(ctx context.Context, question string) string {
	a, err := g.ask(ctx, rand.Text(), question)
	switch {
	case err != nil:
		return "no answer to the approval: " + err.Error()
	case a.Decision != protocol.DecisionApprove:
		if a.Text != "" {
			return "a person refused it: " + a.Text
		}
		return "a person refused it"
	}
	return ""
}

// heldAs is what the driver's result res says it held for a person's
// approval (_outward "hold"), as `clicking button "Send"`; "" for any other
// result. A batch's held step says so in its text alone, so the agent
// calls it again alone, to be asked about.
func heldAs(res json.RawMessage) string {
	var r struct {
		Structured struct {
			Held string `json:"held"`
		} `json:"structuredContent"`
	}
	if json.Unmarshal(res, &r) != nil {
		return ""
	}
	return r.Structured.Held
}

// approveHeld asks a person about a call of tool the driver held as what,
// its arguments input as the events show them, and once they approve it
// sends it again as sent, without _outward, so nothing is held: its expect
// read again if it gave one, and with none the approval is the check.
func (g *Guard) approveHeld(ctx context.Context, tool string, input, sent json.RawMessage, what string) (json.RawMessage, error) {
	question := fmt.Sprintf("Allow %s with %s? It means %s, which may send or submit.", tool, cut(string(input)), g.scrub(what))
	if why := g.approval(ctx, question); why != "" {
		return nil, fmt.Errorf("%w: %s", ErrRefused, why)
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(sent, &args); err != nil {
		return nil, fmt.Errorf("read the arguments of %s: %w", tool, err)
	}
	delete(args, "_outward")
	if _, given := args["expect"]; !given {
		// The person's approval is the check of an action with no fields
		// to read again, which the driver would otherwise ask for.
		delete(args, "_verify")
	}
	again, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("encode the arguments of %s: %w", tool, err)
	}
	return g.driver.Call(ctx, tool, json.RawMessage(again))
}

// record emits a tool_result event of tool saying text.
func (g *Guard) record(tool, text string) error {
	if _, err := g.emit(protocol.Event{Kind: protocol.KindToolResult, Tool: tool, Text: text}); err != nil {
		return fmt.Errorf("record the result of %s: %w", tool, err)
	}
	return nil
}

// scrubResult returns the driver's result as it may leave the computer:
// every value in it, sealed or found, as its reference, and its pictures
// left out unless the session allows screenshots and the computer's
// setting does, asked now. A picture passes whole or
// not at all: its data is not text a scrub can read, and the screen it
// shows may show a value, which is why it needs the permission. A result
// with nothing to change comes back exactly as the driver sent it.
//
// A reference the screen shows is written with other brackets first, so
// the only references in a result are the guard's own: a page that shows
// "⟪ebs-password⟫" comes back as "⟨ebs-password⟩", and a step that types
// what it read types that text, never the secret.
func (g *Guard) scrubResult(res json.RawMessage) (json.RawMessage, error) {
	doc, err := decode(res)
	if err != nil {
		return nil, fmt.Errorf("read the driver's result: %w", err)
	}
	pictures := takePictures(doc)
	doc, unbracketed := unbracket(doc)
	scrubbed, changed := g.scrubDoc(doc)
	changed = changed || unbracketed
	switch {
	case len(pictures) > 0 && !g.perms.screenshots:
		addContent(scrubbed, map[string]any{"type": "text", "text": "(pictures left out: this session does not allow screenshots)"})
	case len(pictures) > 0 && g.pictures != nil && !g.pictures():
		addContent(scrubbed, map[string]any{"type": "text", "text": "(pictures left out: this computer's screenshots are off)"})
	case !changed:
		return res, nil
	case len(pictures) > 0:
		addContent(scrubbed, pictures...)
	}
	return json.Marshal(scrubbed)
}

// takePictures takes the pictures out of an MCP result's content and
// returns them. The driver puts them after the content's text, so adding
// them back at the end keeps its order.
func takePictures(doc any) []any {
	r, _ := doc.(map[string]any)
	content, _ := r["content"].([]any)
	var text, pictures []any
	for _, c := range content {
		if item, _ := c.(map[string]any); item["type"] == "image" {
			pictures = append(pictures, c)
		} else {
			text = append(text, c)
		}
	}
	if len(pictures) > 0 {
		r["content"] = text
	}
	return pictures
}

// addContent adds items at the end of an MCP result's content.
func addContent(doc any, items ...any) {
	r := doc.(map[string]any)
	content, _ := r["content"].([]any)
	r["content"] = append(content, items...)
}

// maxText is the most bytes of a result's or arguments' text an event or a
// question carries. JSON may write one byte as six (`<` as <), so an
// eighth of protocol.MaxEvent stays under it, with room for the event's
// other fields.
const maxText = protocol.MaxEvent / 8

// cut returns text whole when it fits in maxText bytes; otherwise its
// start, cut where a character starts, saying how long it was.
func cut(text string) string {
	if len(text) <= maxText {
		return text
	}
	end := maxText
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return fmt.Sprintf("%s… (cut: %d bytes in all)", text[:end], len(text))
}

// scrubbedError is an error whose text was scrubbed of every value, so it
// can go into an event or a log; errors.Is and errors.As still reach the
// error under it.
type scrubbedError struct {
	text string
	err  error
}

// Error returns the scrubbed text.
func (e *scrubbedError) Error() string { return e.text }

// Unwrap returns the error that was scrubbed.
func (e *scrubbedError) Unwrap() error { return e.err }
