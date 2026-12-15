// The audit log: each change made through the Console kept as it is made,
// and GET /api/audit, which reads it back.

package console

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/store"
)

// auditShown is how many entries GET /api/audit answers, the newest.
const auditShown = 500

// auditWriter passes an answer on, keeping its status and the start of its
// body, for the audit log.
type auditWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

// WriteHeader keeps the answer's status and sends it on.
func (w *auditWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap gives the writer underneath, so what the server asks of it, such
// as closing the connection after a body too large, still reaches it.
func (w *auditWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Write keeps the start of the answer's body and sends it on.
func (w *auditWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.body.Len() < maxBody {
		w.body.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// audited answers with h and, when h made the change, keeps it in the audit
// log as action: done to the route's {id}, or else to the id its answer
// gives, with the answer's name and version, or its action, as its words,
// a trigger's workflow, and a chat's permission mode.
// A change h refused is not kept. The entry is kept even when the browser
// has gone meanwhile, as the change is made; one that cannot be kept is
// logged. tokenAsked says whether the Console asks for its access token,
// which says who made the change.
func audited(st keeper, lg *log.Logger, tokenAsked bool, action string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aw := &auditWriter{ResponseWriter: w}
		h.ServeHTTP(aw, r)
		if aw.status < 200 || aw.status > 299 {
			return
		}
		var answer struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Version  int    `json:"version"`
			Action   string `json:"action"`
			Workflow string `json:"workflow"`
			// Permissions is a chat's permission mode: whether its agent
			// asks a person before it sends or submits.
			Permissions string `json:"permissions"`
		}
		json.Unmarshal(aw.body.Bytes(), &answer) // an answer with no body, as a delete's, gives no words
		subject := cmp.Or(r.PathValue("id"), answer.ID)
		// With no words of its own, an answer that is another thing than
		// what was done to names it: the session a recording's try made.
		detail := cmp.Or(answer.Name, answer.Action)
		if detail == "" && answer.ID != subject {
			detail = answer.ID
		}
		switch {
		case answer.Version > 0:
			detail = fmt.Sprintf("%s, version %d", detail, answer.Version)
		case strings.HasPrefix(action, "trigger.") && answer.Workflow != "":
			// A trigger's id alone leads nowhere once it is revoked.
			detail = fmt.Sprintf("%s, workflow %s", detail, answer.Workflow)
		case answer.Permissions != "":
			detail = "permissions " + answer.Permissions
		}
		e := store.AuditEntry{Actor: actorOf(tokenAsked), Action: action, Subject: subject, Detail: detail}
		if err := st.AddAudit(context.WithoutCancel(r.Context()), e); err != nil {
			lg.Printf("%s %s was made, but not kept in the audit log: %v", e.Action, e.Subject, err)
		}
	})
}

// actorOf is who made a change, as far as the Console can tell: anyone
// holding its access token when it asks for one, or else anyone on this
// computer, as it then answers only there.
func actorOf(tokenAsked bool) string {
	if tokenAsked {
		return "the Console's access token"
	}
	return "a person on this computer"
}

// auditView is an audit entry as the Console answers it.
type auditView struct {
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Subject string    `json:"subject"`
	Detail  string    `json:"detail"`
}

// listAudit answers GET /api/audit: the audit log's newest entries, the
// newest first.
func listAudit(st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		entries, err := st.Audit(r.Context(), auditShown)
		if err != nil {
			return err
		}
		out := []auditView{}
		for _, e := range entries {
			out = append(out, auditView{At: e.At, Actor: e.Actor, Action: e.Action, Subject: e.Subject, Detail: e.Detail})
		}
		answer(w, http.StatusOK, out)
		return nil
	}
}
