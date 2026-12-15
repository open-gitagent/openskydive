// What the agent did, kept as a recording keeps a person's actions: for a
// step it took over, or for a person's task in a chat. Each element it
// acted on is named by what its reads of the window named it, so a person
// can make the actions a workflow's.

package commhead

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// did is what the agent did for one step, or for one task of a chat: the
// elements its reads named, by token, the window as it last read it, and
// its actions in order.
//
// A step's actions are kept whole or not at all: once the agent makes an
// action no step can say, as keys typed with type_keys, a batch, or a
// click on a point, nothing is kept for the step, as a fix that left that
// action out would be missing a step the agent needed. A chat's are made a
// workflow's draft that a person reviews and tries before it is saved, so
// it keeps more kinds (an app opened, text typed or pasted into a field,
// keys typed into a window whose field has the focus, the pointer rested
// on an element, each action of a batch), and an action no step can say
// is left out alone.
type did struct {
	on     bool // a step is taken over, or a chat's task runs: its actions are kept
	chat   bool // a chat's task
	unsaid bool // a step's agent made an action no step can say: none are kept
	// scrub is a value as the guard lets it leave: a sealed value, or one
	// it found sensitive, as its reference.
	scrub func(string) string
	named map[string]protocol.Target
	// windowOf is the window id of the read that named each token.
	windowOf map[string]int
	// focus is the token of the element with the keyboard focus, as the
	// last read of its window or the agent's last action on an element
	// gave it; "" when neither says.
	focus string
	// pageOf is, by window id, the address of the page a browser window
	// showed as the agent last read it, without its query or fragment.
	pageOf  map[int]string
	seen    string // the window as the agent last read it, an element a line
	actions []protocol.Captured
}

// fieldRoles are the roles of the elements keys typed into their window
// are kept as typed into, when one has the focus: a field takes the keys
// as its text, where a button or a window's own keys (a calculator's)
// would not.
var fieldRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "spinbutton": true, "document": true}

// keep takes in one call the agent made: a read's elements, each by its
// token, or an action. A call that failed did nothing, as the guard or the
// driver refused it, and is left out; but for a chat's batch that stopped
// part-way, whose steps before the one it stopped at ran (batch).
func (d *did) keep(tool string, input, structured json.RawMessage, failed bool) {
	if !d.on || d.unsaid {
		return // nothing taken over, or a step already lost
	}
	if d.chat && tool == "run_batch" {
		d.batch(input, structured, failed)
		return
	}
	if failed {
		return
	}
	if tool == "read_window" {
		d.read(structured)
		return
	}
	if guard.ReadTool(tool) {
		return
	}
	a, ok := d.action(tool, input)
	switch {
	case ok:
		d.actions = append(d.actions, a)
	case !d.chat:
		d.unsaid, d.actions = true, nil
	}
}

// batch takes in a chat's batch step by step, each as a call of its own:
// every step of a batch that ran whole, or of one that failed those
// before the step it stopped at, as the driver says. A batch that failed
// and says no such step, as one the guard refused, ran none. A read in a
// batch gives no elements, as the driver answers a batch with its marks
// alone, so an action on an element only it named is left out.
func (d *did) batch(input, structured json.RawMessage, failed bool) {
	var b struct {
		Steps []struct {
			Tool string          `json:"tool"`
			Args json.RawMessage `json:"args"`
		} `json:"steps"`
	}
	if json.Unmarshal(input, &b) != nil {
		return
	}
	ran := len(b.Steps)
	if failed {
		var marks struct {
			StoppedAt int `json:"stopped_at"`
		}
		json.Unmarshal(structured, &marks)
		ran = min(max(marks.StoppedAt-1, 0), ran)
	}
	for _, s := range b.Steps[:ran] {
		d.keep(guard.StepTool(s.Tool), s.Args, nil, false)
	}
}

// action is a call of tool with the arguments input as a recording keeps
// a person's action, or false when no step can say it: an action on an
// element no read named among them.
func (d *did) action(tool string, input json.RawMessage) (protocol.Captured, bool) {
	var args struct {
		Token     string   `json:"element_token"`
		Window    int      `json:"window_id"`
		Value     *string  `json:"value"`
		Text      *string  `json:"text"`
		Key       string   `json:"key"`
		Keys      []string `json:"keys"`
		Modifiers []string `json:"modifiers"`
		Button    string   `json:"button"`
		Count     int      `json:"count"`
		Name      string   `json:"name"`
		URLs      []string `json:"urls"`
		Expect    []any    `json:"expect"`
	}
	if json.Unmarshal(input, &args) != nil {
		return protocol.Captured{}, false
	}
	if d.chat && tool == "open_app" {
		return d.opened(args.Name, args.URLs)
	}
	if d.chat && tool == "type_keys" && args.Token == "" && args.Text != nil {
		// Keys typed into a window go to what has its focus: kept as typed
		// into a field known to have it, else left out.
		f, ok := d.named[d.focus]
		if !ok || args.Window == 0 || d.windowOf[d.focus] != args.Window || !fieldRoles[f.Role] {
			return protocol.Captured{}, false
		}
		return protocol.Captured{Kind: protocol.CapturedSet, Target: f, Matches: 1, Value: d.scrub(*args.Text), Typed: true,
			Page: d.pageOf[args.Window]}, true
	}
	t, ok := d.named[args.Token]
	if !ok {
		return protocol.Captured{}, false
	}
	if tool != "hover_element" {
		d.focus = args.Token // pressed, filled or typed into, it has the focus
	}
	// An action the agent gave expect may send or submit, as the driver
	// refuses such an action without it. A chat's keeps the page it was
	// in, so a recording made of the chat opens that page first, as one
	// of a person's does.
	a := protocol.Captured{Target: t, Matches: 1, Submits: len(args.Expect) > 0}
	if d.chat {
		a.Page = d.pageOf[d.windowOf[args.Token]]
	}
	switch {
	case tool == "click_element" && len(args.Modifiers) == 0:
		a.Kind, a.Button = protocol.CapturedClick, args.Button
		if args.Count > 1 {
			a.Count = args.Count
		}
	case tool == "double_click_element":
		a.Kind, a.Button, a.Count = protocol.CapturedClick, args.Button, 2
	case tool == "fill_field" && args.Value != nil:
		a.Kind, a.Value = protocol.CapturedSet, d.scrub(*args.Value)
	case tool == "send_key":
		a.Kind, a.Value = protocol.CapturedPress, strings.Join(append(args.Modifiers, args.Key), "+")
	case tool == "send_shortcut":
		a.Kind, a.Value = protocol.CapturedPress, strings.Join(args.Keys, "+")
	case d.chat && tool == "type_keys" && args.Text != nil:
		a.Kind, a.Value, a.Typed = protocol.CapturedSet, d.scrub(*args.Text), true
	case d.chat && tool == "paste_into" && args.Text != nil:
		a.Kind, a.Value = protocol.CapturedSet, d.scrub(*args.Text)
	case d.chat && tool == "hover_element":
		// The window as the agent read it before it pointed: what shows
		// after and not in it showed under the pointer, so the recording
		// keeps the hover as a step.
		a.Kind, a.Evidence = protocol.CapturedHover, &protocol.Evidence{Around: d.seen}
	default:
		return protocol.Captured{}, false
	}
	return a, true
}

// opened is an app opened by its name as a recording keeps one: a click
// in the system's launcher, whose app the next action's window names, or,
// with one page for a browser, the browser opened at its address. Several
// pages at once no step can say.
func (d *did) opened(name string, urls []string) (protocol.Captured, bool) {
	switch {
	case name == "" || len(urls) > 1:
		return protocol.Captured{}, false
	case len(urls) == 1:
		return protocol.Captured{Kind: protocol.CapturedNavigate, Target: protocol.Target{App: name}, Value: d.scrub(urls[0]), Matches: 1}, true
	}
	return protocol.Captured{Kind: protocol.CapturedClick, Launcher: true, Target: protocol.Target{Name: name}, Matches: 1}, true
}

// read takes in a window's read: each element with a token, named as a
// step names it, in the window as a step names it; the element with the
// focus, if the read shows one; and the window's elements a line each,
// `role "name"`, up to what an action's evidence holds.
func (d *did) read(structured json.RawMessage) {
	var r struct {
		App    string `json:"app"`
		Named  string `json:"named"`
		Window int    `json:"window_id"`
		Items  []struct {
			Token       string   `json:"token"`
			Role        string   `json:"role"`
			Name        string   `json:"name"`
			Value       string   `json:"value"`
			ID          string   `json:"id"`
			Label       string   `json:"label"`
			Placeholder string   `json:"placeholder"`
			States      []string `json:"states"`
		} `json:"items"`
	}
	if json.Unmarshal(structured, &r) != nil || r.Named == "" {
		return
	}
	if d.named == nil {
		d.named, d.windowOf, d.pageOf = map[string]protocol.Target{}, map[string]int{}, map[int]string{}
	}
	// A browser gives its page's document the page's address as its value;
	// a read with a query may leave the document out, and the page read
	// before stands.
	for _, it := range r.Items {
		if it.Role == "document" {
			if page := pageAddress(it.Value); page != "" && guard.Browser(r.App) {
				d.pageOf[r.Window] = page
			}
			break
		}
	}
	if d.windowOf[d.focus] == r.Window {
		d.focus = "" // this read says anew what has the focus
	}
	var seen strings.Builder
	for _, it := range r.Items {
		if it.Token != "" {
			d.named[it.Token] = protocol.Target{Window: r.Named, App: r.App, Role: it.Role, Name: it.Name, ID: it.ID,
				Label: it.Label, Placeholder: it.Placeholder}
			d.windowOf[it.Token] = r.Window
			if slices.Contains(it.States, "focused") {
				d.focus = it.Token
			}
		}
		if line := fmt.Sprintf("%s %q\n", it.Role, it.Name); seen.Len()+len(line) <= protocol.MaxAround {
			seen.WriteString(line)
		}
	}
	d.seen = seen.String()
}

// pageAddress is a web page's address as a recording keeps it: its scheme,
// host and path, as a query or a fragment may hold a session's values; ""
// for no web address, or for one a read cut short with "…", which would
// open another page.
func pageAddress(value string) string {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || strings.HasSuffix(value, "…") {
		return ""
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u.String()
}
