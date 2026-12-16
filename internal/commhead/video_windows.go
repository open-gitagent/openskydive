// The screen as video on Windows, where Comm Head has no encoder to use yet.

package commhead

import (
	"errors"
	"time"
)

// startScreenVideo starts no video here: the screen is watched over the
// stream of pictures instead.
func startScreenVideo(func(units []byte, at time.Duration)) (again, stop func(), err error) {
	return nil, nil, errors.New("this system has no video encoder Comm Head can use yet")
}
