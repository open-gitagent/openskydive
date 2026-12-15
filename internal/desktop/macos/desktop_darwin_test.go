// The macOS backend's real-desktop test: every tool on a real Mac desktop,
// through the shared checks in conformance; and the folder screenshots
// pass through, which needs no desktop.

package macos

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/desktop/conformance"
)

// TestMacDesktop checks every tool on a real Mac desktop against a native
// AppKit window built from testdata/Fixture.swift and a page in Chrome,
// reading each effect back. It runs when DRIVER_TEST_DESKTOP=1, on a
// signed-in Mac where the app that runs the test (Terminal, or the editor)
// has Accessibility and Screen Recording access.
func TestMacDesktop(t *testing.T) {
	if os.Getenv("DRIVER_TEST_DESKTOP") != "1" {
		t.Skip("needs a real Mac desktop with Accessibility access: set DRIVER_TEST_DESKTOP=1 to run it")
	}
	b, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := trusted(); err != nil {
		t.Fatal(err)
	}
	td, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("AppKit", func(t *testing.T) {
		bin := filepath.Join(t.TempDir(), "fixture")
		if out, err := exec.Command("swiftc", "-O", "-o", bin, filepath.Join(td, "Fixture.swift")).CombinedOutput(); err != nil {
			t.Fatalf("build the fixture: %v\n%s", err, out)
		}
		cmd := exec.Command(bin)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		s := conformance.New(t, b)
		pid, win := s.Window("Fixture")
		read := s.Read(pid, `button "Press me"`)
		t.Logf("the AppKit window's read:\n%s", read)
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
		if a := s.OK("send_shortcut", map[string]any{"keys": []string{"cmd", "a"}, "element_token": name}); conformance.Route(a) != "keyboard" {
			t.Fatalf("send_shortcut went by %q", conformance.Route(a))
		}
		s.OK("type_keys", map[string]any{"element_token": name, "text": "Héllo, Wörld! €5 (ok)"})
		read = s.Read(pid, `textbox "Name" = "Héllo, Wörld! €5 (ok)"`)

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

		// A picture of the window, at its size in points.
		a = s.OK("read_window", map[string]any{"pid": pid, "include_screenshot": true})
		if len(a.Images) != 1 {
			t.Fatalf("read_window gave no picture: %s", a.Text)
		}
		if w, h := conformance.PNGSize(t, a.Images[0]); w < 300 || h < 200 {
			t.Fatalf("the window's picture is %dx%d", w, h)
		}
		if a := s.Call("click_element", map[string]any{"x": 5000, "y": 5, "window_id": win}); !a.IsError || !strings.Contains(a.Text, "outside window") {
			t.Fatalf("a point outside the window: %s", a.Text)
		}
		if a := s.OK("find_apps", nil); !strings.Contains(a.Text, "running, pid") {
			t.Fatalf("find_apps: %s", a.Text)
		}
		focusIsTrue(t, b, win)
		conformance.CheckBeforeSubmit(t, b, pid)
		conformance.ProtectedField(t, b, pid)
		conformance.SelectText(t, b, pid)
		conformance.PasteText(t, b, pid)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		conformance.ChooseOption(t, b, pid)
		conformance.Record(t, b, pid)
		conformance.Drag(t, b, pid, win)
		conformance.WindowActions(t, b, pid, win, "")
	})

	// Emptying the clipboard after a paste empties only the driver's own
	// text: a copy the person made since is left there.
	t.Run("the clipboard", func(t *testing.T) {
		ctx := context.Background()
		paste := func() string {
			out, err := exec.Command("pbpaste").Output()
			if err != nil {
				t.Fatal(err)
			}
			return string(out)
		}
		if err := b.SetClipboard(ctx, "the driver's text"); err != nil {
			t.Fatal(err)
		}
		copyCmd := exec.Command("pbcopy") // as another app copies
		copyCmd.Stdin = strings.NewReader("the person's copy")
		if err := copyCmd.Run(); err != nil {
			t.Fatal(err)
		}
		if err := b.SetClipboard(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if got := paste(); got != "the person's copy" {
			t.Errorf("the clipboard holds %q after the driver emptied its own text, want the person's copy", got)
		}
		if err := b.SetClipboard(ctx, "the driver's text"); err != nil {
			t.Fatal(err)
		}
		if err := b.SetClipboard(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if got := paste(); got != "" {
			t.Errorf("the clipboard holds %q after the driver emptied its own text", got)
		}
	})

	t.Run("Chrome", func(t *testing.T) {
		chrome := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		if _, err := os.Stat(chrome); err != nil {
			t.Skip("no Google Chrome on this Mac")
		}
		profile := t.TempDir()
		page := (&url.URL{Scheme: "file", Path: filepath.Join(td, "page.html")}).String()
		cmd := exec.Command(chrome, "--no-first-run", "--no-default-browser-check", "--user-data-dir="+profile, page)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait(); time.Sleep(time.Second) })
		s := conformance.New(t, b)
		pid, _ := s.Window("Shop")
		read := s.Read(pid, `button "Order"`)
		t.Logf("the page's read:\n%s", read)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Order"`)})
		read = s.Read(pid, "ordered 1")
		s.OK("type_keys", map[string]any{"element_token": s.Token(read, `textbox "Search"`), "text": "query 1"})
		read = s.Read(pid, `textbox "Search" = "query 1"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `checkbox "Agree"`)})
		s.Read(pid, `~checkbox "Agree" \([^)]*checked`)
		conformance.ReplaceFocused(t, b, pid, "Search")
		read = s.Read(pid, `link "Done link"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `link "Done link"`)})
		s.Read(pid, "linked")
		conformance.ProtectedField(t, b, pid)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		conformance.ChooseOption(t, b, pid)
	})
}

// focusIsTrue checks that Focus answers nil only for an element that then
// has the keyboard focus: the AppKit window's field takes it, and its
// button, which takes the set but not the focus where keyboard navigation
// is off, then answers ErrNoAction, so the core clicks it rather than
// type where the focus was.
func focusIsTrue(t *testing.T, b *Backend, win int64) {
	t.Helper()
	ctx := context.Background()
	ws, err := b.Windows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ws, func(w desktop.Window) bool { return w.ID == win })
	if i < 0 {
		t.Fatalf("window %d is not listed", win)
	}
	for _, c := range []struct {
		role, name string
		takes      bool // it must take the focus
	}{{"textbox", "Name", true}, {"button", "Press me", false}} {
		root, err := b.Tree(ctx, ws[i])
		if err != nil {
			t.Fatal(err)
		}
		el := findElement(root, c.role, c.name)
		if el == nil {
			t.Fatalf("the window's read has no %s %q", c.role, c.name)
		}
		err = b.Focus(ctx, el.Ref)
		b.Release(refs(root))
		if errors.Is(err, desktop.ErrNoAction) && !c.takes {
			continue
		}
		if err != nil {
			t.Fatalf("focus %s %q: %v", c.role, c.name, err)
		}
		again, err := b.Tree(ctx, ws[i])
		if err != nil {
			t.Fatal(err)
		}
		now := findElement(again, c.role, c.name)
		focused := now != nil && slices.Contains(now.States, "focused")
		b.Release(refs(again))
		if !focused {
			t.Errorf("Focus on %s %q answered nil, and it does not have the focus", c.role, c.name)
		}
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

// TestScreenshotsLeaveNothingBehind checks the folder screenshots pass
// through: it is gone when the driver closes; a driver killed while it
// captured leaves its folder and picture, which the next driver's start
// removes; and a running driver's folder, or one made a moment ago by a
// driver still starting, is left alone. It needs no desktop.
func TestScreenshotsLeaveNothingBehind(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	root := shotsRoot()
	killed, running, starting := filepath.Join(root, "killed"), filepath.Join(root, "running"), filepath.Join(root, "starting")
	for _, dir := range []string{killed, running, starting} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(killed, "shot-1.png"), []byte("a picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The killed driver's folder is from before; the starting driver's
	// was made just now and holds no lock yet.
	before := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(killed, before, before); err != nil {
		t.Fatal(err)
	}
	// The running driver's lock, as its process holds it.
	l, err := os.Open(running)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	b, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(killed); !os.IsNotExist(err) {
		t.Fatalf("a killed driver's picture is still on disk: %v", err)
	}
	if _, err := os.Stat(running); err != nil {
		t.Fatalf("a running driver's folder was removed: %v", err)
	}
	if _, err := os.Stat(starting); err != nil {
		t.Fatalf("a starting driver's folder was removed: %v", err)
	}
	if fi, err := os.Stat(b.shots); err != nil || filepath.Dir(b.shots) != root || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the driver's folder %s: %v", b.shots, err)
	}
	other, err := New()
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
	if _, err := os.Stat(b.shots); err != nil {
		t.Fatalf("another driver's start removed a running driver's folder: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.shots); !os.IsNotExist(err) {
		t.Fatalf("the driver's folder outlived it: %v", err)
	}
}
