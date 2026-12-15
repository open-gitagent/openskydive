// Tests for the recording's box on the screen: the frame a backend draws
// around the element the pointer rests on.

package desktop

import (
	"context"
	"slices"
	"sync"
	"testing"
)

// boxing is the fake backend with a screen it can draw the box on: it
// keeps each box as a line, and "off" when the box is taken away.
type boxing struct {
	*fake
	mu    sync.Mutex
	boxes []string
}

// BoxAt keeps the box asked for.
func (b *boxing) BoxAt(_ context.Context, x, y int, label string, good bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.boxes = append(b.boxes, map[bool]string{true: "green ", false: "red "}[good]+label)
	return nil
}

// Unbox keeps that the box was taken away.
func (b *boxing) Unbox(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.boxes = append(b.boxes, "off")
	return nil
}

// TestTheBoxFramesWhatAStepWouldName checks that while a recording runs
// the element the pointer rests on is framed, labelled with what a step
// would name it by, green when that names one element; that a rest over a
// page its extension captures, which draws its own box, and over nothing a
// step could name, takes the box away; and that stopping does too.
func TestTheBoxFramesWhatAStepWouldName(t *testing.T) {
	f := newFake()
	p := &pretendPages{}
	browser := Window{ID: 12, PID: 200, App: "browser", Title: "Browser"}
	f.at = func(x, y int) (Window, []*Element) {
		if x < 1000 {
			return Window{}, nil // the Notes window, as the fake reads it
		}
		return browser, pageChain("Bank Accounts", &Element{Role: "button", Name: "Search", Press: true})
	}
	b := &boxing{fake: f}
	c := serveFakeWith(t, b, Options{Pages: p})
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 65, Rest: true})   // Save, in the Notes window
	f.person(Input{X: 1100, Y: 600, Rest: true}) // the page: its extension draws the box there
	f.person(Input{X: 130, Y: 65, Rest: true})
	c.tool("stop_recording", map[string]any{})
	b.mu.Lock()
	defer b.mu.Unlock()
	want := []string{`green button "Save"`, "off", `green button "Save"`, "off"}
	if !slices.Equal(b.boxes, want) {
		t.Errorf("the box: %q, want %q", b.boxes, want)
	}
}

// TestAPressTakesTheBoxAway checks that a press takes the box away, as
// what it frames may close under a pointer at rest, as a popup's Go does;
// the next rest frames what is there then.
func TestAPressTakesTheBoxAway(t *testing.T) {
	f := newFake()
	b := &boxing{fake: f}
	c := serveFakeWith(t, b, Options{})
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 65, Rest: true})
	f.person(Input{X: 130, Y: 65, Button: "left"})
	f.person(Input{X: 130, Y: 65, Rest: true})
	b.mu.Lock()
	defer b.mu.Unlock()
	want := []string{`green button "Save"`, "off", `green button "Save"`}
	if !slices.Equal(b.boxes, want) {
		t.Errorf("the box: %q, want %q", b.boxes, want)
	}
}
