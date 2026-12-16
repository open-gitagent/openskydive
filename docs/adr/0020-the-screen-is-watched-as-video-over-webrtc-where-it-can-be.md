---
status: accepted
---
# The screen is watched as video over WebRTC, where it can be

A person watching a computer got its screen as pictures over one HTTPS
answer that stays open: each changed picture a JPEG, about one and a half
a second. That is enough to follow a run, and too slow to watch a hand
move. So where the computer can make video, the page watches the screen
as an H.264 video track over one WebRTC connection straight from Comm
Head to the browser, fifteen frames a second.

ADR 0002 chose HTTPS and server-sent events between the Console and Comm
Head because some networks let nothing else through. That stays: the
offer and the answer of the connection travel over the HTTPS routes
(`POST /api/computers/{id}/screen/rtc`, `POST /v1/screen/rtc`), no new
port is listened on, and WebRTC is never required. The page asks for
video first and shows the stream of pictures when none comes.

## Considered Options

- **Faster pictures over HTTPS**: a JPEG of a whole screen is 150 KB or
  more; fifteen a second is many times the bytes of video, and every
  picture is taken through the driver.
- **Video over the HTTPS answer**: a browser plays no bare H.264 from an
  answer without a player written for it in the page.
- **An encoder in Go for every system**: there is none that keeps up with
  a screen; each system has its own, with the hardware's help.

## Consequences

- A WebRTC library is a dependency of `internal/commhead`
  (`github.com/pion/webrtc/v4`, pure Go): the standard library has none.
- The video is captured and encoded by the system's own parts, so it is
  code for one system. macOS has it (`video_darwin.m`). Windows and Linux
  have none yet: Comm Head answers 501 there, and the page shows the
  stream of pictures.
- The video goes from the computer to the browser directly, not through
  the Console. A network that lets no such connection through gives no
  video; the page waits eight seconds, then shows the stream of pictures.
- Only addresses of the two machines are tried, with no relay and no
  outside service asked for one.
- The video is the screen as it is, as the picture routes show it: for a
  person alone, refused with the computer's screenshots turned off, kept
  nowhere, and each watch in the audit log.
- An encoder sends only what changed, so a frame that stands alone is
  sent when the browser connects and every two seconds after: a browser
  that lost a frame starts again from it.
