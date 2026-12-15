// Playing a workflow: its steps in order, a for_each once for each row,
// each step's events, and how the session ends.

// Package runner plays a workflow's steps on the driver. For each step it
// finds the window and the element a person would, by what they show, acts
// on it through the driver's tools, and checks what must hold before and
// after. It writes a step's events as it goes, plays a for_each once for
// each row, and ends the session done, failed or stopped.
package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// Driver is what the runner sends its tool calls to: the guard in front of
// Comm Head's driver, or a pretend driver in tests.
//
// A result comes back as the guard lets it leave the computer: each value
// the guard holds, sealed or found on the screen, as its reference. What the
// runner sends goes as it is, and the guard puts a value in place of each
// reference on the way out. So the runner compares a text of its own with
// what a read gave only once Scrub has put its text in that same form, and
// only after that read, as the guard finds some values, such as the value
// of a field labelled Sort Code, only as it reads them.
type Driver interface {
	Call(ctx context.Context, tool string, args any) (json.RawMessage, error)
	// Scrub returns text as a result would show it: each value the guard
	// holds, shown by the value or by any reference to it, as one
	// reference.
	Scrub(text string) string
}

var (
	// ErrNotSent is the error of a call that never reached the driver: none
	// was running before the call's context ended, Comm Head stopped it, or
	// the context had ended already. Nothing of it ran. Comm Head's driver
	// has already waited for a driver and sent the call again while it
	// could, so the runner fails the step rather than send it once more.
	ErrNotSent = errors.New("the call never reached the driver")

	// ErrDriverStopped is the error of a call the driver had but did not
	// answer before it stopped: what the call asked for may or may not
	// have happened.
	ErrDriverStopped = errors.New("the driver stopped before it answered")
)

const (
	// defaultMaxSteps and defaultMaxMinutes bound a session whose workflow
	// leaves its limits out.
	defaultMaxSteps   = 10000
	defaultMaxMinutes = 120
	// afterTimeout is how long a step's after checks are waited for, and
	// waitTimeout how long a wait_for waits, when the step gives no
	// timeout.
	afterTimeout = 10 * time.Second
	waitTimeout  = 30 * time.Second
	// showsTimeout is how long an if on the screen looks for its element
	// when the step gives no timeout: a page shows what it loaded a moment
	// after, and every row that does not show it waits this long.
	showsTimeout = 3 * time.Second
	// seenLines is the most lines of the front window a failed step keeps,
	// and seenTimeout how long reading them may take.
	seenLines   = 80
	seenTimeout = 5 * time.Second
	// rereads is how many more times a step reads the screen, a pause
	// apart, while what it looks for is not there yet: a page still
	// loading shows it a moment later. A read changes nothing, so it is
	// tried again; an action never is.
	rereads = 5
)

// Agent is what the runner hands a step to when the step's target is not on
// the screen: the session's agent, through gitagent, or a pretend one in
// tests.
type Agent interface {
	// Take asks the agent to do the one step t puts in words, and says
	// whether it did.
	Take(ctx context.Context, t Task) (Taken, error)
}

// Task is a step handed to the agent: the row it plays for (0 outside a
// for_each), its id, the step in words, as the guard lets text leave the
// computer, and its target, its values filled in: the one element Comm
// Head's guard lets the agent's action finish or submit on. Value is a
// set's own value, filled in and in the guard's form as Text gives it, ""
// for a step with none: the guard lets the agent type only the sealed
// values its references name.
type Task struct {
	Row    int
	Step   string
	Text   string
	Target workflows.Target
	Value  string
}

// Taken is what the agent says of a step it was handed: done, or not and
// why, in its words. Person is a step only a person can decide, such as
// which of two rows alike to pick: Why is then the agent's question.
type Taken struct {
	Done   bool
	Person bool
	Why    string
	// Did are the actions the agent made, in order, each as a recording
	// keeps one: what it did to get the screen ready, then the step.
	Did []protocol.Captured
}

// Steering is how a person steers a session while it plays. The runner asks
// it before each step, with the step's id: it waits while the session is
// paused, as a person paused it or as it pauses before that step, and
// gives the row the person asked to leave, from 1, or 0.
type Steering interface {
	Before(ctx context.Context, step string) (skipRow int, err error)
}

// errRowLeft is a row a person told the session to leave: it ends skipped,
// failing nothing, and the next row plays.
var errRowLeft = errors.New("a person left the row")

// needsPerson is a step the agent says only a person can decide; why is
// its question. Its row waits for the person, failing nothing, and the
// next row plays.
type needsPerson struct{ why string }

// Error says a person must decide, and what.
func (e *needsPerson) Error() string { return "a person must decide: " + e.why }

// Play plays workflow w, with the inputs and rows b binds to it, on d, and
// writes each step's events through emit. It starts at the step from
// names, unless that is "": the steps before it are left out, with no
// event, for a person trying one part of a workflow again on a screen
// they brought to that point. The first row then begins there and the
// rows after it play whole; a start inside an if plays its branch from
// there, whatever the screen shows. A step whose target is not on
// the screen goes to agent a, unless a is nil; a person steers through st,
// unless it is nil. It returns how the session ended, as a protocol
// outcome, and why in words: done when every step and row is, or was left
// by a person; needs_person when a row, or a step outside the rows, waits
// for a person's answer; failed when a step fails, a row fails, or a limit
// is reached; stopped when ctx ends.
func Play(ctx context.Context, d Driver, a Agent, w *workflows.Workflow, b *workflows.Bound, from string, emit func(protocol.Event) (protocol.Event, error), st Steering) (outcome, why string) {
	return play(ctx, d, a, w, b, from, emit, st, realTiming)
}

// timing is how long the runner waits. Tests make it short.
type timing struct {
	pause  time.Duration // between two reads of the screen
	minute time.Duration // one minute of limits.max_minutes
	load   time.Duration // how long an open waits for its page to load
}

// realTiming is the timing sessions play with.
var realTiming = timing{pause: time.Second, minute: time.Minute, load: waitTimeout}

// play is Play with the waits of tm.
func play(ctx context.Context, d Driver, a Agent, w *workflows.Workflow, b *workflows.Bound, from string, emit func(protocol.Event) (protocol.Event, error), st Steering, tm timing) (string, string) {
	if from != "" && !workflows.HasStep(w.Steps, from) {
		return protocol.OutcomeFailed, fmt.Sprintf("the workflow has no step %q to start at", from)
	}
	minutes := cmp.Or(w.Limits.MaxMinutes, defaultMaxMinutes)
	p := &player{d: d, agent: a, steer: st, w: w, rows: b.Rows, from: from, emit: emit, pause: tm.pause, load: tm.load,
		maxSteps: cmp.Or(w.Limits.MaxSteps, defaultMaxSteps),
		overTime: fmt.Errorf("the session ran past limits.max_minutes (%d)", minutes)}
	ctx, cancel := context.WithTimeoutCause(ctx, time.Duration(minutes)*tm.minute, p.overTime)
	defer cancel()
	err := p.walk(ctx, w.Steps, &scope{values: workflows.Values{Inputs: b.Inputs, Captured: map[string]string{}}})
	var e *end
	var np *needsPerson
	waiting := ""
	if p.waitingRows > 0 {
		waiting = fmt.Sprintf(", %d waiting for a person", p.waitingRows)
	}
	switch {
	case errors.As(err, &e):
		return e.outcome, err.Error()
	case errors.As(err, &np):
		return protocol.OutcomeNeedsPerson, np.why
	case err != nil:
		return protocol.OutcomeFailed, err.Error()
	case p.failedRows > 0:
		return protocol.OutcomeFailed, fmt.Sprintf("%d of %d rows failed", p.failedRows, len(p.rows)) + waiting
	case p.waitingRows > 0:
		done := len(p.rows) - p.leftRows - p.waitingRows
		left := ""
		if p.leftRows > 0 {
			left = fmt.Sprintf(", %d left by a person", p.leftRows)
		}
		return protocol.OutcomeNeedsPerson, fmt.Sprintf("%d of %d rows done", done, len(p.rows)) + left + waiting
	case p.leftRows > 0:
		return protocol.OutcomeDone, fmt.Sprintf("%d of %d rows done, %d left by a person", len(p.rows)-p.leftRows, len(p.rows), p.leftRows)
	case len(p.rows) > 0:
		return protocol.OutcomeDone, "every row done"
	}
	return protocol.OutcomeDone, "every step done"
}

// player is one play of a workflow.
type player struct {
	d     Driver
	agent Agent    // nil when the session has none
	steer Steering // nil when nobody steers it
	w     *workflows.Workflow
	rows  []map[string]string
	// from is the step the play starts at, "" once it is reached, and
	// when the play starts at the first.
	from  string
	emit  func(protocol.Event) (protocol.Event, error)
	pause time.Duration // between two reads of the screen
	load  time.Duration // how long an open waits for its page to load

	maxSteps   int
	overTime   error // the cause of the session's context ending at its limit in minutes
	played     int   // the steps started so far
	lastWindow int64 // the window the last action was in; 0 before any
	// before are the windows open as the session started, nil until they
	// are listed: a step takes one only when no window made since matches.
	before map[int64]bool
	// made are the apps an open step made a window of its own in, as a
	// browser's new window: a window of theirs open before the session is
	// never played in, as it shows a page from before, not the one opened.
	made map[string]bool
	// windowOf is the window each open step made of its own, by the step;
	// restarting says a row's restart plays the opens, which load their
	// pages into that window again while it is listed, rather than open a
	// window for every row.
	windowOf   map[*workflows.Open]int64
	restarting bool
	// told are the windows open before the session that a step has played
	// in and said so; note is what the step playing now says of that.
	told map[int64]bool
	note string
	// next is the window text the step after the one playing looks for.
	next string
	// found is the other way the step playing found its element by, one
	// of protocol's Way words; "" when its role and name found it.
	found string
	// opener is the step just played when it was a click that opens what
	// the next step may act in, as a combo box's list or a date field's
	// calendar; nil otherwise.
	opener *workflows.Step
	// openedBy is, while a step plays, the opener just before it; nil
	// when there was none.
	openedBy *workflows.Step
	// lookFor is how long the step playing looks for its element, its own
	// timeout; 0 for the usual few reads.
	lookFor time.Duration
	// opened is whether the step just played was an open, whose app or
	// page may take seconds to show what the next step acts on.
	opened bool
	// acted is whether an action has been sent in the session yet.
	acted bool
	// readOnly is a player that only looks, as the target check's: it
	// brings no tab to the front.
	readOnly    bool
	failedRows  int
	leftRows    int // the rows a person told the session to leave
	waitingRows int // the rows parked for a person's answer
}

// scope is what a step's expressions read, and the row the step plays for,
// from 1; 0 outside a for_each.
type scope struct {
	values workflows.Values
	row    int
	// sets are the set steps played so far for this row, or outside the
	// rows, so a submit whose check finds a field changed since may put it
	// again.
	sets []*workflows.Step
}

// end is an error that ends the session at once, whatever the workflow's
// on_step_failure says: a stop, a limit reached, an action whose answer
// never came, an event that could not be written.
type end struct {
	outcome string
	why     string
}

// Error is why the session ends.
func (e *end) Error() string { return e.why }

// stepError is a step that failed, named by its id, as it ends its row or
// the session.
type stepError struct {
	id  string
	err error
}

// Error says which step failed and why.
func (e *stepError) Error() string { return "step " + e.id + ": " + e.err.Error() }

// Unwrap gives why the step failed, so an end stays an end.
func (e *stepError) Unwrap() error { return e.err }

// walk plays steps in order, stopping at the first that fails. While the
// step the play starts at is not reached, a step that neither is it nor
// holds it is left out.
func (p *player) walk(ctx context.Context, steps []workflows.Step, v *scope) error {
	for i := range steps {
		if p.from != "" {
			if !workflows.HasStep(steps[i:i+1], p.from) {
				continue
			}
			if steps[i].ID == p.from {
				p.from = ""
			}
		}
		p.next = nextWindow(steps[i+1:])
		if err := p.step(ctx, &steps[i], v); err != nil {
			return err
		}
	}
	return nil
}

// nextWindow is the window text the first of steps that names one looks
// for, as the step after an open would find the window it opened: "" when
// the next is an if, whose branch is not known yet, or another open.
func nextWindow(steps []workflows.Step) string {
	if len(steps) == 0 {
		return ""
	}
	s := &steps[0]
	switch {
	case s.ForEach != nil:
		return nextWindow(s.ForEach.Steps)
	case s.If != nil, s.Open != nil:
		return ""
	}
	return targetOf(s).Window
}

// step plays one step between its step_started and its step_done, or its
// step_failed with why: every step that starts gets one of the two, but
// one a person's stop cut short, which failed nothing. An if is
// a step too, which fails when a step inside it does; so is a for_each,
// which fails with its first row that fails, except under skip, where it
// plays every row and is done, unless the session ends.
func (p *player) step(ctx context.Context, s *workflows.Step, v *scope) error {
	if err := p.ended(ctx); err != nil {
		return err
	}
	if err := p.steered(ctx, s, v); err != nil {
		return err
	}
	if p.played == p.maxSteps {
		return &end{protocol.OutcomeFailed, fmt.Sprintf("the session reached limits.max_steps (%d)", p.maxSteps)}
	}
	p.played++
	if err := p.event(protocol.Event{Kind: protocol.KindStepStarted, Row: v.row, Step: s.ID, Text: s.Action}); err != nil {
		return err
	}
	var err error
	switch {
	case s.ForEach != nil:
		p.opener = nil
		err = p.forEach(ctx, s.ForEach, v)
	case s.If != nil:
		p.opener = nil
		err = p.branch(ctx, s, v)
	default:
		// A step with a timeout of its own looks for its element that long,
		// as a page that shows it late, not only a few reads; so does the
		// step right after an open, as long as a wait, as a page still
		// loading (a chat site's box shows seconds after it opens).
		p.lookFor = 0
		switch {
		case s.Timeout != "" && s.WaitFor == nil:
			p.lookFor = timeout(s, 0)
		case p.opened && s.WaitFor == nil && s.Open == nil:
			p.lookFor = waitTimeout
		}
		defer func() { p.lookFor = 0 }()
		opener := p.opener
		p.opener, p.openedBy = nil, opener
		err = p.reopened(ctx, s, v, opener, p.retried(ctx, s, v))
		if err != nil {
			// The runner's own repairs first; what they leave, the agent
			// may put right.
			err = p.handOver(ctx, s, v, p.repaired(ctx, s, v, err))
		}
		if err == nil && s.Set != nil {
			v.sets = append(v.sets, s)
		}
		if err == nil && opens(s) {
			p.opener = s
		}
		p.opened = err == nil && s.Open != nil
	}
	if err == nil {
		done := protocol.Event{Kind: protocol.KindStepDone, Row: v.row, Step: s.ID, Text: p.note}
		if p.found != "" {
			// Found another way than the step names it by: a fix may name
			// it that way. It comes first, for a reader to find.
			done.Text = strings.TrimSuffix(protocol.FoundBy+p.found+"; "+p.note, "; ")
		}
		p.note, p.found = "", ""
		return p.event(done)
	}
	p.note, p.found = "", ""
	// Once the session's context has ended, why is the stop or the limit,
	// not the call it cut short.
	var inner *stepError
	if stop := p.ended(ctx); stop != nil && !errors.As(err, &inner) {
		err = stop
	}
	var e *end
	if errors.As(err, &e) && e.outcome == protocol.OutcomeStopped {
		// A person's stop fails nothing: the session and the row end
		// stopped, and no step is written as failed.
		if !errors.As(err, &inner) {
			err = &stepError{s.ID, err}
		}
		return err
	}
	failed := protocol.Event{Kind: protocol.KindStepFailed, Row: v.row, Step: s.ID, Text: err.Error()}
	if s.ForEach == nil && s.If == nil && !errors.As(err, &inner) && e == nil {
		failed.Seen = p.seen(ctx, s)
	}
	if werr := p.event(failed); werr != nil {
		return werr
	}
	if !errors.As(err, &inner) {
		err = &stepError{s.ID, err}
	}
	return err
}

// steered asks the person steering the session, if any, before step s:
// it waits while paused, and leaves the row playing when it is the one the
// person asked to leave, before the step starts. A skip of a row that has
// ended already, as it came while the row's last step played, is let go,
// so it never leaves the next. A for_each is not a step a person stops at:
// its rows' steps are. A pause that cannot be written ends the session, as
// any event that cannot be written does.
func (p *player) steered(ctx context.Context, s *workflows.Step, v *scope) error {
	if p.steer == nil || s.ForEach != nil {
		return nil
	}
	skip, err := p.steer.Before(ctx, s.ID)
	switch {
	case err != nil && p.ended(ctx) != nil:
		return p.ended(ctx)
	case err != nil:
		return &end{protocol.OutcomeFailed, "write the pause: " + err.Error()}
	case skip > 0 && skip == v.row:
		return errRowLeft
	}
	return nil
}

// forEach plays its steps once for each row, in order, and writes each
// row's row_done. A row whose step fails ends failed; under skip the next
// row plays, otherwise the session ends. A row whose step only a person
// can decide ends needs_person, with the question and the step it reached,
// and the next row plays: it waits for the person, holding up no other. A
// row's captured values are its own, so no row reads what an earlier one
// captured.
func (p *player) forEach(ctx context.Context, f *workflows.ForEach, v *scope) error {
	for i, row := range p.rows {
		in := &scope{values: workflows.Values{Inputs: v.values.Inputs, Row: row, Captured: maps.Clone(v.values.Captured)}, row: i + 1}
		p.opener = nil // a row opens nothing for the next
		err := p.walk(ctx, f.Steps, in)
		done := protocol.Event{Kind: protocol.KindRowDone, Row: in.row, Outcome: protocol.OutcomeDone}
		var e *end
		var np *needsPerson
		var at *stepError
		switch {
		case errors.Is(err, errRowLeft):
			done.Outcome, done.Text = protocol.OutcomeSkipped, errRowLeft.Error()
			p.leftRows++
			err = nil
		case errors.As(err, &np) && errors.As(err, &at):
			done.Outcome, done.Text, done.Step = protocol.OutcomeNeedsPerson, np.why, at.id
			p.waitingRows++
			err = nil
		case errors.As(err, &e):
			done.Outcome, done.Text = e.outcome, err.Error()
		case err != nil:
			done.Outcome, done.Text = protocol.OutcomeFailed, err.Error()
		}
		if werr := p.event(done); werr != nil {
			return werr
		}
		switch {
		case err == nil && done.Outcome == protocol.OutcomeDone && f.Restart != workflows.RestartEachRow:
			continue
		case err == nil:
		case e == nil && p.w.ErrorHandling.OnStepFailure == "skip":
			p.failedRows++
		default:
			return err
		}
		if i < len(p.rows)-1 {
			if err := p.restart(ctx, f, v, p.rows[i+1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// restart brings the app back to where a row starts, before the next:
// after a row that failed or a person left, and after every row when the
// for_each says restart: each_row, as a row that ends on another screen
// than it starts on needs. The next row would otherwise begin on the
// screen that row left, mid-form or in a popup: the open steps before the
// for_each among the workflow's own play again, as a recording's start
// page. A workflow with none plays nothing; one that fails is the next
// row's to find. Only a stop or a limit ends the session here.
func (p *player) restart(ctx context.Context, f *workflows.ForEach, v *scope, next map[string]string) error {
	for i, s := range p.w.Steps {
		if s.ForEach != f {
			continue
		}
		var e *end
		p.restarting = true
		for j := range p.w.Steps[:i] {
			if p.w.Steps[j].Open == nil {
				continue
			}
			if err := p.step(ctx, &p.w.Steps[j], v); errors.As(err, &e) {
				p.restarting = false
				return err
			}
		}
		p.restarting = false
		// Every row starting where the first did: the steps before the
		// rows that set the app up, as a sign-in, play again when the
		// start page does not show the row's first element, as an app
		// that signed out; an app that kept its session shows it, and
		// nothing more plays.
		row := &scope{values: workflows.Values{Inputs: v.values.Inputs, Row: next, Captured: v.values.Captured}}
		if f.Restart != workflows.RestartEachRow || p.ready(ctx, f.Steps, row) {
			return nil
		}
		for j := range p.w.Steps[:i] {
			if p.w.Steps[j].Open != nil {
				continue
			}
			if err := p.step(ctx, &p.w.Steps[j], v); errors.As(err, &e) {
				return err
			}
		}
		return nil
	}
	return nil
}

// ready reports whether the screen shows now, at one look, the element
// the first of steps acts on, with the values of v; false when it does
// not, or when that step names none.
func (p *player) ready(ctx context.Context, steps []workflows.Step, v *scope) bool {
	if len(steps) == 0 {
		return false
	}
	named := targetOf(&steps[0])
	if named.Role == "" && named.Name == "" {
		return false
	}
	t, err := v.target(named)
	if err != nil {
		return false
	}
	ws, err := p.windows(ctx)
	if err != nil {
		return false
	}
	_, err = p.locate(ctx, ws, t)
	return err == nil
}

// retried plays a leaf step, and while its target is not on the screen
// plays it again as its retry says, a pause apart: a popup slow to open
// shows a moment later. Only a target not found is tried again, as
// nothing was done then; a step that acted is never played twice.
func (p *player) retried(ctx context.Context, s *workflows.Step, v *scope) error {
	err := p.leaf(ctx, s, v)
	if s.Retry == nil {
		return err
	}
	every, _ := time.ParseDuration(s.Retry.Every) // checked when the workflow was read
	for range s.Retry.Times {
		var m *miss
		if !errors.As(err, &m) || !m.lost {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(every):
		}
		err = p.leaf(ctx, s, v)
	}
	return err
}

// openerRoles are the roles of an element a click on which opens a list
// or a calendar to pick in.
var openerRoles = map[string]bool{"combobox": true, "textbox": true, "searchbox": true, "spinbutton": true}

// opens reports whether step s is a click that may open what the next
// step acts in: a single left click on a combo box or a field.
func opens(s *workflows.Step) bool {
	c := s.Click
	return c != nil && openerRoles[c.Role] && c.Count <= 1 && (c.Button == "" || c.Button == "left")
}

// reopened gives step s one more look when err, how it played, is its
// target not on the screen and opener, the step just before it, clicked
// what opens it: a press that did not open a list the first time (a page
// still laying itself out, the focus elsewhere) is pressed once more,
// while the opener's element is still there, and the step played again.
// It is done once for a step, and only while its target is absent, so a
// list that did open is never closed by a second press. Any other err is
// as it was.
func (p *player) reopened(ctx context.Context, s *workflows.Step, v *scope, opener *workflows.Step, err error) error {
	var m *miss
	if opener == nil || !errors.As(err, &m) || !m.lost || ctx.Err() != nil {
		return err
	}
	t, terr := v.target(opener.Click.Target)
	if terr != nil {
		return err
	}
	ws, werr := p.windows(ctx)
	if werr != nil {
		return err
	}
	at, aerr := p.actionable(ctx, ws, t)
	if aerr != nil {
		return err
	}
	if cerr := p.act(ctx, at.win, "click_element", map[string]any{"element_token": at.el.Token}); cerr != nil {
		return cerr
	}
	return p.leaf(ctx, s, v)
}

// branch plays an if's then when its condition holds, and its else
// otherwise. A play that starts inside the if plays the branch that holds
// its first step, without judging the condition: the person chose it.
func (p *player) branch(ctx context.Context, s *workflows.Step, v *scope) error {
	f := s.If
	if p.from != "" {
		if workflows.HasStep(f.Then, p.from) {
			return p.walk(ctx, f.Then, v)
		}
		return p.walk(ctx, f.Else, v)
	}
	var holds bool
	var err error
	if f.Shows != nil {
		holds, err = p.shows(ctx, s, v)
	} else {
		holds, err = v.values.Holds(f.When)
	}
	switch {
	case err != nil:
		return err
	case holds:
		return p.walk(ctx, f.Then, v)
	}
	return p.walk(ctx, f.Else, v)
}

// event writes one event. An event that cannot be written ends the
// session: the record of a step must exist before the step acts.
func (p *player) event(e protocol.Event) error {
	if _, err := p.emit(e); err != nil {
		return &end{protocol.OutcomeFailed, fmt.Sprintf("write the %s event: %v", e.Kind, err)}
	}
	return nil
}

// ended is the end of the session once ctx has ended: failed when it ran
// out of minutes, stopped otherwise. It is nil while ctx runs.
func (p *player) ended(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	if cause := context.Cause(ctx); errors.Is(cause, p.overTime) {
		return &end{protocol.OutcomeFailed, cause.Error()}
	}
	return &end{protocol.OutcomeStopped, "stopped"}
}

// timeout is how long step s waits: its own timeout, or def.
func timeout(s *workflows.Step, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(s.Timeout); err == nil {
		return d
	}
	return def
}
