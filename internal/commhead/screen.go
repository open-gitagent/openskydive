// GET /v1/screen: a picture of the whole screen, for a person watching the
// computer from the Console.

package commhead

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// screenLimit is the longest a picture may take. The driver takes calls
// one at a time, so one may wait behind a session's step, and a picture
// later than this is of no use to a person watching.
const screenLimit = 10 * time.Second

// errScreenshotsOff is why a driver gives no picture: its screenshots are
// turned off.
var errScreenshotsOff = errors.New("screenshots are turned off on this computer (DRIVER_SCREENSHOTS=off)")

// screen answers a picture of the whole screen as the driver's read_screen
// takes it, a PNG the browser does not keep. The picture goes to the
// person asking, never to a session or a model. It shows the screen as it
// is, so a value a field shows is in it, sealed or not.
//
// It answers 409 when the driver's screenshots are turned off, 502 when
// its answer holds no picture, and 503 when the driver cannot be asked.
func screen(d *Driver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), screenLimit)
		defer cancel()
		res, err := d.Call(ctx, "read_screen", map[string]any{})
		if err != nil {
			fail(w, http.StatusServiceUnavailable, err)
			return
		}
		picture, err := pictureIn(res)
		switch {
		case errors.Is(err, errScreenshotsOff):
			fail(w, http.StatusConflict, err)
		case err != nil:
			fail(w, http.StatusBadGateway, err)
		default:
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(picture)
		}
	}
}

// pictureIn is the picture in the driver's answer to read_screen: its PNG,
// decoded.
func pictureIn(res json.RawMessage) ([]byte, error) {
	a, err := readResult(res)
	if err != nil {
		return nil, err
	}
	if a.IsError {
		return nil, fmt.Errorf("the driver could not read the screen: %s", a.text(" "))
	}
	var shot struct {
		Screenshot string `json:"screenshot"`
	}
	json.Unmarshal(a.Structured, &shot) // an answer with no structured part says nothing of screenshots
	if shot.Screenshot == "off" {
		return nil, errScreenshotsOff
	}
	for _, c := range a.Content {
		if c.Type == "image" && c.MimeType == "image/png" {
			b, err := base64.StdEncoding.DecodeString(c.Data)
			if err != nil {
				return nil, fmt.Errorf("read the driver's picture: %w", err)
			}
			return b, nil
		}
	}
	return nil, errors.New("the driver's answer holds no picture of the screen")
}
