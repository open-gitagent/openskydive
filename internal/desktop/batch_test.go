// Tests for run_batch: several actions in one call.

package desktop

import (
	"slices"
	"strings"
	"testing"
)

// TestRunBatchRunsStepsInOrder checks that a batch runs its steps one after
// the other, numbers what each did, and sums up their marks: here the most
// intrusive route any step took, the keyboard.
func TestRunBatchRunsStepsInOrder(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{
		{"tool": "click_element", "args": map[string]any{"element_token": "s1:3"}},
		{"tool": "computer__fill_field", "args": map[string]any{"element_token": "s1:2", "value": "final"}},
		{"tool": "functions.send_key", "args": map[string]any{"element_token": "s1:2", "key": "tab"}},
	}})
	if r.IsError || !strings.HasPrefix(r.text(), "1. clicked s1:3") || !strings.Contains(r.text(), "\n3. pressed tab") {
		t.Errorf("run_batch answered\n%s", r.text())
	}
	if r.Structured["steps"] != float64(3) || r.Structured["route"] != "keyboard" {
		t.Errorf("batch data: %v", r.Structured)
	}
	want := []string{"press bold", "set title = final", "focus title", "key tab"}
	if got := f.done(); !slices.Equal(got, want) {
		t.Errorf("the backend did %v, want %v", got, want)
	}
}

// TestRunBatchStopsAtTheFirstFailure checks that a batch stops at the first
// step that fails, says which steps ran, and keeps the marks of those that
// did: a batch that sent something and then failed still sent it.
func TestRunBatchStopsAtTheFirstFailure(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{
		{"tool": "click_element", "args": map[string]any{"element_token": "s1:1"}},
		{"tool": "click_element", "args": map[string]any{"element_token": "s9:1"}},
		{"tool": "click_element", "args": map[string]any{"element_token": "s1:3"}},
	}})
	if !r.IsError || !strings.Contains(r.text(), "step 2 (click_element) failed, so the rest did not run; step 1 ran") {
		t.Errorf("a failing batch answered\n%s", r.text())
	}
	if r.Structured["outward"] != true || r.Structured["steps"] != float64(1) {
		t.Errorf("a failing batch's data: %v", r.Structured)
	}
	if got := f.done(); !slices.Equal(got, []string{"press save"}) {
		t.Errorf("the backend did %v", got)
	}
}

// TestABatchSaysTheStepItStoppedAt checks that a batch that failed says,
// for a program to read, the step it stopped at, so the steps before it
// are known to have run whole; and that a batch that ran whole says none.
func TestABatchSaysTheStepItStoppedAt(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	click := func(token string) map[string]any {
		return map[string]any{"tool": "click_element", "args": map[string]any{"element_token": token}}
	}
	r := c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{click("s1:1"), click("s1:1"), click("s9:1")}})
	if !r.IsError || r.Structured["stopped_at"] != float64(3) {
		t.Errorf("a failing batch's data: %v", r.Structured)
	}
	r = c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{click("s1:1")}})
	if _, ok := r.Structured["stopped_at"]; r.IsError || ok {
		t.Errorf("a whole batch's data: %v", r.Structured)
	}
}

// TestRunBatchRefusesBeforeAnyStepRuns checks the refusals made before the
// first step runs, so a batch never half runs for a mistake in its shape.
func TestRunBatchRefusesBeforeAnyStepRuns(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	click := map[string]any{"tool": "click_element", "args": map[string]any{"element_token": "s1:3"}}
	cases := map[string]map[string]any{
		"steps: 1 to 50":                        {"steps": []any{}},
		`step 2: unknown tool "format_disk"`:    {"steps": []any{click, map[string]any{"tool": "format_disk"}}},
		"run_batch cannot run inside run_batch": {"steps": []any{click, map[string]any{"tool": "run_batch"}}},
		"delay_ms is 0 to 5000":                 {"steps": []any{click}, "delay_ms": 9000},
	}
	for want, args := range cases {
		if r := c.tool("run_batch", args); !r.IsError || !strings.Contains(r.text(), want) {
			t.Errorf("run_batch %v answered %q, want an error saying %q", args, r.text(), want)
		}
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("refused batches still did %v", got)
	}
}

// TestABatchThatStartsAnAppSaysSo checks that a batch whose steps start an
// app and click reports the launch as its most intrusive route.
func TestABatchThatStartsAnAppSaysSo(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("run_batch", map[string]any{"delay_ms": 0, "steps": []map[string]any{
		{"tool": "click_element", "args": map[string]any{"element_token": "s1:3"}},
		{"tool": "open_app", "args": map[string]any{"name": "Files"}},
	}})
	if r.IsError || r.Structured["route"] != "launch" {
		t.Errorf("a batch that started Files answered %q, %v", r.text(), r.Structured)
	}
}

// TestArgumentsAreReadAsTheyAreWritten checks that a tool reads its
// arguments by their names exactly as written: "Steps" is not "steps", so a
// batch Comm Head's guard reads as having no steps runs none, and a click
// given "Element_Token" has no element. A name given twice is refused.
func TestArgumentsAreReadAsTheyAreWritten(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	click := map[string]any{"tool": "click_element", "args": map[string]any{"element_token": "s1:3"}}
	if r := c.tool("run_batch", map[string]any{"Steps": []any{click}}); !r.IsError || !strings.Contains(r.text(), "steps: 1 to 50") {
		t.Errorf(`run_batch with "Steps" answered %q`, r.text())
	}
	if r := c.tool("click_element", map[string]any{"Element_Token": "s1:3"}); !r.IsError {
		t.Errorf(`click_element with "Element_Token" answered %q`, r.text())
	}
	if r := c.tool("click_element", rawJSON(`{"element_token": "s1:3", "element_token": "s1:1"}`)); !r.IsError {
		t.Errorf("click_element with element_token twice answered %q", r.text())
	}
	if got := f.done(); len(got) > 0 {
		t.Errorf("the backend did %v", got)
	}
}

// TestABatchsStrictCheckHoldsForEveryStep checks that _verify given to a
// batch holds for each of its steps.
func TestABatchsStrictCheckHoldsForEveryStep(t *testing.T) {
	f := newFake()
	c := serveFake(t, f)
	c.read()
	r := c.tool("run_batch", map[string]any{"delay_ms": 0, "_verify": "required", "steps": []map[string]any{
		{"tool": "click_element", "args": map[string]any{"element_token": "s1:1"}},
	}})
	if !r.IsError || !strings.Contains(r.text(), "refused, nothing done") || len(f.done()) > 0 {
		t.Errorf("a strict batch answered %q; the backend did %v", r.text(), f.done())
	}
}
