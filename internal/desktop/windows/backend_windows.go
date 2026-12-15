// The Backend: the driver core's interface, done on Windows. Windows,
// input and pictures go to Win32; a window's elements go to the first
// reader that reads it, and an action on an element to the reader that
// read it.

package windows

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"strings"
	"sync/atomic"
	"time"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// Backend drives the Windows desktop the driver runs on.
type Backend struct {
	// readers are the element technologies, in the order a window is
	// offered to them: UI Automation, which reads every window, last.
	readers []reader
	// copied is the clipboard's sequence number once the driver put its
	// text there, 0 while the clipboard holds none of the driver's.
	copied atomic.Uint32
}

var (
	_ desktop.Backend     = (*Backend)(nil)
	_ desktop.Releaser    = (*Backend)(nil)
	_ desktop.TableReader = (*Backend)(nil)
	_ desktop.Capturer    = (*Backend)(nil)
	_ desktop.Lister      = (*Backend)(nil)
)

// New makes the process DPI aware before any window call, then starts its
// readers: UI Automation, and the Java Access Bridge, loaded now when the
// computer's Java has one. It refuses to run where there is no desktop.
func New() (*Backend, error) {
	if err := interactiveSession(); err != nil {
		return nil, err
	}
	if err := beDPIAware(); err != nil {
		fmt.Fprintln(os.Stderr, "desktop-driver:", err)
	}
	u, err := startUIA()
	if err != nil {
		return nil, err
	}
	return &Backend{readers: []reader{newJAB(), u}}, nil
}

// Close closes every reader, which hands back what each still holds in
// apps, such as the Java elements a JVM would otherwise keep for as long
// as it runs.
func (b *Backend) Close() error {
	var errs []error
	for _, r := range b.readers {
		errs = append(errs, r.close())
	}
	return errors.Join(errs...)
}

// Apps lists the running apps and the installed ones.
func (b *Backend) Apps(context.Context) ([]desktop.App, error) { return apps() }

// Launch starts an app by its name or its launch path.
func (b *Backend) Launch(ctx context.Context, name, launchPath string, urls []string) (int, error) {
	return launch(ctx, name, launchPath, urls)
}

// Windows lists the top-level windows, front to back.
func (b *Backend) Windows(context.Context) ([]desktop.Window, error) { return windows() }

// Activate brings a window to the front. The taskbar, always in front of
// the apps, is left where it is and clicked there.
func (b *Backend) Activate(ctx context.Context, w desktop.Window) error {
	if _, ok := taskbars[className(sys.HWND(w.ID))]; ok {
		return nil
	}
	return activate(ctx, sys.HWND(w.ID))
}

// managed is the handle of a window to manage: open, and not the taskbar.
func managed(w desktop.Window) (sys.HWND, error) {
	h := sys.HWND(w.ID)
	if _, ok := taskbars[className(h)]; ok {
		return 0, errors.New("the taskbar is not a window to manage")
	}
	if !isWindow(h) {
		return 0, fmt.Errorf("window %d is closed", h)
	}
	return h, nil
}

// SetWindowState minimises, maximises or restores a window, as its title
// bar does.
func (b *Backend) SetWindowState(_ context.Context, w desktop.Window, state string) error {
	h, err := managed(w)
	if err != nil {
		return err
	}
	return setWindowState(h, state)
}

// PlaceWindow moves and sizes a window, restoring it first.
func (b *Backend) PlaceWindow(ctx context.Context, w desktop.Window, r desktop.Rect) error {
	h, err := managed(w)
	if err != nil {
		return err
	}
	return placeWindow(ctx, h, r)
}

// CloseWindow asks a window to close, as its close button does.
func (b *Backend) CloseWindow(_ context.Context, w desktop.Window) error {
	h, err := managed(w)
	if err != nil {
		return err
	}
	return closeWindow(h)
}

// unreadable says why a window's elements are not read, or "".
// LibreOffice's accessibility can hang a reader on a read of its whole
// tree.
func unreadable(class string) string {
	if strings.HasPrefix(class, "SAL") && strings.HasSuffix(class, "FRAME") {
		return "LibreOffice's elements are not read on Windows, as reading them can hang: act by points on the window's screenshot (include_screenshot), if this computer's screenshots are on"
	}
	return ""
}

// Tree reads a window's elements through the first reader that reads it.
// A note from readerFor, saying why the window was read otherwise, ends
// the read.
func (b *Backend) Tree(ctx context.Context, w desktop.Window) (*desktop.Element, error) {
	class := className(sys.HWND(w.ID))
	if why := unreadable(class); why != "" {
		return &desktop.Element{Role: "window", Name: w.Title, Children: []*desktop.Element{note(why)}}, nil
	}
	r, why, err := b.readerFor(ctx, w, class)
	if err != nil {
		return nil, err
	}
	root, err := r.tree(ctx, w)
	if err != nil {
		return nil, err
	}
	if why != "" {
		root.Children = append(root.Children, note(why))
	}
	return root, nil
}

// readerFor picks a window's reader: the first of the readers, offered the
// window in turn, that reads it. A reader that declines a window of its
// kind says why, and the first such why comes back with the reader that
// read it, to end the read as a note.
func (b *Backend) readerFor(ctx context.Context, w desktop.Window, class string) (reader, string, error) {
	why := ""
	for _, r := range b.readers {
		ok, declined, err := r.reads(ctx, w, class)
		switch {
		case err != nil:
			return nil, "", err
		case ok:
			return r, why, nil
		case why == "":
			why = declined
		}
	}
	return nil, "", fmt.Errorf("no reader reads window %d of class %q", w.ID, class)
}

// Table reads a table through the system's own table interface, by the
// reader that read it.
func (b *Backend) Table(ctx context.Context, t *desktop.Element, start, max int) (desktop.Table, error) {
	h, ok := t.Ref.(handle)
	if !ok {
		return desktop.Table{}, desktop.ErrNoAction
	}
	return h.owner().table(ctx, t, start, max)
}

// Press runs an element's own action, through the reader that read it.
func (b *Backend) Press(ctx context.Context, ref any) error {
	h, err := handleOf(ref)
	if err != nil {
		return err
	}
	return h.owner().press(ctx, h)
}

// Focus gives an element the keyboard focus, through the reader that read
// it.
func (b *Backend) Focus(ctx context.Context, ref any) error {
	h, err := handleOf(ref)
	if err != nil {
		return err
	}
	return h.owner().focus(ctx, h)
}

// SetValue replaces a field's value, through the reader that read it.
func (b *Backend) SetValue(ctx context.Context, ref any, v string) error {
	h, err := handleOf(ref)
	if err != nil {
		return err
	}
	return h.owner().setValue(ctx, h, v)
}

// Options names a dropdown's options while its list is closed, through
// the reader that read it (desktop.Lister).
func (b *Backend) Options(ctx context.Context, ref any) ([]string, error) {
	h, err := handleOf(ref)
	if err != nil {
		return nil, err
	}
	return h.owner().options(ctx, h)
}

// SelectText selects part of an element's text, through the reader that
// read it.
func (b *Backend) SelectText(ctx context.Context, ref any, span func(string) (int, int, error)) error {
	h, err := handleOf(ref)
	if err != nil {
		return err
	}
	return h.owner().selectText(ctx, h, span)
}

// Bounds is where an element is on the screen, through the reader that
// read it.
func (b *Backend) Bounds(ctx context.Context, ref any) (desktop.Rect, error) {
	h, err := handleOf(ref)
	if err != nil {
		return desktop.Rect{}, err
	}
	return h.owner().bounds(ctx, h)
}

// Release hands elements back, each to the reader that read it, on that
// reader's thread.
func (b *Backend) Release(refs []any) {
	by := map[reader][]handle{}
	for _, ref := range refs {
		if h, ok := ref.(handle); ok {
			by[h.owner()] = append(by[h.owner()], h)
		}
	}
	for r, hs := range by {
		r.release(hs)
	}
}

// Click clicks at a point on the screen.
func (b *Backend) Click(_ context.Context, x, y int, button string, count int, mods []string) error {
	return click(x, y, button, count, mods)
}

// Move puts the pointer at a point, pressing nothing.
func (b *Backend) Move(_ context.Context, x, y int) error {
	if err := pointerAllowed(x, y); err != nil {
		return err
	}
	return moveTo(x, y)
}

// Scroll turns the wheel over a point.
func (b *Backend) Scroll(_ context.Context, x, y int, direction string, amount int) error {
	return scroll(x, y, direction, amount)
}

// Drag drags along a path with the primary button held.
func (b *Backend) Drag(ctx context.Context, path [][2]int, step, hold time.Duration) error {
	return drag(ctx, path, step, hold)
}

// Type types text as key presses.
func (b *Backend) Type(ctx context.Context, text string) error { return typeText(ctx, text) }

// Key presses one key with modifiers held.
func (b *Backend) Key(_ context.Context, k string, mods []string) error { return key(k, mods) }

// Screen is the whole screen: every monitor together.
func (b *Backend) Screen(context.Context) (desktop.Rect, error) { return screen(), nil }

// Capture takes a picture of a rectangle of the screen.
func (b *Backend) Capture(_ context.Context, r desktop.Rect) (image.Image, error) {
	img, err := capture(r)
	if err != nil {
		return nil, err // not a nil *image.RGBA inside a non-nil image.Image
	}
	return img, nil
}
