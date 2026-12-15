// The tools that fill fields without typing them key by key.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// fillField replaces a field's value through accessibility, then reads the
// field back until it shows the value. Nothing is typed, so it is quick
// and exact, and it works with the window behind another one.
//
// The read back catches a set an app does not take, such as a web
// dropdown that keeps showing its old option. A password field gives no
// value to read, so its set is not checked.
//
// A dropdown that is not a text field has its option chosen instead
// (choose), as has one that takes a set as text but does not show it.
func (d *Driver) fillField(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		Token string  `json:"element_token"`
		Value *string `json:"value"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Token == "" || a.Value == nil {
		return nil, errors.New("element_token and value required")
	}
	sn, n, err := d.snaps.find(a.Token)
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", &sn.window)
	if err != nil {
		return nil, err
	}
	dropdown := n.Role == "combobox"
	if dropdown && !n.Settable {
		return d.choose(ctx, k, a.Token, sn, n, *a.Value)
	}
	err = d.setValue(ctx, n.Ref, *a.Value)
	if errors.Is(err, ErrNoAction) && dropdown {
		return d.choose(ctx, k, a.Token, sn, n, *a.Value)
	}
	if errors.Is(err, ErrNoAction) {
		return nil, fmt.Errorf("element %s cannot be set through accessibility: use type_keys", describe(a.Token, n))
	}
	if err != nil {
		return k.failed(routeAccessibility, goneOr(a.Token, err))
	}
	did := fmt.Sprintf("set %s to %s", describe(a.Token, n), clipExact(*a.Value, 60))
	if slices.Contains(n.States, "protected") {
		return k.wrap(acted(did+" (a password field: its value is never read, so the set is not checked)", routeAccessibility)), nil
	}
	held, value, err := d.readUntil(ctx, a.Token, sn, n, func(el *Element) bool { return protocol.SameValue(el.Value, *a.Value) })
	switch {
	case err != nil:
		return k.failed(routeAccessibility, err)
	case !held && dropdown:
		return d.choose(ctx, k, a.Token, sn, n, *a.Value)
	case !held:
		return k.notHeld(routeAccessibility, fmt.Errorf("%s, but it reads %s", did, clipExact(value, 60)))
	}
	return k.wrap(acted(did, routeAccessibility)), nil
}

// fillFilePath puts a whole path into a file dialog's field for one, checks
// the field holds it, and presses Enter there, as a person picking a file
// would. A dialog's file list differs on every system; its path field does
// not.
func (d *Driver) fillFilePath(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		Token string `json:"element_token"`
		Path  string `json:"path"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Token == "" || strings.TrimSpace(a.Path) == "" {
		return nil, errors.New("element_token and path required")
	}
	sn, n, err := d.snaps.find(a.Token)
	if err != nil {
		return nil, err
	}
	if !n.Settable && !fieldRoles[n.Role] {
		return nil, fmt.Errorf("%s is not a field for a path: give the dialog's file name field", describe(a.Token, n))
	}
	where := describe(a.Token, n)
	what := ""
	if hasWord(sn.window.Title, submitWords) {
		what = "pressing enter in " + where + ", in a dialog titled " + clip(sn.window.Title, 60)
	}
	k, err := d.check(ctx, a.checkArgs, what, &sn.window)
	if err != nil {
		return nil, err
	}
	if err := d.aim(ctx, keyTarget{Token: a.Token}); err != nil {
		return k.failed(routeKeyboard, err)
	}
	err = d.setValue(ctx, n.Ref, a.Path)
	if errors.Is(err, ErrNoAction) {
		// Typed over instead: select what the field holds, then type.
		if err = d.backend.Key(ctx, "a", commandMods()); err == nil {
			err = d.backend.Type(ctx, a.Path)
		}
	}
	if err != nil {
		return k.failed(routeKeyboard, goneOr(a.Token, err))
	}
	el, root, err := d.reread(ctx, a.Token, sn, n)
	if err != nil {
		return k.failed(routeKeyboard, err)
	}
	holds := strings.TrimSpace(el.Value) == strings.TrimSpace(a.Path)
	d.release(root, nil, nil)
	if !holds {
		return k.failed(routeKeyboard, fmt.Errorf("%s does not hold the path after it was put there: read it to see what it holds", where))
	}
	if err := d.backend.Key(ctx, "enter", nil); err != nil {
		return k.failed(routeKeyboard, fmt.Errorf("press enter: %w", err))
	}
	_, open, err := d.settle(ctx, sn.window.ID, func(_ Window, open bool) bool { return !open })
	if err != nil {
		return k.failed(routeKeyboard, err)
	}
	text := fmt.Sprintf("put the path into %s and pressed enter: the dialog closed", where)
	if open {
		text = fmt.Sprintf("put the path into %s and pressed enter, but the dialog is still open: read it, it may show an error", where)
	}
	return k.wrap(acted(text, routeKeyboard)), nil
}
