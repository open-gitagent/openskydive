// How long ago this computer's mouse or keyboard was last used, on macOS.

package commhead

// #cgo LDFLAGS: -framework ApplicationServices
// #include <ApplicationServices/ApplicationServices.h>
import "C"

import "time"

// sinceInput is how long ago the mouse or keyboard was last used in this
// person's session, by them or by the driver: the system does not tell
// the two apart.
func sinceInput() (time.Duration, bool) {
	s := C.CGEventSourceSecondsSinceLastEventType(C.kCGEventSourceStateCombinedSessionState, C.kCGAnyInputEventType)
	return time.Duration(float64(s) * float64(time.Second)), true
}
