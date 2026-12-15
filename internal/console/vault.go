// The handler of POST /api/computers/{id}/vault-test: asking a computer's
// Comm Head to test its vault.

package console

import (
	"context"
	"net/http"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// vaultTestLimit is how long a vault's test waits for a Comm Head, which
// gives its own test 40 seconds.
const vaultTestLimit = 45 * time.Second

// testVault answers POST /api/computers/{id}/vault-test: what the
// computer's Comm Head says of its vault (POST /v1/vault/test). A Comm Head
// that cannot be asked is the problem the answer gives, so the answer is
// always whether the vault connects and, when not, why. Nothing is kept:
// the Console never holds anything of a vault but what the health check
// shows.
func testVault(reg *computers.Registry) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		c, err := reg.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), vaultTestLimit)
		defer cancel()
		result, err := askCommHead[protocol.VaultTest](ctx, c, http.MethodPost, "/v1/vault/test", "vault's test")
		if err != nil {
			result = protocol.VaultTest{Problem: err.Error()}
		}
		answer(w, http.StatusOK, result)
		return nil
	}
}
