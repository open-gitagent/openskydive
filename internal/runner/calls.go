// The runner's calls to the driver: sending one, reading its answer, and
// what becomes of a call that failed.

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// toolError is a tool that ran and failed: the driver's own answer, such
// as "no window 11" or its check before submit refusing an action.
// notHeld says the action was sent but did not take: the element does not
// hold what it was given. notReached says a click was sent but did not
// reach its element, as one that landed on something over it. gone says
// its element is gone from its window, as one the page replaced.
type toolError struct {
	tool, text                string
	notHeld, notReached, gone bool
}

// Error is the tool's name and what it said.
func (e *toolError) Error() string { return e.tool + ": " + e.text }

// miss is a screen that does not show what a step looks for, or not as the
// step wants it: no such window or element, a field that holds another
// value, a button not enabled yet. A read a moment later may show it.
// lost is whether what the step acts on is not there at all, which the
// agent may find on a screen that differs from the recording.
type miss struct {
	why  string
	lost bool
	// tab is a tab behind a browser window's tab in front that shows
	// what the step looks for; nil when none does.
	tab *tabIn
}

// Error says what the screen did not show.
func (m *miss) Error() string { return m.why }

// untaken is a set that was sent but did not take, the field reading
// otherwise after it: the agent may get the value in another way.
type untaken struct{ why string }

// Error says what the field reads instead.
func (u *untaken) Error() string { return u.why }

// notYet reports an error a later read of the screen may clear: a miss, or
// a read the driver could not make, as when a window closes between being
// listed and being read. Any other, such as a call the guard refused, ends
// the step at once.
func notYet(err error) bool {
	var m *miss
	var t *toolError
	return errors.As(err, &m) || errors.As(err, &t)
}

// call sends one tool call and reads the structured part of its answer
// into out, unless out is nil. A tool that ran and failed gives a
// *toolError. An error of Call itself comes back as it is: Comm Head's
// already names the call.
//
// A call is never sent twice, not even one that never reached the driver
// (ErrNotSent): Comm Head's driver has already sent that again while it
// could, and through the guard a second send would be recorded twice, and
// asked of a person twice.
func (p *player) call(ctx context.Context, tool string, args map[string]any, out any) error {
	raw, err := p.d.Call(ctx, tool, args)
	if err != nil {
		return err
	}
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError    bool            `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("%s: read its answer: %w", tool, err)
	}
	if r.IsError {
		var text []string
		for _, c := range r.Content {
			if c.Type == "text" {
				text = append(text, c.Text)
			}
		}
		var said struct {
			Held    *bool `json:"held"`
			Reached *bool `json:"reached"`
			Gone    bool  `json:"gone"`
		}
		json.Unmarshal(r.Structured, &said) // an answer with no structured part says nothing more
		return &toolError{tool, strings.TrimSpace(strings.Join(text, "\n")),
			said.Held != nil && !*said.Held, said.Reached != nil && !*said.Reached, said.Gone}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(r.Structured, out); err != nil {
		return fmt.Errorf("%s: read its answer: %w", tool, err)
	}
	return nil
}

// act sends an action in window in, which is never sent twice once the
// driver may have had it. When the driver stopped before it answered, the
// action may have happened, and playing on would act on a screen nobody
// knows: the session ends.
//
// The window is kept as the last one acted in, even when the action
// fails, as it may still have happened there; pickWindow prefers it among
// windows alike. An open step acts in no window yet (window{}), which
// forgets the last until it says which window it opened.
func (p *player) act(ctx context.Context, in window, tool string, args map[string]any) error {
	return p.actInto(ctx, in, tool, args, nil)
}

// actInto is act, the structured part of its answer read into out unless
// out is nil.
func (p *player) actInto(ctx context.Context, in window, tool string, args map[string]any, out any) error {
	p.lastWindow, p.acted = in.ID, true
	err := p.call(ctx, tool, args, out)
	if errors.Is(err, ErrDriverStopped) {
		return &end{protocol.OutcomeFailed, err.Error() + ": it may have acted, so the session ends"}
	}
	return err
}

// window is one window as find_windows lists it, with its tabs when it
// is a browser's whose extension answers for it.
type window struct {
	ID    int64  `json:"window_id"`
	App   string `json:"app"`
	Title string `json:"title"`
	Tabs  []tab  `json:"tabs"`
}

// tab is one tab of a browser window: its id, its page's title and
// address, and whether it is the one in front.
type tab struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Address string `json:"address"`
	Active  bool   `json:"active"`
}

// windows lists the windows on the screen, front to back. The first list
// of a session, before any action, is the windows open before it started.
func (p *player) windows(ctx context.Context) ([]window, error) {
	var r struct {
		Windows []window `json:"windows"`
	}
	err := p.call(ctx, "find_windows", map[string]any{}, &r)
	if err == nil && p.before == nil && p.lastWindow == 0 && !p.acted {
		p.before = map[int64]bool{}
		for _, w := range r.Windows {
			p.before[w.ID] = true
		}
	}
	return r.Windows, err
}

// item is one line of a read of a window, as read_window's structured
// part gives it.
type item struct {
	// Token is the element's token, such as "s4:2"; "" for a line nothing
	// can act on.
	Token string `json:"token"`
	Role  string `json:"role"`
	// Name and Value are as the line shows them: on one line, and cut
	// with "…" when too long, though a field's value is given whole.
	Name   string   `json:"name"`
	Value  string   `json:"value"`
	ID     string   `json:"id"`
	States []string `json:"states"`
	// Label, Placeholder and Text are the words of the label beside the
	// element, the hint it shows while empty, and its own words, when the
	// read gives them: other ways to find it than its name.
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
	Text        string `json:"text"`
	Depth       int    `json:"depth"`
	// Parent is the index of the item this one sits under; -1 at the top,
	// and for every item of a read with a query.
	Parent int `json:"parent"`
}

// reading is one read of a window.
type reading struct {
	// Omitted is how many lines the read left out, past its limit.
	Omitted int    `json:"omitted"`
	Items   []item `json:"items"`
}

// wholeRead is the most lines a read asks for when one cut at the
// driver's usual limit left a step's element out: as many as a page's
// reader gives.
const wholeRead = 5000

// read reads window w, keeping to the elements that hold query when it is
// not "", with names and values given whole as far as the driver allows.
func (p *player) read(ctx context.Context, w window, query string) (*reading, error) {
	return p.readUpTo(ctx, w, query, 0)
}

// readUpTo is read giving at most limit lines; the driver's usual number
// for 0.
func (p *player) readUpTo(ctx context.Context, w window, query string, limit int) (*reading, error) {
	args := map[string]any{"window_id": w.ID, "full_text": true}
	if query != "" {
		args["query"] = query
	}
	if limit > 0 {
		args["max_elements"] = limit
	}
	var r reading
	if err := p.call(ctx, "read_window", args, &r); err != nil {
		return nil, err
	}
	return &r, nil
}
