// Win32: the windows and their apps' processes, bringing a window to the
// front, an edit control's text and selection, a classic button's click,
// the pointer and the keyboard through SendInput, the screen and pictures
// of it, and DPI awareness.

package windows

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unsafe"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

var (
	user32 = sys.NewLazySystemDLL("user32.dll")
	gdi32  = sys.NewLazySystemDLL("gdi32.dll")
	dwmapi = sys.NewLazySystemDLL("dwmapi.dll")

	procGetWindowTextW                      = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW                = user32.NewProc("GetWindowTextLengthW")
	procIsIconic                            = user32.NewProc("IsIconic")
	procIsWindow                            = user32.NewProc("IsWindow")
	procIsWindowEnabled                     = user32.NewProc("IsWindowEnabled")
	procGetWindowLongPtrW                   = user32.NewProc("GetWindowLongPtrW")
	procGetWindowRect                       = user32.NewProc("GetWindowRect")
	procGetWindow                           = user32.NewProc("GetWindow")
	procFindWindowExW                       = user32.NewProc("FindWindowExW")
	procEnumChildWindows                    = user32.NewProc("EnumChildWindows")
	procSetForegroundWindow                 = user32.NewProc("SetForegroundWindow")
	procSwitchToThisWindow                  = user32.NewProc("SwitchToThisWindow")
	procShowWindowAsync                     = user32.NewProc("ShowWindowAsync")
	procIsZoomed                            = user32.NewProc("IsZoomed")
	procSetWindowPos                        = user32.NewProc("SetWindowPos")
	procPostMessageW                        = user32.NewProc("PostMessageW")
	procSendMessageTimeoutW                 = user32.NewProc("SendMessageTimeoutW")
	procSendInput                           = user32.NewProc("SendInput")
	procGetSystemMetrics                    = user32.NewProc("GetSystemMetrics")
	procSetProcessDpiAwarenessContext       = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware                  = user32.NewProc("SetProcessDPIAware")
	procGetThreadDpiAwarenessContext        = user32.NewProc("GetThreadDpiAwarenessContext")
	procGetAwarenessFromDpiAwarenessContext = user32.NewProc("GetAwarenessFromDpiAwarenessContext")
	procGetDC                               = user32.NewProc("GetDC")
	procReleaseDC                           = user32.NewProc("ReleaseDC")
	procGetKeyboardLayout                   = user32.NewProc("GetKeyboardLayout")
	procVkKeyScanExW                        = user32.NewProc("VkKeyScanExW")
	procToUnicodeEx                         = user32.NewProc("ToUnicodeEx")
	procGetKeyState                         = user32.NewProc("GetKeyState")
	procGetAsyncKeyState                    = user32.NewProc("GetAsyncKeyState")
	procMapVirtualKeyExW                    = user32.NewProc("MapVirtualKeyExW")
	procSetCursorPos                        = user32.NewProc("SetCursorPos")
	procGetCursorPos                        = user32.NewProc("GetCursorPos")
	procEnumDisplayMonitors                 = user32.NewProc("EnumDisplayMonitors")
	procPhysicalToLogicalPoint              = user32.NewProc("PhysicalToLogicalPointForPerMonitorDPI")
	procWindowFromPoint                     = user32.NewProc("WindowFromPoint")
	procGetAncestor                         = user32.NewProc("GetAncestor")
	procOpenInputDesktop                    = user32.NewProc("OpenInputDesktop")
	procGetUserObjectInformationW           = user32.NewProc("GetUserObjectInformationW")
	procCloseDesktop                        = user32.NewProc("CloseDesktop")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")

	procDwmFlush = dwmapi.NewProc("DwmFlush")
)

// Win32's flags and codes (winuser.h, wingdi.h).
const (
	gwlExStyle         = -20
	gwOwner            = 4
	gaRoot             = 2
	wsExToolWindow     = 0x00000080
	wsExAppWindow      = 0x00040000
	swRestore          = 9
	swMinimize         = 6
	swMaximize         = 3
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
	swpAsync           = 0x4000 // SWP_ASYNCWINDOWPOS: a hung app cannot block the call
	wmSysCommand       = 0x0112
	scClose            = 0xF060
	wmGetText          = 0x000D
	wmGetTextLength    = 0x000E
	emGetSel           = 0x00B0
	emSetSel           = 0x00B1
	bmClick            = 0x00F5
	wmCommand          = 0x0111
	cbGetCount         = 0x0146
	cbGetLBText        = 0x0148
	cbGetLBTextLen     = 0x0149
	cbGetCurSel        = 0x0147
	cbSetCurSel        = 0x014E
	cbnSelChange       = 1
	cbsDropDownList    = 0x0003 // the style of a dropdown list nobody types in
	gwlStyle           = -16
	gwlpID             = -12
	gaParent           = 1
	smtoAbortIfHung    = 0x0002
	messageLimit       = 2000 // ms an app has to answer one message sent to its window
	smXVirtual         = 76
	smYVirtual         = 77
	smCXVirtual        = 78
	smCYVirtual        = 79
	smSwapButton       = 23
	srcCopy            = 0x00CC0020
	captureBlt         = 0x40000000
	dibRGBColors       = 0
	mapVKToVSC         = 0
	mapVKToChar        = 2
	vkNoName           = 0xfc // a key that does nothing, sent to be the last input
	vkReturn           = 0x0d
	vkShift            = 0x10
	vkCapital          = 0x14
	toUnicodeKeepState = 0x4 // ToUnicodeEx leaves the keyboard's state alone
	vkTab              = 0x09
	vkNumpad0          = 0x60
	vkDivide           = 0x6f // the last number-pad key
	dpiPerMonitorAware = 2    // DPI_AWARENESS_PER_MONITOR_AWARE
	desktopReadObjects = 0x0001
	uoiName            = 2
	maxOwnerHops       = 64
)

// dpiPerMonitorAwareV2 is DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, the
// handle value -4.
const dpiPerMonitorAwareV2 = ^uintptr(3)

// beDPIAware makes the process per-monitor DPI aware, so every point it
// reads or sends is a physical pixel, and reads back what it got: a
// manifest that set the awareness first makes the set fail. It must come
// before any window call.
func beDPIAware() error {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		procSetProcessDpiAwarenessContext.Call(dpiPerMonitorAwareV2)
	} else {
		procSetProcessDPIAware.Call() // before Windows 10 1703: system aware at least
	}
	if procGetThreadDpiAwarenessContext.Find() != nil || procGetAwarenessFromDpiAwarenessContext.Find() != nil {
		return errors.New("Windows is older than Windows 10 1607: points on a scaled display may land wrong")
	}
	c, _, _ := procGetThreadDpiAwarenessContext.Call()
	if a, _, _ := procGetAwarenessFromDpiAwarenessContext.Call(c); int32(a) != dpiPerMonitorAware {
		return fmt.Errorf("the process is not per-monitor DPI aware (awareness %d): points on a scaled display may land wrong", int32(a))
	}
	return nil
}

// interactiveSession refuses session 0, where services run, which has no
// desktop to drive.
func interactiveSession() error {
	var id uint32
	if err := sys.ProcessIdToSessionId(sys.GetCurrentProcessId(), &id); err == nil && id == 0 {
		return errors.New("the driver runs in session 0 (as a service), which has no desktop: run it in the signed-in user's session")
	}
	return nil
}

// unlocked refuses while no input reaches apps.
func unlocked() error {
	if !strings.EqualFold(inputDesktop(), "Default") {
		return errors.New("the screen is locked, or a Windows security prompt (UAC, sign-in) is up: no input reaches apps until it is gone")
	}
	return nil
}

// inputDesktop is the name of the desktop taking input: "Default", or ""
// when it cannot be opened, as while the screen is locked or a UAC prompt
// shows on the secure desktop.
func inputDesktop() string {
	d, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if d == 0 {
		return ""
	}
	defer procCloseDesktop.Call(d)
	buf := make([]uint16, 64)
	var need uint32
	if r, _, _ := procGetUserObjectInformationW.Call(d, uoiName, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need))); uint32(r) == 0 {
		return ""
	}
	return fromUTF16(buf)
}

// exStyleIndex, styleIndex and idIndex are GWL_EXSTYLE, GWL_STYLE and
// GWLP_ID as variables: converted at run time, a negative int sign-extends
// as GetWindowLongPtrW reads it.
var (
	exStyleIndex int32 = gwlExStyle
	styleIndex   int32 = gwlStyle
	idIndex      int32 = gwlpID
)

// desktopClasses are the desktop behind every window, never listed.
var desktopClasses = map[string]bool{"Progman": true, "WorkerW": true}

// taskbars are the taskbar's windows by class, with the titles they are
// listed under, as they have none of their own. They are listed so the
// agent can read the tray (battery, network, clock) and the running apps.
var taskbars = map[string]string{"Shell_TrayWnd": "Taskbar", "Shell_SecondaryTrayWnd": "Taskbar (another screen)"}

// EnumWindows calls back on the calling thread before it returns, so one
// lock covers the slice its callback fills.
var (
	enumMu   sync.Mutex
	enumSeen []sys.HWND
	enumCB   = syscall.NewCallback(func(hwnd sys.HWND, _ uintptr) uintptr {
		enumSeen = append(enumSeen, hwnd)
		return 1
	})
)

// enumWindows lists the top-level windows, front to back.
func enumWindows() ([]sys.HWND, error) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumSeen = nil
	if err := sys.EnumWindows(enumCB, nil); err != nil {
		return nil, fmt.Errorf("list windows: %w", err)
	}
	return enumSeen, nil
}

// windowText is a window's title.
func windowText(h sys.HWND) string {
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(h))
	if int32(n) <= 0 {
		return ""
	}
	buf := make([]uint16, int32(n)+1)
	procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return fromUTF16(buf)
}

// EnumChildWindows, like EnumWindows, calls back before it returns, so one
// lock covers the slice its callback fills.
var (
	childMu   sync.Mutex
	childSeen []sys.HWND
	childCB   = syscall.NewCallback(func(hwnd sys.HWND, _ uintptr) uintptr {
		childSeen = append(childSeen, hwnd)
		return 1
	})
)

// descendants are a window's child windows at every depth, those of other
// processes included, such as a web view's.
func descendants(h sys.HWND) []sys.HWND {
	childMu.Lock()
	defer childMu.Unlock()
	childSeen = nil
	procEnumChildWindows.Call(uintptr(h), childCB, 0)
	return childSeen
}

// className is a window's class name.
func className(h sys.HWND) string {
	buf := make([]uint16, 256)
	n, err := sys.GetClassName(h, &buf[0], int32(len(buf)))
	if err != nil || n <= 0 {
		return ""
	}
	return fromUTF16(buf[:n])
}

// isWindow reports whether a window is still open.
func isWindow(h sys.HWND) bool {
	r, _, _ := procIsWindow.Call(uintptr(h))
	return uint32(r) != 0
}

// isIconic reports whether a window is minimised.
func isIconic(h sys.HWND) bool {
	r, _, _ := procIsIconic.Call(uintptr(h))
	return uint32(r) != 0
}

// isZoomed reports whether a window is maximised.
func isZoomed(h sys.HWND) bool {
	r, _, _ := procIsZoomed.Call(uintptr(h))
	return uint32(r) != 0
}

// owner is the window that owns a window, such as a dialog's main window,
// or 0.
func owner(h sys.HWND) sys.HWND {
	r, _, _ := procGetWindow.Call(uintptr(h), gwOwner)
	return sys.HWND(r)
}

// inFrontOf reports whether the front window fg is h or a window h owns,
// its dialog or popup: either way h's app has the keyboard.
func inFrontOf(fg, h sys.HWND) bool {
	for i := 0; fg != 0 && i < maxOwnerHops; i++ {
		if fg == h {
			return true
		}
		fg = owner(fg)
	}
	return false
}

// frameBounds is a window's visible frame, in physical pixels, without the
// invisible resize borders GetWindowRect counts.
func frameBounds(h sys.HWND) (desktop.Rect, bool) {
	var rc rect
	if sys.DwmGetWindowAttribute(h, sys.DWMWA_EXTENDED_FRAME_BOUNDS, unsafe.Pointer(&rc), uint32(unsafe.Sizeof(rc))) != nil {
		if r, _, _ := procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&rc))); uint32(r) == 0 {
			return desktop.Rect{}, false
		}
	}
	return rc.toRect(), true
}

// cloaked reports whether Windows hides a window that is otherwise
// visible: a suspended Store app's, or one on another virtual desktop.
func cloaked(h sys.HWND) bool {
	var v uint32
	return sys.DwmGetWindowAttribute(h, sys.DWMWA_CLOAKED, unsafe.Pointer(&v), 4) == nil && v != 0
}

// windowPID is the process that made a window, or 0.
func windowPID(h sys.HWND) uint32 {
	var pid uint32
	if _, err := sys.GetWindowThreadProcessId(h, &pid); err != nil {
		return 0
	}
	return pid
}

// appPID is the process a window belongs to. A Store app's frame belongs
// to ApplicationFrameHost, which hosts many apps, so the app's own process
// is the one that owns the CoreWindow inside the frame, or, while the app
// is minimised and suspended, a top-level CoreWindow of the same title.
func appPID(h sys.HWND, class string, title string) uint32 {
	host := windowPID(h)
	if class != "ApplicationFrameWindow" {
		return host
	}
	core, _ := sys.UTF16PtrFromString("Windows.UI.Core.CoreWindow")
	if c, _, _ := procFindWindowExW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(core)), 0); c != 0 {
		if pid := windowPID(sys.HWND(c)); pid != 0 {
			return pid
		}
	}
	for c := uintptr(0); ; {
		c, _, _ = procFindWindowExW.Call(0, c, uintptr(unsafe.Pointer(core)), 0)
		if c == 0 {
			return host
		}
		if pid := windowPID(sys.HWND(c)); pid != 0 && pid != host && windowText(sys.HWND(c)) == title {
			return pid
		}
	}
}

// is32bit reports a 32-bit process on 64-bit Windows, false when it
// cannot tell.
func is32bit(pid uint32) bool {
	p, err := sys.OpenProcess(sys.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer sys.CloseHandle(p)
	var wow bool
	return sys.IsWow64Process(p, &wow) == nil && wow
}

// processImage is the path of a process's program, or "".
func processImage(pid uint32) string {
	p, err := sys.OpenProcess(sys.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer sys.CloseHandle(p)
	buf := make([]uint16, sys.MAX_LONG_PATH)
	n := uint32(len(buf))
	if sys.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return fromUTF16(buf[:n])
}

// processName is a process's program name without .exe.
func processName(pid uint32) string {
	name := baseName(processImage(pid))
	if strings.HasSuffix(strings.ToLower(name), ".exe") {
		name = name[:len(name)-4]
	}
	return name
}

// windows lists the app windows front to back, much as Alt+Tab does:
// visible, not cloaked, and not the desktop. A tool window is listed only
// when it asks for the taskbar, is a titled window another owns (a
// floating dialog), or has the focus (a panel of the shell's, such as
// Start or quick settings, while it is open). The taskbar is listed too.
// A minimised window is listed without bounds.
func windows() ([]desktop.Window, error) {
	hs, err := enumWindows()
	if err != nil {
		return nil, err
	}
	fg := sys.GetForegroundWindow()
	out := []desktop.Window{}
	for _, h := range hs {
		class := className(h)
		if !sys.IsWindowVisible(h) || cloaked(h) || desktopClasses[class] {
			continue
		}
		title, taskbar := taskbars[class]
		if !taskbar {
			title = windowText(h)
		}
		ex, _, _ := procGetWindowLongPtrW.Call(uintptr(h), uintptr(exStyleIndex))
		if ex&wsExToolWindow != 0 && ex&wsExAppWindow == 0 && (owner(h) == 0 || title == "") && !taskbar && h != fg {
			continue
		}
		w := desktop.Window{ID: int64(h), Title: title, Focused: h == fg, Minimized: isIconic(h), Maximized: isZoomed(h)}
		if !w.Minimized {
			b, ok := frameBounds(h)
			if !ok || empty(b) {
				continue
			}
			w.Bounds = b
		}
		pid := appPID(h, class, title)
		if pid == 0 {
			continue
		}
		w.PID, w.App = int(pid), processName(pid)
		out = append(out, w)
	}
	return out, nil
}

// restore brings a minimised window back without waiting on its app, as a
// hung app would hang ShowWindow, then waits until it is drawn.
func restore(ctx context.Context, h sys.HWND) error {
	if !isIconic(h) {
		return nil
	}
	procShowWindowAsync.Call(uintptr(h), swRestore)
	for i := 0; isIconic(h); i++ {
		if i == 40 || ctx.Err() != nil {
			return fmt.Errorf("window %d did not come back from minimised (its app may be hung)", h)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if procDwmFlush.Find() == nil {
		procDwmFlush.Call() // until the restored frame is on the screen
	}
	return nil
}

// activate brings a window to the front, the way Windows allows: restored
// if minimised, then SetForegroundWindow. When Windows' foreground lock
// refuses, it tries again, up to three times, each after a key that does
// nothing (VK_NONAME) makes this process the last to send input; a lone
// Alt would do the same but open the front app's menu bar. Last comes the
// switch Alt+Tab makes. Each try is checked, never assumed, and the
// window's own dialog in front of it counts. A key Windows refuses does
// not end the tries: the ones after it, and the switch, still go.
func activate(ctx context.Context, h sys.HWND) error {
	if !isWindow(h) {
		return fmt.Errorf("window %d is closed", h)
	}
	if err := unlocked(); err != nil {
		return err
	}
	if err := restore(ctx, h); err != nil {
		return err
	}
	var keyErr error // the first key Windows refused, told with the refusal
	for try := range 4 {
		if try > 0 {
			if err := sendKeys([]keyboardInput{{Type: inputKeyboard, Vk: vkNoName}, {Type: inputKeyboard, Vk: vkNoName, Flags: keyUp}}); err != nil && keyErr == nil {
				keyErr = err
			}
		}
		procSetForegroundWindow.Call(uintptr(h))
		for range 5 {
			if inFrontOf(sys.GetForegroundWindow(), h) {
				return nil
			}
			if ctx.Err() != nil {
				return fmt.Errorf("window %d did not come to the front", h)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	// Windows grants the switch Alt+Tab makes (SwitchToThisWindow with
	// fAltTab set) where it refuses a program's own request.
	if procSwitchToThisWindow.Find() == nil {
		procSwitchToThisWindow.Call(uintptr(h), 1)
		for range 12 {
			if inFrontOf(sys.GetForegroundWindow(), h) {
				return nil
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	err := fmt.Errorf("window %d did not come to the front: Windows refused to switch to it (click it or its taskbar button first)", h)
	if keyErr != nil {
		return fmt.Errorf("%w; the key sent before a retry failed too: %v", err, keyErr)
	}
	return err
}

// setWindowState minimises, maximises or restores a window as its title
// bar's buttons do, without waiting on its app, as a hung app would hang
// ShowWindow. Windows activates a window it maximises or restores, and
// the next one when it minimises one.
func setWindowState(h sys.HWND, state string) error {
	cmd, ok := map[string]uintptr{"minimize": swMinimize, "maximize": swMaximize, "restore": swRestore}[state]
	if !ok {
		return fmt.Errorf("unknown window state %q", state)
	}
	if err := inputAllowed(h, fmt.Sprintf("window %d", h)); err != nil {
		return err
	}
	if r, _, err := procShowWindowAsync.Call(uintptr(h), cmd); uint32(r) == 0 {
		return fmt.Errorf("Windows refused to %s window %d: %v", state, h, err)
	}
	return nil
}

// placeWindow moves and sizes a window so that its visible frame, the
// bounds windows lists, is r. SetWindowPos takes the whole rectangle, with
// the invisible resize borders, so those are added back as the window
// has them now. It does not wait on the app, so a hung app cannot block
// it. A minimised or maximised window is restored first.
func placeWindow(ctx context.Context, h sys.HWND, r desktop.Rect) error {
	if err := inputAllowed(h, fmt.Sprintf("window %d", h)); err != nil {
		return err
	}
	if isIconic(h) || isZoomed(h) {
		procShowWindowAsync.Call(uintptr(h), swRestore)
		for i := 0; isIconic(h) || isZoomed(h); i++ {
			if i == 40 || ctx.Err() != nil {
				return fmt.Errorf("window %d did not come back from minimised or maximised (its app may be hung)", h)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	var wr rect
	if ok, _, err := procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&wr))); uint32(ok) == 0 {
		return fmt.Errorf("read window %d's rectangle: %v", h, err)
	}
	whole := wr.toRect()
	frame, ok := frameBounds(h)
	if !ok {
		frame = whole
	}
	x, y := r.X-(frame.X-whole.X), r.Y-(frame.Y-whole.Y)
	w, ht := r.W+whole.W-frame.W, r.H+whole.H-frame.H
	if ok, _, err := procSetWindowPos.Call(uintptr(h), 0, uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(ht)), swpNoZOrder|swpNoActivate|swpAsync); uint32(ok) == 0 {
		return fmt.Errorf("Windows refused to move window %d: %v", h, err)
	}
	return nil
}

// closeWindow asks a window to close as its title bar's close button does,
// with a posted WM_SYSCOMMAND, so a hung app cannot block the call. Its
// app may ask first, and a window whose close is disabled stays open.
func closeWindow(h sys.HWND) error {
	if err := inputAllowed(h, fmt.Sprintf("window %d", h)); err != nil {
		return err
	}
	if ok, _, err := procPostMessageW.Call(uintptr(h), wmSysCommand, scClose, 0); uint32(ok) == 0 {
		return fmt.Errorf("Windows refused to ask window %d to close: %v", h, err)
	}
	return nil
}

// editText is a Win32 edit control's text, up to most UTF-16 units, read
// with WM_GETTEXT, whose text Windows copies across from the control's
// process. The messages are sent with a timeout, as a hung app would hang
// SendMessage.
func editText(h sys.HWND, most int) (string, error) {
	var n, got uintptr
	if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), wmGetTextLength, 0, 0, smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&n))); r == 0 {
		return "", fmt.Errorf("read the text of window %d: %w", h, err)
	}
	buf := make([]uint16, min(int(n), most)+1)
	if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&got))); r == 0 {
		return "", fmt.Errorf("read the text of window %d: %w", h, err)
	}
	return string(utf16.Decode(buf[:min(int(got), len(buf)-1)])), nil
}

// selectEdit selects UTF-16 units start to end (not included) of a Win32
// edit control's text with EM_SETSEL, and reads the selection back with
// EM_GETSEL, which gives its ends in the low and high words, to check the
// control took it.
func selectEdit(h sys.HWND, start, end int) error {
	var sel uintptr
	if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), emSetSel, uintptr(start), uintptr(end), smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&sel))); r == 0 {
		return fmt.Errorf("select text in window %d: %w", h, err)
	}
	if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), emGetSel, 0, 0, smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&sel))); r == 0 {
		return fmt.Errorf("read the selection of window %d: %w", h, err)
	}
	if int(sel&0xffff) != start || int(sel>>16&0xffff) != end {
		return errors.New("the text box did not take the selection: drag over the text with the pointer, or use keys")
	}
	return nil
}

// pressButton presses a classic button by posting it BM_CLICK. Its app
// runs the click once the call has returned, so a click that opens a modal
// dialog never holds up the driver; whether the click did what it should
// is for a read of the window to show. A button that is disabled or hidden
// is refused, as its click would do nothing. toFront brings the button's
// window to the front first, for a button that takes BM_CLICK only in an
// active window (buttonClass).
func pressButton(ctx context.Context, h sys.HWND, toFront bool) error {
	if r, _, _ := procIsWindowEnabled.Call(uintptr(h)); uint32(r) == 0 || !sys.IsWindowVisible(h) {
		return errors.New("the button is disabled or hidden, so a click would do nothing")
	}
	if err := morePrivileged(h, fmt.Sprintf("button %d", h)); err != nil {
		return err
	}
	if toFront {
		root, _, _ := procGetAncestor.Call(uintptr(h), gaRoot)
		if err := activate(ctx, sys.HWND(root)); err != nil {
			return err
		}
	}
	if r, _, err := procPostMessageW.Call(uintptr(h), bmClick, 0, 0); uint32(r) == 0 {
		return fmt.Errorf("post a click to button %d: %w", h, err)
	}
	return nil
}

// dropdownList reports whether a window is a classic dropdown list nobody
// types in: a combobox (comboClass) in the CBS_DROPDOWNLIST style.
func dropdownList(h sys.HWND) bool {
	if h == 0 || !comboClass(className(h)) {
		return false
	}
	style, _, _ := procGetWindowLongPtrW.Call(uintptr(h), uintptr(styleIndex))
	return style&3 == cbsDropDownList
}

// classesUp lists the classes of a window and of each window it sits in,
// up to its top-level window, its own first, as fileDialogField takes
// them.
func classesUp(h sys.HWND) []string {
	root := rootOf(h)
	var classes []string
	for h != 0 {
		classes = append(classes, className(h))
		if h == root {
			break
		}
		up, _, _ := procGetAncestor.Call(uintptr(h), gaParent)
		h = sys.HWND(up)
	}
	return classes
}

// chooseListItem chooses the item named v in a classic dropdown list by
// the list's own messages: found among its items as the core compares a
// value read back (desktop.SameValue), selected (CB_SETCURSEL), and the
// list's parent told that the selection changed (CBN_SELCHANGE), as
// choosing with the arrow keys tells it. Through UI Automation a set
// changes only the text the list shows, and the app never hears of the
// choice. An item already chosen is left alone, so the app hears nothing.
//
// The parent is told by a posted message, as a button's click is, so an
// app that opens a dialog on the change never holds the driver up. A name
// the list lacks is refused, naming its items; so is a list that is
// disabled or hidden.
func chooseListItem(h sys.HWND, v string) error {
	if r, _, _ := procIsWindowEnabled.Call(uintptr(h)); uint32(r) == 0 || !sys.IsWindowVisible(h) {
		return errors.New("the dropdown is disabled or hidden, so a choice would do nothing")
	}
	if err := morePrivileged(h, fmt.Sprintf("dropdown %d", h)); err != nil {
		return err
	}
	items, err := dropdownItems(h)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(items, func(item string) bool { return protocol.SameValue(item, v) })
	if i < 0 {
		return fmt.Errorf("the dropdown has no option %q; its options: %s", v, desktop.OptionNames(items))
	}
	var cur uintptr
	if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), cbGetCurSel, 0, 0, smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&cur))); r == 0 {
		return fmt.Errorf("read the choice of dropdown %d: %w", h, err)
	}
	if int(int32(cur)) == i {
		return nil
	}
	var got uintptr
	if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), cbSetCurSel, uintptr(i), 0, smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&got))); r == 0 {
		return fmt.Errorf("choose the option in dropdown %d: %w", h, err)
	}
	parent, _, _ := procGetAncestor.Call(uintptr(h), gaParent)
	id, _, _ := procGetWindowLongPtrW.Call(uintptr(h), uintptr(idIndex))
	if r, _, err := procPostMessageW.Call(parent, wmCommand, cbnSelChange<<16|id&0xffff, uintptr(h)); uint32(r) == 0 {
		return fmt.Errorf("tell dropdown %d's window of the choice: %w", h, err)
	}
	return nil
}

// dropdownItems reads every item of a classic dropdown list, in order,
// each sent with a timeout, as a hung app would hang SendMessage. A list
// that does not answer, or answers that it has no such item, is an error,
// never a list of blank items. An item longer than desktop.MaxTextRunes
// reads as "", as no value is that long.
//
// The buffer an item is read into travels as a pointer and becomes a
// number only inside the system call's own arguments: made a number
// earlier, a buffer on the stack could move before Windows writes to it.
func dropdownItems(h sys.HWND) ([]string, error) {
	send := func(msg, wparam uintptr, lparam unsafe.Pointer, what string) (uintptr, error) {
		var res uintptr
		if r, _, err := procSendMessageTimeoutW.Call(uintptr(h), msg, wparam, uintptr(lparam), smtoAbortIfHung, messageLimit, uintptr(unsafe.Pointer(&res))); r == 0 {
			return 0, fmt.Errorf("read %s of dropdown %d: %w", what, h, err)
		}
		if int32(res) < 0 {
			return 0, fmt.Errorf("read %s of dropdown %d: it has none", what, h)
		}
		return res, nil
	}
	n, err := send(cbGetCount, 0, nil, "the items")
	if err != nil {
		return nil, err
	}
	items := make([]string, n)
	for i := range items {
		size, err := send(cbGetLBTextLen, uintptr(i), nil, fmt.Sprintf("item %d", i+1))
		if err != nil {
			return nil, err
		}
		if size > desktop.MaxTextRunes {
			continue
		}
		buf := make([]uint16, size+1)
		got, err := send(cbGetLBText, uintptr(i), unsafe.Pointer(&buf[0]), fmt.Sprintf("item %d", i+1))
		if err != nil {
			return nil, err
		}
		items[i] = string(utf16.Decode(buf[:min(got, size)]))
	}
	return items, nil
}

// integrity is a process's mandatory integrity level (its label's RID), or
// 0 when it cannot be read. denied says the process or its token refused
// to open, which for a process with a window means it has more privilege.
func integrity(pid uint32) (rid uint32, denied bool) {
	p, err := sys.OpenProcess(sys.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, errors.Is(err, sys.ERROR_ACCESS_DENIED)
	}
	defer sys.CloseHandle(p)
	var tok sys.Token
	if err := sys.OpenProcessToken(p, sys.TOKEN_QUERY, &tok); err != nil {
		return 0, errors.Is(err, sys.ERROR_ACCESS_DENIED)
	}
	defer tok.Close()
	var n uint32
	_ = sys.GetTokenInformation(tok, sys.TokenIntegrityLevel, nil, 0, &n)
	if n == 0 {
		return 0, false
	}
	buf := make([]uint64, (n+7)/8) // 8-byte aligned: the label starts with a pointer
	if sys.GetTokenInformation(tok, sys.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&buf[0])), n, &n) != nil {
		return 0, false
	}
	sid := (*sys.Tokenmandatorylabel)(unsafe.Pointer(&buf[0])).Label.Sid
	if sid == nil || sid.SubAuthorityCount() == 0 {
		return 0, false
	}
	return sid.SubAuthority(uint32(sid.SubAuthorityCount() - 1)), false
}

// ownIntegrity is the driver's own integrity level, read once.
var ownIntegrity = sync.OnceValue(func() uint32 { rid, _ := integrity(sys.GetCurrentProcessId()); return rid })

// keysAllowed refuses keys Windows would drop without a word: see
// inputAllowed. Keys go to the front window.
func keysAllowed() error { return inputAllowed(sys.GetForegroundWindow(), "the front window") }

// pointerAllowed refuses pointer input Windows would drop without a word:
// see inputAllowed. The pointer goes to the window under it.
func pointerAllowed(x, y int) error {
	at := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32 // a POINT, passed by value
	h, _, _ := procWindowFromPoint.Call(at)
	if h != 0 {
		h, _, _ = procGetAncestor.Call(h, gaRoot)
	}
	return inputAllowed(sys.HWND(h), fmt.Sprintf("the window at %d,%d", x, y))
}

// inputAllowed refuses input to window h that Windows would drop without a
// word: while the screen is locked or a UAC prompt is up, and to a window
// of an app with more privilege than the driver (run as administrator).
// what names the window in the refusal.
func inputAllowed(h sys.HWND, what string) error {
	if err := unlocked(); err != nil {
		return err
	}
	return morePrivileged(h, what)
}

// morePrivileged refuses a window of an app with more privilege than the
// driver (run as administrator), whose app Windows keeps from the driver's
// input and posted messages, without a word. what names the window in the
// refusal.
func morePrivileged(h sys.HWND, what string) error {
	if h == 0 {
		return nil
	}
	pid := windowPID(h)
	if pid == 0 {
		return nil
	}
	theirs, denied := integrity(pid)
	if ours := ownIntegrity(); denied || (theirs != 0 && ours != 0 && theirs > ours) {
		return fmt.Errorf("%s (%s, pid %d) runs with more privilege than the driver (as administrator); Windows drops input sent to it, so run the driver as administrator too", what, processName(pid), pid)
	}
	return nil
}

// sendMouse sends pointer input in one SendInput.
func sendMouse(in []mouseInput) error {
	if len(in) == 0 {
		return nil
	}
	r, _, err := procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	if int(uint32(r)) != len(in) {
		return fmt.Errorf("Windows took %d of %d mouse events (%v)", uint32(r), len(in), err)
	}
	return nil
}

// sendKeys sends key input in one SendInput.
func sendKeys(in []keyboardInput) error {
	if len(in) == 0 {
		return nil
	}
	r, _, err := procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	if int(uint32(r)) != len(in) {
		return fmt.Errorf("Windows took %d of %d key events (%v)", uint32(r), len(in), err)
	}
	return nil
}

// moveTo puts the pointer on a physical pixel exactly, checks it got
// there, and sends a motion that moves nothing, so the app under it sees
// the pointer arrive: SetCursorPos alone sends no mouse input.
func moveTo(x, y int) error {
	if r, _, err := procSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y))); uint32(r) == 0 {
		return fmt.Errorf("move the pointer to %d,%d: %v", x, y, err)
	}
	var p point
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); uint32(r) != 0 && (int(p.X) != x || int(p.Y) != y) {
		return fmt.Errorf("the pointer went to %d,%d, not %d,%d (another app holds it, or the point is off every screen)", p.X, p.Y, x, y)
	}
	return sendMouse([]mouseInput{{Type: inputMouse, Flags: mouseMove}})
}

// buttonFlags are each button's press and release flags.
var buttonFlags = map[string][2]uint32{
	"left":   {mouseLeftDown, mouseLeftUp},
	"right":  {mouseRightDown, mouseRightUp},
	"middle": {mouseMiddleDown, mouseMiddleUp},
}

// holdModifiers presses modifiers in a SendInput of their own and returns
// what lets them go. The release is sent on every path, and once more if
// Windows refused it, so no modifier stays down on the person's keyboard.
func holdModifiers(mods []string, hkl uintptr) (release func(), err error) {
	down, up := modifierEvents(mods, hkl)
	release = func() {
		if sendKeys(up) != nil {
			time.Sleep(10 * time.Millisecond)
			sendKeys(up)
		}
	}
	if err := sendKeys(down); err != nil {
		release() // some may have gone down
		return func() {}, err
	}
	return release, nil
}

// sentButton is the button to send for one a person names. Left means the
// primary button, and with the buttons swapped for a left-handed mouse,
// Windows reads a sent left button as the secondary one.
func sentButton(button string) string {
	if metric(smSwapButton) != 0 {
		switch button {
		case "left":
			return "right"
		case "right":
			return "left"
		}
	}
	return button
}

// click clicks count times with a button at a point, modifiers held.
func click(x, y int, button string, count int, mods []string) error {
	f, ok := buttonFlags[sentButton(button)]
	if !ok {
		return fmt.Errorf("unknown button %q", button)
	}
	if err := pointerAllowed(x, y); err != nil {
		return err
	}
	if err := moveTo(x, y); err != nil {
		return err
	}
	release, err := holdModifiers(mods, frontLayout())
	if err != nil {
		return err
	}
	defer release()
	var in []mouseInput
	for range count {
		in = append(in, mouseInput{Type: inputMouse, Flags: f[0]}, mouseInput{Type: inputMouse, Flags: f[1]})
	}
	if err := sendMouse(in); err != nil { // one SendInput, so a double click is one gesture
		sendMouse([]mouseInput{{Type: inputMouse, Flags: f[1]}}) // never leave the button down
		return err
	}
	time.Sleep(50 * time.Millisecond) // the app takes the click before the modifiers go up
	return nil
}

// drag presses the primary button at path's first point, holds, moves
// through the rest a step apart (each a pointer move and the motion an app
// reads, as moveTo sends), holds again, and lets go at the last. Both ends
// are checked as a click's point is. A drag stopped before its end goes
// back to its first point before the button goes up, so it drops nothing
// where it was not aimed, and the button never stays down.
func drag(ctx context.Context, path [][2]int, step, hold time.Duration) error {
	if len(path) < 2 {
		return errors.New("a drag needs two points")
	}
	f := buttonFlags[sentButton("left")]
	for _, p := range [][2]int{path[0], path[len(path)-1]} {
		if err := pointerAllowed(p[0], p[1]); err != nil {
			return err
		}
	}
	if err := moveTo(path[0][0], path[0][1]); err != nil {
		return err
	}
	up := []mouseInput{{Type: inputMouse, Flags: f[1]}}
	if err := sendMouse([]mouseInput{{Type: inputMouse, Flags: f[0]}}); err != nil {
		sendMouse(up)
		return err
	}
	done := false
	defer func() {
		if !done {
			moveTo(path[0][0], path[0][1])
			if sendMouse(up) != nil {
				time.Sleep(10 * time.Millisecond)
				sendMouse(up)
			}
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
		if err := moveTo(p[0], p[1]); err != nil {
			return err
		}
		if err := wait(step); err != nil {
			return err
		}
	}
	if err := wait(hold); err != nil {
		return err
	}
	err := sendMouse(up)
	done = err == nil
	return err
}

// scroll turns the wheel by amount notches over a point, in a direction.
func scroll(x, y int, dir string, amount int) error {
	if err := pointerAllowed(x, y); err != nil {
		return err
	}
	if err := moveTo(x, y); err != nil {
		return err
	}
	flags, delta := uint32(mouseWheel), int32(wheelDelta) // up: away from the person
	switch dir {
	case "down":
		delta = -wheelDelta
	case "left":
		flags, delta = mouseHWheel, -wheelDelta
	case "right":
		flags = mouseHWheel
	case "up":
	default:
		return fmt.Errorf("unknown direction %q", dir)
	}
	for range amount {
		if err := sendMouse([]mouseInput{{Type: inputMouse, Flags: flags, MouseData: uint32(delta)}}); err != nil {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// frontLayout is the keyboard layout of the front window's thread. Each
// app has its own, and keys are looked up on the one that reads them.
func frontLayout() uintptr {
	var tid uint32
	if fg := sys.GetForegroundWindow(); fg != 0 {
		var pid uint32
		tid, _ = sys.GetWindowThreadProcessId(fg, &pid)
	}
	hkl, _, _ := procGetKeyboardLayout.Call(uintptr(tid))
	return hkl
}

// keyEvent is one press or release of a key on a layout.
func keyEvent(k vkey, up bool, hkl uintptr) keyboardInput {
	scan, _, _ := procMapVirtualKeyExW.Call(uintptr(k.vk), mapVKToVSC, hkl)
	e := keyboardInput{Type: inputKeyboard, Vk: k.vk, Scan: uint16(scan)}
	if k.ext {
		e.Flags |= keyExtended
	}
	if up {
		e.Flags |= keyUp
	}
	return e
}

// textKey is the key that types a character on a layout, and whether
// Shift goes with it, as a person's keyboard types it: Caps Lock as it is,
// checked with the layout itself (ToUnicodeEx). It is false when no key
// types the character with at most Shift (AltGr, a dead key, or a
// character the layout lacks); then the character goes as text.
func textKey(u uint16, hkl uintptr, caps bool) (vkey, bool, bool) {
	if utf16.IsSurrogate(rune(u)) {
		return vkey{}, false, false
	}
	k, shift, asText, err := keyFor(string(rune(u)), false, hkl)
	if err != nil || asText {
		return vkey{}, false, false
	}
	for _, s := range []bool{shift, !shift} {
		if typedAs(k.vk, s, caps, hkl) == rune(u) {
			return k, s, true
		}
	}
	return vkey{}, false, false
}

// typedAs is the one character a key types on a layout, with Shift held
// or not and Caps Lock on or off, or 0 for none or more than one.
func typedAs(vk uint16, shift, caps bool, hkl uintptr) rune {
	var state [256]byte
	if shift {
		state[vkShift] = 0x80
	}
	if caps {
		state[vkCapital] = 0x01
	}
	scan, _, _ := procMapVirtualKeyExW.Call(uintptr(vk), mapVKToVSC, hkl)
	var buf [4]uint16
	n, _, _ := procToUnicodeEx.Call(uintptr(vk), scan, uintptr(unsafe.Pointer(&state[0])), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), toUnicodeKeepState, hkl)
	if int32(n) != 1 {
		return 0
	}
	return rune(buf[0])
}

// capsLock reports whether Caps Lock is on.
func capsLock() bool {
	r, _, _ := procGetKeyState.Call(vkCapital)
	return r&1 != 0
}

// heldModifier names a modifier a person holds down, which would turn
// typed keys into shortcuts, or "" for none.
func heldModifier() string {
	for _, m := range []struct {
		vk   uintptr
		name string
	}{{0x11, "Ctrl"}, {0x12, "Alt"}, {vkShift, "Shift"}, {0x5b, "the Windows key"}, {0x5c, "the Windows key"}} {
		if r, _, _ := procGetAsyncKeyState.Call(m.vk); uint16(r)&0x8000 != 0 {
			return m.name
		}
	}
	return ""
}

// imeLanguage reports a layout of a language typed through an input
// method (Chinese, Japanese, Korean), where keys would compose rather than
// type, so its text goes as text.
func imeLanguage(hkl uintptr) bool {
	switch hkl & 0x3ff {
	case 0x04, 0x11, 0x12:
		return true
	}
	return false
}

// unicodeEvents type one UTF-16 unit as text, a press and a release.
func unicodeEvents(u uint16) []keyboardInput {
	return []keyboardInput{{Type: inputKeyboard, Scan: u, Flags: keyUnicode}, {Type: inputKeyboard, Scan: u, Flags: keyUnicode | keyUp}}
}

// modifierEvents are the presses of modifiers, and their releases in
// reverse.
func modifierEvents(mods []string, hkl uintptr) (down, up []keyboardInput) {
	for _, m := range mods {
		k := modifierKeys[m]
		down = append(down, keyEvent(k, false, hkl))
		up = append([]keyboardInput{keyEvent(k, true, hkl)}, up...)
	}
	return down, up
}

// keyFor is the key to press for one of the core's key names on a layout.
//
// With modifiers held (a shortcut), a letter or digit is its own virtual
// key on every layout, as apps read shortcuts that way. Otherwise a
// character is looked up on the layout, with Shift when it needs it. One
// the layout lacks, reaches only with more than Shift (AltGr is Ctrl+Alt),
// puts on the number pad, or makes a dead key (an accent waiting for a
// letter) comes back as text, typed as a character, so no shortcut fires
// by accident and nothing waits to combine with the next key.
func keyFor(name string, shortcut bool, hkl uintptr) (k vkey, shift, asText bool, err error) {
	if k, ok := namedKeys[name]; ok {
		return k, false, false, nil
	}
	r := []rune(name)
	if len(r) != 1 || r[0] > 0xffff {
		return vkey{}, false, false, fmt.Errorf("unknown key %q", name)
	}
	if c := r[0]; shortcut && (c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
		return vkey{vk: uint16(unicode.ToUpper(c))}, false, false, nil // VK_A is 'A'
	}
	v, _, _ := procVkKeyScanExW.Call(uintptr(r[0]), hkl)
	if int16(v) == -1 {
		return vkey{}, false, true, nil
	}
	vk, state := uint16(v)&0xff, (uint16(v)>>8)&0xff
	if state&^scanShift != 0 || vk >= vkNumpad0 && vk <= vkDivide {
		return vkey{}, false, true, nil
	}
	if c, _, _ := procMapVirtualKeyExW.Call(uintptr(vk), mapVKToChar, hkl); uint32(c)&0x80000000 != 0 {
		return vkey{}, false, true, nil
	}
	return vkey{vk: vk}, state&scanShift != 0, false, nil
}

// key presses one key with modifiers held.
func key(name string, mods []string) error {
	hkl := frontLayout()
	k, shift, asText, err := keyFor(name, len(mods) > 0, hkl)
	if err != nil {
		return err
	}
	if asText && len(mods) > 0 {
		return fmt.Errorf("the keyboard layout has no plain key for %q to press with %s", name, strings.Join(mods, "+"))
	}
	if err := keysAllowed(); err != nil {
		return err
	}
	if asText {
		return sendKeys(unicodeEvents(uint16([]rune(name)[0])))
	}
	if shift {
		mods = withShift(mods)
	}
	release, err := holdModifiers(mods, hkl)
	if err != nil {
		return err
	}
	defer release()
	if err := sendKeys([]keyboardInput{keyEvent(k, false, hkl), keyEvent(k, true, hkl)}); err != nil {
		sendKeys([]keyboardInput{keyEvent(k, true, hkl)}) // never leave the key down
		return err
	}
	return nil
}

// typeText types text as key presses, a line break as Enter and a tab as
// Tab, in chunks that never split a character. Before each chunk it checks
// the window it started on is still in front, and when it stops it says
// how far it got.
func typeText(ctx context.Context, text string) error {
	if err := keysAllowed(); err != nil {
		return err
	}
	if m := heldModifier(); m != "" {
		return fmt.Errorf("%s is held down, so typed keys would be shortcuts: type again once it is released", m)
	}
	units := textUnits(text)
	total, typed := characters(units), 0
	halted := func(why error) error {
		return fmt.Errorf("typing stopped after %d of %d characters: %w", typed, total, why)
	}
	fg, hkl := sys.GetForegroundWindow(), frontLayout()
	caps, ime := capsLock(), imeLanguage(hkl)
	shift := false
	setShift := func(on bool) error {
		if on == shift {
			return nil
		}
		if !on {
			time.Sleep(shiftPause) // the app takes in the shifted keys first
		}
		if err := sendKeys([]keyboardInput{keyEvent(modifierKeys["shift"], !on, hkl)}); err != nil {
			return err
		}
		shift = on
		time.Sleep(shiftPause)
		return nil
	}
	defer setShift(false) // never left down, whatever stops the typing
	for _, c := range chunks(units, 32) {
		if err := ctx.Err(); err != nil {
			return halted(err)
		}
		if sys.GetForegroundWindow() != fg {
			return halted(errors.New("another window came to the front"))
		}
		for i := 0; i < len(c); i++ {
			u, pause := c[i], keyPause
			var ev []keyboardInput
			k, shifted, ok := textKey(u, hkl, caps)
			switch {
			case u == '\n' || u == '\t':
				k, shifted, ok = vkey{vk: vkReturn}, false, true
				if u == '\t' {
					k.vk = vkTab
				}
				fallthrough
			case ok && !ime:
				if err := setShift(shifted); err != nil {
					return halted(err)
				}
				ev = []keyboardInput{keyEvent(k, false, hkl), keyEvent(k, true, hkl)}
			default: // as text, with the other half of a surrogate pair
				if err := setShift(false); err != nil {
					return halted(err)
				}
				ev, pause = unicodeEvents(u), packetPause
				if u >= 0xd800 && u < 0xdc00 && i+1 < len(c) {
					i++
					ev = append(ev, unicodeEvents(c[i])...)
				}
			}
			if err := sendKeys(ev); err != nil {
				return halted(err)
			}
			typed++
			time.Sleep(pause)
		}
	}
	if err := setShift(false); err != nil {
		return halted(err)
	}
	return nil
}

// Typing's pace. Some apps read a key's character, and whether Shift is
// down, when they get round to the key rather than when it was sent:
// Windows 11's Notepad does, and a burst comes out in lower case or with
// keys lost. So each character goes in a SendInput of its own with a short
// pause after it, Shift is held across a run of capitals with a pause at
// each change, and a character sent as text gets a longer pause.
var (
	keyPause    = 8 * time.Millisecond
	shiftPause  = 30 * time.Millisecond
	packetPause = 50 * time.Millisecond
)

// metric is one of GetSystemMetrics' values.
func metric(i int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(i))
	return int(int32(r))
}

// EnumDisplayMonitors, like EnumWindows, calls back before it returns, so
// one lock covers the slice its callback fills.
var (
	monMu    sync.Mutex
	monRects []rect
	monCB    = syscall.NewCallback(func(_, _ uintptr, r *rect, _ uintptr) uintptr {
		monRects = append(monRects, *r)
		return 1
	})
)

// screen is the virtual desktop: every monitor together, in physical
// pixels, its corner possibly at negative coordinates. The monitors are
// asked rather than GetSystemMetrics, which is not DPI aware for a
// per-monitor aware process.
func screen() desktop.Rect {
	monMu.Lock()
	monRects = nil
	ok, _, _ := procEnumDisplayMonitors.Call(0, 0, monCB, 0)
	rs := monRects
	monMu.Unlock()
	if uint32(ok) == 0 || len(rs) == 0 {
		return desktop.Rect{X: metric(smXVirtual), Y: metric(smYVirtual), W: metric(smCXVirtual), H: metric(smCYVirtual)}
	}
	u := rs[0]
	for _, r := range rs[1:] {
		u.Left, u.Top = min(u.Left, r.Left), min(u.Top, r.Top)
		u.Right, u.Bottom = max(u.Right, r.Right), max(u.Bottom, r.Bottom)
	}
	return u.toRect()
}

// toPhysical maps a rectangle in a scaled window's own logical coordinates
// to physical pixels. The window's frame, read both ways, gives the offset
// and the scale, so a rectangle partly outside the window maps too. It is
// unchanged for a window Windows does not scale.
func toPhysical(h sys.HWND, r desktop.Rect) desktop.Rect {
	if procPhysicalToLogicalPoint.Find() != nil {
		return r
	}
	var rc rect
	if ok, _, _ := procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&rc))); uint32(ok) == 0 || rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return r
	}
	tl, br := point{rc.Left, rc.Top}, point{rc.Right - 1, rc.Bottom - 1}
	if ok, _, _ := procPhysicalToLogicalPoint.Call(uintptr(h), uintptr(unsafe.Pointer(&tl))); uint32(ok) == 0 {
		return r
	}
	if ok, _, _ := procPhysicalToLogicalPoint.Call(uintptr(h), uintptr(unsafe.Pointer(&br))); uint32(ok) == 0 {
		return r
	}
	physical := rc.toRect()
	logical := desktop.Rect{X: int(tl.X), Y: int(tl.Y), W: int(br.X-tl.X) + 1, H: int(br.Y-tl.Y) + 1}
	return mapRect(r, logical, physical)
}

// capture copies a rectangle of the screen with GDI, the part off the
// screen black. GetDC and ReleaseDC must run on one OS thread, so the
// goroutine keeps its thread throughout.
func capture(r desktop.Rect) (*image.RGBA, error) {
	s := screen()
	x0, y0 := max(r.X, s.X), max(r.Y, s.Y)
	x1, y1 := min(r.X+r.W, s.X+s.W), min(r.Y+r.H, s.Y+s.H)
	if x1 <= x0 || y1 <= y0 {
		return nil, fmt.Errorf("rectangle %+v is off the screen", r)
	}
	w, h := x1-x0, y1-y0
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	scr, _, _ := procGetDC.Call(0)
	if scr == 0 {
		return nil, errors.New("read the screen: GetDC failed")
	}
	defer procReleaseDC.Call(0, scr)
	mem, _, _ := procCreateCompatibleDC.Call(scr)
	if mem == 0 {
		return nil, errors.New("read the screen: CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(mem)
	bmp, _, _ := procCreateCompatibleBitmap.Call(scr, uintptr(int32(w)), uintptr(int32(h)))
	if bmp == 0 {
		return nil, errors.New("read the screen: CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	ok, _, _ := procBitBlt.Call(mem, 0, 0, uintptr(int32(w)), uintptr(int32(h)), scr, uintptr(int32(x0)), uintptr(int32(y0)), srcCopy|captureBlt)
	procSelectObject.Call(mem, old) // GetDIBits needs the bitmap deselected
	if uint32(ok) == 0 {
		return nil, errors.New("read the screen: BitBlt failed (a secure desktop, such as a UAC prompt, may be showing)")
	}
	bi := bitmapInfo{Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	bi.Size = 40 // the header, without the colour table
	buf := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(mem, bmp, 0, uintptr(uint32(h)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors)
	if int(int32(lines)) != h {
		return nil, fmt.Errorf("read the screen: GetDIBits copied %d of %d lines", int32(lines), h)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 { // blue, green, red, unused, to red, green, blue, opaque
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = buf[i+2], buf[i+1], buf[i], 255
	}
	return desktop.Pad(img, r, x0, y0), nil
}
