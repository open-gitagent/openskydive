// A recording made from a chat: what the chat's agent did, as its
// agent_did events keep it, made a stopped recording whose draft a person
// reviews, tries and saves as any recording's.

package console

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
)

// errNoChatRecording is the error of a session no recording can be made
// from as it stands.
var errNoChatRecording = errors.New("no workflow can be made from the session")

// reference finds a reference, as ⟪found_1⟫, or text that spells one.
var reference = regexp.MustCompile(`⟪[^⟪⟫]*⟫`)

// recordChat answers POST /api/sessions/{id}/recording: what the agent did
// in chat session id, each action that worked of each task, in order,
// made a stopped recording on the chat's computer, as if a person had
// recorded them, named {"name"} or, with none, after the chat. It is kept
// as any recording is, notes the chat it came from, and is answered 201.
// A session that is no chat, a chat whose agent is at a task (neither
// ended nor waiting for the person), and one whose agent did nothing a
// step can say are answered 409.
func recordChat(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name string `json:"name"`
		}
		if err := readBody(w, r, &in); err != nil {
			return err
		}
		ctx := r.Context()
		s, err := p.st.Session(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if s.WorkflowID != "" || s.TrialOf != "" {
			return fmt.Errorf("%w: %s plays a workflow, and only a chat's agent is saved as one", errNoChatRecording, s.ID)
		}
		if s.EndedAt.IsZero() {
			last, err := p.st.LastEventID(ctx, s.ID)
			if err != nil {
				return err
			}
			events, err := p.st.Events(ctx, s.ID, last-1)
			if err != nil {
				return err
			}
			if len(events) == 0 || events[0].Kind != protocol.KindAgentWaiting {
				return fmt.Errorf("%w: the chat's agent is at a task: save it once the task is done", errNoChatRecording)
			}
		}
		events, err := p.st.EventsOfKind(ctx, s.ID, protocol.KindAgentDid)
		if err != nil {
			return err
		}
		did := didIn(events)
		if len(did) == 0 {
			return fmt.Errorf("%w: the chat's agent did nothing on the screen a step can say", errNoChatRecording)
		}
		c, err := p.reg.Get(ctx, s.ComputerID)
		if err != nil {
			return err
		}
		system, _, err := p.recs.freshCheck(ctx, c)
		if err != nil {
			return err
		}
		ended := make(chan struct{})
		close(ended)
		now := time.Now().UTC()
		rec := &recorded{id: newID("rec_"), computer: c.ID, name: cmp.Or(in.Name, "From chat "+s.ID), system: system,
			rec: recordings.New(nil, nil, nil), ended: ended, startedAt: now, fromChat: s.ID}
		rec.mu.Lock()
		for _, e := range did {
			for _, a := range e.Did {
				a = asRecorded(a)
				rec.apply(change{Captured: &a}) // an action taken while recording is never refused
			}
		}
		rec.redraft()
		rec.stopped, rec.stoppedAt = true, now
		rec.mu.Unlock()
		p.recs.mu.Lock()
		p.recs.byID[rec.id] = rec
		p.recs.mu.Unlock()
		p.recs.keep(ctx, rec)
		return p.recs.answer(w, r, http.StatusCreated, rec)
	}
}

// asRecorded is an action of a chat's agent, or one a person's recording
// captured, as a recording takes it. A value holding a reference, one the
// guard made or text a page wrote, is the field's sealed input, as a
// password field's is, so the draft never types the one value the chat
// had, nor the secret a page named; and a reference in the texts its
// element is named by is a hidden value, so the draft says to name the
// element another way. A page's address holding one is no page, as the
// draft would open the value it stands for: the draft then opens nothing.
func asRecorded(a protocol.Captured) protocol.Captured {
	if reference.MatchString(a.Page) {
		a.Page = ""
	}
	if reference.MatchString(a.Value) {
		if a.Kind == protocol.CapturedSet || a.Kind == protocol.CapturedChoose {
			a.Value, a.Protected = "", true
		} else {
			a.Value = reference.ReplaceAllString(a.Value, protocol.Hidden)
		}
	}
	t := &a.Target
	for _, text := range []*string{&t.Window, &t.Name, &t.Label, &t.Placeholder, &t.Text} {
		*text = reference.ReplaceAllString(*text, protocol.Hidden)
	}
	return a
}
