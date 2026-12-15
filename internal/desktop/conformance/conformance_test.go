// Tests of the session itself, against a fake backend of one window, so the
// MCP plumbing and the helpers are known right before a real desktop
// depends on them.

package conformance

import (
	"context"
	"image"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// fake is a desktop of one focused window, "Notes" of pid 42, whose Name
// field holds "Ada" for its first two reads and "Grace" after, as an app
// shows a change a moment late. It answers only what these tests ask of
// it; any other method of the embedded Backend, which is nil, panics.
type fake struct {
	desktop.Backend
	reads int
}

// Windows lists the one window.
func (f *fake) Windows(context.Context) ([]desktop.Window, error) {
	return []desktop.Window{{ID: 7, PID: 42, App: "notes", Title: "Notes", Bounds: desktop.Rect{W: 40, H: 30}, Focused: true}}, nil
}

// Tree reads the window: a Name field and a Save button.
func (f *fake) Tree(context.Context, desktop.Window) (*desktop.Element, error) {
	f.reads++
	name := "Ada"
	if f.reads > 2 {
		name = "Grace"
	}
	return &desktop.Element{Role: "window", Name: "Notes", Children: []*desktop.Element{
		{Role: "textbox", Name: "Name", Value: name, Settable: true},
		{Role: "button", Name: "Save", Press: true},
	}}, nil
}

// Screen is the whole screen, the size of the one window.
func (f *fake) Screen(context.Context) (desktop.Rect, error) {
	return desktop.Rect{W: 40, H: 30}, nil
}

// Capture is a black picture of the rectangle.
func (f *fake) Capture(_ context.Context, r desktop.Rect) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, r.W, r.H)), nil
}

// TestASessionReadsAWindowOverMCP checks the helpers the real-desktop
// checks stand on: find_windows answers through OK, Window finds the window
// by part of its title, Read reads again until the field shows its new
// value, and Token names that read's elements.
func TestASessionReadsAWindowOverMCP(t *testing.T) {
	s := New(t, &fake{})
	if a := s.OK("find_windows", nil); !strings.Contains(a.Text, `window 7 "Notes"`) {
		t.Fatalf("find_windows: %s", a.Text)
	}
	if pid, id := s.Window("Note"); pid != 42 || id != 7 {
		t.Fatalf("Window found pid %d window %d, want 42 and 7", pid, id)
	}
	read := s.Read(42, `textbox "Name" = "Grace"`)
	if got := s.Token(read, `textbox "Name"`); got != "s3:1" {
		t.Fatalf("the field's token is %q in the third read, not s3:1:\n%s", got, read)
	}
	if got := s.Token(read, `button "Save"`); got != "s3:2" {
		t.Fatalf("the button's token is %q in the third read, not s3:2:\n%s", got, read)
	}
}

// TestAnAnswerCarriesItsParts checks that an answer gives what the driver
// sent: a failure as IsError, an action's route mark, and its pictures as
// PNGs of the size taken.
func TestAnAnswerCarriesItsParts(t *testing.T) {
	s := New(t, &fake{})
	if a := s.Call("read_window", map[string]any{"pid": 99}); !a.IsError || Route(a) != "" {
		t.Fatalf("a read of a pid with no window: %+v", a)
	}
	if a := s.OK("manage_window", map[string]any{"window_id": 7, "action": "focus"}); Route(a) != "accessibility" {
		t.Fatalf("focus: route %q: %s", Route(a), a.Text)
	}
	a := s.OK("read_screen", nil)
	if len(a.Images) != 1 {
		t.Fatalf("read_screen gave %d pictures", len(a.Images))
	}
	if w, h := PNGSize(t, a.Images[0]); w != 40 || h != 30 {
		t.Fatalf("the screen's picture is %dx%d, not 40x30", w, h)
	}
}
