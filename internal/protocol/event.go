// The events Comm Head sends back, and how they travel as Server-Sent Events.

package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// The kinds of event Comm Head sends.
const (
	KindSessionStarted   = "session_started"
	KindStepStarted      = "step_started"
	KindStepDone         = "step_done"
	KindStepFailed       = "step_failed"
	KindToolCall         = "tool_call"
	KindToolResult       = "tool_result"
	KindApprovalAsked    = "approval_asked"
	KindApprovalAnswered = "approval_answered"
	KindMessage          = "message"
	// KindStepHanded is a step the runner could not take handed to the
	// agent, its text saying why.
	KindStepHanded = "step_handed"
	// KindSessionPaused and KindSessionResumed are a person's pause, as the
	// session stops before its next step, and their resume.
	KindSessionPaused  = "session_paused"
	KindSessionResumed = "session_resumed"
	// KindPersonMessage is what a person told the session's agent, which
	// it reads before its next tool call is made, or, in a chat, as its next
	// task.
	KindPersonMessage = "person_message"
	// KindAgentWaiting is a chat's agent done with its turn, waiting for
	// the person to tell it something more.
	KindAgentWaiting = "agent_waiting"
	// KindTaskStopped is a person's stop of a chat's task taking effect:
	// the agent's next action was not made, and its turn ends.
	KindTaskStopped = "task_stopped"
	// KindTalkKey is the person at the computer pressing its talk key,
	// for the page that holds the microphone: its Text is TalkStart when
	// two taps ask it to listen, and TalkStop when the next press ends it.
	KindTalkKey = "talk_key"
	// KindUsage is what one turn of the session's agent used of its model.
	KindUsage        = "usage"
	KindRowDone      = "row_done"
	KindSessionEnded = "session_ended"
	// A recording's events: each action captured, then its end.
	KindCaptured       = "captured"
	KindRecordingEnded = "recording_ended"
	// KindAgentDid is what the agent did for a step it took over, once
	// the runner has checked the step, or, with no step, for a person's
	// task in a chat, once the task has ended: each action as a recording
	// keeps one, for a person to make a workflow's.
	KindAgentDid = "agent_did"
)

// What a talk_key event asks of the page that holds the microphone.
const (
	TalkStart = "start"
	TalkStop  = "stop"
)

// The decisions an event or an approval carries: a person's approve or
// refuse on an approval, the guard's allow or refuse on a tool call.
const (
	DecisionApprove = "approve"
	DecisionRefuse  = "refuse"
	DecisionAllow   = "allow"
)

// FoundBy starts a step_done's text when the runner found the step's
// element another way than by its role and name, after those found none
// or several: the way follows, one of the Way words, as "found by its
// label". A fix may then be offered that names the element that way.
const FoundBy = "found by its "

// The other ways a step's element is found, in the order they are tried.
const (
	WayID          = "id"
	WayLabel       = "label"
	WayPlaceholder = "placeholder"
	WayText        = "text"
	WayNear        = "neighbours"
)

// Hidden stands, in a captured action and its evidence, for a value that
// looked like a secret. It is no reference to a value: nothing may be
// found, typed or checked by a text that holds it.
const Hidden = "⟪hidden⟫"

// How a row or a session ended.
const (
	OutcomeDone    = "done"
	OutcomeFailed  = "failed"
	OutcomeStopped = "stopped"
	// OutcomeSkipped is a row a person told the session to leave.
	OutcomeSkipped     = "skipped"
	OutcomeNeedsPerson = "needs_person"
)

// Event is one thing that happened in a session. Every kind uses the same
// type; the fields a kind does not use are left out.
type Event struct {
	ID   int64     `json:"id"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`

	// session_started: what the session plays.
	AgentVersion    string `json:"agent_version,omitempty"`
	WorkflowID      string `json:"workflow_id,omitempty"`
	WorkflowVersion int    `json:"workflow_version,omitempty"`

	// The row, counted from 1, and the step an event belongs to.
	Row  int    `json:"row,omitempty"`
	Step string `json:"step,omitempty"`

	// tool_call and tool_result: the driver's tool and its input, with
	// references in place of sealed values.
	Tool  string          `json:"tool,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_call: the guard's allow or refuse. approval_answered: the
	// person's approve or refuse.
	Decision string `json:"decision,omitempty"`

	// approval_asked and approval_answered: the approval's id.
	Approval string `json:"approval,omitempty"`

	// What was said, asked, or went wrong.
	Text string `json:"text,omitempty"`

	// row_done and session_ended: how it ended.
	Outcome string `json:"outcome,omitempty"`

	// captured: the action the person did while recording.
	Captured *Captured `json:"captured,omitempty"`

	// agent_did: the actions the agent made for the step, or the chat's
	// task, in order.
	Did []Captured `json:"did,omitempty"`

	// usage: what one turn of the agent used of its model.
	Usage *Usage `json:"usage,omitempty"`

	// step_failed: what the front window showed when the step failed, an
	// element a line, for a person to see why.
	Seen string `json:"seen,omitempty"`
}

// Usage is what an agent used of its model: tokens in and out, the
// requests made, and the cost in US dollars as the agent's harness counts
// it, 0 when it does not know the model's price.
type Usage struct {
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	Requests     int64   `json:"requests"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

// WriteEvent writes e to w as one Server-Sent Event: its id, its kind as the
// event's name, and its JSON on a single data line (JSON escapes every
// newline, so one line always holds it). It refuses an event over MaxEvent,
// which a reader could not hold, and a kind that is not lower-case letters
// and _, which could break the stream; nothing of a refused event is written.
func WriteEvent(w io.Writer, e Event) error {
	if e.Kind == "" || strings.ContainsFunc(e.Kind, func(c rune) bool { return (c < 'a' || c > 'z') && c != '_' }) {
		return fmt.Errorf("event %d: kind %q is not lower-case letters and _", e.ID, e.Kind)
	}
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode event %d: %w", e.ID, err)
	}
	if len(data) > MaxEvent {
		return fmt.Errorf("event %d is over %d bytes: %w", e.ID, MaxEvent, ErrTooLarge)
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Kind, data)
	return err
}

// WriteKeepalive writes a comment line that keeps an idle stream open
// through proxies that cut quiet connections.
func WriteKeepalive(w io.Writer) error {
	_, err := io.WriteString(w, ": keepalive\n\n")
	return err
}

// EventReader reads the events of a Server-Sent Events stream that
// WriteEvent wrote.
type EventReader struct {
	lines *bufio.Scanner
}

// NewEventReader returns a reader of the events on r.
func NewEventReader(r io.Reader) *EventReader {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 64<<10), MaxEvent+len("data: \r\n"))
	return &EventReader{lines: lines}
}

// Next returns the next event and its exact JSON, or io.EOF at the end of
// the stream. It takes an event from its one data line, and skips comments
// and the SSE id and event lines, which only repeat what the JSON holds. An
// event it cannot decode in full, as a newer Comm Head may send, comes back
// with its id and kind alone and its JSON whole, so it can still be kept. An
// event cut off by the end of the stream is dropped, as SSE says.
func (r *EventReader) Next() (Event, []byte, error) {
	var data []byte
	for r.lines.Scan() {
		line := r.lines.Bytes()
		switch {
		case len(line) == 0 && data != nil:
			return decodeEvent(data)
		case bytes.HasPrefix(line, []byte("data:")):
			data = bytes.Clone(bytes.TrimPrefix(line[len("data:"):], []byte(" ")))
		}
	}
	if err := r.lines.Err(); err != nil {
		return Event{}, nil, fmt.Errorf("read events: %w", err)
	}
	return Event{}, nil, io.EOF
}

// decodeEvent decodes one event's JSON, falling back to its id and kind when
// a newer field will not fit this build's Event.
func decodeEvent(data []byte) (Event, []byte, error) {
	var e Event
	if json.Unmarshal(data, &e) == nil {
		return e, data, nil
	}
	var known struct {
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &known); err != nil {
		return Event{}, nil, fmt.Errorf("decode event: %w", err)
	}
	return Event{ID: known.ID, Kind: known.Kind}, data, nil
}
