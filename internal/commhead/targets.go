// POST /v1/targets: the target check. A workflow's targets are looked for
// on the screen as it is, through a guard that lets only reads go.

package commhead

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// targetsLimit is the longest a target check may take: under the time the
// Console waits for an answer, so a slow one is answered with why.
const targetsLimit = 25 * time.Second

// checkTargets answers POST /v1/targets: for each step of the workflow in
// the body that names a target, how the screen shows it now
// (runner.CheckTargets), 200. The values and rows are a session's, and
// are fitted and sealed as a session's are, so a sealed value comes back
// as its reference. Nothing is acted on: the guard is given the read
// permission alone, and no event is kept.
//
// It answers 400 for a body or a workflow that does not fit this
// computer, 409 while a session or a recording runs, as the screen is
// then theirs, 504 when the check takes too long, and 503 when the driver
// cannot be asked.
func checkTargets(rec *recorder, d guard.Driver, hv *heldVault) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := protocol.DecodeTargetCheck(r.Body)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, protocol.ErrTooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			fail(w, status, err)
			return
		}
		if err := rec.inUse(); err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), targetsLimit)
		defer cancel()
		wf, b, err := fitted(ctx, c.Workflow, c.Inputs, c.Rows, hv.get())
		var nf *noFit
		switch {
		case errors.As(err, &nf):
			fail(w, http.StatusBadRequest, err)
			return
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err)
			return
		}
		// A read asks no person and keeps no event; the guard still seals
		// every value on its way back.
		g, err := guard.New(d, guard.Rules{Permissions: []string{"read"}, Sealed: b.Sealed},
			func(context.Context, string, string) (protocol.Approval, error) {
				return protocol.Approval{}, errors.New("a target check asks no person")
			},
			func(e protocol.Event) (protocol.Event, error) { return e, nil })
		if err != nil {
			fail(w, http.StatusBadRequest, fmt.Errorf("the guard cannot take the workflow: %w", err))
			return
		}
		found, err := runner.CheckTargets(ctx, g, wf, b)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			fail(w, http.StatusGatewayTimeout, fmt.Errorf("the target check took longer than %s", targetsLimit))
			return
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err)
			return
		}
		for i := range found {
			found[i].Text = g.Scrub(found[i].Text)
		}
		answerJSON(w, http.StatusOK, protocol.TargetsFound{Steps: found})
	}
}
