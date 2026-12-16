// Tests for the talk key: which presses start and stop listening.

package commhead

import (
	"context"
	"slices"
	"testing"
	"time"
)

// press is the talk key held for a while, from at, in milliseconds; other
// says another key was pressed ten milliseconds into it.
type press struct {
	at, held int
	other    bool
}

// playKey shows the presses to the talk key's taps, a look each
// millisecond until the millisecond until, and returns what they said.
func playKey(presses []press, until int) []bool {
	var said []bool
	var k taps
	start := time.Unix(1000, 0)
	for ms := range until {
		held, sinceOther := false, time.Hour
		for _, p := range presses {
			if ms >= p.at && ms < p.at+p.held {
				held = true
			}
			if p.other && ms >= p.at+10 {
				sinceOther = time.Duration(ms-p.at-10) * time.Millisecond
			}
		}
		if start, changed := k.look(held, sinceOther, start.Add(time.Duration(ms)*time.Millisecond)); changed {
			said = append(said, start)
		}
	}
	return said
}

// TestTwoTapsStartListeningAndOnePressStopsIt checks the talk key: two
// short taps in a row start listening, the next press stops it, and the
// press that stopped it is not the first tap of a new start.
func TestTwoTapsStartListeningAndOnePressStopsIt(t *testing.T) {
	got := playKey([]press{{at: 100, held: 80}, {at: 300, held: 80}, {at: 5000, held: 80}, {at: 5200, held: 80}}, 6000)
	if !slices.Equal(got, []bool{true, false}) {
		t.Errorf("said %v, want start then stop", got)
	}
}

// TestOtherUsesOfTheKeyStartNothing checks what is no double tap: one
// tap alone, two taps too far apart, a long hold, and the key pressed
// with another key.
func TestOtherUsesOfTheKeyStartNothing(t *testing.T) {
	for name, presses := range map[string][]press{
		"one tap":           {{at: 100, held: 80}},
		"taps far apart":    {{at: 100, held: 80}, {at: 900, held: 80}},
		"a long hold":       {{at: 100, held: 600}, {at: 800, held: 80}},
		"with another key":  {{at: 100, held: 80, other: true}, {at: 300, held: 80, other: true}},
		"then another key":  {{at: 100, held: 80}, {at: 300, held: 80, other: true}},
		"no key is pressed": nil,
	} {
		if got := playKey(presses, 2000); len(got) != 0 {
			t.Errorf("%s: said %v, want nothing", name, got)
		}
	}
}

// TestASystemWithNoTalkKeyIsNotWatched checks that the watch ends at once
// where the system has no talk key.
func TestASystemWithNoTalkKeyIsNotWatched(t *testing.T) {
	done := make(chan struct{})
	go func() {
		watchTalkKey(context.Background(), func() (bool, time.Duration, bool) { return false, 0, false }, func(bool) {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch went on")
	}
}
