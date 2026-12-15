// A test of the extension in Firefox itself: its link to the driver, and
// a page read and acted on through it. It runs when DRIVER_TEST_FIREFOX=1,
// with Firefox at FIREFOX_PATH or where the Developer Edition is usually
// installed on a Mac; a release Firefox loads no extension that is not
// signed.

//go:build !windows

package browser

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// firefoxPrefs let a profile made for the test load the extension from
// its own folder with no person to approve it, and ask nothing at start.
const firefoxPrefs = `user_pref("xpinstall.signatures.required", false);
user_pref("extensions.autoDisableScopes", 0);
user_pref("extensions.enabledScopes", 15);
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("datareporting.policy.dataSubmissionEnabled", false);
user_pref("toolkit.telemetry.reportingpolicy.firstRun", false);
user_pref("browser.aboutwelcome.enabled", false);
`

// served is the address of the test page on a web server of the test's
// own: a page of the web, as the pages a workflow works in are.
func served(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	return srv.URL + "/form.html"
}

// withFirefox starts Firefox, headless, on the page at url, with the
// extension in a profile of its own and the driver's program as its host,
// linked to a driver's end it returns.
func withFirefox(t *testing.T, url string) *Link {
	t.Helper()
	if os.Getenv("DRIVER_TEST_FIREFOX") != "1" {
		t.Skip("needs Firefox: set DRIVER_TEST_FIREFOX=1 to run it")
	}
	path := os.Getenv("FIREFOX_PATH")
	if path == "" {
		path = "/Applications/Firefox Developer Edition.app/Contents/MacOS/firefox"
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(t.TempDir(), "desktop-driver")
	if out, err := exec.Command("go", "build", "-o", host, filepath.Join(root, "cmd", "desktop-driver")).CombinedOutput(); err != nil {
		t.Fatalf("build the driver: %v\n%s", err, out)
	}
	// A home of its own, so Firefox finds the test's host and not one the
	// computer has installed, and a profile in it.
	home, err := os.MkdirTemp("", "osd-firefox")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 30 {
			if os.RemoveAll(home) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	manifest, _ := json.Marshal(map[string]any{"name": "run.openskydive.agent", "description": "the desktop driver", "path": host,
		"type": "stdio", "allowed_extensions": []string{"agent@openskydive.run"}})
	for _, dir := range []string{"Library/Application Support/Mozilla/NativeMessagingHosts", ".mozilla/native-messaging-hosts"} {
		os.MkdirAll(filepath.Join(home, dir), 0o700)
		if err := os.WriteFile(filepath.Join(home, dir, "run.openskydive.agent.json"), manifest, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(home, "profile")
	os.MkdirAll(filepath.Join(profile, "extensions"), 0o700)
	if err := os.WriteFile(filepath.Join(profile, "user.js"), []byte(firefoxPrefs), 0o600); err != nil {
		t.Fatal(err)
	}
	packed, err := os.Create(filepath.Join(profile, "extensions", "agent@openskydive.run.xpi"))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(packed)
	files, _ := filepath.Glob(filepath.Join(root, "extension", "*"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		w, _ := z.Create(filepath.Base(f))
		w.Write(b)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	packed.Close()

	sock := sockPath(t)
	l, err := Listen(sock, func(_ *Browser, e json.RawMessage) { t.Logf("event: %.300s", e) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	cmd := exec.Command(path, "--headless", "--no-remote", "--new-instance", "--profile", profile, url)
	cmd.Env = append(os.Environ(), "DRIVER_BROWSER_SOCKET="+sock, "HOME="+home, "CFFIXED_USER_HOME="+home, "MOZ_HEADLESS=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Firefox at %s: %v", path, err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return l
}

// TestFirefoxLinksTheExtensionAndReadsAPage checks the extension in
// Firefox: it reaches the driver through the host and says which browser
// it is; a page of the web is read through it, a field by its label and a
// password with no value; a value set as typing reaches the page's own
// handler; and the page's outline holds no secret. Firefox lets no
// extension into a page opened from a file, which is then read through
// accessibility, so the test serves its page.
func TestFirefoxLinksTheExtensionAndReadsAPage(t *testing.T) {
	l := withFirefox(t, served(t))
	for deadline := time.Now().Add(60 * time.Second); len(l.Browsers()) == 0; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("Firefox's extension never reached the driver")
		}
	}
	pages := NewPages(l, nil)
	ctx := context.Background()
	if got := pages.Browsers(ctx); len(got) != 1 || got[0] != "firefox" {
		t.Errorf("the browsers connected: %q", got)
	}
	w := desktop.Window{ID: 1, App: "firefox", Title: "Bank Accounts"}
	var root *desktop.Element
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		r, ok, err := pages.Tree(ctx, w)
		if ok && err == nil && find(r, named("textbox", "Account Name")) != nil {
			root = r
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the page was never read: %v, %v", ok, err)
		}
	}
	if pin := find(root, named("textbox", "PIN")); pin == nil || pin.Value != "" {
		t.Errorf("the PIN field read as %+v", pin)
	}
	if err := pages.SetValue(ctx, find(root, named("textbox", "Account Name")).Ref, "Payroll USD"); err != nil {
		t.Fatalf("set the name: %v", err)
	}
	shows(t, pages, w, "typed: Payroll USD")
	out, ok, err := pages.Outline(ctx, w)
	if !ok || err != nil || !strings.Contains(out, `<input id="name"`) || strings.Contains(out, "4412-9") {
		t.Errorf("the outline: %v, %v\n%s", ok, err, out)
	}
}
