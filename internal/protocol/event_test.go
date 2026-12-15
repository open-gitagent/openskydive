// Tests for writing events as Server-Sent Events and reading them back.

package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// TestEventsRoundTripThroughAStream writes each example event as SSE, with a
// keepalive between each, and expects to read every one back with the same
// fields and the same exact JSON.
func TestEventsRoundTripThroughAStream(t *testing.T) {
	raw, err := os.ReadFile("testdata/events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	var stream bytes.Buffer
	var want []Event
	for _, line := range lines {
		var e Event
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("example %s: %v", line, err)
		}
		want = append(want, e)
		if err := WriteEvent(&stream, e); err != nil {
			t.Fatal(err)
		}
		if err := WriteKeepalive(&stream); err != nil {
			t.Fatal(err)
		}
	}
	r := NewEventReader(&stream)
	for i := range want {
		got, gotRaw, err := r.Next()
		if err != nil {
			t.Fatalf("event %d: %v", i+1, err)
		}
		if !bytes.Equal(gotRaw, lines[i]) {
			t.Errorf("event %d read as\n%s\nwant\n%s", i+1, gotRaw, lines[i])
		}
		if !got.At.Equal(want[i].At) || got.ID != want[i].ID || got.Kind != want[i].Kind || got.Text != want[i].Text {
			t.Errorf("event %d decoded as %+v, want %+v", i+1, got, want[i])
		}
	}
	if _, _, err := r.Next(); err != io.EOF {
		t.Errorf("after the last event: %v, want io.EOF", err)
	}
}

// TestWriteEventRefusesOversizedEvent expects an event whose JSON is over
// MaxEvent to be refused with an error naming it, and nothing of it written,
// since a reader would fail on it and lose the stream.
func TestWriteEventRefusesOversizedEvent(t *testing.T) {
	var stream bytes.Buffer
	big := Event{ID: 7, Kind: KindToolResult, Text: strings.Repeat("x", MaxEvent)}
	err := WriteEvent(&stream, big)
	if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "event 7") {
		t.Errorf("got error %v, want ErrTooLarge naming event 7", err)
	}
	if stream.Len() > 0 {
		t.Errorf("wrote %d bytes of a refused event", stream.Len())
	}
}

// TestAnEventOfExactlyMaxEventTravels writes an event whose JSON is exactly
// MaxEvent bytes and expects it read back whole: the limit is inclusive on
// both sides.
func TestAnEventOfExactlyMaxEventTravels(t *testing.T) {
	e := Event{ID: 1, Kind: KindToolResult, Text: "x"}
	one, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	e.Text = strings.Repeat("x", MaxEvent-len(one)+1)
	var stream bytes.Buffer
	if err := WriteEvent(&stream, e); err != nil {
		t.Fatalf("an event of exactly MaxEvent: %v", err)
	}
	_, raw, err := NewEventReader(&stream).Next()
	if err != nil || len(raw) != MaxEvent {
		t.Errorf("read back %d bytes, error %v; want %d bytes", len(raw), err, MaxEvent)
	}
}

// TestWriteEventRefusesAKindThatBreaksTheStream expects a kind that is not
// lower-case letters and _ refused: a newline in it would end the SSE event
// early and corrupt the stream.
func TestWriteEventRefusesAKindThatBreaksTheStream(t *testing.T) {
	for _, kind := range []string{"", "step_done\ndata: {}", "Step_Done", "step-done"} {
		var stream bytes.Buffer
		if err := WriteEvent(&stream, Event{ID: 3, Kind: kind}); err == nil {
			t.Errorf("kind %q was written", kind)
		}
		if stream.Len() > 0 {
			t.Errorf("kind %q: wrote %d bytes of a refused event", kind, stream.Len())
		}
	}
}

// TestReaderKeepsAnEventItCannotFullyDecode reads an event of a newer kind
// that gives a known field another type, and expects it kept with its id, its
// kind and its exact JSON, not refused, so the Console can still store it.
func TestReaderKeepsAnEventItCannotFullyDecode(t *testing.T) {
	newer := `{"id":12,"at":"2026-11-12T10:02:00Z","kind":"rows_merged","row":{"from":1,"to":2}}`
	got, raw, err := NewEventReader(strings.NewReader("data: " + newer + "\n\n")).Next()
	if err != nil {
		t.Fatalf("an event with a field of another type: %v", err)
	}
	if got.ID != 12 || got.Kind != "rows_merged" || string(raw) != newer {
		t.Errorf("read %+v with JSON %s, want event 12 of kind rows_merged with JSON %s", got, raw, newer)
	}
}

// TestReaderKeepsWhatItDoesNotKnow reads an event of a kind and with a field
// this build does not know, as a newer Comm Head could send, and expects it
// kept with its exact JSON; then an event cut off by the end of the stream,
// and expects it dropped.
func TestReaderKeepsWhatItDoesNotKnow(t *testing.T) {
	newer := `{"id":12,"at":"2026-11-12T10:02:00Z","kind":"screen_changed","window":"Bank Account"}`
	stream := ": keepalive\n\nid: 12\nevent: screen_changed\ndata: " + newer + "\n\nid: 13\ndata: {\"id\":13"
	r := NewEventReader(strings.NewReader(stream))
	got, raw, err := r.Next()
	if err != nil {
		t.Fatalf("an event of a newer kind: %v", err)
	}
	if got.ID != 12 || got.Kind != "screen_changed" || string(raw) != newer {
		t.Errorf("read %+v with JSON %s, want event 12 of kind screen_changed with JSON %s", got, raw, newer)
	}
	if _, _, err := r.Next(); err != io.EOF {
		t.Errorf("an event cut off by the end: %v, want io.EOF", err)
	}
}

// TestACapturedActionCarriesItsPositionHoverAndTyping checks that a
// captured action keeps, through an event, a hover's kind, a set the page
// took key by key, and the position of its element among those alike,
// each left out when it is not given.
func TestACapturedActionCarriesItsPositionHoverAndTyping(t *testing.T) {
	sent := Event{ID: 1, Kind: KindCaptured, Captured: &Captured{Kind: CapturedHover, Typed: true,
		Target: Target{Role: "button", Name: "Delete", Nth: 2}}}
	var b bytes.Buffer
	if err := WriteEvent(&b, sent); err != nil {
		t.Fatal(err)
	}
	got, raw, err := NewEventReader(&b).Next()
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Captured; c == nil || c.Kind != "hover" || !c.Typed || c.Target.Nth != 2 {
		t.Errorf("read back %+v", got.Captured)
	}
	if !bytes.Contains(raw, []byte(`"nth":2`)) || !bytes.Contains(raw, []byte(`"typed":true`)) {
		t.Errorf("the event's JSON: %s", raw)
	}
	plain, _ := json.Marshal(Captured{Kind: CapturedClick, Target: Target{Name: "Save"}})
	if bytes.Contains(plain, []byte("nth")) || bytes.Contains(plain, []byte("typed")) {
		t.Errorf("an action with neither: %s", plain)
	}
}
