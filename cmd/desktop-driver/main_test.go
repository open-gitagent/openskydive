// Tests for the driver's program: its commands and its settings.

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// env returns a getenv that answers from a map, as the environment would.
func env(vars map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		// Never this user's own browser socket, which a driver that runs
		// on this computer listens on.
		if k == "DRIVER_BROWSER_SOCKET" {
			return filepath.Join(os.TempDir(), "osd-driver-test.sock")
		}
		return ""
	}
}

// TestVersionPrintsTheBuild checks that version prints the version the build
// stamped, so Comm Head can report which driver runs.
func TestVersionPrintsTheBuild(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"version"}, env(nil), strings.NewReader(""), &out); err != nil || out.String() != version+"\n" {
		t.Errorf("version printed %q, %v", out.String(), err)
	}
}

// TestAnUnknownCommandShowsTheUsage checks that anything but mcp,
// browser-host, a browser's own way of starting its host, or version is
// refused with the usage.
func TestAnUnknownCommandShowsTheUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"serve"}, {"mcp", "extra"}, {"x.json"}} {
		if err := run(args, env(nil), strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: desktop-driver mcp | browser-host | version") {
			t.Errorf("run %v: %v", args, err)
		}
	}
}

// TestABrowserStartsTheHost checks that each browser's way of starting its
// native messaging host is taken as the host: Chrome's and Edge's
// extension origin, with Windows' window after it, and Firefox's manifest
// and extension id; and that the host ends once the browser closes its
// input.
func TestABrowserStartsTheHost(t *testing.T) {
	for _, args := range [][]string{
		{"browser-host"},
		{"chrome-extension://aolgjgifehloahplohbhbhklfgbdaifd/"},
		{"chrome-extension://aolgjgifehloahplohbhbhklfgbdaifd/", "--parent-window=0"},
		{"/Users/x/Library/Application Support/Mozilla/NativeMessagingHosts/run.openskydive.agent.json", "agent@openskydive.run"},
	} {
		sock := env(map[string]string{"DRIVER_BROWSER_SOCKET": "/nonexistent/b.sock"})
		if err := run(args, sock, strings.NewReader(""), &bytes.Buffer{}); err != nil {
			t.Errorf("run %v: %v", args, err)
		}
	}
}

// TestSettingsComeFromTheEnvironment checks that the settings are read from
// the environment, and that a value the driver does not know is refused
// rather than guessed: a typo must never loosen the check.
func TestSettingsComeFromTheEnvironment(t *testing.T) {
	o, err := optionsFrom(env(map[string]string{"DRIVER_VERIFY": "required", "DRIVER_SCREENSHOTS": "off"}))
	if err != nil || o != (desktop.Options{Verify: desktop.VerifyRequired, NoScreenshots: true}) {
		t.Errorf("options %+v, %v", o, err)
	}
	if o, err := optionsFrom(env(nil)); err != nil || o != (desktop.Options{}) {
		t.Errorf("default options %+v, %v", o, err)
	}
	for k, v := range map[string]string{"DRIVER_VERIFY": "lax", "DRIVER_SCREENSHOTS": "maybe"} {
		if _, err := optionsFrom(env(map[string]string{k: v})); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s=%s: %v, want an error naming %s", k, v, err, k)
		}
	}
}

// TestMCPSaysWhenThisSystemHasNoBackend checks that on a system with no
// backend moved in yet, the driver stops at once and says so, rather than
// serving tools that cannot act. The test takes the backend away itself, so
// it checks this on every system, Windows too.
func TestMCPSaysWhenThisSystemHasNoBackend(t *testing.T) {
	before := newBackend
	newBackend = nil
	t.Cleanup(func() { newBackend = before })
	err := run([]string{"mcp"}, env(nil), strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "no desktop backend for "+runtime.GOOS+" yet") {
		t.Errorf("mcp: %v", err)
	}
}

// closing is a backend that only records whether the program closed it,
// and answers err when it is. The driver never calls its other methods,
// since serving ends at once.
type closing struct {
	desktop.Backend
	closed bool
	err    error
}

// Close records that the program closed the backend.
func (c *closing) Close() error {
	c.closed = true
	return c.err
}

// TestMCPClosesItsBackendWhenServingEnds checks that the program closes a
// backend that can be closed once serving ends, so the Windows backend
// hands its Java elements back before the driver exits.
func TestMCPClosesItsBackendWhenServingEnds(t *testing.T) {
	b := &closing{}
	before := newBackend
	newBackend = func() (desktop.Backend, error) { return b, nil }
	t.Cleanup(func() { newBackend = before })
	if err := run([]string{"mcp"}, env(nil), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatalf("mcp: %v", err)
	}
	if !b.closed {
		t.Error("the backend was not closed when serving ended")
	}
}

// TestMCPSaysWhenItsBackendFailsToClose checks that a backend that could
// not hand everything back as it closed is reported, so a driver that
// served without a fault still says what it left behind.
func TestMCPSaysWhenItsBackendFailsToClose(t *testing.T) {
	b := &closing{err: errors.New("the Java Access Bridge did not finish")}
	before := newBackend
	newBackend = func() (desktop.Backend, error) { return b, nil }
	t.Cleanup(func() { newBackend = before })
	err := run([]string{"mcp"}, env(nil), strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "close the "+runtime.GOOS+" backend: the Java Access Bridge did not finish") {
		t.Errorf("mcp: %v", err)
	}
}
