// The development vault: secrets from Comm Head's own environment, for
// trying the agent on a developer's computer without a cloud vault.

package vault

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// envPrefix starts the name of each variable the development vault reads.
const envPrefix = "COMMHEAD_SECRET_"

// Env is the development vault: the secrets set in Comm Head's environment
// as it started. Comm Head takes it only while it answers this computer
// alone, so it never serves a computer others reach.
type Env struct {
	secrets map[string]string // by variable name, in capitals
}

// NewEnv returns the development vault of environ, such as os.Environ().
// A variable's name is read in any capitals, as Windows reads it.
func NewEnv(environ []string) *Env {
	e := &Env{secrets: map[string]string{}}
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if name = strings.ToUpper(name); strings.HasPrefix(name, envPrefix) {
			e.secrets[name] = value
		}
	}
	return e
}

// envName is the variable that holds the secret name: COMMHEAD_SECRET_ and
// the name in capitals with each - as _, so "openai-api-key" is
// COMMHEAD_SECRET_OPENAI_API_KEY.
func envName(name string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// Read gives each named secret from its variable. The first not set ends
// it, naming the variable that would hold it.
func (e *Env) Read(_ context.Context, names []string) (map[string]string, error) {
	out := make(map[string]string, len(names))
	for _, n := range names {
		v, ok := e.secrets[envName(n)]
		if !ok {
			return nil, fmt.Errorf("secret %q (set %s): %w", n, envName(n), ErrNotFound)
		}
		out[n] = v
	}
	return out, nil
}

// Test checks that the environment holds a secret at all.
func (e *Env) Test(context.Context) error {
	if len(e.secrets) == 0 {
		return errors.New("no " + envPrefix + "… variable is set in Comm Head's environment")
	}
	return nil
}

// About says it is the development vault, which needs no sign-in.
func (e *Env) About() protocol.Vault {
	return protocol.Vault{Kind: protocol.VaultEnv, Address: "Comm Head's environment", SignIn: protocol.SignInNone}
}
