// The Linux backend's real-desktop test: every tool on a real X desktop,
// through the shared checks in conformance.

package linux

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/desktop/conformance"
)

// start starts a program for the test, and kills it when the test ends.
func start(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
}

// TestLinuxDesktop checks every tool on a real X desktop against a GTK
// window (testdata/fixture.py) and a page in Chromium, reading each effect
// back from the window. It runs when DRIVER_TEST_DESKTOP=1, as make
// desktop-linux runs it: in Docker, on Xvfb with fluxbox as the window
// manager and the accessibility bus running.
func TestLinuxDesktop(t *testing.T) {
	if os.Getenv("DRIVER_TEST_DESKTOP") != "1" {
		t.Skip("needs a real X desktop with the accessibility bus: run make desktop-linux")
	}
	b, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	td, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("GTK", func(t *testing.T) {
		start(t, "python3", filepath.Join(td, "fixture.py"))
		s := conformance.New(t, b)
		pid, win := s.Window("Fixture")
		read := s.Read(pid, `button "Press me"`)
		t.Logf("the GTK window's read:\n%s", read)
		for _, want := range []string{`textbox "Name"`, `checkbox "Remember"`, `slider "Volume" = "10"`, `text "idle"`} {
			if !strings.Contains(read, want) {
				t.Fatalf("the window's read lacks %s", want)
			}
		}
		if a := s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Press me"`)}); conformance.Route(a) != "accessibility" {
			t.Fatalf("click_element went by %q", conformance.Route(a))
		}
		read = s.Read(pid, `text "pressed 1"`)
		s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": "Ada"})
		read = s.Read(pid, `textbox "Name" = "Ada"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `checkbox "Remember"`)})
		read = s.Read(pid, `~checkbox "Remember" \([^)]*checked`)
		s.OK("fill_field", map[string]any{"element_token": s.Token(read, `slider "Volume"`), "value": "42"})
		read = s.Read(pid, `slider "Volume" = "42"`)

		// Select all, then type over it, characters the layout has no key
		// for among them.
		name := s.Token(read, `textbox "Name"`)
		if a := s.OK("send_shortcut", map[string]any{"keys": []string{"ctrl", "a"}, "element_token": name}); conformance.Route(a) != "keyboard" {
			t.Fatalf("send_shortcut went by %q", conformance.Route(a))
		}
		s.OK("type_keys", map[string]any{"element_token": name, "text": "Héllo, Wörld! €5 (ok)"})
		read = s.Read(pid, `textbox "Name" = "Héllo, Wörld! €5 (ok)"`)
		// End takes the slider to its maximum, and a notch of the wheel
		// down over it takes it back a little.
		slider := s.Token(read, `slider "Volume"`)
		if a := s.OK("send_key", map[string]any{"key": "end", "element_token": slider}); conformance.Route(a) != "keyboard" {
			t.Fatalf("send_key went by %q", conformance.Route(a))
		}
		read = s.Read(pid, `slider "Volume" = "100"`)
		s.OK("scroll_view", map[string]any{"element_token": s.Token(read, `slider "Volume"`), "direction": "down", "amount": 1})
		read = s.Read(pid, `~slider "Volume" = "\d{1,2}"`)

		if a := s.OK("double_click_element", map[string]any{"element_token": s.Token(read, `button "Press me"`)}); conformance.Route(a) != "pointer" {
			t.Fatalf("double_click_element went by %q", conformance.Route(a))
		}
		read = s.Read(pid, `text "pressed 3"`)
		press := s.Token(read, `button "Press me"`)
		a := s.OK("run_batch", map[string]any{"delay_ms": 50, "steps": []map[string]any{
			{"tool": "click_element", "args": map[string]any{"element_token": press}},
			{"tool": "click_element", "args": map[string]any{"element_token": press}},
			{"tool": "read_window", "args": map[string]any{"pid": pid}},
		}})
		if !strings.Contains(a.Text, "3. window") {
			t.Fatalf("run_batch: %s", a.Text)
		}
		s.Read(pid, `text "pressed 5"`)

		// Pictures: the window at its size, the screen at Xvfb's.
		a = s.OK("read_window", map[string]any{"pid": pid, "include_screenshot": true})
		if len(a.Images) != 1 {
			t.Fatalf("read_window gave no picture: %s", a.Text)
		}
		if w, h := conformance.PNGSize(t, a.Images[0]); w < 300 || h < 200 {
			t.Fatalf("the window's picture is %dx%d", w, h)
		}
		a = s.OK("read_screen", nil)
		if w, h := conformance.PNGSize(t, a.Images[0]); w != 1280 || h != 800 {
			t.Fatalf("the screen's picture is %dx%d, want 1280x800", w, h)
		}
		if a := s.Call("click_element", map[string]any{"x": 5000, "y": 5, "window_id": win}); !a.IsError || !strings.Contains(a.Text, "outside window") {
			t.Fatalf("a point outside the window: %s", a.Text)
		}
		if a := s.OK("find_apps", nil); !strings.Contains(a.Text, "running, pid") {
			t.Fatalf("find_apps: %s", a.Text)
		}
		popupPoint(t, s, b, pid, win)
		conformance.CheckBeforeSubmit(t, b, pid)
		conformance.ReplaceFocused(t, b, pid, "Name")
		conformance.ProtectedField(t, b, pid)
		conformance.SelectText(t, b, pid)
		conformance.PasteText(t, b, pid)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		conformance.ChooseOption(t, b, pid)
		conformance.Record(t, b, pid)
		conformance.Drag(t, b, pid, win)
		conformance.WindowActions(t, b, pid, win, "Details")
	})

	t.Run("Chromium", func(t *testing.T) {
		s := conformance.New(t, b)
		page := (&url.URL{Scheme: "file", Path: filepath.Join(td, "page.html")}).String()
		profile, err := os.MkdirTemp("", "chromium-profile")
		if err != nil {
			t.Fatal(err)
		}
		chromium := "chromium --disable-gpu --disable-dev-shm-usage --no-first-run --no-default-browser-check --user-data-dir=" + profile
		a := s.OK("open_app", map[string]any{"launch_path": chromium, "urls": []string{page}})
		t.Logf("open_app: %s", a.Text)
		pid, _ := s.Window("Shop")
		// open_app starts Chromium in a session of its own, whose process
		// group holds every one of its processes. Its profile is removed
		// once they are gone; a file still held stays, in a container that
		// goes away.
		t.Cleanup(func() {
			syscall.Kill(-pid, syscall.SIGKILL)
			os.RemoveAll(profile)
		})
		read := s.Read(pid, `button "Order"`)
		t.Logf("the page's read:\n%s", read)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Order"`)})
		read = s.Read(pid, "ordered 1")
		s.OK("type_keys", map[string]any{"element_token": s.Token(read, `textbox "Search"`), "text": "query 1"})
		read = s.Read(pid, `textbox "Search" = "query 1"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `checkbox "Agree"`)})
		read = s.Read(pid, `~checkbox "Agree" \([^)]*checked`)
		// Chromium gives a page's fields no EditableText through AT-SPI, so
		// fill_field cannot set one and says to type instead, and
		// conformance.ReplaceFocused, which sets the field, runs on the GTK
		// window. Its replacing part holds here: the select-all shortcut
		// aimed at the search box, then text aimed at it again, replace
		// its value, where a click to aim the text would add to it.
		search := s.Token(read, `textbox "Search"`)
		if a := s.Call("fill_field", map[string]any{"element_token": search, "value": "Grace Hopper"}); !a.IsError || !strings.Contains(a.Text, "cannot be set through accessibility") {
			t.Fatalf("fill_field on a page's field: %s", a.Text)
		}
		s.OK("send_shortcut", map[string]any{"element_token": search, "keys": []string{"ctrl", "a"}})
		s.OK("type_keys", map[string]any{"element_token": search, "text": "Katherine Johnson"})
		read = s.Read(pid, `textbox "Search" = "Katherine Johnson"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `link "Done link"`)})
		s.Read(pid, "linked")
		conformance.ProtectedField(t, b, pid)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		conformance.ChooseOption(t, b, pid)
		// A second page opens as a tab of the running browser's window.
		s.OK("open_app", map[string]any{"launch_path": chromium, "urls": []string{page + "#board"}})
		_, win := s.Window("Board")
		conformance.BrowserTabs(t, b, win)
	})

	// X tells every client of each change to the keyboard map, the
	// driver's own typing among them, which borrows a spare key for a
	// character the layout lacks. The driver keeps answering after more
	// changes than the X library queues unread (5,000).
	t.Run("many keyboard map changes", func(t *testing.T) {
		km, err := b.x.keymap()
		if err != nil {
			t.Fatal(err)
		}
		if len(km.spares) == 0 {
			t.Fatal("the keyboard map has no spare keycode to change")
		}
		code := km.spares[0]
		done := make(chan error, 1)
		go func() {
			syms := make([]xproto.Keysym, km.per)
			for i := range 6000 {
				syms[0] = runeSym(rune(0x4e00 + i%2))
				if err := xproto.ChangeKeyboardMappingChecked(b.x.c, 1, code, byte(km.per), syms).Check(); err != nil {
					done <- err
					return
				}
			}
			if err := xproto.ChangeKeyboardMappingChecked(b.x.c, 1, code, byte(km.per), make([]xproto.Keysym, km.per)).Check(); err != nil {
				done <- err
				return
			}
			_, err := b.x.windows()
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Minute):
			t.Fatal("the X connection stopped answering after the keyboard map changed 6,000 times")
		}
	})
}

// popupPoint checks that a point on a dropdown's open list, a popup the
// window list leaves out, is read in the window the list belongs to: as
// the option there, or as the window alone, which the core then reads
// whole to find the option by its place; never as the element of the
// window that lies under the popup.
func popupPoint(t *testing.T, s *conformance.Session, b *Backend, pid int, win int64) {
	t.Helper()
	read := s.Read(pid, `combobox "Search By"`)
	s.OK("click_element", map[string]any{"element_token": s.Token(read, `combobox "Search By"`)})
	s.Read(pid, `menuitem "Bank Code"`)
	defer s.OK("send_key", map[string]any{"key": "escape", "window_id": win})
	ctx := context.Background()
	ws, err := b.Windows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ws, func(w desktop.Window) bool { return w.ID == win })
	if i < 0 {
		t.Fatalf("window %d is not listed", win)
	}
	root, err := b.Tree(ctx, ws[i])
	if err != nil {
		t.Fatal(err)
	}
	option := findElement(root, "menuitem", "Bank Code")
	if option == nil {
		t.Fatal(`the window's read has no menuitem "Bank Code"`)
	}
	r, err := b.Bounds(ctx, option.Ref)
	if err != nil {
		t.Fatal(err)
	}
	w, chain, err := b.ElementAt(ctx, r.X+r.W/2, r.Y+r.H/2)
	if err != nil {
		t.Fatalf("the element at the open list's option: %v", err)
	}
	last := chain[len(chain)-1]
	if w.ID != win || (len(chain) > 1 && last.Name != "Bank Code") {
		t.Errorf("the open list's option was read in window %d as %s %q", w.ID, last.Role, last.Name)
	}
}

// findElement is the first element of a read with role and name, or nil.
func findElement(n *desktop.Element, role, name string) *desktop.Element {
	if n.Role == role && n.Name == name {
		return n
	}
	for _, c := range n.Children {
		if f := findElement(c, role, name); f != nil {
			return f
		}
	}
	return nil
}
