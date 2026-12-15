// The read_window tool: what a window shows, as numbered lines an agent can
// act on.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// readWindow reads a window and gives its elements as lines, each one a
// person can act on numbered, under a new snapshot whose tokens then work.
// The structured part gives the same lines as items, each with its token,
// for a program to read. With wait, it first waits for the query to show,
// or with gone to go.
func (d *Driver) readWindow(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		PID      int    `json:"pid"`
		WindowID int64  `json:"window_id"`
		Query    string `json:"query"`
		Max      int    `json:"max_elements"`
		Full     bool   `json:"full_text"`
		Wait     int    `json:"wait"`
		Gone     bool   `json:"gone"`
		Picture  bool   `json:"include_screenshot"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	switch {
	case a.Wait < 0 || a.Wait > maxWait:
		return nil, fmt.Errorf("wait is 1 to %d seconds", maxWait)
	case a.Wait > 0 && strings.TrimSpace(a.Query) == "":
		return nil, errors.New("wait needs query: the role, name or text to wait for")
	case a.Gone && a.Wait == 0:
		return nil, errors.New("gone goes with wait: the seconds to wait for the query's matches to go")
	}

	var w Window
	var root *Element
	var waited *waiting
	var err error
	if a.Wait > 0 {
		w, root, waited, err = d.waitFor(ctx, a.WindowID, a.PID, a.Query, a.Gone, time.Duration(a.Wait)*time.Second)
	} else if w, err = d.window(ctx, a.WindowID, a.PID); err == nil {
		root, err = d.tree(ctx, w)
	}
	if err != nil {
		return nil, fmt.Errorf("read window: %w", err)
	}
	if waited != nil && root == nil { // the window closed while waiting
		r := &result{text: waited.line(w), structured: map[string]any{"window_id": w.ID, "pid": w.PID, "waited": waited.summary()}}
		if !waited.met {
			return r, errors.New(r.text)
		}
		return r, nil
	}

	query, note := a.Query, ""
	if waited != nil && !waited.met && len(readTree(root, query, 1, false).lines) == 0 {
		// A person who waited in vain would look at the whole window.
		query, note = "", fmt.Sprintf("\n(nothing matches %s: the whole window follows)", clip(a.Query, 60))
	}
	v := readTree(root, query, a.Max, a.Full)
	sn, dropped := d.snaps.add(w, v.elems, v.paths)
	d.release(root, v.elems, dropped)
	for i, it := range v.items {
		if it.num > 0 {
			v.items[i].Token = sn.id + ":" + strconv.Itoa(it.num)
		}
	}

	head := fmt.Sprintf("window %d %s pid %d, snapshot %s, %s", w.ID, clip(w.Title, lineWidth), w.PID, sn.id, count(len(v.elems), "element"))
	if n := v.omitted(); n > 0 {
		head += fmt.Sprintf(" (%d more left out: %s; narrow with query)", n, v.leftOutText())
	}
	if waited != nil {
		head = waited.line(w) + "\n" + head + note
	}
	lines := v.lines
	if len(lines) == 0 && query != "" && v.omitted() == 0 {
		lines = []string{fmt.Sprintf("(nothing matches %s: read the window without query to see what it has)", clip(query, 60))}
	}
	if len(lines) == 0 {
		lines = []string{"(no elements: the app may not expose accessibility)"}
	}
	r := &result{
		text: head + "\n" + strings.Join(lines, "\n"),
		structured: map[string]any{
			"snapshot": sn.id, "window_id": w.ID, "pid": w.PID, "title": w.Title,
			// The window's app and its name as a step gives it, a browser's
			// by its page alone, so what is done in it can be kept as steps.
			"app": w.App, "named": windowName(w),
			"elements": len(v.elems), "omitted": v.omitted(), "items": v.items,
			"values": v.values, "values_left_out": v.valuesLeftOut,
		},
	}
	if a.Picture {
		switch {
		case d.opts.NoScreenshots:
			r.text += "\n(no screenshot: " + errNoScreenshots.Error() + ")"
			r.structured["screenshot"] = "off"
		case w.Minimized:
			return nil, fmt.Errorf("window %d is minimised, so it shows nothing: bring it up, then read it again", w.ID)
		default:
			img, err := d.shot(ctx, w.ID, w.Bounds)
			if err != nil {
				return nil, err
			}
			r.images = []string{img}
		}
	}
	if waited != nil {
		r.structured["waited"] = waited.summary()
		if !waited.met { // in a batch, the next step does not run
			return r, errors.New(r.text)
		}
	}
	return r, nil
}

// reread reads an element's window again and finds the element in the new
// read by its place in the tree, so a check sees what the app holds now.
// The caller releases root when done.
func (d *Driver) reread(ctx context.Context, token string, sn *snapshot, n *Element) (el, root *Element, err error) {
	w, err := d.window(ctx, sn.window.ID, 0)
	if err != nil {
		return nil, nil, err
	}
	root, err = d.tree(ctx, w)
	if err != nil {
		return nil, nil, fmt.Errorf("read window %d: %w", w.ID, err)
	}
	el = at(root, sn.pathOf(n), n.Role)
	if el == nil {
		d.release(root, nil, nil)
		return nil, nil, fmt.Errorf("%s is no longer in the window: read it again with read_window", describe(token, n))
	}
	return el, root, nil
}

// release gives back to a Releaser the element handles the driver no longer
// holds: those of a read's elements without a token, and every handle of
// the reads that were pushed out.
func (d *Driver) release(root *Element, kept []*Element, dropped []*snapshot) {
	rel, ok := d.backend.(Releaser)
	if !ok {
		return
	}
	keep := make(map[*Element]bool, len(kept))
	for _, n := range kept {
		keep[n] = true
	}
	var refs []any
	var visit func(*Element)
	visit = func(n *Element) {
		if n == nil {
			return
		}
		if n.Ref != nil && !keep[n] {
			refs = append(refs, n.Ref)
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(root)
	for _, sn := range dropped {
		for _, n := range sn.elems {
			if n.Ref != nil {
				refs = append(refs, n.Ref)
			}
		}
	}
	// A page's elements hold nothing in the app: only the backend's go back.
	refs = slices.DeleteFunc(refs, d.onPage)
	if len(refs) > 0 {
		rel.Release(refs)
	}
}
