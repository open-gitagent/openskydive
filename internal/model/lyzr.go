// The Lyzr connector: the account's Studio agents, which stand in for
// models, and the paths Lyzr's API is called at.

package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

const (
	// LyzrConnector is the connector's name, as a definition's model gives
	// it before the colon: "lyzr:6740c2e5f1a9b3d2e8c41f07".
	LyzrConnector = "lyzr"
	// LyzrAddress is the service's own address.
	LyzrAddress = "https://agent-prod.studio.lyzr.ai"
)

// Lyzr returns a client of the Lyzr connector at address, such as
// LyzrAddress, with the account's key. A Studio agent is asked as a model
// is: its id given as the model's name.
func Lyzr(address, key string) *Client {
	return client("Lyzr", "Lyzr's agent", address, key, "/v4/chat/completions", lyzrAgents)
}

// lyzrAgents lists the account's Studio agents (GET /v3/agents/).
func lyzrAgents(ctx context.Context, c *Client) ([]Listed, error) {
	const what = "list Lyzr's agents"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.address+"/v3/agents/", nil)
	if err != nil {
		return nil, c.fail(what, err)
	}
	req.Header.Set("x-api-key", c.key)
	req.Header.Set("Accept", "application/json")
	var raw json.RawMessage
	if err := c.do(req, &raw); err != nil {
		return nil, c.fail(what, err)
	}
	// Lyzr answers a bare list, each agent's id in _id.
	var out []struct {
		ID          string `json:"_id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Model       string `json:"model"`
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) || json.Unmarshal(raw, &out) != nil {
		return nil, c.fail(what, errors.New("the answer held no list of agents"))
	}
	agents := make([]Listed, 0, len(out))
	for _, a := range out {
		agents = append(agents, Listed{ID: a.ID, Name: a.Name, Description: a.Description, Model: a.Model})
	}
	return agents, nil
}
