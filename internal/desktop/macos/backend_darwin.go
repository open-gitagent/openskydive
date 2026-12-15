// The macOS backend: what the driver core asks a system for, done on macOS
// through the calls in native_darwin.m.

package macos

// #cgo CFLAGS: -x objective-c -fobjc-arc
// #cgo LDFLAGS: -framework AppKit -framework ApplicationServices -framework CoreGraphics -framework Foundation
// #include <stdlib.h>
// #include "native.h"
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// Backend drives the Mac it runs on.
type Backend struct {
	mu        sync.Mutex
	woke      map[int]bool              // apps asked before to publish their elements
	enhanced  map[int]bool              // apps showing a page, asked to publish all they know
	maximised map[int64]maximisedWindow // windows the driver maximised, by id
	shots     string                    // this driver's own folder for screenshots
	lock      *os.File                  // held on shots while the driver runs
	copied    int64                     // the clipboard's change count once the driver put its text there
	holding   bool                      // whether the clipboard may still hold the driver's text
}

// maximisedWindow is a window the driver maximised: its frame before, to
// restore it to, and as maximised, which it is while it keeps that frame.
type maximisedWindow struct{ before, after desktop.Rect }

var (
	_ desktop.Backend     = (*Backend)(nil)
	_ desktop.Releaser    = (*Backend)(nil)
	_ desktop.TableReader = (*Backend)(nil)
)

const (
	axTimeout  = 4.0 // seconds one Accessibility call may wait on an app
	maxNodes   = 3000
	maxDepth   = 80
	maxWindows = 256
	firstWake  = time.Second            // how long an app asked the first time takes to publish a page
	pageWake   = 2 * time.Second        // how long a read waits for a page to fill in
	pageStep   = 200 * time.Millisecond // between those reads
	sparse     = 8                      // elements so few that a large window's page has not filled in
)

var (
	errNoAccess = errors.New("macOS has not given this program Accessibility access: open System Settings > " +
		"Privacy & Security > Accessibility, switch it on for the app that runs the driver (Terminal, or Comm Head), then try again")
	errNoCapture = errors.New("macOS has not given this program Screen Recording access: open System Settings > " +
		"Privacy & Security > Screen & System Audio Recording, switch it on for the app that runs the driver, then restart it")
)

// New readies the Accessibility API and the driver's own folder for
// screenshots.
func New() (*Backend, error) {
	C.mac_init(C.double(axTimeout))
	shots, lock, err := openShots()
	if err != nil {
		return nil, fmt.Errorf("make a folder for screenshots: %w", err)
	}
	return &Backend{woke: map[int]bool{}, enhanced: map[int]bool{}, maximised: map[int64]maximisedWindow{}, shots: shots, lock: lock}, nil
}

// Close removes the driver's folder for screenshots. Elements are given
// back as the core lets go of them.
func (b *Backend) Close() error {
	err := os.RemoveAll(b.shots)
	b.lock.Close()
	return err
}

// shotsRoot holds one folder for each running driver's screenshots.
// screencapture writes only to a file (it refuses a pipe), so a picture is
// on disk between its capture and its read: in a folder only this user
// reads, which the driver locks while it runs and removes when it stops. A
// driver killed while it captures leaves its folder, and the next driver's
// start removes every folder whose lock is free.
func shotsRoot() string { return filepath.Join(os.TempDir(), "desktop-driver-shots") }

// openShots removes the folders of drivers that are gone, and makes this
// driver's, locked until its process ends. A folder made in the last
// minute is left alone: its driver may be starting, not yet holding its
// lock.
func openShots() (string, *os.File, error) {
	root := shotsRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", nil, err
	}
	old, err := os.ReadDir(root)
	if err != nil {
		return "", nil, err
	}
	for _, e := range old {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) < time.Minute {
			continue
		}
		p := filepath.Join(root, e.Name())
		if f, err := os.Open(p); err == nil {
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
				os.RemoveAll(p) // its driver is gone
			}
			f.Close()
		}
	}
	dir, err := os.MkdirTemp(root, "")
	if err != nil {
		return "", nil, err
	}
	lock, err := os.Open(dir)
	if err == nil {
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			lock.Close()
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	return dir, lock, nil
}

// trusted answers errNoAccess, after macOS's own prompt, when this program
// has no Accessibility access.
func trusted() error {
	if C.mac_trusted(0) == 0 {
		C.mac_trusted(1)
		return errNoAccess
	}
	return nil
}

// axRef is an element's handle: a retained AXUIElementRef, and its role.
type axRef struct {
	p    unsafe.Pointer
	role string
}

// axErr turns an Accessibility API error into the core's, saying what
// failed.
func axErr(code C.int, what string) error {
	switch code {
	case 0:
		return nil
	case C.mac_no_action:
		return desktop.ErrNoAction
	case C.mac_gone:
		return desktop.ErrGone
	case C.mac_no_answer:
		return fmt.Errorf("%s: the app did not answer in %vs (it may be busy or hung)", what, axTimeout)
	case C.mac_no_access:
		return errNoAccess
	}
	return fmt.Errorf("%s: Accessibility error %d", what, int(code))
}

// goStr is a C string in a fixed array as Go's.
func goStr(c []C.char) string { return C.GoString(&c[0]) }

// rect rounds a frame in points to whole points.
func rect(x, y, w, h C.double) desktop.Rect {
	return desktop.Rect{X: int(math.Round(float64(x))), Y: int(math.Round(float64(y))), W: int(math.Round(float64(w))), H: int(math.Round(float64(h)))}
}

// Windows lists the windows people work in, front to back. A window on
// another desktop, or of a hidden app, is listed too, so it is not taken
// for closed; a read brings it into view.
func (b *Backend) Windows(context.Context) ([]desktop.Window, error) {
	buf := make([]C.mac_window, maxWindows)
	n := int(C.mac_windows(&buf[0], C.int(len(buf))))
	front := int(C.mac_frontmost_pid())
	focused := int64(C.mac_focused_window(C.int(front)))
	out := make([]desktop.Window, 0, n)
	marked := false
	for _, w := range buf[:n] {
		win := desktop.Window{ID: int64(w.id), PID: int(w.pid), App: goStr(w.owner[:]), Title: goStr(w.title[:]), Minimized: w.minimized != 0}
		if !win.Minimized {
			win.Bounds = rect(w.x, w.y, w.w, w.h)
		}
		if !marked && win.PID == front && !win.Minimized && w.offscreen == 0 && (focused == 0 || win.ID == focused) {
			win.Focused, marked = true, true
		}
		b.mu.Lock()
		m, ok := b.maximised[win.ID]
		b.mu.Unlock()
		win.Maximized = ok && !win.Minimized && win.Bounds == m.after
		out = append(out, win)
	}
	return out, nil
}

// windowErr is a window action's error, as the core's: a close of a window
// with no close button says so.
func windowErr(code C.int, w desktop.Window, what string) error {
	if code == C.mac_no_action && what == "close" {
		return fmt.Errorf("window %d has no close button", w.ID)
	}
	return axErr(code, what+" the window")
}

// windowFrame is a window's frame as the Accessibility API gives it.
func windowFrame(w desktop.Window) (desktop.Rect, error) {
	el := C.mac_window_element(C.int(w.PID), C.long(w.ID))
	if el == nil {
		return desktop.Rect{}, fmt.Errorf("window %d is not reachable through Accessibility", w.ID)
	}
	defer C.mac_release(el)
	var x, y, wd, h C.double
	if err := axErr(C.mac_bounds(el, &x, &y, &wd, &h), "read the window's frame"); err != nil {
		return desktop.Rect{}, err
	}
	return rect(x, y, wd, h), nil
}

// SetWindowState minimises and restores a window as its title bar does;
// restore also leaves full screen. A Mac has no maximised state of its own
// (what its green button does differs by app), so maximise fills the
// visible part of the window's display, the menu bar and the Dock left
// out, and restore puts back the frame it had. The driver keeps that frame,
// and lists the window as maximised while it has the frame it was given.
func (b *Backend) SetWindowState(_ context.Context, w desktop.Window, state string) error {
	if err := trusted(); err != nil {
		return err
	}
	if state == "minimize" {
		return windowErr(C.mac_window_act(C.int(w.PID), C.long(w.ID), C.mac_minimize), w, "minimize")
	}
	if err := windowErr(C.mac_window_act(C.int(w.PID), C.long(w.ID), C.mac_restore), w, "restore"); err != nil {
		return err
	}
	b.mu.Lock()
	m, wasMaximised := b.maximised[w.ID]
	b.mu.Unlock()
	if state == "restore" {
		// A window maximised, then minimised, comes back maximised: a
		// restore puts back its frame from before, as from maximised.
		if !wasMaximised {
			return nil
		}
		b.mu.Lock()
		delete(b.maximised, w.ID)
		b.mu.Unlock()
		return b.setFrame(w, m.before)
	}
	before, err := windowFrame(w)
	if err != nil {
		return err
	}
	if wasMaximised {
		before = m.before
	}
	var x, y, wd, h C.double
	if C.mac_visible_frame(C.double(before.X+before.W/2), C.double(before.Y+before.H/2), &x, &y, &wd, &h) != 0 {
		return errors.New("macOS lists no display to fill")
	}
	after := rect(x, y, wd, h)
	b.mu.Lock()
	b.maximised[w.ID] = maximisedWindow{before, after}
	b.mu.Unlock()
	return b.setFrame(w, after)
}

// PlaceWindow sets a window's frame; a window the driver maximised is no
// longer so.
func (b *Backend) PlaceWindow(_ context.Context, w desktop.Window, r desktop.Rect) error {
	if err := trusted(); err != nil {
		return err
	}
	b.mu.Lock()
	delete(b.maximised, w.ID)
	b.mu.Unlock()
	return b.setFrame(w, r)
}

// setFrame moves and sizes a window through the Accessibility API.
func (b *Backend) setFrame(w desktop.Window, r desktop.Rect) error {
	return windowErr(C.mac_window_frame(C.int(w.PID), C.long(w.ID), C.double(r.X), C.double(r.Y), C.double(r.W), C.double(r.H)), w, "move")
}

// CloseWindow presses the window's close button, as a person does, so its
// app may ask first whether to save.
func (b *Backend) CloseWindow(_ context.Context, w desktop.Window) error {
	if err := trusted(); err != nil {
		return err
	}
	return windowErr(C.mac_window_act(C.int(w.PID), C.long(w.ID), C.mac_close), w, "close")
}

// Drag drags with the left button: a press, moves with the button held (an
// app sees a drag only as those, never as plain moves), and a release. A
// drag stopped before its end goes back to its first point before the
// button goes up, so nothing is dropped where it was not aimed.
func (b *Backend) Drag(ctx context.Context, path [][2]int, step, hold time.Duration) error {
	if err := trusted(); err != nil {
		return err
	}
	if len(path) < 2 {
		return errors.New("a drag needs two points")
	}
	at := func(p [2]int, kind C.int) error {
		if C.mac_mouse(C.double(p[0]), C.double(p[1]), kind) != 0 {
			return errors.New("macOS refused the drag")
		}
		return nil
	}
	if C.mac_move(C.double(path[0][0]), C.double(path[0][1])) != 0 {
		return errors.New("macOS refused to move the pointer")
	}
	time.Sleep(20 * time.Millisecond)
	if err := at(path[0], C.mac_button_down); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			at(path[0], C.mac_button_held)
			at(path[0], C.mac_button_up)
		}
	}()
	wait := func(d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	if err := wait(hold); err != nil {
		return err
	}
	for _, p := range path[1:] {
		if err := at(p, C.mac_button_held); err != nil {
			return err
		}
		if err := wait(step); err != nil {
			return err
		}
	}
	if err := wait(hold); err != nil {
		return err
	}
	err := at(path[len(path)-1], C.mac_button_up)
	done = err == nil
	return err
}

// appDirs are the folders installed apps live in.
func appDirs() []string {
	dirs := []string{"/Applications", "/Applications/Utilities", "/System/Applications", "/System/Applications/Utilities"}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "Applications"))
	}
	return dirs
}

// installed lists the installed apps, by name, each with its bundle as
// its launch path.
func installed() []desktop.App {
	var out []desktop.App
	for _, d := range appDirs() {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".app") {
				out = append(out, desktop.App{Name: strings.TrimSuffix(e.Name(), ".app"), LaunchPath: filepath.Join(d, e.Name())})
			}
		}
	}
	slices.SortFunc(out, func(a, b desktop.App) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// Apps lists the running apps, then the installed ones.
func (b *Backend) Apps(context.Context) ([]desktop.App, error) {
	buf := make([]C.mac_app, 512)
	n := int(C.mac_running_apps(&buf[0], C.int(len(buf))))
	var out []desktop.App
	for _, a := range buf[:n] {
		out = append(out, desktop.App{Name: goStr(a.name[:]), PID: int(a.pid)})
	}
	return append(out, installed()...), nil
}

// Launch opens an app through Launch Services (open), as a double click
// does: a launch path is an app bundle, a program (spaces and all, as in
// ".../Google Chrome.app/Contents/MacOS/Google Chrome"), or a command with
// its arguments; a name is looked up among the installed apps or left to
// Launch Services. A program or command runs as the driver's child.
func (b *Backend) Launch(ctx context.Context, name, launchPath string, urls []string) (int, error) {
	var args []string
	switch p := strings.TrimSpace(launchPath); {
	case p != "":
		fi, err := os.Stat(p)
		if err == nil && fi.IsDir() {
			args = append(args, "-a", p)
		} else {
			f := []string{p}
			if err != nil {
				f = strings.Fields(p)
			}
			cmd := exec.Command(f[0], append(f[1:], urls...)...)
			if err := cmd.Start(); err != nil {
				return 0, fmt.Errorf("start %s: %w", f[0], err)
			}
			go cmd.Wait()
			return cmd.Process.Pid, nil
		}
	default:
		path := ""
		for _, a := range installed() {
			if desktop.SameName(a.Name, name) {
				path = a.LaunchPath
				break
			}
		}
		if path == "" {
			path = strings.TrimSpace(name)
		}
		args = append(args, "-a", path)
	}
	args = append(args, urls...)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "open", args...).CombinedOutput(); err != nil {
		return 0, fmt.Errorf("open %q (find_apps lists the installed apps): %w: %s", name+launchPath, err, strings.TrimSpace(string(out)))
	}
	// open names no process: the app's is the one running from its bundle,
	// which a new app starts a moment after open returns.
	if fi, err := os.Stat(args[1]); err != nil || !fi.IsDir() {
		return 0, nil
	}
	bundle := C.CString(args[1])
	defer C.free(unsafe.Pointer(bundle))
	for end := time.Now().Add(2 * time.Second); ; {
		if pid := int(C.mac_bundle_pid(bundle)); pid > 0 || time.Now().After(end) {
			return pid, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Activate brings a window to the front and gives it the focus, and waits
// until its app is in front with it as the focused window. macOS may
// refuse to bring an app forward while a person works in another, so
// after a moment it asks Launch Services, as a click in the Dock does.
func (b *Backend) Activate(ctx context.Context, w desktop.Window) error {
	if err := trusted(); err != nil {
		return err
	}
	if code := C.mac_activate(C.int(w.PID), C.long(w.ID)); code != 0 {
		return axErr(code, "bring the window to the front")
	}
	asked := time.Now()
	for {
		if focused := int64(C.mac_focused_window(C.int(w.PID))); int(C.mac_frontmost_pid()) == w.PID && (focused == w.ID || focused == 0) {
			return nil
		}
		if !asked.IsZero() && time.Since(asked) > 400*time.Millisecond {
			asked = time.Time{}
			var buf [1024]C.char
			if C.mac_pid_bundle(C.int(w.PID), &buf[0], C.int(len(buf))) == 0 {
				exec.CommandContext(ctx, "open", "-a", C.GoString(&buf[0])).Run()
				C.mac_activate(C.int(w.PID), C.long(w.ID))
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("window %d did not come to the front", w.ID)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// Tree reads a window's elements. Its app is first asked to publish them,
// as Chromium and Electron apps publish a page's only to a reader they
// notice; the first time, the read waits a second for the page to come.
// It is asked at every read, as an app that just started may not hear the
// first. A read with no page yet, or with almost nothing, is read again
// until the page shows or pageWake has passed. A window on another
// desktop, or of a hidden app, has no elements until it is in view, so it
// is brought into view first.
func (b *Backend) Tree(ctx context.Context, w desktop.Window) (*desktop.Element, error) {
	if err := trusted(); err != nil {
		return nil, err
	}
	C.mac_wake(C.int(w.PID))
	b.mu.Lock()
	fresh := !b.woke[w.PID]
	b.woke[w.PID] = true
	b.mu.Unlock()
	if fresh {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(firstWake):
		}
	}
	if !w.Minimized && C.mac_window_onscreen(C.long(w.ID)) == 0 {
		actx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := b.Activate(actx, w)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("window %d is out of view (on another desktop, or its app hidden) and did not come into view: %w", w.ID, err)
		}
		// The desktop slides in, and the window has elements once it is
		// there.
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if el := C.mac_window_element(C.int(w.PID), C.long(w.ID)); el != nil {
				C.mac_release(el)
				break
			}
		}
	}
	root, count, err := b.read(w)
	// A window moving between desktops has no elements for a moment.
	for end := time.Now().Add(1500 * time.Millisecond); err != nil && C.mac_window_onscreen(C.long(w.ID)) >= 0 && time.Now().Before(end) && ctx.Err() == nil; {
		time.Sleep(100 * time.Millisecond)
		root, count, err = b.read(w)
	}
	if err != nil && C.mac_window_onscreen(C.long(w.ID)) >= 0 {
		return nil, fmt.Errorf("window %d is open but cannot be read right now (it may be moving between desktops): read it again", w.ID)
	}
	if err != nil {
		return nil, err
	}
	if b.enhance(w.PID, root) {
		// The values it leaves out until asked come a moment later.
		time.Sleep(pageStep)
		if again, n, err := b.read(w); err == nil {
			b.Release(refs(root))
			root, count = again, n
		}
	}
	for waited := time.Duration(0); waited < pageWake && (emptyPage(root) || (count <= sparse && w.Bounds.W >= 300 && w.Bounds.H >= 200)); waited += pageStep {
		if ctx.Err() != nil {
			break
		}
		time.Sleep(pageStep)
		again, n, err := b.read(w)
		if err != nil {
			break
		}
		b.Release(refs(root))
		root, count = again, n
	}
	return root, nil
}

// enhance asks an app whose window shows a web page to publish all it
// knows, once, and reports whether it asked now: Chrome leaves a
// checkbox's state out otherwise. Only such apps are asked, as some others
// move and size their windows slowly while they do it.
func (b *Backend) enhance(pid int, root *desktop.Element) bool {
	if !hasPage(root) {
		return false
	}
	b.mu.Lock()
	fresh := !b.enhanced[pid]
	b.enhanced[pid] = true
	b.mu.Unlock()
	if fresh {
		C.mac_enhance(C.int(pid))
	}
	return fresh
}

// hasPage reports whether a read holds a web page.
func hasPage(e *desktop.Element) bool {
	return e.Role == "document" || slices.ContainsFunc(e.Children, hasPage)
}

// read is one read of a window's whole tree, and how many elements it has.
func (b *Backend) read(w desktop.Window) (*desktop.Element, int, error) {
	el := C.mac_window_element(C.int(w.PID), C.long(w.ID))
	if el == nil {
		return nil, 0, fmt.Errorf("window %d is closed or cannot be read: find_windows lists the open ones", w.ID)
	}
	defer C.mac_release(el)
	buf := make([]C.mac_node, maxNodes)
	n := int(C.mac_read(el, &buf[0], C.int(len(buf)), C.int(maxDepth)))
	if n == 0 {
		return nil, 0, fmt.Errorf("window %d has no elements to read", w.ID)
	}
	elements := make([]*desktop.Element, n)
	for i := range buf[:n] {
		elements[i] = element(&buf[i])
	}
	root := elements[0]
	root.Role, root.Name = "window", w.Title
	for i := 1; i < n; i++ {
		if p := int(buf[i].parent); p >= 0 && p < i {
			elements[p].Children = append(elements[p].Children, elements[i])
		}
	}
	b.nameCells(root)
	b.markHeaders(root)
	if n >= maxNodes {
		root.Children = append(root.Children, &desktop.Element{Role: "note", Name: fmt.Sprintf("the window has more than %d elements and only the first %d are listed: narrow with query", maxNodes, maxNodes)})
	}
	return root, n, nil
}

// cellRoles are the roles of a table's cells.
var cellRoles = map[string]bool{"cell": true, "gridcell": true, "columnheader": true, "rowheader": true}

// nameCells gives each cell with no name of its own, and one text and
// nothing else inside it, that text's words, as Chrome on a Mac gives a
// page's cells: the cell then reads as "Globex", with its token. The text,
// now said twice, is handed back.
func (b *Backend) nameCells(e *desktop.Element) {
	for _, c := range e.Children {
		b.nameCells(c)
	}
	if !cellRoles[e.Role] || e.Name != "" || len(e.Children) != 1 {
		return
	}
	if t := e.Children[0]; t.Role == "text" && len(t.Children) == 0 && t.Name != "" {
		e.Name, e.Children = t.Name, nil
		b.Release([]any{t.Ref})
	}
}

// markHeaders finds the header row of each table that holds, beside its
// rows, a group of cells with its first row's words, as Chrome on a Mac
// gives a page's table its header twice: the first row's cells become
// column headers, and the group, said twice, is handed back.
func (b *Backend) markHeaders(e *desktop.Element) {
	for _, c := range e.Children {
		b.markHeaders(c)
	}
	if e.Role != "table" {
		return
	}
	first := slices.IndexFunc(e.Children, func(c *desktop.Element) bool { return c.Role == "row" })
	group := slices.IndexFunc(e.Children, func(c *desktop.Element) bool {
		return c.Role == "group" && len(c.Children) > 0 && !slices.ContainsFunc(c.Children, func(x *desktop.Element) bool { return !cellRoles[x.Role] })
	})
	if first < 0 || group < 0 || !slices.Equal(names(e.Children[first].Children), names(e.Children[group].Children)) {
		return
	}
	for _, c := range e.Children[first].Children {
		c.Role = "columnheader"
	}
	b.Release(refs(e.Children[group]))
	e.Children = slices.Delete(e.Children, group, group+1)
}

// names are the names of elements, in order.
func names(es []*desktop.Element) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Name
	}
	return out
}

// element is one element of a read, as the core's. A static text keeps its
// words in its value, so they become its name; a title bar's buttons get
// the names AppKit leaves out.
func element(c *C.mac_node) *desktop.Element {
	ax, sub := goStr(c.role[:]), goStr(c.subrole[:])
	r := role(ax, sub)
	e := &desktop.Element{Role: r, Name: goStr(c.name[:]), Value: wholeValue(c), Ref: &axRef{p: c.ref, role: r}}
	if e.Name == "" {
		e.Name = windowButtons[sub]
	}
	if r == "text" && e.Name == "" {
		e.Name, e.Value = e.Value, ""
	}
	if r == "text" && e.Name == e.Value {
		e.Value = ""
	}
	add := func(s string) { e.States = append(e.States, s) }
	if c.focused != 0 {
		add("focused")
	}
	if c.checked != 0 && r != "tab" {
		add("checked")
	}
	if c.mixed != 0 {
		add("mixed")
	}
	if c.selected != 0 {
		add("selected")
	}
	if c.collapsible != 0 && c.expanded != 0 {
		add("expanded")
	} else if c.collapsible != 0 && expandable[r] {
		add("collapsed")
	}
	if c.enabled == 0 && desktop.Interactive(r) {
		add("disabled")
	}
	editable := c.settable != 0 && textRoles[r]
	if editable {
		add("editable")
	}
	if editable && ax == "AXTextArea" { // Enter there starts a new line
		add("multiline")
	}
	if c.protected != 0 {
		add("protected")
	}
	e.Press = c.press != 0
	e.Settable = editable || (c.settable != 0 && (r == "slider" || r == "spinbutton"))
	return e
}

// wholeValue is an element's value as the read gave it, or read again up
// to the core's limit where the read's buffer cut it, so a long text
// field's value comes whole.
func wholeValue(c *C.mac_node) string {
	v := goStr(c.value[:])
	if len(v) < len(c.value)-4 || c.protected != 0 { // a character is at most four bytes
		return v
	}
	buf := make([]C.char, desktop.MaxTextRunes*4+1)
	if C.mac_text(c.ref, &buf[0], C.int(len(buf))) != 0 {
		return v
	}
	whole := C.GoString(&buf[0])
	if rs := []rune(whole); len(rs) > desktop.MaxTextRunes {
		whole = string(rs[:desktop.MaxTextRunes])
	}
	return whole
}

// Table gives a table's column headers: an AppKit table's sit outside it,
// and a web page's are plain cells. Its rows are the window's read's.
func (b *Backend) Table(_ context.Context, t *desktop.Element, _, _ int) (desktop.Table, error) {
	a, err := ref(t.Ref)
	if err != nil {
		return desktop.Table{}, desktop.ErrNoAction
	}
	buf := make([]C.char, 16<<10)
	if C.mac_column_headers(a.p, &buf[0], C.int(len(buf))) <= 0 {
		return desktop.Table{}, desktop.ErrNoAction
	}
	names := strings.Split(strings.TrimSuffix(C.GoString(&buf[0]), "\x1f"), "\x1f")
	for _, h := range names {
		if strings.TrimSpace(h) != "" {
			return desktop.Table{Cols: len(names), Headers: names}, nil
		}
	}
	return desktop.Table{}, desktop.ErrNoAction
}

// emptyPage reports a read whose page has not filled in yet.
func emptyPage(e *desktop.Element) bool {
	if e.Role == "document" && len(e.Children) == 0 {
		return true
	}
	return slices.ContainsFunc(e.Children, emptyPage)
}

// refs are the handles of a read's elements.
func refs(e *desktop.Element) []any {
	var out []any
	var walk func(*desktop.Element)
	walk = func(e *desktop.Element) {
		if e.Ref != nil {
			out = append(out, e.Ref)
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(e)
	return out
}

// Release gives back elements the core no longer holds.
func (b *Backend) Release(rs []any) {
	for _, r := range rs {
		if a, ok := r.(*axRef); ok && a.p != nil {
			C.mac_release(a.p)
			a.p = nil
		}
	}
}

// ref is an element's handle, or ErrGone for one given back.
func ref(r any) (*axRef, error) {
	a, ok := r.(*axRef)
	if !ok || a.p == nil {
		return nil, desktop.ErrGone
	}
	return a, nil
}

// Press runs an element's press action.
func (b *Backend) Press(_ context.Context, r any) error {
	a, err := ref(r)
	if err != nil {
		return err
	}
	if err := trusted(); err != nil {
		return err
	}
	return axErr(C.mac_press(a.p), "press")
}

// focusWait is how long Focus waits for an element to say it has the
// keyboard focus.
const focusWait = 500 * time.Millisecond

// Focus gives an element the keyboard focus, and waits until it says it
// has it. An app may take the set and leave the focus where it was, as a
// button does where keyboard navigation is off, and keys typed next would
// land there: such an element answers ErrNoAction, so the core clicks it
// instead.
func (b *Backend) Focus(_ context.Context, r any) error {
	a, err := ref(r)
	if err != nil {
		return err
	}
	if err := trusted(); err != nil {
		return err
	}
	if err := axErr(C.mac_focus(a.p), "focus"); err != nil {
		return err
	}
	for end := time.Now().Add(focusWait); ; time.Sleep(20 * time.Millisecond) {
		switch code := C.mac_has_focus(a.p); {
		case code == 1:
			return nil
		case code < 0 && code != C.mac_no_action:
			return axErr(code, "read whether it has the focus")
		}
		if time.Now().After(end) {
			return desktop.ErrNoAction
		}
	}
}

// SetValue sets an element's value: as text, or as a number for a slider
// or a spin button.
func (b *Backend) SetValue(_ context.Context, r any, v string) error {
	a, err := ref(r)
	if err != nil {
		return err
	}
	if err := trusted(); err != nil {
		return err
	}
	cs := C.CString(v)
	defer C.free(unsafe.Pointer(cs))
	numeric, f := 0, 0.0
	if a.role == "slider" || a.role == "spinbutton" {
		x, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return fmt.Errorf("%s takes a number, not %q", a.role, v)
		}
		numeric, f = 1, x
	}
	return axErr(C.mac_set_value(a.p, cs, C.int(numeric), C.double(f)), "set the value")
}

// SelectText selects part of an element's text through its selected text
// range, which counts UTF-16 units. It gives the element the focus first,
// as a drag over the text would, so keys typed next replace the selection;
// an element that takes no focus, like a page's text, is still selected.
// A password field's text is never read, and the field is left as it was.
func (b *Backend) SelectText(_ context.Context, r any, span func(string) (int, int, error)) error {
	a, err := ref(r)
	if err != nil {
		return err
	}
	if err := trusted(); err != nil {
		return err
	}
	buf := make([]C.char, desktop.MaxTextRunes*4+1) // UTF-8: at most four bytes a character
	switch code := C.mac_text(a.p, &buf[0], C.int(len(buf))); code {
	case 0:
	case C.mac_protected:
		return errors.New("a password field's text is never read, so none of it is selected")
	default:
		return axErr(code, "read the text")
	}
	text := C.GoString(&buf[0])
	start, end, err := span(text)
	if err != nil {
		return err
	}
	if err := axErr(C.mac_focus(a.p), "focus"); err != nil && !errors.Is(err, desktop.ErrNoAction) {
		return err
	}
	s16, e16 := desktop.UTF16Span(text, start, end)
	return axErr(C.mac_select_text(a.p, C.long(s16), C.long(e16-s16)), "select the text")
}

// Bounds is where an element is on the screen, in points.
func (b *Backend) Bounds(_ context.Context, r any) (desktop.Rect, error) {
	a, err := ref(r)
	if err != nil {
		return desktop.Rect{}, err
	}
	if err := trusted(); err != nil {
		return desktop.Rect{}, err
	}
	var x, y, w, h C.double
	if err := axErr(C.mac_bounds(a.p, &x, &y, &w, &h), "read the element's frame"); err != nil {
		return desktop.Rect{}, err
	}
	return rect(x, y, w, h), nil
}

// buttons are the mouse buttons by the driver's names.
var buttons = map[string]C.int{"left": 0, "right": 1, "middle": 2}

// Click clicks count times with a button at a point, with modifiers held.
func (b *Backend) Click(_ context.Context, x, y int, button string, count int, mods []string) error {
	if err := trusted(); err != nil {
		return err
	}
	btn, ok := buttons[button]
	if !ok {
		return fmt.Errorf("unknown button %q", button)
	}
	flags, ok := flagsFor(mods)
	if !ok {
		return fmt.Errorf("unknown modifier in %v", mods)
	}
	if C.mac_click(C.double(x), C.double(y), btn, C.int(count), C.uint64_t(flags)) != 0 {
		return errors.New("macOS refused the click")
	}
	return nil
}

// Move puts the pointer at a point, pressing nothing.
func (b *Backend) Move(_ context.Context, x, y int) error {
	if err := trusted(); err != nil {
		return err
	}
	if C.mac_move(C.double(x), C.double(y)) != 0 {
		return errors.New("macOS refused to move the pointer")
	}
	return nil
}

// Scroll turns the wheel by amount lines over a point.
func (b *Backend) Scroll(_ context.Context, x, y int, direction string, amount int) error {
	if err := trusted(); err != nil {
		return err
	}
	dy, dx := 0, 0
	switch direction {
	case "up":
		dy = amount
	case "down":
		dy = -amount
	case "left":
		dx = amount
	case "right":
		dx = -amount
	default:
		return fmt.Errorf("unknown direction %q", direction)
	}
	if C.mac_scroll(C.double(x), C.double(y), C.int(dy), C.int(dx)) != 0 {
		return errors.New("macOS refused the scroll")
	}
	return nil
}

// Type types text as key events that carry each character, so the
// keyboard layout cannot change what lands; a new line or a tab is its
// key.
func (b *Backend) Type(ctx context.Context, text string) error {
	if err := trusted(); err != nil {
		return err
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var run []uint16
	flush := func() {
		if len(run) > 0 {
			C.mac_type((*C.uint16_t)(unsafe.Pointer(&run[0])), C.int(len(run)))
			run = run[:0]
		}
	}
	for _, r := range text {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch r {
		case '\n', '\r':
			flush()
			C.mac_key(C.int(keyCodes["enter"]), 0)
		case '\t':
			flush()
			C.mac_key(C.int(keyCodes["tab"]), 0)
		default:
			run = utf16.AppendRune(run, r)
			if len(run) >= 32 {
				flush()
			}
		}
	}
	flush()
	return nil
}

// Key presses one key with modifiers held. A character the US layout has
// no key for, pressed alone, is typed instead.
func (b *Backend) Key(ctx context.Context, key string, mods []string) error {
	if err := trusted(); err != nil {
		return err
	}
	flags, ok := flagsFor(mods)
	if !ok {
		return fmt.Errorf("unknown modifier in %v", mods)
	}
	code, ok := keyCodes[strings.ToLower(key)]
	if !ok {
		if len(mods) > 0 {
			return fmt.Errorf("no key for %q to press with %s", key, strings.Join(mods, "+"))
		}
		return b.Type(ctx, key)
	}
	if C.mac_key(C.int(code), C.uint64_t(flags)) != 0 {
		return errors.New("macOS refused the key")
	}
	return nil
}

// Screen is the rectangle every display shares, in points.
func (b *Backend) Screen(context.Context) (desktop.Rect, error) {
	var x, y, w, h C.double
	if C.mac_screen(&x, &y, &w, &h) != 0 {
		return desktop.Rect{}, errors.New("macOS lists no display")
	}
	return desktop.Rect{X: int(x), Y: int(y), W: int(w), H: int(h)}, nil
}

// Capture takes screencapture's picture of a rectangle in points, scaled
// back from a Retina screen's pixels to points, so a point read off it
// maps back exactly. Only the part on the screen is captured; the rest is
// black. A rectangle wholly off the screen is an error.
func (b *Backend) Capture(ctx context.Context, r desktop.Rect) (image.Image, error) {
	if C.mac_capture_allowed(0) == 0 {
		C.mac_capture_allowed(1)
		return nil, errNoCapture
	}
	scr, err := b.Screen(ctx)
	if err != nil {
		return nil, err
	}
	vis := image.Rect(r.X, r.Y, r.X+r.W, r.Y+r.H).Intersect(image.Rect(scr.X, scr.Y, scr.X+scr.W, scr.Y+scr.H))
	if vis.Empty() {
		return nil, fmt.Errorf("the rectangle %dx%d at %d,%d is off the screen", r.W, r.H, r.X, r.Y)
	}
	// Made again in case the system cleared its temporary folders under a
	// driver that has run for days.
	if err := os.MkdirAll(b.shots, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(b.shots, "shot-*.png")
	if err != nil {
		return nil, err
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	area := fmt.Sprintf("%d,%d,%d,%d", vis.Min.X, vis.Min.Y, vis.Dx(), vis.Dy())
	if out, err := exec.CommandContext(ctx, "screencapture", "-x", "-t", "png", "-R", area, name).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screencapture: %v %s", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("screencapture wrote no picture (Screen Recording may be off): %w", err)
	}
	pts := toPoints(img, vis.Dx(), vis.Dy())
	if vis == image.Rect(r.X, r.Y, r.X+r.W, r.Y+r.H) {
		return pts, nil
	}
	return desktop.Pad(pts, r, vis.Min.X, vis.Min.Y), nil
}

// toPoints averages each block of pixels that makes one point, into a
// picture w by h points.
func toPoints(img image.Image, w, h int) *image.RGBA {
	bnd := img.Bounds()
	fx, fy := downscale(bnd.Dx(), bnd.Dy(), w, h)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if fx == 1 && fy == 1 {
		draw.Draw(out, out.Bounds(), img, bnd.Min, draw.Src)
		return out
	}
	for y := range h {
		for x := range w {
			var r, g, bl, a, n uint32
			for dy := range fy {
				for dx := range fx {
					px, py := bnd.Min.X+x*fx+dx, bnd.Min.Y+y*fy+dy
					if px >= bnd.Max.X || py >= bnd.Max.Y {
						continue
					}
					cr, cg, cb, ca := img.At(px, py).RGBA()
					r, g, bl, a, n = r+cr, g+cg, bl+cb, a+ca, n+1
				}
			}
			if n > 0 {
				i := out.PixOffset(x, y)
				out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r/n>>8), uint8(g/n>>8), uint8(bl/n>>8), uint8(a/n>>8)
			}
		}
	}
	return out
}

// SetClipboard puts text on the clipboard, marked for clipboard managers
// to leave out, or, given "", empties it while it still holds the
// driver's own text: a copy the person made since, which raises the
// clipboard's change count, is left alone.
func (b *Backend) SetClipboard(_ context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if text == "" && (!b.holding || int64(C.mac_pasteboard_count()) != b.copied) {
		b.holding = false
		return nil // another app's now, or nothing of the driver's: not the driver's to empty
	}
	b.holding = false
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	if C.mac_pasteboard_set(cs) != 0 {
		return errors.New("the clipboard did not take the text")
	}
	if text != "" {
		b.copied, b.holding = int64(C.mac_pasteboard_count()), true
	}
	return nil
}
