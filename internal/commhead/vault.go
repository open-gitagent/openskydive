// The computer's vault: opening it from Comm Head's settings or from the
// Console's (PUT /v1/vault), kept so a restart finds them, and testing the
// connection to it (POST /v1/vault/test).

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/vault"
)

// heldVault is the vault Comm Head reads its secrets from now, nil for
// none, which the Console may change while Comm Head runs: each use asks
// for it then.
type heldVault struct {
	mu sync.Mutex
	v  vault.Vault
	// saving makes the Console's settings be kept and taken one at a time,
	// so the file and the vault in use never disagree.
	saving sync.Mutex
}

// holdVault holds v, nil for none.
func holdVault(v vault.Vault) *heldVault {
	return &heldVault{v: v}
}

// get is the vault now, nil for none.
func (h *heldVault) get() vault.Vault {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.v
}

// set makes v the vault, nil for none.
func (h *heldVault) set(v vault.Vault) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.v = v
}

// fromSettings is cfg with the vault the Console's settings s name. The
// ids come from s; a key, when s signs in with one, only from cfg, set on
// this computer: one missing is said by the setting that gives it. Signing
// in as the machine drops any key cfg holds, so the machine's identity is
// used.
func fromSettings(cfg Config, s protocol.VaultSettings) (Config, error) {
	key := s.SignIn == "key"
	cfg.Vault = s.Kind
	switch s.Kind {
	case protocol.VaultAzure:
		secret := cfg.Azure.ClientSecret
		if !key {
			secret = ""
		} else if secret == "" {
			return cfg, errors.New("this computer has no key for its Azure vault: set COMMHEAD_AZURE_CLIENT_SECRET where Comm Head runs")
		}
		tenant := s.TenantID
		if !key {
			tenant = ""
		}
		cfg.Azure = vault.AzureSettings{Address: s.Address, TenantID: tenant, ClientID: s.ClientID, ClientSecret: secret}
	case protocol.VaultAWS:
		aws := vault.AWSSettings{Region: s.Region}
		if key {
			aws.AccessKeyID, aws.SecretAccessKey = cfg.AWS.AccessKeyID, cfg.AWS.SecretAccessKey
			if aws.AccessKeyID == "" || aws.SecretAccessKey == "" {
				return cfg, errors.New("this computer has no key for its AWS vault: set COMMHEAD_AWS_ACCESS_KEY_ID and COMMHEAD_AWS_SECRET_ACCESS_KEY where Comm Head runs")
			}
		}
		cfg.AWS = aws
	}
	return cfg, nil
}

// errVaultFile is the error of a vault file that cannot be used: Comm Head
// then starts with no vault, as the Console can send it settings again,
// which it could not if Comm Head did not start.
var errVaultFile = errors.New("the vault file cannot be used")

// loadVault opens the vault Comm Head starts with: the one the Console
// last set, none included, kept in cfg.VaultFile, or else the one cfg
// names. A file that cannot be read, or whose settings cannot work here, is
// errVaultFile, naming the file.
func loadVault(cfg Config) (vault.Vault, error) {
	if cfg.VaultFile == "" {
		return openVault(cfg)
	}
	f, err := os.Open(cfg.VaultFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return openVault(cfg)
	case err != nil:
		return nil, fmt.Errorf("%w: %s: %w", errVaultFile, cfg.VaultFile, err)
	}
	defer f.Close()
	s, err := protocol.DecodeVaultSettings(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errVaultFile, cfg.VaultFile, err)
	}
	if s.Kind == "" {
		return nil, nil
	}
	c, err := fromSettings(cfg, s)
	if err == nil {
		var v vault.Vault
		if v, err = openVault(c); err == nil {
			return v, nil
		}
	}
	return nil, fmt.Errorf("%w: %s: %w", errVaultFile, cfg.VaultFile, err)
}

// setVault answers PUT /v1/vault: the Console's settings for this
// computer's vault, nothing secret, opened at once and kept in the vault
// file for the next start; {"kind": ""} takes the vault away. 200 with the
// vault as the health check shows it, or {"kind": ""} for none; 400 for
// settings that cannot work here, as a key sign-in with no key set.
func setVault(h *heldVault, cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := protocol.DecodeVaultSettings(r.Body)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		var v vault.Vault
		if s.Kind != "" {
			c, err := fromSettings(cfg, s)
			if err == nil {
				v, err = openVault(c)
			}
			if err != nil {
				fail(w, http.StatusBadRequest, err)
				return
			}
		}
		h.saving.Lock()
		defer h.saving.Unlock()
		if err := keepVault(cfg.VaultFile, s); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		h.set(v)
		about := protocol.Vault{}
		if v != nil {
			about = v.About()
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(about)
	}
}

// keepVault writes s to file, for the next start: no vault too, so a
// restart does not go back to the vault Comm Head was started with. It
// writes a file beside it first and renames it, so a crash never leaves
// half a file. Only the user Comm Head runs as reads it; it holds nothing
// secret.
func keepVault(file string, s protocol.VaultSettings) error {
	if err := keepJSON(file, s); err != nil {
		return fmt.Errorf("keep the vault settings: %w", err)
	}
	return nil
}

// openVault is the vault of the kind cfg names, nil for none: an Azure Key
// Vault or AWS Secrets Manager, reached as cfg says, or the development
// vault of Comm Head's own environment.
func openVault(cfg Config) (vault.Vault, error) {
	// Each case returns its adapter's own nil, never a nil pointer, which in
	// a vault.Vault would not be nil.
	switch cfg.Vault {
	case "":
		return nil, nil
	case protocol.VaultAzure:
		v, err := vault.NewAzure(cfg.Azure, nil)
		if err != nil {
			return nil, err
		}
		return v, nil
	case protocol.VaultAWS:
		v, err := vault.NewAWS(cfg.AWS, nil)
		if err != nil {
			return nil, err
		}
		return v, nil
	case protocol.VaultEnv:
		return vault.NewEnv(os.Environ()), nil
	case protocol.VaultLocal:
		if cfg.VaultKeys == "" {
			return nil, errors.New("the local vault has no file: set COMMHEAD_VAULT_KEYS")
		}
		return vault.NewLocal(cfg.VaultKeys), nil
	default:
		return nil, fmt.Errorf("vault %q: Comm Head knows azure, aws, env and local (COMMHEAD_VAULT)", cfg.Vault)
	}
}

// vaultTestLimit is how long Comm Head gives its vault's test: its calls to
// the vault's cloud (two to Azure, two to AWS after its metadata address)
// could take 30 seconds each, and the Console waits 45 for the answer, so
// a slow vault is reported as slow, not as a Comm Head that cannot be
// reached.
const vaultTestLimit = 40 * time.Second

// testVault answers POST /v1/vault/test: it signs in to v and checks that
// the vault lets this computer read, reading nothing back. Whether it
// connects is the answer, so the route answers 200 either way.
func testVault(h *heldVault) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := h.get()
		ctx, cancel := context.WithTimeout(r.Context(), vaultTestLimit)
		defer cancel()
		var result protocol.VaultTest
		if v == nil {
			result.Problem = "this computer has no vault: set one on the Console's Vault screen"
		} else if err := v.Test(ctx); err != nil {
			result.Problem = err.Error()
		} else {
			result.Connected = true
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	}
}
