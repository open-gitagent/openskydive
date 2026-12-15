// The target check: each step's target looked for on the screen as it is,
// with nothing acted on.

package runner

import (
	"context"
	"errors"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// CheckTargets looks for the target of each step of workflow w on d's
// screen as it is, with the inputs and rows b binds to it, and says how
// each was found, in the workflow's order: by one element, by several, by
// none, or its window not open. It only reads, so it tells what a play
// would find on this screen now: a step whose target shows only once an
// earlier step has acted is found by none.
//
// A step in a for_each is looked for with the first row's values, and an
// if's own element and both its branches are. A step that names no
// target, such as an open, is left out. A target that names a value only
// a play gives is unknown.
//
// It returns an error when the screen's windows cannot be listed, or ctx
// ends.
func CheckTargets(ctx context.Context, d Driver, w *workflows.Workflow, b *workflows.Bound) ([]protocol.TargetFound, error) {
	c := &targetCheck{p: &player{d: d, w: w, rows: b.Rows, readOnly: true}, reads: map[readOf]*reading{}, found: []protocol.TargetFound{}}
	var err error
	if c.ws, err = c.p.windows(ctx); err != nil {
		return nil, err
	}
	v := &scope{values: workflows.Values{Inputs: b.Inputs, Captured: map[string]string{}}}
	if err := c.steps(ctx, w.Steps, v); err != nil {
		return nil, err
	}
	return c.found, nil
}

// targetCheck is one target check: the windows it found, each read of
// them it has made, and how each step's target was found so far.
type targetCheck struct {
	p  *player
	ws []window
	// reads are the reads made so far. Nothing acts between them, so two
	// steps that look in the same window for the same text share one.
	reads map[readOf]*reading
	found []protocol.TargetFound
}

// readOf names a read: its window and what it was asked to keep to.
type readOf struct {
	window int64
	query  string
}

// steps looks for the target of each of steps, and of the steps inside
// them.
func (c *targetCheck) steps(ctx context.Context, steps []workflows.Step, v *scope) error {
	for i := range steps {
		s := &steps[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		switch {
		case s.ForEach != nil:
			in := &scope{values: workflows.Values{Inputs: v.values.Inputs, Row: c.p.rows[0], Captured: v.values.Captured}, row: 1}
			if err := c.steps(ctx, s.ForEach.Steps, in); err != nil {
				return err
			}
		case s.If != nil:
			if s.If.Shows != nil {
				c.look(ctx, s.ID, s.If.Shows.Target, v)
			}
			for _, branch := range [][]workflows.Step{s.If.Then, s.If.Else} {
				if err := c.steps(ctx, branch, v); err != nil {
					return err
				}
			}
		default:
			if named := targetOf(s); named.Window != "" || named.App != "" {
				c.look(ctx, s.ID, named, v)
			}
		}
	}
	return nil
}

// look looks for the target named of step id, its values filled in from
// v, and keeps how it was found.
func (c *targetCheck) look(ctx context.Context, id string, named workflows.Target, v *scope) {
	state, err := c.state(ctx, named, v)
	f := protocol.TargetFound{Step: id, State: state}
	if err != nil {
		f.Text = err.Error()
	}
	c.found = append(c.found, f)
}

// state is how the target named was found, and why when it was not found
// by one element.
func (c *targetCheck) state(ctx context.Context, named workflows.Target, v *scope) (string, error) {
	t, err := v.target(named)
	if err != nil {
		return protocol.TargetUnknown, err
	}
	w, err := c.p.pickWindow(c.ws, t)
	if err != nil {
		return protocol.TargetNoWindow, err
	}
	if t.Role == "" && t.Name == "" {
		return protocol.TargetOne, nil
	}
	of := readOf{w.ID, queryOf(t)}
	r := c.reads[of]
	if r == nil {
		if r, err = c.p.read(ctx, w, of.query); err != nil {
			return protocol.TargetUnknown, err
		}
		c.reads[of] = r
	}
	_, err = pick(r, c.p.scrubbed(t), w)
	var m *miss
	var sv *several
	switch {
	case err == nil:
		return protocol.TargetOne, nil
	case errors.As(err, &sv):
		return protocol.TargetSeveral, err
	case errors.As(err, &m):
		return protocol.TargetNone, err
	}
	return protocol.TargetUnknown, err
}
