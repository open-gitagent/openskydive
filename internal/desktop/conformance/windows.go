// The real-desktop checks of windows and the pointer: manage_window on a
// window and a browser's tabs, and drag_element.

package conformance

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// slack is how far, in pixels, a resized window may land from the size it
// was asked for. Windows keeps the size of a window that is not DPI aware
// in its own scaled units, so on a screen at 150% it can take only some
// sizes: asked to be 738 pixels wide, it may become 739.
const slack = 2

// near reports whether r is within slack pixels of want on every side.
func near(r, want desktop.Rect) bool {
	off := func(a, b int) int { return max(a-b, b-a) }
	return off(r.X, want.X) <= slack && off(r.Y, want.Y) <= slack &&
		off(r.W, want.W) <= slack && off(r.H, want.H) <= slack
}

// WindowActions checks manage_window on a window of an app with pid, which
// must start neither minimised nor maximised: it moves it, read back
// exactly, and resizes it, read back within slack pixels; minimises and
// restores it, and maximises and restores it, each time to where the
// resize put it; and brings it to the front. When dialog is not "", it
// names a button of the window that opens a window of that title with a
// "Close" button: closing that window is refused at _verify "required"
// without expect, the window left open, and closes it with expect. The
// window is left where it was found, within slack pixels.
func WindowActions(t *testing.T, b desktop.Backend, pid int, win int64, dialog string) {
	t.Helper()
	s := New(t, b)
	start := s.windowNow(win)
	if start.Minimized || start.Maximized {
		t.Fatalf("window %d starts minimised or maximised: %+v", win, start)
	}
	manage := func(action string, args map[string]any) Answer {
		t.Helper()
		args["window_id"], args["action"] = win, action
		return s.OK("manage_window", args)
	}

	moved := start.Bounds
	moved.X, moved.Y = moved.X+30, moved.Y+20
	a := manage("move", map[string]any{"x": moved.X, "y": moved.Y})
	if w := s.windowNow(win); w.Bounds != moved || Route(a) != "accessibility" {
		t.Fatalf("moved to %+v, the window is at %+v: %s (route %q)", moved, w.Bounds, a.Text, Route(a))
	}
	sized := moved // larger, as an app may keep a least size of its own
	sized.W, sized.H = sized.W+40, sized.H+30
	a = manage("resize", map[string]any{"width": sized.W, "height": sized.H})
	w := s.windowNow(win)
	if !near(w.Bounds, sized) {
		t.Fatalf("resized to %+v, the window is at %+v: %s", sized, w.Bounds, a.Text)
	}
	// A restore puts the window back where the resize put it, to the pixel.
	sized = w.Bounds
	manage("minimize", map[string]any{})
	if w := s.windowNow(win); !w.Minimized {
		t.Fatalf("minimised, the window is %+v", w)
	}
	manage("restore", map[string]any{})
	if w := s.windowNow(win); w.Minimized || w.Bounds != sized {
		t.Fatalf("restored from minimised, the window is %+v, not at %+v", w, sized)
	}
	a = manage("maximize", map[string]any{})
	if w := s.windowNow(win); w.Bounds.W <= sized.W || w.Bounds.H <= sized.H {
		t.Fatalf("maximised, the window is %+v: %s", w, a.Text)
	}
	manage("restore", map[string]any{})
	if w := s.windowNow(win); w.Maximized || w.Bounds != sized {
		t.Fatalf("restored from maximised, the window is %+v, not at %+v", w, sized)
	}
	manage("move", map[string]any{"x": start.Bounds.X, "y": start.Bounds.Y})
	manage("resize", map[string]any{"width": start.Bounds.W, "height": start.Bounds.H})
	if w := s.windowNow(win); !near(w.Bounds, start.Bounds) {
		t.Fatalf("back where it started, the window is at %+v, not %+v", w.Bounds, start.Bounds)
	}
	a = manage("focus", map[string]any{})
	if w := s.windowNow(win); !w.Focused {
		t.Fatalf("brought to the front, the window is %+v: %s", w, a.Text)
	}
	if dialog == "" {
		return
	}

	button := `button "` + dialog + `"`
	read := s.Read(pid, button)
	s.OK("click_element", map[string]any{"element_token": s.Token(read, button)})
	_, box := s.Window(dialog)
	if a := s.Call("manage_window", map[string]any{"window_id": box, "action": "close", "_verify": "required"}); !refused(a) {
		t.Fatalf("a close without expect was not refused: %s", a.Text)
	}
	time.Sleep(settle)
	read = s.readWindow(box, `button "Close"`) // still open
	a = s.OK("manage_window", map[string]any{"window_id": box, "action": "close", "_verify": "required",
		"expect": []any{map[string]any{"element_token": s.Token(read, `button "Close"`)}}})
	if a.Structured["closed"] != true || a.Structured["outward"] != true || a.Structured["checked"] != float64(1) {
		t.Fatalf("a close with expect: %s %v", a.Text, a.Structured)
	}
	if _, open := s.listed(box); open {
		t.Fatalf("window %d is still open after its close: %s", box, a.Text)
	}
}

// Drag checks drag_element on a window's "Name" field: a drag from the
// field's middle to a point just inside its left edge, past its short text,
// selects all of it, as a person's drag does, so keys typed to the window
// replace it; and the drop at a bare point is marked as one that may
// submit. When the window has a "Submit" button that counts its presses
// (see CheckBeforeSubmit), a drop on it at _verify "required" without
// expect is refused, nothing pressed. It leaves the field holding "Ada".
func Drag(t *testing.T, b desktop.Backend, pid int, win int64) {
	t.Helper()
	s := New(t, b)
	read := s.Read(pid, `textbox "Name"`)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": "Grace"})
	read = s.Read(pid, `textbox "Name" = "Grace"`)
	w := s.windowNow(win)
	field := bounds(t, b, w, "textbox", "Name")
	a := s.OK("drag_element", map[string]any{
		"from": map[string]any{"element_token": s.Token(read, `textbox "Name"`)},
		"to":   map[string]any{"x": field.X + 4 - w.Bounds.X, "y": field.Y + field.H/2 - w.Bounds.Y, "window_id": win},
	})
	if Route(a) != "pointer" || a.Structured["outward"] != true || a.Structured["unchecked"] != float64(1) {
		t.Fatalf("a drop at a point, without expect: %s %v", a.Text, a.Structured)
	}
	s.OK("type_keys", map[string]any{"pid": pid, "text": "Ada"})
	read = s.Read(pid, `textbox "Name" = "Ada"`)
	if !strings.Contains(read, `button "Submit"`) {
		return
	}
	n := submissions(read)
	a = s.Call("drag_element", map[string]any{"_verify": "required",
		"from": map[string]any{"element_token": s.Token(read, `textbox "Name"`)},
		"to":   map[string]any{"element_token": s.Token(read, `button "Submit"`)},
	})
	if !refused(a) {
		t.Fatalf("a drop on Submit without expect was not refused: %s", a.Text)
	}
	time.Sleep(settle)
	if read := s.Read(pid, `textbox "Name" = "Ada"`); submissions(read) != n {
		t.Fatalf("a refused drop pressed Submit:\n%s", read)
	}
}

// bounds is where the element of a role and name in window w is on the
// screen. It asks the backend itself, since no tool says where an element
// is, and hands back every handle the read took.
func bounds(t *testing.T, b desktop.Backend, w desktop.Window, role, name string) desktop.Rect {
	t.Helper()
	ctx := context.Background()
	root, err := b.Tree(ctx, w)
	if err != nil {
		t.Fatalf("read window %d: %v", w.ID, err)
	}
	var refs []any
	var found any
	var visit func(n *desktop.Element)
	visit = func(n *desktop.Element) {
		if n.Ref != nil {
			refs = append(refs, n.Ref)
		}
		if found == nil && n.Role == role && strings.TrimSpace(n.Name) == name {
			found = n.Ref
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(root)
	if r, ok := b.(desktop.Releaser); ok {
		defer r.Release(refs)
	}
	if found == nil {
		t.Fatalf("no %s %q in window %d", role, name, w.ID)
	}
	r, err := b.Bounds(ctx, found)
	if err != nil {
		t.Fatalf("where %s %q is: %v", role, name, err)
	}
	return r
}

// BrowserTabs checks manage_window's tabs on a browser window with at least
// two tabs, one of them not selected whose title's first word no other
// tab's title holds: tabs lists them, one selected; activate_tab picks that
// one by the word, in upper case, and the window's title and the selected
// tab follow; a title no tab has is refused, and the tab shown stays. A
// tab's title may say more than its page's (Chromium adds its memory use),
// so the word, not the whole title, is checked.
func BrowserTabs(t *testing.T, b desktop.Backend, win int64) {
	t.Helper()
	s := New(t, b)
	type tab struct {
		Title    string `json:"title"`
		Selected bool   `json:"selected"`
	}
	tabs := func() []tab {
		t.Helper()
		var out []tab
		s.decode(s.OK("manage_window", map[string]any{"window_id": win, "action": "tabs"}).Structured["tabs"], &out)
		return out
	}
	listed := tabs()
	t.Logf("the browser's tabs: %+v", listed)
	holds := func(title, word string) bool { return strings.Contains(strings.ToLower(title), strings.ToLower(word)) }
	pick, selected := "", 0
	for _, tb := range listed {
		words := strings.Fields(tb.Title)
		if tb.Selected {
			selected++
			continue
		}
		holding := 0
		for _, other := range listed {
			if len(words) > 0 && holds(other.Title, words[0]) {
				holding++
			}
		}
		if holding == 1 {
			pick = words[0]
		}
	}
	if selected != 1 || pick == "" {
		t.Fatalf("%d tabs selected, and no other whose first word no other tab's title holds: %+v", selected, listed)
	}
	a := s.OK("manage_window", map[string]any{"window_id": win, "action": "activate_tab", "title": strings.ToUpper(pick)})
	if title := s.windowNow(win).Title; !strings.Contains(title, pick) {
		t.Fatalf("activate_tab %q: %s; the window is titled %q", pick, a.Text, title)
	}
	for _, tb := range tabs() {
		if tb.Selected != holds(tb.Title, pick) {
			t.Fatalf("after activate_tab %q, tab %q is selected %v", pick, tb.Title, tb.Selected)
		}
	}
	if a := s.Call("manage_window", map[string]any{"window_id": win, "action": "activate_tab", "title": "no such tab at all"}); !a.IsError {
		t.Fatalf("activate_tab of a title no tab has: %s", a.Text)
	}
	if title := s.windowNow(win).Title; !strings.Contains(title, pick) {
		t.Fatalf("after a refused activate_tab, the window is titled %q", title)
	}
}
