// How long ago this computer's mouse or keyboard was last used, on
// Windows.

package commhead

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	getLastInputInfo = user32.NewProc("GetLastInputInfo")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	getTickCount     = kernel32.NewProc("GetTickCount")
)

// sinceInput is how long ago the mouse or keyboard was last used in this
// person's session, by them or by the driver: the system does not tell
// the two apart. It is false when the system does not say.
func sinceInput() (time.Duration, bool) {
	// LASTINPUTINFO: its own size, then the tick count of the last input.
	info := struct{ size, at uint32 }{size: 8}
	if ok, _, _ := getLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 0, false
	}
	now, _, _ := getTickCount.Call()
	// Both counts wrap after 49 days; their difference as uint32 does not.
	return time.Duration(uint32(now)-info.at) * time.Millisecond, true
}
