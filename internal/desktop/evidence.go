// The evidence of the driver's own capture (ADR 0017): what a window
// showed around an action, what the action changed, and the other ways
// to find the action's element, each from a read of the window.

package desktop

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// seen is what one read of a window says of a target: how many elements
// it names, and, when it names one, the other ways to find that element
// and the outline of what it sits in.
type seen struct {
	n      int   // the elements the target names
	counts []int // for each of the target's row texts, the rows showing it
	// head is the one element as a change's line names it; label, text
	// and near the other ways to find it; around the outline of what it
	// sits in.
	head, label, text string
	near              []string
	around            string
	// lines are every line the window showed, to tell later what changed.
	lines []shownLine
}

// shownLine is one element a read shows, as a change is told of it: how
// it is named, its whole line, and what it held and which states it had.
type shownLine struct {
	head, line, value, states string
	page                      bool // a page's own element, whose value is its address
}

// evidence is the read's part of an action's evidence, with what the
// action changed; nil when the read saw nothing around the element and
// nothing changed.
func (s seen) evidence(changes []string) *protocol.Evidence {
	if s.around == "" && len(changes) == 0 {
		return nil
	}
	return &protocol.Evidence{Around: s.around, Changes: changes}
}

// fill gives target t the other ways to find its element that the read
// found and its own reader did not say.
func (s seen) fill(t *protocol.Target) {
	if t.Label == "" {
		t.Label = s.label
	}
	if t.Text == "" {
		t.Text = s.text
	}
	if len(t.Near) == 0 {
		t.Near = s.near
	}
}

// look reads window w and says what it shows of target t: the elements t
// names, as matches counts them, and, when it names one, that element's
// label, own words and nearest neighbours, and the outline of the form,
// dialog or named group it sits in. Of several it names alike, the one
// whose place holds the point at, where the person pressed, is that
// element; nil for no point. A read that fails says nothing.
func (d *Driver) look(ctx context.Context, w Window, t protocol.Target, at *[2]int) seen {
	root, err := d.tree(ctx, w)
	if err != nil {
		return seen{}
	}
	defer d.release(root, nil, nil)
	var s seen
	if len(t.Row) > 0 {
		s.counts = make([]int, len(t.Row))
	}
	type found struct {
		el *Element
		up []*Element
	}
	var named, withID []found
	each(root, func(e *Element, up []*Element) {
		if !names(t, e) {
			return
		}
		if within(up, t) {
			f := found{e, slices.Clone(up)}
			named = append(named, f)
			if t.ID != "" && strings.TrimSpace(e.ID) == t.ID {
				withID = append(withID, f)
			}
		}
		if shown := shownInRow(up, t); shown != nil {
			for i, text := range t.Row {
				if slices.Contains(shown, text) {
					s.counts[i]++
				}
			}
		}
	})
	if len(withID) > 0 {
		named = withID
	}
	s.n = len(named)
	s.lines = shownIn(root)
	if len(named) > 1 && at != nil {
		named = slices.DeleteFunc(named, func(f found) bool {
			r, err := d.bounds(ctx, f.el.Ref)
			return f.el.Ref == nil || err != nil || !r.contains(at[0], at[1])
		})
	}
	if s.n == 0 {
		// Gone already, as a popup's Select button closes the popup: it
		// was the one element under the pointer.
		s.n, s.counts = 1, nil
	}
	if len(named) == 1 {
		el, in := named[0].el, holderOf(root, named[0].up)
		s.head, s.label = headOf(el), strings.TrimSpace(el.Label)
		if !fieldRoles[el.Role] && !el.Settable {
			if words := lineText(cellText(el), maxOwnText); words != strings.TrimSpace(el.Name) {
				s.text = words
			}
		}
		s.near = nearest(in, el)
		s.around = around(in, el)
	}
	return s
}

// holderRoles are the roles of what an action's evidence shows around
// its element: a form or a dialog, whatever it is called, or a named
// group or region; failing those, its page, or its window.
var holderRoles = map[string]bool{"form": true, "dialog": true, "alertdialog": true, "document": true}

// holderOf is the nearest of an element's ancestors up, root first, that
// holds it as a form or dialog does, or root when none does.
func holderOf(root *Element, up []*Element) *Element {
	for _, a := range slices.Backward(up) {
		if holderRoles[a.Role] || (a.Role == "group" || a.Role == "region") && strings.TrimSpace(a.Name) != "" {
			return a
		}
	}
	return root
}

// headOf names an element for a change's line, as a page's extension
// does: its role and its name, as `textbox "Email"`, or its label when
// it has no name.
func headOf(n *Element) string {
	head := n.Role
	if head == "" {
		head = "element"
	}
	switch name, label := strings.TrimSpace(n.Name), strings.TrimSpace(n.Label); {
	case name != "":
		head += " " + clip(name, lineWidth)
	case label != "":
		head += " label " + clip(label, lineWidth)
	}
	return head
}

// shownIn is every line a read of root shows, in order.
func shownIn(root *Element) []shownLine {
	var out []shownLine
	for _, l := range walk(nil, root, 0, -1, "", "", nil) {
		out = append(out, shownLine{head: headOf(l.n), line: elementLine(l.n, 0, 0, lineWidth), value: l.n.Value,
			states: strings.Join(l.n.States, ", "), page: l.n.Role == "document"})
	}
	return out
}

// around is the outline of holder in, as a read shows its lines, cut to
// protocol.MaxAround characters around el's line.
func around(in, el *Element) string {
	ls := walk(nil, in, 0, -1, "", "", nil)
	lines := make([]string, len(ls))
	at := 0
	for i, l := range ls {
		lines[i] = elementLine(l.n, 0, l.depth, lineWidth)
		if l.n == el {
			at = i
		}
	}
	// The lines kept grow from el's, one above and one below in turn,
	// while they fit.
	from, to, size := at, at+1, 0
	if len(lines) > 0 {
		size = len(lines[at])
	}
	for grew := true; grew; {
		grew = false
		if from > 0 && size+len(lines[from-1])+1 <= protocol.MaxAround {
			from--
			size += len(lines[from]) + 1
			grew = true
		}
		if to < len(lines) && size+len(lines[to])+1 <= protocol.MaxAround {
			size += len(lines[to]) + 1
			to++
			grew = true
		}
	}
	return strings.Join(lines[from:min(to, len(lines))], "\n")
}

// aroundLines is a window's lines, as a rest's read showed them, cut to
// protocol.MaxAround characters around the first line that names head.
func aroundLines(lines []string, head string) string {
	at := max(slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, head) }), 0)
	from, to, size := at, at, 0
	for grew := true; grew; {
		grew = false
		if to < len(lines) && size+len(lines[to])+1 <= protocol.MaxAround {
			size += len(lines[to]) + 1
			to++
			grew = true
		}
		if from > 0 && size+len(lines[from-1])+1 <= protocol.MaxAround {
			from--
			size += len(lines[from]) + 1
			grew = true
		}
	}
	return strings.Join(lines[from:to], "\n")
}

// nearest are the words of the named elements of holder in nearest to el
// in the order the window shows them, nearest first, at most maxNear: its
// neighbours, each once, leaving out what holds el, what el holds, and
// words that only say el's own name or label.
func nearest(in, el *Element) []string {
	type neighbour struct {
		words string
		at    int
	}
	var all []neighbour
	at, i := 0, 0
	own := []string{strings.TrimSpace(el.Name)}
	each(in, func(e *Element, up []*Element) {
		i++
		words := strings.TrimSpace(e.Name)
		switch {
		case e == el:
			at = i
		case words == "" || e == in || slices.Contains(up, el) || slices.Contains(own, words):
		case slices.ContainsFunc(up, func(a *Element) bool { return interactive[a.Role] }):
			// A control's own words, as a button's, say its name again.
		case len(e.Children) > 0 && !interactive[e.Role]:
			// What holds others, as a section: its parts are the neighbours.
		default:
			all = append(all, neighbour{lineText(words, maxOwnText), i})
			own = append(own, words)
		}
	})
	slices.SortStableFunc(all, func(a, b neighbour) int { return abs(a.at-at) - abs(b.at-at) })
	var out []string
	for _, n := range all[:min(len(all), maxNear)] {
		out = append(out, n.words)
	}
	return out
}

const (
	// changesAfter is how long after a click its window is read again,
	// for what the click changed: an app answers a press a moment later.
	changesAfter = 600 * time.Millisecond
	// changesWithin is the longest that read may take, the wait before
	// it too; past it the click is kept with no changes.
	changesWithin = 5 * time.Second
)

// changesOf gives what reads the changes a click in window w made, for
// addThen: the window read again changesAfter later and told apart from
// read before, the one the click's capture made, with any window its app
// opened meanwhile ("+ window") and the window itself when it closed
// ("- window"). It reads the windows open now, to tell those apart; the
// rest runs later, and goes on though the recording is stopped
// meanwhile, for up to changesWithin.
func (d *Driver) changesOf(ctx context.Context, w Window, before seen) func() []string {
	had, err := d.backend.Windows(ctx)
	if err != nil {
		return nil
	}
	return func() []string {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changesWithin)
		defer cancel()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(changesAfter):
		}
		now, err := d.backend.Windows(ctx)
		if err != nil {
			return nil
		}
		var out []string
		for _, n := range now {
			if n.PID == w.PID && !slices.ContainsFunc(had, func(h Window) bool { return h.ID == n.ID }) {
				out = append(out, "+ window "+clip(n.Title, lineWidth))
			}
		}
		i := slices.IndexFunc(now, func(n Window) bool { return n.ID == w.ID })
		if i < 0 {
			return append(out, "- window "+clip(w.Title, lineWidth))
		}
		root, err := d.tree(ctx, now[i])
		if err != nil {
			return out
		}
		defer d.release(root, nil, nil)
		out = append(out, changesBetween(before.lines, shownIn(root))...)
		return out[:min(len(out), protocol.MaxChanges)]
	}
}

// changesBetween tells what differs between two reads of a window, each
// as its lines, at most protocol.MaxChanges of them: "+ " before a line
// that appeared, "- " before one that went, and "~ " before an element
// whose value or states changed, as `~ textbox "Name": "" → "Asha"` and
// `~ checkbox "Sports": "" → "checked"`, the lines a page's extension
// writes too. A
// page whose address changed is told as "+ page <address>", the address
// without its query or fragment. Elements are matched by how a change
// names them, the first of a kind before with the first after.
func changesBetween(before, after []shownLine) []string {
	left := map[string][]shownLine{}
	for _, b := range before {
		left[b.head] = append(left[b.head], b)
	}
	var out []string
	for _, a := range after {
		was, ok := left[a.head]
		if !ok || len(was) == 0 {
			out = append(out, "+ "+a.line)
			continue
		}
		b := was[0]
		left[a.head] = was[1:]
		switch {
		case a.page && a.value != b.value:
			out = append(out, "+ page "+cutAddress(a.value))
		case a.value != b.value:
			out = append(out, fmt.Sprintf("~ %s: %s → %s", a.head, clip(b.value, lineWidth), clip(a.value, lineWidth)))
		}
		if a.states != b.states {
			out = append(out, fmt.Sprintf("~ %s: %q → %q", a.head, b.states, a.states))
		}
	}
	for _, b := range before {
		if was := left[b.head]; len(was) > 0 {
			left[b.head] = was[1:]
			out = append(out, "- "+b.line)
		}
	}
	return out[:min(len(out), protocol.MaxChanges)]
}

// cutAddress is a page's address without its query, fragment or user,
// which may hold a session's values; as it is when it does not parse.
func cutAddress(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}
