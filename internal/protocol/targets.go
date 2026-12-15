// The target check: what the Console sends to have a workflow's targets
// looked for on a computer's screen, and what comes back for each step.

package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// How a step's target was found on the screen.
const (
	// TargetOne is a target one element matches, as a step needs; or its
	// window, when the target names no element.
	TargetOne = "one"
	// TargetSeveral is a target more than one element matches.
	TargetSeveral = "several"
	// TargetNone is a target whose window is open and shows no such
	// element.
	TargetNone = "none"
	// TargetNoWindow is a target whose window is not open.
	TargetNoWindow = "no_window"
	// TargetUnknown is a target that could not be looked for: it names a
	// value only a play gives, such as one an earlier step captures, or
	// its window could not be read.
	TargetUnknown = "unknown"
)

// TargetCheck is the body of POST /v1/targets: a workflow as a session
// gives it, with the values and rows a session of it would be given.
type TargetCheck struct {
	Version  int                 `json:"version"`
	Workflow Workflow            `json:"workflow"`
	Inputs   map[string]string   `json:"inputs,omitempty"`
	Rows     []map[string]string `json:"rows,omitempty"`
}

// TargetFound is how one step's target was found: the step's id, one of
// the Target states, and, unless one element matched, why in words.
type TargetFound struct {
	Step  string `json:"step"`
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
}

// TargetsFound is the answer to POST /v1/targets: one TargetFound for
// each step that names a target, in the workflow's order.
type TargetsFound struct {
	Steps []TargetFound `json:"steps"`
}

// DecodeTargetCheck reads a target check and checks it, as DecodeSession
// reads a session: at most MaxSession bytes, of this protocol's version,
// with no field it does not know.
func DecodeTargetCheck(r io.Reader) (TargetCheck, error) {
	body, err := readBody(r, "target check", MaxSession)
	if err != nil {
		return TargetCheck{}, err
	}
	var v struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(body, &v) == nil && v.Version != Version {
		return TargetCheck{}, fmt.Errorf("protocol version %d: this Comm Head speaks %d", v.Version, Version)
	}
	var c TargetCheck
	if err := decodeStrict(body, "target check", &c); err != nil {
		return TargetCheck{}, err
	}
	if strings.TrimSpace(c.Workflow.File) == "" {
		return TargetCheck{}, errors.New("the target check has no workflow file")
	}
	return c, nil
}
