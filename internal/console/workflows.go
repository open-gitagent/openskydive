// The handlers of /api/workflows: saving a workflow's versions, listing
// the workflows, and reading a version.

package console

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// maxWorkflow is the largest body a workflow's save may have.
const maxWorkflow = 1 << 20

// errWorkflowNameTaken is the error of a workflow saved under the name
// another workflow has, as two computers may not share a name either.
var errWorkflowNameTaken = errors.New("another workflow has this name")

// naming holds a workflow's name check and its save together, so two saves
// at once cannot both take one name. It holds within one Console: the
// store does not refuse the name.
var naming sync.Mutex

// workflowView is a workflow's version as the Console answers it; the
// list leaves out its file and the workflow read from it.
type workflowView struct {
	ID          string    `json:"id"`
	Version     int       `json:"version"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	SavedAt     time.Time `json:"saved_at"`
	File        string    `json:"file,omitempty"`
	// Workflow is the file as the format reads it, its inputs and its
	// steps in the format's own names, for a page to show; nil for a file
	// saved under rules the format has since changed.
	Workflow *workflows.Workflow `json:"workflow,omitempty"`
}

// workflowViewOf is v as the Console answers it, with its file and the
// workflow read from it when file is true.
func workflowViewOf(v store.WorkflowVersion, file bool) workflowView {
	wv := workflowView{ID: v.WorkflowID, Version: v.Version, Name: v.Name, Description: v.Description, SavedAt: v.SavedAt}
	if file {
		wv.File = v.File
		wv.Workflow, _ = workflows.Parse([]byte(v.File)) // read when saved; nil if the rules changed since
	}
	return wv
}

// unreadable is the error of saved workflow version v that the format's
// rules, changed since it was saved, now refuse with err: it names each
// step and what to fix, as quoting a value YAML reads otherwise.
func unreadable(v store.WorkflowVersion, err error) error {
	return fmt.Errorf("workflow %s version %d no longer reads under the format's rules: open it, fix each line below and save it as a new version:\n%w",
		v.WorkflowID, v.Version, err)
}

// addWorkflow answers POST /api/workflows: a new workflow, its file the
// body's {"file"}, saved as version 1. With {"recording"}, the file is
// that recording's draft: the first save makes the workflow, and each save
// after it is that workflow's next version, refused as saveWorkflow does
// when nothing changed.
func addWorkflow(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			File      string `json:"file"`
			Recording string `json:"recording"`
		}
		if err := readBodyUpTo(w, r, &body, maxWorkflow); err != nil {
			return err
		}
		if body.Recording == "" {
			return keepWorkflow(w, r, p.st, newID("w_"), 1, body.File)
		}
		rec, err := p.recs.get(r.Context(), body.Recording)
		if err != nil {
			return err
		}
		rec.mu.Lock()
		id, n := rec.savedAs, 1
		rec.mu.Unlock()
		if id == "" {
			id = newID("w_")
		} else {
			was, err := p.st.WorkflowVersion(r.Context(), id, 0)
			if err != nil {
				return err
			}
			if was.File == body.File {
				return &badRequest{fmt.Errorf("nothing changed since version %d", was.Version)}
			}
			n = was.Version + 1
		}
		v, err := saveWorkflowFile(r, p.st, id, n, body.File)
		if err != nil {
			return err
		}
		rec.mu.Lock()
		rec.savedAs = v.WorkflowID
		rec.mu.Unlock()
		p.recs.keep(r.Context(), rec)
		answer(w, http.StatusCreated, workflowViewOf(v, true))
		return nil
	}
}

// saveWorkflow answers PUT /api/workflows/{id}: the workflow's next
// version, from the body's {"from", "file"}: from is the version the file
// was changed from, so a version someone saved since is never saved over
// (409). The same file as that version is refused (400), so saving twice
// makes no versions that differ in nothing.
func saveWorkflow(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			From int    `json:"from"`
			File string `json:"file"`
		}
		if err := readBodyUpTo(w, r, &body, maxWorkflow); err != nil {
			return err
		}
		if body.From < 1 {
			return &badRequest{fmt.Errorf("from is %d: give the version the file was changed from", body.From)}
		}
		id := r.PathValue("id")
		was, err := st.WorkflowVersion(r.Context(), id, body.From)
		if err != nil {
			return err
		}
		if was.File == body.File {
			return &badRequest{fmt.Errorf("nothing changed since version %d", body.From)}
		}
		return keepWorkflow(w, r, st, id, body.From+1, body.File)
	}
}

// keepWorkflow saves file as version n of workflow id once it parses, and
// answers it, 201.
func keepWorkflow(w http.ResponseWriter, r *http.Request, st keeper, id string, n int, file string) error {
	v, err := saveWorkflowFile(r, st, id, n, file)
	if err != nil {
		return err
	}
	answer(w, http.StatusCreated, workflowViewOf(v, true))
	return nil
}

// saveWorkflowFile saves file as version n of workflow id once it parses
// and its name, in any capitals, is no other workflow's, and returns the
// version kept.
func saveWorkflowFile(r *http.Request, st keeper, id string, n int, file string) (store.WorkflowVersion, error) {
	wf, err := workflows.Parse([]byte(file))
	if err != nil {
		return store.WorkflowVersion{}, &badRequest{fmt.Errorf("the workflow breaks a rule: %w", err)}
	}
	naming.Lock()
	defer naming.Unlock()
	all, err := st.Workflows(r.Context())
	if err != nil {
		return store.WorkflowVersion{}, err
	}
	for _, other := range all {
		if other.WorkflowID != id && strings.EqualFold(other.Name, wf.Name) {
			return store.WorkflowVersion{}, fmt.Errorf("%w: %q is workflow %s: give this one another name, or change that one", errWorkflowNameTaken, other.Name, other.WorkflowID)
		}
	}
	return st.SaveWorkflow(r.Context(), store.WorkflowVersion{WorkflowID: id, Version: n, Name: wf.Name, Description: wf.Description, File: file})
}

// listWorkflows answers GET /api/workflows: each workflow's newest
// version, by name, without its file.
func listWorkflows(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		all, err := st.Workflows(r.Context())
		if err != nil {
			return err
		}
		list := []workflowView{}
		for _, v := range all {
			list = append(list, workflowViewOf(v, false))
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// getWorkflow answers GET /api/workflows/{id}, its newest version, and
// GET /api/workflows/{id}/versions/{n}, with its file.
func getWorkflow(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		n, err := versionIn(r)
		if err != nil {
			return err
		}
		v, err := st.WorkflowVersion(r.Context(), r.PathValue("id"), n)
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, workflowViewOf(v, true))
		return nil
	}
}

// versionIn is the version a path names ({n}), 0 for the newest when it
// names none.
func versionIn(r *http.Request) (int, error) {
	text := r.PathValue("n")
	if text == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		return 0, &badRequest{fmt.Errorf("version %q: give a number from 1", text)}
	}
	return n, nil
}
