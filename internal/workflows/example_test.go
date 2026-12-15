// Tests for the format's own example.

package workflows

import "testing"

// TestTheExampleIsAWorkflowTheFormatReads checks that the format's own
// example, which a model drafting a workflow is shown, keeps every rule.
func TestTheExampleIsAWorkflowTheFormatReads(t *testing.T) {
	if _, err := Parse([]byte(Example())); err != nil {
		t.Errorf("the example: %v", err)
	}
}
