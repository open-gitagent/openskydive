// The tools that use the keyboard: typing text, one key, and a shortcut.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// keyTarget names where keys go: an element by its token, or an app's window
// by its pid or window_id.
type keyTarget struct {
	Token    string `json:"element_token"`
	PID      int    `json:"pid"`
	WindowID int64  `json:"window_id"`
}

// target finds where keys go without touching anything, so the check can
// judge them first: the element when a token names one (nil when only its
// window is known), its window, and how answers name the place.
func (d *Driver) target(ctx context.Context, t keyTarget) (*Element, *Window, string, error) {
	if t.Token == "" && t.PID == 0 && t.WindowID == 0 {
		return nil, nil, "", errors.New("give element_token, pid or window_id: where the keys go")
	}
	if t.Token != "" {
		sn, n, err := d.snaps.find(t.Token)
		if err != nil {
			return nil, nil, "", err
		}
		return n, &sn.window, describe(t.Token, n), nil
	}
	w, err := d.window(ctx, t.WindowID, t.PID)
	if err != nil {
		return nil, nil, "", err
	}
	return nil, &w, fmt.Sprintf("window %d %s", w.ID, clip(w.Title, 60)), nil
}

// aim gets keys ready to go where t says. Its window comes to the front. An
// element is given the focus through accessibility, or, when it cannot
// take it that way, by a click on its middle.
func (d *Driver) aim(ctx context.Context, t keyTarget) error {
	el, w, _, err := d.target(ctx, t)
	if err != nil {
		return err
	}
	if err := d.front(ctx, w); err != nil {
		return err
	}
	if el == nil {
		return nil
	}
	err = d.focus(ctx, el.Ref)
	if errors.Is(err, ErrNoAction) {
		sn, _, ferr := d.snaps.find(t.Token)
		if ferr != nil {
			return ferr
		}
		s, serr := d.elementSpot(ctx, t.Token, sn, el)
		if serr != nil {
			return serr
		}
		if serr := d.coveredAt(ctx, s); serr != nil {
			return serr
		}
		err = d.backend.Click(ctx, s.x, s.y, "left", 1, nil)
	}
	return goneOr(t.Token, err)
}

// typeKeys types text as keystrokes where it is aimed. Each line break is
// an Enter. Typed into a field, the text is read back: a field that held
// nothing and lost keys is typed over again a key at a time, once, and a
// field that still does not hold the text fails the call, saying what it
// holds.
func (d *Driver) typeKeys(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		keyTarget
		checkArgs
		Text string `json:"text"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Text == "" {
		return nil, errors.New("text required")
	}
	if n := utf8.RuneCountInString(a.Text); n > MaxTextRunes {
		return nil, fmt.Errorf("text is %d characters; at most %d in one call", n, MaxTextRunes)
	}
	el, w, where, err := d.target(ctx, a.keyTarget)
	if err != nil {
		return nil, err
	}
	what := intoSubmit("typing into", where, el)
	if el == nil && strings.ContainsAny(a.Text, "\r\n") {
		el = d.inFocus(ctx, w)
	}
	if strings.ContainsAny(a.Text, "\r\n") && keySubmits("enter", nil, el, d.enterTypes(ctx, el, w)) {
		what = "typing a line break, which is an Enter, into " + where
	}
	k, err := d.check(ctx, a.checkArgs, what, w)
	if err != nil {
		return nil, err
	}
	// A field is read before, so what it held is known, and after, as an
	// app on a slow computer may lose keys typed fast. Text with a line
	// break is not: its Enter may send what the field holds.
	readBack := el != nil && (fieldRoles[el.Role] || el.Settable && !interactive[el.Role]) &&
		!slices.Contains(el.States, "protected") && !strings.ContainsAny(a.Text, "\r\n")
	var sn *snapshot
	before := ""
	if readBack {
		if sn, _, err = d.snaps.find(a.Token); err != nil {
			return nil, err
		}
		now, root, err := d.reread(ctx, a.Token, sn, el)
		if err != nil {
			return nil, err
		}
		before = now.Value
		d.release(root, nil, nil)
	}
	if err := d.aim(ctx, a.keyTarget); err != nil {
		return k.failed(routeKeyboard, err)
	}
	for i, part := range strings.Split(strings.ReplaceAll(a.Text, "\r\n", "\n"), "\n") {
		if i > 0 {
			if err := d.backend.Key(ctx, "enter", nil); err != nil {
				return k.failed(routeKeyboard, fmt.Errorf("press enter: %w", err))
			}
		}
		if part == "" {
			continue
		}
		if err := d.backend.Type(ctx, part); err != nil {
			return k.failed(routeKeyboard, fmt.Errorf("type into %s: %w", where, err))
		}
	}
	did := fmt.Sprintf("typed %s into %s", count(utf8.RuneCountInString(a.Text), "character"), where)
	if !readBack {
		return k.wrap(acted(did, routeKeyboard)), nil
	}
	holds := func(el *Element) bool { return strings.Contains(lettersOf(el.Value), lettersOf(a.Text)) }
	held, value, err := d.readUntil(ctx, a.Token, sn, el, holds)
	switch {
	case err != nil:
		return k.failed(routeKeyboard, err)
	case !held && value == "":
		return k.wrap(acted(did+" (it gives no value to read back, so the typing is not checked)", routeKeyboard)), nil
	case !held && squeeze(before) == "":
		// It held nothing: what it holds now is all typed here, and is
		// typed over again, a key at a time.
		if err := d.typeSlowly(ctx, a.Text); err != nil {
			return k.failed(routeKeyboard, fmt.Errorf("type into %s again: %w", where, err))
		}
		if held, value, err = d.readUntil(ctx, a.Token, sn, el, holds); err != nil {
			return k.failed(routeKeyboard, err)
		}
		did += ", then again a key at a time, as it lost keys typed fast"
	}
	if !held {
		return k.notHeld(routeKeyboard, fmt.Errorf("%s, but it holds %s: keys were lost, or it changes what is typed; fill_field sets a value without typing", did, clipExact(value, 60)))
	}
	return k.wrap(acted(did, routeKeyboard)), nil
}

// slowKeys is the pause between keys typed again a key at a time, once
// keys typed fast were lost.
const slowKeys = 50 * time.Millisecond

// typeSlowly selects what the field with the focus holds, then types text
// over it a key at a time, slowKeys apart.
func (d *Driver) typeSlowly(ctx context.Context, text string) error {
	if err := d.backend.Key(ctx, "a", commandMods()); err != nil {
		return err
	}
	for _, r := range text {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(slowKeys):
		}
		if err := d.backend.Type(ctx, string(r)); err != nil {
			return err
		}
	}
	return nil
}

// lettersOf is s's letters and digits alone, in lower case: what a field
// keeps of what is typed into it, though it may lay it out its own way,
// as "(555) 010-2030" for "5550102030", or "12/15/2026" for "12152026".
func lettersOf(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// sendKey presses one key, with modifiers held, where it is aimed.
func (d *Driver) sendKey(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		keyTarget
		checkArgs
		Key       string   `json:"key"`
		Modifiers []string `json:"modifiers"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	key, err := normKey(a.Key)
	if err != nil {
		return nil, err
	}
	mods, err := normMods(a.Modifiers)
	if err != nil {
		return nil, err
	}
	return d.press(ctx, a.keyTarget, a.checkArgs, key, mods)
}

// sendShortcut presses a shortcut such as ["ctrl", "l"]: the last key with
// the others held.
func (d *Driver) sendShortcut(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		keyTarget
		checkArgs
		Keys []string `json:"keys"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	key, mods, err := shortcutParts(a.Keys)
	if err != nil {
		return nil, err
	}
	return d.press(ctx, a.keyTarget, a.checkArgs, key, mods)
}

// inFocus is the element with the keyboard focus in window w, by which a
// key aimed at the window alone is judged, as an agent that works from a
// picture of the screen names no element; nil when the system does not
// say.
//
// The focus is read at its place on the screen first. Where another window
// lies over that place, as OpenSkydive's own island over a browser's
// address bar, that read finds the other window, so w's own read is asked
// for the element it marks focused.
func (d *Driver) inFocus(ctx context.Context, w *Window) *Element {
	c, ok := d.backend.(Capturer)
	if !ok || w == nil {
		return nil
	}
	if _, _, in, chain, err := d.focusedAt(ctx, c); err == nil && len(chain) > 0 && in.ID == w.ID {
		return chain[len(chain)-1]
	}
	root, err := d.backend.Tree(ctx, *w)
	if err != nil {
		return nil
	}
	defer d.release(root, nil, nil)
	path := d.deepest(root, func(n *Element) (take, inside bool) { return slices.Contains(n.States, "focused"), true })
	if len(path) < 2 {
		return nil
	}
	return bare(path)[len(path)-1]
}

// press judges a key where it goes, then aims it and presses it.
func (d *Driver) press(ctx context.Context, t keyTarget, c checkArgs, key string, mods []string) (*result, error) {
	el, w, where, err := d.target(ctx, t)
	if err != nil {
		return nil, err
	}
	what := intoSubmit(fmt.Sprintf("pressing %s%s in", key, held(mods)), where, el)
	if el == nil {
		el = d.inFocus(ctx, w)
	}
	if keySubmits(key, mods, el, key == "enter" && d.enterTypes(ctx, el, w)) {
		what = fmt.Sprintf("pressing %s%s in %s", key, held(mods), where)
	}
	k, err := d.check(ctx, c, what, w)
	if err != nil {
		return nil, err
	}
	if err := d.aim(ctx, t); err != nil {
		return k.failed(routeKeyboard, err)
	}
	if err := d.backend.Key(ctx, key, mods); err != nil {
		return k.failed(routeKeyboard, fmt.Errorf("press %s: %w", key, err))
	}
	return k.wrap(acted(fmt.Sprintf("pressed %s%s in %s", key, held(mods), where), routeKeyboard)), nil
}
