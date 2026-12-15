// Setting a dropdown: its option chosen by name, as a person picks one,
// never its text set.

package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// optionRoles are the roles a dropdown's options take, on one system or
// another.
var optionRoles = map[string]bool{"option": true, "listitem": true, "menuitem": true}

// maxOptionsNamed is how many of a dropdown's options an answer names.
const maxOptionsNamed = 12

// choose sets a dropdown to its option named value, as a person does:
// through its list, the option pressed (the list opened first when its
// options show only then), and failing that by keys, the option's name
// typed to the dropdown, which picks it as typing does in a list. Each way
// is read back. Where the backend has no action to press the dropdown or
// the option, as for a Java combo box, the pointer clicks it.
//
// A value that is none of its options is refused with nothing chosen and
// the list closed again: the options the backend names while the list is
// closed (Lister), else those the open list shows when it shows them all.
// An option the open list does not show otherwise, as one far down a long
// list, is typed. A dropdown already showing the value is left alone.
func (d *Driver) choose(ctx context.Context, k checked, token string, sn *snapshot, n *Element, value string) (*result, error) {
	where := describe(token, n)
	did := fmt.Sprintf("chose %s in %s", clip(value, 60), where)
	shown, options, root, err := d.readDropdown(ctx, token, sn, n)
	if err != nil {
		return k.failed(routeAccessibility, err)
	}
	if protocol.SameValue(shown, value) {
		d.release(root, nil, nil)
		return k.wrap(acted(did+": it showed it already", routeAccessibility)), nil
	}
	named := func(name string) bool { return protocol.SameValue(name, value) }
	all, partial := d.listOptions(ctx, n)
	if all != nil && !slices.ContainsFunc(all, named) {
		d.release(root, nil, nil)
		return k.failed(routeAccessibility, fmt.Errorf("%s has no option %s; its options: %s", where, clip(value, 60), OptionNames(all)))
	}
	opened, route := false, routeAccessibility
	if len(options) == 0 {
		d.release(root, nil, nil)
		how, err := d.pressOrClick(ctx, token, sn, n)
		route = cmp.Or(how, route)
		if err != nil {
			return k.failed(route, goneOr(token, err))
		}
		opened = true
		if _, options, root, err = d.waitForOptions(ctx, token, sn, n); err != nil {
			return k.failed(route, err)
		}
	}
	names := cmp.Or(OptionNames(all), OptionNames(elementNames(options)))
	i := slices.IndexFunc(options, func(o *Element) bool { return named(o.Name) })
	switch {
	case i >= 0:
		how, err := d.pressOrClick(ctx, token, sn, options[i])
		d.release(root, nil, nil)
		route = cmp.Or(how, route)
		if err != nil {
			return k.failed(route, goneOr(token, err))
		}
		held, _, err := d.readUntil(ctx, token, sn, n, func(el *Element) bool { return protocol.SameValue(el.Value, value) })
		switch {
		case err != nil:
			return k.failed(route, err)
		case held:
			return k.wrap(acted(did, route)), nil
		}
	case len(options) > 0 && all == nil && !partial:
		// The open list shows every option, and none is the value.
		d.release(root, nil, nil)
		if opened {
			_ = d.backend.Key(ctx, "escape", nil) // closed again; the refusal says what matters
		}
		return k.failed(route, fmt.Errorf("%s has no option %s; its options: %s", where, clip(value, 60), names))
	default:
		// The options never showed, as in a list drawn in a window of its
		// own, or the one wanted is out of the open list's view, or may be:
		// closed again, so the keys go to the dropdown.
		d.release(root, nil, nil)
		_ = d.backend.Key(ctx, "escape", nil)
	}
	if err := d.aim(ctx, keyTarget{Token: token}); err != nil {
		return k.failed(routeKeyboard, err)
	}
	if err := d.backend.Type(ctx, value); err != nil {
		return k.failed(routeKeyboard, fmt.Errorf("type the option: %w", err))
	}
	held, shown, err := d.readUntil(ctx, token, sn, n, func(el *Element) bool { return protocol.SameValue(el.Value, value) })
	switch {
	case err != nil:
		return k.failed(routeKeyboard, err)
	case !held && names != "":
		return k.notHeld(routeKeyboard, fmt.Errorf("%s, but it reads %s; its options: %s", did, clip(shown, 60), names))
	case !held:
		return k.notHeld(routeKeyboard, fmt.Errorf("%s, but it reads %s", did, clip(shown, 60)))
	}
	return k.wrap(acted(did, routeKeyboard)), nil
}

// listOptions names a dropdown's every option where the backend can while
// its list is closed (Lister). Where it cannot, all is nil, and partial
// says its open list may show only some of them: the backend lists such a
// dropdown's options, but this time could not.
func (d *Driver) listOptions(ctx context.Context, n *Element) (all []string, partial bool) {
	var names []string
	var err error
	l, ok := d.backend.(Lister)
	switch {
	case d.onPage(n.Ref):
		names, err = d.opts.Pages.Options(ctx, n.Ref)
	case !ok:
		return nil, false
	default:
		names, err = l.Options(ctx, n.Ref)
	}
	if err != nil {
		return nil, !errors.Is(err, ErrNoAction)
	}
	return names, false
}

// elementNames are the names of elements, in order.
func elementNames(els []*Element) []string {
	names := make([]string, len(els))
	for i, e := range els {
		names[i] = e.Name
	}
	return names
}

// readDropdown reads a dropdown again: the option it shows, and its options
// as its own elements give them. The caller releases root once done with
// the options.
func (d *Driver) readDropdown(ctx context.Context, token string, sn *snapshot, n *Element) (shown string, options []*Element, root *Element, err error) {
	el, root, err := d.reread(ctx, token, sn, n)
	if err != nil {
		return "", nil, nil, err
	}
	var visit func(e *Element)
	visit = func(e *Element) {
		for _, c := range e.Children {
			if optionRoles[c.Role] && strings.TrimSpace(c.Name) != "" {
				options = append(options, c)
			}
			visit(c)
		}
	}
	visit(el)
	return el.Value, options, root, nil
}

// waitForOptions reads a dropdown just opened, a fifth of a second apart,
// until its options show or readBackWait passes.
func (d *Driver) waitForOptions(ctx context.Context, token string, sn *snapshot, n *Element) (shown string, options []*Element, root *Element, err error) {
	deadline := time.Now().Add(readBackWait)
	for {
		shown, options, root, err = d.readDropdown(ctx, token, sn, n)
		if err != nil || len(options) > 0 || time.Now().After(deadline) {
			return shown, options, root, err
		}
		d.release(root, nil, nil)
		select {
		case <-ctx.Done():
			return "", nil, nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// OptionNames names a dropdown's options for an answer, in quotes, the
// first maxOptionsNamed of them; "" for none. A backend that refuses an
// option names them so too.
func OptionNames(options []string) string {
	var names []string
	for _, o := range options[:min(len(options), maxOptionsNamed)] {
		names = append(names, clip(o, 40))
	}
	if more := len(options) - maxOptionsNamed; more > 0 {
		names = append(names, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(names, ", ")
}

// pressOrClick runs element el's own action, or, where the backend has
// none for it (a Java element's press is left to the pointer), clicks its
// middle with the pointer, its window brought to the front first. It
// answers routePointer for a click, "" for a press; token names the
// dropdown el belongs to, for what a refusal says.
func (d *Driver) pressOrClick(ctx context.Context, token string, sn *snapshot, el *Element) (string, error) {
	err := d.pressRef(ctx, el.Ref)
	if !errors.Is(err, ErrNoAction) {
		return "", err
	}
	s, err := d.elementSpot(ctx, token, sn, el)
	if err != nil {
		return routePointer, err
	}
	if err := d.ready(ctx, s); err != nil {
		return routePointer, err
	}
	return routePointer, d.backend.Click(ctx, s.x, s.y, "left", 1, nil)
}
