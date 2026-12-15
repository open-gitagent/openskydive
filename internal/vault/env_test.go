// Tests for the development vault: secrets from Comm Head's environment.

package vault_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/vault"
)

// TestTheEnvVaultReadsSecretsFromTheEnvironment checks that each secret is
// read from COMMHEAD_SECRET_ and its name in capitals with - as _, the
// variable's name in any capitals, as Windows reads it; and that the vault
// says what it is.
func TestTheEnvVaultReadsSecretsFromTheEnvironment(t *testing.T) {
	v := vault.NewEnv([]string{"PATH=/bin", "COMMHEAD_SECRET_OPENAI_API_KEY=sk-test", "commhead_secret_erp_password=hunter2"})
	got, err := v.Read(t.Context(), []string{"openai-api-key", "erp-password"})
	if err != nil {
		t.Fatal(err)
	}
	if got["openai-api-key"] != "sk-test" || got["erp-password"] != "hunter2" || len(got) != 2 {
		t.Errorf("read %v", got)
	}
	if err := v.Test(t.Context()); err != nil {
		t.Errorf("test: %v", err)
	}
	if a := v.About(); a.Kind != protocol.VaultEnv || a.SignIn != protocol.SignInNone {
		t.Errorf("about %+v", a)
	}
}

// TestTheEnvVaultNamesTheVariableItLacks checks that a secret not set is
// not found, named with the variable that would hold it, and that a vault
// with no secret at all fails its test.
func TestTheEnvVaultNamesTheVariableItLacks(t *testing.T) {
	v := vault.NewEnv([]string{"PATH=/bin"})
	_, err := v.Read(t.Context(), []string{"openai-api-key"})
	if !errors.Is(err, vault.ErrNotFound) || !strings.Contains(err.Error(), "COMMHEAD_SECRET_OPENAI_API_KEY") {
		t.Errorf("read: %v", err)
	}
	if err := v.Test(t.Context()); err == nil {
		t.Error("a vault with no secret passed its test")
	}
}
