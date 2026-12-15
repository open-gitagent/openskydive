// The tools that find and manage windows, and a browser's tabs.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// windowWait is how long manage_window waits for the system to show
	// what it did: window managers act a moment after they are asked.
	windowWait = 2 * time.Second
	// goneAfter is how long a window must be missing from the list to count
	// as closed.
	goneAfter = 600 * time.Millisecond
	// maxTabs is the most tabs a listing shows.
	maxTabs = 100
)

// windowActions are manage_window's actions.
var windowActions = []string{"focus", "minimize", "maximize", "restore", "move", "resize", "close", "tabs", "activate_tab"}

// windowArgs are manage_window's arguments.
type windowArgs struct {
	checkArgs
	WindowID int64  `json:"window_id"`
	Action   string `json:"action"`
	X        *int   `json:"x"`
	Y        *int   `json:"y"`
	Width    *int   `json:"width"`
	Height   *int   `json:"height"`
	Title    string `json:"title"`
}

// check says what an action's arguments lack, or hold that it does not
// take: move takes x and y, resize takes width and height, activate_tab
// takes title.
func (a windowArgs) check() error {
	if a.WindowID == 0 {
		return errors.New("window_id required: find_windows lists each window's")
	}
	if !slices.Contains(windowActions, a.Action) {
		return fmt.Errorf("action %q: use %s", a.Action, strings.Join(windowActions, ", "))
	}
	given := map[string]bool{"x": a.X != nil, "y": a.Y != nil, "width": a.Width != nil, "height": a.Height != nil, "title": a.Title != ""}
	takes := map[string][]string{"move": {"x", "y"}, "resize": {"width", "height"}, "activate_tab": {"title"}}[a.Action]
	owner := map[string]string{"x": "move", "y": "move", "width": "resize", "height": "resize", "title": "activate_tab"}
	for _, name := range []string{"x", "y", "width", "height", "title"} {
		switch {
		case slices.Contains(takes, name) && !given[name]:
			return fmt.Errorf("%s takes %s", a.Action, strings.Join(takes, " and "))
		case !slices.Contains(takes, name) && given[name]:
			return fmt.Errorf("%s is for %s, not %s", name, owner[name], a.Action)
		}
	}
	return nil
}

// manageWindow runs one action on one window. The window actions go to the
// backend, then the driver reads the windows until they show it done, and
// says where the window is as the system shows it. tabs and activate_tab
// work on a browser's tabs.
func (d *Driver) manageWindow(ctx context.Context, args json.RawMessage) (*result, error) {
	var a windowArgs
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if err := a.check(); err != nil {
		return nil, err
	}
	w, err := d.window(ctx, a.WindowID, 0)
	if err != nil {
		return nil, err
	}
	if a.Action == "tabs" {
		return d.tabs(ctx, w)
	}
	what := ""
	if a.Action == "close" {
		what = fmt.Sprintf("closing window %d %s, which may save or discard what it holds,", w.ID, clip(w.Title, lineWidth))
	}
	k, err := d.check(ctx, a.checkArgs, what, &w)
	if err != nil {
		return nil, err
	}
	switch a.Action {
	case "activate_tab":
		r, err := d.activateTab(ctx, w, a.Title)
		if err != nil {
			return k.failed(routePointer, err)
		}
		return k.wrap(r), nil
	case "focus":
		if err := d.front(ctx, &w); err != nil {
			return k.failed(routeAccessibility, err)
		}
		return k.wrap(acted(fmt.Sprintf("window %d %s is in front", w.ID, clip(w.Title, lineWidth)), routeAccessibility)), nil
	}

	var place Rect
	if a.Action == "move" || a.Action == "resize" {
		if w.Minimized {
			return nil, fmt.Errorf("window %d is minimised: restore it first", w.ID)
		}
		screen, err := d.backend.Screen(ctx)
		if err != nil {
			return nil, fmt.Errorf("read the screen's size: %w", err)
		}
		place = w.Bounds
		if a.Action == "move" {
			place.X, place.Y = *a.X, *a.Y
		} else {
			place.W, place.H = *a.Width, *a.Height
		}
		if err := fits(place, screen, a.Action); err != nil {
			return nil, err
		}
	}
	switch a.Action {
	case "close":
		err = d.backend.CloseWindow(ctx, w)
	case "move", "resize":
		err = d.backend.PlaceWindow(ctx, w, place)
	default:
		err = d.backend.SetWindowState(ctx, w, a.Action)
	}
	if err != nil {
		return k.failed(routeAccessibility, fmt.Errorf("%s window %d: %w", a.Action, w.ID, err))
	}
	now, open, err := d.settle(ctx, w.ID, func(now Window, open bool) bool { return reached(a.Action, w, now, open, place) })
	if err != nil {
		return k.failed(routeAccessibility, err)
	}
	r, err := d.windowDone(ctx, a.Action, w, now, open, place)
	if err != nil {
		return k.failed(routeAccessibility, err)
	}
	r.structured["route"] = routeAccessibility
	return k.wrap(r), nil
}

// fits refuses new bounds that would leave a window out of reach: its
// top-left corner off the screen, or a size of nothing or past the screen.
func fits(r, screen Rect, action string) error {
	switch {
	case action == "move" && !screen.contains(r.X, r.Y):
		return fmt.Errorf("x and y put the window's top-left corner off the screen, which runs from %d,%d to %d,%d",
			screen.X, screen.Y, screen.X+screen.W-1, screen.Y+screen.H-1)
	case action == "resize" && (r.W < 1 || r.H < 1 || r.W > screen.W || r.H > screen.H):
		return fmt.Errorf("width and height are 1 to the screen's %dx%d", screen.W, screen.H)
	}
	return nil
}

// reached reports whether the windows show an action done: w as it was,
// now as it is, open whether it is still listed, place the bounds a move or
// resize asked for. A system that cannot tell a window is maximised shows a
// maximise by its bounds changing.
func reached(action string, w, now Window, open bool, place Rect) bool {
	switch action {
	case "close":
		return !open
	case "minimize":
		return !open || now.Minimized
	case "maximize":
		return !open || !now.Minimized && (now.Maximized || now.Bounds != w.Bounds)
	case "restore":
		return !open || !now.Minimized && !now.Maximized
	}
	return !open || now.Bounds == place
}

// settle reads the windows until window id shows done and holds still for
// two reads in a row (a window manager may move a window, then size it), or
// until windowWait passes. It returns the window as it is then, and whether
// it is still listed.
//
// A window counts as closed only once it has been missing from the list
// for goneAfter: on a Mac, one coming back from the Dock is in no list
// while it animates.
func (d *Driver) settle(ctx context.Context, id int64, done func(now Window, open bool) bool) (Window, bool, error) {
	deadline := time.Now().Add(windowWait)
	var last *Window
	var missing time.Time // when the window was first missing, in a row
	for {
		ws, err := d.backend.Windows(ctx)
		if err != nil {
			return Window{}, false, fmt.Errorf("list windows: %w", err)
		}
		var now Window
		i := slices.IndexFunc(ws, func(w Window) bool { return w.ID == id })
		switch {
		case i >= 0:
			now, missing = ws[i], time.Time{}
		case missing.IsZero():
			missing = time.Now()
		}
		switch {
		case !done(now, i >= 0):
			last = nil
		case i < 0:
			last = nil
			if time.Since(missing) >= goneAfter {
				return now, false, nil
			}
		case last != nil && *last == now:
			return now, true, nil
		default:
			last = &now
		}
		// At the limit, a window that went missing only a moment ago is
		// given its full goneAfter before it counts as closed.
		if time.Now().After(deadline) && (i >= 0 || time.Since(missing) >= goneAfter) {
			return now, i >= 0, nil
		}
		select {
		case <-ctx.Done():
			return now, i >= 0, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// windowDone says what a window action did, as the windows show it after.
// An action they do not show done is an error, except a close the window
// outlived, since its app may be asking first whether to save.
func (d *Driver) windowDone(ctx context.Context, action string, w, now Window, open bool, place Rect) (*result, error) {
	name := fmt.Sprintf("window %d %s", w.ID, clip(w.Title, lineWidth))
	detail := map[string]any{"window_id": w.ID}
	if open {
		detail["window"] = now
	}
	done := map[string]string{"minimize": "minimised", "maximize": "maximised", "restore": "restored", "move": "moved", "resize": "resized"}[action]
	switch {
	case !open && action == "close":
		detail["closed"] = true
		return &result{text: "closed " + name, structured: detail}, nil
	case !open:
		return nil, fmt.Errorf("%s closed while it was being %s", name, done)
	case action == "close":
		detail["closed"] = false
		text := fmt.Sprintf("asked %s to close, and it is still open after %s: its app may be asking first whether to save", name, windowWait)
		if ws, err := d.backend.Windows(ctx); err == nil {
			for _, x := range ws {
				if x.PID == w.PID && x.ID != w.ID && x.Focused {
					text += fmt.Sprintf("; window %d %s of its app is in front", x.ID, clip(x.Title, lineWidth))
				}
			}
		}
		return &result{text: text + ": read it", structured: detail}, nil
	case (action == "move" || action == "resize") && now.Bounds != place && now.Bounds != w.Bounds:
		// The system placed it near what was asked: an app's least size, or
		// a window manager keeping it on the screen.
		return &result{text: fmt.Sprintf("%s %s: now %s, where the system placed it (asked %s)", done, name, where(now), where(Window{Bounds: place})), structured: detail}, nil
	case !reached(action, w, now, open, place):
		return nil, fmt.Errorf("asked the system to %s %s, but after %s it is %s: the window or its app may not allow it", action, name, windowWait, where(now))
	}
	return &result{text: fmt.Sprintf("%s %s: now %s", done, name, where(now)), structured: detail}, nil
}

// where says where a window is: minimised, or its bounds.
func where(w Window) string {
	if w.Minimized {
		return "minimised"
	}
	return fmt.Sprintf("at %d,%d %dx%d", w.Bounds.X, w.Bounds.Y, w.Bounds.W, w.Bounds.H)
}

// tabsOf lists a browser window's own tabs, each with its path in the
// tree: the elements of role tab outside any page, since a page's tabs are
// its own, in tree order.
func tabsOf(root *Element) ([]*Element, [][]int) {
	var tabs []*Element
	var paths [][]int
	var visit func(n *Element, path []int)
	visit = func(n *Element, path []int) {
		for i, c := range n.Children {
			here := append(slices.Clone(path), i)
			switch c.Role {
			case "tab":
				tabs, paths = append(tabs, c), append(paths, here)
			case "document":
				continue
			}
			visit(c, here)
		}
	}
	if root != nil {
		visit(root, nil)
	}
	return tabs, paths
}

// readTabs reads a window's tabs into a snapshot, so each has a token.
func (d *Driver) readTabs(ctx context.Context, w Window) (*snapshot, error) {
	root, err := d.tree(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("read window %d: %w", w.ID, err)
	}
	tabs, paths := tabsOf(root)
	sn, dropped := d.snaps.add(w, tabs, paths)
	d.release(root, tabs, dropped)
	return sn, nil
}

// tabs lists a window's tabs, each with its token, at most maxTabs.
func (d *Driver) tabs(ctx context.Context, w Window) (*result, error) {
	sn, err := d.readTabs(ctx, w)
	if err != nil {
		return nil, err
	}
	lines := []string{fmt.Sprintf("window %d %s pid %d, snapshot %s, %s", w.ID, clip(w.Title, lineWidth), w.PID, sn.id, count(len(sn.elems), "tab"))}
	listed := []map[string]any{}
	for i, n := range sn.elems[:min(len(sn.elems), maxTabs)] {
		lines = append(lines, elementLine(n, i+1, 0, lineWidth))
		listed = append(listed, map[string]any{"token": fmt.Sprintf("%s:%d", sn.id, i+1), "title": n.Name, "selected": slices.Contains(n.States, "selected")})
	}
	switch {
	case len(sn.elems) == 0:
		lines = append(lines, "(no tabs: the window shows no tab strip its accessibility reads)")
	case len(sn.elems) > maxTabs:
		lines = append(lines, fmt.Sprintf("(%d more left out: activate_tab finds any of them by title)", len(sn.elems)-maxTabs))
	}
	return &result{text: strings.Join(lines, "\n"), structured: map[string]any{"snapshot": sn.id, "window_id": w.ID, "tabs": listed}}, nil
}

// activateTab picks one of a window's tabs by its title: the one whose title
// is the one given, whatever its case and spaces, or else the one whose
// title holds it. More than one is refused, naming each by its token. The
// tab is clicked, and the answer gives the window's title once it shows it.
func (d *Driver) activateTab(ctx context.Context, w Window, title string) (*result, error) {
	sn, err := d.readTabs(ctx, w)
	if err != nil {
		return nil, err
	}
	want := strings.ToLower(flat(title))
	var whole, part []int
	for i, n := range sn.elems {
		switch got := strings.ToLower(flat(n.Name)); {
		case got == want:
			whole = append(whole, i)
		case strings.Contains(got, want):
			part = append(part, i)
		}
	}
	found := whole
	if len(found) == 0 {
		found = part
	}
	token := func(i int) string { return fmt.Sprintf("%s:%d", sn.id, i+1) }
	switch {
	case len(sn.elems) == 0:
		return nil, fmt.Errorf("window %d shows no tabs its accessibility reads", w.ID)
	case len(found) == 0:
		return nil, fmt.Errorf("no tab of window %d has that title, whole or in part: list them with the action tabs", w.ID)
	case len(found) > 1:
		var names []string
		for _, i := range found {
			names = append(names, describe(token(i), sn.elems[i]))
		}
		return nil, fmt.Errorf("%d tabs of window %d have that title: %s; click the one meant by its token", len(found), w.ID, strings.Join(names, ", "))
	}
	tab := sn.elems[found[0]]
	r, err := d.pointerAt(ctx, pointArgs{Token: token(found[0])}, "left", 1, nil, func(spot) (checked, error) { return checked{}, nil })
	if err != nil {
		return nil, err
	}
	// A browser titles its window after the tab it shows.
	shown := func(now Window) bool {
		return slices.Contains(tab.States, "selected") || now.Title != w.Title ||
			strings.Contains(strings.ToLower(now.Title), strings.ToLower(strings.TrimSpace(tab.Name)))
	}
	now, open, err := d.settle(ctx, w.ID, func(now Window, open bool) bool { return !open || shown(now) })
	switch {
	case err != nil:
		return nil, err
	case open && shown(now):
		r.text += fmt.Sprintf("; window %d is now %s", w.ID, clip(now.Title, lineWidth))
	case open:
		r.text += fmt.Sprintf("; window %d is still titled %s: read it to see which tab shows", w.ID, clip(now.Title, lineWidth))
	}
	return r, nil
}

// findWindows lists the windows front to back, keeping those of one pid or
// of an app whose name contains a given part, when asked.
func (d *Driver) findWindows(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		PID int    `json:"pid"`
		App string `json:"app"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	all, err := d.backend.Windows(ctx)
	if err != nil {
		return nil, fmt.Errorf("list windows: %w", err)
	}
	kept := []listed{}
	for _, w := range all {
		if (a.PID == 0 || w.PID == a.PID) && (a.App == "" || strings.Contains(strings.ToLower(w.App), strings.ToLower(a.App))) {
			kept = append(kept, listed{Window: w, Tabs: d.tabsOf(ctx, w)})
		}
	}
	var b strings.Builder
	for i, l := range kept {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(windowLines([]Window{l.Window}))
		for _, t := range l.Tabs {
			fmt.Fprintf(&b, "\n  tab %d %s %s", t.ID, clip(t.Title, lineWidth), t.Address)
			if t.Active {
				b.WriteString(" (active)")
			}
		}
	}
	if len(kept) == 0 {
		b.WriteString(windowLines(nil))
	}
	return &result{text: b.String(), structured: map[string]any{"windows": kept}}, nil
}

// listed is a window as find_windows gives it: a browser's with its tabs,
// where its extension answers for it.
type listed struct {
	Window
	Tabs []Tab `json:"tabs,omitempty"`
}

// tabsOf is window w's tabs, as its browser's extension tells them; none
// for a window of no browser, or one no extension answers for.
func (d *Driver) tabsOf(ctx context.Context, w Window) []Tab {
	if d.opts.Pages == nil || !IsBrowser(w.App) {
		return nil
	}
	tabs, ok, err := d.opts.Pages.Tabs(ctx, w)
	if !ok || err != nil {
		return nil
	}
	return tabs
}

// showTab brings a tab of a browser's window to the front, as a person
// clicks it in the tab strip, and the window with it, then answers the
// window as it now is, once its title shows the tab's page. A tab the
// window does not have is refused, naming the tabs it has.
func (d *Driver) showTab(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		WindowID int64 `json:"window_id"`
		TabID    int64 `json:"tab_id"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.WindowID == 0 || a.TabID == 0 {
		return nil, errors.New("window_id and tab_id required: find_windows lists a browser window's tabs")
	}
	w, err := d.window(ctx, a.WindowID, 0)
	if err != nil {
		return nil, err
	}
	if d.opts.Pages == nil || !IsBrowser(w.App) {
		return nil, fmt.Errorf("window %d is no browser window the extension answers for", w.ID)
	}
	tabs, ok, err := d.opts.Pages.Tabs(ctx, w)
	switch {
	case err != nil:
		return nil, fmt.Errorf("list window %d's tabs: %w", w.ID, err)
	case !ok:
		return nil, fmt.Errorf("window %d is no browser window the extension answers for", w.ID)
	}
	i := slices.IndexFunc(tabs, func(t Tab) bool { return t.ID == a.TabID })
	if i < 0 {
		var names []string
		for _, t := range tabs {
			names = append(names, fmt.Sprintf("tab %d %s", t.ID, clip(t.Title, 40)))
		}
		return nil, fmt.Errorf("window %d has no tab %d; its tabs: %s", w.ID, a.TabID, strings.Join(names, ", "))
	}
	tab := tabs[i]
	k, err := d.check(ctx, a.checkArgs, "", &w)
	if err != nil {
		return nil, err
	}
	if err := d.opts.Pages.ShowTab(ctx, w, tab.ID); err != nil {
		return k.failed(routeAccessibility, fmt.Errorf("show tab %d of window %d: %w", tab.ID, w.ID, err))
	}
	if err := d.front(ctx, &w); err != nil {
		return k.failed(routeAccessibility, err)
	}
	// A browser titles its window after the tab it shows.
	shown := func(now Window) bool {
		return strings.HasPrefix(strings.TrimSpace(now.Title), strings.TrimSpace(tab.Title))
	}
	now, open, err := d.settle(ctx, w.ID, func(now Window, open bool) bool { return !open || shown(now) })
	switch {
	case err != nil:
		return k.failed(routeAccessibility, err)
	case !open:
		return k.failed(routeAccessibility, fmt.Errorf("window %d closed as its tab %d was shown", w.ID, tab.ID))
	}
	text := fmt.Sprintf("window %d now shows tab %d: %s", w.ID, tab.ID, clip(now.Title, lineWidth))
	if !shown(now) {
		text = fmt.Sprintf("asked window %d to show tab %d %s, but it is still titled %s: read it to see which page shows", w.ID, tab.ID, clip(tab.Title, 40), clip(now.Title, lineWidth))
	}
	r := acted(text, routeAccessibility)
	r.structured["window"], r.structured["window_id"], r.structured["tab"] = now, now.ID, tab
	return k.wrap(r), nil
}

// windowLines writes each window on a line of its own, as an agent reads
// them: `window 11 "Notes" app notes pid 100 at 100,50 800x600 (focused)`.
func windowLines(ws []Window) string {
	if len(ws) == 0 {
		return "no windows"
	}
	var b strings.Builder
	for i, w := range ws {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "window %d %s app %s pid %d", w.ID, clip(w.Title, lineWidth), w.App, w.PID)
		if w.Minimized {
			b.WriteString(" (minimised)")
		} else {
			fmt.Fprintf(&b, " at %d,%d %dx%d", w.Bounds.X, w.Bounds.Y, w.Bounds.W, w.Bounds.H)
		}
		if w.Focused {
			b.WriteString(" (focused)")
		}
	}
	return b.String()
}

// window finds the window a tool acts on: the one with id, which must
// belong to pid when both are given; otherwise pid's focused window, or its
// front one.
func (d *Driver) window(ctx context.Context, id int64, pid int) (Window, error) {
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return Window{}, fmt.Errorf("list windows: %w", err)
	}
	return pickWindow(ws, id, pid)
}

// pickWindow is window's choice among the windows listed.
func pickWindow(ws []Window, id int64, pid int) (Window, error) {
	if id == 0 && pid == 0 {
		return Window{}, fmt.Errorf("give pid or window_id: find_windows lists them")
	}
	var front *Window
	for i, w := range ws {
		if id != 0 && w.ID == id {
			if pid != 0 && w.PID != pid {
				return Window{}, fmt.Errorf("window %d belongs to pid %d, not %d", id, w.PID, pid)
			}
			return w, nil
		}
		if id == 0 && w.PID == pid {
			if w.Focused {
				return w, nil
			}
			if front == nil {
				front = &ws[i]
			}
		}
	}
	switch {
	case front != nil:
		return *front, nil
	case id != 0:
		return Window{}, fmt.Errorf("no window %d: find_windows lists the open ones", id)
	}
	return Window{}, fmt.Errorf("pid %d has no window: find_windows lists the open ones", pid)
}
