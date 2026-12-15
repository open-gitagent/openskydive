// The OpenAI connector: its models, and the paths its API is called at.
// Any service that speaks the same API is reached through it, at that
// service's address.

package model

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
)

const (
	// OpenAIConnector is the connector's name, as a definition's model
	// gives it before the colon: "openai:gpt-5.5".
	OpenAIConnector = "openai"
	// OpenAIAddress is the service's own address.
	OpenAIAddress = "https://api.openai.com"
)

// OpenAI returns a client of the OpenAI connector at address, such as
// OpenAIAddress, with the account's key.
func OpenAI(address, key string) *Client {
	c := client("OpenAI", "OpenAI's model", address, key, "/v1/chat/completions", openAIModels)
	c.live = "/v1/realtime"
	return c
}

// openAIModels lists the account's models (GET /v1/models), each by its
// id, in the order of their names: the service lists them in no order a
// person can pick from.
func openAIModels(ctx context.Context, c *Client) ([]Listed, error) {
	const what = "list OpenAI's models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.address+"/v1/models", nil)
	if err != nil {
		return nil, c.fail(what, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.do(req, &out); err != nil {
		return nil, c.fail(what, err)
	}
	if out.Data == nil {
		return nil, c.fail(what, errors.New("the answer held no list of models"))
	}
	models := make([]Listed, 0, len(out.Data))
	for _, m := range out.Data {
		models = append(models, Listed{ID: m.ID, Name: m.ID})
	}
	slices.SortFunc(models, func(a, b Listed) int { return strings.Compare(a.ID, b.ID) })
	return models, nil
}
