// The Console's model services: its client of each connector it has a key
// for, a model found by the name a person gives it, and the handler of
// GET /api/models, what the services offer for a person to bind an agent
// definition to.

package console

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/speech"
)

// keySettings names, for each connector the Console calls, the setting
// that gives it the account's key.
var keySettings = map[string]string{
	model.OpenAIConnector:    "CONSOLE_OPENAI_KEY",
	model.AnthropicConnector: "CONSOLE_ANTHROPIC_KEY",
	model.LyzrConnector:      "CONSOLE_LYZR_KEY",
}

// errNoModelKey is the error of a route that asks a model service the
// Console was given no key for, answered 503.
var errNoModelKey = errors.New("the Console has no key for the model service")

// modelFailed is a call to a model service that failed, answered 502: the
// Console is fine, the service is not.
type modelFailed struct{ err error }

// Error says which call failed and the service's reason.
func (m *modelFailed) Error() string { return m.err.Error() }

// Unwrap gives the call's own error, so a cancelled one is still found.
func (m *modelFailed) Unwrap() error { return m.err }

// models are the Console's clients of the model services, by connector:
// one for each connector it was given a key for.
type models map[string]*model.Client

// heldModels are the Console's clients of the model services and of the
// speech service (nil with no key for it) as they are now: those it
// started with a key for, and those a person entered a key for since.
type heldModels struct {
	mu     sync.RWMutex
	models models
	speech *speech.Client
}

// named finds the model ref among the clients held now, as models.named
// says.
func (h *heldModels) named(ref string) (*model.Client, string, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.models.named(ref)
}

// all are the clients held now, by connector.
func (h *heldModels) all() models {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return maps.Clone(h.models)
}

// hears is the speech service's client held now; nil for none.
func (h *heldModels) hears() *speech.Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.speech
}

// set takes c as the client of connector from now on, and sp as the
// speech service's when it is not nil.
func (h *heldModels) set(connector string, c *model.Client, sp *speech.Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.models == nil {
		h.models = models{}
	}
	h.models[connector] = c
	if sp != nil {
		h.speech = sp
	}
}

// modelClients are the clients of the connectors cfg holds a key for.
func modelClients(cfg Config) models {
	m := models{}
	if cfg.OpenAIKey != "" {
		m[model.OpenAIConnector] = model.OpenAI(cfg.OpenAIURL, cfg.OpenAIKey)
	}
	if cfg.AnthropicKey != "" {
		m[model.AnthropicConnector] = model.Anthropic(cfg.AnthropicURL, cfg.AnthropicKey)
	}
	if cfg.LyzrKey != "" {
		m[model.LyzrConnector] = model.Lyzr(cfg.LyzrURL, cfg.LyzrKey)
	}
	return m
}

// named finds the model a person named as "connector:name", such as
// "openai:gpt-5.5": its service's client, and its name there. A name not
// in that form, or of a connector the Console does not call, is a bad
// request; a connector it has no key for says which setting gives one.
func (m models) named(ref string) (*model.Client, string, error) {
	connector, name, ok := protocol.SplitModel(ref)
	if !ok {
		return nil, "", &badRequest{fmt.Errorf("the model %q: %s", ref, protocol.ModelForm)}
	}
	if c, ok := m[connector]; ok {
		return c, name, nil
	}
	setting, ok := keySettings[connector]
	if !ok {
		return nil, "", &badRequest{fmt.Errorf("the model %q: the Console asks no connector %q, only %s",
			ref, connector, strings.Join(slices.Sorted(maps.Keys(keySettings)), ", "))}
	}
	return nil, "", fmt.Errorf("%w %q: set %s", errNoModelKey, connector, setting)
}

// modelsLimit is how long listing what the services offer waits for them:
// a list is quick, or the service is not answering.
const modelsLimit = 30 * time.Second

// offered is what one connector's service offers to run an agent, or
// Problem saying why it could not be listed.
type offered struct {
	Connector string         `json:"connector"`
	Models    []model.Listed `json:"models"`
	Problem   string         `json:"problem,omitempty"`
}

// listModels answers GET /api/models with what each connector the Console
// has a key for offers, in the order of the connectors' names. A service
// that cannot be listed says why in its place, so the others are still
// shown. 503 on a Console with no model service's key.
func listModels(held *heldModels) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		m := held.all()
		if len(m) == 0 {
			return fmt.Errorf("%w: set one of %s", errNoModelKey, strings.Join(slices.Sorted(maps.Values(keySettings)), ", "))
		}
		ctx, cancel := context.WithTimeout(r.Context(), modelsLimit)
		defer cancel()
		all := []offered{}
		for _, connector := range slices.Sorted(maps.Keys(m)) {
			o := offered{Connector: connector, Models: []model.Listed{}}
			listed, err := m[connector].Models(ctx)
			if err != nil {
				o.Problem = err.Error()
			} else if listed != nil {
				o.Models = listed
			}
			all = append(all, o)
		}
		answer(w, http.StatusOK, all)
		return nil
	}
}
