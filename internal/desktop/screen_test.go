// Tests for pictures of the screen, and points read off them.

package desktop

import (
	"image"
	"image/draw"
	"slices"
	"strings"
	"testing"
)

// TestReadScreenGivesAPictureAndTheWindows checks that read_screen gives a
// picture of the whole screen and the window list.
func TestReadScreenGivesAPictureAndTheWindows(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.tool("read_screen", nil)
	if r.IsError || r.images() != 1 || !strings.HasPrefix(r.text(), "screen 1920x1200\nwindow 11") {
		t.Errorf("read_screen answered %q with %d pictures", r.text(), r.images())
	}
}

// TestAPointOnAShrunkPictureMapsBackToTheScreen checks that a picture larger
// than the model takes is shrunk, and that a point read off it is scaled
// back to the screen: the middle of the picture is the middle of the screen.
func TestAPointOnAShrunkPictureMapsBackToTheScreen(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.tool("read_screen", nil)
	r := c.tool("click_element", map[string]any{"x": 784, "y": 490})
	if r.IsError || !slices.Contains(f.done(), "click 960,600 left 1") {
		t.Errorf("a click at the picture's middle answered %q; the backend did %v", r.text(), f.done())
	}
}

// TestReadWindowCanAddItsPicture checks include_screenshot: the window's
// picture comes with its elements, and a minimised window, which shows
// nothing, is refused.
func TestReadWindowCanAddItsPicture(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	r := c.tool("read_window", map[string]any{"pid": 100, "include_screenshot": true})
	if r.IsError || r.images() != 1 || !slices.Contains(f.done(), "capture 100,50 800x600") {
		t.Errorf("read_window with its picture answered %q with %d pictures; the backend did %v", r.text(), r.images(), f.done())
	}
	f.windows[1].Minimized = true
	if r := c.tool("read_window", map[string]any{"window_id": 12, "include_screenshot": true}); !r.IsError || !strings.Contains(r.text(), "minimised") {
		t.Errorf("the picture of a minimised window answered %q", r.text())
	}
}

// TestScreenshotsCanBeTurnedOff checks DRIVER_SCREENSHOTS off: no picture of
// the screen leaves the driver, and the answers say so instead.
func TestScreenshotsCanBeTurnedOff(t *testing.T) {
	f := newFake()
	c := serveFakeWith(t, f, Options{NoScreenshots: true})
	screen := c.tool("read_screen", nil)
	win := c.tool("read_window", map[string]any{"pid": 100, "include_screenshot": true})
	for _, r := range []toolResult{screen, win} {
		if r.IsError || r.images() != 0 || !strings.Contains(r.text(), "screenshots are turned off on this computer") || r.Structured["screenshot"] != "off" {
			t.Errorf("with screenshots off, answered %q with %d pictures", r.text(), r.images())
		}
	}
	if slices.ContainsFunc(f.done(), func(a string) bool { return strings.HasPrefix(a, "capture") }) {
		t.Errorf("with screenshots off, the screen was still captured: %v", f.done())
	}
}

// TestAPointInAMinimisedWindowIsRefused checks that a point in a minimised
// window is refused: its bounds mean nothing until it is restored.
func TestAPointInAMinimisedWindowIsRefused(t *testing.T) {
	f := newFake()
	f.windows[1].Minimized = true
	c := serveFake(t, f)
	if r := c.tool("click_element", map[string]any{"window_id": 12, "x": 10, "y": 10}); !r.IsError || !strings.Contains(r.text(), "minimised") {
		t.Errorf("a click in a minimised window answered %q", r.text())
	}
}

// TestAPictureFromAHighDensityScreenMapsBack checks that a picture taken at
// two pixels per screen pixel, as a high-density screen gives, still maps a
// point back to the right place: the scale is measured against the window,
// not against the picture's own pixels.
func TestAPictureFromAHighDensityScreenMapsBack(t *testing.T) {
	f := newFake()
	f.density = 2
	c := serveFake(t, f)
	c.tool("read_window", map[string]any{"pid": 100, "include_screenshot": true})
	c.tool("click_element", map[string]any{"window_id": 11, "x": 784, "y": 588})
	if !slices.Contains(f.done(), "click 500,350 left 1") {
		t.Errorf("a click at the middle of a dense picture did %v, want a click at the window's middle, 500,350", f.done())
	}
}

// TestABatchGivesThePicturesItsStepsTook checks that a batch gives the
// pictures its steps took, so a point read off one is read off a picture
// the agent saw.
func TestABatchGivesThePicturesItsStepsTook(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{{"tool": "read_screen"}}})
	if r.IsError || r.images() != 1 {
		t.Errorf("a batch that read the screen answered %q with %d pictures", r.text(), r.images())
	}
}

// TestPadPlacesTheVisiblePartOfARectangle checks Pad, which a backend uses
// when a rectangle runs off the screen: the part it could read sits at its
// place, and the rest is black, so a point read off the picture still maps
// back exactly.
func TestPadPlacesTheVisiblePartOfARectangle(t *testing.T) {
	vis := image.NewRGBA(image.Rect(0, 0, 10, 10))
	draw.Draw(vis, vis.Bounds(), image.White, image.Point{}, draw.Src)
	out := Pad(vis, Rect{X: -5, Y: 0, W: 15, H: 10}, 0, 0)
	if b := out.Bounds(); b.Dx() != 15 || b.Dy() != 10 {
		t.Fatalf("padded to %v, want 15x10", b)
	}
	if r, _, _, _ := out.At(2, 5).RGBA(); r != 0 {
		t.Error("the part off the screen is not black")
	}
	if r, _, _, _ := out.At(7, 5).RGBA(); r == 0 {
		t.Error("the visible part is not at its place")
	}
}
