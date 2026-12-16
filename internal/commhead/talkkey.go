// The talk key: a person at the computer taps a key twice to start
// speaking to the chat's agent, and presses it once more to stop.

package commhead

import (
	"context"
	"time"
)

const (
	// keyEvery is how often the talk key is looked at.
	keyEvery = 15 * time.Millisecond
	// tapHold is the longest the key is held in a tap: held longer, it is
	// being used as the modifier it is.
	tapHold = 350 * time.Millisecond
	// tapGap is the longest wait between the two taps that start
	// listening.
	tapGap = 450 * time.Millisecond
	// listenLimit is how long listening is taken to go on when no press
	// stops it: a little over the longest clip a session takes.
	listenLimit = 40 * time.Second
)

// talkKeyState reads the talk key: whether it is held now, and how long
// ago any other key was pressed, so a key pressed with it is told from a
// tap of it alone. ok is false on a system that has no talk key.
type talkKeyState func() (held bool, sinceOther time.Duration, ok bool)

// taps tells the talk key's taps from its other uses, one look at the key
// at a time.
//
// The key is a modifier on every keyboard that has it, so a press with
// another key, or one held longer than a tap, is its ordinary use and
// starts nothing.
type taps struct {
	was       bool      // the key was held at the last look
	pressed   time.Time // when the press under way began
	tapped    time.Time // when the last tap alone ended; zero for none
	listening time.Time // when listening began; zero when not listening
	ignore    bool      // the press under way stopped listening, and is no tap
}

// look takes the key's state at the time at, and reports whether that
// changes anything: start is true when two taps in a row start listening,
// and false when the next press stops it.
func (k *taps) look(held bool, sinceOther time.Duration, at time.Time) (start, changed bool) {
	defer func() { k.was = held }()
	if !k.listening.IsZero() && at.Sub(k.listening) > listenLimit {
		k.listening = time.Time{}
	}
	switch {
	case held && !k.was:
		k.pressed, k.ignore = at, false
		if !k.listening.IsZero() {
			k.listening, k.tapped, k.ignore = time.Time{}, time.Time{}, true
			return false, true
		}
	case !held && k.was && !k.ignore:
		// A tap is a short press with no other key pressed since it began.
		alone := at.Sub(k.pressed) <= tapHold && sinceOther > at.Sub(k.pressed)
		switch {
		case !alone:
			k.tapped = time.Time{}
		case !k.tapped.IsZero() && k.pressed.Sub(k.tapped) <= tapGap:
			k.listening, k.tapped = at, time.Time{}
			return true, true
		default:
			k.tapped = at
		}
	}
	return false, false
}

// watchTalkKey calls say(true) when the talk key is tapped twice in a
// row, and say(false) at its next press, until ctx ends: two taps start
// listening, and it goes on until one press stops it. It returns at once
// on a system with no talk key.
func watchTalkKey(ctx context.Context, state talkKeyState, say func(start bool)) {
	if _, _, ok := state(); !ok {
		return
	}
	tick := time.NewTicker(keyEvery)
	defer tick.Stop()
	var k taps
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-tick.C:
			held, sinceOther, _ := state()
			if start, changed := k.look(held, sinceOther, at); changed {
				say(start)
			}
		}
	}
}
