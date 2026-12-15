// Tests for a person's steer of a running session, as Comm Head reads it.

package protocol

import (
	"strings"
	"testing"
)

// TestASteerIsReadStrictly checks that each way to steer is taken, a
// chat's stop of its task among them, a skip with the row it leaves and a
// message with its words, as long as 2,000 characters of any script; that a skip without its row, a row with a way
// that takes none, a message without words, words with a way that takes
// none, words too long, another way and another field are refused.
func TestASteerIsReadStrictly(t *testing.T) {
	for _, c := range []struct {
		body string
		ok   bool
	}{
		{`{"action": "pause"}`, true},
		{`{"action": "resume"}`, true},
		{`{"action": "stop_task"}`, true},
		{`{"action": "stop_task", "text": "now"}`, false},
		{`{"action": "skip_row", "row": 2}`, true},
		{`{"action": "skip_row"}`, false},
		{`{"action": "message", "text": "Use the Downtown branch."}`, true},
		{`{"action": "message", "text": "` + strings.Repeat("é", MaxSteerText) + `"}`, true},
		{`{"action": "message"}`, false},
		{`{"action": "message", "text": "  "}`, false},
		{`{"action": "message", "text": "` + strings.Repeat("x", MaxSteerText+1) + `"}`, false},
		{`{"action": "pause", "row": 2}`, false},
		{`{"action": "pause", "text": "now"}`, false},
		{`{"action": "fly"}`, false},
		{`{"action": "pause", "colour": "red"}`, false},
	} {
		if _, err := DecodeSteer(strings.NewReader(c.body)); (err == nil) != c.ok {
			t.Errorf("%.60s: %v", c.body, err)
		}
	}
}
