// The screen as H.264 video on macOS: what video_darwin.m gives Go.

#include <stdint.h>

// osdVideoStart starts capturing the main screen, no wider than maxWidth
// pixels, and encoding it. Each encoded frame goes to goVideoFrame with
// handle. It returns the capture to stop, or NULL with why in *why, which
// the caller frees.
void *osdVideoStart(uintptr_t handle, int maxWidth, char **why);

// osdVideoKeyframe encodes the screen as it was last seen again, as a
// frame that can be shown without the ones before it.
void osdVideoKeyframe(void *capture);

// osdVideoStop stops the capture and frees it.
void osdVideoStop(void *capture);
