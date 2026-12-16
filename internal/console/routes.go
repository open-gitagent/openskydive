// Every route the Console answers, with the access token checked around
// them; how a route's error is answered, and how a body is read.

package console

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/store"
)

// maxBody is the largest request body the Console reads, but for a
// workflow's file, an agent's files or a session's rows, which may be
// larger (each route says).
const maxBody = 64 << 10

// routes lists every route and its handler: the API under /api, which asks
// for token when it is not "", and the page, whose built files are in
// built, which a browser loads before it has the token.
func routes(p parts, token string, built fs.FS) http.Handler {
	api := http.NewServeMux()
	// errs answers a route's error, logging a failure of the Console's own.
	errs := func(h routeFunc) http.Handler { return answerErrors(p.lg, h) }
	// audit keeps each change h makes in the audit log as action.
	audit := func(action string, h http.Handler) http.Handler { return audited(p.st, p.lg, token != "", action, h) }
	api.Handle("POST /api/computers", audit("computer.add", errs(addComputer(p))))
	api.Handle("GET /api/computers", errs(listComputers(p.reg, p.st)))
	api.Handle("GET /api/computers/{id}", errs(getComputer(p.reg, p.st)))
	api.Handle("PUT /api/computers/{id}", audit("computer.change", errs(changeComputer(p))))
	api.Handle("POST /api/computers/{id}/confirm", audit("computer.confirm", errs(confirmComputer(p.reg))))
	api.Handle("DELETE /api/computers/{id}", audit("computer.remove", errs(removeComputer(p))))
	api.Handle("POST /api/computers/{id}/health-check", errs(checkHealth(p.reg)))
	api.Handle("POST /api/computers/{id}/vault-test", errs(testVault(p.reg)))
	api.Handle("GET /api/computers/{id}/permissions", errs(permissions(p.reg)))
	api.Handle("POST /api/computers/{id}/permissions/{name}", errs(permissions(p.reg)))
	api.Handle("PUT /api/computers/{id}/vault", audit("vault.change", errs(setVault(p.reg))))
	api.Handle("PUT /api/computers/{id}/settings", audit("computer.settings", errs(setSettings(p.reg))))
	api.Handle("GET /api/computers/{id}/screen", errs(showScreen(p, token != "")))
	api.Handle("GET /api/computers/{id}/screen/stream", errs(streamScreen(p, token != "")))
	api.Handle("POST /api/computers/{id}/screen/rtc", errs(offerScreen(p, token != "")))
	api.Handle("POST /api/computers/{id}/targets", errs(checkTargets(p)))
	api.Handle("POST /api/workflows", audit("workflow.save", errs(addWorkflow(p))))
	api.Handle("GET /api/workflows", errs(listWorkflows(p.st)))
	api.Handle("POST /api/workflows/draft", errs(draftWorkflow(p.models)))
	api.Handle("GET /api/workflows/{id}", errs(getWorkflow(p.st)))
	api.Handle("PUT /api/workflows/{id}", audit("workflow.save", errs(saveWorkflow(p.st))))
	api.Handle("GET /api/workflows/{id}/versions/{n}", errs(getWorkflow(p.st)))
	api.Handle("GET /api/workflows/{id}/fixes", errs(listFixes(p.st)))
	api.Handle("POST /api/workflows/{id}/fixes", audit("workflow.fix", errs(acceptFix(p.st))))
	api.Handle("POST /api/agents", audit("agent.save", errs(addAgent(p.st))))
	api.Handle("GET /api/agents", errs(listAgents(p.st)))
	api.Handle("GET /api/agents/{id}", errs(getAgent(p.st)))
	api.Handle("PUT /api/agents/{id}", audit("agent.save", errs(saveAgent(p.st))))
	api.Handle("POST /api/sessions", audit("run.start", errs(startSession(p, token != ""))))
	api.Handle("GET /api/sessions", errs(listSessions(p.st)))
	api.Handle("GET /api/sessions/{id}", errs(getSession(p)))
	api.Handle("GET /api/sessions/{id}/events", errs(streamSession(p)))
	api.Handle("POST /api/sessions/{id}/stop", audit("run.stop", errs(stopSession(p))))
	api.Handle("POST /api/sessions/{id}/answer", audit("run.approve", errs(answerSession(p))))
	api.Handle("POST /api/sessions/{id}/steer", audit("run.steer", errs(steerSession(p))))
	api.Handle("POST /api/sessions/{id}/recording", audit("recording.from_chat", errs(recordChat(p))))
	api.Handle("POST /api/recordings", audit("recording.start", errs(startRecording(p.recs))))
	api.Handle("GET /api/recordings", errs(listRecordings(p.recs)))
	api.Handle("DELETE /api/recordings/{id}", audit("recording.remove", errs(removeRecording(p.recs))))
	api.Handle("GET /api/recordings/{id}", errs(getRecording(p.recs)))
	api.Handle("POST /api/recordings/{id}/controls", errs(recordingControl(p.recs, token != "")))
	api.Handle("POST /api/recordings/{id}/write", audit("recording.write", errs(writeRecording(p))))
	api.Handle("POST /api/recordings/{id}/write/{n}/undo", audit("recording.undo", errs(undoWritten(p.recs))))
	api.Handle("POST /api/recordings/{id}/trials/{session}/accept", audit("recording.fix", errs(acceptTrialFix(p.recs))))
	api.Handle("POST /api/recordings/{id}/try", audit("recording.try", errs(tryRecording(p))))
	api.Handle("POST /api/recordings/{id}/stop", audit("recording.stop", errs(stopRecording(p.recs))))
	api.Handle("POST /api/recordings/{id}/accept", errs(acceptSuggestion(p.recs)))
	api.Handle("POST /api/recordings/{id}/review", errs(reviewRecording(p.recs, p.models)))
	api.Handle("GET /api/models", errs(listModels(p.models)))
	api.Handle("POST /api/speech", errs(hearSpeech(p.models)))
	api.Handle("GET /api/setup", errs(getSetup(p.entered, p.models)))
	api.Handle("PUT /api/setup/keys/{id}", audit("key.save", errs(putKey(p.entered, p.models))))
	api.Handle("GET /api/audit", errs(listAudit(p.st)))
	// The workflow is named {workflow}, not {id}, so the audit log keeps
	// the trigger made, from the answer, as what was done to.
	api.Handle("POST /api/workflows/{workflow}/triggers", audit("trigger.create", errs(addTrigger(p))))
	api.Handle("GET /api/workflows/{id}/triggers", errs(listTriggers(p)))
	api.Handle("POST /api/triggers/{id}/rotate", audit("trigger.rotate", errs(rotateTrigger(p))))
	api.Handle("PUT /api/triggers/{id}/computers", audit("trigger.change", errs(changeComputers(p))))
	api.Handle("POST /api/triggers/{id}/revoke", audit("trigger.revoke", errs(revokeTrigger(p))))
	api.Handle("GET /api/triggers/{id}/records", errs(listRecords(p)))
	api.Handle("/", errs(noRoute))
	mux := http.NewServeMux()
	mux.Handle("/api/", access.Require(token, api))
	// Another system's calls carry no access token: each is signed with
	// its trigger's secret instead.
	mux.Handle("POST /hooks/triggers/{id}", errs(takeCall(p)))
	mux.Handle("GET /hooks/triggers/{id}/records/{record}", errs(readRecord(p)))
	mux.Handle("/", page(built, p.lg))
	return guarded(mux)
}

// policy is what a browser lets the Console's page do: run and load only
// its own files, call only its own site, and be shown in no other site's
// frame, where a click could be steered onto a button. Styles set by its
// script are allowed, as React sets an element's style. A screen's picture
// is shown from a blob: address.
const policy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// guarded answers with h, every answer carrying policy and telling a
// browser to take each file as the type it is served as.
func guarded(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		h.ServeHTTP(w, r)
	})
}

// routeFunc is a route's handler that returns its error, for answerErrors
// to answer.
type routeFunc func(w http.ResponseWriter, r *http.Request) error

// answerErrors answers a route's error as {"error": "..."}, with the
// status the error calls for. A failure of the Console's own, such as its
// database, is answered 500 with no detail, which could name its hosts to
// anyone, the open trigger hook's callers among them; lg logs the detail.
func answerErrors(lg *log.Logger, h routeFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		status := http.StatusInternalServerError
		var tooLarge *http.MaxBytesError
		var bad *badRequest
		var modelErr *modelFailed
		var speechErr *speechFailed
		var refused *commHeadRefused
		var refusedCall *callRefused
		var failed *commHeadFailed
		switch {
		case errors.As(err, &refusedCall):
			status = refusedCall.status
		case errors.As(err, &tooLarge):
			status = http.StatusRequestEntityTooLarge
		case errors.As(err, &bad), errors.Is(err, computers.ErrRule):
			status = http.StatusBadRequest
		case errors.Is(err, computers.ErrNotFound), errors.Is(err, store.ErrNotFound), errors.Is(err, errNoRoute), errors.Is(err, errNoRecording):
			status = http.StatusNotFound
		case errors.Is(err, computers.ErrNameTaken), errors.Is(err, errWorkflowNameTaken), errors.Is(err, store.ErrConflict), errors.Is(err, errBusy), errors.Is(err, errNotSteered), errors.Is(err, errInUse), errors.Is(err, errNotTried), errors.Is(err, errStillRecording), errors.Is(err, errNoPicture),
			errors.Is(err, errNoChatRecording), errors.Is(err, errNoKeysFile):
			status = http.StatusConflict
		case errors.As(err, &refused), errors.As(err, &failed):
			status = http.StatusBadGateway
		case errors.Is(err, errShuttingDown), errors.Is(err, errNoModelKey), errors.Is(err, errNoSpeech), errors.Is(err, errTooSoon):
			status = http.StatusServiceUnavailable
		case errors.As(err, &modelErr), errors.As(err, &speechErr):
			status = http.StatusBadGateway
		}
		why := err.Error()
		if status == http.StatusInternalServerError {
			lg.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			why = "the Console failed to answer: its log says why"
		}
		answer(w, status, map[string]string{"error": why})
	})
}

// errNoRoute is the error for a method and path the Console does not
// answer.
var errNoRoute = errors.New("no such route")

// noRoute answers any method and path no other route takes.
func noRoute(_ http.ResponseWriter, r *http.Request) error {
	return fmt.Errorf("%w: %s %s", errNoRoute, r.Method, r.URL.Path)
}

// badRequest is the error of a request body the Console cannot read.
type badRequest struct{ err error }

// Error says what is wrong with the body.
func (b *badRequest) Error() string { return b.err.Error() }

// Unwrap gives the error under it, so a body over the limit is found.
func (b *badRequest) Unwrap() error { return b.err }

// answer writes v as JSON with status.
func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// readBody reads the request's body into v strictly: a field v does not
// have, one in other capitals, or one given twice is refused, as Comm Head
// reads what the Console sends it. A body over maxBody is refused too.
func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	return readBodyUpTo(w, r, v, maxBody)
}

// readBodyUpTo is readBody for a body of at most limit bytes.
func readBodyUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return &badRequest{fmt.Errorf("read the body: %w", err)}
	}
	if err := jsonv2.Unmarshal(b, v, jsonv2.RejectUnknownMembers(true)); err != nil {
		return &badRequest{fmt.Errorf("read the body: %w", err)}
	}
	return nil
}
