// The instant commands: a few words a person says that name a shortcut or
// a scroll, as "new tab" or "scroll down", which Comm Head's own loop does
// at once on the window in front, with no model.

package commhead

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// instant is what one instant command does: the keys it presses, on a Mac
// and on the other systems, or the way it scrolls; and what the agent
// says it did.
type instant struct {
	mac, other []string
	scroll     string
	did        string
}

// instants are the instant commands by their words. Each only moves
// about or opens something, so none needs the person's approval; one that
// sends, saves, closes or changes what was written is left to the model.
// A single word such as "back" is not one: the microphone hears stray
// words, and one must not act.
var instants = map[string]instant{
	"new tab":         {mac: []string{"cmd", "t"}, other: []string{"ctrl", "t"}, did: "Opened a new tab."},
	"open a new tab":  {mac: []string{"cmd", "t"}, other: []string{"ctrl", "t"}, did: "Opened a new tab."},
	"open new tab":    {mac: []string{"cmd", "t"}, other: []string{"ctrl", "t"}, did: "Opened a new tab."},
	"next tab":        {mac: []string{"ctrl", "tab"}, other: []string{"ctrl", "tab"}, did: "Went to the next tab."},
	"previous tab":    {mac: []string{"ctrl", "shift", "tab"}, other: []string{"ctrl", "shift", "tab"}, did: "Went to the previous tab."},
	"go back":         {mac: []string{"cmd", "["}, other: []string{"alt", "left"}, did: "Went back."},
	"go forward":      {mac: []string{"cmd", "]"}, other: []string{"alt", "right"}, did: "Went forward."},
	"reload":          {mac: []string{"cmd", "r"}, other: []string{"ctrl", "r"}, did: "Reloaded the page."},
	"refresh":         {mac: []string{"cmd", "r"}, other: []string{"ctrl", "r"}, did: "Reloaded the page."},
	"reload the page": {mac: []string{"cmd", "r"}, other: []string{"ctrl", "r"}, did: "Reloaded the page."},
	"zoom in":         {mac: []string{"cmd", "="}, other: []string{"ctrl", "="}, did: "Zoomed in."},
	"zoom out":        {mac: []string{"cmd", "-"}, other: []string{"ctrl", "-"}, did: "Zoomed out."},
	"find on page":    {mac: []string{"cmd", "f"}, other: []string{"ctrl", "f"}, did: "Opened find."},
	"address bar":     {mac: []string{"cmd", "l"}, other: []string{"ctrl", "l"}, did: "Went to the address bar."},
	"scroll down":     {scroll: "down", did: "Scrolled down."},
	"scroll up":       {scroll: "up", did: "Scrolled up."},
}

// instantOf is the instant command the person's words name, if they name
// one and nothing more: "New tab.", "Go to the previous tab." and "please
// scroll down" do, "open a new tab and search for shoes" does not.
func instantOf(words string) (instant, bool) {
	w := strings.Trim(strings.ToLower(strings.TrimSpace(words)), ".!? ")
	for _, polite := range []string{"please ", "can you ", "could you "} {
		w = strings.TrimPrefix(w, polite)
	}
	w = strings.TrimSuffix(strings.TrimSuffix(w, " please"), ",")
	for _, move := range []string{"go to the ", "switch to the ", "go to ", "switch to "} {
		w = strings.TrimPrefix(w, move)
	}
	in, ok := instants[w]
	return in, ok
}

// instant does the person's words at once when they are an instant
// command, through the guard as any of the agent's actions, on the window
// in front, and tells the model it was done, so it knows with what is said
// next. It does nothing, and says so, when the words are no instant
// command, no window is in front but OpenSkydive's own, or the action
// failed: the model then takes the words as usual.
func (c *conversation) instant(ctx context.Context, words string) bool {
	in, ok := instantOf(words)
	if !ok {
		return false
	}
	a := c.a
	w, ok := frontWindow(a.answer(ctx, "find_windows", json.RawMessage(`{}`)).structured)
	if !ok {
		return false
	}
	keys := in.other
	if runtime.GOOS == "darwin" {
		keys = in.mac
	}
	tool, args, how := "send_shortcut", map[string]any{"keys": keys, "window_id": w.ID}, "pressed "+strings.Join(keys, "+")
	if in.scroll != "" {
		// The wheel turns over the middle of the window, a point on the
		// screen.
		tool, how = "scroll_view", "turned the wheel "+in.scroll
		args = map[string]any{"direction": in.scroll, "window_id": w.ID, "_points": "screen",
			"x": w.Bounds.X + w.Bounds.W/2, "y": w.Bounds.Y + w.Bounds.H/2}
	}
	input, err := json.Marshal(args)
	if err != nil || a.answer(ctx, tool, input).failed {
		return false
	}
	if _, err := a.guard.Emit(protocol.Event{Kind: protocol.KindMessage, Text: in.did}); err != nil {
		a.lg.Printf("write what the agent did: %v", err)
	}
	c.messages = append(c.messages, model.Message{Role: "user", Content: words},
		model.Message{Role: "assistant", Content: fmt.Sprintf("%s (I %s in window %d, %s.)", in.did, how, w.ID, w.App)})
	return true
}

// shownWindow is a window as find_windows lists it.
type shownWindow struct {
	ID     int64  `json:"window_id"`
	App    string `json:"app"`
	Bounds struct {
		X int `json:"x"`
		Y int `json:"y"`
		W int `json:"width"`
		H int `json:"height"`
	} `json:"bounds"`
	Focused bool `json:"focused"`
}

// frontWindow is the window in front, from find_windows' answer; none
// when no window is in front, or OpenSkydive's own is, where an instant
// command must never go.
func frontWindow(listed json.RawMessage) (shownWindow, bool) {
	var all struct {
		Windows []shownWindow `json:"windows"`
	}
	json.Unmarshal(listed, &all)
	for _, w := range all.Windows {
		if w.Focused {
			return w, !strings.EqualFold(w.App, "OpenSkydive")
		}
	}
	return shownWindow{}, false
}
