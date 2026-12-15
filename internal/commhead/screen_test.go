// Tests for GET /v1/screen: a picture of the screen for a person watching.

package commhead

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// screenPicture is the picture the pretend driver gives of the screen.
var screenPicture = []byte("\x89PNG\r\n\x1a\na pretend picture of the screen")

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
