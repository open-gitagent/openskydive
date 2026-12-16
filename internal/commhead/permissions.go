// GET /v1/permissions and POST /v1/permissions/{name}: what the system
// lets Comm Head do on this computer, and asking a person for one.

package commhead

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// getPermissions answers GET /v1/permissions with what granted says the
// system lets Comm Head do now. The driver is started by Comm Head, so the
// system lets it do the same.
func getPermissions(granted func() protocol.Permissions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(granted())
	}
}

// askPermission answers POST /v1/permissions/{name}: ask has the system
// ask the person at this computer for the permission name, "accessibility"
// or "screen", and show where it is granted. It answers the permissions as
// they are then, which is as before until the person has granted it. 400
// for a name that is neither.
func askPermission(granted func() protocol.Permissions, ask func(name string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name != protocol.PermissionAccessibility && name != protocol.PermissionScreen {
			fail(w, http.StatusBadRequest, fmt.Errorf("permission %q: want %s or %s", name, protocol.PermissionAccessibility, protocol.PermissionScreen))
			return
		}
		if err := ask(name); err != nil {
			fail(w, http.StatusInternalServerError, fmt.Errorf("ask for %s: %w", name, err))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(granted())
	}
}
