// Recording on macOS: the person's own presses and keys through a
// listen-only event tap, and the element at a point through the
// Accessibility API.

package macos

// #include "native.h"
import "C"

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

var _ desktop.Capturer = (*Backend)(nil)

// queuedInputs is how many presses and keys wait for the recording at
// most; the tap drops any past them rather than make macOS wait.
const queuedInputs = 256

// errNoInput is the error of a recording macOS will not let this program
// watch.
var errNoInput = errors.New("macOS has not given this program Input Monitoring access, which recording needs to see the person's " +
	"presses and keys: open System Settings > Privacy & Security > Input Monitoring, switch it on for the app that runs the driver, then restart it")

// watching is where the tap hands what it sees: the queue of the one
// recording, nil between recordings.
var watching atomic.Pointer[chan desktop.Input]

// macTapped is the event tap's callback into Go, on the tap's thread: it
// queues a press or a named key for the recording without waiting, each
// with where the pointer is.
//
//export macTapped
func macTapped(key C.int, x, y C.double, button, code C.int, flags C.uint64_t) {
	q := watching.Load()
	if q == nil {
		return
	}
	in := desktop.Input{X: int(x), Y: int(y)}
	if key != 0 {
		in.Key, in.Mods = tappedKey(int(code), uint64(flags))
		if in.Key == "" {
			return
		}
	} else {
		in.Button = tappedButton(int(button))
	}
	select {
	case *q <- in:
	default:
	}
}

// Watch hands seen each of the person's presses and keys, in order, from
// a listen-only event tap on a thread of its own, until ctx ends. It needs
// Input Monitoring, and asks macOS for it once when it is missing. A
// refusal comes at once, as the core waits only a moment for one, so the
// tap goes on before the apps with windows are asked to publish their
// elements, which can take half a second for each app that does not
// answer; that is done before the first press is handed on, so a press in
// a web page reads the element pressed, not the page around it.
func (b *Backend) Watch(ctx context.Context, seen func(desktop.Input)) error {
	if err := trusted(); err != nil {
		return err
	}
	if C.mac_input_allowed(0) == 0 {
		C.mac_input_allowed(1)
		return errNoInput
	}
	q := make(chan desktop.Input, queuedInputs)
	if !watching.CompareAndSwap(nil, &q) {
		return errors.New("the person's presses and keys are being watched already")
	}
	defer watching.Store(nil)
	started, done := make(chan bool), make(chan struct{})
	go func() {
		defer close(done)
		// The tap's run loop is this thread's, so the goroutine keeps it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if C.mac_tap_start() != 0 {
			started <- false
			return
		}
		started <- true
		C.mac_tap_loop()
	}()
	if !<-started {
		return errors.New("macOS refused an event tap for the recording: " + errNoInput.Error())
	}
	defer func() {
		C.mac_tap_stop()
		<-done
	}()
	b.wakeAll(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case in := <-q:
			seen(in)
		}
	}
}

// wakeAll asks each app with a window to publish its elements, as a read
// does, so the element at a point is there to be read.
func (b *Backend) wakeAll(ctx context.Context) {
	ws, err := b.Windows(ctx)
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range ws {
		if !b.woke[w.PID] {
			C.mac_wake(C.int(w.PID))
			b.woke[w.PID] = true
		}
	}
}

// maxChain is how many elements ElementAt reads at most, from the window
// down to the element.
const maxChain = 64

// ElementAt is the element at a point on the screen and its ancestors, the
// window first, read as a window's read reads them, with the window they
// are in: one in no window, as the Dock's are, gives a window with only
// its app's pid and name. The elements are read only, never acted on, so
// their handles are given back at once.
func (b *Backend) ElementAt(ctx context.Context, x, y int) (desktop.Window, []*desktop.Element, error) {
	if err := trusted(); err != nil {
		return desktop.Window{}, nil, err
	}
	buf := make([]C.mac_node, maxChain)
	var pid C.int
	var wid C.long
	app := make([]C.char, 256)
	n := int(C.mac_element_at(C.double(x), C.double(y), &buf[0], C.int(len(buf)), &pid, &wid, &app[0], C.int(len(app))))
	if n == 0 {
		return desktop.Window{}, nil, errors.New("no element at that point")
	}
	chain := make([]*desktop.Element, n)
	for i := range buf[:n] {
		chain[i] = element(&buf[i])
		chain[i].Ref = nil
		C.mac_release(buf[i].ref)
	}
	w := desktop.Window{ID: int64(wid), PID: int(pid), App: goStr(app)}
	if wid != 0 {
		if ws, err := b.Windows(ctx); err == nil {
			for _, listed := range ws {
				if listed.ID == w.ID {
					w = listed
				}
			}
		}
	}
	if chain[0].Role == "window" && w.Title != "" {
		chain[0].Name = w.Title
	}
	return w, chain, nil
}

// Focused is where the element with the keyboard focus is, in points as
// ElementAt takes them.
func (b *Backend) Focused(context.Context) (desktop.Rect, error) {
	if err := trusted(); err != nil {
		return desktop.Rect{}, err
	}
	var x, y, w, h C.double
	if err := axErr(C.mac_focused_bounds(&x, &y, &w, &h), "read the element with the keyboard focus"); err != nil {
		return desktop.Rect{}, err
	}
	return rect(x, y, w, h), nil
}
