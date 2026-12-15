// Recording on Windows: the person's own presses and keys, through
// low-level mouse and keyboard hooks, and the element at a point, through
// UI Automation.

package windows

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

var (
	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procPostThreadMessageW  = user32.NewProc("PostThreadMessageW")
	procGetDesktopWindow    = user32.NewProc("GetDesktopWindow")
)

// The hooks' ids and the messages they see (winuser.h).
const (
	whKeyboardLL  = 13 // WH_KEYBOARD_LL
	whMouseLL     = 14 // WH_MOUSE_LL
	wmQuit        = 0x0012
	wmKeyDown     = 0x0100
	wmSysKeyDown  = 0x0104 // a key pressed with Alt held
	wmMouseMove   = 0x0200
	wmMouseWheel  = 0x020a
	wmMouseHWheel = 0x020e
	wmLButtonDown = 0x0201
	wmRButtonDown = 0x0204
	wmMButtonDown = 0x0207
)

const (
	// queuedInputs is how many presses and keys wait for the recording at
	// most; a press that finds the queue full is dropped rather than slow
	// the hook, which Windows would take off.
	queuedInputs = 256
	// maxAncestors is the most ancestors a read at a point walks up.
	maxAncestors = 64
	// restAfter is how long the pointer stays still before it counts as
	// at rest, and restEvery how often the recording looks.
	restAfter = 80 * time.Millisecond
	restEvery = 40 * time.Millisecond
	// reboxAfter is how long after a press a pointer still at rest counts
	// as at rest again, once the app has had time to answer the press, as
	// a popup closing under it.
	reboxAfter = 400 * time.Millisecond
)

// vkPacket is the virtual key of a character typed as a Unicode key
// event, whose scan code is the character, one UTF-16 unit: what the
// emoji panel, the touch keyboard and some remote-desktop clients send.
const vkPacket = 0xe7

// pointerAt is where the pointer last moved to, as x and y packed in one
// number, and pointerMoved when, in Unix nanoseconds (0 for not since the
// recording began): the mouse hook only stores them, and the recording
// reads what is under the pointer once it rests.
var (
	pointerAt    atomic.Uint64
	pointerMoved atomic.Int64
)

// rowRoles are the roles of a row of a table, a list or a tree: an
// ancestor of one of these is read with its cells, for the row's texts.
var rowRoles = map[string]bool{"row": true, "listitem": true, "treeitem": true}

// hookInput is one press or key a hook saw, as plain numbers: the hook
// only copies it, as Windows takes off a hook that is slow.
type hookInput struct {
	key    bool
	vk     uint32
	scan   uint32 // a Unicode key event's character (vkPacket)
	button string
	x, y   int32
	mods   []string
	at     time.Time // when the hook saw it
}

// hooked is where the hooks queue what they see while a recording
// watches, nil between recordings.
var hooked atomic.Pointer[chan hookInput]

// hookProcs are the two hook procedures, made once: a callback is never
// freed, and a process may make only so many.
var hookProcs = sync.OnceValue(func() [2]uintptr {
	return [2]uintptr{syscall.NewCallback(mouseProc), syscall.NewCallback(keyProc)}
})

// mouseHook is MSLLHOOKSTRUCT: where the pointer is, in physical pixels.
type mouseHook struct {
	Pt                     point
	MouseData, Flags, Time uint32
	Extra                  uintptr
}

// keyHook is KBDLLHOOKSTRUCT: the virtual key.
type keyHook struct {
	VK, Scan, Flags, Time uint32
	Extra                 uintptr
}

// mouseProc is the LowLevelMouseProc: a button going down is queued with
// its point and the modifiers held, then the press goes on to the app. A
// turn of the wheel counts as a move, as it changes what is under a
// pointer that stays still, which then rests anew.
func mouseProc(code, wparam, lparam uintptr) uintptr {
	if int32(code) >= 0 {
		if q := hooked.Load(); q != nil {
			if wparam == wmMouseMove || wparam == wmMouseWheel || wparam == wmMouseHWheel {
				m := (*mouseHook)(foreign(lparam))
				pointerAt.Store(uint64(uint32(m.Pt.X))<<32 | uint64(uint32(m.Pt.Y)))
				pointerMoved.Store(time.Now().UnixNano())
			}
			if button := buttonOf(wparam); button != "" {
				m := (*mouseHook)(foreign(lparam))
				offer(*q, hookInput{button: button, x: m.Pt.X, y: m.Pt.Y, mods: heldMods(), at: time.Now()})
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wparam, lparam)
	return r
}

// keyProc is the LowLevelKeyboardProc: a key going down is queued with the
// modifiers held, then goes on to the app.
func keyProc(code, wparam, lparam uintptr) uintptr {
	if int32(code) >= 0 && (wparam == wmKeyDown || wparam == wmSysKeyDown) {
		if q := hooked.Load(); q != nil {
			k := (*keyHook)(foreign(lparam))
			offer(*q, hookInput{key: true, vk: k.VK, scan: k.Scan, mods: heldMods(), at: time.Now()})
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wparam, lparam)
	return r
}

// offer queues in without waiting; one that finds the queue full is
// dropped.
func offer(q chan hookInput, in hookInput) {
	select {
	case q <- in:
	default:
	}
}

// buttonOf is the button a mouse message presses, or "" for any other
// message, such as a move or a release.
func buttonOf(message uintptr) string {
	switch message {
	case wmLButtonDown:
		return "left"
	case wmRButtonDown:
		return "right"
	case wmMButtonDown:
		return "middle"
	}
	return ""
}

// heldMods are the modifiers held now, in the core's names and order.
func heldMods() []string {
	var out []string
	for _, m := range desktop.Modifiers {
		down := keyDown(uintptr(modifierKeys[m].vk))
		if m == "super" {
			down = down || keyDown(0x5c) // the right Windows key
		}
		if down {
			out = append(out, m)
		}
	}
	return out
}

// keyDown reports whether a key is held now.
func keyDown(vk uintptr) bool {
	r, _, _ := procGetAsyncKeyState.Call(vk)
	return uint16(r)&0x8000 != 0
}

// Watch puts the hooks on, on a thread of their own that pumps its
// messages, as Windows calls a low-level hook through the queue of the
// thread that set it, and hands seen each press and key until ctx ends,
// then takes them off. A hook Windows refuses is an error at once, and
// hooks whose thread stops are an error then. A press is handed on at
// once, so the core reads the element under the pointer while the app is
// still reacting; better, once the pointer rests, the rest is handed on,
// so the core reads it before the press, as the person saw it.
//
// A key is handed on by its name (keyName), with the modifiers held, so
// a shortcut of a punctuation key, as Ctrl+Shift+=, is one too. A
// key typed is no step, as a field's value is read when the person leaves
// it; it tells the core a field was typed into, as one a page put the
// cursor in, or Tab reached and the number pad filled. A character typed
// as a Unicode key event (vkPacket), as the emoji panel or a
// remote-desktop client sends, is handed on as that character.
func (b *Backend) Watch(ctx context.Context, seen func(desktop.Input)) error {
	q := make(chan hookInput, queuedInputs)
	if !hooked.CompareAndSwap(nil, &q) {
		return errors.New("a recording is already watching the person's presses and keys")
	}
	defer hooked.Store(nil)
	pointerMoved.Store(0)
	rest := time.NewTicker(restEvery)
	defer rest.Stop()
	var restedMoved int64 // when the pointer had last moved, at the last rest
	var pressed time.Time // the last press, after which a rest counts again
	var high uint16       // the first half of a character typed as two Unicode key events
	started, ended := make(chan error, 1), make(chan struct{})
	var tid atomic.Uint32
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(ended)
		tid.Store(sys.GetCurrentThreadId())
		hooks, err := hookOn()
		started <- err
		if err != nil {
			return
		}
		defer hookOff(hooks)
		var m msg
		for {
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); r == 0 || int32(r) == -1 {
				return
			}
		}
	}()
	if err := <-started; err != nil {
		return err
	}
	defer func() {
		procPostThreadMessageW.Call(uintptr(tid.Load()), wmQuit, 0, 0)
		<-ended
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ended:
			return errors.New("the mouse and keyboard hooks stopped: Windows ended their thread's message loop")
		case <-rest.C:
			moved, at := pointerMoved.Load(), pointerAt.Load()
			if moved != 0 && moved != restedMoved && time.Since(time.Unix(0, moved)) >= restAfter && time.Since(pressed) >= reboxAfter {
				restedMoved = moved
				seen(desktop.Input{X: int(int32(at >> 32)), Y: int(int32(uint32(at))), Rest: true})
			}
		case in := <-q:
			if in.key {
				name := keyName(in.vk)
				if in.vk == vkPacket {
					name = packetKey(uint16(in.scan), &high)
				}
				if name == "" {
					continue
				}
				seen(desktop.Input{Key: name, Mods: in.mods, At: in.at})
				continue
			}
			seen(desktop.Input{X: int(in.x), Y: int(in.y), Button: in.button, Mods: in.mods, At: in.at})
			// The press took the box away: the pointer, still where it was,
			// rests again once the app has answered, and is framed anew.
			restedMoved, pressed = 0, time.Now()
		}
	}
}

// hookOn puts the mouse and keyboard hooks on, for the calling thread's
// message loop to serve; it takes neither on if one fails.
func hookOn() ([2]uintptr, error) {
	var inst sys.Handle
	sys.GetModuleHandleEx(0, nil, &inst)
	procs := hookProcs()
	var hooks [2]uintptr
	for i, id := range []uintptr{whMouseLL, whKeyboardLL} {
		h, _, err := procSetWindowsHookExW.Call(id, procs[i], uintptr(inst), 0)
		if h == 0 {
			hookOff(hooks)
			return hooks, fmt.Errorf("put the %s hook on: %v", []string{"mouse", "keyboard"}[i], err)
		}
		hooks[i] = h
	}
	return hooks, nil
}

// hookOff takes the hooks that are on off.
func hookOff(hooks [2]uintptr) {
	for _, h := range hooks {
		if h != 0 {
			procUnhookWindowsHookEx.Call(h)
		}
	}
}

// ElementAt reads the element at a point on the screen, in physical pixels
// as the hooks give it, with its ancestors up to its window's root, root
// first, through UI Automation. Every element is handed back before it
// returns: recording reads them, and never acts on them.
//
// A Java window's elements are the Java Access Bridge's, which UI
// Automation does not see: such a window gives its root alone, and the
// core then reads the window whole, through the bridge, and finds the
// element by its place.
func (b *Backend) ElementAt(ctx context.Context, x, y int) (desktop.Window, []*desktop.Element, error) {
	pt := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32 // a POINT, passed by value
	h, _, _ := procWindowFromPoint.Call(pt)
	if h == 0 {
		return desktop.Window{}, nil, fmt.Errorf("no window at %d,%d", x, y)
	}
	root := rootOf(sys.HWND(h))
	w, err := windowAt(root)
	if err != nil {
		return desktop.Window{}, nil, err
	}
	u := b.uia()
	if u == nil {
		return desktop.Window{}, nil, errors.New("UI Automation is not running")
	}
	chain, err := call(ctx, u.w, "a read of the element under the pointer", readLimit, func() ([]*desktop.Element, error) { return u.at(pt, root, w.Title) }, nil)
	return w, chain, err
}

// Focused is where the element that has the keyboard focus is, in
// physical pixels as ElementAt takes them, through UI Automation. In a
// Java window it is the window's, and the core finds the field the
// bridge marks focused in the window's read.
func (b *Backend) Focused(ctx context.Context) (desktop.Rect, error) {
	u := b.uia()
	if u == nil {
		return desktop.Rect{}, errors.New("UI Automation is not running")
	}
	return call(ctx, u.w, "a read of the element with the keyboard focus", readLimit, u.focusedBounds, nil)
}

// focusedBounds is where the element with the keyboard focus is on the
// screen. It runs on the thread.
func (u *uia) focusedBounds() (desktop.Rect, error) {
	var el com
	if hr := u.auto.callOut(slotGetFocusedElement, unsafe.Pointer(&el.p)); failed(hr) || el.isNil() {
		return desktop.Rect{}, uiaErr(hr, "read the element with the keyboard focus")
	}
	defer el.release()
	var rc rect
	if hr := el.callOut(slotCurrentBoundingRect, unsafe.Pointer(&rc)); failed(hr) {
		return desktop.Rect{}, uiaErr(hr, "read where the element with the keyboard focus is")
	}
	return rc.toRect(), nil
}

// uia is the backend's UI Automation reader.
func (b *Backend) uia() *uia {
	for _, r := range b.readers {
		if u, ok := r.(*uia); ok {
			return u
		}
	}
	return nil
}

// rootOf is the top-level window a window is in.
func rootOf(h sys.HWND) sys.HWND {
	if root, _, _ := procGetAncestor.Call(uintptr(h), gaRoot); root != 0 {
		return sys.HWND(root)
	}
	return h
}

// windowAt is a top-level window as the window list gives it, or, for one
// the list leaves out (a dropdown's list or a menu, drawn in a window of
// its own), as its own title and app say.
func windowAt(h sys.HWND) (desktop.Window, error) {
	ws, err := windows()
	if err != nil {
		return desktop.Window{}, err
	}
	if i := slices.IndexFunc(ws, func(w desktop.Window) bool { return w.ID == int64(h) }); i >= 0 {
		return ws[i], nil
	}
	title := windowText(h)
	pid := appPID(h, className(h), title)
	return desktop.Window{ID: int64(h), PID: int(pid), App: processName(pid), Title: title}, nil
}

// at reads the element at point pt, then its ancestors in the control view
// up to the window root (the top-level window whose handle is root), each
// with the properties a read shows; an ancestor that is a row is read with
// its cells. The elements come back root first, named as find_windows
// names the window, and every reference is released. It runs on the
// thread.
func (u *uia) at(pt uintptr, root sys.HWND, title string) ([]*desktop.Element, error) {
	var el com
	if hr := u.auto.callValObjOut(slotElementFromPointBuildCache, pt, u.one, unsafe.Pointer(&el.p)); failed(hr) || el.isNil() {
		return nil, uiaErr(hr, "read the element under the pointer")
	}
	var walker com
	if hr := u.auto.callOut(slotControlViewWalker, unsafe.Pointer(&walker.p)); failed(hr) || walker.isNil() {
		el.release()
		return nil, uiaErr(hr, "walk up from the element under the pointer")
	}
	defer walker.release()
	desk, _, _ := procGetDesktopWindow.Call()
	up := []com{el} // the element, then its ancestors
	for cur := el; len(up) < maxAncestors && nativeWindow(cur) != root; {
		var parent com
		if hr := walker.callObjObjOut(slotGetParentElementBuildCache, cur, u.one, unsafe.Pointer(&parent.p)); failed(hr) || parent.isNil() {
			break
		}
		if nativeWindow(parent) == sys.HWND(desk) {
			parent.release()
			break
		}
		up = append(up, parent)
		cur = parent
	}
	// Asked before the chain is built: a row is released there as it is
	// read again with its cells, and the walk may have stopped at one.
	reachedRoot := nativeWindow(up[len(up)-1]) == root
	kept := 0
	inPage := false
	chain := make([]*desktop.Element, 0, len(up))
	for i, c := range slices.Backward(up) {
		n := u.element(c, &kept, inPage)
		if i > 0 && rowRoles[n.Role] {
			var full com
			if hr := c.callObjOut(slotBuildUpdatedCache, u.cache, unsafe.Pointer(&full.p)); !failed(hr) && !full.isNil() {
				releaseTree(n)
				n = u.element(full, &kept, inPage)
			}
		}
		inPage = inPage || n.Role == "document"
		chain = append(chain, n)
	}
	if reachedRoot {
		chain[0].Name = title
	}
	for _, n := range chain {
		releaseTree(n)
		detach(n)
	}
	return chain, nil
}

// nativeWindow is the native window an element is, or 0 for one drawn
// inside another's window. It runs on the thread, on a live element.
func nativeWindow(el com) sys.HWND {
	var h uintptr
	if failed(el.callOut(slotCurrentNativeWindowHandle, unsafe.Pointer(&h))) {
		return 0
	}
	return sys.HWND(h)
}

// detach drops every handle of a read whose references were released, so
// nothing can act on it.
func detach(n *desktop.Element) {
	n.Ref = nil
	for _, c := range n.Children {
		detach(c)
	}
}
