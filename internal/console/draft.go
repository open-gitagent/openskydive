// POST /api/workflows/draft: a workflow file drafted from a person's
// description by a model, read by the format before it is
// answered. Nothing is saved: the person reviews the file first.

package console

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// draftLimit is how long a draft may take: two answers of a model, at
	// most.
	draftLimit = 3 * time.Minute
	// maxDescription is the most characters of a description a draft
	// takes.
	maxDescription = 8000
)

// draftRules are what the model is told before it drafts: what a workflow
// is, and to keep to the example's format, which follows them.
const draftRules = `You write workflow files for a desktop agent. A workflow is a YAML file of steps that a program plays on a computer with no person watching. The program finds each element as a person sees it: by the title of its window, its role and the name a person reads on it.

The roles are those the program reads on the screen, the same on every system; use only these:
- button; link; menuitem; tab; checkbox; radio; slider.
- textbox: a field of one line, as a name or a search box.
- document: the editing area of an editor or a page, where text is typed over several lines, as Notepad's, which reads as document "Text editor".
- combobox: a dropdown, or a field that offers a list as it is typed into.
- list, listitem, tree, treeitem, table, row, cell, columnheader: lists, trees and tables, and their parts.
- text and heading: words shown that nothing acts on.
- window, dialog, group, toolbar, menu: what holds other elements.
A name is the words the element shows or is labelled with, as a person reads them; the case does not matter.

Write one workflow for the task the person describes.

- Answer with the YAML file alone.
- Keep exactly to the format of the example below: use only the fields it uses, spelled as it spells them.
- Give each step an id of lower-case words joined by "-", unique in the file, and an action: one plain sentence saying what the step does.
- A value that changes from one record to the next, when the task repeats its steps for many records, comes from a row: declare the rows input with its columns, play the steps for each row, and write the value as the example does.
- Never make rows of a value given once for a run: it is a text input, written "${{ inputs.<name> }}". A value the program can neither read nor be given, as today's date, is put by the app itself where it can be, as a key that types the date (press: {window: Notepad, keys: f5} in Notepad), or else is a text input; never a rows input.
- Never write a password or any other secret in the file.
- Name windows and elements by what the description says they show. Where it does not say, use the most likely label; a person checks every target on the computer before the workflow is used.

The example:

`

// draftCheck is what a draft's answer says of its targets: a model wrote
// them without the screen, so they are checked against a computer's (the
// target check) before the workflow plays.
const draftCheck = "Its targets are the agent's guesses, written without seeing the screen. Save it, then use Check the targets on New run, with the app open on a computer, to see each step's element found or not before it plays."

// fenced finds a file a model put in a code fence.
var fenced = regexp.MustCompile("(?s)```[a-zA-Z]*\\s*\\n(.*?)```")

// draftWorkflow answers POST /api/workflows/draft: a first draft of a
// workflow from {"description", "system", "model"}, the task in a
// person's words, the system it plays on, and the model that writes it,
// as "connector:name". The model is given the format's own example, and a draft the
// format refuses is sent back to it once with the format's problems.
//
// 200 with {"file", "problems", "check"}: the file, what the format still
// finds wrong with it, none for one ready to save, and how to check its
// targets on a computer. Nothing is saved, and its targets are guesses
// until checked there. 503 on a Console
// with no key for the model's service, 502 with the service's reason when
// it gives no answer.
func draftWorkflow(m *heldModels) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Description string `json:"description"`
			System      string `json:"system"`
			Model       string `json:"model"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		in.Description = strings.TrimSpace(in.Description)
		switch {
		case in.Description == "":
			return &badRequest{errors.New("a draft needs the task described in words")}
		case utf8.RuneCountInString(in.Description) > maxDescription:
			return &badRequest{fmt.Errorf("the description is longer than %d characters", maxDescription)}
		case in.System != "windows" && in.System != "darwin" && in.System != "linux":
			return &badRequest{fmt.Errorf("system %q: give windows, darwin or linux", in.System)}
		case in.Model == "":
			return &badRequest{errors.New("a draft is written by a model: name the model")}
		}
		client, name, err := m.named(in.Model)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), draftLimit)
		defer cancel()
		messages := []model.Message{
			{Role: "system", Content: draftRules + workflows.Example()},
			{Role: "user", Content: fmt.Sprintf("The computer's system: %s\n\nThe task:\n%s", in.System, in.Description)},
		}
		var file string
		var problems []string
		for try := 0; try < 2; try++ {
			reply, err := client.Complete(ctx, name, messages)
			if err != nil {
				return &modelFailed{err}
			}
			file = strings.TrimSpace(reply.Text)
			if m := fenced.FindStringSubmatch(reply.Text); m != nil {
				file = strings.TrimSpace(m[1])
			}
			file += "\n"
			problems = []string{}
			_, err = workflows.Parse([]byte(file))
			if err == nil {
				break
			}
			for line := range strings.SplitSeq(err.Error(), "\n") {
				problems = append(problems, line)
			}
			// Once more, with what the format found wrong.
			messages = append(messages, model.Message{Role: "assistant", Content: reply.Text},
				model.Message{Role: "user", Content: "The format refused the file:\n- " + strings.Join(problems, "\n- ") + "\n\nGive the whole file again, corrected."})
		}
		answer(w, http.StatusOK, map[string]any{"file": file, "problems": problems, "check": draftCheck})
		return nil
	}
}
