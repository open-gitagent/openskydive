// GET /v1/screen and /v1/screen/stream: a picture of the whole screen, and
// the screen as it changes, for a person watching the computer from the
// Console.

package commhead

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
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
		picture, status, err := takePicture(r.Context(), d)
		if err != nil {
			fail(w, status, err)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(picture)
	}
}

// takePicture asks the driver for a picture of the whole screen, a PNG.
// When there is none it gives the status that says why: 409, 502 or 503,
// as screen answers them.
func takePicture(ctx context.Context, d *Driver) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, screenLimit)
	defer cancel()
	res, err := d.Call(ctx, "read_screen", map[string]any{})
	if err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	picture, err := pictureIn(res)
	switch {
	case errors.Is(err, errScreenshotsOff):
		return nil, http.StatusConflict, err
	case err != nil:
		return nil, http.StatusBadGateway, err
	}
	return picture, http.StatusOK, nil
}

// frameEvery is the wait between two pictures of the screen's stream. The
// driver takes calls one at a time, so the wait is also the time it is
// free for a session's steps between two pictures.
const frameEvery = 250 * time.Millisecond

// frameQuality is the JPEG quality of the stream's frames: text on a
// screen stays readable, at about a quarter of the PNG's size.
const frameQuality = 70

// screenStream answers the screen as it changes, in one answer that
// stays open: each changed picture as a JPEG, one part of a
// multipart/x-mixed-replace body each, until the person watching goes
// away or a picture cannot be taken. A screen that stays the same sends
// nothing. Like screen, it shows the screen as it is, to a person alone,
// and answers 409, 502 or 503 when there is no first picture.
func screenStream(d *Driver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		picture, status, err := takePicture(ctx, d)
		if err != nil {
			fail(w, status, err)
			return
		}
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		w.Header().Set("Cache-Control", "no-store")
		var last []byte
		for {
			if !bytes.Equal(picture, last) {
				if writeFrame(w, picture) != nil {
					return
				}
				last = picture
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(frameEvery):
			}
			if picture, _, err = takePicture(ctx, d); err != nil {
				return
			}
		}
	}
}

// writeFrame writes the PNG picture as one JPEG part of the stream, and
// sends it on at once.
func writeFrame(w http.ResponseWriter, picture []byte) error {
	frame, err := frameOf(picture)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame)); err != nil {
		return err
	}
	if _, err := w.Write(append(frame, '\r', '\n')); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

// frameOf is the PNG picture as a JPEG of frameQuality, a fraction of its
// bytes.
func frameOf(picture []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(picture))
	if err != nil {
		return nil, fmt.Errorf("read the driver's picture: %w", err)
	}
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, img, &jpeg.Options{Quality: frameQuality}); err != nil {
		return nil, err
	}
	return frame.Bytes(), nil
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
