// Telling people about a run that needs them: a short message to a
// chat's incoming webhook when a run ends needing a person, or failed.

package console

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// notifyLimit is how long a notification may take to be taken.
const notifyLimit = 10 * time.Second

// notifier sends a message to a webhook that takes {"text": ...}, as a
// chat's incoming webhook does, for each run that ends needing a person
// or failed, with a link to the run when the Console's own address is
// known.
type notifier struct {
	url     string // the webhook's address, which may hold its own secret: never logged
	console string // the Console's address as people open it, such as https://console.example.com; "" for no link
	st      keeper
	reg     *computers.Registry
	lg      *log.Logger
	client  *http.Client
	sending sync.WaitGroup
}

// newNotifier returns a notifier sending to url, its links to console.
func newNotifier(url, console string, st keeper, reg *computers.Registry, lg *log.Logger) *notifier {
	return &notifier{url: url, console: strings.TrimRight(console, "/"), st: st, reg: reg, lg: lg, client: &http.Client{Timeout: notifyLimit}}
}

// ended tells the webhook of session s, as it was kept on ending, when it
// needs a person or failed; a run done, stopped or left says nothing, nor
// does a trial of a recording's draft, whose person is watching it. It
// sends in the background, so a webhook slow to answer holds up no
// session; one not taken is logged.
func (n *notifier) ended(s store.Session) {
	var what string
	switch {
	case s.TrialOf != "":
		return
	case s.Outcome == protocol.OutcomeNeedsPerson:
		what = "A run needs a person"
	case s.Outcome == protocol.OutcomeFailed:
		what = "A run failed"
	default:
		return
	}
	n.sending.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), notifyLimit)
		defer cancel()
		text := fmt.Sprintf("%s: %s on %s. %s", what, n.runName(ctx, s), n.computerName(ctx, s), s.Reason)
		if n.console != "" {
			text += " " + n.console + "/#/sessions/" + s.ID
		}
		if err := n.send(ctx, text); err != nil {
			n.lg.Printf("session %s: the notification was not taken: %v", s.ID, err)
		}
	})
}

// wait waits for the notifications being sent, each at most notifyLimit.
func (n *notifier) wait() {
	n.sending.Wait()
}

// send posts text to the webhook.
func (n *notifier) send(ctx context.Context, text string) error {
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("make the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := n.client.Do(req)
	if err != nil {
		// The error names the address, which may hold the webhook's secret.
		return fmt.Errorf("the webhook could not be reached")
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("the webhook answered %s", res.Status)
	}
	return nil
}

// runName is the name of session s's workflow, or "a chat" for one of
// none.
func (n *notifier) runName(ctx context.Context, s store.Session) string {
	if s.WorkflowID == "" {
		return "a chat"
	}
	if v, err := n.st.WorkflowVersion(ctx, s.WorkflowID, s.WorkflowVersion); err == nil {
		return fmt.Sprintf("%q", v.Name)
	}
	return s.WorkflowID
}

// computerName is the name of session s's computer, or its id when it
// is gone.
func (n *notifier) computerName(ctx context.Context, s store.Session) string {
	if c, err := n.reg.Get(ctx, s.ComputerID); err == nil {
		return c.Name
	}
	return s.ComputerID
}
