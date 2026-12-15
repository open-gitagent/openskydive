// The shared check of recording: the person's presses and keys, sent
// through the system as a person's are, captured as a step's actions.

package conformance

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Record checks a recording of a window with a button "Press me" and a
// field "Name": the button double clicked with the pointer, the field
// clicked into, typed into and left with Tab, each through the system's
// own input as a person's would be. The recording captures two clicks on
// the button, in the window, its target matching one element, and one set
// of the field holding what was typed, and no key for its letters. Then a
// second recording types into the field with no press on it, the cursor
// put there through accessibility as a page puts it, and leaves with Tab:
// the field is found where the keyboard focus is, and captured as a set.
func Record(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	s := New(t, b)
	read := s.Read(pid, `textbox "Name"`)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": ""})
	read = s.Read(pid, `button "Press me"`)
	s.OK("start_recording", map[string]any{})
	s.OK("double_click_element", map[string]any{"element_token": s.Token(read, `button "Press me"`)})
	s.OK("double_click_element", map[string]any{"element_token": s.Token(read, `textbox "Name"`)})
	s.OK("type_keys", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "text": "Katherine"})
	s.OK("send_key", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "key": "tab"})
	got := capturedUntil(t, s, "Name")
	s.OK("stop_recording", map[string]any{})
	t.Logf("the recording captured:\n%s", capturedLines(got))
	clicks := 0
	for _, c := range got {
		switch {
		case c.Kind == protocol.CapturedClick && c.Target.Name == "Press me":
			clicks++
			if c.Matches != 1 || c.Target.Window == "" || c.Target.Role != "button" {
				t.Errorf("the click on the button was captured as %+v", c)
			}
		case c.Kind == protocol.CapturedSet && c.Target.Name == "Name":
			if c.Value != "Katherine" || c.Target.Role != "textbox" {
				t.Errorf("the field was captured as %+v", c)
			}
		case c.Kind == protocol.CapturedPress:
			t.Errorf("a key was captured, %+v: only a shortcut or Enter is", c)
		}
	}
	if clicks != 2 {
		t.Errorf("%d clicks on the button captured, want 2", clicks)
	}

	read = s.Read(pid, `textbox "Name"`)
	s.OK("start_recording", map[string]any{})
	s.OK("type_keys", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "text": "Ada"})
	s.OK("send_key", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "key": "tab"})
	got = capturedUntil(t, s, "Name")
	s.OK("stop_recording", map[string]any{})
	t.Logf("typed into with no press, the recording captured:\n%s", capturedLines(got))
	if i := slices.IndexFunc(got, func(c protocol.Captured) bool { return c.Kind == protocol.CapturedSet }); i < 0 || !strings.Contains(got[i].Value, "Ada") {
		t.Errorf("the field typed into with no press was captured as %v", got)
	}
}

// capturedUntil reads what the recording captured until it holds a set of
// the field named name, and fails the test when it does not in time.
func capturedUntil(t *testing.T, s *Session, name string) []protocol.Captured {
	t.Helper()
	var got []protocol.Captured
	deadline := time.Now().Add(readWait)
	for !captures(got, protocol.CapturedSet, name) {
		if time.Now().After(deadline) {
			t.Fatalf("the recording never captured the field %s; it captured:\n%s", name, capturedLines(got))
		}
		a := s.Call("read_recording", map[string]any{"after": 0, "wait": 2})
		if a.IsError {
			t.Fatalf("read_recording: %s", a.Text)
		}
		var res struct {
			Captured []protocol.Captured `json:"captured"`
		}
		raw, _ := json.Marshal(a.Structured)
		json.Unmarshal(raw, &res)
		got = res.Captured
	}
	return got
}

// captures reports whether got holds an action of kind on the element
// named name.
func captures(got []protocol.Captured, kind, name string) bool {
	for _, c := range got {
		if c.Kind == kind && c.Target.Name == name {
			return true
		}
	}
	return false
}

// capturedLines writes each captured action on a line: its kind, its
// target, how many elements it matched, and its value.
func capturedLines(got []protocol.Captured) string {
	var b strings.Builder
	for _, c := range got {
		t := c.Target
		b.WriteString(c.Kind + " " + t.Role + " " + strconv.Quote(t.Name) + " in window " + strconv.Quote(t.Window))
		for _, in := range t.In {
			b.WriteString(" in " + in.Role + " " + strconv.Quote(in.Name))
		}
		if len(t.Row) > 0 {
			b.WriteString(" in a row showing " + strings.Join(t.Row, " | "))
		}
		b.WriteString(" matching " + strconv.Itoa(c.Matches))
		if c.Value != "" {
			b.WriteString(" = " + strconv.Quote(c.Value))
		}
		b.WriteString("\n")
	}
	return b.String()
}
