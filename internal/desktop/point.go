// Reading what a person points at or types into while recording: the
// element under the pointer, and the one with the keyboard focus.

package desktop

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// pointAt reads what is under the pointer at x, y, as readAt does: in a
// window that gives nothing at a point, the deepest element whose place
// holds the point.
func (d *Driver) pointAt(ctx context.Context, c Capturer, x, y int) (Window, []*Element, error) {
	w, chain, _, err := d.readAt(ctx, c, x, y, func(n *Element) (take, inside bool) {
		r, err := d.backend.Bounds(ctx, n.Ref)
		switch {
		case n.Ref == nil || err != nil || r.W <= 0 || r.H <= 0:
			return false, true // no place known, as a Java table's cells: what is in it may have one
		case slices.Contains(n.States, "offscreen") || x < r.X || x >= r.X+r.W || y < r.Y || y >= r.Y+r.H:
			return false, false
		}
		return true, true
	})
	return w, chain, err
}

// readAt reads the element at x, y, after its ancestors. A browser builds
// the elements of a part of its page only once something reads them, as a
// popup just drawn: a read that finds only the page reads the window,
// then asks again. A window that still gives nothing at the point, as a
// Java window gives UI Automation on Windows only its root, has the
// deepest element look takes in that read, copied with no handle, and
// place is then where that element is, when the backend says.
func (d *Driver) readAt(ctx context.Context, c Capturer, x, y int, look func(*Element) (take, inside bool)) (w Window, chain []*Element, place Rect, err error) {
	w, chain, err = c.ElementAt(ctx, x, y)
	if err != nil || !coarse(w, chain) {
		return w, chain, Rect{}, err
	}
	root, terr := d.backend.Tree(ctx, w)
	if terr != nil {
		return w, chain, Rect{}, nil
	}
	defer d.release(root, nil, nil)
	if again, built, err := c.ElementAt(ctx, x, y); err == nil && !coarse(again, built) {
		return again, built, Rect{}, nil
	}
	path := d.deepest(root, look)
	if coarse(w, path) {
		return w, chain, Rect{}, nil
	}
	if r, err := d.backend.Bounds(ctx, path[len(path)-1].Ref); err == nil {
		place = r
	}
	return w, bare(path), place, nil
}

// freshAt reads what is under the pointer at x, y after reading its window
// whole, so a browser has built what it has just drawn, as a popup opened
// a moment before, or a page laid out again once a dropdown's list closed;
// asked first, it answers with what was there before. A pointer at rest
// has the time to wait for it.
func (d *Driver) freshAt(ctx context.Context, c Capturer, x, y int) (Window, []*Element, error) {
	w, chain, _, err := d.restAt(ctx, c, x, y)
	return w, chain, err
}

// restAt is freshAt, with the lines its whole read of the window showed,
// for what a press after the rest finds there or not.
func (d *Driver) restAt(ctx context.Context, c Capturer, x, y int) (Window, []*Element, []shownLine, error) {
	w, _, err := c.ElementAt(ctx, x, y)
	if err != nil {
		return w, nil, nil, err
	}
	var lines []shownLine
	if root, err := d.backend.Tree(ctx, w); err == nil {
		lines = shownIn(root)
		d.release(root, nil, nil)
	}
	w, chain, err := d.pointAt(ctx, c, x, y)
	return w, chain, lines, err
}

// focusedAt reads the element with the keyboard focus, and the middle of
// where it is, which a later read of it is made at: the element at the
// middle of where the system says the focus is, or, in a window that gives
// nothing at a point, the element its read marks focused.
func (d *Driver) focusedAt(ctx context.Context, c Capturer) (x, y int, w Window, chain []*Element, err error) {
	r, err := c.Focused(ctx)
	if err != nil {
		return 0, 0, Window{}, nil, err
	}
	if r.W <= 0 || r.H <= 0 {
		return 0, 0, Window{}, nil, errors.New("the element with the keyboard focus has no place on the screen")
	}
	x, y = r.X+r.W/2, r.Y+r.H/2
	w, chain, place, err := d.readAt(ctx, c, x, y, func(n *Element) (take, inside bool) { return slices.Contains(n.States, "focused"), true })
	if place.W > 0 && place.H > 0 {
		x, y = place.X+place.W/2, place.Y+place.H/2
	}
	return x, y, w, chain, err
}

// focusTarget is where a key pressed in no field goes: the element with
// the keyboard focus, as a button the page focused, or its window alone
// when that element has no name, as a page's body; nil when no focus can
// be read, as a key pressed while the system's own taskbar or desktop
// had it, and in a browser whose own part, as its bar, has the focus, or
// whose extension answers for the window.
func (d *Driver) focusTarget(ctx context.Context, c Capturer) *protocol.Target {
	_, _, w, chain, err := d.focusedAt(ctx, c)
	if err != nil || len(chain) == 0 || windowName(w) == "" && w.App == "" {
		return nil
	}
	if browserOwn(w, chain) || IsBrowser(w.App) && inDocument(chain) && d.answersFor(ctx, w) {
		// The browser's own part, as its bar, is no page's element; and
		// where the extension answers, the page says what its keys did,
		// as a read of the focus may find an element of a page the
		// extension cannot see while the keys went to the bar.
		return nil
	}
	if strings.TrimSpace(chain[len(chain)-1].Name) == "" {
		return &protocol.Target{Window: windowName(w), App: w.App}
	}
	t := targetOf(w, chain)
	return &t
}

// deepest is the path, root first, to the deepest element of root's tree
// that look takes, the last of those as deep; look also says whether to
// look into an element's children. It is just root when look takes none.
func (d *Driver) deepest(root *Element, look func(*Element) (take, inside bool)) []*Element {
	best := []*Element{root}
	var visit func(n *Element, up []*Element)
	visit = func(n *Element, up []*Element) {
		path := append(slices.Clone(up), n)
		take, inside := look(n)
		if take && len(path) >= len(best) {
			best = path
		}
		if inside {
			for _, c := range n.Children {
				visit(c, path)
			}
		}
	}
	for _, c := range root.Children {
		visit(c, []*Element{root})
	}
	return best
}

// bare is a copy of path, root first, each element in it the copy's own
// with no handle, so what a recording keeps of a read given back can
// never act: the read's root copied whole, then each element of the path
// found in it again.
func bare(path []*Element) []*Element {
	var copied func(n *Element) *Element
	copied = func(n *Element) *Element {
		c := *n
		c.Ref, c.Children = nil, make([]*Element, len(n.Children))
		for i, k := range n.Children {
			c.Children[i] = copied(k)
		}
		return &c
	}
	out := []*Element{copied(path[0])}
	for i, n := range path[1:] {
		at := slices.Index(path[i].Children, n)
		out = append(out, out[i].Children[at])
	}
	return out
}

// coarse reports whether the last element of chain is nothing a step
// could name: the window, a page or a dialog, or an element with no name
// that is no control, as a browser answers for a part whose elements it
// has not built yet.
func coarse(w Window, chain []*Element) bool {
	if len(chain) < 2 {
		return true
	}
	el := chain[len(chain)-1]
	switch el.Role {
	case "document", "window", "pane", "dialog":
		return true
	}
	return strings.TrimSpace(el.Name) == "" && !interactive[el.Role]
}

// pressWhy says why a press is no step: the read's error, or what was
// under the pointer, by role and name, from the window down.
func pressWhy(err error, chain []*Element) string {
	if err != nil {
		return err.Error()
	}
	var parts []string
	for _, e := range chain {
		parts = append(parts, strings.TrimSpace(e.Role+" "+strconv.Quote(e.Name)))
	}
	return "only " + strings.Join(parts, " > ")
}
