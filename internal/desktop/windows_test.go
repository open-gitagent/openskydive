// Tests for the tools that find and arrange windows.

package desktop

import (
	"strings"
	"testing"
)

// TestFindWindowsListsThemFrontToBack checks that find_windows lists every
// window front to back, once as lines an agent reads and once as data Comm
// Head can use, and that a filter by app keeps only that app's windows.
func TestFindWindowsListsThemFrontToBack(t *testing.T) {
	c := serveFake(t, newFake())

	all := c.tool("find_windows", nil)
	want := "window 11 \"Notes\" app notes pid 100 at 100,50 800x600 (focused)\n" +
		"window 12 \"Browser\" app browser pid 200 at 1000,500 800x600"
	if all.IsError || all.text() != want {
		t.Errorf("find_windows answered\n%s\nwant\n%s", all.text(), want)
	}
	if ws, _ := all.Structured["windows"].([]any); len(ws) != 2 {
		t.Errorf("structured windows: %v, want 2", all.Structured["windows"])
	}

	browser := c.tool("find_windows", map[string]any{"app": "Brow"})
	if got := browser.text(); !strings.HasPrefix(got, "window 12 ") || strings.Contains(got, "Notes") {
		t.Errorf("find_windows for app Brow answered\n%s", got)
	}

	none := c.tool("find_windows", map[string]any{"pid": 999})
	if none.text() != "no windows" {
		t.Errorf("find_windows for pid 999 answered %q, want \"no windows\"", none.text())
	}
}

// TestManageWindowChangesAWindowAndSaysWhereItIs runs each window action
// and checks what the backend was asked, and that the answer says where the
// window is afterwards, as the system shows it.
func TestManageWindowChangesAWindowAndSaysWhereItIs(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	steps := []struct {
		args map[string]any
		did  string
		says string
	}{
		{map[string]any{"window_id": 12, "action": "focus"}, "activate 12", `window 12 "Browser" is in front`},
		{map[string]any{"window_id": 12, "action": "move", "x": 0, "y": 0}, "place 12 at 0,0 800x600", "moved window 12 \"Browser\": now at 0,0 800x600"},
		{map[string]any{"window_id": 12, "action": "resize", "width": 400, "height": 300}, "place 12 at 0,0 400x300", "now at 0,0 400x300"},
		{map[string]any{"window_id": 12, "action": "maximize"}, "maximize 12", "maximised window 12"},
		{map[string]any{"window_id": 12, "action": "minimize"}, "minimize 12", "now minimised"},
		{map[string]any{"window_id": 12, "action": "restore"}, "restore 12", "restored window 12"},
		{map[string]any{"window_id": 12, "action": "close"}, "close 12", `closed window 12 "Browser"`},
	}
	for _, s := range steps {
		r := c.tool("manage_window", s.args)
		done := f.done()
		if r.IsError || !strings.Contains(r.text(), s.says) || done[len(done)-1] != s.did {
			t.Errorf("manage_window %v answered %q, last action %q; want %q and %q", s.args, r.text(), done[len(done)-1], s.says, s.did)
		}
	}
}

// TestAWindowThatAsksBeforeClosingSaysSo checks that when a window stays
// open after a close, because its app asks first whether to save, the
// answer says so and names the new window, so the agent reads it.
func TestAWindowThatAsksBeforeClosingSaysSo(t *testing.T) {
	f := newFake()
	f.asks = true
	c := serveFake(t, f)
	r := c.tool("manage_window", map[string]any{"window_id": 11, "action": "close"})
	if r.IsError || !strings.Contains(r.text(), "still open") || !strings.Contains(r.text(), `window 14 "Save changes?"`) {
		t.Errorf("closing a window that asks answered %q", r.text())
	}
}

// TestManageWindowRefusesWhatItCannotDo checks the arguments each action
// takes, and that a window is never moved off the screen.
func TestManageWindowRefusesWhatItCannotDo(t *testing.T) {
	c := serveFake(t, newFake())
	for args, want := range map[string]string{
		`{"action":"focus"}`:                                       "window_id required",
		`{"window_id":12,"action":"fly"}`:                          `action "fly"`,
		`{"window_id":12,"action":"move","x":5}`:                   "move takes x and y",
		`{"window_id":12,"action":"resize","x":5}`:                 "x is for move, not resize",
		`{"window_id":12,"action":"move","x":5000,"y":0}`:          "off the screen",
		`{"window_id":12,"action":"resize","width":0,"height":10}`: "width and height are 1 to the screen's 1920x1200",
	} {
		if r := c.tool("manage_window", rawJSON(args)); !r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("manage_window %s answered %q, want an error saying %q", args, r.text(), want)
		}
	}
}

// TestBrowserTabsCanBeListedAndPicked checks that tabs lists a browser's own
// tabs, not the tabs inside a page, and that activate_tab picks one by part
// of its title and says the window now shows it.
func TestBrowserTabsCanBeListedAndPicked(t *testing.T) {
	f := newFake()
	f.onClick = func(x, y int) {
		for i := range f.windows {
			if f.windows[i].ID == 12 && f.bounds["tab-bank"].contains(x, y) {
				f.windows[i].Title = "Bank Accounts - Browser"
			}
		}
	}
	c := serveFake(t, f)
	tabs := c.tool("manage_window", map[string]any{"window_id": 12, "action": "tabs"}).text()
	if !strings.Contains(tabs, `[1] tab "Inbox" (selected)`) || !strings.Contains(tabs, `[2] tab "Bank Accounts"`) || strings.Contains(tabs, "Unread") {
		t.Errorf("tabs answered\n%s", tabs)
	}
	r := c.tool("manage_window", map[string]any{"window_id": 12, "action": "activate_tab", "title": "bank"})
	if r.IsError || !strings.Contains(r.text(), `window 12 is now "Bank Accounts - Browser"`) {
		t.Errorf("activate_tab bank answered %q", r.text())
	}
	if r := c.tool("manage_window", map[string]any{"window_id": 12, "action": "activate_tab", "title": "spam"}); !r.IsError {
		t.Errorf("activate_tab spam answered %q", r.text())
	}
}

// TestAMinimisedWindowHasNoPlace checks that a minimised window is listed
// as minimised, without bounds, since it has no place on the screen.
func TestAMinimisedWindowHasNoPlace(t *testing.T) {
	f := newFake()
	f.windows[1].Minimized = true
	c := serveFake(t, f)
	got := c.tool("find_windows", nil).text()
	if !strings.Contains(got, "window 12 \"Browser\" app browser pid 200 (minimised)") {
		t.Errorf("find_windows answered\n%s", got)
	}
}

// TestAWindowMissingForAMomentIsNotClosed checks that a window that drops
// out of the window list for a few reads while it is restored, as one
// animating back from the Dock does on a Mac, is answered as restored, not
// as closed.
func TestAWindowMissingForAMomentIsNotClosed(t *testing.T) {
	f := newFake()
	f.windows[0].Minimized = true
	c := serveFake(t, f)
	f.mu.Lock()
	f.gapAfter = 4
	f.mu.Unlock()
	r := c.tool("manage_window", map[string]any{"window_id": 11, "action": "restore"})
	if r.IsError || !strings.Contains(r.text(), "restored window 11") {
		t.Errorf("a restore whose window was missing a moment: %s", r.text())
	}
}
