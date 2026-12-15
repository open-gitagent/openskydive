// Tests for the vault on Comm Head: what its health check shows of it, and
// testing the connection.

package commhead

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/vault"
)

// acme is the vault the pretend vault says it is.
var acme = protocol.Vault{Kind: "azure", Address: "https://acme.vault.azure.net", SignIn: protocol.SignInAppCredentials}

// pretendVault is a vault in memory: its secrets by name; what every read
// says when signIn is not nil, as a vault whose sign-in fails; and what its
// connection test says, nil when it connects.
type pretendVault struct {
	secrets map[string]string
	signIn  error
	problem error
}

// Read gives each named secret, or says why it cannot: the sign-in, or the
// first secret the vault does not hold.
func (v pretendVault) Read(_ context.Context, names []string) (map[string]string, error) {
	if v.signIn != nil {
		return nil, v.signIn
	}
	values := map[string]string{}
	for _, name := range names {
		value, ok := v.secrets[name]
		if !ok {
			return nil, fmt.Errorf("secret %q: %w", name, vault.ErrNotFound)
		}
		values[name] = value
	}
	return values, nil
}

// Test says what the pretend vault was given to say.
func (v pretendVault) Test(context.Context) error { return v.problem }

// About is acme.
func (v pretendVault) About() protocol.Vault { return acme }

// TestHealthShowsTheVault checks that the health check shows which vault
// the computer reads its secrets from and how it signs in, and leaves the
// vault out on a computer that has none.
func TestHealthShowsTheVault(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(pretendVault{}), Config{Build: "v1.2.3"}))
	defer srv.Close()
	if h := readHealth(t, srv); h.Vault == nil || *h.Vault != acme {
		t.Errorf("health shows the vault %+v, want %+v", h.Vault, acme)
	}
	none := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3"}))
	defer none.Close()
	if _, body := get(t, none, "/v1/health", ""); bytes.Contains(body, []byte(`"vault"`)) {
		t.Errorf("a computer with no vault: health %s", body)
	}
}

// TestTheVaultTestSaysWhetherItConnects checks POST /v1/vault/test: a vault
// that connects, one that does not, with its reason, and a computer with no
// vault, which is told how to give it one.
func TestTheVaultTestSaysWhetherItConnects(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	refused := "sign in to Azure with the app's credentials: invalid_client: AADSTS7000215: Invalid client secret provided."
	for _, c := range []struct {
		name string
		v    vault.Vault
		want protocol.VaultTest
	}{
		{"a vault that connects", pretendVault{}, protocol.VaultTest{Connected: true}},
		{"a vault that refuses the sign-in", pretendVault{problem: errors.New(refused)}, protocol.VaultTest{Problem: refused}},
		{"no vault", nil, protocol.VaultTest{Problem: "this computer has no vault: set one on the Console's Vault screen"}},
	} {
		srv := httptest.NewServer(routes(d, noSessions(t), holdVault(c.v), Config{Build: "v1.2.3"}))
		status, body := send(t, srv, http.MethodPost, "/v1/vault/test", "", nil)
		srv.Close()
		var got protocol.VaultTest
		if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK || got != c.want {
			t.Errorf("%s: %d %s, want %+v", c.name, status, body, c.want)
		}
	}
}

// TestTheConsoleSetsTheVault checks PUT /v1/vault: settings that sign in as
// the machine are taken at once, shown by the health check and kept in the
// vault file; a key sign-in with no key on this computer is refused, saying
// which setting to add; and settings of no kind take the vault away and the
// file with it.
func TestTheConsoleSetsTheVault(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	file := filepath.Join(t.TempDir(), "vault.json")
	srv := httptest.NewServer(routes(d, noSessions(t), holdVault(nil), Config{Build: "v1.2.3", VaultFile: file}))
	defer srv.Close()
	status, got := send(t, srv, http.MethodPut, "/v1/vault", `{"kind": "aws", "region": "eu-west-1", "sign_in": "identity"}`, nil)
	if status != http.StatusOK || !strings.Contains(got, `"kind":"aws"`) {
		t.Fatalf("set: %d %s", status, got)
	}
	if h := readHealth(t, srv); h.Vault == nil || h.Vault.Kind != "aws" {
		t.Errorf("health shows the vault %+v", h.Vault)
	}
	if kept, err := os.ReadFile(file); err != nil || !strings.Contains(string(kept), `"region":"eu-west-1"`) {
		t.Errorf("the vault file holds %q, %v", kept, err)
	}
	status, got = send(t, srv, http.MethodPut, "/v1/vault", `{"kind": "azure", "address": "https://finance.vault.azure.net", "tenant_id": "t", "client_id": "c", "sign_in": "key"}`, nil)
	if status != http.StatusBadRequest || !strings.Contains(got, "COMMHEAD_AZURE_CLIENT_SECRET") {
		t.Errorf("a key sign-in with no key here: %d %s", status, got)
	}
	if status, got := send(t, srv, http.MethodPut, "/v1/vault", `{"kind": ""}`, nil); status != http.StatusOK {
		t.Errorf("no vault: %d %s", status, got)
	}
	if h := readHealth(t, srv); h.Vault != nil {
		t.Errorf("health still shows a vault %+v", h.Vault)
	}
	cfg := Config{VaultFile: file, Vault: "azure", Azure: vault.AzureSettings{Address: "https://started.vault.azure.net"}}
	if v, err := loadVault(cfg); err != nil || v != nil {
		t.Errorf("a restart after the vault was taken away found %+v, %v", v, err)
	}
}

// TestAStartFindsTheVaultTheConsoleSet checks that the vault file the
// Console's settings were kept in wins over the vault Comm Head was started
// with; that with no file, the started-with one is used; and that a file
// that cannot be read gives no vault, with why, naming the file.
func TestAStartFindsTheVaultTheConsoleSet(t *testing.T) {
	file := filepath.Join(t.TempDir(), "vault.json")
	cfg := Config{VaultFile: file, Vault: "azure", Azure: vault.AzureSettings{Address: "https://started.vault.azure.net"}}
	if v, err := loadVault(cfg); err != nil || v == nil || v.About().Kind != "azure" {
		t.Fatalf("with no file: %+v, %v", v, err)
	}
	if err := os.WriteFile(file, []byte(`{"kind": "aws", "region": "eu-west-1", "sign_in": "identity"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, err := loadVault(cfg); err != nil || v == nil || v.About().Kind != "aws" {
		t.Errorf("with the Console's file: %+v, %v", v, err)
	}
	if err := os.WriteFile(file, []byte(`{"kind": "aws", "regi`), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, err := loadVault(cfg); v != nil || err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("with a file cut short: %+v, %v; want no vault and why, naming the file", v, err)
	}
}
