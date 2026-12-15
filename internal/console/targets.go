// POST /api/computers/{id}/targets: the target check of a saved workflow
// on a computer, asked of its Comm Head.

package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// maxTargets is the largest answer to a target check the Console reads: a
// line or two for each step.
const maxTargets = 1 << 20

// checkTargets answers POST /api/computers/{id}/targets: how the
// computer's screen shows the target of each step of a saved workflow
// now, with nothing acted on. The body names the workflow and its version
// (the newest when left out) and gives the values and rows a session of
// it would be given, as POST /api/sessions takes them; they are sent to
// the computer and never kept.
//
// Values that do not fit the workflow are answered 400 before the
// computer is asked, a computer in use 409 with its reason, and any other
// refusal of its Comm Head 502.
func checkTargets(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			Workflow string              `json:"workflow"`
			Version  int                 `json:"version"`
			Inputs   map[string]string   `json:"inputs"`
			Rows     []map[string]string `json:"rows"`
			RowsCSV  string              `json:"rows_csv"`
		}
		if err := readBodyUpTo(w, r, &body, protocol.MaxSession); err != nil {
			return err
		}
		ctx := r.Context()
		rows := body.Rows
		if body.RowsCSV != "" {
			if len(rows) > 0 {
				return &badRequest{errors.New("give rows or rows_csv, not both")}
			}
			var err error
			if rows, err = rowsFromCSV(body.RowsCSV); err != nil {
				return &badRequest{err}
			}
		}
		c, err := p.reg.Get(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		v, err := p.st.WorkflowVersion(ctx, body.Workflow, body.Version)
		if err != nil {
			return err
		}
		wf, err := workflows.Parse([]byte(v.File))
		if err != nil {
			return fmt.Errorf("read workflow %s version %d: %w", v.WorkflowID, v.Version, err)
		}
		if _, err := wf.Bind(body.Inputs, rows); err != nil {
			return &badRequest{err}
		}
		check := protocol.TargetCheck{Version: protocol.Version, Inputs: body.Inputs, Rows: rows,
			Workflow: protocol.Workflow{ID: v.WorkflowID, Version: v.Version, File: v.File}}
		status, reply, err := callCommHeadUpTo(ctx, c, http.MethodPost, "/v1/targets", check, maxTargets)
		switch {
		case err != nil:
			return err
		case status == http.StatusConflict:
			return fmt.Errorf("%w: %s", errBusy, reasonIn(reply))
		case status == http.StatusNotFound:
			return &commHeadRefused{"check the targets", http.StatusText(status), "it is too old to check them: update it"}
		case status != http.StatusOK:
			return &commHeadRefused{"check the targets", http.StatusText(status), reasonIn(reply)}
		}
		var found protocol.TargetsFound
		if err := json.Unmarshal(reply, &found); err != nil {
			return &commHeadFailed{fmt.Errorf("read the computer's Comm Head's answer: %w", err)}
		}
		answer(w, http.StatusOK, found)
		return nil
	}
}
