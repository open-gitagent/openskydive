// POST /v1/screen/rtc: the screen as video over one WebRTC connection,
// for a person watching the computer from the Console.

package commhead

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const (
	// maxOffer is the most bytes of a browser's offer read.
	maxOffer = 64 << 10
	// gatherLimit is the longest the connection's own addresses are
	// gathered before the answer is given with those found so far.
	gatherLimit = 3 * time.Second
	// connectLimit is how long a browser has to connect after its answer;
	// one that never does is given up, and its capture stopped.
	connectLimit = 20 * time.Second
	// wholeEvery is how often a frame that stands alone is sent: a browser
	// that lost one starts again from it, and a screen that stays the same
	// sends nothing else.
	wholeEvery = 2 * time.Second
	// usualFrame is the time one frame is shown when the capture's clock
	// does not say: the capture makes fifteen a second at most.
	usualFrame = time.Second / 15
)

// videoSource starts a capture of the screen as H.264 video, as
// startScreenVideo does.
type videoSource func(frame func(units []byte, at time.Duration)) (again, stop func(), err error)

// screenRTC answers a browser's offer of a WebRTC connection with Comm
// Head's own, and then sends the screen over it as a video track until
// the browser goes away. The offer and the answer are {"sdp": "..."}; the
// video itself goes straight between the two, not through this route.
//
// Like the other screen routes it shows the screen as it is, to a person
// alone. It answers 409 when the computer's screenshots are turned off,
// and 501 with the reason where there is no video to give, as on a system
// without an encoder: the person then watches the stream of pictures.
func screenRTC(pictures func() bool, source videoSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var offer struct {
			SDP string `json:"sdp"`
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxOffer))
		if err != nil || json.Unmarshal(body, &offer) != nil || offer.SDP == "" {
			fail(w, http.StatusBadRequest, errors.New("the offer is not {\"sdp\": \"...\"}"))
			return
		}
		if !pictures() {
			fail(w, http.StatusConflict, errScreenshotsOff)
			return
		}
		answer, err := showVideo(offer.SDP, source)
		if err != nil {
			fail(w, http.StatusNotImplemented, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]string{"sdp": answer})
	}
}

// videoAddresses are the settings that choose which of the computer's
// addresses a video connection offers.
//
// A loopback address is offered too, so a browser on the computer itself
// connects when it has no network. Link-local addresses, such as
// "fe80::1" and "169.254.0.7", are left out: a computer with a dozen
// network interfaces has one for each, every pair of them is tried
// before the connection is made, and almost none can reach the browser.
func videoAddresses() webrtc.SettingEngine {
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetIPFilter(func(ip net.IP) bool { return !ip.IsLinkLocalUnicast() })
	return settings
}

// showVideo opens a connection for the browser's offer, starts the
// screen's capture and sends its frames over the connection for as long
// as it lasts. It returns the answer for the browser.
func showVideo(offer string, source videoSource) (string, error) {
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(videoAddresses())).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return "", fmt.Errorf("open a connection: %w", err)
	}
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "screen", "openskydive")
	if err == nil {
		_, err = pc.AddTrack(track)
	}
	if err == nil {
		err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer})
	}
	var answer webrtc.SessionDescription
	if err == nil {
		answer, err = pc.CreateAnswer(nil)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err == nil {
		err = pc.SetLocalDescription(answer)
	}
	if err != nil {
		pc.Close()
		return "", fmt.Errorf("answer the browser's offer: %w", err)
	}

	// The frames' times come from the capture's clock; each is shown until
	// the next.
	var last time.Duration
	again, stop, err := source(func(units []byte, at time.Duration) {
		shown := usualFrame
		if last > 0 && at > last {
			shown = at - last
		}
		last = at
		track.WriteSample(media.Sample{Data: units, Duration: shown})
	})
	if err != nil {
		pc.Close()
		return "", err
	}

	// end stops the capture and closes the connection, once.
	ended := make(chan struct{})
	var once sync.Once
	end := func() {
		once.Do(func() {
			close(ended)
			stop()
			pc.Close()
		})
	}
	connected := make(chan struct{})
	var first sync.Once
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		switch s {
		case webrtc.PeerConnectionStateConnected:
			first.Do(func() { close(connected) })
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateClosed:
			end()
		}
	})
	go func() {
		select {
		case <-connected:
		case <-ended:
			return
		case <-time.After(connectLimit):
			end()
			return
		}
		tick := time.NewTicker(wholeEvery)
		defer tick.Stop()
		for {
			again()
			select {
			case <-ended:
				return
			case <-tick.C:
			}
		}
	}()

	select {
	case <-gathered:
	case <-time.After(gatherLimit):
	}
	return pc.LocalDescription().SDP, nil
}
