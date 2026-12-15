// The Linux backend: what the driver core asks a system for, done on an X11
// desktop. Elements go to AT-SPI; windows, input, pictures and the
// clipboard to the X server.

package linux

import (
	"context"
	"errors"
	"image"
	"os"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// Backend drives the X11 desktop named by $DISPLAY.
type Backend struct {
	x    *x11
	a    *atspi
	clip clipboard
}

var (
	_ desktop.Backend     = (*Backend)(nil)
	_ desktop.TableReader = (*Backend)(nil)
)

// errWayland refuses a session signed in to Wayland.
var errWayland = errors.New("the driver needs an X11 session, and Wayland is not supported: switch the desktop to X11 at sign-in first")

// New connects to the X display, refusing a session signed in to Wayland,
// whose X display shows only the apps that run on X. The accessibility
// bus is connected to on the first element read, so a desktop without one
// still takes input.
func New() (*Backend, error) {
	if waylandSession(os.Getenv) {
		return nil, errWayland
	}
	x, err := dialX()
	if err != nil {
		return nil, err
	}
	return &Backend{x: x, a: &atspi{x: x, pids: map[string]uint32{}}}, nil
}

// Close drops the connections to the accessibility bus and the X server;
// the clipboard's, closed too, gives up any text the driver still holds.
func (b *Backend) Close() error {
	err := b.a.close()
	b.clip.close()
	b.x.c.Close()
	return err
}

// elem is an element's handle, or ErrGone for anything else.
func elem(r any) (ref, error) {
	e, ok := r.(ref)
	if !ok {
		return ref{}, desktop.ErrGone
	}
	return e, nil
}

// Windows lists the top-level windows, front to back.
func (b *Backend) Windows(context.Context) ([]desktop.Window, error) { return b.x.windows() }

// Tree reads a window's elements through AT-SPI.
func (b *Backend) Tree(ctx context.Context, w desktop.Window) (*desktop.Element, error) {
	return b.a.tree(ctx, w)
}

// Activate brings a window to the front and gives it the focus.
func (b *Backend) Activate(ctx context.Context, w desktop.Window) error {
	return b.x.activate(ctx, xproto.Window(w.ID))
}

// SetWindowState minimises, maximises or restores a window through the
// window manager.
func (b *Backend) SetWindowState(ctx context.Context, w desktop.Window, state string) error {
	return b.x.setState(ctx, xproto.Window(w.ID), state)
}

// PlaceWindow moves and sizes a window's client area.
func (b *Backend) PlaceWindow(ctx context.Context, w desktop.Window, r desktop.Rect) error {
	return b.x.place(ctx, xproto.Window(w.ID), r)
}

// CloseWindow asks a window to close, as its close button does.
func (b *Backend) CloseWindow(_ context.Context, w desktop.Window) error {
	return b.x.closeWindow(xproto.Window(w.ID))
}

// Press runs an element's action that a click would.
func (b *Backend) Press(ctx context.Context, r any) error {
	e, err := elem(r)
	if err != nil {
		return err
	}
	return b.a.press(ctx, e)
}

// Focus gives an element the keyboard focus.
func (b *Backend) Focus(ctx context.Context, r any) error {
	e, err := elem(r)
	if err != nil {
		return err
	}
	return b.a.focus(ctx, e)
}

// SetValue replaces a field's text, or sets a slider's or a spin button's
// number.
func (b *Backend) SetValue(ctx context.Context, r any, v string) error {
	e, err := elem(r)
	if err != nil {
		return err
	}
	return b.a.setValue(ctx, e, v)
}

// Bounds is where an element is on the screen.
func (b *Backend) Bounds(ctx context.Context, r any) (desktop.Rect, error) {
	e, err := elem(r)
	if err != nil {
		return desktop.Rect{}, err
	}
	return b.a.extents(ctx, e)
}

// SelectText selects part of an element's text.
func (b *Backend) SelectText(ctx context.Context, r any, span func(string) (int, int, error)) error {
	e, err := elem(r)
	if err != nil {
		return err
	}
	return b.a.selectText(ctx, e, span)
}

// Click clicks count times with a button at a point, with modifiers held.
func (b *Backend) Click(_ context.Context, x, y int, button string, count int, mods []string) error {
	return b.x.click(x, y, button, count, mods)
}

// Move puts the pointer at a point, pressing nothing.
func (b *Backend) Move(_ context.Context, x, y int) error {
	b.x.in.Lock()
	defer b.x.in.Unlock()
	return b.x.move(x, y)
}

// Scroll turns the wheel by amount notches over a point.
func (b *Backend) Scroll(_ context.Context, x, y int, direction string, amount int) error {
	return b.x.scroll(x, y, direction, amount)
}

// Drag drags with the left button along a path.
func (b *Backend) Drag(ctx context.Context, path [][2]int, step, hold time.Duration) error {
	return b.x.drag(ctx, path, step, hold)
}

// Type types text as keystrokes. A character the keyboard layout has no
// key for is typed on a spare keycode mapped to it for the moment.
func (b *Backend) Type(ctx context.Context, text string) error { return b.x.typeText(ctx, text) }

// Key presses one key with modifiers held.
func (b *Backend) Key(_ context.Context, key string, mods []string) error { return b.x.key(key, mods) }

// Screen is the X screen's rectangle.
func (b *Backend) Screen(context.Context) (desktop.Rect, error) { return b.x.screen(), nil }

// Capture takes a picture of a rectangle of the screen.
func (b *Backend) Capture(_ context.Context, r desktop.Rect) (image.Image, error) {
	img, err := b.x.capture(r)
	if err != nil {
		return nil, err // not a nil *image.RGBA inside a non-nil image.Image
	}
	return img, nil
}

// SetClipboard puts text on the clipboard; "" gives it up if the driver
// still holds it.
func (b *Backend) SetClipboard(_ context.Context, text string) error { return b.clip.set(text) }
