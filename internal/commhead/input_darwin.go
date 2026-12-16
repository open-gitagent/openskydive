// How long ago a person last clicked, scrolled or pressed a key on this
// computer, on macOS.

package commhead

// #cgo LDFLAGS: -framework ApplicationServices
// #include <ApplicationServices/ApplicationServices.h>
import "C"

import "time"

// sinceInput is how long ago a key, a mouse button or the scroll wheel
// was last used in this person's session, by them or by the driver: the
// system does not tell the two apart.
//
// Moving the mouse alone is not counted. A person who speaks a task to
// their own computer rests a hand on the mouse while the agent works,
// and a nudge of it is not taking the computer back; a click or a key
// is.
func sinceInput() (time.Duration, bool) {
	last := C.CGEventSourceSecondsSinceLastEventType(C.kCGEventSourceStateCombinedSessionState, C.kCGEventKeyDown)
	for _, kind := range []C.CGEventType{C.kCGEventLeftMouseDown, C.kCGEventRightMouseDown, C.kCGEventOtherMouseDown, C.kCGEventScrollWheel} {
		last = min(last, C.CGEventSourceSecondsSinceLastEventType(C.kCGEventSourceStateCombinedSessionState, kind))
	}
	return time.Duration(float64(last) * float64(time.Second)), true
}
