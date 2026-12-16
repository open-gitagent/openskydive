// The talk key on Windows: none yet.

package commhead

import "time"

// talkKey says this system has no talk key: Fn is not a key the system
// is told of here.
func talkKey() (bool, time.Duration, bool) {
	return false, 0, false
}
