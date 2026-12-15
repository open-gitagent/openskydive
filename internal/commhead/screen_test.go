// Tests for GET /v1/screen and /v1/screen/stream: a picture of the screen,
// and the screen as it changes, for a person watching.

package commhead

import (
	"bufio"
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
)

// screenPicture is the picture the pretend driver gives of the screen: a
// small PNG.
var screenPicture = func() []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 3)))
	return b.Bytes()
}()

// TestScreenGivesThePictureTheDriverTakes checks that GET /v1/screen answers
// the driver's picture of the whole screen as a PNG, never kept by the
// browser.
func TestScreenGivesThePictureTheDriverTakes(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{}))
	defer srv.Close()
	res, body := get(t, srv, "/v1/screen", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("answered %s: %s", res.Status, body)
	}
	if got := res.Header.Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type %q, want image/png", got)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
	if !bytes.Equal(body, screenPicture) {
		t.Errorf("picture %q, want %q", body, screenPicture)
	}
}

// TestScreenSaysWhyWhenScreenshotsAreOff checks that a driver with
// screenshots turned off gives no picture: 409, and why.
func TestScreenSaysWhyWhenScreenshotsAreOff(t *testing.T) {
	d, _ := pretend(t, "no-screenshots", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{}))
	defer srv.Close()
	res, body := get(t, srv, "/v1/screen", "")
	var e struct{ Error string }
	json.Unmarshal(body, &e)
	if res.StatusCode != http.StatusConflict || !strings.Contains(e.Error, "screenshots are turned off") {
		t.Errorf("answered %s %q, want 409 saying screenshots are turned off", res.Status, e.Error)
	}
}

// TestTheScreensStreamGivesAChangedPictureAsAJPEG checks GET
// /v1/screen/stream: an answer that stays open, whose first part is the
// driver's picture as a JPEG of the same size, with its length said.
func TestTheScreensStreamGivesAChangedPictureAsAJPEG(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{}))
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/v1/screen/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if got := res.Header.Get("Content-Type"); res.StatusCode != http.StatusOK || got != "multipart/x-mixed-replace; boundary=frame" {
		t.Fatalf("answered %s, Content-Type %q", res.Status, got)
	}
	in := bufio.NewReader(res.Body)
	if line, _ := in.ReadString('\n'); line != "--frame\r\n" {
		t.Fatalf("the stream starts %q", line)
	}
	head, err := textproto.NewReader(in).ReadMIMEHeader()
	if err != nil || head.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("the part's headers %v, %v", head, err)
	}
	length, _ := strconv.Atoi(head.Get("Content-Length"))
	frame := make([]byte, length)
	if _, err := io.ReadFull(in, frame); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(frame))
	if err != nil || img.Bounds() != image.Rect(0, 0, 4, 3) {
		t.Errorf("the frame: %v, %v", img, err)
	}
}

// TestTheScreensStreamSaysWhyWhenScreenshotsAreOff checks that a driver
// with screenshots turned off starts no stream: 409, and why.
func TestTheScreensStreamSaysWhyWhenScreenshotsAreOff(t *testing.T) {
	d, _ := pretend(t, "no-screenshots", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{}))
	defer srv.Close()
	res, body := get(t, srv, "/v1/screen/stream", "")
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), "screenshots are turned off") {
		t.Errorf("answered %s %s, want 409 saying screenshots are turned off", res.Status, body)
	}
}
