// The Setup screen's routes: which model services the Console has a key
// for, and a key a person enters there, kept in a file on the Console's
// own computer.

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/speech"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// errNoKeysFile is the error of a key sent to a Console that keeps none,
// answered 409.
var errNoKeysFile = errors.New("this Console takes its keys from its settings: set CONSOLE_KEYS_FILE to enter them here")

// entered is where the keys a person enters are kept and checked: the key
// file, "" on a Console that takes none, and each service's address, by
// connector.
//
// The key file is a JSON object of a secret's name and its value, such as
// {"openai-api-key": "…"}: the form Comm Head's local vault reads, so on
// one person's computer the agent finds the key there too.
type entered struct {
	file   string
	urls   map[string]string
	saving sync.Mutex
}

// keysFrom is cfg with the keys of its key file in place of its own: what
// a person entered last wins over the settings the Console started with.
// No file yet changes nothing.
func keysFrom(cfg Config) (Config, error) {
	keys, err := readKeys(cfg.KeysFile)
	if err != nil {
		return cfg, fmt.Errorf("CONSOLE_KEYS_FILE: %w", err)
	}
	if k := keys[workflows.ModelKey(model.OpenAIConnector)]; k != "" {
		cfg.OpenAIKey = k
	}
	if k := keys[workflows.ModelKey(model.AnthropicConnector)]; k != "" {
		cfg.AnthropicKey = k
	}
	return cfg, nil
}

// readKeys reads the key file; none for no file, or for one not made yet.
func readKeys(file string) (map[string]string, error) {
	if file == "" {
		return nil, nil
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var keys map[string]string
	if err := json.Unmarshal(b, &keys); err != nil {
		return nil, fmt.Errorf("%s is not a list of names and values", file)
	}
	return keys, nil
}

// keep writes the secret name with value into the key file, beside what
// it holds: first to a file next to it, then renamed over it, so a crash
// never leaves half a file. Only the user the Console runs as reads it.
func (e *entered) keep(name, value string) error {
	e.saving.Lock()
	defer e.saving.Unlock()
	keys, err := readKeys(e.file)
	if err != nil {
		return err
	}
	if keys == nil {
		keys = map[string]string{}
	}
	keys[name] = value
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	next := e.file + ".next"
	if err := os.WriteFile(next, b, 0o600); err != nil {
		return err
	}
	return os.Rename(next, e.file)
}

// setupState answers what the Setup screen shows: whether keys are
// entered here, and which of the services it offers the Console has a key
// for.
func setupState(w http.ResponseWriter, e *entered, m *heldModels) {
	has := m.all()
	keys := map[string]bool{}
	for connector := range e.urls {
		_, keys[connector] = has[connector]
	}
	answer(w, http.StatusOK, map[string]any{"enter": e.file != "", "keys": keys})
}

// getSetup answers GET /api/setup with the Setup screen's state.
func getSetup(e *entered, m *heldModels) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		setupState(w, e, m)
		return nil
	}
}

// putKey answers PUT /api/setup/keys/{id}, {"key": "…"}: the key a person
// enters for the connector {id}. It is checked by listing the service's
// models with it, kept in the key file, and used by the Console from then
// on; OpenAI's key also turns speech into text. 200 with the state as GET
// /api/setup gives it; 400 for a key the service refuses, with its
// reason; 409 on a Console that keeps no keys.
func putKey(e *entered, m *heldModels) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		connector := r.PathValue("id")
		var in struct {
			Key string `json:"key"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		key := strings.TrimSpace(in.Key)
		address, ok := e.urls[connector]
		switch {
		case e.file == "":
			return errNoKeysFile
		case !ok:
			return &badRequest{fmt.Errorf("no key is entered here for %q, only for %s", connector, strings.Join(slices.Sorted(maps.Keys(e.urls)), " and "))}
		case key == "":
			return &badRequest{errors.New("the key is empty")}
		case strings.ContainsAny(key, " \t\r\n"):
			return &badRequest{errors.New("a key holds no space: paste the key alone")}
		}
		client, _ := model.For(connector, address, key)
		ctx, cancel := context.WithTimeout(r.Context(), modelsLimit)
		defer cancel()
		if _, err := client.Models(ctx); err != nil {
			return &badRequest{fmt.Errorf("the key was not taken: %w", err)}
		}
		if err := e.keep(workflows.ModelKey(connector), key); err != nil {
			return fmt.Errorf("keep the key: %w", err)
		}
		var sp *speech.Client
		if connector == model.OpenAIConnector {
			sp = speech.New(address, key)
		}
		m.set(connector, client, sp)
		setupState(w, e, m)
		return nil
	}
}
