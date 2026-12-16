// Tests for finding and opening apps.

package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFindAppsListsRunningAndInstalledApps checks that find_apps says which
// apps run (with their pid) and how to start the rest.
func TestFindAppsListsRunningAndInstalledApps(t *testing.T) {
	c := serveFake(t, newFake())
	want := "Notes (running, pid 100)\nBrowser (running, pid 200)\nFiles: C:\\Apps\\files.exe"
	if got := c.tool("find_apps", nil).text(); got != want {
		t.Errorf("find_apps answered\n%s\nwant\n%s", got, want)
	}
}

// TestOpenAppWaitsForItsWindow checks that open_app starts an app and waits
// for its window, so the next call can read it at once.
func TestOpenAppWaitsForItsWindow(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.tool("open_app", map[string]any{"name": "Files"})
	if r.IsError || !strings.Contains(r.text(), `window 20 "Files" pid 300`) || r.Structured["window_id"] != float64(20) {
		t.Errorf("open_app Files answered %q %v", r.text(), r.Structured)
	}
}

// TestOpeningARunningAppGivesItsWindow checks that an app already running,
// which opens no new window, gives its front window; and that a browser
// handed pages gives the window it opened them in.
func TestOpeningARunningAppGivesItsWindow(t *testing.T) {
	c := serveFake(t, newFake())
	if r := c.tool("open_app", map[string]any{"name": "Notes"}); !strings.Contains(r.text(), `pid 100 was running already: window 11 "Notes" is in front`) {
		t.Errorf("open_app Notes answered %q", r.text())
	}
	r := c.tool("open_app", map[string]any{"name": "Browser", "urls": []string{"https://example.com"}})
	if !strings.Contains(r.text(), `window 12 "Browser" is in front; the page opens in it`) {
		t.Errorf("open_app Browser with a page answered %q", r.text())
	}
}

// TestARunningAppWhoseLaunchNamesAnotherProcessGivesItsWindow checks an
// app running already whose launch gives no pid of the app, as a launch
// on the Mac may: once the app named is in front with no new window, its
// window is given at once. "Open Chrome" once waited ten seconds for a new
// window that never came.
func TestARunningAppWhoseLaunchNamesAnotherProcessGivesItsWindow(t *testing.T) {
	c := serveFake(t, newFake())
	began := time.Now()
	r := c.tool("open_app", map[string]any{"name": "Browser"})
	if !strings.Contains(r.text(), `pid 200 was running already: window 12 "Browser" is in front`) || time.Since(began) > 3*time.Second {
		t.Errorf("open_app Browser answered %q after %s", r.text(), time.Since(began).Round(time.Second))
	}
}

// TestAFileHandedToTheRunningAppGivesItsWindow checks that a launch whose
// program hands the file to the same app already running, as Excel does,
// gives that app's window once it shows the file, rather than waiting for
// a new window that never comes.
func TestAFileHandedToTheRunningAppGivesItsWindow(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.tool("open_app", map[string]any{"launch_path": `"C:\Apps\notes.exe" C:\docs\plan.txt`})
	if r.IsError || !strings.Contains(r.text(), `pid 100 was running already: window 11 "plan - Notes" is in front`) || r.Structured["window_id"] != float64(11) {
		t.Errorf("open_app with a file answered %q %v", r.text(), r.Structured)
	}
}

// TestOpenAppNeedsANameOrAPath checks the refusal of an open_app with
// nothing to start.
func TestOpenAppNeedsANameOrAPath(t *testing.T) {
	c := serveFake(t, newFake())
	if r := c.tool("open_app", nil); !r.IsError || !strings.Contains(r.text(), "name or launch_path required") {
		t.Errorf("open_app with nothing answered %q", r.text())
	}
}

// TestAppNamesMatchLoosely checks that app names match but for case,
// spaces, dots, dashes and underscores, and no further, as a backend finds
// an app by the name an agent gives.
func TestAppNamesMatchLoosely(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Windows Terminal", "WindowsTerminal", true},
		{"google-chrome", "Google Chrome", true},
		{"Notepad++", "Notepad", false},
		{"", "", false},
	} {
		if got := SameName(c.a, c.b); got != c.same {
			t.Errorf("SameName(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// TestAScriptIsToldFromAProgram checks Script, which a backend asks of
// what a name found on the PATH: a file whose ending runs it as a script,
// or one that starts "#!", is a script; a program is not.
func TestAScriptIsToldFromAProgram(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, p := range []string{write("npx.cmd", "@node %*"), write("run.BAT", "calc"), write("go.ps1", "calc"),
		write("npx", "#!/usr/bin/env node\nrequire('x')"), filepath.Join(dir, "missing.vbs")} {
		if !Script(p) {
			t.Errorf("%s is not taken for a script", p)
		}
	}
	for _, p := range []string{write("notepad.exe", "MZ\x90\x00"), write("gedit", "\x7fELF\x02")} {
		if Script(p) {
			t.Errorf("%s is taken for a script", p)
		}
	}
}
