// The check before an action that may send or submit: which actions those
// are, and the fields an action expects, read again just before it goes.

package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// The modes of the check, set by DRIVER_VERIFY.
const (
	// VerifyWarn lets an action that may submit go without expect, with a
	// note asking for it. It is the default.
	VerifyWarn = "warn"
	// VerifyRequired refuses an action that may submit without expect.
	VerifyRequired = "required"
	// VerifyOff judges nothing, and marks such an action unjudged.
	VerifyOff = "off"
)

// maxExpect is the most fields one action may expect.
const maxExpect = 50

var (
	// submitWords name a control that sends or submits.
	submitWords = []string{"submit", "send", "post", "publish", "save", "apply", "approve", "confirm", "pay",
		"transfer", "sign", "authorize", "place order", "delete", "remove", "print", "upload"}
	// answerWords name a button that says yes to a dialog's question. In a
	// dialog that asks to delete, pay or send, the Yes is what does it.
	answerWords = []string{"yes", "ok"}
	// messageWords name a box whose Enter sends what it holds.
	messageWords = []string{"message", "reply", "comment", "chat", "post", "compose"}
	// searchWords name a box whose Enter looks something up, as a search
	// box or a browser's "Address and search bar".
	searchWords = []string{"search", "find"}
	// clickRoles are the controls a click acts on as a press.
	clickRoles = map[string]bool{"button": true, "link": true, "menuitem": true, "menuitemcheckbox": true, "menuitemradio": true}
)

// expectation is one field as an action expects it: an element, by its
// token or by its name and role, and its value, its checked state, or,
// with neither, that it is there.
type expectation struct {
	Token   string  `json:"element_token"`
	Name    string  `json:"name"`
	Role    string  `json:"role"`
	Value   *string `json:"value"`
	Checked *bool   `json:"checked"`
}

// checkArgs are the check's arguments, which every acting tool takes.
// _verify and _outward are Comm Head's own: each can only make one call
// stricter. _outward "refuse" refuses an action that may send or submit
// outright, expect or not: Comm Head sets it on an agent's action that is
// not on the element of the step the agent was handed. _outward "hold"
// checks such an action as any other, then holds it with nothing done:
// Comm Head sets it on a chat's agent's action, asks a person about the
// action held, and sends it again without _outward once they approve.
type checkArgs struct {
	Expect  []expectation `json:"expect"`
	Verify  string        `json:"_verify"`
	Outward string        `json:"_outward"`
}

// The values of _outward: refuse an action that may send or submit, or
// hold it for a person's approval.
const (
	outwardRefused = "refuse"
	outwardHeld    = "hold"
)

// heldError is the error of an action that may send or submit, held by
// _outward "hold" once it passed the check: what names the action, as
// "clicking button \"Send\"". The driver's answer gives it as "held", for
// Comm Head to ask a person about.
type heldError struct{ what string }

// Error says the action was held, and how a person comes to approve it.
func (e *heldError) Error() string {
	return fmt.Sprintf("held, nothing done: %s may send or submit, and a person approves that first in this chat. "+
		"Call it alone, not in a batch, and the computer asks them", e.what)
}

// checked is what the check found, for the action's answer and its marks.
type checked struct {
	fields    int    // expect's fields, all as expected
	note      string // the note on an action that may submit, sent without expect
	outward   bool   // judged to be an action that may submit
	unchecked bool   // outward, and sent without expect
	unjudged  bool   // the check is off, on an action it would have judged outward
}

// check runs just before an action, before anything is touched. what names
// an action that may send or submit, and is "" for any other; w is the
// window acted in, when known, where expect's fields named by name are.
// Fields in expect are always checked, whatever the mode, since the agent
// asked for it. An action _outward holds is held only once it has passed
// all that, so a person is never asked about one the check would refuse.
//
// A browser's window behind another is brought to the front before its
// fields are read: a browser lets a page behind sleep, where a value set
// does not take and a read gives the value before. Other apps take actions
// behind, and stay where they are. An action the check refuses outright is
// refused first, so it moves no window.
func (d *Driver) check(ctx context.Context, c checkArgs, what string, w *Window) (checked, error) {
	mode, err := d.mode(c)
	if err != nil {
		return checked{}, err
	}
	if what != "" && c.Outward == outwardRefused {
		return checked{outward: true}, fmt.Errorf("refused, nothing done: %s may send or submit, and an agent does that only on the element of its own step. "+
			"Leave it to the workflow, or end your turn saying a person must do it", what)
	}
	k := checked{outward: what != "" && mode != VerifyOff, unjudged: what != "" && mode == VerifyOff}
	// A held action goes to a person, who sees the screen, so it needs no
	// expect: an agent reading a picture cannot always name the fields.
	if k.outward && len(c.Expect) == 0 && mode == VerifyRequired && c.Outward != outwardHeld {
		return k, fmt.Errorf("refused, nothing done: %s may send or submit, and this computer checks such an action before it goes. "+
			"Read the window, then call again with expect, the fields as they must be when it goes, for example "+
			`"expect": [{"element_token": "s4:3", "value": "Ada Lovelace"}, {"name": "I agree", "role": "checkbox", "checked": true}]. `+
			"The driver reads them again just before acting, and refuses if any differs", what)
	}
	if w != nil && browsers[nameKey(w.App)] {
		if err := d.front(ctx, w); err != nil {
			return checked{}, err
		}
	}
	if len(c.Expect) > 0 {
		if k.fields, err = d.verifyFields(ctx, c.Expect, w); err != nil {
			return k, err
		}
	}
	switch {
	case what != "" && c.Outward == outwardHeld:
		return checked{outward: true}, &heldError{what: what}
	case len(c.Expect) > 0:
		return k, nil
	case k.outward:
		k.note = "(" + what + " may send or submit: give expect, the fields as they must be, and the driver checks them just before acting)"
		k.unchecked = true
	}
	return k, nil
}

// mode is the mode one call runs in: the driver's, unless Comm Head asks
// for required on this call. Nothing can ask for a looser one.
func (d *Driver) mode(c checkArgs) (string, error) {
	if len(c.Expect) > maxExpect {
		return "", fmt.Errorf("expect: at most %d fields", maxExpect)
	}
	for i, e := range c.Expect {
		if (e.Token == "") == (strings.TrimSpace(e.Name) == "") {
			return "", fmt.Errorf("expect %d: give element_token or name (with role when more than one element has it), not both", i+1)
		}
	}
	if c.Outward != "" && c.Outward != outwardRefused && c.Outward != outwardHeld {
		return "", fmt.Errorf("_outward is set by Comm Head, and only to %q or %q", outwardRefused, outwardHeld)
	}
	switch c.Verify {
	case "":
		return d.opts.Verify, nil
	case VerifyRequired:
		return VerifyRequired, nil
	}
	return "", fmt.Errorf("_verify is set by Comm Head, and only to %q", VerifyRequired)
}

// wrap puts what the check found into an action's answer, and its marks
// into the answer's structured part: outward, checked (how many fields), unchecked
// (an outward action sent without expect) and unjudged, each left out when
// false or 0.
func (k checked) wrap(r *result) *result {
	if k.fields > 0 {
		r.text = "checked " + count(k.fields, "field") + ", then " + r.text
		r.structured["checked"] = k.fields
	}
	if k.note != "" {
		r.text += "\n" + k.note
	}
	if k.outward {
		r.structured["outward"] = true
	}
	if k.unchecked {
		r.structured["unchecked"] = 1
	}
	if k.unjudged {
		r.structured["unjudged"] = true
	}
	return r
}

// verifyFields reads again each window that expect's fields are in and
// compares every field. It returns how many it checked, or an error naming
// each difference.
func (d *Driver) verifyFields(ctx context.Context, exp []expectation, w *Window) (int, error) {
	trees := map[int64]*Element{}
	defer func() {
		for _, t := range trees {
			d.release(t, nil, nil)
		}
	}()
	tree := func(id int64) (*Element, error) {
		if t, ok := trees[id]; ok {
			return t, nil
		}
		cur, err := d.window(ctx, id, 0)
		if err != nil {
			return nil, err
		}
		t, err := d.tree(ctx, cur)
		if err != nil {
			return nil, fmt.Errorf("read window %d to check expect: %w", id, err)
		}
		trees[id] = t
		return t, nil
	}
	var diffs []string
	for _, e := range exp {
		var got *Element
		miss := ""
		if e.Token != "" {
			sn, n, err := d.snaps.find(e.Token)
			if err != nil {
				return 0, fmt.Errorf("expect: %w", err)
			}
			t, err := tree(sn.window.ID)
			if err != nil {
				return 0, err
			}
			if got = at(t, sn.pathOf(n), n.Role); got == nil {
				miss = describe(e.Token, n) + " is no longer in the window: read it again"
			}
		} else {
			if w == nil {
				return 0, fmt.Errorf("expect %s: a field named by name needs the action's window; give its element_token", clip(e.Name, 60))
			}
			t, err := tree(w.ID)
			if err != nil {
				return 0, err
			}
			got, miss = named(t, e.Name, e.Role)
		}
		if miss == "" {
			miss = differs(got, e)
		}
		if miss != "" {
			diffs = append(diffs, miss)
		}
	}
	if len(diffs) > 0 {
		return 0, fmt.Errorf("refused, nothing done: %d of %s in expect differ from the window now:\n%s\nSet them right, or correct expect, then try again",
			len(diffs), count(len(exp), "field"), strings.Join(diffs, "\n"))
	}
	return len(exp), nil
}

// named finds the one element with a name, and a role when given, whatever
// their case. Of several, the ones a person can act on win. It says why
// when there is no one element.
//
// The role only picks one of several with the name. An agent reading a
// picture of the screen may give another word for it, as "text field" for
// a textbox, so where no element has that role, the one element with the
// name is taken.
func named(root *Element, name, role string) (*Element, string) {
	name, role = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(role))
	var found, anyRole []*Element
	var visit func(n *Element)
	visit = func(n *Element) {
		for _, c := range n.Children {
			if strings.EqualFold(strings.TrimSpace(c.Name), name) {
				anyRole = append(anyRole, c)
				if role == "" || c.Role == role {
					found = append(found, c)
				}
			}
			visit(c)
		}
	}
	visit(root)
	if len(found) == 0 && len(anyRole) == 1 {
		found = anyRole
	}
	if len(found) > 1 {
		if numbered := slices.DeleteFunc(slices.Clone(found), func(c *Element) bool { return !isNumbered(c, strings.TrimSpace(c.Name)) }); len(numbered) > 0 {
			found = numbered
		}
	}
	what := clip(name, 60)
	if role != "" {
		what = role + " " + what
	}
	switch len(found) {
	case 0:
		return nil, "no element " + what + " in the window"
	case 1:
		return found[0], ""
	}
	return nil, fmt.Sprintf("%d elements %s in the window: give the one meant by its element_token", len(found), what)
}

// differs says how an element differs from what is expected of it, or "".
func differs(n *Element, e expectation) string {
	switch {
	case e.Value != nil && !protocol.SameValue(n.Value, *e.Value):
		return fmt.Sprintf("%s holds %s, not %s", elementText(n), clip(n.Value, 60), clip(*e.Value, 60))
	case e.Checked != nil && slices.Contains(n.States, "checked") != *e.Checked:
		if *e.Checked {
			return elementText(n) + " is not checked"
		}
		return elementText(n) + " is checked"
	}
	return ""
}

// hasWord reports whether s holds one of the words, or phrases, whole,
// whatever its case: "Save draft" holds "save", "Unsaved" does not.
func hasWord(s string, words []string) bool {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	text := " " + strings.Join(f, " ") + " "
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, " "+w+" ") })
}

// submits reports whether clicking an element may send or submit: a
// button, link or menu item named with a submit word, or a Yes or OK. A
// Yes or OK counts whatever its dialog asks, since a judgment the driver
// cannot make is never taken as safe.
func submits(n *Element) bool {
	if n == nil || !clickRoles[n.Role] {
		return false
	}
	return hasWord(n.Name, submitWords) || slices.Contains(answerWords, strings.ToLower(strings.TrimSpace(n.Name)))
}

// keySubmits reports whether a key may send or submit where it goes; el is
// the element that gets it, or nil when only its window is known, and
// typing says a plain Enter there is typing (enterTypes), as in a
// spreadsheet's cell or Notepad's text (Ctrl or another key held with it
// may still send). A plain Enter in a search box is no submit either: it
// looks something up. Ctrl+J and Ctrl+M are a line feed and a carriage
// return, which a terminal and many fields take as an Enter, so they are
// judged as one.
func keySubmits(key string, mods []string, el *Element, typing bool) bool {
	if (key == "j" || key == "m") && slices.Equal(mods, []string{"ctrl"}) {
		key, mods = "enter", nil
	}
	plain := len(mods) == 0
	cmd := slices.Equal(mods, []string{"ctrl"}) || slices.Equal(mods, []string{"super"})
	switch {
	case key == "s" && cmd, key == "f10" && plain: // save or commit, wherever it goes
		return true
	case closesWindow(key, mods):
		return true
	case key == "enter" && typing && len(mods) == 0:
		return false
	case key == "enter" && plain && el != nil && (el.Role == "searchbox" || hasWord(el.Name, searchWords)):
		// A search sends nothing to anyone.
		return false
	case key == "enter":
		// In a field, an Enter may submit its form whatever is held with it
		// (Shift+Enter submits a web form too); where the element is not
		// known, it may be anything.
		return el == nil || submits(el) || fieldRoles[el.Role] || el.Settable ||
			((el.Role == "textbox" || el.Role == "document") && hasWord(el.Name, messageWords))
	case key == "space" && plain:
		return el == nil || submits(el)
	}
	return false
}

// enterTypes reports whether a plain Enter on el, in window w, is typing
// rather than a submit: it moves to the next cell of a grid (inGrid), and
// starts a new line in a multi-line editor (multiLine).
func (d *Driver) enterTypes(ctx context.Context, el *Element, w *Window) bool {
	return multiLine(el, w) || d.inGrid(ctx, el)
}

// multiLine reports whether el, in window w, is an app's multi-line editor,
// where Enter starts a new line: an editable document, as Notepad's "Text
// editor", or a text box the system marks multiline. None in a browser's
// window counts, as a page's form may send on any Enter, nor a box named
// for a message, as a chat's, whose Enter sends.
func multiLine(el *Element, w *Window) bool {
	if el == nil || w == nil || browsers[nameKey(w.App)] || hasWord(el.Name, messageWords) || !slices.Contains(el.States, "editable") {
		return false
	}
	return el.Role == "document" || el.Role == "textbox" && slices.Contains(el.States, "multiline")
}

// inGrid reports whether el is a grid's cell, as a spreadsheet's, where
// Enter moves to the next cell rather than submitting: a grid cell itself,
// or an element whose ancestors, read at its middle, hold a grid. A table
// is none, as pages lay forms out in tables. The element read at its
// middle must be el, by its role and name: a window over it would answer
// with its own. An element the backend cannot place, or a backend that
// cannot read ancestors, is in no grid.
func (d *Driver) inGrid(ctx context.Context, el *Element) bool {
	if el == nil {
		return false
	}
	if el.Role == "gridcell" {
		return true
	}
	c, ok := d.backend.(Capturer)
	if !ok {
		return false
	}
	r, err := d.bounds(ctx, el.Ref)
	if err != nil || r.W <= 0 || r.H <= 0 {
		return false
	}
	_, chain, err := c.ElementAt(ctx, r.X+r.W/2, r.Y+r.H/2)
	if err != nil || len(chain) == 0 || chain[len(chain)-1].Role != el.Role || chain[len(chain)-1].Name != el.Name {
		return false
	}
	return slices.ContainsFunc(chain, func(e *Element) bool { return e.Role == "grid" || e.Role == "treegrid" })
}

// closesWindow reports a key that closes a window or quits an app, which
// may save or discard what it holds: Alt+F4 or Ctrl+F4, Ctrl+W (with Shift,
// a browser's whole window), Cmd+W and Cmd+Q.
func closesWindow(key string, mods []string) bool {
	held := strings.Join(mods, "+")
	switch key {
	case "f4":
		return held == "alt" || held == "ctrl"
	case "w":
		return held == "ctrl" || held == "ctrl+shift" || held == "super"
	case "q":
		return held == "super"
	}
	return false
}

// intoSubmit names keys, typing or a paste aimed at a control that may
// submit, or "" for any other target. Such a control may not take the focus
// through accessibility, and then the driver clicks it to give it the focus,
// and that click could send.
func intoSubmit(verb, where string, el *Element) string {
	if el != nil && submits(el) {
		return verb + " " + where + ", a control the driver may click to give it the focus,"
	}
	return ""
}

// failed is an action's error once the check has passed and the app may
// have been touched: it still carries the check's marks and the route, so
// Comm Head learns what happened even when the call ends in an error.
func (k checked) failed(route string, err error) (*result, error) {
	return k.wrap(acted("", route)), err
}

// notHeld is failed for an action that was sent but did not take: the
// element does not hold what it was given. Its answer says so ("held":
// false), so a runner can hand the step to the agent, which may get the
// value in by another way.
func (k checked) notHeld(route string, err error) (*result, error) {
	r := acted("", route)
	r.structured["held"] = false
	return k.wrap(r), err
}
