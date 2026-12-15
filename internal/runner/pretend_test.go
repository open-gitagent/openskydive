// A pretend driver for the runner's tests: a screen of windows held in
// memory, read and acted on through the same tool calls as the real
// driver, with each action written down as a line a test compares.

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// quick is the timing the tests play with: a short pause between reads, a
// minute long enough that no test reaches its limit by chance, and a short
// wait for an open's page.
var quick = timing{pause: time.Millisecond, minute: time.Second, load: 200 * time.Millisecond}

// pretend is a pretend driver. It answers find_windows and read_window from
// its windows, carries out an action on its elements, and refuses one
// whose expect no longer holds, with nothing done, as the driver does; and,
// sent with _verify "required", as the guard sends every action, a click on
// a control named with a submit word that comes without expect.
type pretend struct {
	mu      sync.Mutex
	windows []*screen // front to back
	reads   int       // read_window calls so far
	tokens  map[string]*item
	calls   []string // every call's tool, in order
	acts    []string // each action done, as a line

	// before, when set, runs first on every call with its arguments as
	// the driver gets them; an answer or an error from it is the call's.
	before func(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error)
	// acted, when set, runs once an action is done, with the element it
	// acted on (nil for a window), so the screen can change as an app's
	// would.
	acted func(tool string, el *item)
	// scrolled, when set, runs once a scroll_view is done, so a list can
	// show the rows the wheel moved to.
	scrolled func()
	// scrub, when set, is what Scrub does, as a guard holding values would.
	scrub func(text string) string
	// limit, when set, is the most lines a read with no query gives unless
	// it asks for more (max_elements), as the driver's read leaves the
	// rest of a long page out.
	limit int
}

// screen is one window of the pretend screen, with its elements as
// read_window gives them. An element whose Token is "*" gets a token in
// each read.
type screen struct {
	id    int64
	app   string
	title string
	items []*item
	// tabs are a browser window's tabs as find_windows gives them, when
	// its extension answers for it: each its id, title, address and
	// whether it is the one in front.
	tabs []map[string]any
}

// newPretend returns a pretend driver showing windows, front to back.
func newPretend(windows ...*screen) *pretend {
	return &pretend{windows: windows, tokens: map[string]*item{}}
}

// win is a window of the pretend screen. Its elements are given in the
// order a read lists them, each with its depth; the item each sits under
// is worked out from the depths.
func win(id int64, app, title string, items ...*item) *screen {
	for i, it := range items {
		it.Parent = -1
		for j := i - 1; j >= 0; j-- {
			if items[j].Depth < it.Depth {
				it.Parent = j
				break
			}
		}
	}
	return &screen{id: id, app: app, title: title, items: items}
}

// Scrub returns text as it is, with no guard in front of the pretend
// driver, or as scrub gives it when a test sets one.
func (f *pretend) Scrub(text string) string {
	if f.scrub != nil {
		return f.scrub(text)
	}
	return text
}

// Call answers one tool call. The arguments go through JSON first, as they
// would to the real driver.
func (f *pretend) Call(ctx context.Context, tool string, args any) (json.RawMessage, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("encode %s's arguments: %w", tool, err)
	}
	var a map[string]any
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, tool)
	if f.before != nil {
		if res, err := f.before(ctx, tool, a); res != nil || err != nil {
			return res, err
		}
	}
	switch tool {
	case "find_windows":
		var ws []map[string]any
		for _, w := range f.windows {
			listed := map[string]any{"window_id": w.id, "app": w.app, "title": w.title}
			if w.tabs != nil {
				listed["tabs"] = w.tabs
			}
			ws = append(ws, listed)
		}
		return answer(fmt.Sprintf("%d windows", len(ws)), map[string]any{"windows": ws}, false), nil
	case "read_window":
		return f.read(a), nil
	}
	return f.act(tool, a), nil
}

// read answers read_window: the window's elements, those that hold the
// query alone as a flat list when there is one, under a new snapshot, each
// as a line of the text and as an item of the structured part. A name is
// shown as the driver's line shows it: on one line, cut past 80 characters
// with "…".
func (f *pretend) read(a map[string]any) json.RawMessage {
	w := f.window(a["window_id"])
	if w == nil {
		return answer(fmt.Sprintf("no window %v", a["window_id"]), nil, true)
	}
	f.reads++
	snapshot := "s" + strconv.Itoa(f.reads)
	query, _ := a["query"].(string)
	items := []item{}
	lines := []string{fmt.Sprintf("window %d, snapshot %s", w.id, snapshot)}
	n := 0
	for _, it := range w.items {
		if query != "" && !holds(it.Role, query) && !holds(it.Name, query) && !holds(it.Value, query) {
			continue
		}
		shown := *it
		shown.Name = strings.Join(strings.Fields(it.Name), " ")
		if r := []rune(shown.Name); len(r) > 80 {
			shown.Name = string(r[:80]) + "…"
		}
		shown.States = slices.Clone(it.States)
		if it.Token == "*" {
			n++
			shown.Token = snapshot + ":" + strconv.Itoa(n)
			f.tokens[shown.Token] = it
		}
		if query != "" {
			shown.Depth, shown.Parent = 0, -1
		}
		items = append(items, shown)
		lines = append(lines, line(shown))
	}
	omitted, limit := 0, f.limit
	if most, ok := a["max_elements"].(float64); ok {
		limit = int(most)
	}
	if query == "" && limit > 0 && len(items) > limit {
		omitted, items, lines = len(items)-limit, items[:limit], lines[:limit+1]
	}
	return answer(strings.Join(lines, "\n"), map[string]any{"snapshot": snapshot, "omitted": omitted, "items": items}, false)
}

// line writes an element as a line of the driver's read writes it, such as
// `textbox "Sort Code" = "20-00-00"`, which the guard reads to find the
// value of a field labelled as an account.
func line(it item) string {
	s := it.Role
	if it.Name != "" {
		s += " " + strconv.Quote(it.Name)
	}
	if it.Value != "" {
		s += " = " + strconv.Quote(it.Value)
	}
	return s
}

// submitWords are words the driver takes a control's name to send or
// submit by; a few of its own, enough for the tests.
var submitWords = []string{"submit", "send", "save", "sign", "pay", "ok", "yes"}

// submits reports whether a click on el may send or submit, as the driver
// judges it: el is named with one of submitWords.
func submits(el *item) bool {
	words := strings.FieldsFunc(strings.ToLower(el.Name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return slices.ContainsFunc(words, func(w string) bool { return slices.Contains(submitWords, w) })
}

// act carries out an action on the element or the window it names, after
// checking its expect, and writes it down. An element no longer on the
// screen is gone, as the driver answers ("gone").
func (f *pretend) act(tool string, a map[string]any) json.RawMessage {
	where := ""
	var el *item
	if token, ok := a["element_token"].(string); ok {
		if el = f.tokens[token]; el == nil {
			return answer("snapshot unknown: read the window again", nil, true)
		}
		if !f.shows(el) {
			return answer(fmt.Sprintf("element %s is gone: read the window again with read_window", token), map[string]any{"gone": true}, true)
		}
		where = strconv.Quote(el.Name)
	} else if w := f.window(a["window_id"]); w != nil {
		where = "window " + strconv.Quote(w.title)
	}
	if a["_verify"] == "required" && a["expect"] == nil && strings.Contains(tool, "click") && el != nil && submits(el) {
		return answer(fmt.Sprintf("refused, nothing done: clicking %q may send or submit: call again with expect", el.Name), nil, true)
	}
	expect, refused := f.expect(a["expect"])
	if refused != "" {
		return answer("refused, nothing done: "+refused, nil, true)
	}
	line := tool
	if where != "" {
		line += " " + where
	}
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if k != "element_token" && k != "window_id" && k != "expect" && k != "_verify" {
			line += fmt.Sprintf(" %s=%v", k, a[k])
		}
	}
	if len(expect) > 0 {
		line += " expect[" + strings.Join(expect, "; ") + "]"
	}
	f.acts = append(f.acts, line)
	switch tool {
	case "fill_field":
		el.Value = a["value"].(string)
	case "type_keys":
		el.Value += a["text"].(string)
	case "fill_file_path":
		el.Value = a["path"].(string)
	}
	if f.acted != nil {
		f.acted(tool, el)
	}
	if tool == "scroll_view" && f.scrolled != nil {
		f.scrolled()
	}
	return answer("done", map[string]any{"route": "accessibility"}, false)
}

// expect reads each field an action expects as it is now, and gives each
// as a line, or why one differs.
func (f *pretend) expect(list any) (lines []string, refused string) {
	entries, _ := list.([]any)
	for _, entry := range entries {
		e := entry.(map[string]any)
		name, _ := e["name"].(string)
		var el *item
		if token, ok := e["element_token"].(string); ok {
			el = f.tokens[token]
			name = el.Name
		}
		line := name
		if want, ok := e["value"].(string); ok {
			line += "=" + want
			if el != nil && !protocol.SameValue(el.Value, want) {
				return nil, fmt.Sprintf("%s holds %q, not %q", name, el.Value, want)
			}
		}
		if want, ok := e["checked"].(bool); ok {
			line += " checked=" + strconv.FormatBool(want)
		}
		lines = append(lines, line)
	}
	return lines, ""
}

// shows reports whether el is on the screen still, in one of its windows.
func (f *pretend) shows(el *item) bool {
	return slices.ContainsFunc(f.windows, func(w *screen) bool { return slices.Contains(w.items, el) })
}

// window is the window with id, or nil.
func (f *pretend) window(id any) *screen {
	for _, w := range f.windows {
		if float64(w.id) == id {
			return w
		}
	}
	return nil
}

// element is the element named name in the window titled title.
func (f *pretend) element(title, name string) *item {
	for _, w := range f.windows {
		if w.title != title {
			continue
		}
		for _, it := range w.items {
			if it.Name == name {
				return it
			}
		}
	}
	panic("no element " + name + " in window " + title)
}

// count is how many calls to tool were made.
func (f *pretend) count(tool string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == tool {
			n++
		}
	}
	return n
}

// done is every action done so far, as lines.
func (f *pretend) done() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.acts)
}

// answer is a tool's result as the driver writes it.
func answer(text string, structured map[string]any, isError bool) json.RawMessage {
	r := map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
	if structured != nil {
		r["structuredContent"] = structured
	}
	b, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	return b
}

// session is one play of a workflow in the tests: how it ended, and the
// events it wrote.
type session struct {
	outcome, why string
	events       []protocol.Event
}

// playText parses the workflow in text, binds values and rows to it, and
// plays it on d, with agent a (nil for none), from ctx with the waits of
// tm.
func playText(t *testing.T, ctx context.Context, d Driver, a Agent, text string, values map[string]string, rows []map[string]string, tm timing) session {
	t.Helper()
	return playSteered(t, ctx, d, a, text, values, rows, tm, nil)
}

// playSteered is playText with a person steering through st, nil for none.
func playSteered(t *testing.T, ctx context.Context, d Driver, a Agent, text string, values map[string]string, rows []map[string]string, tm timing, st Steering) session {
	t.Helper()
	w, err := workflows.Parse([]byte(text))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	b, err := w.Bind(values, rows)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	var s session
	s.outcome, s.why = play(ctx, d, a, w, b, "", func(e protocol.Event) (protocol.Event, error) {
		s.events = append(s.events, e)
		return e, nil
	}, st, tm)
	return s
}

// run plays the workflow in text on d, quickly, until it ends.
func run(t *testing.T, d Driver, text string, values map[string]string, rows []map[string]string) session {
	t.Helper()
	return playText(t, context.Background(), d, nil, text, values, rows, quick)
}

// lines writes each event as a short line: its kind, its row, its step,
// its outcome, and, for a failed step, why.
func (s session) lines() []string {
	var out []string
	for _, e := range s.events {
		line := e.Kind
		if e.Row > 0 {
			line += " row " + strconv.Itoa(e.Row)
		}
		if e.Step != "" {
			line += " " + e.Step
		}
		if e.Outcome != "" {
			line += " " + e.Outcome
		}
		if e.Kind == protocol.KindStepFailed {
			line += ": " + e.Text
		}
		out = append(out, line)
	}
	return out
}

// workflow is a workflow file whose steps are given in steps, as the YAML
// list under "steps:".
func workflow(steps string) string {
	return "name: Test\nsystem: windows\nsteps:\n" + steps
}

// same fails the test when got is not want, showing both, an entry a line.
func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
