// Every route Comm Head answers, with the access token checked around them.

package commhead

import (
	"net/http"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// routes lists every route and its handler; v is the computer's vault, nil
// when it has none. When cfg's token is not "", each route asks for it.
func routes(d *Driver, c *sessions.Computer, v *heldVault, cfg Config) http.Handler {
	rec := newRecorder(d, c)
	mux := http.NewServeMux()
	mux.Handle("GET /v1/health", health(d, v, cfg.Build, len(cfg.GitagentCommand) > 0))
	mux.Handle("GET /v1/screen", screen(d))
	mux.Handle("GET /v1/screen/stream", screenStream(d))
	mux.Handle("POST /v1/screen/rtc", screenRTC(d.Pictures, startScreenVideo))
	mux.Handle("POST /v1/sessions", takeSession(rec))
	mux.Handle("GET /v1/sessions/{id}/events", streamEvents(c))
	mux.Handle("POST /v1/sessions/{id}/stop", stopSession(c))
	mux.Handle("POST /v1/sessions/{id}/answer", answerSession(c))
	mux.Handle("POST /v1/sessions/{id}/steer", steerSession(c))
	mux.Handle("DELETE /v1/sessions/{id}", removeSession(c))
	mux.Handle("GET /v1/permissions", getPermissions(systemPermissions))
	mux.Handle("POST /v1/permissions/{name}", askPermission(systemPermissions, askSystemPermission))
	mux.Handle("POST /v1/vault/test", testVault(v))
	mux.Handle("PUT /v1/vault", setVault(v, cfg))
	mux.Handle("PUT /v1/settings", putSettings(d, c, cfg.SettingsFile))
	mux.Handle("POST /v1/recordings", startRecording(rec))
	mux.Handle("GET /v1/recordings/{id}/events", streamRecording(rec))
	mux.Handle("POST /v1/recordings/{id}/stop", stopRecording(rec))
	mux.Handle("POST /v1/targets", checkTargets(rec, d, v))
	return access.Require(cfg.Token, mux)
}
