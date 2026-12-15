// Tests for testing a computer's vault from the Console, against a pretend
// Comm Head.

package console

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// vaultCommHead is a pretend Comm Head whose vault test answers result,
// asking for token.
func vaultCommHead(t *testing.T, result protocol.VaultTest, token string) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(access.Require("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/vault/test" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "missing or wrong access token", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(result)
	})))
	t.Cleanup(srv.Close)
	return srv
}

// TestAVaultTestPassesOnWhatTheComputerSays checks POST
// /api/computers/{id}/vault-test: it answers what the computer's Comm Head
// says of its vault, asked with the computer's access token; a Comm Head
// that refuses the token, or cannot be reached, is the problem it answers;
// and a computer it does not have is not found.
func TestAVaultTestPassesOnWhatTheComputerSays(t *testing.T) {
	srv := startConsole(t, "")
	refused := `secret "commhead-connection-test": not allowed to read it: Forbidden (ForbiddenByRbac)`
	gone := httptest.NewTLSServer(http.NotFoundHandler())
	gone.Close()
	for i, c := range []struct {
		name, address, token string
		want                 protocol.VaultTest
	}{
		{"a vault that connects", vaultCommHead(t, protocol.VaultTest{Connected: true}, "ch-token").URL, "ch-token",
			protocol.VaultTest{Connected: true}},
		{"a vault that refuses", vaultCommHead(t, protocol.VaultTest{Problem: refused}, "ch-token").URL, "ch-token",
			protocol.VaultTest{Problem: refused}},
		{"a Comm Head that refuses the token", vaultCommHead(t, protocol.VaultTest{Connected: true}, "ch-token").URL, "old-token",
			protocol.VaultTest{Problem: "the computer's Comm Head refused the access token"}},
		{"a Comm Head that cannot be reached", gone.URL, "ch-token",
			protocol.VaultTest{Problem: "the computer's Comm Head could not be reached"}},
	} {
		pin := "" // the certificate presented when added
		if c.address == gone.URL {
			pin = pinOf(gone) // none is presented: it is given
		}
		pc := add(t, srv, fmt.Sprintf(`{"name": "pc %d", "address": %q, "access_token": %q, "cert_sha256": %q}`, i, c.address, c.token, pin))
		status, body := do(t, srv, http.MethodPost, "/api/computers/"+pc.ID+"/vault-test", "")
		got := decode[protocol.VaultTest](t, body)
		if status != http.StatusOK || got.Connected != c.want.Connected || !strings.HasPrefix(got.Problem, c.want.Problem) {
			t.Errorf("%s: %d %s, want %+v", c.name, status, body, c.want)
		}
	}
	if status, body := do(t, srv, http.MethodPost, "/api/computers/c_0000000000000000/vault-test", ""); status != http.StatusNotFound {
		t.Errorf("no such computer: %d %s", status, body)
	}
}
