// What the system lets a computer's Comm Head do, and asking the person at
// that computer for a permission: both passed on to its Comm Head.

package console

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// permissionsLimit is how long Comm Head is given to say or ask: the
// system answers at once, or Comm Head is not answering.
const permissionsLimit = 15 * time.Second

// permissions answers GET /api/computers/{id}/permissions with what the
// computer's system lets its Comm Head do (GET /v1/permissions), and POST
// /api/computers/{id}/permissions/{name} by having it ask the person there
// for the one named (POST /v1/permissions/{name}): the answer is the
// permissions as they are then. A Comm Head that cannot be asked, or is
// too old to know the route, is a 502.
func permissions(reg *computers.Registry) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		c, err := reg.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		path := "/v1/permissions"
		if r.Method == http.MethodPost {
			path += "/" + url.PathEscape(r.PathValue("name"))
		}
		ctx, cancel := context.WithTimeout(r.Context(), permissionsLimit)
		defer cancel()
		got, err := askCommHead[protocol.Permissions](ctx, c, r.Method, path, "permissions")
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, got)
		return nil
	}
}
