// The sessions on this computer: starting one, stopping it, answering it,
// and forgetting it once the Console has saved its events.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

var (
	// ErrNotFound is the error for a session id this computer does not
	// have.
	ErrNotFound = errors.New("no such session")
	// ErrBusy is the error of a new session while another runs: a computer
	// has one desktop, so it runs one session at a time.
	ErrBusy = errors.New("another session is running on this computer")
	// ErrRunning is the error of removing a session that has not ended.
	ErrRunning = errors.New("the session is still running")
	// ErrNoQuestion is the error of an answer to an approval nobody is
	// waiting for.
	ErrNoQuestion = errors.New("no approval with this id is waiting")
	// ErrEnded is the error of steering a session that has ended.
	ErrEnded = errors.New("the session has ended")
	// ErrNoClips is the error of a clip of speech for an agent that reads
	// typed words alone.
	ErrNoClips = errors.New("this session's agent takes typed words, not speech as sound")
	// ErrNoAction is the error of a way to steer that is not one.
	ErrNoAction = errors.New("no such way to steer a session")
	// ErrNoAgent is the error of a message to a session no agent listens
	// to.
	ErrNoAgent = errors.New("no agent listens in this session")

	// errClosing is why a session stops when Comm Head closes, rather than
	// at a person's word.
	errClosing = errors.New("comm head is closing")
)

// cutShort is how a session ends that Comm Head stopped while it ran: when
// Comm Head closes, and when it finds the session unended at its next start.
const cutShort = "Comm Head stopped while the session ran"

// keepFor is how long an ended session's file is kept when the Console
// never confirms it saved the events.
const keepFor = 7 * 24 * time.Hour

// Player plays a session on the computer: its workflow for its rows, or
// its instruction. It writes what happens through s, and returns how the
// session ended (a protocol Outcome) and why, in words. A player whose ctx
// ends returns soon after; the session then ended stopped.
type Player func(ctx context.Context, s *Session) (outcome, why string)

// Session is one session as its player sees it: what the Console sent, and
// how to write its events and ask a person.
type Session struct {
	// Sent is the session as the Console sent it.
	Sent protocol.Session

	events  *Log
	mu      sync.Mutex
	waiting map[string]chan protocol.Approval // approvals asked and not yet answered, by id
	resumed chan struct{}                     // closed by the resume of a pause; nil when not paused
	skipRow int                               // the row a person asked to leave, from 1; 0 for none
	oneStep bool                              // a person asked for one step: the session pauses again before the next
	// pausedAt are the steps of pause_at the session has paused before:
	// it pauses before each the first time only, not again for each row.
	pausedAt map[string]bool
	told     []string      // what a person told the agent, not yet read
	heard    chan struct{} // signalled when a person tells the agent something
	stop     bool          // a person asked a chat's agent to stop its task, not yet read
	// waited is how long the session has waited, in all, for a person's
	// answer to an approval, but for the wait going on since asking began.
	waited time.Duration
	asking int       // the approvals waiting for an answer now
	since  time.Time // when the approvals waiting now began to wait
	// listen hides the sealed values in what a person tells the agent; nil
	// until an agent listens, when a message is refused.
	listen func(string) string
	// hears is whether the agent takes a person's speech as sound; clips
	// are the ones said to it, not yet heard.
	hears bool
	clips [][]byte
}

// spoke is the event of a person who said something to the agent as
// sound: the words themselves follow once the model's service has
// written them down.
const spoke = "Spoke to the agent."

// spokeNote is what the agent reads in place of the words of a clip.
const spokeNote = "(The person spoke: their words are in a sound clip of this conversation.)"

// TakeClips says the session's agent takes a person's speech as sound,
// which Clips then gives it.
func (s *Session) TakeClips() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hears = true
}

// Clips gives the clips a person said to the session's agent since it
// last asked, in order, once each.
func (s *Session) Clips() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	clips := s.clips
	s.clips = nil
	return clips
}

// Listen says an agent takes this session's steps and reads what a person
// tells it, its words hidden by scrub first, as every event's are.
func (s *Session) Listen(scrub func(string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listen = scrub
}

// Unread reports whether a person told the session's agent something it
// has not read yet, which Told then gives.
func (s *Session) Unread() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.told) > 0
}

// Told gives what a person told the session's agent since it last asked,
// in order, once each: the agent reads it before its next tool call.
func (s *Session) Told() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	told := s.told
	s.told = nil
	return told
}

// StopAsked reports whether a person asked the chat's agent to stop the
// task it works on since it last asked, once.
func (s *Session) StopAsked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	stop := s.stop
	s.stop = false
	return stop
}

// Next waits until a person tells the agent something, and gives what
// they told it since it last asked, as Told does: at once when something
// waits. It ends with ctx. An agent that takes a person's tasks in turn
// asks it between them, so a stop asked meanwhile, of no task, is dropped
// as the next task is given.
func (s *Session) Next(ctx context.Context) ([]string, error) {
	for {
		s.mu.Lock()
		told := s.told
		if len(told) > 0 {
			s.told, s.stop = nil, false
		}
		s.mu.Unlock()
		if len(told) > 0 {
			return told, nil
		}
		select {
		case <-s.heard:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Before is asked by the player before each step, with the step's id.
// While a person has the session paused it waits, writing session_paused,
// with the step it stopped before, and, once resumed, session_resumed. It
// pauses of itself before a step the session names in pause_at, the
// first time it comes to it only (a step of the rows pauses before the
// first row's, not each row's), and before the step after the one a
// person asked for alone. It gives the row the person asked to leave,
// from 1, or 0, once.
func (s *Session) Before(ctx context.Context, step string) (skipRow int, err error) {
	s.mu.Lock()
	named := slices.Contains(s.Sent.PauseAt, step) && !s.pausedAt[step]
	if named {
		if s.pausedAt == nil {
			s.pausedAt = map[string]bool{}
		}
		s.pausedAt[step] = true
	}
	if s.resumed == nil && (s.oneStep || named) {
		s.resumed = make(chan struct{})
	}
	s.oneStep = false
	wait := s.resumed
	s.mu.Unlock()
	if wait != nil {
		if _, err := s.Emit(protocol.Event{Kind: protocol.KindSessionPaused, Step: step}); err != nil {
			return 0, err
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
		if _, err := s.Emit(protocol.Event{Kind: protocol.KindSessionResumed}); err != nil {
			return 0, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	skipRow, s.skipRow = s.skipRow, 0
	return skipRow, nil
}

// steer takes a person's way to steer the session, a protocol Steer. A
// message, its sealed values hidden, is written as an event and kept for
// the agent; a session no agent listens to refuses it. A message said as
// a clip is kept as it is for an agent that takes clips, and refused for
// one that does not; its event says only that the person spoke. A chat takes
// messages and a stop of its task alone, and only a chat takes that stop:
// a workflow's session is stopped whole.
func (s *Session) steer(st protocol.Steer) error {
	chat := s.Sent.Workflow == nil
	switch {
	case chat && st.Action != protocol.SteerMessage && st.Action != protocol.SteerStopTask:
		return fmt.Errorf("%w: a chat has no steps to pause or rows to leave, so it takes messages and a stop of its task, not %q", ErrNoAction, st.Action)
	case !chat && st.Action == protocol.SteerStopTask:
		return fmt.Errorf("%w: a workflow's session is stopped whole, not by its task", ErrNoAction)
	}
	if st.Action == protocol.SteerMessage {
		s.mu.Lock()
		scrub, hears := s.listen, s.hears
		s.mu.Unlock()
		switch {
		case scrub == nil:
			return ErrNoAgent
		case len(st.Clip) > 0 && !hears:
			return ErrNoClips
		}
		shown, words := spoke, spokeNote
		if len(st.Clip) == 0 {
			words = scrub(st.Text)
			shown = words
		}
		if _, err := s.Emit(protocol.Event{Kind: protocol.KindPersonMessage, Text: shown}); err != nil {
			return err
		}
		s.mu.Lock()
		if len(st.Clip) > 0 {
			s.clips = append(s.clips, st.Clip)
		}
		s.told = append(s.told, words)
		s.mu.Unlock()
		select {
		case s.heard <- struct{}{}:
		default: // a signal waits already
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch st.Action {
	case protocol.SteerPause:
		if s.resumed == nil {
			s.resumed = make(chan struct{})
		}
	case protocol.SteerResume, protocol.SteerStep:
		// One step is a resume that pauses again before the step after.
		s.oneStep = st.Action == protocol.SteerStep
		if s.resumed != nil {
			close(s.resumed)
			s.resumed = nil
		}
	case protocol.SteerSkipRow:
		s.skipRow = st.Row
	case protocol.SteerStopTask:
		if s.listen == nil {
			return ErrNoAgent
		}
		s.stop = true
	default:
		return fmt.Errorf("%w: %q", ErrNoAction, st.Action)
	}
	return nil
}

// Emit writes an event of the session.
func (s *Session) Emit(e protocol.Event) (protocol.Event, error) { return s.events.Append(e) }

// Ask writes approval_asked for an approval with id and the question text,
// and waits for a person's answer, which it writes as approval_answered,
// or for ctx to end. The time it waits counts in Waited.
func (s *Session) Ask(ctx context.Context, id, text string) (protocol.Approval, error) {
	ch := make(chan protocol.Approval, 1)
	s.mu.Lock()
	s.waiting[id] = ch
	if s.asking == 0 {
		s.since = time.Now()
	}
	s.asking++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiting, id)
		if s.asking--; s.asking == 0 {
			s.waited += time.Since(s.since)
		}
		s.mu.Unlock()
	}()
	if _, err := s.Emit(protocol.Event{Kind: protocol.KindApprovalAsked, Approval: id, Text: text}); err != nil {
		return protocol.Approval{}, err
	}
	select {
	case a := <-ch:
		_, err := s.Emit(protocol.Event{Kind: protocol.KindApprovalAnswered, Approval: id, Decision: a.Decision, Text: a.Text})
		return a, err
	case <-ctx.Done():
		return protocol.Approval{}, ctx.Err()
	}
}

// Waited is how long the session has waited, in all, for a person's
// answers to its approvals, a wait going on now among it; two approvals
// waiting at once count once. A chat's agent leaves it out of the time a
// task takes.
func (s *Session) Waited() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.asking > 0 {
		return s.waited + time.Since(s.since)
	}
	return s.waited
}

// answer hands a person's answer to the approval waiting for it.
func (s *Session) answer(a protocol.Approval) error {
	s.mu.Lock()
	ch, ok := s.waiting[a.ID]
	delete(s.waiting, a.ID)
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrNoQuestion, a.ID)
	}
	ch <- a
	return nil
}

// held is a session this computer holds: running, or ended and kept until
// the Console has saved its events.
type held struct {
	events *Log
	// s is the session as its player sees it, nil once it has ended: what
	// the Console sent, its rows' sealed values among them, is then let go.
	s    *Session
	stop context.CancelCauseFunc // nil once it has ended
	done chan struct{}           // closed once it has ended
}

// Computer holds the sessions of this computer, their event files in dir.
type Computer struct {
	dir  string
	play Player
	lg   *log.Logger

	mu       sync.Mutex
	sessions map[string]*held
	running  string // the id of the session running, "" for none
}

// Open readies the sessions of this computer in dir: an ended session's
// file kept from an earlier run is served until the Console confirms it,
// or removed once older than a week; a session cut short when Comm Head
// stopped is marked ended, failed, saying so. A file that cannot be read
// is logged to lg and left out, for a person to look at, rather than stop
// Comm Head; it is deleted once a week old like any other.
func Open(dir string, play Player, lg *log.Logger) (*Computer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the sessions folder: %w", err)
	}
	c := &Computer{dir: dir, play: play, lg: lg, sessions: map[string]*held{}}
	files, err := c.sweep()
	if err != nil {
		return nil, err
	}
	for _, p := range files {
		id := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		l, err := reopen(p)
		if err != nil {
			lg.Printf("session %s: left out: %v", id, err)
			continue
		}
		done := make(chan struct{})
		close(done)
		c.sessions[id] = &held{events: l, done: done}
	}
	return c, nil
}

// sweep deletes the event files over a week old, of ended sessions, which
// it forgets, and of files left out, and returns the files it kept. Open
// sweeps, and so does each Start, so a Comm Head that runs for weeks keeps
// no more than one that restarts. A running session's file is kept.
// Callers hold c.mu, or own c alone.
func (c *Computer) sweep() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(c.dir, "*.jsonl"))
	if err != nil {
		return nil, fmt.Errorf("list the event files: %w", err)
	}
	var kept []string
	for _, p := range files {
		id := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		fi, err := os.Stat(p)
		h := c.sessions[id]
		if err != nil || time.Since(fi.ModTime()) <= keepFor || h != nil && h.stop != nil {
			kept = append(kept, p)
			continue
		}
		if h != nil {
			delete(c.sessions, id)
			h.events.close()
		}
		if err := os.Remove(p); err != nil {
			c.lg.Printf("session %s: delete its event file, over a week old: %v", id, err)
		}
	}
	return kept, nil
}

// reopen opens the event file of a session from an earlier run of Comm
// Head, and ends the session failed if it was cut short.
func reopen(path string) (*Log, error) {
	l, err := openLog(path)
	if err != nil {
		return nil, err
	}
	if l.Ended() {
		return l, nil
	}
	if _, err := l.Append(protocol.Event{Kind: protocol.KindSessionEnded, Outcome: protocol.OutcomeFailed, Text: cutShort}); err != nil {
		return nil, errors.Join(err, l.close())
	}
	return l, nil
}

// Start starts session s and returns whether it started now: a session
// with an id this computer already has is not started twice, and a new one
// is refused with ErrBusy while another runs. The session's first event is
// session_started and its last session_ended, written once its player
// returns.
func (c *Computer) Start(s protocol.Session) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[s.ID]; ok {
		return false, nil
	}
	if c.running != "" {
		return false, fmt.Errorf("%w: %s", ErrBusy, c.running)
	}
	if _, err := c.sweep(); err != nil {
		c.lg.Printf("sweep the old event files: %v", err)
	}
	l, err := createLog(c.path(s.ID))
	if err != nil {
		return false, err
	}
	started := protocol.Event{Kind: protocol.KindSessionStarted, AgentVersion: s.Agent.Version}
	if s.Workflow != nil {
		started.WorkflowID, started.WorkflowVersion = s.Workflow.ID, s.Workflow.Version
	}
	if _, err := l.Append(started); err != nil {
		return false, errors.Join(err, l.close(), os.Remove(l.path))
	}
	ctx, stop := context.WithCancelCause(context.Background())
	h := &held{events: l, s: &Session{Sent: s, events: l, waiting: map[string]chan protocol.Approval{}, heard: make(chan struct{}, 1)},
		stop: stop, done: make(chan struct{})}
	c.sessions[s.ID], c.running = h, s.ID
	go c.playOut(ctx, s.ID, h)
	return true, nil
}

// playOut runs the player, then writes session_ended: stopped when a
// person stopped the session, failed when Comm Head closed while it ran,
// whatever the player said. When that last event cannot be written, the
// session ends with one saying so, from memory if the disk refuses it too
// (Log.end), so no reader waits for its end for ever.
func (c *Computer) playOut(ctx context.Context, id string, h *held) {
	outcome, why := c.play(ctx, h.s)
	switch {
	case errors.Is(context.Cause(ctx), errClosing):
		outcome, why = protocol.OutcomeFailed, cutShort
	case ctx.Err() != nil:
		outcome, why = protocol.OutcomeStopped, "stopped by a person"
	}
	// The end is written and the session marked ended under one lock: a
	// reader that has seen session_ended must find it ended, so a steer
	// is refused, not lost, and the next session can start at once.
	c.mu.Lock()
	if _, err := h.events.Append(protocol.Event{Kind: protocol.KindSessionEnded, Outcome: outcome, Text: why}); err != nil {
		c.lg.Printf("session %s: write its end: %v", id, err)
		h.events.end(protocol.Event{Kind: protocol.KindSessionEnded, Outcome: outcome, Text: "the session's end could not be written: " + err.Error()})
	}
	h.stop(nil)
	h.stop, h.s = nil, nil
	if c.running == id {
		c.running = ""
	}
	c.mu.Unlock()
	close(h.done)
}

// Log returns the events of the session with id.
func (c *Computer) Log(id string) (*Log, error) {
	h, err := c.get(id)
	if err != nil {
		return nil, err
	}
	return h.events, nil
}

// Running is the id of the session running on this computer, or "" when
// none is.
func (c *Computer) Running() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

// WhileIdle runs change while no session runs on this computer, and keeps a
// new one from starting until it returns; while one runs it returns
// ErrBusy and does not run change. It is for what must not change under a
// running session, such as the computer's settings.
func (c *Computer) WhileIdle(change func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != "" {
		return fmt.Errorf("%w: %s", ErrBusy, c.running)
	}
	return change()
}

// Stop stops the session with id and returns once it has ended. Stopping
// one that has ended does nothing.
func (c *Computer) Stop(id string) error {
	h, err := c.get(id)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if h.stop != nil {
		h.stop(nil)
	}
	c.mu.Unlock()
	<-h.done
	return nil
}

// Steer takes a person's way to steer the running session with id: pause,
// resume or skip_row, which the session takes before its next step, or a
// message for its agent.
func (c *Computer) Steer(id string, st protocol.Steer) error {
	h, err := c.get(id)
	if err != nil {
		return err
	}
	c.mu.Lock()
	s := h.s
	c.mu.Unlock()
	if s == nil {
		return fmt.Errorf("%w: %s", ErrEnded, id)
	}
	return s.steer(st)
}

// TalkKey writes into the running session's events that the person
// pressed the computer's talk key, to start listening or to stop, for
// the page that holds the microphone. It reports false, and writes
// nothing, when no agent listens in a session running here: the key then
// does nothing.
func (c *Computer) TalkKey(start bool) bool {
	c.mu.Lock()
	var s *Session
	if h := c.sessions[c.running]; h != nil {
		s = h.s
	}
	c.mu.Unlock()
	if s == nil {
		return false
	}
	s.mu.Lock()
	listens := s.listen != nil
	s.mu.Unlock()
	if !listens {
		return false
	}
	text := protocol.TalkStop
	if start {
		text = protocol.TalkStart
	}
	_, err := s.Emit(protocol.Event{Kind: protocol.KindTalkKey, Text: text})
	return err == nil
}

// Answer hands a person's answer to the approval of the session with id
// that waits for it.
func (c *Computer) Answer(id string, a protocol.Approval) error {
	h, err := c.get(id)
	if err != nil {
		return err
	}
	c.mu.Lock()
	s := h.s
	c.mu.Unlock()
	if s == nil {
		return fmt.Errorf("%w: %s", ErrNoQuestion, a.ID)
	}
	return s.answer(a)
}

// Remove forgets an ended session and deletes its event file, once the
// Console has saved every event.
func (c *Computer) Remove(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.sessions[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if h.stop != nil {
		return fmt.Errorf("%w: %s", ErrRunning, id)
	}
	delete(c.sessions, id)
	if err := errors.Join(h.events.close(), os.Remove(c.path(id))); err != nil {
		return fmt.Errorf("delete the event file of session %s: %w", id, err)
	}
	return nil
}

// Close stops the session running, if one is, as Comm Head stops: it ends
// failed, as one cut short by a crash does. Then it closes every event
// file.
func (c *Computer) Close() {
	c.mu.Lock()
	h := c.sessions[c.running]
	if h != nil {
		h.stop(errClosing)
	}
	c.mu.Unlock()
	if h != nil {
		<-h.done
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, h := range c.sessions {
		if err := h.events.close(); err != nil {
			c.lg.Printf("session %s: close its event file: %v", id, err)
		}
	}
}

// get returns the session with id.
func (c *Computer) get(id string) (*held, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.sessions[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return h, nil
}

// path is where the session with id keeps its events. The protocol keeps
// an id to lower-case letters, digits, - and _, so it is safe as a file
// name on every system.
func (c *Computer) path(id string) string {
	return filepath.Join(c.dir, id+".jsonl")
}
