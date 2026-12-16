// How long ago this computer's mouse or keyboard was last used, on Linux,
// where Comm Head does not yet ask.

package commhead

import "time"

// sinceInput says nothing on Linux, so a chat there is not handed back by
// a touch of the mouse.
func sinceInput() (time.Duration, bool) {
	return 0, false
}
