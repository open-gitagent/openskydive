// The rules the extension's own files must keep, as ADR 0014 sets them:
// nothing that signs a person in is read, and no page commands it; and
// each function of the page's reader has a name of its own.

package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// permissions are all the extension may ask for: its host, a script put
// in a page, and its own entries in the right-click menu. Any other, as
// cookies, the network's requests, the debugger or history, reaches what
// signs a person in or what they did. Not even the tabs': the leave to
// read every page already gives each page's title and address, and the
// tabs' would add those of the browser's own pages.
var permissions = []string{"nativeMessaging", "scripting", "contextMenus"}

// forbiddenKeys are the manifest's keys that let a page or another
// extension reach the extension, or its files.
var forbiddenKeys = []string{"optional_permissions", "optional_host_permissions", "externally_connectable",
	"web_accessible_resources", "content_security_policy"}

// forbiddenCalls are what the extension's scripts never hold: a page's
// cookies or storage, the network's requests, the debugger, a script in
// the page's own world, and a way for a page or another extension to
// command it.
var forbiddenCalls = []string{"cookie", "localStorage", "sessionStorage", "indexedDB", "webRequest", "debugger",
	"onMessageExternal", "onConnectExternal", `"message"`, `'message'`, "getAllResponseHeaders", "Authorization",
	"XMLHttpRequest", "WebSocket", "sendBeacon", "eval(", "new Function"}

// pageWorld is a script put in the page's own world, where the page's
// scripts could reach it, in place of the extension's isolated one.
var pageWorld = regexp.MustCompile(`world\s*:\s*["']MAIN`)

// ownFile is the only thing the extension fetches, one of its own files;
// toHost the only message it posts, to its host's port.
const (
	ownFile = "fetch(chrome.runtime.getURL("
	toHost  = "port?.postMessage("
)

// TestTheExtensionNeverReadsWhatSignsAPersonIn checks the extension's
// manifest and every script it holds against the rules: no permission but
// the three it needs; no read of a cookie, a page's storage or a request's
// header; nothing fetched but its own files; and nothing that lets a page
// or another extension send it a command.
func TestTheExtensionNeverReadsWhatSignsAPersonIn(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "extension")
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("the manifest: %v", err)
	}
	var asked []string
	for _, p := range m["permissions"].([]any) {
		asked = append(asked, p.(string))
	}
	if !slices.Equal(asked, permissions) {
		t.Errorf("the manifest asks for %q, want %q alone", asked, permissions)
	}
	for _, key := range forbiddenKeys {
		if _, ok := m[key]; ok {
			t.Errorf("the manifest has %s", key)
		}
	}
	scripts, err := filepath.Glob(filepath.Join(dir, "*.js"))
	if err != nil || len(scripts) == 0 {
		t.Fatalf("no scripts found in %s: %v", dir, err)
	}
	for _, f := range scripts {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range forbiddenCalls {
			if strings.Contains(string(src), call) {
				t.Errorf("%s holds %s", filepath.Base(f), call)
			}
		}
		if pageWorld.Match(src) {
			t.Errorf("%s puts a script in the page's own world", filepath.Base(f))
		}
		if strings.Count(string(src), "fetch(") != strings.Count(string(src), ownFile) {
			t.Errorf("%s fetches something other than the extension's own files", filepath.Base(f))
		}
		if strings.Count(string(src), "postMessage(") != strings.Count(string(src), toHost) {
			t.Errorf("%s posts a message to something other than its host", filepath.Base(f))
		}
	}
}

// boxOnly is a listener that only takes the box away, which a page's own
// event may do: it tells no step.
var boxOnly = regexp.MustCompile(`addEventListener\("\w+", hideBox[,)]`)

// TestTheRecorderTakesOnlyEventsTheBrowserMade checks that every event the
// page reader listens for, but those that only take its box away, goes
// through listen, or checks on its own line as listen does, taking only
// an event the browser itself made
// (isTrusted): a page's own script, dispatching a pagehide of its own,
// cannot make the recorder tell a step.
func TestTheRecorderTakesOnlyEventsTheBrowserMade(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "extension", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	trusted := 0
	for i, line := range strings.Split(string(src), "\n") {
		switch {
		case strings.Contains(line, "const h = (e) => recording && e.isTrusted && f(e);"):
			trusted++ // the listen helper's handler, on a line of its own
		case !strings.Contains(line, "addEventListener("), boxOnly.MatchString(line):
		case strings.Contains(line, "addEventListener(type, h, LISTENING)"), strings.Contains(line, `addEventListener("mousedown", heard.at(-1)[1], LISTENING)`):
			// The listen helper's and a heard listener's own adding, each
			// of a handler checked above.
		case strings.Contains(line, "(e) => recording && e.isTrusted &&"), strings.Contains(line, "(e) => e.isTrusted && "):
			// A listener of its own, as the navigation's or a press's
			// watch, that checks too.
		default:
			t.Errorf("page.js:%d listens to an event a page's script can make: %s", i+1, strings.TrimSpace(line))
		}
	}
	if trusted != 1 {
		t.Errorf("page.js has %d listen helpers that check isTrusted, want 1", trusted)
	}
}

// declared is a function's declaration in a script, by its name.
var declared = regexp.MustCompile(`(?m)^\s*(?:async\s+)?function\s+(\w+)\s*\(`)

// TestThePageReaderNamesEachFunctionOnce checks that no two functions of
// the page's reader share a name: all sit in one scope, where the later
// silently takes the earlier's place, so a call meant for one runs the
// other.
func TestThePageReaderNamesEachFunctionOnce(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "extension", "page.js"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range declared.FindAllStringSubmatch(string(b), -1) {
		if seen[m[1]] {
			t.Errorf("function %s is declared twice", m[1])
		}
		seen[m[1]] = true
	}
	if len(seen) < 50 {
		t.Errorf("found only %d functions: the pattern no longer finds them", len(seen))
	}
}
