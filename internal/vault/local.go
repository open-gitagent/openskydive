// The local vault: secrets in a file on this computer, for a person who
// runs the Console and Comm Head on their own computer and enters the
// model's key on the Console's Setup screen.

package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Local is the local vault: the secrets in one file, a JSON object of
// each secret's name and value, such as {"openai-api-key": "…"}. The
// Console on the same computer writes it. Comm Head takes it only while it
// answers this computer alone.
type Local struct {
	file string
}

// NewLocal returns the local vault of file.
func NewLocal(file string) *Local {
	return &Local{file: file}
}

// held reads the file's secrets. It is read at each call, so a key a
// person enters while Comm Head runs is found. No file holds nothing: no
// key was entered yet.
func (l *Local) held() (map[string]string, error) {
	b, err := os.ReadFile(l.file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the key file: %w", err)
	}
	var secrets map[string]string
	if err := json.Unmarshal(b, &secrets); err != nil {
		return nil, fmt.Errorf("read the key file %s: it is not a list of names and values", l.file)
	}
	return secrets, nil
}

// Read gives each named secret from the file. The first it does not hold
// ends it.
func (l *Local) Read(_ context.Context, names []string) (map[string]string, error) {
	secrets, err := l.held()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(names))
	for _, n := range names {
		v, ok := secrets[n]
		if !ok {
			return nil, fmt.Errorf("secret %q (enter it on the Console's Setup screen): %w", n, ErrNotFound)
		}
		out[n] = v
	}
	return out, nil
}

// Test checks that the file holds a secret at all.
func (l *Local) Test(context.Context) error {
	secrets, err := l.held()
	if err != nil {
		return err
	}
	if len(secrets) == 0 {
		return errors.New("no key was entered yet: enter one on the Console's Setup screen")
	}
	return nil
}

// About says it is the local vault and names its file; it needs no
// sign-in.
func (l *Local) About() protocol.Vault {
	return protocol.Vault{Kind: protocol.VaultLocal, Address: l.file, SignIn: protocol.SignInNone}
}
