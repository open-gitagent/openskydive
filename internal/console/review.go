// POST /api/recordings/{id}/review: a stopped recording's draft read by a
// model before a person saves it, for steps that would fail or do
// wrong when played. Its suggestions are kept only when they are a delete
// of a step the recording has, or a note: an agent never changes a value,
// which it could make up, and a person accepts or leaves each.

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/recordings"
)

// maxReviewed is the most suggestions a review answers.
const maxReviewed = 10

// reviewRules are what the review agent is told before it reads a draft.
const reviewRules = `You review a workflow a person recorded on a computer, before they save it. The workflow is a YAML file of steps a program plays with no person watching: each step finds an element by its window, role and name, then clicks it, puts a value in it or presses keys.
Find the steps that would fail or do wrong when played: a click on something that only shows text or holds other elements; a step that does again what the one just before it did; a value that is empty where the person surely typed or picked one; a step on a page that no earlier step moved the form to; a check that wants a value the field no longer holds.
Answer with a JSON list alone, at most 10, each {"step": "<the step's id>", "kind": "delete" or "note", "why": "<one plain sentence>"}:
- "delete" only for a step that should not be in the workflow at all;
- "note" for anything else a person should look at, saying what to do. Never suggest a value: you do not know what the person typed.
Your whole answer is that JSON array, starting with [ and ending with ]: no words before or after it, no code fence, no object around it. Each item has exactly those three keys, each a string; "step" is an id copied from the workflow, such as "click-search", never a number.
Answer [] when nothing looks wrong. For example: [{"step": "click-search", "kind": "note", "why": "The search may find more than one account: check its result."}]`

// hidden is what a value that looks secret is sent to the review agent
// as.
const hidden = "[a value that looks secret, not shown]"

// reviewed is one of the review agent's suggestions: the step's id and
// place in the recording, delete or note, and why.
type reviewed struct {
	Step string `json:"step"`
	At   int    `json:"at"`
	Kind string `json:"kind"`
	Why  string `json:"why"`
}

// reviewRecording answers POST /api/recordings/{id}/review: the stopped
// recording's draft, with what it already finds wrong, read by the model
// {"model"}; 200 with {"suggestions"}, each one a delete of a step the
// recording has or a note, others left out. 400 while it records or with
// no draft, 503 on a Console with no key for the model's service, 502
// when the service fails.
func reviewRecording(h *recordingsHeld, m *heldModels) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rec, err := h.get(r.Context(), r.PathValue("id"))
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
		stopped, draft, steps := rec.stopped, rec.draft, rec.rec.Steps()
		rec.mu.Unlock()
		switch {
		case !stopped || draft == nil:
			return &badRequest{errors.New("a review reads a draft: stop the recording first, and fix what stops its draft")}
		case in.Model == "":
			return &badRequest{errors.New("a review is made by a model: name the model")}
		}
		client, name, err := m.named(in.Model)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), draftLimit)
		defer cancel()
		var found []string
		for _, p := range draft.Problems {
			found = append(found, fmt.Sprintf("- %s: %s", p.Step, p.Text))
		}
		ask := "The workflow:\n" + draft.Text
		if len(found) > 0 {
			ask += "\nWhat its own checks found already:\n" + strings.Join(found, "\n")
		}
		reply, err := client.Complete(ctx, name, []model.Message{{Role: "system", Content: reviewRules}, {Role: "user", Content: unsecret(ask)}})
		if err != nil {
			return &modelFailed{err}
		}
		all, err := listIn[reviewed](reply.Text)
		if err != nil {
			return &modelFailed{fmt.Errorf("the review agent answered no list of suggestions the Console can read: %w", err)}
		}
		answer(w, http.StatusOK, map[string]any{"suggestions": keptSuggestions(all, steps)})
		return nil
	}
}

// unsecret is text with each value that looks secret (guard.SecretsIn)
// put as hidden, wherever it is: a value typed into a field the screen did
// not mark as a password, such as a key pasted into a plain box, is in the
// draft as itself, and must not reach a model.
func unsecret(text string) string {
	for _, s := range guard.SecretsIn(text) {
		text = strings.ReplaceAll(text, s, hidden)
	}
	return text
}

// listIn is the list of T a model's answer gives, found as a model may
// write it: alone, in a code fence, among words that hold brackets of
// their own ("steps [3] and [5]"), under a key of an object
// ({"suggestions": [...]}), or escaped as a string inside one
// ({"response": "[{\"step\": ...}]"}). A list of objects is taken, the
// first that holds a T, before an empty one its words mention ("I would
// answer []"); an item that is no T, as one whose id is a number, is left
// out. The error says what was wrong: the first item that is no T, or how
// an answer with no list begins.
func listIn[T any](text string) ([]T, error) {
	var empty bool
	var bad error
	for _, l := range jsonLists(text) {
		var all []T
		for i, raw := range l {
			var item T
			if err := json.Unmarshal(raw, &item); err != nil {
				bad = cmp.Or(bad, fmt.Errorf("item %d of its list: %w", i+1, err))
				continue
			}
			all = append(all, item)
		}
		switch {
		case len(all) > 0:
			return all, nil
		case len(l) == 0:
			empty = true
		}
	}
	switch {
	case empty:
		return []T{}, nil
	case bad != nil:
		return nil, bad
	}
	return nil, fmt.Errorf("it holds no JSON list of objects; it begins %q", cut(strings.TrimSpace(text), 120))
}

// jsonLists are the JSON lists of objects in text, in order: each from a
// "[" that starts one, and, in a JSON string found in text, those its
// words hold once unescaped. A list of anything but objects, as "[3]" in
// words, is none.
func jsonLists(text string) [][]json.RawMessage {
	var out [][]json.RawMessage
	for i := 0; i < len(text); i++ {
		if text[i] != '[' && text[i] != '"' {
			continue
		}
		d := json.NewDecoder(strings.NewReader(text[i:]))
		if text[i] == '"' {
			var inner string
			if d.Decode(&inner) == nil {
				out = append(out, jsonLists(inner)...)
				i += int(d.InputOffset()) - 1
			}
			continue
		}
		var l []json.RawMessage
		if d.Decode(&l) != nil || slices.ContainsFunc(l, func(raw json.RawMessage) bool { return raw[0] != '{' }) {
			continue
		}
		out = append(out, l)
		i += int(d.InputOffset()) - 1
	}
	return out
}

// keptSuggestions are those of all that a person may take: a delete or a
// note of a step among steps, by its place there, at most maxReviewed;
// anything else in the answer is left out.
func keptSuggestions(all []reviewed, steps []recordings.Step) []reviewed {
	kept := []reviewed{}
	for _, s := range all {
		at := slices.IndexFunc(steps, func(st recordings.Step) bool { return st.ID == s.Step })
		if at < 0 || s.Kind != "delete" && s.Kind != "note" || strings.TrimSpace(s.Why) == "" {
			continue
		}
		s.At = at
		kept = append(kept, s)
		if len(kept) == maxReviewed {
			break
		}
	}
	return kept
}
