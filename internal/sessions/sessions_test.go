// Tests for the sessions of a computer: their events, one at a time,
// stopping, answers, removal, and what is kept across a restart.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// sent is a session as the Console could send it, with id.
func sent(id string) protocol.Session {
	return protocol.Session{Version: protocol.Version, ID: id, Agent: protocol.Agent{Model: "openai:gpt-5.5", Version: "3"},
		Workflow: &protocol.Workflow{ID: "wf_bank", Version: 2, File: "name: bank"}}
}

// steps is a player that writes one step's start and end and ends done.
func steps(_ context.Context, s *Session) (string, string) {
	s.Emit(protocol.Event{Kind: protocol.KindStepStarted, Step: "open"})
	s.Emit(protocol.Event{Kind: protocol.KindStepDone, Step: "open"})
	return protocol.OutcomeDone, "every row done"
}

// untilStopped is a player that waits for its session to be stopped.
func untilStopped(ctx context.Context, _ *Session) (string, string) {
	<-ctx.Done()
	return protocol.OutcomeFailed, "never said: a stop wins"
}

// quiet is a logger for tests that do not look at what is logged.
var quiet = log.New(io.Discard, "", 0)

// open opens the sessions of a new folder with play.
func open(t *testing.T, play Player) (*Computer, string) {
	t.Helper()
	dir := t.TempDir()
	c, err := Open(dir, play, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, dir
}

// ended waits for session id to end and returns its events.
func ended(t *testing.T, c *Computer, id string) []protocol.Event {
	t.Helper()
	l, err := c.Log(id)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for !l.Ended() && ctx.Err() == nil {
		l.Wait(ctx, 1<<62)
	}
	events, done, err := l.After(0)
	if err != nil || !done {
		t.Fatalf("session %s: ended %v, %v", id, done, err)
	}
	return events
}

// kinds are the kinds of events, in order.
func kinds(events []protocol.Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

// TestASessionWritesItsEventsInOrderFromOne checks that a session's events
// are numbered from 1 in order, start with session_started naming the
// agent's and workflow's versions, and end with session_ended saying how
// and why.
func TestASessionWritesItsEventsInOrderFromOne(t *testing.T) {
	c, _ := open(t, steps)
	if started, err := c.Start(sent("s1")); !started || err != nil {
		t.Fatalf("start: %v, %v", started, err)
	}
	events := ended(t, c, "s1")
	want := []string{protocol.KindSessionStarted, protocol.KindStepStarted, protocol.KindStepDone, protocol.KindSessionEnded}
	if !slices.Equal(kinds(events), want) {
		t.Fatalf("kinds %v; want %v", kinds(events), want)
	}
	for i, e := range events {
		if e.ID != int64(i+1) || e.At.IsZero() {
			t.Errorf("event %d has id %d, time %v", i, e.ID, e.At)
		}
	}
	if first := events[0]; first.AgentVersion != "3" || first.WorkflowID != "wf_bank" || first.WorkflowVersion != 2 {
		t.Errorf("session_started %+v", first)
	}
	if last := events[3]; last.Outcome != protocol.OutcomeDone || last.Text != "every row done" {
		t.Errorf("session_ended %+v", last)
	}
	l, _ := c.Log("s1")
	if _, err := l.Append(protocol.Event{Kind: protocol.KindMessage}); err == nil {
		t.Error("an event after session_ended was written")
	}
	if rest, done, err := l.After(2); err != nil || !done || !slices.Equal(kinds(rest), want[2:]) || rest[0].ID != 3 {
		t.Errorf("the events after 2: %+v, %v, %v", rest, done, err)
	}
}

// TestASessionRunsOnceAndAloneOnItsComputer checks that a session sent
// again is not started twice, that another is refused while one runs, and
// that it starts once the first has ended.
func TestASessionRunsOnceAndAloneOnItsComputer(t *testing.T) {
	c, _ := open(t, untilStopped)
	c.Start(sent("s1"))
	if started, err := c.Start(sent("s1")); started || err != nil {
		t.Errorf("the same session again: %v, %v; want it not started twice", started, err)
	}
	if _, err := c.Start(sent("s2")); !errors.Is(err, ErrBusy) {
		t.Errorf("another session while one runs: %v", err)
	}
	c.Stop("s1")
	if started, err := c.Start(sent("s2")); !started || err != nil {
		t.Errorf("a session after the first ended: %v, %v", started, err)
	}
}

// TestAStoppedSessionEndsStopped checks that Stop ends a running session,
// returns once it has, and that its end says it was stopped, whatever its
// player said.
func TestAStoppedSessionEndsStopped(t *testing.T) {
	c, _ := open(t, untilStopped)
	c.Start(sent("s1"))
	if err := c.Stop("s1"); err != nil {
		t.Fatal(err)
	}
	events := ended(t, c, "s1")
	if last := events[len(events)-1]; last.Outcome != protocol.OutcomeStopped {
		t.Errorf("session_ended %+v; want stopped", last)
	}
	if err := c.Stop("nothing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stop of an unknown session: %v", err)
	}
}

// TestAnAnswerReachesTheApprovalWaitingForIt checks that an approval asked
// is written, that a person's answer reaches it and is written, and that
// an answer to an approval nobody waits for is refused.
func TestAnAnswerReachesTheApprovalWaitingForIt(t *testing.T) {
	got := make(chan protocol.Approval, 1)
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		a, err := s.Ask(ctx, "ap1", "Submit the payment?")
		if err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
		got <- a
		return protocol.OutcomeDone, ""
	})
	c.Start(sent("s1"))
	l, _ := c.Log("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for events, _, _ := l.After(0); len(events) < 2 && ctx.Err() == nil; events, _, _ = l.After(0) {
		l.Wait(ctx, int64(len(events)))
	}
	if err := c.Answer("s1", protocol.Approval{ID: "nobody", Decision: protocol.DecisionApprove}); !errors.Is(err, ErrNoQuestion) {
		t.Errorf("an answer nobody waits for: %v", err)
	}
	if err := c.Answer("s1", protocol.Approval{ID: "ap1", Decision: protocol.DecisionRefuse, Text: "wrong amount"}); err != nil {
		t.Fatal(err)
	}
	if a := <-got; a.Decision != protocol.DecisionRefuse || a.Text != "wrong amount" {
		t.Errorf("the approval got %+v", a)
	}
	events := ended(t, c, "s1")
	want := []string{protocol.KindSessionStarted, protocol.KindApprovalAsked, protocol.KindApprovalAnswered, protocol.KindSessionEnded}
	if !slices.Equal(kinds(events), want) || events[1].Text != "Submit the payment?" || events[2].Decision != protocol.DecisionRefuse {
		t.Errorf("events %+v", events)
	}
}

// TestTheTimeWaitedForAnApprovalIsCounted checks that a session counts
// how long it has waited for a person's answers, the wait still going on
// among it, so a chat's agent can leave that time out of its own limit.
func TestTheTimeWaitedForAnApprovalIsCounted(t *testing.T) {
	asking := make(chan *Session, 1)
	waited := make(chan [2]time.Duration, 1)
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		before := s.Waited()
		asking <- s
		if _, err := s.Ask(ctx, "ap1", "Send the message?"); err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
		waited <- [2]time.Duration{before, s.Waited()}
		return protocol.OutcomeDone, ""
	})
	c.Start(chat("s1"))
	s := <-asking
	l, _ := c.Log("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for events, _, _ := l.After(0); len(events) < 2 && ctx.Err() == nil; events, _, _ = l.After(0) {
		l.Wait(ctx, int64(len(events)))
	}
	time.Sleep(100 * time.Millisecond)
	if w := s.Waited(); w < 100*time.Millisecond {
		t.Errorf("while it waits, it has waited %s", w)
	}
	if err := c.Answer("s1", protocol.Approval{ID: "ap1", Decision: protocol.DecisionApprove}); err != nil {
		t.Fatal(err)
	}
	if w := <-waited; w[0] != 0 || w[1] < 100*time.Millisecond {
		t.Errorf("waited %s before asking, %s after", w[0], w[1])
	}
	ended(t, c, "s1")
}

// TestAnEndedSessionIsRemovedOnlyOnceEnded checks that a running session
// cannot be removed, that an ended one is, its file deleted, and that an
// unknown one is not found.
func TestAnEndedSessionIsRemovedOnlyOnceEnded(t *testing.T) {
	c, dir := open(t, untilStopped)
	c.Start(sent("s1"))
	if err := c.Remove("s1"); !errors.Is(err, ErrRunning) {
		t.Errorf("remove a running session: %v", err)
	}
	c.Stop("s1")
	if err := c.Remove("s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "s1.jsonl")); !os.IsNotExist(err) {
		t.Errorf("the event file is still there: %v", err)
	}
	if err := c.Remove("s1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("remove it again: %v", err)
	}
}

// TestClosingEndsTheRunningSessionFailed checks that a session running
// when Comm Head closes ends failed, saying Comm Head stopped, as one cut
// short by a crash does, and not as stopped by a person.
func TestClosingEndsTheRunningSessionFailed(t *testing.T) {
	c, err := Open(t.TempDir(), untilStopped, quiet)
	if err != nil {
		t.Fatal(err)
	}
	c.Start(sent("s1"))
	l, _ := c.Log("s1")
	c.Close()
	events, done, err := l.After(0)
	if last := events[len(events)-1]; err != nil || !done || last.Outcome != protocol.OutcomeFailed || last.Text != "Comm Head stopped while the session ran" {
		t.Errorf("the session ended %+v (ended %v, %v)", events, done, err)
	}
}

// TestASessionWhoseEndCannotBeWrittenStillEnds checks that a session whose
// session_ended cannot be written, here as its reason is over the size of
// an event, is ended all the same with a session_ended saying why, so a
// reader waiting for that event, as the Console does, gets one; and that
// the failure is logged.
func TestASessionWhoseEndCannotBeWrittenStillEnds(t *testing.T) {
	var logged bytes.Buffer
	c, err := Open(t.TempDir(), func(context.Context, *Session) (string, string) {
		return protocol.OutcomeFailed, strings.Repeat("x", protocol.MaxEvent)
	}, log.New(&logged, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Start(sent("s1"))
	l, _ := c.Log("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for !l.Ended() && ctx.Err() == nil {
		l.Wait(ctx, 1<<62)
	}
	if !l.Ended() || !strings.Contains(logged.String(), "session s1: write its end") {
		t.Errorf("ended %v; logged %q", l.Ended(), logged.String())
	}
	events, done, err := l.After(0)
	if err != nil || !done || len(events) == 0 {
		t.Fatalf("the events: %+v, %v, %v", events, done, err)
	}
	if last := events[len(events)-1]; last.Kind != protocol.KindSessionEnded || last.ID != int64(len(events)) ||
		last.Outcome != protocol.OutcomeFailed || !strings.Contains(last.Text, "could not be written") {
		t.Errorf("the last event %+v; want a session_ended saying its end could not be written", last)
	}
}

// TestOldSessionsAreDeletedWhileCommHeadRuns checks that while Comm Head
// runs, not only at its start, an ended session's file over a week old
// and a broken file as old are deleted as the next session starts, and
// the old session is no longer served.
func TestOldSessionsAreDeletedWhileCommHeadRuns(t *testing.T) {
	c, dir := open(t, steps)
	c.Start(sent("s1"))
	ended(t, c, "s1")
	broken := filepath.Join(dir, "broken.jsonl")
	if err := os.WriteFile(broken, []byte("not an event\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	weeks := time.Now().Add(-8 * 24 * time.Hour)
	for _, p := range []string{filepath.Join(dir, "s1.jsonl"), broken} {
		if err := os.Chtimes(p, weeks, weeks); err != nil {
			t.Fatal(err)
		}
	}
	c.Start(sent("s2"))
	ended(t, c, "s2")
	if _, err := c.Log("s1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session ended over a week ago is still served: %v", err)
	}
	for _, p := range []string{filepath.Join(dir, "s1.jsonl"), broken} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s over a week old is still there: %v", filepath.Base(p), err)
		}
	}
	if _, err := c.Log("s2"); err != nil {
		t.Errorf("the new session: %v", err)
	}
}

// TestARestartKeepsEndedSessionsAndClosesOnesCutShort checks what Open
// finds from an earlier run: an ended session is served as it was; one cut
// short, with half a line written, loses that half line and ends failed,
// saying Comm Head stopped; one ended over a week ago is deleted; and a
// file that cannot be read is left out and logged, not a reason to fail.
func TestARestartKeepsEndedSessionsAndClosesOnesCutShort(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("done.jsonl", `{"id":1,"at":"2026-11-15T09:00:00Z","kind":"session_started"}
{"id":2,"at":"2026-11-15T09:01:00Z","kind":"session_ended","outcome":"done"}
`)
	write("cut.jsonl", `{"id":1,"at":"2026-11-15T09:00:00Z","kind":"session_started"}
{"id":2,"at":"2026-11-15T09:00:05Z","kind":"step_sta`)
	old := write("old.jsonl", `{"id":1,"at":"2026-11-01T09:00:00Z","kind":"session_ended","outcome":"done"}
`)
	weeks := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(old, weeks, weeks)
	write("broken.jsonl", "not an event\n")

	var logged bytes.Buffer
	c, err := Open(dir, steps, log.New(&logged, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Log("broken"); !errors.Is(err, ErrNotFound) || !strings.Contains(logged.String(), "session broken: left out") {
		t.Errorf("the broken file: %v; logged %q", err, logged.String())
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a session ended over a week ago was kept: %v", err)
	}
	if events := ended(t, c, "done"); len(events) != 2 || events[1].Outcome != protocol.OutcomeDone {
		t.Errorf("the ended session reads %+v", events)
	}
	cut := ended(t, c, "cut")
	if len(cut) != 2 || cut[1].ID != 2 || cut[1].Outcome != protocol.OutcomeFailed || cut[1].Text != "Comm Head stopped while the session ran" {
		t.Errorf("the session cut short reads %+v", cut)
	}
}

// TestTheTalkKeyIsWrittenForTheSessionAnAgentListensIn checks TalkKey: a
// press is written into the running session's events once an agent
// listens in it, as a start or a stop, and does nothing before that or
// with no session running.
func TestTheTalkKeyIsWrittenForTheSessionAnAgentListensIn(t *testing.T) {
	step := make(chan struct{})
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		step <- struct{}{}
		<-step
		s.Listen(func(words string) string { return words })
		step <- struct{}{}
		<-step
		return protocol.OutcomeDone, "heard"
	})
	if c.TalkKey(true) {
		t.Error("the key did something with no session running")
	}
	c.Start(sent("s1"))
	<-step
	if c.TalkKey(true) {
		t.Error("the key did something before an agent listened")
	}
	step <- struct{}{}
	<-step
	if !c.TalkKey(true) || !c.TalkKey(false) {
		t.Error("the key did nothing in a session an agent listens in")
	}
	step <- struct{}{}
	var pressed []string
	for _, e := range ended(t, c, "s1") {
		if e.Kind == protocol.KindTalkKey {
			pressed = append(pressed, e.Text)
		}
	}
	if !slices.Equal(pressed, []string{"start", "stop"}) {
		t.Errorf("the events hold the presses %q", pressed)
	}
}

// TestAClipIsKeptForAnAgentThatTakesClips checks a message said as a clip:
// an agent that reads typed words alone refuses it; one that takes clips
// is given it once, as it was said, with a note in its place among the
// person's words, and the session's events say only that the person
// spoke.
func TestAClipIsKeptForAnAgentThatTakesClips(t *testing.T) {
	step := make(chan struct{})
	var got, again [][]byte
	var told []string
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		s.Listen(func(words string) string { return words })
		step <- struct{}{}
		<-step
		s.TakeClips()
		step <- struct{}{}
		<-step
		got, told, again = s.Clips(), s.Told(), s.Clips()
		return protocol.OutcomeDone, "heard"
	})
	c.Start(sent("s1"))
	said := protocol.Steer{Action: protocol.SteerMessage, Clip: []byte{1, 2, 3, 4}}
	<-step
	if err := c.Steer("s1", said); !errors.Is(err, ErrNoClips) {
		t.Errorf("an agent that takes no clips was given one: %v", err)
	}
	step <- struct{}{}
	<-step
	if err := c.Steer("s1", said); err != nil {
		t.Fatal(err)
	}
	step <- struct{}{}
	events := ended(t, c, "s1")
	if len(got) != 1 || !bytes.Equal(got[0], said.Clip) || again != nil {
		t.Errorf("the agent was given the clips %v, then %v", got, again)
	}
	if len(told) != 1 || !strings.Contains(told[0], "The person spoke") {
		t.Errorf("the agent read %q in the clip's place", told)
	}
	var shown []string
	for _, e := range events {
		if e.Kind == protocol.KindPersonMessage {
			shown = append(shown, e.Text)
		}
	}
	if !slices.Equal(shown, []string{"Spoke to the agent."}) {
		t.Errorf("the events say the person told it %q", shown)
	}
}

// TestAPersonSteersTheRunningSession checks that a paused session waits at
// its next step, writing when it paused and resumed; that a skip of a row
// asked meanwhile is handed to the step once, with its row; that an action it does not
// know is refused; and that an ended session takes no steering.
func TestAPersonSteersTheRunningSession(t *testing.T) {
	ready := make(chan struct{})
	skips := make(chan int, 2)
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		<-ready
		for range 2 {
			skip, err := s.Before(ctx, "pick")
			if err != nil {
				return protocol.OutcomeFailed, err.Error()
			}
			skips <- skip
		}
		return protocol.OutcomeDone, "every row done"
	})
	c.Start(sent("s1"))
	if err := c.Steer("s1", protocol.Steer{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	close(ready)
	l, _ := c.Log("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for events, _, _ := l.After(0); !slices.Contains(kinds(events), protocol.KindSessionPaused) && ctx.Err() == nil; events, _, _ = l.After(0) {
		l.Wait(ctx, int64(len(events)))
	}
	if err := c.Steer("s1", protocol.Steer{Action: "fly"}); err == nil {
		t.Error("an action it does not know was taken")
	}
	for _, st := range []protocol.Steer{{Action: "skip_row", Row: 2}, {Action: "resume"}} {
		if err := c.Steer("s1", st); err != nil {
			t.Fatal(err)
		}
	}
	events := ended(t, c, "s1")
	if first, second := <-skips, <-skips; first != 2 || second != 0 {
		t.Errorf("the skips handed over: %v, %v", first, second)
	}
	want := []string{protocol.KindSessionStarted, protocol.KindSessionPaused, protocol.KindSessionResumed, protocol.KindSessionEnded}
	if !slices.Equal(kinds(events), want) {
		t.Errorf("events %v, want %v", kinds(events), want)
	}
	if err := c.Steer("s1", protocol.Steer{Action: "pause"}); !errors.Is(err, ErrEnded) {
		t.Errorf("an ended session steered: %v", err)
	}
}

// TestASessionPausesBeforeTheStepsNamedAndPlaysOneAtATime checks that a
// session told the steps to pause at pauses before each, saying which;
// that a step asked of it plays that one step and pauses before the next;
// and that a resume plays on, never pausing again before a step named
// that it has paused before already, as the same step of the next row.
func TestASessionPausesBeforeTheStepsNamedAndPlaysOneAtATime(t *testing.T) {
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		for _, step := range []string{"a", "b", "c", "d", "b"} {
			if _, err := s.Before(ctx, step); err != nil {
				return protocol.OutcomeFailed, err.Error()
			}
			s.Emit(protocol.Event{Kind: protocol.KindStepStarted, Step: step})
		}
		return protocol.OutcomeDone, "every step done"
	})
	s := sent("s1")
	s.PauseAt = []string{"b"}
	c.Start(s)
	l, _ := c.Log("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// pausedAt waits for the session's pause number n, and gives the step
	// it paused before.
	pausedAt := func(n int) string {
		t.Helper()
		for {
			events, _, _ := l.After(0)
			seen := 0
			for _, e := range events {
				if e.Kind == protocol.KindSessionPaused {
					if seen++; seen == n {
						return e.Step
					}
				}
			}
			if ctx.Err() != nil {
				t.Fatalf("pause %d never came: %v", n, kinds(events))
			}
			l.Wait(ctx, int64(len(events)))
		}
	}
	if at := pausedAt(1); at != "b" {
		t.Errorf("first paused before %q, want b", at)
	}
	if err := c.Steer("s1", protocol.Steer{Action: "step"}); err != nil {
		t.Fatal(err)
	}
	if at := pausedAt(2); at != "c" {
		t.Errorf("after one step, paused before %q, want c", at)
	}
	if err := c.Steer("s1", protocol.Steer{Action: "resume"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range ended(t, c, "s1") {
		got = append(got, strings.TrimSpace(e.Kind+" "+e.Step))
	}
	want := []string{"session_started", "step_started a", "session_paused b", "session_resumed", "step_started b",
		"session_paused c", "session_resumed", "step_started c", "step_started d", "step_started b", "session_ended"}
	if !slices.Equal(got, want) {
		t.Errorf("events:\n%v\nwant:\n%v", got, want)
	}
}

// TestAPersonsMessageWaitsForTheAgent checks that a person's message to a
// session an agent listens to is written as an event and given to the agent
// once, in order, its sealed values hidden in both; and that a session no
// agent listens to refuses one.
func TestAPersonsMessageWaitsForTheAgent(t *testing.T) {
	told := make(chan []string, 2)
	release := make(chan struct{})
	listening := make(chan struct{}, 1)
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		s.Listen(func(text string) string { return strings.ReplaceAll(text, "4412-9", "⟪erp-pin⟫") })
		listening <- struct{}{}
		<-release
		told <- s.Told()
		told <- s.Told()
		return protocol.OutcomeDone, ""
	})
	c.Start(sent("s1"))
	<-listening
	for _, words := range []string{"Use the Downtown branch.", "Then save with 4412-9."} {
		if err := c.Steer("s1", protocol.Steer{Action: protocol.SteerMessage, Text: words}); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	events := ended(t, c, "s1")
	if first, second := <-told, <-told; !slices.Equal(first, []string{"Use the Downtown branch.", "Then save with ⟪erp-pin⟫."}) || len(second) != 0 {
		t.Errorf("the agent was told %q, then %q", first, second)
	}
	want := []string{protocol.KindSessionStarted, protocol.KindPersonMessage, protocol.KindPersonMessage, protocol.KindSessionEnded}
	if !slices.Equal(kinds(events), want) || events[1].Text != "Use the Downtown branch." || strings.Contains(events[2].Text, "4412-9") {
		t.Errorf("events %+v", events)
	}
	none, _ := open(t, untilStopped)
	noAgent := sent("s2")
	noAgent.Agent = protocol.Agent{}
	none.Start(noAgent)
	if err := none.Steer("s2", protocol.Steer{Action: protocol.SteerMessage, Text: "Hello?"}); !errors.Is(err, ErrNoAgent) {
		t.Errorf("a message to a session with no agent: %v", err)
	}
	none.Stop("s2")
}

// TestTheAgentWaitsForThePersonsNextMessage checks that Next gives what a
// person told the agent, once, whether told while it waits or before it
// asked; that it waits rather than give nothing; and that a stop ends the
// wait.
func TestTheAgentWaitsForThePersonsNextMessage(t *testing.T) {
	heard := make(chan []string, 2)
	asking := make(chan struct{})
	release := make(chan struct{})
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		s.Listen(func(text string) string { return text })
		close(asking)
		told, err := s.Next(ctx)
		if err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
		heard <- told
		<-release // the second message is told before Next is asked
		if told, err = s.Next(ctx); err != nil {
			return protocol.OutcomeFailed, err.Error()
		}
		heard <- told
		_, err = s.Next(ctx) // nothing more is told: it waits until the stop
		return protocol.OutcomeDone, fmt.Sprint(err)
	})
	c.Start(chat("s1"))
	<-asking
	c.Steer("s1", protocol.Steer{Action: protocol.SteerMessage, Text: "Open the bank app."})
	if got := <-heard; !slices.Equal(got, []string{"Open the bank app."}) {
		t.Errorf("first: %q", got)
	}
	c.Steer("s1", protocol.Steer{Action: protocol.SteerMessage, Text: "Now add Payroll USD."})
	close(release)
	if got := <-heard; !slices.Equal(got, []string{"Now add Payroll USD."}) {
		t.Errorf("second: %q", got)
	}
	c.Stop("s1")
	if events := ended(t, c, "s1"); events[len(events)-1].Outcome != protocol.OutcomeStopped {
		t.Errorf("a stop while it waited: %+v", events[len(events)-1])
	}
}

// TestAChatTakesMessagesAndAStopOfItsTask checks that a chat, which has no
// steps or rows, refuses a pause, a resume and a leave of a row; takes a
// message, and a stop of its task, which its agent reads once, and drops
// when the stop came while it waited; and that a workflow's session, whose
// Stop ends it, refuses a stop of a task.
func TestAChatTakesMessagesAndAStopOfItsTask(t *testing.T) {
	stops := make(chan [2]bool, 1)
	release := make(chan struct{})
	listening := make(chan struct{})
	c, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		s.Listen(func(text string) string { return text })
		close(listening)
		<-release
		stops <- [2]bool{s.StopAsked(), s.StopAsked()}
		return protocol.OutcomeDone, ""
	})
	c.Start(chat("s1"))
	<-listening
	for _, st := range []protocol.Steer{{Action: protocol.SteerPause}, {Action: protocol.SteerResume}, {Action: protocol.SteerSkipRow, Row: 1}} {
		if err := c.Steer("s1", st); !errors.Is(err, ErrNoAction) {
			t.Errorf("%s: %v", st.Action, err)
		}
	}
	if err := c.Steer("s1", protocol.Steer{Action: protocol.SteerMessage, Text: "Open the bank app."}); err != nil {
		t.Errorf("a message: %v", err)
	}
	if err := c.Steer("s1", protocol.Steer{Action: protocol.SteerStopTask}); err != nil {
		t.Errorf("a stop of its task: %v", err)
	}
	close(release)
	if got := <-stops; got != [2]bool{true, false} {
		t.Errorf("the agent read the stop as %v, want once", got)
	}
	ended(t, c, "s1")

	// A stop asked while the agent waits is of no task: it is dropped as the
	// next task is given.
	waiting := make(chan struct{})
	afterNext := make(chan bool, 1)
	n, _ := open(t, func(ctx context.Context, s *Session) (string, string) {
		s.Listen(func(text string) string { return text })
		close(waiting)
		s.Next(ctx)
		afterNext <- s.StopAsked()
		return protocol.OutcomeDone, ""
	})
	n.Start(chat("s3"))
	<-waiting
	for _, st := range []protocol.Steer{{Action: protocol.SteerStopTask}, {Action: protocol.SteerMessage, Text: "Now add Payroll USD."}} {
		if err := n.Steer("s3", st); err != nil {
			t.Fatalf("%s: %v", st.Action, err)
		}
	}
	if <-afterNext {
		t.Error("a stop asked while the agent waited stopped its next task")
	}
	ended(t, n, "s3")

	w, _ := open(t, untilStopped)
	w.Start(sent("s2"))
	if err := w.Steer("s2", protocol.Steer{Action: protocol.SteerStopTask}); !errors.Is(err, ErrNoAction) {
		t.Errorf("a workflow's session took a stop of a task: %v", err)
	}
	w.Stop("s2")
}

// chat is a chat as the Console could send it, with id: an instruction and
// an agent, no workflow.
func chat(id string) protocol.Session {
	return protocol.Session{Version: protocol.Version, ID: id, Agent: protocol.Agent{Model: "openai:gpt-5.5", Version: "3"}, Instruction: "Open the bank app."}
}
