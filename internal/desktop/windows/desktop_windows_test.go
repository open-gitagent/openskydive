// The Windows backend's real-desktop test: every tool on a real Windows
// desktop, through the shared checks in conformance.

package windows

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop/conformance"
)

// procShowWindow is ShowWindow, which the test alone needs: it waits until
// a window is minimised, where the backend never waits on an app.
var procShowWindow = user32.NewProc("ShowWindow")

// minimizeConsoles minimises the console windows, which on a CI runner
// open over most of the desktop.
func minimizeConsoles() {
	hs, _ := enumWindows()
	for _, h := range hs {
		switch className(h) {
		case "ConsoleWindowClass", "CASCADIA_HOSTING_WINDOW_CLASS":
			procShowWindow.Call(uintptr(h), swMinimize)
		}
	}
}

// start starts a program for the test, and kills it when the test ends.
func start(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
}

// closeOwned closes, as a subtest ends, any listed window that window win
// owns and a failed check left open, such as a file dialog, so it cannot
// cover the windows of the subtests after. In a subtest that passed, such
// a window is a failure of its own.
func closeOwned(t *testing.T, win int64) {
	t.Cleanup(func() {
		ws, _ := windows()
		for _, w := range ws {
			h := sys.HWND(w.ID)
			if w.ID == win || !inFrontOf(h, sys.HWND(win)) {
				continue
			}
			if !t.Failed() {
				t.Errorf("window %d %q was left open", w.ID, w.Title)
			}
			t.Logf("closing window %d %q, left open", w.ID, w.Title)
			if err := closeWindow(h); err != nil {
				t.Logf("close window %d: %v", w.ID, err)
			}
			for i := 0; i < 40 && isWindow(h); i++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
	})
}

// TestWindowsDesktop checks every tool on a real Windows desktop against a
// WinForms window (read through UI Automation), a Swing window (read
// through the Java Access Bridge) and a page in Chrome, reading each
// effect back from the window. It runs when DRIVER_TEST_DESKTOP=1.
// DRIVER_TEST_JAVA names another Java to run the Swing window on, such as
// a 32-bit Java 8.
func TestWindowsDesktop(t *testing.T) {
	if os.Getenv("DRIVER_TEST_DESKTOP") != "1" {
		t.Skip("needs a real Windows desktop: set DRIVER_TEST_DESKTOP=1 to run it")
	}
	b, err := New() // first, as it makes the process DPI aware
	if err != nil {
		t.Fatal(err)
	}
	minimizeConsoles()
	td, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	start(t, "powershell.exe", "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(td, "fixture.ps1"))
	java := "java"
	if h := os.Getenv("JAVA_HOME"); h != "" {
		java = filepath.Join(h, "bin", "java.exe")
	}
	bridgeOn := "-Djavax.accessibility.assistive_technologies=com.sun.java.accessibility.AccessBridge"
	args := []string{bridgeOn, filepath.Join(td, "Fixture.java")}
	if other := os.Getenv("DRIVER_TEST_JAVA"); other != "" {
		// The fixture is compiled for Java 8 with JAVA_HOME's compiler, as
		// Java 8 cannot run a source file.
		classes := t.TempDir()
		javac := strings.TrimSuffix(java, "java.exe") + "javac.exe"
		if java == "java" {
			javac = "javac"
		}
		if out, err := exec.Command(javac, "--release", "8", "-d", classes, filepath.Join(td, "Fixture.java")).CombinedOutput(); err != nil {
			t.Fatalf("compile the Swing fixture for Java 8: %v\n%s", err, out)
		}
		java, args = other, []string{bridgeOn, "-cp", classes, "Fixture"}
	}
	t.Logf("the Swing window runs on %s", java)
	start(t, java, args...)
	j := b.readers[0].(*jab) // New lists the Java Access Bridge first
	if j.dll == "" {
		t.Fatal("no Java Access Bridge found: JAVA_HOME's bin should hold " + jabDLL)
	}
	t.Logf("Java Access Bridge: %s", j.dll)

	t.Run("WinForms through UI Automation", func(t *testing.T) {
		s := conformance.New(t, b)
		pid, win := s.Window("Forms Fixture")
		closeOwned(t, win)
		read := s.Read(pid, `button "Press me"`)
		t.Logf("the WinForms window's read:\n%s", read)
		for _, want := range []string{`textbox "Name"`, `checkbox "Remember"`, `slider "Volume"`, `text "idle"`} {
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
		read = s.Read(pid, `~checkbox "Remember"[^(\n]*\([^)]*checked`)
		// A slider is set through RangeValue, which takes a number arm64
		// cannot pass, so there fill_field refuses it and it keeps its value.
		volume := map[string]any{"element_token": s.Token(read, `slider "Volume"`), "value": "42"}
		set := `slider "Volume" = "42"`
		if canPassDouble {
			s.OK("fill_field", volume)
		} else {
			if a := s.Call("fill_field", volume); !a.IsError || !strings.Contains(a.Text, "cannot be set through accessibility") {
				t.Fatalf("fill_field on the slider on arm64: %s", a.Text)
			}
			set = `slider "Volume" = "10"`
		}
		read = s.Read(pid, set)

		name := s.Token(read, `textbox "Name"`)
		if a := s.OK("send_shortcut", map[string]any{"keys": []string{"ctrl", "a"}, "element_token": name}); conformance.Route(a) != "keyboard" {
			t.Fatalf("send_shortcut went by %q", conformance.Route(a))
		}
		// Keys for what the layout has, with Shift for capitals and
		// symbols, and text for the rest.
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

		a = s.OK("read_window", map[string]any{"pid": pid, "include_screenshot": true})
		if len(a.Images) != 1 {
			t.Fatalf("read_window gave no picture: %s", a.Text)
		}
		if w, h := conformance.PNGSize(t, a.Images[0]); w < 300 || h < 200 {
			t.Fatalf("the window's picture is %dx%d", w, h)
		}
		scr := screen()
		ew, eh := scr.W, scr.H // the core shrinks the longest side to 1568
		if long := max(scr.W, scr.H); long > 1568 {
			ew, eh = (scr.W*1568+long/2)/long, (scr.H*1568+long/2)/long
		}
		a = s.OK("read_screen", nil)
		if w, h := conformance.PNGSize(t, a.Images[0]); w != ew || h != eh {
			t.Fatalf("the screen's picture is %dx%d, want %dx%d for a %dx%d screen", w, h, ew, eh, scr.W, scr.H)
		}
		if a := s.Call("click_element", map[string]any{"x": 5000, "y": 5, "window_id": win}); !a.IsError || !strings.Contains(a.Text, "outside window") {
			t.Fatalf("a point outside the window: %s", a.Text)
		}
		if a := s.OK("find_apps", nil); !strings.Contains(a.Text, "running, pid") {
			t.Fatalf("find_apps: %s", a.Text)
		}
		conformance.CheckBeforeSubmit(t, b, pid)
		conformance.ProtectedField(t, b, pid)
		conformance.SelectText(t, b, pid)
		conformance.PasteText(t, b, pid)
		conformance.SetFilePath(t, b, pid, `textbox "File name:"`, `textbox "File name:"`)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		// A dropdown typed in, whose text box is its own child, reads as
		// typed in; a list that is not, though it takes a set, does not.
		read = s.Read(pid, `combobox "City"`)
		for line := range strings.SplitSeq(read, "\n") {
			switch {
			case strings.Contains(line, `combobox "City"`) && !strings.Contains(line, "editable"):
				t.Errorf("the dropdown typed in reads as not: %s", line)
			case strings.Contains(line, `combobox "Search By"`) && strings.Contains(line, "editable"):
				t.Errorf("the list not typed in reads as typed in: %s", line)
			}
		}
		conformance.ChooseOption(t, b, pid)
		conformance.Record(t, b, pid)
		conformance.Drag(t, b, pid, win)
		conformance.WindowActions(t, b, pid, win, "")
	})

	t.Run("Swing through the Java Access Bridge", func(t *testing.T) {
		s := conformance.New(t, b)
		pid, win := s.Window("Swing Fixture")
		closeOwned(t, win)
		read := s.Read(pid, `button "Press me"`)
		t.Logf("the Swing window's read:\n%s", read)
		if strings.Contains(read, "a Java app:") {
			t.Fatalf("read through UI Automation, not the bridge:\n%s", read)
		}
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Press me"`)})
		read = s.Read(pid, `text "pressed 1"`)
		s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": "Ada"})
		read = s.Read(pid, `textbox "Name" = "Ada"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `checkbox "Remember"`)})
		read = s.Read(pid, `~checkbox "Remember"[^(\n]*\([^)]*checked`)
		name := s.Token(read, `textbox "Name"`)
		s.OK("send_shortcut", map[string]any{"keys": []string{"ctrl", "a"}, "element_token": name})
		s.OK("type_keys", map[string]any{"element_token": name, "text": "héllo"})
		read = s.Read(pid, `textbox "Name" = "héllo"`)
		s.OK("double_click_element", map[string]any{"element_token": s.Token(read, `button "Press me"`)})
		s.Read(pid, `text "pressed 3"`)
		conformance.ReplaceFocused(t, b, pid, "Name") // the bridge's focused state
		conformance.ProtectedField(t, b, pid)
		conformance.SelectText(t, b, pid)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		conformance.ChooseOption(t, b, pid)
		// UI Automation gives a Java window's root alone at a point: the
		// recording reads the window whole through the bridge.
		conformance.Record(t, b, pid)
		conformance.Drag(t, b, pid, win)
		conformance.WindowActions(t, b, pid, win, "Details")
	})

	t.Run("Chrome", func(t *testing.T) {
		s := conformance.New(t, b)
		page := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(filepath.Join(td, "page.html"))}).String()
		profile, err := os.MkdirTemp("", "chrome-profile")
		if err != nil {
			t.Fatal(err)
		}
		chrome := "chrome.exe --no-first-run --no-default-browser-check --user-data-dir=" + profile
		a := s.OK("open_app", map[string]any{"launch_path": chrome, "urls": []string{page}})
		t.Logf("open_app: %s", a.Text)
		pid, _ := s.Window("Shop")
		t.Cleanup(func() {
			// Chrome holds its profile open until every one of its
			// processes has ended.
			exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
			time.Sleep(time.Second)
			os.RemoveAll(profile)
		})
		read := s.Read(pid, `button "Order"`)
		t.Logf("the page's read:\n%s", read)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Order"`)})
		read = s.Read(pid, "ordered 1")
		s.OK("type_keys", map[string]any{"element_token": s.Token(read, `textbox "Search"`), "text": "query 1"})
		read = s.Read(pid, `textbox "Search" = "query 1"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `checkbox "Agree"`)})
		s.Read(pid, `~checkbox "Agree"[^(\n]*\([^)]*checked`)
		// A browser's search box, replaced by Ctrl+A and text, which a
		// click to aim the text would otherwise add to.
		conformance.ReplaceFocused(t, b, pid, "Search")
		read = s.Read(pid, `link "Done link"`)
		s.OK("click_element", map[string]any{"element_token": s.Token(read, `link "Done link"`)})
		s.Read(pid, "linked")
		conformance.ProtectedField(t, b, pid)
		conformance.ReadTable(t, b, pid)
		conformance.WaitFor(t, b, pid)
		// The page's <select> is a dropdown, not a field typed in, though
		// Chrome says its value can be written; its search box is one, and
		// shows its HTML id.
		read = s.Read(pid, `combobox "Search By"`)
		for line := range strings.SplitSeq(read, "\n") {
			switch {
			case strings.Contains(line, `combobox "Search By"`) && strings.Contains(line, "editable"):
				t.Errorf("the page's dropdown reads as typed in: %s", line)
			case strings.Contains(line, `textbox "Search"`) && (!strings.Contains(line, "editable") || !strings.Contains(line, " #q")):
				t.Errorf("the page's search box reads without editable or its id #q: %s", line)
			}
		}
		conformance.ChooseOption(t, b, pid)
		// A page opened in the running browser gets a window of its own,
		// not a tab of the window it last used. A new tab beside it, which
		// Chrome loads at once as a page given in the background is not,
		// gives the window two tabs to switch between.
		s.OK("open_app", map[string]any{"launch_path": chrome, "urls": []string{page + "#board"}})
		_, board := s.Window("Board")
		s.OK("send_shortcut", map[string]any{"window_id": board, "keys": []string{"ctrl", "t"}})
		_, win := s.Window("New Tab")
		conformance.BrowserTabs(t, b, win)
	})

	t.Run("a Start Menu shortcut", func(t *testing.T) {
		for _, sc := range shortcuts() {
			if strings.EqualFold(sc.name, "Google Chrome") {
				target, _, ok := shortcutTarget(sc.path)
				if !ok || !strings.EqualFold(baseName(target), "chrome.exe") {
					t.Fatalf("the Google Chrome shortcut %s read as %q, %v", sc.path, target, ok)
				}
				return
			}
		}
		t.Skip("no Google Chrome shortcut on this computer")
	})

	// Emptying the clipboard after a paste empties only the driver's own
	// text: a copy the person made since is left there.
	t.Run("the clipboard", func(t *testing.T) {
		ctx := context.Background()
		if err := b.SetClipboard(ctx, "the driver's text"); err != nil {
			t.Fatal(err)
		}
		if err := putClipboard(ctx, "the person's copy"); err != nil { // as another app copies
			t.Fatal(err)
		}
		if err := b.SetClipboard(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if got := clipboardText(t); got != "the person's copy" {
			t.Errorf("the clipboard holds %q after the driver emptied its own text, want the person's copy", got)
		}
		if err := b.SetClipboard(ctx, "the driver's text"); err != nil {
			t.Fatal(err)
		}
		if err := b.SetClipboard(ctx, ""); err != nil {
			t.Fatal(err)
		}
		if got := clipboardText(t); got != "" {
			t.Errorf("the clipboard holds %q after the driver emptied its own text", got)
		}
	})
}

// procGetClipboardData is GetClipboardData, which the test alone needs:
// the driver never reads the clipboard.
var procGetClipboardData = user32.NewProc("GetClipboardData")

// clipboardText is the clipboard's Unicode text, "" when it holds none.
func clipboardText(t *testing.T) string {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, err := procOpenClipboard.Call(0); r == 0 {
		t.Fatalf("open the clipboard: %v", err)
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		t.Fatal("lock the clipboard's text")
	}
	defer procGlobalUnlock.Call(h)
	return sys.UTF16PtrToString((*uint16)(foreign(p)))
}
