// The handlers of /v1/sessions: taking a session, streaming its events,
// stopping it, a person's answer, and forgetting it once the Console has
// saved its events.

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// keepalive is how often the event stream says it is alive while nothing
// happens, so a proxy between the Console and Comm Head keeps it open.
const keepalive = 15 * time.Second

// takeSession answers POST /v1/sessions: it starts the session the body
// gives, 201, or answers 200 for a session it already has, never starting
// one twice. While a recording runs it answers 409, as a computer has one
// person's desktop.
func takeSession(rec *recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := protocol.DecodeSession(r.Body)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, protocol.ErrTooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			fail(w, status, err)
			return
		}
		started, err := rec.startSession(s)
		switch {
		case errors.Is(err, sessions.ErrBusy), errors.Is(err, errRecording):
			fail(w, http.StatusConflict, err)
			return
		case err != nil:
			fail(w, http.StatusInternalServerError, err)
			return
		}
		status := http.StatusOK
		if started {
			status = http.StatusCreated
		}
		answerJSON(w, status, map[string]string{"id": s.ID})
	}
}

// streamEvents answers GET /v1/sessions/{id}/events with the session's
// events as Server-Sent Events: those after the Last-Event-ID the client
// gives (or ?after=), then each new one as it is written, until the
// session has ended and its last event is sent.
func streamEvents(c *sessions.Computer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l, err := c.Log(r.PathValue("id"))
		if err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		after, err := resumeFrom(r)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flush := func() {
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		for {
			events, ended, err := l.After(after)
			if err != nil {
				return // the headers are sent: the client sees the stream end and resumes
			}
			for _, e := range events {
				if protocol.WriteEvent(w, e) != nil {
					return
				}
				after = e.ID
			}
			flush()
			if ended {
				return
			}
			wait, cancel := context.WithTimeout(r.Context(), keepalive)
			l.Wait(wait, after)
			quiet := errors.Is(wait.Err(), context.DeadlineExceeded)
			cancel()
			if r.Context().Err() != nil {
				return
			}
			if quiet && protocol.WriteKeepalive(w) != nil {
				return
			}
		}
	}
}

// resumeFrom is the event id a stream starts after: the Last-Event-ID
// header a client sends when it comes back, or ?after=, or 0 for all.
func resumeFrom(r *http.Request) (int64, error) {
	v := r.Header.Get("Last-Event-ID")
	if v == "" {
		v = r.URL.Query().Get("after")
	}
	if v == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id < 0 {
		return 0, fmt.Errorf("the event id to resume after is %q, not a number from 0", v)
	}
	return id, nil
}

// stopSession answers POST /v1/sessions/{id}/stop: it stops the session
// and answers 204 once it has ended.
func stopSession(c *sessions.Computer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := c.Stop(r.PathValue("id")); err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// answerSession answers POST /v1/sessions/{id}/answer: a person's answer
// to an approval the session waits on.
func answerSession(c *sessions.Computer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := protocol.DecodeApproval(r.Body)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if err := c.Answer(r.PathValue("id"), a); err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// steerSession answers POST /v1/sessions/{id}/steer: a person's pause,
// resume or leave of the row, which the running session takes before its
// next step, a message for its agent, or a stop of a chat's task; 204, 400
// for a way the session does not take, or 409 once it has ended or for a
// message or a stop to a session with no agent.
func steerSession(c *sessions.Computer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := protocol.DecodeSteer(r.Body)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		err = c.Steer(r.PathValue("id"), st)
		switch {
		case errors.Is(err, sessions.ErrEnded), errors.Is(err, sessions.ErrNoAgent), errors.Is(err, sessions.ErrNoClips):
			fail(w, http.StatusConflict, err)
		case errors.Is(err, sessions.ErrNotFound):
			fail(w, http.StatusNotFound, err)
		case err != nil:
			fail(w, http.StatusBadRequest, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// removeSession answers DELETE /v1/sessions/{id}: the Console has saved
// every event of an ended session, so its file is deleted.
func removeSession(c *sessions.Computer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := c.Remove(r.PathValue("id"))
		switch {
		case errors.Is(err, sessions.ErrRunning):
			fail(w, http.StatusConflict, err)
		case errors.Is(err, sessions.ErrNotFound):
			fail(w, http.StatusNotFound, err)
		case err != nil:
			fail(w, http.StatusInternalServerError, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// answerJSON writes v as JSON with status.
func answerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fail answers err as {"error": "..."} with status.
func fail(w http.ResponseWriter, status int, err error) {
	answerJSON(w, status, map[string]string{"error": err.Error()})
}
