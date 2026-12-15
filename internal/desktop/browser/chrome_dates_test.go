// The recorder in a real Chrome, on a page of the browser's own date and
// time inputs, typed into from the keyboard.

//go:build !windows

package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestChromeCapturesADateTypedIntoItsInput checks that a date or a time
// typed into the browser's own input for one, a key at a time as a person
// types "12152026", is captured as a set of the input to its value, after
// the press that entered it, and not as that press alone.
func TestChromeCapturesADateTypedIntoItsInput(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/dates.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	send("Emulation.setFocusEmulationEnabled", map[string]bool{"enabled": true}, who.page)

	pages := NewPages(l, nil)
	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flush, err := pages.Capture(ctx, func(a desktop.PageAction) {
		el := a.Chain[len(a.Chain)-1]
		line := a.Kind + " " + el.Role + " " + strconv.Quote(el.Name)
		if a.Value != "" {
			line += " = " + strconv.Quote(a.Value)
		}
		mu.Lock()
		got = append(got, line)
		mu.Unlock()
	})
	if err != nil {
		t.Logf("the capture began before the extension: %v", err)
	}
	w := desktop.Window{App: "chrome", Title: "Dates"}
	for deadline := time.Now().Add(30 * time.Second); !pages.Capturing(ctx, w); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page never began recording")
		}
	}
	typeKeys := func(text string) {
		for _, r := range text {
			for _, kind := range []string{"keyDown", "keyUp"} {
				who.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": string(r), "text": string(r)}, who.page)
			}
		}
	}
	// Pressed near its left end, on its month, as a person starting a date
	// does; its middle is its day.
	x, y := who.middle("#due")
	left := x - (x-who.leftOf("#due"))*0.8
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": left, "y": y, "button": "left", "clickCount": 1}, who.page)
	}
	typeKeys("12152026")
	time.Sleep(700 * time.Millisecond) // a press told once the recorder has seen what it opened
	who.press("#start")
	typeKeys("0930AM")
	time.Sleep(700 * time.Millisecond)
	who.press("#save")
	flush(ctx)

	if v := who.say(`document.getElementById("due").value + " " + document.getElementById("start").value`); v != "2026-12-15 09:30" {
		t.Fatalf("the inputs hold %q: the keys did not type the date and the time", v)
	}
	want := []string{
		`click textbox "Due date"`,
		`set textbox "Due date" = "2026-12-15"`,
		`click textbox "Start time"`,
		`set textbox "Start time" = "09:30"`,
		`click button "Save"`,
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("captured:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// leftOf is where the left end of the element selector names is, in the
// page's view.
func (p person) leftOf(selector string) float64 {
	p.t.Helper()
	x, err := strconv.ParseFloat(p.say(`String(document.querySelector(`+strconv.Quote(selector)+`).getBoundingClientRect().x)`), 64)
	if err != nil {
		p.t.Fatalf("where %s is: %v", selector, err)
	}
	return x
}
