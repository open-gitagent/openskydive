// Handing a step to the agent: which steps go, the step in words, and the
// runner's own check of what the agent did.

package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// handOver gives step s to the agent when err, why the runner could not
// play it, is one the agent could put right on the screen: a target that
// is not there, a set that did not take, or a click the driver says did
// not reach its element (one that landed on something over it). It checks
// the step itself once the agent says it did it. Any other error, or no
// agent, is the step's own as it is: a check that does not hold, several
// elements alike, a call the guard refused, a stop.
func (p *player) handOver(ctx context.Context, s *workflows.Step, v *scope, err error) error {
	var m *miss
	var u *untaken
	var te *toolError
	why := ""
	switch {
	case p.agent == nil || ctx.Err() != nil:
		return err
	case errors.As(err, &m) && m.lost:
		why = m.why
	case errors.As(err, &u):
		why = u.why
	case errors.As(err, &te) && te.notReached:
		why = te.Error()
	default:
		return err
	}
	// A step that cannot be put in words, as one whose value does not
	// fill, stays the runner's own failure.
	task, terr := p.task(s, v, why)
	if terr != nil {
		return err
	}
	target, terr := v.stepTarget(s)
	if terr != nil {
		return err
	}
	value := ""
	if s.Set != nil {
		if value, terr = v.values.Fill(s.Set.Value); terr != nil {
			return err
		}
	}
	if werr := p.event(protocol.Event{Kind: protocol.KindStepHanded, Row: v.row, Step: s.ID,
		Text: "The step goes to the agent: " + why}); werr != nil {
		return werr
	}
	// The task leaves the computer in the guard's form, as the runner's
	// own texts are compared: a value the guard holds, found on the screen
	// among them, as its reference.
	//
	// The agent acts through calls of its own, in whichever window it
	// finds, so the window the runner last acted in is forgotten, as after
	// an open step: among windows alike, the front one, where the agent
	// left the screen, is taken next.
	//
	// The step's own value is scrubbed after the task, so a value the
	// task's scrub found, as an account number, is its reference in both.
	p.lastWindow = 0
	text := p.d.Scrub(task)
	taken, aerr := p.agent.Take(ctx, Task{Row: v.row, Step: s.ID, Text: text, Target: target, Value: p.d.Scrub(value)})
	var back error
	said := "The agent says it did the step; the runner checks it."
	switch {
	case aerr != nil:
		back = fmt.Errorf("the agent could not take the step: %w", aerr)
		said = back.Error()
	case taken.Person:
		back = &needsPerson{taken.Why}
		said = "The agent says a person must decide: " + taken.Why
	case !taken.Done:
		back = fmt.Errorf("the agent could not do the step: %s", taken.Why)
		said = "The agent says it could not do the step: " + taken.Why
	}
	if werr := p.event(protocol.Event{Kind: protocol.KindMessage, Row: v.row, Step: s.ID, Text: said}); werr != nil {
		return werr
	}
	if back != nil {
		return back
	}
	if cerr := p.confirm(ctx, s, v, taken.Did); cerr != nil {
		return fmt.Errorf("the agent says it did the step, but %w", cerr)
	}
	if len(taken.Did) > 0 {
		// Checked: what the agent did is a fix a person may make the
		// workflow's.
		if werr := p.event(protocol.Event{Kind: protocol.KindAgentDid, Row: v.row, Step: s.ID, Did: taken.Did}); werr != nil {
			return werr
		}
	}
	return nil
}

// confirm checks a step the agent says it did, as the step itself would
// have: a set's field holds its value, a sealed one by its reference, as
// the guard scrubs a read, or, in a password field, whose value is never
// read, as one the agent's own fill gave it (did, what the agent did); a
// click's or press's after checks hold, a find finds its target (and
// keeps its value), a wait_for's target shows or is gone.
//
// When the window of a step that acts is still not there, the agent did
// the step in another, such as one titled otherwise: its checks are then
// read in the front window, where it acted. A find or a wait_for acts on
// nothing, so what it looks for must show in its own window.
func (p *player) confirm(ctx context.Context, s *workflows.Step, v *scope, did []protocol.Captured) error {
	target, err := v.stepTarget(s)
	if err != nil {
		return err
	}
	acts := s.Set != nil || s.Click != nil || s.Press != nil
	if acts && (target.Role != "" || target.Name != "") {
		// One read: the agent is done, so the screen will not change. A
		// screen that cannot be read now is checked in the front window,
		// where the checks read it again.
		ws, err := p.windows(ctx)
		if err == nil {
			_, err = p.findWindow(ctx, ws, target)
		}
		if err != nil {
			target.Window, target.App = "", ""
		}
	}
	switch {
	case s.Set != nil && s.Set.By == workflows.ByPath:
		return p.after(ctx, s, target, v)
	case s.Set != nil:
		value, err := v.values.Fill(s.Set.Value)
		if err != nil {
			return err
		}
		return p.look(ctx, func(ws []window) error {
			at, err := p.check(ctx, ws, workflows.Check{Target: target})
			switch {
			case err != nil:
				return err
			case strings.Contains(value, "⟪") && slices.Contains(at.el.States, "protected"):
				// A password field's value is never read: the agent's own
				// fill of the sealed value is what shows it was typed.
				if !slices.ContainsFunc(did, func(c protocol.Captured) bool {
					return c.Kind == protocol.CapturedSet && p.d.Scrub(c.Value) == p.d.Scrub(value)
				}) {
					return fmt.Errorf("%s is a password field the agent did not fill with %s", describe(at), p.d.Scrub(value))
				}
				return nil
			}
			if boxRoles[at.el.Role] {
				// A box holds no value: it is ticked, or not.
				on := value == "checked"
				_, err = p.check(ctx, ws, workflows.Check{Target: target, Checked: &on})
				return err
			}
			_, err = p.check(ctx, ws, workflows.Check{Target: target, Value: &value})
			return err
		})
	case s.Click != nil, s.Press != nil:
		return p.after(ctx, s, target, v)
	case s.Find != nil:
		f := *s.Find
		f.Target = target
		return p.find(ctx, &f, v)
	case s.WaitFor != nil:
		w := *s
		w.WaitFor = &workflows.WaitFor{Target: target, Gone: s.WaitFor.Gone}
		return p.waitFor(ctx, &w, v)
	case s.Hover != nil:
		return nil // pointing changes nothing the runner can read
	}
	return errors.New("an open step has no target to check")
}

// task is step s in words for the agent: its action and guide, what it
// does, its checks, and why the runner could not do it. Values are filled
// in, a sealed one as its reference, which the guard swaps for the value
// as the agent types it.
func (p *player) task(s *workflows.Step, v *scope, why string) (string, error) {
	target, err := v.stepTarget(s)
	if err != nil {
		return "", err
	}
	does, err := v.does(s, target)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Step %s of a workflow: %s\n", s.ID, s.Action)
	if s.Guide != "" {
		b.WriteString(s.Guide + "\n")
	}
	fmt.Fprintf(&b, "What it does: %s.\n", does)
	for _, c := range []struct {
		lead   string
		checks []workflows.Check
	}{{"Before acting, check that", s.Expect}, {"Afterwards the screen shows", s.After}} {
		if len(c.checks) == 0 {
			continue
		}
		checks, err := v.checks(c.checks, target)
		if err != nil {
			return "", err
		}
		words := make([]string, len(checks))
		for i, ch := range checks {
			words[i] = checkWords(ch, target)
		}
		fmt.Fprintf(&b, "%s: %s.\n", c.lead, strings.Join(words, "; "))
	}
	fmt.Fprintf(&b, "The workflow could not do it: %s.\n", why)
	before, after := p.w.Around(s.ID, aroundSteps)
	for _, part := range []struct {
		lead  string
		steps []workflows.Step
	}{{"Recorded before it, already played", before}, {"Still to come, the workflow plays them itself", after}} {
		if len(part.steps) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s:\n", part.lead)
		for _, o := range part.steps {
			fmt.Fprintf(&b, "- %s: %s\n", o.ID, o.Action)
		}
	}
	return b.String(), nil
}

// aroundSteps is how many of the recorded steps before and after a step
// the agent is given with it.
const aroundSteps = 6

// stepTarget is what step s acts on or looks for, its values filled in.
// An open step has none: it names an app, so its target is never lost.
func (v *scope) stepTarget(s *workflows.Step) (workflows.Target, error) {
	return v.target(targetOf(s))
}

// targetOf is what step s acts on or looks for, as the file writes it; the
// zero Target for a step that names none, as an open or a block.
func targetOf(s *workflows.Step) workflows.Target {
	switch {
	case s.Set != nil:
		return s.Set.Target
	case s.Click != nil:
		return s.Click.Target
	case s.Press != nil:
		return s.Press.Target
	case s.Find != nil:
		return s.Find.Target
	case s.WaitFor != nil:
		return s.WaitFor.Target
	case s.Hover != nil:
		return *s.Hover
	}
	return workflows.Target{}
}

// does says what step s does to target, its values filled in.
func (v *scope) does(s *workflows.Step, target workflows.Target) (string, error) {
	what := targetWords(target)
	switch {
	case s.Set != nil:
		value, err := v.values.Fill(s.Set.Value)
		switch {
		case err != nil:
			return "", err
		case s.Set.By == workflows.ByKeys:
			return fmt.Sprintf("type %s into the %s", strconv.Quote(value), what), nil
		case s.Set.By == workflows.ByPath:
			return fmt.Sprintf("put the path %s in the %s", strconv.Quote(value), what), nil
		case boxRoles[target.Role]:
			return fmt.Sprintf("make the %s %s, leaving it as it is when it is so already", what, value), nil
		}
		return fmt.Sprintf("put %s in the %s", strconv.Quote(value), what), nil
	case s.Click != nil:
		return clickWords(s.Click) + " the " + what, nil
	case s.Press != nil:
		return fmt.Sprintf("press %s in the %s", s.Press.Keys, what), nil
	case s.Find != nil:
		return "find the " + what + " and read its value", nil
	case s.WaitFor != nil && s.WaitFor.Gone:
		return "wait until the " + what + " is gone", nil
	case s.WaitFor != nil:
		return "wait until the " + what + " shows", nil
	case s.Hover != nil:
		return "point the pointer at the " + what + " and leave it there", nil
	}
	return "", errors.New("an open step has no target to put in words")
}

// clickWords is how a click clicks: "click", "double-click", "right-click".
func clickWords(c *workflows.Click) string {
	how := "click"
	if c.Count == 2 {
		how = "double-click"
	}
	if c.Button != "" && c.Button != "left" {
		how = c.Button + "-" + how
	}
	return how
}

// targetWords names a target as a person would: `button "Save" in a row
// showing "Harbor" in the window "Report"`.
func targetWords(t workflows.Target) string {
	s := t.Role
	if s == "" {
		s = "element"
	}
	if t.Name != "" {
		s += " " + strconv.Quote(t.Name)
	}
	if len(t.Row) > 0 {
		s += " in a row showing " + quoted(t.Row)
	}
	if t.Nth > 0 {
		s += fmt.Sprintf(" (number %d of those)", t.Nth)
	}
	for _, c := range slices.Backward(t.In) {
		s += " in the " + strings.TrimSpace(c.Role+" "+quoteIf(c.Name))
	}
	switch {
	case t.Window != "":
		s += " in the window " + strconv.Quote(t.Window)
	case t.App != "":
		s += " of the app " + strconv.Quote(t.App)
	}
	return s
}

// checkWords says what check c wants: `the text "Status" holds "Saved"`.
// It leaves out the window when it is the step's own, in target.
func checkWords(c workflows.Check, target workflows.Target) string {
	t := c.Target
	if t.Window == target.Window && t.App == target.App {
		t.Window, t.App = "", ""
	}
	s := "the " + targetWords(t)
	switch {
	case c.Value != nil:
		return s + " holds " + strconv.Quote(*c.Value)
	case c.Checked != nil && *c.Checked:
		return s + " is checked"
	case c.Checked != nil:
		return s + " is not checked"
	}
	return s + " shows"
}
