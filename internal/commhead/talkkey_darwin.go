// The talk key on macOS: the Fn key.

package commhead

// #cgo LDFLAGS: -framework ApplicationServices
// #include <ApplicationServices/ApplicationServices.h>
import "C"

import "time"

// fnKey is the Fn key's code on a Mac's keyboard.
const fnKey = 0x3F

// talkKey reads the Fn key. The system gives the state of a key, and how
// long ago a key that types was last pressed, without being asked for
// leave to watch the keyboard: no key that is pressed is read.
func talkKey() (bool, time.Duration, bool) {
	held := C.CGEventSourceKeyState(C.kCGEventSourceStateHIDSystemState, fnKey)
	other := C.CGEventSourceSecondsSinceLastEventType(C.kCGEventSourceStateHIDSystemState, C.kCGEventKeyDown)
	return bool(held), time.Duration(float64(other) * float64(time.Second)), true
}
