// The handler of POST /api/speech: a clip a person spoke into the page's
// microphone, turned into its words for a chat's message box.

package console

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/open-gitagent/openskydive/internal/speech"
)

// errNoSpeech is the error of the speech route on a Console given no
// speech key.
var errNoSpeech = errors.New("the Console has no speech key: set CONSOLE_OPENAI_KEY")

// speechFailed is a call to the speech service that failed, answered 502:
// the Console is fine, the service is not.
type speechFailed struct{ err error }

// Error says what failed and the service's reason.
func (s *speechFailed) Error() string { return s.err.Error() }

// Unwrap gives the call's own error, so a cancelled one is still found.
func (s *speechFailed) Unwrap() error { return s.err }

const (
	// maxClip is the largest body the speech route reads: some minutes of
	// speech as a browser records it, in base64.
	maxClip = 8 << 20
	// speechLimit is how long the route waits for the speech service: a
	// sentence takes about a second.
	speechLimit = 30 * time.Second
)

// hearSpeech answers POST /api/speech with the words spoken in a clip,
// {"text": "..."}, through the speech service's client m holds, nil when
// the Console has no speech key.
//
// The clip comes inside JSON, {"kind": "audio/webm", "clip": "<base64>"},
// not as a body of sound: every change the Console takes is JSON, which
// another site's page cannot send it. Neither the clip nor its words are
// kept or logged.
func hearSpeech(m *heldModels) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		sp := m.hears()
		if sp == nil {
			return errNoSpeech
		}
		var req struct {
			Kind string `json:"kind"`
			Clip []byte `json:"clip"`
		}
		if err := readBodyUpTo(w, r, &req, maxClip); err != nil {
			return err
		}
		if len(req.Clip) == 0 {
			return &badRequest{errors.New("the clip is empty")}
		}
		ctx, cancel := context.WithTimeout(r.Context(), speechLimit)
		defer cancel()
		text, err := sp.Text(ctx, req.Clip, req.Kind)
		switch {
		case errors.Is(err, speech.ErrKind):
			return &badRequest{err}
		case err != nil:
			return &speechFailed{err}
		}
		answer(w, http.StatusOK, map[string]string{"text": text})
		return nil
	}
}
