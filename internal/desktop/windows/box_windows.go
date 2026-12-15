// The recording's box on Windows: a window of the driver's own, shaped as
// a frame and its label, over every other window, that takes no press.

package windows

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

var (
	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procSetWindowRgn               = user32.NewProc("SetWindowRgn")
	procInvalidateRect             = user32.NewProc("InvalidateRect")
	procBeginPaint                 = user32.NewProc("BeginPaint")
	procEndPaint                   = user32.NewProc("EndPaint")
	procFillRect                   = user32.NewProc("FillRect")
	procDrawTextW                  = user32.NewProc("DrawTextW")
	procGetDpiForWindow            = user32.NewProc("GetDpiForWindow")
	procCreateRectRgn              = gdi32.NewProc("CreateRectRgn")
	procCombineRgn                 = gdi32.NewProc("CombineRgn")
	procCreateSolidBrush           = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW                = gdi32.NewProc("CreateFontW")
	procSetBkMode                  = gdi32.NewProc("SetBkMode")
	procSetTextColor               = gdi32.NewProc("SetTextColor")
	procGetTextExtentPoint32W      = gdi32.NewProc("GetTextExtentPoint32W")
	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
)

// What the box's window is made and drawn with (winuser.h, wingdi.h).
const (
	wsPopup         = 0x80000000
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020 // a press goes through to the window under it
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000
	lwaAlpha        = 0x2
	wmPaint         = 0x000F
	wmApp           = 0x8000 // the box's own message: draw what was asked last
	swHide          = 0
	swpShowWindow   = 0x0040
	hwndTopmost     = ^uintptr(0) // HWND_TOPMOST, -1
	rgnOr           = 2
	rgnDiff         = 4
	bkTransparent   = 1
	dtLabel         = 0x0020 | 0x0004 | 0x0800 | 0x8000 // one line, centred up and down, no & prefix, cut with …
	fwSemiBold      = 600
	clearType       = 5

	// boxEdge is how thick the frame is, and boxPoints the label's text
	// size, both scaled by the screen's own scale.
	boxEdge   = 2
	boxPoints = 9
	// boxGood and boxBad are the frame's colours, as COLORREF (blue,
	// green, red): the web page's box's green and red.
	boxGood = 0x003d8015
	boxBad  = 0x002626dc
)

// box is the one box the driver draws: its window, made the first time a
// box is asked for, on a thread of its own that draws it, and what it
// shows now.
type box struct {
	start sync.Once
	ready chan struct{} // closed once the thread has made the window, or failed to
	hwnd  uintptr       // 0 when the window could not be made

	mu    sync.Mutex
	at    desktop.Rect // the element framed, on the screen
	label string
	good  bool
	shown bool
}

// theBox is the driver's box. It is the package's, as the window's
// procedure is called by Windows with nothing of the driver's.
var theBox = &box{ready: make(chan struct{})}

// BoxAt frames the element at x, y on the screen, labelled label, green
// when good and red otherwise, as desktop.Boxer: where the element is, is
// read through UI Automation, as ElementAt reads it. In a Java window,
// whose elements UI Automation does not see, the frame is the window's.
func (b *Backend) BoxAt(ctx context.Context, x, y int, label string, good bool) error {
	u := b.uia()
	if u == nil {
		return errors.New("UI Automation is not running")
	}
	pt := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32 // a POINT, passed by value
	at, err := call(ctx, u.w, "a read of where the element under the pointer is", readLimit, func() (desktop.Rect, error) { return u.placeAt(pt) }, nil)
	if err != nil {
		return err
	}
	return theBox.show(at, label, good)
}

// Unbox takes the box away, as desktop.Boxer.
func (b *Backend) Unbox(context.Context) error {
	theBox.hide()
	return nil
}

// placeAt is where the element at point pt is on the screen. It runs on
// the thread.
func (u *uia) placeAt(pt uintptr) (desktop.Rect, error) {
	var el com
	if hr := u.auto.callValObjOut(slotElementFromPointBuildCache, pt, u.one, unsafe.Pointer(&el.p)); failed(hr) || el.isNil() {
		return desktop.Rect{}, uiaErr(hr, "read the element under the pointer")
	}
	defer el.release()
	var rc rect
	if hr := el.callOut(slotCurrentBoundingRect, unsafe.Pointer(&rc)); failed(hr) {
		return desktop.Rect{}, uiaErr(hr, "read where the element under the pointer is")
	}
	return rc.toRect(), nil
}

// show draws the box around at, with label, in the colour good says.
func (b *box) show(at desktop.Rect, label string, good bool) error {
	b.start.Do(func() { go b.run() })
	<-b.ready
	if b.hwnd == 0 {
		return errors.New("the box's window could not be made")
	}
	b.mu.Lock()
	b.at, b.label, b.good, b.shown = at, label, good, at.W > 0 && at.H > 0
	b.mu.Unlock()
	procPostMessageW.Call(b.hwnd, wmApp, 0, 0)
	return nil
}

// hide takes the box off the screen; one never drawn has nothing to hide.
func (b *box) hide() {
	select {
	case <-b.ready:
	default:
		return
	}
	if b.hwnd == 0 {
		return
	}
	b.mu.Lock()
	b.shown = false
	b.mu.Unlock()
	procPostMessageW.Call(b.hwnd, wmApp, 0, 0)
}

// run makes the box's window and takes its messages, on a thread it keeps:
// a window belongs to the thread that made it. The window stays over
// every other, takes neither the focus nor a press, and is no window a
// read lists: a tool window with no title.
func (b *box) run() {
	runtime.LockOSThread()
	inst, _, _ := procGetModuleHandleW.Call(0)
	name, _ := syscall.UTF16PtrFromString("OpenSkydiveBox")
	class := wndClassEx{WndProc: syscall.NewCallback(boxProc), Instance: inst, ClassName: name}
	class.Size = uint32(unsafe.Sizeof(class))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class)))
	b.hwnd, _, _ = procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExTransparent|wsExLayered,
		uintptr(unsafe.Pointer(name)), 0, wsPopup, 0, 0, 0, 0, 0, 0, inst, 0)
	if b.hwnd != 0 {
		// A layered window shows nothing until it is told how solid it is.
		procSetLayeredWindowAttributes.Call(b.hwnd, 0, 255, lwaAlpha)
	}
	close(b.ready)
	if b.hwnd == 0 {
		return
	}
	var m msg
	for {
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); r == 0 || int32(r) == -1 {
			return
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// boxProc is the box's window procedure: its own message places and
// shapes the window as last asked, and a paint draws it.
func boxProc(hwnd, message, wparam, lparam uintptr) uintptr {
	switch message {
	case wmApp:
		theBox.place(hwnd)
		return 0
	case wmPaint:
		theBox.paint(hwnd)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wparam, lparam)
	return r
}

// scaled is n pixels at the screen's own scale, where 96 dots an inch is
// one to one.
func scaled(hwnd uintptr, n int) int {
	dpi := 96
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d != 0 {
			dpi = int(d)
		}
	}
	return n * dpi / 96
}

// labelFont makes the label's font at the screen's scale; the caller
// deletes it.
func labelFont(hwnd uintptr) uintptr {
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	height := -scaled(hwnd, boxPoints*96/72)
	f, _, _ := procCreateFontW.Call(uintptr(int32(height)), 0, 0, 0, fwSemiBold, 0, 0, 0, 1, 0, 0, clearType, 0, uintptr(unsafe.Pointer(face)))
	return f
}

// measure is the layout of the box as it is asked for now, with whether
// it shows, its label and its colour.
func (b *box) measure(hwnd uintptr) (l layout, label string, colour uintptr, shown bool) {
	b.mu.Lock()
	at, label, good, shown := b.at, b.label, b.good, b.shown
	b.mu.Unlock()
	colour = boxBad
	if good {
		colour = boxGood
	}
	text, _ := syscall.UTF16FromString(label)
	dc, _, _ := procGetDC.Call(hwnd)
	font := labelFont(hwnd)
	old, _, _ := procSelectObject.Call(dc, font)
	var size point
	procGetTextExtentPoint32W.Call(dc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&size)))
	procSelectObject.Call(dc, old)
	procDeleteObject.Call(font)
	procReleaseDC.Call(hwnd, dc)
	pad := scaled(hwnd, 6)
	return layoutOf(at, int(size.X)+2*pad, int(size.Y)+pad, scaled(hwnd, boxEdge)), label, colour, shown
}

// place puts the window where the box is asked for, shaped as its frame
// and its label so the element inside stays the app's own, or hides it.
func (b *box) place(hwnd uintptr) {
	l, _, _, shown := b.measure(hwnd)
	if !shown {
		procShowWindowAsync.Call(hwnd, swHide)
		return
	}
	f, e := l.frame, l.edge
	shape, _, _ := procCreateRectRgn.Call(uintptr(f.Left), uintptr(f.Top), uintptr(f.Right), uintptr(f.Bottom))
	inside, _, _ := procCreateRectRgn.Call(uintptr(f.Left+e), uintptr(f.Top+e), uintptr(f.Right-e), uintptr(f.Bottom-e))
	text, _, _ := procCreateRectRgn.Call(uintptr(l.label.Left), uintptr(l.label.Top), uintptr(l.label.Right), uintptr(l.label.Bottom))
	procCombineRgn.Call(shape, shape, inside, rgnDiff)
	procCombineRgn.Call(shape, shape, text, rgnOr)
	procDeleteObject.Call(inside)
	procDeleteObject.Call(text)
	procSetWindowRgn.Call(hwnd, shape, 1) // the window keeps the shape, and frees it
	w := l.window
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(int32(w.X)), uintptr(int32(w.Y)), uintptr(int32(w.W)), uintptr(int32(w.H)), swpNoActivate|swpShowWindow)
	procInvalidateRect.Call(hwnd, 0, 1)
}

// paint fills the window, which is only its frame and its label, with the
// box's colour, and writes the label in white.
func (b *box) paint(hwnd uintptr) {
	l, label, colour, _ := b.measure(hwnd)
	var ps paintStruct
	dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	brush, _, _ := procCreateSolidBrush.Call(colour)
	all := rect{0, 0, int32(l.window.W), int32(l.window.H)}
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&all)), brush)
	procDeleteObject.Call(brush)
	font := labelFont(hwnd)
	old, _, _ := procSelectObject.Call(dc, font)
	procSetBkMode.Call(dc, bkTransparent)
	procSetTextColor.Call(dc, 0x00ffffff)
	text, _ := syscall.UTF16FromString(label)
	pad := int32(scaled(hwnd, 6))
	in := rect{l.label.Left + pad, l.label.Top, l.label.Right - pad, l.label.Bottom}
	procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&in)), dtLabel)
	procSelectObject.Call(dc, old)
	procDeleteObject.Call(font)
	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}
