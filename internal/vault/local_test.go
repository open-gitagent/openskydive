// Tests for the local vault: secrets read from a file on this computer.

package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// TestTheLocalVaultReadsItsFileAnewEachTime checks Local: a secret the
// file holds is given, one it does not is ErrNotFound with no value in the
// error, and a key written after Comm Head started is found, as a person
// enters one while it runs. Before any key is entered there is no file,
// which holds nothing and fails its test.
func TestTheLocalVaultReadsItsFileAnewEachTime(t *testing.T) {
	file := filepath.Join(t.TempDir(), "keys.json")
	v := NewLocal(file)
	if _, err := v.Read(t.Context(), []string{"openai-api-key"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no file yet: %v", err)
	}
	if err := v.Test(t.Context()); err == nil {
		t.Error("no file yet: the test passed")
	}
	if err := os.WriteFile(file, []byte(`{"openai-api-key":"oa-k3y"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := v.Read(t.Context(), []string{"openai-api-key"})
	if err != nil || got["openai-api-key"] != "oa-k3y" {
		t.Errorf("read: %v, %v", got, err)
	}
	if err := v.Test(t.Context()); err != nil {
		t.Errorf("test: %v", err)
	}
	_, err = v.Read(t.Context(), []string{"openai-api-key", "anthropic-api-key"})
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), `"anthropic-api-key"`) || strings.Contains(err.Error(), "k3y") {
		t.Errorf("a secret not held: %v", err)
	}
	if about := v.About(); about.Kind != protocol.VaultLocal || about.Address != file || about.SignIn != protocol.SignInNone {
		t.Errorf("about: %+v", about)
	}
	os.WriteFile(file, []byte(`not json`), 0o600)
	if _, err := v.Read(t.Context(), []string{"openai-api-key"}); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("a file that is not one: %v", err)
	}
}
