// Tests for a target check as the Console sends it.

package protocol

import (
	"strings"
	"testing"
)

// TestATargetCheckIsReadStrictly checks that a target check with a
// workflow's file is taken, with its values and rows, and that one of
// another version, with no file, or with a field Comm Head does not know
// is refused.
func TestATargetCheckIsReadStrictly(t *testing.T) {
	c, err := DecodeTargetCheck(strings.NewReader(`{"version": 3, "workflow": {"id": "w", "version": 2, "file": "name: x"},
		"inputs": {"region": "UK"}, "rows": [{"bank": "Harbor"}]}`))
	if err != nil || c.Workflow.Version != 2 || c.Inputs["region"] != "UK" || len(c.Rows) != 1 || c.Rows[0]["bank"] != "Harbor" {
		t.Errorf("read %+v, %v", c, err)
	}
	for name, body := range map[string]string{
		"another version": `{"version": 1, "workflow": {"id": "w", "version": 1, "file": "name: x"}}`,
		"no file":         `{"version": 3, "workflow": {"id": "w", "version": 1, "file": " "}}`,
		"a field unknown": `{"version": 3, "workflow": {"id": "w", "version": 1, "file": "name: x"}, "act": true}`,
	} {
		if _, err := DecodeTargetCheck(strings.NewReader(body)); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}
