// A person's approval: their yes or no on an action a session asked about.

package protocol

import (
	"errors"
	"fmt"
	"io"
)

// Approval is the body of POST /v1/sessions/{id}/answer: a person's decision
// on the approval the session asked for with an approval_asked event.
type Approval struct {
	// ID is the approval's, from its approval_asked event.
	ID       string `json:"id"`
	Decision string `json:"decision"`
	Text     string `json:"text,omitempty"`
}

// DecodeApproval reads an approval and checks it, as strictly as a session:
// an approval decides whether an action happens, so nothing about it is
// guessed.
func DecodeApproval(r io.Reader) (Approval, error) {
	body, err := readBody(r, "approval", MaxApproval)
	if err != nil {
		return Approval{}, err
	}
	var a Approval
	if err := decodeStrict(body, "approval", &a); err != nil {
		return Approval{}, err
	}
	if err := a.check(); err != nil {
		return Approval{}, err
	}
	return a, nil
}

// check says which rule of the approval a breaks, or nil.
func (a Approval) check() error {
	switch {
	case a.ID == "":
		return errors.New("approval has no id")
	case a.Decision == "":
		return fmt.Errorf("approval %q has no decision", a.ID)
	case a.Decision != DecisionApprove && a.Decision != DecisionRefuse:
		return fmt.Errorf("approval %q: decision %q is neither approve nor refuse", a.ID, a.Decision)
	}
	return nil
}
