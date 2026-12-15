// The tools that work with an element's text: selecting part of it, and
// pasting text into it.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// readBackWait is how long a tool that puts text in a field waits for the
// field to show it: an app may show a value a moment after it takes it.
const readBackWait = 2 * time.Second

// commandMods are the modifiers a system's shortcuts hold, for pasting and
// selecting all: Command on a Mac, Ctrl elsewhere.
func commandMods() []string {
	if runtime.GOOS == "darwin" {
		return []string{"super"}
	}
	return []string{"ctrl"}
}

// highlightText selects part of an element's text, as dragging over it
// would: the occurrence-th place the text is found, or the characters from
// start to end. The span is found in the text as the app holds it at that
// moment, so a field that changed since the read is still selected right.
func (d *Driver) highlightText(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		Token      string `json:"element_token"`
		Text       string `json:"text"`
		Occurrence int    `json:"occurrence"`
		Start      *int   `json:"start"`
		End        *int   `json:"end"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	switch {
	case a.Token == "":
		return nil, errors.New("element_token required")
	case (a.Text == "") == (a.Start == nil || a.End == nil):
		return nil, errors.New("give text (and occurrence), or start and end")
	}
	if a.Occurrence == 0 {
		a.Occurrence = 1
	}
	sn, n, err := d.snaps.find(a.Token)
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", &sn.window)
	if err != nil {
		return nil, err
	}
	if err := d.front(ctx, &sn.window); err != nil {
		return k.failed(routeAccessibility, err)
	}
	var from, to int
	span := func(text string) (int, int, error) {
		var spanErr error
		from, to, spanErr = textSpan(text, a.Text, a.Occurrence, a.Start, a.End)
		return from, to, spanErr
	}
	if err := d.selectText(ctx, n.Ref, span); err != nil {
		return k.failed(routeAccessibility, goneOr(a.Token, err))
	}
	return k.wrap(acted(fmt.Sprintf("selected characters %d to %d of %s", from, to, describe(a.Token, n)), routeAccessibility)), nil
}

// textSpan finds which characters of text to select: the occurrence-th
// place words is found, or start to end. Its errors never quote the text,
// which may be a sealed value.
func textSpan(text, words string, occurrence int, start, end *int) (int, int, error) {
	runes := []rune(text)
	if start != nil && end != nil {
		if *start < 0 || *end <= *start || *end > len(runes) {
			return 0, 0, fmt.Errorf("start and end must lie within the element's %s, start before end", count(len(runes), "character"))
		}
		return *start, *end, nil
	}
	if occurrence < 1 {
		return 0, 0, errors.New("occurrence counts from 1")
	}
	want := []rune(words)
	found := 0
	for i := 0; i+len(want) <= len(runes); i++ {
		if string(runes[i:i+len(want)]) == words {
			if found++; found == occurrence {
				return i, i + len(want), nil
			}
		}
	}
	if found == 0 {
		return 0, 0, errors.New("the element does not hold that text: read it again to see what it holds")
	}
	return 0, 0, fmt.Errorf("the element holds that text %s, not %d", count(found, "time"), occurrence)
}

// pasteInto pastes text into an element at once, through the clipboard:
// quicker than typing long text, and exact. The element gets the focus, the
// text goes on the clipboard and is pasted, and the driver waits for the
// element to show it. The clipboard is emptied afterwards, so the text
// does not linger there.
func (d *Driver) pasteInto(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		Token string `json:"element_token"`
		Text  string `json:"text"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	runes := utf8.RuneCountInString(a.Text)
	switch {
	case a.Token == "" || a.Text == "":
		return nil, errors.New("element_token and text required")
	case runes > MaxTextRunes:
		return nil, fmt.Errorf("text is %d characters; at most %d in one call", runes, MaxTextRunes)
	case strings.ContainsRune(a.Text, 0):
		return nil, errors.New("text may not hold a NUL character")
	}
	sn, n, err := d.snaps.find(a.Token)
	if err != nil {
		return nil, err
	}
	where := describe(a.Token, n)
	k, err := d.check(ctx, a.checkArgs, intoSubmit("pasting into", where, n), &sn.window)
	if err != nil {
		return nil, err
	}
	if err := d.aim(ctx, keyTarget{Token: a.Token}); err != nil {
		return k.failed(routeKeyboard, err)
	}
	if err := d.backend.SetClipboard(ctx, a.Text); err != nil {
		return k.failed(routeKeyboard, fmt.Errorf("put the text on the clipboard: %w", err))
	}
	defer func() {
		// Emptied even when the call was stopped, so the text never lingers.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = d.backend.SetClipboard(ctx, "")
	}()
	if err := d.backend.Key(ctx, "v", commandMods()); err != nil {
		return k.failed(routeKeyboard, fmt.Errorf("paste: %w", err))
	}
	if slices.Contains(n.States, "protected") {
		return k.wrap(acted(fmt.Sprintf("pasted %s into %s (a password field: its text is never read, so the paste is not checked)", count(runes, "character"), where), routeKeyboard)), nil
	}
	if err := d.showsText(ctx, a.Token, sn, n, a.Text); err != nil {
		return k.failed(routeKeyboard, fmt.Errorf("pasted %s into %s, but %w", count(runes, "character"), where, err))
	}
	return k.wrap(acted(fmt.Sprintf("pasted %s into %s, which shows them", count(runes, "character"), where), routeKeyboard)), nil
}

// showsText waits up to readBackWait for an element to show text, spaces
// and line breaks aside: a one-line field turns a paste's line breaks into
// spaces. Its errors never quote the text.
func (d *Driver) showsText(ctx context.Context, token string, sn *snapshot, n *Element, text string) error {
	want := squeeze(text)
	shows, _, err := d.readUntil(ctx, token, sn, n, func(el *Element) bool {
		return strings.Contains(squeeze(visibleText(el)), want)
	})
	switch {
	case err != nil:
		return err
	case !shows:
		return fmt.Errorf("after %s it does not show them: read it to see what it holds", readBackWait)
	}
	return nil
}

// readUntil reads an element again, a fifth of a second apart, until ok
// holds for the read or readBackWait passes. It says whether ok held, and
// the element's value at the last read.
func (d *Driver) readUntil(ctx context.Context, token string, sn *snapshot, n *Element, ok func(el *Element) bool) (held bool, value string, err error) {
	deadline := time.Now().Add(readBackWait)
	for {
		el, root, err := d.reread(ctx, token, sn, n)
		if err != nil {
			return false, "", err
		}
		held, value = ok(el), el.Value
		d.release(root, nil, nil)
		if held || time.Now().After(deadline) {
			return held, value, nil
		}
		select {
		case <-ctx.Done():
			return false, value, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// squeeze drops every space, tab and line break, so texts compare by what
// they say rather than how they are laid out.
func squeeze(s string) string {
	return strings.Join(strings.Fields(s), "")
}
