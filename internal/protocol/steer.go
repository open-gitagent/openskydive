// A person steering a running session: pausing it, resuming it, leaving
// the row it plays, telling its agent something, or stopping a chat's
// task.

package protocol

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// The ways a person steers a session while it plays: pause it before its
// next step, resume it, play one step and pause again before the next,
// leave the row it plays and go on to the next, or tell its agent
// something, which the agent reads before its next tool call; and, in a
// chat, stop the task its agent works on, at its next action, the chat
// staying open for the next one.
const (
	SteerPause    = "pause"
	SteerResume   = "resume"
	SteerStep     = "step"
	SteerSkipRow  = "skip_row"
	SteerMessage  = "message"
	SteerStopTask = "stop_task"
)

// MaxSteerText is the most characters of a message a person tells a
// session's agent.
const MaxSteerText = 2000

// ClipRate is how many samples a second a clip of speech holds: one
// channel of 16-bit samples, the low byte first.
const ClipRate = 24000

// MaxSteerClip is the most bytes of a clip a person says to a session's
// agent: thirty seconds.
const MaxSteerClip = 30 * ClipRate * 2

// Steer is the body of POST /v1/sessions/{id}/steer: a way to steer the
// session, one of the Steer actions; the row a skip leaves, from 1, so a
// skip that comes as that row ends never leaves the next; and a message's
// words, or in their place the clip of a person saying them, which only a
// live agent takes.
type Steer struct {
	Action string `json:"action"`
	Row    int    `json:"row,omitempty"`
	Text   string `json:"text,omitempty"`
	Clip   []byte `json:"clip,omitempty"`
}

// DecodeSteer reads a person's steer and checks it is a way the session
// knows, as strictly as an approval: a skip with its row, a message with
// its words, no more than MaxSteerText characters, or with a clip of whole
// samples, no more than MaxSteerClip bytes, and the others with none of
// them.
func DecodeSteer(r io.Reader) (Steer, error) {
	body, err := readBody(r, "steer", MaxSteer)
	if err != nil {
		return Steer{}, err
	}
	var s Steer
	if err := decodeStrict(body, "steer", &s); err != nil {
		return Steer{}, err
	}
	switch {
	case s.Action != SteerMessage && len(s.Clip) > 0:
		return Steer{}, fmt.Errorf("steer: %q takes no clip", s.Action)
	case len(s.Clip) > 0 && s.Text != "":
		return Steer{}, errors.New("steer: a message is words or a clip, not both")
	case len(s.Clip) > MaxSteerClip:
		return Steer{}, fmt.Errorf("steer: a clip is longer than %d seconds", MaxSteerClip/ClipRate/2)
	case len(s.Clip)%2 != 0:
		return Steer{}, errors.New("steer: a clip is not whole 16-bit samples")
	case s.Action == SteerMessage && len(s.Clip) > 0 && s.Row == 0:
		return s, nil
	case s.Action == SteerMessage && strings.TrimSpace(s.Text) == "":
		return Steer{}, errors.New("steer: a message has no words")
	case s.Action == SteerMessage && utf8.RuneCountInString(s.Text) > MaxSteerText:
		return Steer{}, fmt.Errorf("steer: a message is longer than %d characters", MaxSteerText)
	case s.Action == SteerMessage && s.Row == 0:
		return s, nil
	case s.Action == SteerSkipRow && s.Row < 1:
		return Steer{}, errors.New("steer: skip_row needs the row it leaves, from 1")
	case s.Action == SteerSkipRow && s.Text == "":
		return s, nil
	case s.Text != "" || s.Row != 0:
		return Steer{}, fmt.Errorf("steer: %q takes no row and no words but its own", s.Action)
	case s.Action == SteerPause, s.Action == SteerResume, s.Action == SteerStep, s.Action == SteerStopTask:
		return s, nil
	}
	return Steer{}, fmt.Errorf("steer: action %q is not pause, resume, step, skip_row, message nor stop_task", s.Action)
}
