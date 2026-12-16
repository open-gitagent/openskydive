// The screen as H.264 video on macOS, from the system's screen capture
// and its own encoder (video_darwin.m).

package commhead

// #cgo CFLAGS: -x objective-c -fobjc-arc
// #cgo LDFLAGS: -framework ScreenCaptureKit -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreGraphics -framework Foundation
// #include <stdlib.h>
// #include "video_darwin.h"
import "C"

import (
	"errors"
	"runtime/cgo"
	"time"
	"unsafe"
)

// videoWidth is the most pixels across of the screen's video: wide enough
// to read text, and within what every browser decodes.
const videoWidth = 1280

// startScreenVideo starts capturing the screen as H.264 video. Each
// encoded frame goes to frame: its NAL units, each after a start code,
// and its time on the capture's own clock. The capture makes a frame only
// when the screen changes; again makes one of the screen as it is, which
// can be shown without the frames before it. stop ends the capture.
func startScreenVideo(frame func(units []byte, at time.Duration)) (again, stop func(), err error) {
	h := cgo.NewHandle(frame)
	var why *C.char
	capture := C.osdVideoStart(C.uintptr_t(h), videoWidth, &why)
	if capture == nil {
		h.Delete()
		defer C.free(unsafe.Pointer(why))
		return nil, nil, errors.New(C.GoString(why))
	}
	again = func() { C.osdVideoKeyframe(capture) }
	stop = func() {
		C.osdVideoStop(capture)
		h.Delete()
	}
	return again, stop, nil
}

// goVideoFrame takes one encoded frame from video_darwin.m for the
// capture handle names. The bytes are the encoder's, so they are copied.
//
//export goVideoFrame
func goVideoFrame(handle C.uintptr_t, data unsafe.Pointer, length C.int, micros C.int64_t) {
	frame := cgo.Handle(handle).Value().(func([]byte, time.Duration))
	frame(C.GoBytes(data, length), time.Duration(micros)*time.Microsecond)
}
