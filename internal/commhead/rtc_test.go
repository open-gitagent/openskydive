// Tests for POST /v1/screen/rtc: the screen as video over a WebRTC
// connection, with a pretend capture in place of the screen's.

package commhead

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// pretendVideo is a capture that gives one small H.264 unit every 20 ms
// until stopped, and tells stopped when it is.
func pretendVideo(stopped chan<- struct{}) videoSource {
	return func(frame func(units []byte, at time.Duration)) (func(), func(), error) {
		done := make(chan struct{})
		go func() {
			for at := time.Duration(0); ; at += 20 * time.Millisecond {
				select {
				case <-done:
					return
				case <-time.After(20 * time.Millisecond):
					frame([]byte{0, 0, 0, 1, 0x65, 1, 2, 3}, at)
				}
			}
		}()
		return func() {}, func() { close(done); close(stopped) }, nil
	}
}

// offerVideo posts a browser's offer to receive one video track to srv,
// as a page does, and returns the connection and the route's answer.
func offerVideo(t *testing.T, srv *httptest.Server) (*webrtc.PeerConnection, *http.Response, []byte) {
	t.Helper()
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	sent, _ := json.Marshal(map[string]string{"sdp": pc.LocalDescription().SDP})
	res, err := srv.Client().Post(srv.URL, "application/json", bytes.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var got bytes.Buffer
	got.ReadFrom(res.Body)
	return pc, res, got.Bytes()
}

// TestTheScreenIsSentAsVideoUntilTheBrowserLeaves checks POST
// /v1/screen/rtc: a browser that offers to receive video gets an answer,
// then the capture's frames as H.264 on a video track; and when the
// browser closes its connection the capture is stopped.
func TestTheScreenIsSentAsVideoUntilTheBrowserLeaves(t *testing.T) {
	stopped := make(chan struct{})
	srv := httptest.NewServer(screenRTC(func() bool { return true }, pretendVideo(stopped)))
	defer srv.Close()
	pc, res, body := offerVideo(t, srv)
	var answer struct{ SDP string }
	json.Unmarshal(body, &answer)
	if res.StatusCode != http.StatusOK || answer.SDP == "" {
		t.Fatalf("answered %s: %s", res.Status, body)
	}
	codec := make(chan string, 1)
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if _, _, err := track.ReadRTP(); err == nil {
			codec <- track.Codec().MimeType
		}
	})
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer.SDP}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-codec:
		if got != webrtc.MimeTypeH264 {
			t.Errorf("the track is %s, want %s", got, webrtc.MimeTypeH264)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no video came over the connection")
	}
	pc.Close()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Error("the capture went on after the browser left")
	}
}

// TestNoVideoSaysWhy checks that the route gives no video and says why:
// 409 with screenshots turned off, where the capture is never started;
// 501 on a computer whose capture cannot start; 400 for what is no offer.
func TestNoVideoSaysWhy(t *testing.T) {
	never := func(func([]byte, time.Duration)) (func(), func(), error) {
		t.Error("the capture was started")
		return nil, nil, errors.New("started")
	}
	none := func(func([]byte, time.Duration)) (func(), func(), error) {
		return nil, nil, errors.New("this system has no video encoder")
	}
	off := httptest.NewServer(screenRTC(func() bool { return false }, never))
	defer off.Close()
	if _, res, body := offerVideo(t, off); res.StatusCode != http.StatusConflict || !strings.Contains(string(body), "screenshots are turned off") {
		t.Errorf("screenshots off: answered %s %s", res.Status, body)
	}
	bare := httptest.NewServer(screenRTC(func() bool { return true }, none))
	defer bare.Close()
	if _, res, body := offerVideo(t, bare); res.StatusCode != http.StatusNotImplemented || !strings.Contains(string(body), "no video encoder") {
		t.Errorf("no encoder: answered %s %s", res.Status, body)
	}
	res, err := bare.Client().Post(bare.URL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("no offer: answered %s", res.Status)
	}
}
