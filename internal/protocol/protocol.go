// The protocol's version, its size limits, and how Comm Head reads what the
// Console sends.

// Package protocol is the wire between the Console and Comm Head: the session
// the Console sends, the events Comm Head sends back, and a person's
// approval. Both sides import it; it knows nothing of HTTP.
package protocol

import (
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

// Version is the protocol version this build speaks. Version 2 added fields
// to the session an older Comm Head refuses (an agent's harness, answers,
// a start step and pauses), and version 3 a chat's permission mode, so a
// Console and a Comm Head of different versions say so rather than fail
// on a field.
const Version = 3

// MaxSession is the largest session payload, in bytes, that is read. The
// agent's files travel inline, so a large memory or many skills could
// otherwise make a payload of any size.
const MaxSession = 8 << 20

// MaxApproval is the largest approval, in bytes, that is read: a decision and
// a person's few lines.
const MaxApproval = 64 << 10

// MaxSteer is the largest body of POST /v1/sessions/{id}/steer: room for a
// message of MaxSteerText characters of any script, escaped, or for a
// clip of MaxSteerClip bytes in base64.
const MaxSteer = 2<<20 + 32<<10

// MaxVaultSettings is the largest body of PUT /v1/vault.
const MaxVaultSettings = 4 << 10

// MaxSettings is the largest body of a computer's settings Comm Head takes.
const MaxSettings = 1 << 10

// MaxEvent is the largest event, in bytes of JSON, that is written or read.
// A reader holds a whole event in memory, so it needs a bound.
const MaxEvent = 1 << 20

// ErrTooLarge means a body or an event is over its limit.
var ErrTooLarge = errors.New("too large")

// readBody reads r whole, refusing it once it passes limit bytes.
func readBody(r io.Reader, what string, limit int) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	if len(body) > limit {
		return nil, fmt.Errorf("%s is over %d bytes: %w", what, limit, ErrTooLarge)
	}
	return body, nil
}

// decodeStrict decodes body, one JSON value, into v. It refuses a field v
// does not have, a field named in other capitals, and a field given twice:
// encoding/json would ignore the first, match the second and keep the last,
// so a refusal could be read as an approval. Comm Head reads what the
// Console sends this way; what it sends back is read leniently, with
// encoding/json.
func decodeStrict(body []byte, what string, v any) error {
	if err := jsonv2.Unmarshal(body, v, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("decode %s: %w", what, err)
	}
	return nil
}
