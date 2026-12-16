// The tools that find and open apps.

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	// launchWait is how long open_app waits for a new window.
	launchWait = 10 * time.Second
	// reuseWait is how long open_app waits before taking a running app's
	// front window, since an app already running opens no new one.
	reuseWait = time.Second
)

// browsers are the apps that, already running, open pages given to them as
// tabs of their own window, under their own pid rather than the launcher's.
var browsers = map[string]bool{
	"chrome": true, "googlechrome": true, "chromium": true, "msedge": true, "microsoftedge": true, "edge": true,
	"firefox": true, "safari": true, "opera": true, "brave": true, "vivaldi": true, "browser": true,
}

// scriptEndings end the name of a file the system runs as a script when it
// is opened: through cmd.exe, PowerShell, the script hosts or an
// interpreter.
var scriptEndings = []string{".bat", ".cmd", ".ps1", ".psm1", ".vbs", ".vbe", ".js", ".jse", ".wsf", ".wsh", ".hta", ".msc",
	".sh", ".bash", ".zsh", ".command", ".py", ".pl", ".rb", ".scpt", ".applescript", ".msi", ".reg"}

// Script reports whether the file at path runs as a script: its ending
// says so, or it starts "#!". A backend asks it of a program found by name
// on the PATH, which is never a script, as a name such as "npx" there runs
// one with whatever arguments follow. A file that cannot be read counts as
// one, never as safe.
func Script(path string) bool {
	if slices.Contains(scriptEndings, strings.ToLower(filepath.Ext(path))) {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil {
		return false // shorter than two bytes: no "#!"
	}
	return bytes.Equal(head, []byte("#!"))
}

// IsBrowser reports whether app is a web browser, which the browser
// extension may read the pages of.
func IsBrowser(app string) bool {
	return browsers[nameKey(app)]
}

// SameName reports whether two names name one app: alike but for case,
// spaces, dots, dashes and underscores, so "Windows Terminal" finds
// "WindowsTerminal" (and "Notepad++" is still not "Notepad"). Backends use
// it too, to find an app by the name an agent gives.
func SameName(a, b string) bool {
	k := nameKey(a)
	return k != "" && k == nameKey(b)
}

// nameKey is a name with case, spaces, dots, dashes and underscores dropped.
func nameKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune(".-_", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// launchedApp is the app open_app starts: its name, else the program's
// file name in the launch path without its folder or ending, as
// `"C:\Program Files\…\EXCEL.EXE" C:\book.xlsx` starts EXCEL.
func launchedApp(name, launchPath string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	p := strings.TrimSpace(launchPath)
	if rest, ok := strings.CutPrefix(p, `"`); ok {
		p, _, _ = strings.Cut(rest, `"`)
	} else if i := strings.IndexByte(p, ' '); i >= 0 {
		p = p[:i]
	}
	p = p[strings.LastIndexAny(p, `\/`)+1:]
	return strings.TrimSuffix(p, filepath.Ext(p))
}

// loadIn loads urls into window id, through the extension of app, a
// browser, when it answers for that window, and brings the window to the
// front. It reports whether it loaded them; when not, as with no
// extension, the window gone or another app's, nothing was done. An error
// says they were loaded, but the window could not come to the front.
func (d *Driver) loadIn(ctx context.Context, id int64, app string, urls []string) (Window, bool, error) {
	if d.opts.Pages == nil {
		return Window{}, false, nil
	}
	w, err := d.window(ctx, id, 0)
	if err != nil || !IsBrowser(w.App) || !SameName(w.App, app) || !d.answersFor(ctx, w) {
		return Window{}, false, nil
	}
	if err := d.opts.Pages.Load(ctx, w, urls); err != nil {
		return Window{}, false, nil
	}
	return w, true, d.front(ctx, &w)
}

// findApps lists the running apps with their pid, and the installed ones
// with how to start them.
func (d *Driver) findApps(ctx context.Context, _ json.RawMessage) (*result, error) {
	apps, err := d.backend.Apps(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	if len(apps) == 0 {
		return &result{text: "no apps found", structured: map[string]any{"apps": apps}}, nil
	}
	lines := make([]string, 0, len(apps))
	for _, a := range apps {
		switch {
		case a.PID != 0:
			lines = append(lines, fmt.Sprintf("%s (running, pid %d)", a.Name, a.PID))
		case a.LaunchPath != "":
			lines = append(lines, fmt.Sprintf("%s: %s", a.Name, a.LaunchPath))
		default:
			lines = append(lines, a.Name)
		}
	}
	return &result{text: strings.Join(lines, "\n"), structured: map[string]any{"apps": apps}}, nil
}

// openApp starts an app and waits for its window, so the next call can read
// it at once.
//
// An app that was running already opens no new window: after a moment its
// front window is taken, by the pid started or the app's name, or, for a
// browser given pages, by its name, since it opens them in its own window
// under its own pid; or,
// for a program that hands a file to the same app running and ends, as
// Excel does, by that app's window showing the file's name ("Excel"
// becomes "plan - Excel").
//
// Given a browser's window (window_id) and pages, it loads them there
// instead (loadIn), when the browser's extension answers for that window,
// so a run that opens its start page before each row keeps one window.
func (d *Driver) openApp(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		Name       string   `json:"name"`
		LaunchPath string   `json:"launch_path"`
		URLs       []string `json:"urls"`
		WindowID   int64    `json:"window_id"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Name) == "" && strings.TrimSpace(a.LaunchPath) == "" {
		return nil, errors.New("name or launch_path required: find_apps lists both")
	}
	k, err := d.check(ctx, a.checkArgs, "", nil)
	if err != nil {
		return nil, err
	}
	app := launchedApp(a.Name, a.LaunchPath)
	if a.WindowID != 0 && len(a.URLs) > 0 {
		if w, ok, err := d.loadIn(ctx, a.WindowID, app, a.URLs); err != nil {
			return k.failed(routeLaunch, err)
		} else if ok {
			r := k.wrap(acted(fmt.Sprintf("loaded the page into window %d %s pid %d, its tab in front; it may still be loading", w.ID, clip(w.Title, lineWidth), w.PID), routeLaunch))
			r.structured["pid"], r.structured["window_id"] = w.PID, w.ID
			return r, nil
		}
	}
	before, err := d.backend.Windows(ctx)
	if err != nil {
		return nil, fmt.Errorf("list windows: %w", err)
	}
	had := map[int64]bool{}
	titles := map[int64]string{}
	for _, w := range before {
		had[w.ID] = true
		titles[w.ID] = w.Title
	}
	pid, err := d.backend.Launch(ctx, a.Name, a.LaunchPath, a.URLs)
	if err != nil {
		return k.failed(routeLaunch, fmt.Errorf("open %s: %w", strings.TrimSpace(a.Name+" "+a.LaunchPath), err))
	}
	opened := func(text string, structured map[string]any) (*result, error) {
		r := k.wrap(acted(text, routeLaunch))
		for key, v := range structured {
			r.structured[key] = v
		}
		return r, nil
	}
	start := time.Now()
	tab := len(a.URLs) > 0 && browsers[nameKey(a.Name)]
	for {
		ws, err := d.backend.Windows(ctx)
		if err != nil {
			return k.failed(routeLaunch, fmt.Errorf("list windows: %w", err))
		}
		// A new window, its own pid's first: a launcher that hands off to a
		// running process opens a window under another pid. For a page it is
		// the browser's own: another program may open a window meanwhile.
		var found *Window
		for i := range ws {
			if !had[ws[i].ID] && (!tab || SameName(ws[i].App, a.Name)) && (found == nil || (ws[i].PID == pid && found.PID != pid)) {
				found = &ws[i]
			}
		}
		if found != nil {
			return opened(fmt.Sprintf("started pid %d; window %d %s pid %d", pid, found.ID, clip(found.Title, lineWidth), found.PID),
				map[string]any{"pid": found.PID, "window_id": found.ID})
		}
		for _, w := range ws {
			handed := SameName(w.App, app) && w.Title != titles[w.ID]
			// A page opened in a browser that runs already opens no window,
			// and the browser need not be in front for it to load.
			inTab := tab && SameName(w.App, a.Name)
			// The app named in front counts too: a launch may give no pid
			// of the app, or another process's.
			named := a.Name != "" && SameName(w.App, a.Name)
			if time.Since(start) > reuseWait && (inTab || w.Focused && ((pid > 0 && w.PID == pid) || handed || named)) {
				text := fmt.Sprintf("pid %d was running already: window %d %s is in front", w.PID, w.ID, clip(w.Title, lineWidth))
				if !w.Focused {
					text = fmt.Sprintf("pid %d was running already: window %d %s", w.PID, w.ID, clip(w.Title, lineWidth))
				}
				if len(a.URLs) > 0 {
					text += "; the page opens in it, and may still be loading"
				}
				return opened(text, map[string]any{"pid": w.PID, "window_id": w.ID})
			}
		}
		if time.Since(start) > launchWait {
			return opened(fmt.Sprintf("started pid %d, but no new window appeared within %s: find_windows lists what is open", pid, launchWait),
				map[string]any{"pid": pid})
		}
		select {
		case <-ctx.Done():
			return k.failed(routeLaunch, ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
