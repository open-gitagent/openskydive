// The desktop driver's program: Comm Head starts it and talks to it over MCP
// on its stdin and stdout.

// Command desktop-driver serves the driver's tools to Comm Head:
//
//	desktop-driver mcp           serve the tools over MCP on stdin and stdout
//	desktop-driver browser-host  pass the browser extension's messages to the driver
//	desktop-driver version       print the version this build was stamped with
//
// A browser starts it as the extension's native messaging host with its
// own arguments, the extension's origin (Chrome, Edge) or the host's
// manifest and the extension's id (Firefox), which also mean browser-host.
//
// Its settings come from the environment: DRIVER_VERIFY (warn, required or
// off), DRIVER_SCREENSHOTS (on or off), and DRIVER_BROWSER_SOCKET, the
// socket the driver and the host meet at, this user's own when not set.
// Stdout carries MCP, or the host's messages, alone; errors go to stderr.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/desktop/browser"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// main runs the command, and exits non-zero when it fails. A panic in run
// is caught here too, once run has closed the backend, and ends the driver
// through exit with code 2, as the runtime's own exit could hang in the
// Java Access Bridge's unload on Windows. A panic in a tool call, or in
// reading what a person did while recording, runs on another goroutine:
// the driver's core answers it as that call's failure, or loses that one
// input, and goes on.
func main() {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(os.Stderr, "desktop-driver: panic: %v\n%s", p, debug.Stack())
			exit(2)
		}
	}()
	if err := run(os.Args[1:], os.Getenv, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "desktop-driver:", err)
		exit(1)
	}
	exit(0)
}

// run runs one command with its arguments, reading settings with getenv.
func run(args []string, getenv func(string) string, in io.Reader, out io.Writer) (err error) {
	switch {
	case len(args) == 1 && args[0] == "version":
		_, err = fmt.Fprintln(out, version)
		return err
	case startedByBrowser(args):
		path, err := browserSocket(getenv)
		if err != nil {
			return err
		}
		return browser.Host(context.Background(), in, out, path, time.Second)
	case len(args) != 1 || args[0] != "mcp":
		return errors.New("usage: desktop-driver mcp | browser-host | version")
	}
	opts, err := optionsFrom(getenv)
	if err != nil {
		return err
	}
	if newBackend == nil {
		return fmt.Errorf("no desktop backend for %s yet", runtime.GOOS)
	}
	b, err := newBackend()
	if err != nil {
		return fmt.Errorf("start the %s backend: %w", runtime.GOOS, err)
	}
	// The signals stay caught until the backend is closed, so a second
	// Ctrl+C while it closes does not end the driver half way.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A backend that holds something in the apps it read (the Windows
	// backend's Java elements) hands it back once serving ends.
	if c, ok := b.(io.Closer); ok {
		defer func() {
			if cerr := c.Close(); cerr != nil && err == nil {
				err = fmt.Errorf("close the %s backend: %w", runtime.GOOS, cerr)
			}
		}()
	}
	// The browser extension, when a browser has it, reads its pages; a
	// socket that cannot be opened leaves pages to accessibility alone.
	if path, err := browserSocket(getenv); err != nil {
		fmt.Fprintln(os.Stderr, "desktop-driver: pages are read through accessibility alone:", err)
	} else if link, err := browser.Listen(path, connected); err != nil {
		fmt.Fprintln(os.Stderr, "desktop-driver: pages are read through accessibility alone:", err)
	} else {
		defer link.Close()
		opts.Pages = browser.NewPages(link, b)
	}
	return desktop.Serve(ctx, desktop.New(b, opts), in, out, version)
}

// connected says in the driver's log, which Comm Head keeps, that a
// browser's extension has reached the driver: its hello event.
func connected(_ *browser.Browser, event json.RawMessage) {
	var e struct {
		Event, Browser, Version string
	}
	if json.Unmarshal(event, &e) == nil && e.Event == "hello" {
		fmt.Fprintf(os.Stderr, "desktop-driver: the browser extension %s is connected, in %s\n", e.Version, e.Browser)
	}
}

// startedByBrowser reports whether args are a browser's for its native
// messaging host: "browser-host", Chrome's and Edge's extension origin
// ("chrome-extension://…/", with Windows' --parent-window after it), or
// Firefox's host manifest and extension id.
func startedByBrowser(args []string) bool {
	switch {
	case len(args) == 0:
		return false
	case args[0] == "browser-host", strings.HasPrefix(args[0], "chrome-extension://"):
		return true
	}
	return len(args) == 2 && strings.HasSuffix(args[0], ".json") && strings.Contains(args[1], "@")
}

// browserSocket is where the driver and the browser host meet:
// DRIVER_BROWSER_SOCKET, or this user's own socket.
func browserSocket(getenv func(string) string) (string, error) {
	if p := getenv("DRIVER_BROWSER_SOCKET"); p != "" {
		return p, nil
	}
	return browser.SocketPath()
}

// optionsFrom reads the driver's settings from the environment. A value it
// does not know is refused, never guessed: a typo must not loosen the
// check before an action that may submit.
func optionsFrom(getenv func(string) string) (desktop.Options, error) {
	var o desktop.Options
	switch v := getenv("DRIVER_VERIFY"); v {
	case "", desktop.VerifyWarn, desktop.VerifyRequired, desktop.VerifyOff:
		o.Verify = v
	default:
		return o, fmt.Errorf("DRIVER_VERIFY is %q: use warn, required or off", v)
	}
	switch v := getenv("DRIVER_SCREENSHOTS"); v {
	case "", "on":
	case "off":
		o.NoScreenshots = true
	default:
		return o, fmt.Errorf("DRIVER_SCREENSHOTS is %q: use on or off", v)
	}
	return o, nil
}
