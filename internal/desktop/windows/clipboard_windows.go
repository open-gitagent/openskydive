// Putting text on the clipboard, kept out of Windows' clipboard history
// and cloud clipboard.

package windows

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"

	sys "golang.org/x/sys/windows"
)

var (
	kernel32 = sys.NewLazySystemDLL("kernel32.dll")

	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procRegisterClipboardFormatW   = user32.NewProc("RegisterClipboardFormatW")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	procGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                 = kernel32.NewProc("GlobalFree")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory              = kernel32.NewProc("RtlMoveMemory")
)

const (
	// cfUnicodeText is CF_UNICODETEXT.
	cfUnicodeText = 13
	// gmemMoveable is GMEM_MOVEABLE, the memory the clipboard takes.
	gmemMoveable = 0x0002
	// clipboardOpenWait is how long to wait for another app that holds the
	// clipboard open a moment.
	clipboardOpenWait = time.Second
)

// errClipboardBusy means another app kept the clipboard open.
var errClipboardBusy = errors.New("another app holds the clipboard open: paste again")

// unlisted are the clipboard formats that keep a copy out of Windows'
// clipboard history and cloud clipboard, and away from clipboard monitors
// that honour them, as a password manager's copy is kept: paste_into's
// text may be a sensitive value.
var unlisted = []string{"ExcludeClipboardContentFromMonitorProcessing", "CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"}

// SetClipboard puts text on the clipboard, or, given "", empties it while
// it still holds the driver's own text: a copy the person made since,
// which changes the clipboard's sequence number, is left alone. It never
// reads the clipboard.
func (b *Backend) SetClipboard(ctx context.Context, text string) error {
	if mine := b.copied.Swap(0); text == "" && (mine == 0 || clipboardSequence() != mine) {
		return nil // another app's now, or nothing of the driver's: not the driver's to empty
	}
	if err := putClipboard(ctx, text); err != nil {
		return err
	}
	if text != "" {
		b.copied.Store(clipboardSequence())
	}
	return nil
}

// clipboardSequence is the clipboard's sequence number, which Windows
// changes each time anything is put on it or it is emptied.
func clipboardSequence() uint32 {
	n, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(n)
}

// putClipboard puts text on the clipboard as Unicode text, with each of
// unlisted's formats as a DWORD 0, or empties it when text is "". The
// clipboard belongs to the thread that opened it, so the goroutine keeps
// its thread until it is closed.
func putClipboard(ctx context.Context, text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for deadline := time.Now().Add(clipboardOpenWait); ; {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errClipboardBusy
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer procCloseClipboard.Call()
	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("empty the clipboard: %v", err)
	}
	if text == "" {
		return nil
	}
	u := utf16.Encode([]rune(text + "\x00"))
	if err := setClipboardData(cfUnicodeText, unsafe.Pointer(&u[0]), uintptr(len(u)*2)); err != nil {
		return err
	}
	zero := uint32(0)
	for _, name := range unlisted {
		p, err := sys.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		id, _, err := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
		if id == 0 {
			return fmt.Errorf("register the clipboard format %s: %v", name, err)
		}
		if err := setClipboardData(id, unsafe.Pointer(&zero), 4); err != nil {
			return err
		}
	}
	return nil
}

// setClipboardData hands the clipboard a copy of size bytes at data, in
// movable global memory, which the clipboard then owns.
func setClipboardData(format uintptr, data unsafe.Pointer, size uintptr) error {
	h, _, err := procGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		return fmt.Errorf("allocate the clipboard's memory: %v", err)
	}
	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("lock the clipboard's memory: %v", err)
	}
	procRtlMoveMemory.Call(p, uintptr(data), size)
	procGlobalUnlock.Call(h)
	if r, _, err := procSetClipboardData.Call(format, h); r == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("put the text on the clipboard: %v", err)
	}
	return nil
}
