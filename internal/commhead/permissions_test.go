// Tests for the permission routes, with a pretend system.

package commhead

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// TestPermissionsAreSaidAndAskedFor checks GET /v1/permissions and POST
// /v1/permissions/{name}: the first says what the system allows; the
// second has the system ask for the one named and answers what is allowed
// then; a name that is no permission is refused and nothing is asked; a
// system that cannot ask says why.
func TestPermissionsAreSaidAndAskedFor(t *testing.T) {
	now := protocol.Permissions{Accessibility: true}
	var asked []string
	var failing error
	mux := http.NewServeMux()
	granted := func() protocol.Permissions { return now }
	mux.Handle("GET /v1/permissions", getPermissions(granted))
	mux.Handle("POST /v1/permissions/{name}", askPermission(granted, func(name string) error {
		asked = append(asked, name)
		now.Screen = failing == nil
		return failing
	}))
	call := func(method, path string) (int, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if status, body := call(http.MethodGet, "/v1/permissions"); status != http.StatusOK || body != `{"accessibility":true,"screen":false}` {
		t.Errorf("said: %d %s", status, body)
	}
	if status, body := call(http.MethodPost, "/v1/permissions/screen"); status != http.StatusOK || body != `{"accessibility":true,"screen":true}` {
		t.Errorf("asked: %d %s", status, body)
	}
	if status, body := call(http.MethodPost, "/v1/permissions/camera"); status != http.StatusBadRequest || !strings.Contains(body, `permission \"camera\"`) {
		t.Errorf("no such permission: %d %s", status, body)
	}
	failing = errors.New("no settings to open")
	if status, body := call(http.MethodPost, "/v1/permissions/accessibility"); status != http.StatusInternalServerError || !strings.Contains(body, "ask for accessibility: no settings to open") {
		t.Errorf("a system that cannot ask: %d %s", status, body)
	}
	if len(asked) != 2 || asked[0] != "screen" || asked[1] != "accessibility" {
		t.Errorf("asked for %v", asked)
	}
}
