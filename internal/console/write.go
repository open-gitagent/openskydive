// POST /api/recordings/{id}/write: a model improves a stopped
// recording's draft (ADR 0017). It is sent the steps, the sample row and
// what the screen showed around each action, and may answer only
// operations code defines; each is checked against that evidence by
// recordings.Rewrite, applied only when proven, and undone by a person.

package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// maxWritten is the most operations of an answer that are tried.
	maxWritten = 30
	// maxAround is the most characters of the screen around one action
	// the agent is sent: enough to see the form, not the whole page.
	maxAround = 1200
)

// writeRules are what the agent is told before it reads a recording.
const writeRules = `You improve a workflow that a program made from what a person did on a computer. A program plays the workflow with no person watching, once for each row of a rows file: the person recorded it with one sample row, and it must work for every row, not only the sample.

You are given the steps (each with its id and what it does), the rows' columns with the sample row's values, and for each step its evidence: the actions the person made, the screen around each just before it, and the lines that changed just after ("~ role \"name\": \"old\" → \"new\"" changed, "+ ..." appeared, "- ..." went).

You may answer ONLY operations from this list, as one JSON array, at most 30. Nothing else you write is used.
- {"op":"delete","step":"<id>","why":"..."}: a step that should not be in the workflow at all.
- {"op":"merge","steps":["<id>",...],"into":{"step":"<id of one of them>","value":"<value>"},"why":"..."}: several steps in a row that together put one value into one field (a month, a year and a day pressed in a calendar) become one step that puts that value in that field. The value is the final text the evidence shows the field holding, or the column whose sample value is exactly that text, written "${{ row.<column> }}".
- {"op":"bind","step":"<id>","field":"value" or "name","column":"<column>","why":"..."}: the step's value, or its element's name, is the sample row's value of that column, so each row uses its own.
- {"op":"check","step":"<id>","shows":{"line":"<a line of this step's changes, copied exactly>"},"why":"..."} or "shows":{"step":"<id of a step whose element to read>"}: after the step, the screen must show what the evidence shows.
- {"op":"restart","why":"..."}: each row starts where the first did, when a row ends on another screen than it starts on.
- {"op":"note","step":"<id>","text":"..."}: something a person should look at; it changes nothing.

Rules:
- You may not invent an element, a value or a step. Every element and value you name must be in the steps or the evidence you were given.
- Every operation is checked by code against the evidence, and refused when the evidence does not prove it. A guess is refused.
- A value that comes from the sample row is named by its column, never written as text: written as text, row 2 would get row 1's value.
- A value shown as ⟪...⟫ is hidden from you: never write one as a value.
- Answer [] when nothing should change.

Your whole answer is that JSON array, starting with [ and ending with ]: no words before or after it, no code fence, no object around it. Each item is one object with the keys its operation shows, each id a string copied from the steps, such as "set-account-name", never a number. For example: [{"op":"bind","step":"set-account-name","field":"value","column":"account_name","why":"It is the sample row's account_name."}]`

// writeRecording answers POST /api/recordings/{id}/write: the model
// {"model"} reads the stopped recording's steps, sample row and
// evidence, and its answer's operations are applied where code can prove
// them (recordings.Rewrite); 200 with {"applied", "skipped", "action"},
// each applied one with its number to undo it by, each skipped one with
// code's reason. One the format does not have is dropped, and only the
// first maxWritten are tried.
//
// Nothing secret is sent: a sealed column's sample value is its reference
// and what looks like a secret is hidden, in the evidence as the
// recording keeps it and in the steps' words here. 400 while it records
// or with no draft, 503 on a Console with no key for the model's service,
// 502 when the service fails or the model answers no list.
func writeRecording(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := p.recs.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		var in struct {
			Model string `json:"model"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		rec.mu.Lock()
		stopped, draft, asked := rec.stopped, rec.draft, rec.rec.Copy()
		rec.mu.Unlock()
		switch {
		case !stopped || draft == nil:
			return &badRequest{errors.New("an agent improves a draft: stop the recording first, and fix what stops its draft")}
		case in.Model == "":
			return &badRequest{errors.New("a draft is improved by a model: name the model")}
		}
		client, name, err := p.models.named(in.Model)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), draftLimit)
		defer cancel()
		reply, err := client.Complete(ctx, name, []model.Message{{Role: "system", Content: writeRules}, {Role: "user", Content: unsecret(evidenceFor(asked))}})
		if err != nil {
			return &modelFailed{err}
		}
		ops, err := listIn[recordings.Op](reply.Text)
		if err != nil {
			return &modelFailed{fmt.Errorf("the agent answered no list of operations the Console can read: %w", err)}
		}
		ops = slices.DeleteFunc(ops, func(op recordings.Op) bool { return !slices.Contains(writeOps, op.Op) })
		ops = ops[:min(len(ops), maxWritten)]
		rec.mu.Lock()
		went, err := rec.apply(change{Rewrite: ops})
		rec.mu.Unlock()
		if err != nil {
			return &badRequest{err}
		}
		p.recs.keep(r.Context(), rec)
		applied, skipped := []recordings.Applied{}, []recordings.Applied{}
		for _, a := range went {
			if a.N > 0 {
				applied = append(applied, a)
			} else {
				skipped = append(skipped, a)
			}
		}
		answer(w, http.StatusOK, map[string]any{"applied": applied, "skipped": skipped,
			"action": fmt.Sprintf("%d changes made, %d refused", len(applied), len(skipped))})
		return nil
	}
}

// writeOps are the operations an answer may hold.
var writeOps = []string{recordings.OpDelete, recordings.OpMerge, recordings.OpBind, recordings.OpCheck, recordings.OpRestart, recordings.OpNote}

// undoWritten answers POST /api/recordings/{id}/write/{n}/undo: the
// applied operation numbered n is undone, the others left in force, and
// the draft made again; 200 with the recording, 400 for a number no
// operation in force has.
func undoWritten(h *recordingsHeld) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil {
			return &badRequest{fmt.Errorf("change %q: give its number", r.PathValue("n"))}
		}
		rec.mu.Lock()
		_, err = rec.apply(change{Undo: n})
		rec.mu.Unlock()
		if err != nil {
			return &badRequest{err}
		}
		h.keep(r.Context(), rec)
		return h.answer(w, r, http.StatusOK, rec)
	}
}

// evidenceFor is what the agent is sent of recording r: its steps, by id
// with their words, its columns with the sample row's plain cells, a
// sealed one as its reference, and each step's evidence, as JSON so a
// line can be copied exactly.
func evidenceFor(r *recordings.Recording) string {
	var b strings.Builder
	b.WriteString("The steps, in order (id: what it does):\n")
	for _, s := range r.Steps() {
		fmt.Fprintf(&b, "- %s: %s\n", s.ID, s.Action)
	}
	b.WriteString("\nThe rows' columns, with the sample row the person typed:\n")
	sample, sealed := r.Sample(), r.Sealed()
	for _, c := range r.Columns() {
		if slices.Contains(sealed, c) {
			fmt.Fprintf(&b, "- %s = %s (sealed: you see only its reference)\n", c, workflows.Reference(c))
			continue
		}
		fmt.Fprintf(&b, "- %s = %q\n", c, sample[c])
	}
	if len(r.Columns()) == 0 {
		b.WriteString("(none: the workflow takes no rows)\n")
	}
	type action struct {
		Kind    string          `json:"did"`
		On      protocol.Target `json:"on"`
		Value   string          `json:"value,omitempty"`
		Around  string          `json:"around,omitempty"`
		Changes []string        `json:"changes,omitempty"`
	}
	type evidence struct {
		Step    string   `json:"step"`
		Actions []action `json:"actions"`
	}
	var all []evidence
	for _, e := range r.Evidence() {
		ev := evidence{Step: e.Step}
		for _, c := range e.Actions {
			a := action{Kind: c.Kind, On: c.Target, Value: c.Value}
			if c.Evidence != nil {
				a.Around, a.Changes = cut(c.Evidence.Around, maxAround), c.Evidence.Changes
			}
			ev.Actions = append(ev.Actions, a)
		}
		all = append(all, ev)
	}
	var js bytes.Buffer
	enc := json.NewEncoder(&js)
	enc.SetEscapeHTML(false) // a line is copied as it is: no > for an arrow's angle
	enc.SetIndent("", " ")
	enc.Encode(all)
	b.WriteString("\nThe evidence of each step:\n")
	b.Write(js.Bytes())
	return b.String()
}

// cut is text of at most n characters, the rest left out.
func cut(text string, n int) string {
	if runes := []rune(text); len(runes) > n {
		return string(runes[:n]) + " …"
	}
	return text
}
