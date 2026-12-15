// Tests for the computer's settings the Console sends: taken, shown in
// health, kept for the next start, and never changed while a session runs.

package commhead

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// TestTheConsolesSettingsAreTakenShownAndKept checks that PUT /v1/settings
// takes the screenshots setting, that health shows it and the driver
// applies it to pictures at once, that settings Comm Head does not know
// are refused, and that a Comm Head started again finds them. With no
// settings kept, screenshots are on; with settings it cannot read, they are
// off, as someone set them and off is the safe guess until the Console
// sends them again.
func TestTheConsolesSettingsAreTakenShownAndKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	d, _ := pretend(t, "answer", quick)
	if s, err := loadSettings(file); err != nil || s.Screenshots != protocol.ScreenshotsOn {
		t.Fatalf("with no settings kept: %+v, %v", s, err)
	}
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{SettingsFile: file}))
	t.Cleanup(srv.Close)
	if status, body := send(t, srv, http.MethodPut, "/v1/settings", `{"screenshots": "off"}`, nil); status != http.StatusOK || !strings.Contains(body, `"screenshots":"off"`) {
		t.Fatalf("PUT /v1/settings: %d %s", status, body)
	}
	if _, body := send(t, srv, http.MethodGet, "/v1/health", "", nil); !strings.Contains(body, `"screenshots":"off"`) {
		t.Errorf("health after the settings: %s", body)
	}
	if d.Pictures() {
		t.Error("the driver lets pictures leave with screenshots off")
	}
	if status, body := send(t, srv, http.MethodPut, "/v1/settings", `{"screenshots": "sometimes"}`, nil); status != http.StatusBadRequest {
		t.Errorf("settings it does not know: %d %s", status, body)
	}
	if s, err := loadSettings(file); err != nil || s.Screenshots != protocol.ScreenshotsOff {
		t.Errorf("the settings kept: %+v, %v", s, err)
	}
	if err := os.WriteFile(file, []byte("{not settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := loadSettings(file); err == nil || s.Screenshots != protocol.ScreenshotsOff {
		t.Errorf("settings that cannot be read: %+v, %v; want an error, with screenshots off", s, err)
	}
}

// TestTheSettingsStayAsTheyAreWhileASessionRuns checks that PUT
// /v1/settings is refused 409 while a session runs, leaving the settings in
// use and in the file as they were, so a session works with one setting
// from its start to its end; once it has ended, they are taken.
func TestTheSettingsStayAsTheyAreWhileASessionRuns(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	d, _ := pretend(t, "answer", quick)
	c := computerWith(t, func(ctx context.Context, _ *sessions.Session) (string, string) {
		<-ctx.Done()
		return protocol.OutcomeDone, ""
	})
	srv := httptest.NewServer(routes(d, c, holdVault(nil), Config{SettingsFile: file}))
	t.Cleanup(srv.Close)
	if status, body := send(t, srv, http.MethodPost, "/v1/sessions", sessionBody(t, "s1"), nil); status != http.StatusCreated {
		t.Fatalf("POST /v1/sessions: %d %s", status, body)
	}
	if status, body := send(t, srv, http.MethodPut, "/v1/settings", `{"screenshots": "off"}`, nil); status != http.StatusConflict || !strings.Contains(body, "s1") {
		t.Fatalf("settings while a session runs: %d %s", status, body)
	}
	if !d.Pictures() {
		t.Error("the settings refused were applied")
	}
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the settings refused were kept: %v", err)
	}
	if status, body := send(t, srv, http.MethodPost, "/v1/sessions/s1/stop", "", nil); status != http.StatusNoContent {
		t.Fatalf("stop the session: %d %s", status, body)
	}
	if status, body := send(t, srv, http.MethodPut, "/v1/settings", `{"screenshots": "off"}`, nil); status != http.StatusOK {
		t.Fatalf("settings once the session ended: %d %s", status, body)
	}
	if d.Pictures() {
		t.Error("the settings taken once the session ended were not applied")
	}
}
