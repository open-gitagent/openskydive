// The read_screen tool, and taking a picture of part of the screen.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// errNoScreenshots says why an answer holds no picture.
var errNoScreenshots = errors.New("screenshots are turned off on this computer")

// shot takes a picture of a rectangle, shrunk to the size a model takes,
// and remembers its scale under key (a window's id, or 0 for the whole
// screen), so a point read off it maps back to the screen.
func (d *Driver) shot(ctx context.Context, key int64, r Rect) (string, error) {
	img, err := d.backend.Capture(ctx, r)
	if err != nil {
		return "", fmt.Errorf("take a picture of the screen: %w", err)
	}
	small := shrink(img, maxImageSide)
	// The scale is measured against the rectangle, not the picture taken:
	// a high-density screen gives more than one pixel per screen pixel.
	b := small.Bounds()
	d.scales[key] = scale{float64(b.Dx()) / float64(r.W), float64(b.Dy()) / float64(r.H)}
	return pngBase64(small)
}

// readScreen gives a picture of the whole screen and the window list. With
// screenshots turned off, it gives the window list alone, and says why.
func (d *Driver) readScreen(ctx context.Context, _ json.RawMessage) (*result, error) {
	screen, err := d.backend.Screen(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the screen's size: %w", err)
	}
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return nil, fmt.Errorf("list windows: %w", err)
	}
	r := &result{
		text:       fmt.Sprintf("screen %dx%d\n%s", screen.W, screen.H, windowLines(ws)),
		structured: map[string]any{"screen": screen, "windows": ws},
	}
	if d.opts.NoScreenshots {
		r.text += "\n(no screenshot: " + errNoScreenshots.Error() + ")"
		r.structured["screenshot"] = "off"
		return r, nil
	}
	img, err := d.shot(ctx, 0, screen)
	if err != nil {
		return nil, err
	}
	r.images = []string{img}
	return r, nil
}
