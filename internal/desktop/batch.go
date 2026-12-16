// The run_batch tool: several actions in one call, the quick way to play a
// workflow's steps.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// maxSteps is the most actions one batch runs.
const maxSteps = 50

// routeRank orders routes from the least intrusive to the most, so a batch
// reports the most intrusive route any step took: an app started is the
// most, as it adds a program to the computer.
var routeRank = map[string]int{routeAccessibility: 1, routePage: 1, routeAutomation: 1, routeKeyboard: 2, routePointer: 3, routeLaunch: 4}

// batchMarks adds up what a batch's steps did, for its structured part: how many ran,
// the most intrusive route, the check's marks, and the step it stopped at.
type batchMarks struct {
	steps              int
	route              string
	outward, unjudged  bool
	checked, unchecked int
	// stoppedAt is the step, from 1, that failed or was never run as the
	// batch was stopped; 0 for a batch that ran whole. The steps before it
	// ran whole, as a program reading the batch must know: a step that
	// failed after touching the app counts among steps too.
	stoppedAt int
}

// add counts one step's structured part.
func (b *batchMarks) add(step map[string]any) {
	b.steps++
	if rt, _ := step["route"].(string); routeRank[rt] > routeRank[b.route] {
		b.route = rt
	}
	b.outward = b.outward || step["outward"] == true
	b.unjudged = b.unjudged || step["unjudged"] == true
	n, _ := step["checked"].(int)
	u, _ := step["unchecked"].(int)
	b.checked, b.unchecked = b.checked+n, b.unchecked+u
}

// summary is the batch's structured part, with each mark left out when false or 0.
func (b *batchMarks) summary() map[string]any {
	out := map[string]any{"steps": b.steps}
	if b.route != "" {
		out["route"] = b.route
	}
	if b.outward {
		out["outward"] = true
	}
	if b.unjudged {
		out["unjudged"] = true
	}
	if b.checked > 0 {
		out["checked"] = b.checked
	}
	if b.unchecked > 0 {
		out["unchecked"] = b.unchecked
	}
	if b.stoppedAt > 0 {
		out["stopped_at"] = b.stoppedAt
	}
	return out
}

// toolName is a step's tool as the driver names it. A model may see the
// tools under a prefix (computer__click_element, functions.click_element)
// and name a step that way.
func (d *Driver) toolName(name string) string {
	if _, ok := d.tools[name]; ok {
		return name
	}
	for _, mark := range []string{"__", "."} {
		if i := strings.LastIndex(name, mark); i >= 0 {
			if _, ok := d.tools[name[i+len(mark):]]; ok {
				return name[i+len(mark):]
			}
		}
	}
	return name
}

// runBatch runs tools in order, a short pause apart, and stops at the first
// that fails. Reading tools may run in a batch too, and their pictures are
// given with its answer, so a point read off one was read off a picture the
// agent saw. The batch's shape is checked before any step runs. A
// batch's _verify and _points hold for every step. When a step fails, the marks of the
// steps that ran are still given, so a batch that sent something and then
// failed is still known to have sent it, with the step it stopped at.
func (d *Driver) runBatch(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		Steps []struct {
			Tool string          `json:"tool"`
			Args json.RawMessage `json:"args"`
		} `json:"steps"`
		DelayMS *int   `json:"delay_ms"`
		Verify  string `json:"_verify"`
		Points  string `json:"_points"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if len(a.Steps) == 0 || len(a.Steps) > maxSteps {
		return nil, fmt.Errorf("steps: 1 to %d", maxSteps)
	}
	if _, err := d.mode(checkArgs{Verify: a.Verify}); err != nil {
		return nil, err
	}
	delay := 100 * time.Millisecond
	if a.DelayMS != nil {
		if *a.DelayMS < 0 || *a.DelayMS > 5000 {
			return nil, errors.New("delay_ms is 0 to 5000")
		}
		delay = time.Duration(*a.DelayMS) * time.Millisecond
	}
	for i := range a.Steps {
		a.Steps[i].Tool = d.toolName(a.Steps[i].Tool)
		s := a.Steps[i]
		switch s.Tool {
		case "run_batch":
			return nil, fmt.Errorf("step %d: run_batch cannot run inside run_batch", i+1)
		case "start_recording", "read_recording", "stop_recording":
			return nil, fmt.Errorf("step %d: a recording is started and stopped on its own, never in a batch", i+1)
		}
		if _, ok := d.tools[s.Tool]; !ok {
			return nil, fmt.Errorf("step %d: unknown tool %q", i+1, s.Tool)
		}
		for name, v := range map[string]string{"_verify": a.Verify, "_points": a.Points} {
			if v == "" {
				continue
			}
			with, err := setArg(a.Steps[i].Args, name, v)
			if err != nil {
				return nil, fmt.Errorf("step %d: %w", i+1, err)
			}
			a.Steps[i].Args = with
		}
	}

	var lines, images []string
	var did batchMarks
	for i, s := range a.Steps {
		if i > 0 && delay > 0 {
			select {
			case <-ctx.Done():
				did.stoppedAt = i + 1
				return &result{structured: did.summary()}, fmt.Errorf("stopped before step %d: %w", i+1, ctx.Err())
			case <-time.After(delay):
			}
		}
		r, err := d.tools[s.Tool].run(ctx, s.Args)
		if r != nil {
			// A step that failed after touching the app still counts.
			did.add(r.structured)
			images = append(images, r.images...)
		}
		if err != nil {
			ran := "no step ran"
			switch {
			case i == 1:
				ran = "step 1 ran"
			case i > 1:
				ran = fmt.Sprintf("steps 1-%d ran", i)
			}
			lines = append(lines, fmt.Sprintf("%d. %s failed: %v", i+1, s.Tool, err))
			did.stoppedAt = i + 1
			return &result{images: images, structured: did.summary()}, fmt.Errorf("%s\nstep %d (%s) failed, so the rest did not run; %s", strings.Join(lines, "\n"), i+1, s.Tool, ran)
		}
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, r.text))
	}
	return &result{text: strings.Join(lines, "\n"), images: images, structured: did.summary()}, nil
}

// setArg returns a step's arguments with name set to value: the batch's
// _verify and _points hold for each of its steps.
func setArg(args json.RawMessage, name, value string) (json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &m); err != nil {
			return nil, fmt.Errorf("bad arguments: %w", err)
		}
	}
	v, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	m[name] = v
	return json.Marshal(m)
}
