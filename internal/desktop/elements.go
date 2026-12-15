// How a window's elements become the lines an agent reads, and the same
// lines as data, and how the driver remembers recent reads so a token like
// s4:12 can be acted on.

package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// maxSnapshots is how many recent reads keep their tokens working.
	maxSnapshots = 16
	// defaultMaxElements is how many lines one read gives unless asked.
	defaultMaxElements = 300
	// maxValueBytes is how much of the fields' values one read gives whole,
	// all together.
	maxValueBytes = 16 << 10
	// MaxTextRunes is the longest single name or value given whole; a
	// backend reads no more of an element's text than this.
	MaxTextRunes = 10000
	// lineWidth is how much of a name or a value a line shows.
	lineWidth = 80
	// classWidth is how much of an element's classes a line shows: a
	// page's styling can give one element a dozen, which would crowd out
	// the read.
	classWidth = 40
)

// interactive are the roles of elements a person acts on. They get a
// number even without an accessibility action, so they can still be
// clicked by pointer.
var interactive = map[string]bool{
	"button": true, "checkbox": true, "radio": true, "textbox": true, "searchbox": true,
	"link": true, "menuitem": true, "menuitemcheckbox": true, "menuitemradio": true,
	"combobox": true, "listitem": true, "option": true, "tab": true, "slider": true,
	"spinbutton": true, "treeitem": true, "switch": true, "cell": true,
}

// Interactive reports whether elements of a role are ones a person acts on.
// Backends use it too: such an element is the one worth saying is disabled.
func Interactive(role string) bool { return interactive[role] }

// snapshot is one read of a window: element N of the read is elems[N-1],
// found in the window's tree by following paths[N-1], a child's place at
// each level from the root.
type snapshot struct {
	id     string
	window Window
	elems  []*Element
	paths  [][]int
}

// snapshots keeps the most recent reads, oldest first.
type snapshots struct {
	seq  int
	list []*snapshot
}

// add keeps a read under a new id and returns it, with the reads it pushed
// out, whose tokens no longer work.
func (s *snapshots) add(w Window, elems []*Element, paths [][]int) (*snapshot, []*snapshot) {
	s.seq++
	sn := &snapshot{id: "s" + strconv.Itoa(s.seq), window: w, elems: elems, paths: paths}
	s.list = append(s.list, sn)
	var dropped []*snapshot
	if n := len(s.list) - maxSnapshots; n > 0 {
		dropped = slices.Clone(s.list[:n])
		s.list = slices.Clone(s.list[n:])
	}
	return sn, dropped
}

// find returns the read and the element a token such as "s4:12" names.
func (s *snapshots) find(token string) (*snapshot, *Element, error) {
	id, num, ok := strings.Cut(strings.TrimSpace(token), ":")
	i, err := strconv.Atoi(num)
	if !ok || err != nil || i < 1 || id == "" {
		return nil, nil, fmt.Errorf("element_token %q is not a token like s4:12 from read_window", token)
	}
	for _, sn := range s.list {
		if sn.id != id {
			continue
		}
		if i > len(sn.elems) {
			return nil, nil, fmt.Errorf("snapshot %s has no element %d", id, i)
		}
		return sn, sn.elems[i-1], nil
	}
	return nil, nil, fmt.Errorf("snapshot %s is unknown or too old: read the window again with read_window", id)
}

// pathOf is where one of the read's elements was in its tree.
func (sn *snapshot) pathOf(n *Element) []int {
	if i := slices.Index(sn.elems, n); i >= 0 {
		return sn.paths[i]
	}
	return nil
}

// at follows a path down from root, and returns the element there if it
// still has the role it had, or nil when the window changed under it.
func at(root *Element, path []int, role string) *Element {
	n := root
	for _, i := range path {
		if n == nil || i >= len(n.Children) {
			return nil
		}
		n = n.Children[i]
	}
	if n == nil || n.Role != role {
		return nil
	}
	return n
}

// describe names an element for an answer: `s1:2 (textbox "Title")`.
func describe(token string, n *Element) string {
	return token + " (" + elementText(n) + ")"
}

// elementText names an element by its role, and its name if it has one.
func elementText(n *Element) string {
	if name := strings.TrimSpace(n.Name); name != "" {
		return n.Role + " " + clip(name, 40)
	}
	return n.Role
}

// goneOr explains a failure to act on an element: one that is gone needs a
// fresh read; any other failure is passed on as it is.
func goneOr(token string, err error) error {
	if errors.Is(err, ErrGone) {
		return goneError{token}
	}
	return err
}

// goneError is a failure to act on the element token names, as it is gone
// from its window. It is ErrGone still, so the answer can say so.
type goneError struct{ token string }

// Error says the element is gone, and that a fresh read finds what is
// there now.
func (e goneError) Error() string {
	return fmt.Sprintf("element %s is gone: read the window again with read_window", e.token)
}

// Unwrap is ErrGone.
func (e goneError) Unwrap() error { return ErrGone }

// view is a window read as the agent sees it.
type view struct {
	lines []string
	items []item     // the lines as data, in the same order
	elems []*Element // the numbered elements: [N] is elems[N-1]
	paths [][]int    // where each numbered element is in the tree
	// leftOut counts the lines a cut read left out, by kind.
	leftOut [kinds]int
	// values holds, by line number from 1, the whole value of each field
	// whose line could not show it as it is (too long, or with runs of
	// spaces), so the runner can still compare it exactly. Lines whose
	// values did not fit are in valuesLeftOut.
	values        map[int]string
	valuesLeftOut []int
}

// omitted is how many lines the read left out.
func (v view) omitted() int {
	n := 0
	for _, c := range v.leftOut {
		n += c
	}
	return n
}

// leftOutText says what a cut read left out, by kind: "2 controls, 3 text
// and other elements".
func (v view) leftOutText() string {
	var parts []string
	for k, n := range v.leftOut {
		switch {
		case n == 1:
			parts = append(parts, "1 "+kindNames[k][0])
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, kindNames[k][1]))
		}
	}
	return strings.Join(parts, ", ")
}

// The kinds of line, in the order a cut read keeps them. The focused element
// comes before them all.
const (
	kindControl  = iota // buttons, links, fields, boxes, switches, tabs, menu items
	kindItem            // list, tree and table items
	kindLandmark        // headings and landmarks
	kindOther           // plain text and the rest
	kinds
)

// kindNames are each kind's name, for one line and for several.
var kindNames = [kinds][2]string{
	{"control", "controls"}, {"list or table item", "list and table items"},
	{"heading or landmark", "headings and landmarks"}, {"text or other element", "text and other elements"},
}

var (
	itemRoles     = map[string]bool{"listitem": true, "treeitem": true, "option": true}
	landmarkRoles = map[string]bool{"heading": true, "dialog": true, "alertdialog": true, "region": true, "navigation": true,
		"main": true, "banner": true, "complementary": true, "contentinfo": true, "form": true, "search": true}
)

// kindOf sorts an element for a cut read. An item with nothing of its own
// to say, like a chat's message row, goes with the text.
func kindOf(n *Element) int {
	switch {
	case itemRoles[n.Role] || ((n.Role == "row" || n.Role == "cell") && n.Press && !n.Settable):
		if strings.TrimSpace(n.Name) == "" && n.Value == "" {
			return kindOther
		}
		return kindItem
	case n.Settable || (interactive[n.Role] && n.Role != "cell"):
		return kindControl
	case landmarkRoles[n.Role]:
		return kindLandmark
	}
	return kindOther
}

// item is one line of a read as data, so a program reading the window,
// such as the runner, never parses the text. Its name and value are as the
// line shows them, on one line and cut with "…" past the line's width,
// but a value the read gives whole in its values is whole here too.
type item struct {
	// Token is the element's token, such as "s4:2", when the line is
	// numbered; set once the read has its snapshot.
	Token string `json:"token,omitempty"`
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
	ID    string `json:"id,omitempty"`
	// Label and Placeholder are other ways to find a field: the words of
	// its label, and the hint it shows when empty.
	Label       string   `json:"label,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Class       string   `json:"class,omitempty"`
	States      []string `json:"states,omitempty"`
	Depth       int      `json:"depth"`
	// Parent is the index of the item this one sits under, -1 at the top
	// and in a read with a query, which is a flat list.
	Parent int `json:"parent"`

	num int // the line's number, 0 when it has none
}

// line is one line a read can show.
type line struct {
	n        *Element
	depth    int
	parent   int   // the line it sits under, or -1 at the top
	numbered bool  // whether it gets a token
	path     []int // where it is in the tree, kept for a numbered line
}

// readTree turns a window's tree into the lines an agent reads, at most limit.
//
// With a query, the lines are a flat list of the elements whose role, name
// or value holds it. Without one, a read with more than limit lines keeps
// first what the agent acts on: the focused element, then controls, items,
// headings, and plain text last, each with the lines it sits under. With
// full, names and values are given whole rather than cut at 80 characters,
// up to maxValueBytes for the read.
func readTree(root *Element, query string, limit int, full bool) view {
	if limit <= 0 {
		limit = defaultMaxElements
	}
	q := strings.ToLower(flat(query))
	var lines []line
	if root != nil {
		for i, c := range root.Children {
			lines = walk(lines, c, 0, -1, root.Name, q, []int{i})
		}
	}
	keep := make([]bool, len(lines))
	if q != "" || len(lines) <= limit {
		for i := range keep[:min(limit, len(keep))] {
			keep[i] = true
		}
	} else {
		choose(lines, keep, limit)
	}

	v := view{items: []item{}, values: map[int]string{}, valuesLeftOut: []int{}}
	budget, whole := maxValueBytes, 0
	if full {
		whole = maxValueBytes
	}
	// at maps a line to its place among those kept. A kept line's parent
	// is always kept, as choose keeps each line with those above it.
	at := make([]int, len(lines))
	for i, l := range lines {
		if !keep[i] {
			v.leftOut[kindOf(l.n)]++
			continue
		}
		num := 0
		if l.numbered {
			v.elems, v.paths = append(v.elems, l.n), append(v.paths, l.path)
			num = len(v.elems)
		}
		width := lineWidth
		if size := len(l.n.Name) + len(l.n.Value); full && size > 0 && size <= whole {
			width, whole = MaxTextRunes, whole-size
		}
		v.lines = append(v.lines, elementLine(l.n, num, l.depth, width))
		at[i] = len(v.items)
		it := item{Role: cmp.Or(l.n.Role, "element"), Name: lineText(strings.TrimSpace(l.n.Name), width),
			Value: lineText(l.n.Value, width), ID: strings.TrimSpace(l.n.ID), Class: strings.Join(strings.Fields(l.n.Class), " "),
			Label: lineText(l.n.Label, width), Placeholder: lineText(l.n.Placeholder, width), States: l.n.States, Depth: l.depth, Parent: -1, num: num}
		if l.parent >= 0 {
			it.Parent = at[l.parent]
		}
		val := l.n.Value
		switch {
		case clip(val, width) == strconv.Quote(val): // the line shows it as it is
		case valued(l.n) && utf8.RuneCountInString(val) <= MaxTextRunes && len(val) <= budget:
			v.values[len(v.lines)] = val
			budget -= len(val)
			it.Value = val
		default:
			v.valuesLeftOut = append(v.valuesLeftOut, len(v.lines))
		}
		v.items = append(v.items, it)
	}
	return v
}

// walk adds n's line, if it gets one, and its children's lines. parent is
// the line n sits under, parentName that line's name, q the query, and
// path where n is in the tree.
func walk(lines []line, n *Element, depth, parent int, parentName, q string, path []int) []line {
	name := strings.TrimSpace(n.Name)
	numbered := isNumbered(n, name)
	shown := numbered || name != "" || n.Value != "" || (n.Role == "row" && len(n.Children) > 0)
	if repeats(n, name, parentName) {
		numbered, shown = false, false
	}
	if shown && q != "" && !queryMatches(q, n) {
		shown = false
	}
	next := depth
	if shown {
		l := line{n: n, depth: depth, parent: parent, numbered: numbered}
		if numbered {
			l.path = slices.Clone(path)
		}
		if q != "" { // a flat list
			l.depth, l.parent = 0, -1
		} else {
			next = depth + 1
		}
		lines = append(lines, l)
		parent, parentName = len(lines)-1, name
	}
	for i, c := range n.Children {
		lines = walk(lines, c, next, parent, parentName, q, append(path, i))
	}
	return lines
}

// choose marks the lines a cut read keeps, kind by kind, each with the
// lines it sits under, while they fit in limit.
func choose(lines []line, keep []bool, limit int) {
	kept := 0
	take := func(i int) {
		need := 0
		for j := i; j >= 0 && !keep[j]; j = lines[j].parent {
			need++
		}
		if kept+need > limit {
			return
		}
		for j := i; j >= 0 && !keep[j]; j = lines[j].parent {
			keep[j] = true
			kept++
		}
	}
	for i, l := range lines {
		if slices.Contains(l.n.States, "focused") {
			take(i)
		}
	}
	for k := range kinds {
		for i, l := range lines {
			if !keep[i] && kindOf(l.n) == k {
				take(i)
			}
		}
	}
}

// isNumbered reports whether an element gets a token: anything whose value
// can be set; a control, unless it is unnamed and disabled; and anything
// else with an action, if it has a name or a value to tell it by, since
// some apps give every element an action.
func isNumbered(n *Element, name string) bool {
	switch {
	case n.Settable:
		return true
	case interactive[n.Role]:
		return name != "" || n.Value != "" || !slices.Contains(n.States, "disabled")
	}
	return n.Press && (name != "" || n.Value != "")
}

// repeats reports a leaf that only says its parent's name again, like a
// button's own label: clicking the parent covers it.
func repeats(n *Element, name, parentName string) bool {
	return name != "" && name == parentName && n.Value == "" && len(n.Children) == 0 && !n.Settable && !interactive[n.Role]
}

// valued reports an element whose value a check can judge, so a read gives
// its value whole: a field that can be set or that holds text.
func valued(n *Element) bool {
	return n.Settable || n.Role == "textbox" || n.Role == "searchbox" || n.Role == "combobox"
}

// queryMatches reports whether an element's role, name, value, label or
// placeholder holds the query q, which is already lower case and flat. Each is compared flat too,
// so a name with a line break in it is found as its line shows it.
func queryMatches(q string, n *Element) bool {
	for _, s := range []string{n.Role, n.Name, n.Value, n.Label, n.Placeholder} {
		if strings.Contains(strings.ToLower(flat(s)), q) {
			return true
		}
	}
	return false
}

// flat is a text as names and queries are compared: each run of spaces,
// tabs or line breaks one space, none at either end, and invisible format
// characters dropped (Edge puts a zero-width space in its window titles).
func flat(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// elementLine writes one element as a read shows it, indented by its depth:
// `[2] textbox "Title" = "draft" #title .field (editable)`, its id and
// class written as a web page's CSS writes them; a field's label and
// placeholder come after its value, as `label "Subject"`.
func elementLine(n *Element, num, depth, width int) string {
	var b strings.Builder
	b.WriteString(strings.Repeat("  ", depth))
	if num > 0 {
		fmt.Fprintf(&b, "[%d] ", num)
	}
	role := n.Role
	if role == "" {
		role = "element"
	}
	b.WriteString(role)
	if name := strings.TrimSpace(n.Name); name != "" {
		b.WriteString(" " + clip(name, width))
	}
	if n.Value != "" {
		b.WriteString(" = " + clip(n.Value, width))
	}
	if label := strings.TrimSpace(n.Label); label != "" {
		b.WriteString(" label " + clip(label, width))
	}
	if hint := strings.TrimSpace(n.Placeholder); hint != "" {
		b.WriteString(" placeholder " + clip(hint, width))
	}
	if id := strings.TrimSpace(n.ID); id != "" {
		b.WriteString(" #" + lineText(id, width))
	}
	if classes := strings.Fields(n.Class); len(classes) > 0 {
		b.WriteString(" ." + lineText(strings.Join(classes, "."), classWidth))
	}
	if len(n.States) > 0 {
		b.WriteString(" (" + strings.Join(n.States, ", ") + ")")
	}
	return b.String()
}

// clip writes s in quotes on one line, cut to width characters with "…" when
// longer, so one long name cannot crowd out the rest of an answer.
func clip(s string, width int) string {
	return strconv.Quote(lineText(s, width))
}

// clipExact is s quoted with its spaces and line breaks as they are, cut
// to width characters with "…" when longer: what a field was given or
// holds, where a space at its end matters ("Hello there, its QA ").
func clipExact(s string, width int) string {
	if r := []rune(s); len(r) > width {
		s = string(r[:width]) + "…"
	}
	return strconv.Quote(s)
}

// lineText is s as a line shows it, without the quotes: each run of spaces
// one space, cut to width characters with "…" when longer.
func lineText(s string, width int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > width {
		s = string([]rune(s)[:width]) + "…"
	}
	return s
}

// count says "1 element" or "3 elements".
func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// labelled are the roles of what a label is written beside: a field, or
// a box to tick.
var labelled = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "spinbutton": true,
	"checkbox": true, "radio": true, "switch": true, "slider": true}

// fillLabels gives each field under root with no name of its own and no
// label from its reader the words of the text just before it, in the
// order the window shows them, with no control between the two: where a
// label is written for such a field. A named field takes none, as the
// text before it is as often a status line ("not submitted") that
// changes with the screen; so does an element skip takes, as a page's,
// whose extension reads its label itself.
func fillLabels(root *Element, skip func(ref any) bool) {
	last := ""
	each(root, func(e *Element, up []*Element) {
		name := strings.TrimSpace(e.Name)
		switch {
		case slices.ContainsFunc(up, func(a *Element) bool { return interactive[a.Role] }):
			// A control's own words, as a button's, are no field's label.
		case (e.Role == "text" || e.Role == "label") && name != "" && len(e.Children) == 0:
			last = name
		case labelled[e.Role]:
			if e.Label == "" && name == "" && !skip(e.Ref) {
				e.Label = last
			}
			last = ""
		case isNumbered(e, name):
			last = ""
		}
	})
}
