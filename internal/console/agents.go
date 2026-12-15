// The handlers of /api/agents: saving an agent definition's versions, each
// with the model that runs it, listing them, and reading one.

package console

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/agents"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// maxAgent is the largest body an agent's save may have: its three files,
// each at most 256 KiB, and room around them.
const maxAgent = 1 << 20

// agentView is an agent definition's version as the Console answers it;
// the list leaves out its files.
type agentView struct {
	ID          string            `json:"id"`
	Version     int               `json:"version"`
	Name        string            `json:"name"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Model       string            `json:"model"`
	Harness     string            `json:"harness"`
	SavedAt     time.Time         `json:"saved_at"`
	Files       map[string]string `json:"files,omitempty"`
}

// agentViewOf is v as the Console answers it, with its files when files
// is true.
func agentViewOf(v store.AgentVersion, files bool) agentView {
	av := agentView{ID: v.AgentID, Version: v.Version, Name: v.Name, Label: v.Label, Description: v.Description,
		Model: v.Model, Harness: cmp.Or(v.Harness, protocol.HarnessGitagent), SavedAt: v.SavedAt}
	if files {
		av.Files = v.Files
	}
	return av
}

// agentBody is the body that saves an agent's version: the model that
// runs it, as "connector:name", the harness that runs it ("" for gitagent), its files by path,
// and, for a change, the version they were changed from.
type agentBody struct {
	From    int               `json:"from"`
	Model   string            `json:"model"`
	Harness string            `json:"harness"`
	Files   map[string]string `json:"files"`
}

// addAgent answers POST /api/agents: a new agent definition, saved as
// version 1.
func addAgent(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body agentBody
		if err := readBodyUpTo(w, r, &body, maxAgent); err != nil {
			return err
		}
		if body.From != 0 {
			return &badRequest{errors.New("a new agent has no version to change from: leave from out")}
		}
		return keepAgent(w, r, st, newID("a_"), 1, body)
	}
}

// saveAgent answers PUT /api/agents/{id}: the agent's next version, from
// the version the body says its files were changed from (409 when someone
// saved another since).
func saveAgent(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body agentBody
		if err := readBodyUpTo(w, r, &body, maxAgent); err != nil {
			return err
		}
		if body.From < 1 {
			return &badRequest{fmt.Errorf("from is %d: give the version the files were changed from", body.From)}
		}
		return keepAgent(w, r, st, r.PathValue("id"), body.From+1, body)
	}
}

// keepAgent saves body's files as version n of agent id, once they keep
// the agents' rules and name the model that runs them as a connector and
// a plain name, and answers it, 201. A name like "x@https://h/v1" is
// refused here, when it is saved, though Comm Head refuses it too.
func keepAgent(w http.ResponseWriter, r *http.Request, st keeper, id string, n int, body agentBody) error {
	runsOn := strings.TrimSpace(body.Model)
	if runsOn == "" {
		return &badRequest{errors.New("no model: name the model that runs the definition")}
	}
	if !protocol.PlainModel(runsOn) {
		return &badRequest{fmt.Errorf("model %q: %s", runsOn, protocol.ModelForm)}
	}
	harness := cmp.Or(body.Harness, protocol.HarnessGitagent)
	if harness != protocol.HarnessGitagent && harness != protocol.HarnessOwn && harness != protocol.HarnessLive {
		return &badRequest{fmt.Errorf("harness %q: give %q, %q or %q", body.Harness, protocol.HarnessGitagent, protocol.HarnessOwn, protocol.HarnessLive)}
	}
	d, err := agents.Check(body.Files)
	if err != nil {
		return &badRequest{fmt.Errorf("the agent's definition breaks a rule: %w", err)}
	}
	v, err := st.SaveAgent(r.Context(), store.AgentVersion{AgentID: id, Version: n, Name: d.Name, Label: d.Version,
		Description: d.Description, Model: runsOn, Files: body.Files, Harness: harness})
	if err != nil {
		return err
	}
	answer(w, http.StatusCreated, agentViewOf(v, true))
	return nil
}

// listAgents answers GET /api/agents: each agent's newest version, by
// name, without its files.
func listAgents(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		all, err := st.Agents(r.Context())
		if err != nil {
			return err
		}
		list := []agentView{}
		for _, v := range all {
			list = append(list, agentViewOf(v, false))
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// getAgent answers GET /api/agents/{id}: its newest version, with its
// files.
func getAgent(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		v, err := st.AgentVersion(r.Context(), r.PathValue("id"), 0)
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, agentViewOf(v, true))
		return nil
	}
}
