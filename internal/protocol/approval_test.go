// Tests for decoding and checking a person's approval.

package protocol

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// TestApprovalExampleRoundTrips decodes the example approval and expects it
// to encode back to the same bytes.
func TestApprovalExampleRoundTrips(t *testing.T) {
	assertRoundTrip(t, "testdata/approval.json", func(b []byte) (Approval, error) {
		return DecodeApproval(bytes.NewReader(b))
	})
}

// TestDecodeApprovalRefusesBrokenRules expects each broken approval to be
// refused with an error naming the rule. An approval decides whether an
// action happens, so nothing about it is guessed: a decision given twice or
// in other capitals is refused, never read as the last one or matched.
func TestDecodeApprovalRefusesBrokenRules(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"no id", `{"decision":"approve"}`, "approval has no id"},
		{"no decision", `{"id":"a1"}`, `approval "a1" has no decision`},
		{"a decision that is neither", `{"id":"a1","decision":"yes"}`,
			`approval "a1": decision "yes" is neither approve nor refuse`},
		{"a decision given twice", `{"id":"a1","decision":"refuse","decision":"approve"}`,
			`duplicate object member name "decision"`},
		{"a decision in other capitals", `{"id":"a1","Decision":"approve"}`,
			`unknown object member name "Decision"`},
		{"a field Comm Head does not know", `{"id":"a1","decision":"approve","by":"someone"}`,
			`unknown object member name "by"`},
		{"two approvals in one body", `{"id":"a1","decision":"approve"}{"id":"a2","decision":"refuse"}`,
			"decode approval"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeApproval(strings.NewReader(c.body))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got error %v, want one saying %q", err, c.want)
			}
		})
	}
}

// TestDecodeApprovalRefusesOversizedApproval expects an approval over
// MaxApproval to be refused as too large.
func TestDecodeApprovalRefusesOversizedApproval(t *testing.T) {
	body := `{"id":"a1","decision":"approve","text":"` + strings.Repeat("x", MaxApproval) + `"}`
	if _, err := DecodeApproval(strings.NewReader(body)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got error %v, want ErrTooLarge", err)
	}
}
