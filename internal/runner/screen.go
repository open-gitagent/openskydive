// Finding a step's target on the screen as a person would: its window by
// its title or its app, then its element by role and name, within the row
// that shows the row's texts, the nth of several.

package runner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

var (
	// rowRoles are the roles of a row of a table, a list or a tree.
	rowRoles = map[string]bool{"row": true, "listitem": true, "treeitem": true}
	// fieldRoles are the roles of elements a person types in.
	fieldRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "spinbutton": true}
)

// spot is where a target is on the screen: its window, and its element
// when the target names one.
type spot struct {
	win window
	el  *item
	// by is the other way the element was found when its role and name
	// found none or several, one of protocol's Way words; "" otherwise.
	by string
}

// locate finds target t among the windows ws, front to back, and, when it
// names an element, that element in a fresh read of its window. The read
// is asked for t's own texts; the guard puts in the value of each
// reference among them.
func (p *player) locate(ctx context.Context, ws []window, t workflows.Target) (spot, error) {
	w, err := p.findWindow(ctx, ws, t)
	if err != nil {
		return p.retitled(ctx, ws, t, err)
	}
	return p.locateIn(ctx, w, t)
}

// retitled finds target t's element in the one window of its app that
// holds it, when lost says no window's title holds t's window text: an app
// may title its window by what it shows, as Notepad's "Untitled - Notepad"
// becomes "*Edge line one - Notepad" once a line is typed. The step says
// so. With no such window, or several, lost stays the step's error, as
// which of several is meant cannot be told. A target that names its site
// is looked for only in windows whose page is on it.
func (p *player) retitled(ctx context.Context, ws []window, t workflows.Target, lost error) (spot, error) {
	var m *miss
	if !errors.As(lost, &m) || !m.lost || m.tab != nil || t.Window == "" || t.App == "" || t.Role == "" && t.Name == "" {
		return spot{}, lost
	}
	app := p.d.Scrub(t.App)
	var found []spot
	for _, w := range ws {
		if !holds(w.App, app) || p.before[w.ID] && p.made[w.App] || t.Site != "" && siteShown(w) != t.Site {
			continue
		}
		if at, err := p.locateIn(ctx, w, t); err == nil {
			found = append(found, at)
		}
	}
	if len(found) != 1 {
		return spot{}, lost
	}
	said := fmt.Sprintf("found in window %q, as its title changed", found[0].win.Title)
	if !strings.Contains(p.note, said) {
		p.note = strings.TrimPrefix(p.note+"; "+said, "; ")
	}
	return found[0], nil
}

// locateIn finds target t's element in window w, in a fresh read of it; a
// target that names none is the window.
func (p *player) locateIn(ctx context.Context, w window, t workflows.Target) (spot, error) {
	if t.Role == "" && t.Name == "" {
		return spot{win: w}, nil
	}
	r, err := p.read(ctx, w, queryOf(t))
	if err != nil {
		return spot{win: w}, err
	}
	want := p.scrubbed(t)
	el, err := pick(r, want, w)
	var lost *miss
	if errors.As(err, &lost) && lost.lost && r.Omitted > 0 {
		// The read stopped at the driver's usual limit, as on a long page
		// of documentation, and may have left the element out: the window
		// is read once more, as whole as a page's reader gives it.
		if all, rerr := p.readUpTo(ctx, w, queryOf(t), wholeRead); rerr == nil {
			r = all
			el, err = pick(r, want, w)
		}
	}
	if inList(t) && !p.readOnly && (errors.As(err, &lost) && lost.lost || err == nil && slices.Contains(el.States, "offscreen")) {
		// A row a list keeps out of the page, or out of its view, until it
		// is scrolled to, as a virtualized list does.
		if found, ok := p.scrollTo(ctx, w, want, r, el); ok {
			return spot{win: w, el: found}, nil
		}
	}
	if err == nil || !otherWays(t) {
		return spot{win: w, el: el}, err
	}
	// Its role and name found none, or several: the other ways it may be
	// found by are tried on the whole window, and only when none finds
	// exactly one is the step's element lost.
	var m *miss
	var sv *several
	if !(errors.As(err, &m) && m.lost) && !errors.As(err, &sv) {
		return spot{win: w}, err
	}
	whole := r
	if queryOf(t) != "" {
		var rerr error
		if whole, rerr = p.read(ctx, w, ""); rerr != nil {
			return spot{win: w}, err
		}
	}
	if el, by := another(whole, want); el != nil {
		return spot{win: w, el: el, by: by}, nil
	}
	return spot{win: w}, err
}

// inList reports whether target t is a row of a list, a table or a tree,
// or in one, which the list may show only once scrolled to.
func inList(t workflows.Target) bool {
	return len(t.Row) > 0 || listRoles[t.Role]
}

// listRoles are the roles of a list's rows as a read gives them: a table's,
// a list's, a tree's, a list box's options.
var listRoles = map[string]bool{"row": true, "listitem": true, "treeitem": true, "option": true}

// maxScrolls is the most notches of the wheel a step turns a list by each
// way, looking for its row.
const maxScrolls = 300

// scrollTo finds target t's element in a list that keeps only the rows in
// its view in the page, or shows them only there (a virtualized list), as
// a person scrolls to a row: it turns the wheel a notch at a time over a
// row of the list in its view, reading the window after each, until the
// element shows in the list's view (not offscreen), down to the list's
// end, where a notch changes no row it shows, then up to its start. Up
// first when the element is in the page above the list's view (was, as
// read r found it; a read kept to the target's name is read whole first).
// ok is false when the element never shows.
func (p *player) scrollTo(ctx context.Context, w window, t workflows.Target, r *reading, was *item) (*item, bool) {
	if queryOf(t) != "" {
		// A read kept to the target's name shows none of its list's rows.
		whole, err := p.read(ctx, w, "")
		if err != nil {
			return nil, false
		}
		r, was = whole, nil
	}
	ways := []string{"down", "up"}
	for i := range r.Items {
		if &r.Items[i] == was && i < rowInView(r) {
			ways = []string{"up", "down"}
		}
	}
	for _, way := range ways {
		shown := rowsInView(r)
		for range maxScrolls {
			anchor := rowInView(r)
			if anchor < 0 {
				return nil, false
			}
			if p.act(ctx, w, "scroll_view", map[string]any{"element_token": r.Items[anchor].Token, "direction": way, "amount": 1}) != nil {
				return nil, false
			}
			again, err := p.read(ctx, w, "")
			if err != nil {
				return nil, false
			}
			if el, err := pick(again, t, w); err == nil && !slices.Contains(el.States, "offscreen") {
				return el, true
			}
			r = again
			now := rowsInView(r)
			if now == shown {
				break // the list's end: the wheel moves it no more
			}
			shown = now
		}
	}
	return nil, false
}

// rowInView is the index in read r of the middle one of the rows of a list
// in the list's view that can be acted on, the wheel's place to turn; of
// the list one of whose rows is out of its view, else of the one with the
// most rows. It is -1 when the read shows no list's rows.
func rowInView(r *reading) int {
	lists := map[int][]int{}
	scrolled := -2
	for i, it := range r.Items {
		if !listRoles[it.Role] {
			continue
		}
		if slices.Contains(it.States, "offscreen") {
			scrolled = it.Parent
			continue
		}
		if it.Token != "" {
			lists[it.Parent] = append(lists[it.Parent], i)
		}
	}
	rows := lists[scrolled]
	if rows == nil {
		for _, l := range lists {
			if len(l) > len(rows) {
				rows = l
			}
		}
	}
	if len(rows) == 0 {
		return -1
	}
	return rows[len(rows)/2]
}

// rowsInView is the names of the rows in their list's view that read r
// shows, as one text: the same after a notch of the wheel when the list
// moved no more.
func rowsInView(r *reading) string {
	var names []string
	for _, it := range r.Items {
		if listRoles[it.Role] && !slices.Contains(it.States, "offscreen") {
			names = append(names, it.Name)
		}
	}
	return strings.Join(names, "\n")
}

// otherWays reports whether target t names another way to find its
// element than its role and name, and no nth, which picks among those.
func otherWays(t workflows.Target) bool {
	return t.Nth == 0 && (t.ID != "" || t.Label != "" || t.Placeholder != "" || t.Text != "" || len(t.Near) > 0)
}

// nearSpan is how many lines of a read, either side of an element, count
// as near it.
const nearSpan = 4

// another finds target t's element in read r by the first of its other
// ways that finds exactly one element, in the row t names if any: its id
// alone, then, among elements of its role, its label, its placeholder,
// its own words, and the words of what is near it, every one of which
// must be within nearSpan lines. It gives the way with it, nil when none
// finds exactly one. A way holding a mark for a value hidden as a secret
// (protocol.Hidden), or for a masked token, is no way: it would match
// whatever else was hidden.
func another(r *reading, t workflows.Target) (*item, string) {
	in, err := inRow(r.Items, t)
	if err != nil {
		return nil, ""
	}
	role := func(it item) bool { return t.Role == "" || sameRole(it.Role, t.Role) }
	usable := func(text string) bool {
		return text != "" && !strings.Contains(text, protocol.Hidden) && !strings.Contains(text, "⟪token⟫")
	}
	near := slices.DeleteFunc(slices.Clone(t.Near), func(text string) bool { return !usable(text) })
	ways := []struct {
		by   string
		use  bool
		fits func(i int) bool
	}{
		// An id alone never finds a control of another role, or named
		// otherwise: an app may give a renamed button the id of the one it
		// replaced, a Log In become Log Out. One with no name of its own
		// is no other control.
		{protocol.WayID, usable(t.ID), func(i int) bool {
			it := r.Items[i]
			return it.ID == t.ID && role(it) && (t.Name == "" || it.Name == "" || sameName(it.Name, t.Name))
		}},
		{protocol.WayLabel, usable(t.Label), func(i int) bool { return role(r.Items[i]) && sameName(r.Items[i].Label, t.Label) }},
		{protocol.WayPlaceholder, usable(t.Placeholder), func(i int) bool {
			return role(r.Items[i]) && sameName(r.Items[i].Placeholder, t.Placeholder)
		}},
		{protocol.WayText, usable(t.Text), func(i int) bool { return role(r.Items[i]) && sameName(r.Items[i].Text, t.Text) }},
		{protocol.WayNear, len(near) > 0, func(i int) bool {
			around := r.Items[max(0, i-nearSpan):min(len(r.Items), i+nearSpan+1)]
			return role(r.Items[i]) && !slices.ContainsFunc(near, func(text string) bool {
				return !slices.ContainsFunc(around, func(it item) bool { return sameName(it.Name, text) || sameName(it.Label, text) })
			})
		}},
	}
	for _, way := range ways {
		if !way.use {
			continue
		}
		found := slices.DeleteFunc(slices.Clone(in), func(i int) bool { return !way.fits(i) })
		if len(found) == 1 {
			return &r.Items[found[0]], way.by
		}
	}
	return nil, ""
}

// scrubbed returns target t with each of its texts as a result would show
// it (Driver.Scrub), to compare with what a read gave. It is called after
// that read, as the guard finds some values only as it reads them.
func (p *player) scrubbed(t workflows.Target) workflows.Target {
	t.Row, t.In = slices.Clone(t.Row), slices.Clone(t.In)
	t.Near = slices.Clone(t.Near)
	for _, text := range []*string{&t.Window, &t.App, &t.Role, &t.Name, &t.ID, &t.Label, &t.Placeholder, &t.Text} {
		*text = p.d.Scrub(*text)
	}
	for i := range t.Near {
		t.Near[i] = p.d.Scrub(t.Near[i])
	}
	for i := range t.Row {
		t.Row[i] = p.d.Scrub(t.Row[i])
	}
	for i := range t.In {
		t.In[i].Name = p.d.Scrub(t.In[i].Name)
	}
	if t.Via != nil {
		via := p.scrubbed(*t.Via)
		t.Via = &via
	}
	return t
}

// actionable locates an element a step acts on: one with a token, and not
// disabled, as a form often enables its button only once it is filled.
func (p *player) actionable(ctx context.Context, ws []window, t workflows.Target) (spot, error) {
	at, err := p.locate(ctx, ws, t)
	switch {
	case err != nil:
		return at, err
	case at.el.Token == "":
		return at, fmt.Errorf("%s is nothing a person can act on", describe(at))
	case !ready(*at.el):
		return at, &miss{why: describe(at) + " is disabled or busy"}
	}
	return at, nil
}

// check finds a check's element and judges it: the value it holds (a
// progress bar's, once reached) and whether it is checked, each when the
// check gives it. A value is compared
// as the driver's expect compares it (protocol.SameValue: spaces and line
// breaks as a person reads them), so a check the runner passes, the driver
// passes too; and in the form a result
// shows it, once the read has shown the field, as a field's label may make
// the guard take its value for sensitive.
func (p *player) check(ctx context.Context, ws []window, c workflows.Check) (spot, error) {
	at, err := p.locate(ctx, ws, c.Target)
	var m *miss
	if errors.As(err, &m) && m.lost {
		// A check whose element is not there does not hold: it is never a
		// target to hand to the agent, and an after check is read once the
		// step has acted, when handing it over would act twice.
		return at, &miss{why: m.why}
	}
	if err != nil {
		return at, err
	}
	want := ""
	if c.Value != nil {
		want = p.d.Scrub(*c.Value)
	}
	checked := slices.Contains(at.el.States, "checked")
	switch {
	case c.Value != nil && !protocol.SameValue(at.el.Value, want) && !reached(*at.el, want):
		return at, &miss{why: fmt.Sprintf("%s holds %q, not %q", describe(at), at.el.Value, want)}
	case c.Checked != nil && checked && !*c.Checked:
		return at, &miss{why: describe(at) + " is checked"}
	case c.Checked != nil && !checked && *c.Checked:
		return at, &miss{why: describe(at) + " is not checked"}
	}
	return at, nil
}

// progressRoles are the roles of an element whose value shows how far a
// task has come, which only grows while the task runs.
var progressRoles = map[string]bool{"progressbar": true, "meter": true}

// reached reports whether el, a progress bar, has reached the number want:
// its value is that number or more. A bar may move past a value between
// two reads, so the value a person waited for is held once reached.
func reached(el item, want string) bool {
	if !progressRoles[el.Role] {
		return false
	}
	now, ok := number(el.Value)
	goal, okGoal := number(want)
	return ok && okGoal && now >= goal
}

// pickWindow is the window whose title holds the target's window text and
// whose app's name holds its app text, as a person reads them, and each as
// a result shows it: a sealed PIN 2026 shows a window titled "Report 2026"
// as "Report ⟪pin⟫".
//
// Of several that match, it is the front one made during the session, as
// the window an open step opened, rather than one left open from before it
// (a browser window still showing the recording's end). A window open
// before the session is taken only when no other matches, and the step
// says so, once for each window; never once an open step has made a
// window of its own in that app (p.made), as a browser window from before
// shows an old page, not the one opened. But when the last action was in a
// window that matches, it is that one, as a person carries on in the
// window they were working in even when another alike has come to the
// front.
//
// When no window matches but a tab of a browser window does, as a page
// behind the tab in front, the miss names that tab (findWindow brings it
// to the front).
//
// A target that names its page's site, as a recording's set of a sealed
// value does, is played only in a window whose page is on that site, and
// is not played when several are (onSite): a page of another site titled
// alike, as a "Sign in" page anywhere, would get the value.
func (p *player) pickWindow(ws []window, t workflows.Target) (window, error) {
	t.Window, t.App = p.d.Scrub(t.Window), p.d.Scrub(t.App)
	matches := slices.DeleteFunc(slices.Clone(ws), func(w window) bool {
		return !holds(w.Title, t.Window) || !holds(w.App, t.App) || p.before[w.ID] && p.made[w.App]
	})
	if len(matches) > 0 && t.Site != "" {
		return onSite(matches, t)
	}
	if len(matches) > 0 {
		pick := matches[0]
		if i := slices.IndexFunc(matches, func(w window) bool { return p.before != nil && !p.before[w.ID] }); i >= 0 {
			pick = matches[i]
		}
		if i := slices.IndexFunc(matches, func(w window) bool { return w.ID == p.lastWindow }); i >= 0 {
			pick = matches[i]
		}
		if p.before[pick.ID] && !p.told[pick.ID] {
			if p.told == nil {
				p.told = map[int64]bool{}
			}
			p.told[pick.ID] = true
			p.note = fmt.Sprintf("played in window %q, which was open before the session started", pick.Title)
		}
		return pick, nil
	}
	what := "whose title has " + strconv.Quote(t.Window)
	switch {
	case t.Window == "":
		what = "of the app " + strconv.Quote(t.App)
	case t.App != "":
		what += " in the app " + strconv.Quote(t.App)
	}
	for _, w := range ws {
		if !holds(w.App, t.App) || t.Window == "" {
			continue
		}
		for _, tb := range w.Tabs {
			if !tb.Active && holds(tb.Title, t.Window) && (t.Site == "" || workflows.SiteOf(tb.Address) == t.Site) {
				return window{}, &miss{why: fmt.Sprintf("no window %s in front: a tab behind window %q shows it", what, w.Title),
					lost: true, tab: &tabIn{w, tb}}
			}
		}
	}
	if len(ws) == 0 {
		return window{}, &miss{why: "no window " + what + ": none is open", lost: true}
	}
	var open []string
	for _, w := range ws[:min(len(ws), 5)] {
		open = append(open, strconv.Quote(w.Title))
	}
	if len(ws) > 5 {
		open = append(open, "…")
	}
	return window{}, &miss{why: fmt.Sprintf("no window %s (open: %s)", what, strings.Join(open, ", ")), lost: true}
}

// onSite is the one window of matches, each titled as target t wants,
// whose page is on t's site. Of several, none is picked by which is in
// front: a page of the same site in two windows cannot be told apart, and
// the step goes no further. A window whose browser gives no page address,
// as one the extension does not answer for, cannot be checked and is
// never taken.
func onSite(matches []window, t workflows.Target) (window, error) {
	on := slices.DeleteFunc(slices.Clone(matches), func(w window) bool { return siteShown(w) != t.Site })
	switch {
	case len(on) == 1:
		return on[0], nil
	case len(on) > 1:
		return window{}, &miss{why: fmt.Sprintf("%d windows titled %q show a page of %s: close all but one, as which is meant cannot be told", len(on), t.Window, t.Site)}
	}
	if i := slices.IndexFunc(matches, func(w window) bool { return siteShown(w) != "" }); i >= 0 {
		return window{}, &miss{why: fmt.Sprintf("window %q shows a page of %s, not of %s", matches[i].Title, siteShown(matches[i]), t.Site)}
	}
	return window{}, &miss{why: fmt.Sprintf("window %q gives no page address, so its site cannot be checked: the browser's extension must answer for it", matches[0].Title)}
}

// siteShown is the site of the page window w's tab in front shows; "" for
// a window with no tabs listed, as one of no browser or one the extension
// does not answer for.
func siteShown(w window) string {
	for _, tb := range w.Tabs {
		if tb.Active {
			return workflows.SiteOf(tb.Address)
		}
	}
	return ""
}

// tabIn is a tab of a browser window, as a miss names one that shows a
// step's page behind the tab in front.
type tabIn struct {
	win window
	tab tab
}

// findWindow is pickWindow, bringing a tab that shows the target's page
// to the front (show_tab) when no window's title does: a browser window is
// titled by its tab in front, which a person may have changed. A player
// that only looks brings none.
func (p *player) findWindow(ctx context.Context, ws []window, t workflows.Target) (window, error) {
	w, err := p.pickWindow(ws, t)
	var m *miss
	if !errors.As(err, &m) || m.tab == nil || p.readOnly {
		return w, err
	}
	in := m.tab.win
	if err := p.act(ctx, in, "show_tab", map[string]any{"window_id": in.ID, "tab_id": m.tab.tab.ID}); err != nil {
		return window{}, err
	}
	return window{ID: in.ID, App: in.App, Title: m.tab.tab.Title}, nil
}

// queryOf is what a read of a target's window keeps to: the target's
// name, or its role when it names none. A target in a row or in
// containers is read whole, as only the window's tree says where each
// element sits.
func queryOf(t workflows.Target) string {
	switch {
	case len(t.Row) > 0 || len(t.In) > 0:
		return ""
	case t.Name != "":
		return t.Name
	}
	return t.Role
}

// pick is the one element of a read that a target names: of its role and
// name, within the row that shows every one of its row texts, of those the
// ones with its id when any has it, and the nth of them when it gives nth.
// Among several alike fields, the one with the focus wins, as that is
// where a person types. The target's texts are in the form the read shows
// them (scrubbed).
func pick(r *reading, t workflows.Target, w window) (*item, error) {
	in, err := inRow(r.Items, t)
	if err != nil {
		return nil, err
	}
	var match []*item
	for _, i := range in {
		if names(r.Items[i], t) && within(r.Items, i, t.In) {
			match = append(match, &r.Items[i])
		}
	}
	if withID := slices.DeleteFunc(slices.Clone(match), func(it *item) bool { return t.ID == "" || it.ID != t.ID }); len(withID) > 0 {
		match = withID
	}
	what := targetText(t, w)
	switch {
	case t.Nth > 0 && t.Nth <= len(match):
		return match[t.Nth-1], nil
	case t.Nth > 0:
		return nil, &miss{why: fmt.Sprintf("no %s number %d: %d match", what, t.Nth, len(match)), lost: true}
	case len(match) == 1:
		return match[0], nil
	case len(match) == 0 && r.Omitted > 0:
		return nil, &miss{why: fmt.Sprintf("no %s (the read left %d out)", what, r.Omitted), lost: true}
	case len(match) == 0:
		return nil, &miss{why: "no " + what, lost: true}
	}
	focused := slices.DeleteFunc(slices.Clone(match), func(it *item) bool {
		return !field(*it) || !slices.Contains(it.States, "focused")
	})
	if len(focused) == 1 {
		return focused[0], nil
	}
	return nil, &several{fmt.Sprintf("%d elements are %s: give nth to choose one", len(match), what)}
}

// several is a target that more than one element matches: a step that
// acts must name one, but for an if, what it looks for shows.
type several struct{ why string }

// Error says how many match, and how to choose one.
func (s *several) Error() string { return s.why }

// inRow gives the indexes of the items a target may be among: all of them
// when it names no row, else those in a row that shows every one of its
// row texts. Two such rows that each hold an element the target names are
// an error: the step cannot tell which row is the one it means.
func inRow(items []item, t workflows.Target) ([]int, error) {
	var in []int
	if len(t.Row) == 0 {
		for i := range items {
			in = append(in, i)
		}
		return in, nil
	}
	rows := map[int]bool{}
	for i := range items {
		r := rowOf(items, i)
		if r < 0 || !rowShows(items, r, t.Row) {
			continue
		}
		in = append(in, i)
		if names(items[i], t) {
			rows[r] = true
		}
	}
	if len(rows) > 1 {
		return nil, &several{fmt.Sprintf("%d rows show %s: the step cannot tell which one it means", len(rows), quoted(t.Row))}
	}
	return in, nil
}

// rowOf is the index of the row item i sits in, itself when it is one, or
// -1. A row directly in a row is part of it, as Windows reads a web
// table's cells as rows.
func rowOf(items []item, i int) int {
	at := -1
	for j := i; j >= 0; j = items[j].Parent {
		switch role := items[j].Role; {
		case rowRoles[role] && (at < 0 || role == "row" && items[at].Role == "row"):
			at = j
		case at >= 0:
			return at
		}
	}
	return at
}

// rowShows reports whether the row at index r shows every one of texts,
// as the name or the value of the row or of an element within it.
func rowShows(items []item, r int, texts []string) bool {
	end := r + 1
	for end < len(items) && items[end].Depth > items[r].Depth {
		end++
	}
	for _, text := range texts {
		if !slices.ContainsFunc(items[r:end], func(it item) bool { return sameName(it.Name, text) || sameName(it.Value, text) }) {
			return false
		}
	}
	return true
}

// within reports whether item i sits in each of the containers in,
// outermost first, as the read's tree says: each is one of its ancestors,
// each further in than the one before.
func within(items []item, i int, in []workflows.Container) bool {
	k := len(in) - 1
	for j := items[i].Parent; j >= 0 && k >= 0; j = items[j].Parent {
		c := in[k]
		if (c.Role == "" || alike(items[j].Role, c.Role)) && (c.Name == "" || sameName(items[j].Name, c.Name)) {
			k--
		}
	}
	return k < 0
}

// containerKinds are the container roles that name one kind of part, as
// accessibility and a page's own read name it otherwise: a popup a window
// or a dialog, a labelled part a group, a region or a form.
var containerKinds = map[string]string{"window": "window", "dialog": "window", "alertdialog": "window",
	"group": "group", "region": "group", "form": "group"}

// alike reports whether a container of role a is one of role b: the same
// role, or one kind of part.
func alike(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	ka, kb := containerKinds[strings.ToLower(a)], containerKinds[strings.ToLower(b)]
	return ka != "" && ka == kb
}

// names reports whether an item is of the target's role, when it gives
// one, and is the element the target names: by its name; with no name, by
// its id, which pick then keeps to; with neither, by its label, else its
// placeholder, else its own words, as a target written to be found that
// way; with none of these, by its role alone.
func names(it item, t workflows.Target) bool {
	if t.Role != "" && !sameRole(it.Role, t.Role) {
		return false
	}
	switch {
	case t.Name != "":
		return sameName(it.Name, t.Name) || listRoles[it.Role] && sameName(positionless(it.Name), t.Name)
	case t.ID != "":
		return true
	case t.Label != "":
		return sameName(it.Label, t.Label)
	case t.Placeholder != "":
		return sameName(it.Placeholder, t.Placeholder)
	case t.Text != "":
		return sameName(it.Text, t.Text)
	}
	return true
}

// place finds a row's place in its list among its words, as "408 of
// 1000", which a virtualized list shows on each row.
var place = regexp.MustCompile(`(^|\s)\d+ of \d+(\s|$)`)

// positionless is a row's name without its place in its list ("408 of
// 1000"): the place changes with the list, the row's words do not. A
// recording names a row so (recordings' positionless); a run finds a row
// named with its place by it.
func positionless(name string) string {
	return strings.Join(strings.Fields(place.ReplaceAllString(name, " ")), " ")
}

// textRoles are the roles of words a person reads, as the two readers name
// them: a page's own read names a heading so, where accessibility gives it
// as text.
var textRoles = map[string]bool{"text": true, "heading": true}

// cellRoles are the roles of a table's cell, as one reader or another
// names it: a grid's, or a plain table's.
var cellRoles = map[string]bool{"cell": true, "gridcell": true}

// sameRole reports whether an element of role a is one a target of role
// b names: the same role, both words a person reads, both a table's cell,
// so a step recorded through one reader plays through the other, or a
// search box and a combo box, as a search box a page turns into a combo
// box with suggestions only once it is entered.
func sameRole(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || textRoles[a] && textRoles[b] || cellRoles[a] && cellRoles[b] || searchRoles[a] && searchRoles[b]
}

// searchRoles are the roles a search box reads as, before and after its
// page gives it suggestions. A plain text box is not one: a page's other
// boxes, as a docs site's header search buttons, would be taken for it.
var searchRoles = map[string]bool{"searchbox": true, "combobox": true}

// field reports whether an item is one a person types in.
func field(it item) bool {
	return fieldRoles[it.Role] || slices.Contains(it.States, "editable")
}

// sameName reports whether a name as a read shows it is the name a step
// gives, as a person reads them: case, runs of spaces and invisible format
// characters aside. A name the read cut ends in "…", and stands for any
// name it starts; a name that is "…" alone, as a browse button's often is,
// stands for itself only.
func sameName(shown, want string) bool {
	shown, want = fold(shown), fold(want)
	if shown == want {
		return true
	}
	start, cut := strings.CutSuffix(shown, "…")
	return cut && start != "" && strings.HasPrefix(want, start)
}

// holds reports whether text holds part, as a person reads them. Any text
// holds "".
func holds(text, part string) bool {
	return strings.Contains(fold(text), fold(part))
}

// fold is a text as names are compared: lower case, each run of spaces one
// space, none at either end, and invisible format characters dropped (a
// browser may put a zero-width space in its window titles).
func fold(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// describe names an element a step found, for a message: `button "Submit"
// in window "New Bank Account"`.
func describe(at spot) string {
	s := at.el.Role
	if at.el.Name != "" {
		s += " " + strconv.Quote(at.el.Name)
	}
	return s + " in window " + strconv.Quote(at.win.Title)
}

// targetText names a target as a step gives it, for a message: `cell
// "Sort Code" in a row showing "Harbor", "Leeds" in window "New Bank
// Account"`.
func targetText(t workflows.Target, w window) string {
	s := t.Role
	if s == "" {
		s = "element"
	}
	if t.Name != "" {
		s += " " + strconv.Quote(t.Name)
	}
	if len(t.Row) > 0 {
		s += " in a row showing " + quoted(t.Row)
	}
	for _, c := range slices.Backward(t.In) {
		s += " in " + strings.TrimSpace(c.Role+" "+quoteIf(c.Name))
	}
	return s + " in window " + strconv.Quote(w.Title)
}

// quoteIf is text in quotes, or "" when it is blank.
func quoteIf(text string) string {
	if text == "" {
		return ""
	}
	return strconv.Quote(text)
}

// quoted writes texts in quotes, a comma apart.
func quoted(texts []string) string {
	q := make([]string, len(texts))
	for i, s := range texts {
		q[i] = strconv.Quote(s)
	}
	return strings.Join(q, ", ")
}

// seen is what the window the run was in shows now, as step s fails
// there: the window it last acted in while that is open, as the front one
// may be another's (a taskbar always is, on Windows); else the window s
// names, by its title and app; else the front one. Its title, then its
// elements a line each, indented as they sit, at most seenLines, each
// value the guard holds as its reference, as every read comes back. It is
// "" when the screen cannot be read in seenTimeout. An excel step's is its
// workbook's sheet instead (seenBook).
func (p *player) seen(ctx context.Context, s *workflows.Step) string {
	ctx, cancel := context.WithTimeout(ctx, seenTimeout)
	defer cancel()
	if s.Excel != nil {
		return p.seenBook(ctx, s.Excel)
	}
	ws, err := p.windows(ctx)
	if err != nil || len(ws) == 0 {
		return ""
	}
	in := ws[0]
	t := targetOf(s)
	named := func(w window) bool {
		return t.Window != "" && strings.Contains(strings.ToLower(w.Title), strings.ToLower(t.Window)) &&
			(t.App == "" || strings.EqualFold(w.App, t.App))
	}
	if i := slices.IndexFunc(ws, func(w window) bool { return w.ID == p.lastWindow }); i >= 0 {
		in = ws[i]
	} else if i := slices.IndexFunc(ws, named); i >= 0 {
		in = ws[i]
	}
	r, err := p.read(ctx, in, "")
	if err != nil {
		return ""
	}
	lines := []string{"window " + strconv.Quote(in.Title)}
	for _, it := range r.Items {
		if len(lines) == seenLines {
			lines = append(lines, fmt.Sprintf("… and %d more", len(r.Items)+r.Omitted-seenLines+1))
			break
		}
		line := strings.Repeat("  ", it.Depth+1) + it.Role + " " + strconv.Quote(it.Name)
		if it.Value != "" {
			line += " = " + strconv.Quote(it.Value)
		}
		if len(it.States) > 0 {
			line += " (" + strings.Join(it.States, ", ") + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
