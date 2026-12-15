// Tests for reading and acting on a page through the extension: which tab
// a window shows, the page as the driver's elements, and the actions.

package browser

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// pretendTabs is a pretend extension over a browser of two windows, each
// showing one tab, whose Bank Accounts page has a field and a button. It
// keeps each action it is asked for.
type pretendTabs struct {
	// browser is the browser's name, "chrome" when left out, and page
	// its second window's page's title, "Bank Accounts" when left out.
	browser, page string
	// noPages says the person has not allowed the extension to read
	// pages, as Firefox and a restricted Chrome leave to them.
	noPages bool
	// untitled says its focused window shows a page the extension may
	// not see, as the new tab page, whose tab it gets with no title.
	untitled bool
	// framed says its page holds a frame of its own site, which its read
	// reads into.
	framed bool

	mu   sync.Mutex
	done []string
	conn io.ReadWriter
	// front is the tab its second window shows, 20 when left out, as a
	// show changes it.
	front int64
	// held is what a flush gives, as a field typed into and not left.
	held string
}

// say sends the driver an event of the extension's own.
func (p *pretendTabs) say(event string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	WriteFrame(p.conn, []byte(event))
}

// serve answers the driver's calls on conn until it closes.
func (p *pretendTabs) serve(conn io.ReadWriter) {
	name, page := cmp.Or(p.browser, "chrome"), cmp.Or(p.page, "Bank Accounts")
	p.mu.Lock()
	p.conn = conn
	WriteFrame(conn, []byte(`{"event":"hello","browser":"`+name+`"}`))
	p.mu.Unlock()
	for {
		msg, err := ReadFrame(conn)
		if err != nil {
			return
		}
		var c struct {
			ID     int64          `json:"id"`
			Call   string         `json:"call"`
			Params map[string]any `json:"params"`
		}
		json.Unmarshal(msg, &c)
		var result any
		errText := ""
		switch c.Call {
		case "hello":
			if p.untitled {
				page = ""
			}
			p.mu.Lock()
			front := cmp.Or(p.front, 20)
			p.mu.Unlock()
			shown := map[string]any{"id": 20, "title": page}
			if front == 21 {
				shown = map[string]any{"id": 21, "title": "Payroll"}
			}
			result = map[string]any{"browser": name, "pages": !p.noPages, "windows": []any{
				map[string]any{"focused": false, "tab": map[string]any{"id": 10, "title": "Inbox"},
					"tabs": []any{map[string]any{"id": 10, "title": "Inbox", "url": "https://mail.example.com/inbox", "active": true}}},
				map[string]any{"focused": true, "tab": shown, "tabs": []any{
					map[string]any{"id": 21, "title": "Payroll", "url": "https://pay.example.com/run", "active": front == 21},
					map[string]any{"id": 20, "title": page, "url": "https://bank.example.com/manage", "active": front == 20},
				}},
			}}
		case "show":
			tab := int64(c.Params["tab"].(float64))
			p.mu.Lock()
			p.done = append(p.done, "show "+itoa(tab))
			if tab == 20 || tab == 21 {
				p.front = tab
			}
			p.mu.Unlock()
			result = map[string]any{}
		case "read":
			elements := []any{}
			if p.framed {
				elements = append(elements, map[string]any{"i": 30, "r": "frame", "n": "Payment frame", "v": "Payment",
					"k": []any{map[string]any{"i": 31, "r": "button", "n": "Pay", "p": true}}})
			}
			result = map[string]any{"title": page, "address": "https://bank.example.com/manage", "width": 1000, "height": 800,
				"elements": append(elements, []any{
					map[string]any{"i": 3, "r": "textbox", "n": "Account Name", "v": "Payroll", "s": []string{"editable"}, "d": "name", "e": true,
						"l": "Account Name", "h": "as the bank names it"},
					map[string]any{"i": 4, "r": "button", "n": "Search", "p": true},
					map[string]any{"r": "text", "n": "No search conducted."},
				}...)}
		case "record":
			p.mu.Lock()
			p.done = append(p.done, "record "+map[bool]string{true: "on", false: "off"}[c.Params["on"].(bool)])
			p.mu.Unlock()
			result = map[string]any{}
		case "recording":
			result = map[string]any{"on": true}
		case "flush":
			p.mu.Lock()
			held := p.held
			p.held = ""
			if held != "" {
				WriteFrame(conn, []byte(held)) // its events come before its answer
			}
			p.mu.Unlock()
			result = map[string]any{}
		case "press", "focus", "set":
			p.mu.Lock()
			p.done = append(p.done, c.Call+" "+itoa(int64(c.Params["tab"].(float64)))+":"+itoa(int64(c.Params["id"].(float64))))
			p.mu.Unlock()
			if c.Params["id"].(float64) == 99 {
				errText = "element 99 is gone from the page"
			}
			result = map[string]any{}
		case "rect":
			result = map[string]any{"x": 10, "y": 20, "w": 100, "h": 30, "width": 1000, "height": 800}
		case "options":
			result = map[string]any{"options": []string{"Bank Name", "Bank Number"}}
		}
		reply := map[string]any{"id": c.ID, "result": result}
		if errText != "" {
			reply = map[string]any{"id": c.ID, "error": errText}
		}
		b, _ := json.Marshal(reply)
		p.mu.Lock()
		WriteFrame(conn, b)
		p.mu.Unlock()
	}
}

// linked is a link with each of the pretend extensions connected to it,
// in order.
func linked(t *testing.T, each ...*pretendTabs) *Link {
	t.Helper()
	path := sockPath(t)
	l, err := Listen(path, func(*Browser, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	for i, p := range each {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		go p.serve(conn)
		browsers(t, l, i+1)
	}
	return l
}

// TestAWindowIsReadAsTheTabItShows checks that a browser's window is read
// as the page of the tab whose title its own title starts with, the page
// a document holding its elements, each acted on by its number; and that
// a window of no browser, or one no tab is shown in, is not the
// extension's to read.
func TestAWindowIsReadAsTheTabItShows(t *testing.T) {
	pages := NewPages(linked(t, &pretendTabs{}), nil)
	ctx := context.Background()
	w := desktop.Window{ID: 7, App: "Google Chrome", Title: "Bank Accounts - Google Chrome"}
	root, ok, err := pages.Tree(ctx, w)
	if err != nil || !ok {
		t.Fatalf("the bank's window: %v, %v", ok, err)
	}
	doc := root.Children[0]
	if root.Name != w.Title || doc.Role != "document" || doc.Name != "Bank Accounts" || doc.Value != "https://bank.example.com/manage" || len(doc.Children) != 3 {
		t.Fatalf("read as %+v / %+v", root, doc)
	}
	field := doc.Children[0]
	if field.Role != "textbox" || field.Name != "Account Name" || field.Value != "Payroll" || field.ID != "name" || !field.Settable ||
		!slices.Contains(field.States, "editable") || !pages.Owns(field.Ref) {
		t.Errorf("the field read as %+v", field)
	}
	if b := doc.Children[1]; !b.Press || b.Role != "button" {
		t.Errorf("the button read as %+v", b)
	}
	if txt := doc.Children[2]; txt.Role != "text" || txt.Ref != nil {
		t.Errorf("the text read as %+v", txt)
	}
	for _, other := range []desktop.Window{{ID: 8, App: "notes", Title: "Bank Accounts"}, {ID: 9, App: "msedge", Title: "Payroll report - Microsoft Edge"}} {
		if _, ok, _ := pages.Tree(ctx, other); ok {
			t.Errorf("window %q was read as a page", other.Title)
		}
	}
}

// TestAPagesElementIsActedOnInItsTab checks that a press, a focus and a
// value go to the element's own tab by its number, a dropdown's options
// come from the page, and an element gone from the page is ErrGone.
func TestAPagesElementIsActedOnInItsTab(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), nil)
	ctx := context.Background()
	root, _, err := pages.Tree(ctx, desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts"})
	if err != nil {
		t.Fatal(err)
	}
	field, button := root.Children[0].Children[0], root.Children[0].Children[1]
	if err := pages.SetValue(ctx, field.Ref, "Payroll USD"); err != nil {
		t.Fatal(err)
	}
	if err := pages.Press(ctx, button.Ref); err != nil {
		t.Fatal(err)
	}
	if err := pages.Focus(ctx, field.Ref); err != nil {
		t.Fatal(err)
	}
	if names, err := pages.Options(ctx, field.Ref); err != nil || !slices.Equal(names, []string{"Bank Name", "Bank Number"}) {
		t.Errorf("options %q, %v", names, err)
	}
	p.mu.Lock()
	done := strings.Join(p.done, ", ")
	p.mu.Unlock()
	if done != "set 20:3, press 20:4, focus 20:3" {
		t.Errorf("the page was asked: %s", done)
	}
	gone := &element{b: field.Ref.(*element).b, tab: 20, id: 99}
	if err := pages.Press(ctx, gone); !errors.Is(err, desktop.ErrGone) {
		t.Errorf("an element gone: %v", err)
	}
}

// TestAPagesElementTakesNoFocusInATabBehind checks that an element read
// in one tab is not given the keyboard focus once another tab of its
// window is in front, as the keys that follow would go to that other
// page; and that it is again once its own tab is back in front.
func TestAPagesElementTakesNoFocusInATabBehind(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), nil)
	ctx := context.Background()
	w := desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts"}
	root, _, err := pages.Tree(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	field := root.Children[0].Children[0]
	if err := pages.ShowTab(ctx, w, 21); err != nil {
		t.Fatal(err)
	}
	if err := pages.Focus(ctx, field.Ref); err == nil {
		t.Error("an element in a tab behind took the focus")
	}
	if err := pages.ShowTab(ctx, desktop.Window{ID: 7, App: "chrome", Title: "Payroll"}, 20); err != nil {
		t.Fatal(err)
	}
	if err := pages.Focus(ctx, field.Ref); err != nil {
		t.Errorf("an element in the tab in front: %v", err)
	}
	p.mu.Lock()
	done := strings.Join(p.done, ", ")
	p.mu.Unlock()
	if done != "show 21, show 20, focus 20:3" {
		t.Errorf("the page was asked: %s", done)
	}
}

// TestAWindowIsReadThroughItsOwnBrowser checks that, with two browsers
// connected, a window is read through the browser that shows its page,
// the one of its own app when both show a page so titled, and that what
// is done to its elements goes to that browser alone.
func TestAWindowIsReadThroughItsOwnBrowser(t *testing.T) {
	chrome, edge, firefox := &pretendTabs{}, &pretendTabs{browser: "edge"}, &pretendTabs{browser: "firefox", page: "Payables"}
	pages := NewPages(linked(t, chrome, edge, firefox), nil)
	ctx := context.Background()
	for _, c := range []struct {
		w    desktop.Window
		from *pretendTabs
	}{
		{desktop.Window{ID: 7, App: "msedge", Title: "Bank Accounts - Microsoft Edge"}, edge},
		{desktop.Window{ID: 8, App: "Google Chrome", Title: "Bank Accounts - Google Chrome"}, chrome},
		{desktop.Window{ID: 9, App: "firefox", Title: "Payables — Mozilla Firefox"}, firefox},
	} {
		root, ok, err := pages.Tree(ctx, c.w)
		if err != nil || !ok {
			t.Fatalf("%s: %v, %v", c.w.Title, ok, err)
		}
		if err := pages.Press(ctx, root.Children[0].Children[1].Ref); err != nil {
			t.Fatal(err)
		}
		for _, p := range []*pretendTabs{chrome, edge, firefox} {
			p.mu.Lock()
			done := strings.Join(p.done, ", ")
			p.done = nil
			p.mu.Unlock()
			if want := map[bool]string{true: "press 20:4"}[p == c.from]; done != want {
				t.Errorf("%s: the browser %q was asked %q, want %q", c.w.Title, cmp.Or(p.browser, "chrome"), done, want)
			}
		}
	}
}

// TestTheBrowsersConnectedAreNamed checks that Browsers names each
// browser whose extension answers, in the order they connected, and says
// of one a person has not allowed to read pages that it may not, yet.
func TestTheBrowsersConnectedAreNamed(t *testing.T) {
	pages := NewPages(linked(t, &pretendTabs{}, &pretendTabs{browser: "firefox", noPages: true}), nil)
	got := pages.Browsers(context.Background())
	if len(got) != 2 || got[0] != "chrome" || !strings.HasPrefix(got[1], "firefox (may not read pages yet") {
		t.Errorf("the browsers: %q", got)
	}
}

// chromeAround is a backend whose browser window shows, through
// accessibility, its own tabs around a page: only what the page read needs
// is answered; any other call would panic, as nothing should make it.
type chromeAround struct {
	desktop.Backend
	released []any
}

// Tree is the browser's window as accessibility gives it: a tab list, then
// the page as a document with one element of its own, and a frame, a
// document of its own inside a group, holding a button.
func (c *chromeAround) Tree(context.Context, desktop.Window) (*desktop.Element, error) {
	return &desktop.Element{Role: "window", Name: "Bank Accounts - Google Chrome", Ref: "win", Children: []*desktop.Element{
		{Role: "tablist", Children: []*desktop.Element{{Role: "tab", Name: "Bank Accounts", Ref: "tab"}}},
		{Role: "document", Name: "Bank Accounts", Ref: "doc", Children: []*desktop.Element{
			{Role: "button", Name: "Search", Ref: "ax-search"},
			{Role: "group", Ref: "ax-frame", Children: []*desktop.Element{
				{Role: "document", Name: "Payment", Ref: "ax-frame-doc", Children: []*desktop.Element{{Role: "button", Name: "Pay", Ref: "ax-pay"}}}}},
		}},
	}}, nil
}

// Bounds puts the document at 100,200, twice the page's own pixels wide.
func (c *chromeAround) Bounds(_ context.Context, ref any) (desktop.Rect, error) {
	if ref == "doc" {
		return desktop.Rect{X: 100, Y: 200, W: 2000, H: 1600}, nil
	}
	return desktop.Rect{}, desktop.ErrGone
}

// Release keeps what was given back.
func (c *chromeAround) Release(refs []any) { c.released = append(c.released, refs...) }

// TestAPageFillsInTheWindowAccessibilityGives checks that a browser's
// window keeps what accessibility shows around its page, its tabs, with
// the page's part read from the page; that a frame in the page, which the
// page reader does not read, stays as accessibility read it; that the
// rest of the page's part as accessibility read it is given back; and
// that an element's place on the screen is its place in the page scaled
// by where accessibility puts the page.
func TestAPageFillsInTheWindowAccessibilityGives(t *testing.T) {
	b := &chromeAround{}
	pages := NewPages(linked(t, &pretendTabs{}), b)
	ctx := context.Background()
	root, ok, err := pages.Tree(ctx, desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts - Google Chrome"})
	if err != nil || !ok {
		t.Fatalf("the window: %v, %v", ok, err)
	}
	if len(root.Children) != 2 || root.Children[0].Role != "tablist" || root.Children[0].Children[0].Ref != "tab" {
		t.Fatalf("the window's own parts: %+v", root.Children)
	}
	doc := root.Children[1]
	if doc.Role != "document" || len(doc.Children) != 4 || doc.Children[0].Name != "Account Name" || !pages.Owns(doc.Children[0].Ref) {
		t.Fatalf("the page's part: %+v", doc)
	}
	// A frame's page is not the page reader's: it stays as accessibility
	// read it, after the page's own elements, acted on through
	// accessibility.
	if frame := doc.Children[3]; frame.Role != "document" || frame.Name != "Payment" || len(frame.Children) != 1 ||
		frame.Children[0].Ref != "ax-pay" || pages.Owns(frame.Children[0].Ref) {
		t.Errorf("the frame's part: %+v", frame)
	}
	if !slices.Contains(b.released, any("ax-search")) || !slices.Contains(b.released, any("ax-frame")) ||
		slices.Contains(b.released, any("tab")) || slices.Contains(b.released, any("ax-pay")) || slices.Contains(b.released, any("ax-frame-doc")) {
		t.Errorf("given back: %v; want the page's part as accessibility read it, its frame aside, and no more", b.released)
	}
	at, err := pages.Bounds(ctx, doc.Children[0].Ref)
	if want := (desktop.Rect{X: 120, Y: 240, W: 200, H: 60}); err != nil || at != want {
		t.Errorf("the field is at %+v, %v; want %+v", at, err, want)
	}
}

// Windows lists the browser's window, focused, and a notes app's.
func (c *chromeAround) Windows(context.Context) ([]desktop.Window, error) {
	return []desktop.Window{{ID: 3, App: "notes", Title: "Bank Accounts notes"},
		{ID: 7, App: "Google Chrome", Title: "Bank Accounts - Google Chrome", Focused: true}}, nil
}

// TestWhatAPersonDoesInAPageReachesTheCapture checks that a capture turns
// the extension's recording on, that what a page then says a person did
// reaches it as an action in the browser's own window, after its page, in
// order; that a flush gives what a page still holds before it returns;
// and that the capture's end turns the recording off.
func TestWhatAPersonDoesInAPageReachesTheCapture(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), &chromeAround{})
	var mu sync.Mutex
	var got []desktop.PageAction
	ctx, cancel := context.WithCancel(context.Background())
	flush, err := pages.Capture(ctx, func(a desktop.PageAction) {
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if !pages.Capturing(ctx, desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts - Google Chrome"}) {
		t.Error("the bank's page is not the extension's to capture")
	}
	click := `{"event":"captured","tab":20,"kind":"click","title":"Bank Accounts","address":"https://bank.example.com/manage","button":"left",` +
		`"chain":[{"r":"group","n":"Search"},{"i":4,"r":"button","n":"Search","p":true}]}`
	p.say(click)
	p.mu.Lock()
	p.held = `{"event":"captured","tab":20,"kind":"set","title":"Bank Accounts","address":"https://bank.example.com/manage","value":"Payroll USD",` +
		`"chain":[{"i":3,"r":"textbox","n":"Account Name"}]}`
	p.mu.Unlock()
	flush(ctx)
	mu.Lock()
	if len(got) != 2 || got[0].Kind != "click" || got[0].Window.ID != 7 || got[0].Button != "left" || len(got[0].Chain) != 4 ||
		got[0].Chain[1].Role != "document" || got[0].Chain[1].Value != "https://bank.example.com/manage" || got[0].Chain[3].Name != "Search" ||
		got[1].Kind != "set" || got[1].Value != "Payroll USD" {
		t.Errorf("the capture took %+v", got)
	}
	mu.Unlock()
	cancel()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p.mu.Lock()
		done := strings.Join(p.done, ", ")
		p.mu.Unlock()
		if done == "record on, record off" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the recording was asked: %s", done)
		}
	}
}

// TestWhatIsDoneToTheBrowserReachesTheCapture checks that what a person
// does to the browser itself, outside any page (an address typed in its
// bar, a new tab, a switch of tabs), reaches the capture with its kind
// and value, the window and its page alone, and that each action says
// whether the page had the keyboard focus.
func TestWhatIsDoneToTheBrowserReachesTheCapture(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), &chromeAround{})
	got := make(chan desktop.PageAction, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := pages.Capture(ctx, func(a desktop.PageAction) { got <- a }); err != nil {
		t.Fatal(err)
	}
	p.say(`{"event":"captured","tab":20,"kind":"navigate","title":"Bank Accounts","address":"https://bank.example.com/manage",` +
		`"value":"https://bank.example.com/manage","focus":false}`)
	p.say(`{"event":"captured","tab":20,"kind":"press","title":"Bank Accounts","address":"https://bank.example.com/manage",` +
		`"value":"enter","focus":true,"chain":[{"i":3,"r":"textbox","n":"Account Name"}]}`)
	for _, want := range []struct {
		kind, value string
		chain       int
		focused     bool
	}{{"navigate", "https://bank.example.com/manage", 2, false}, {"press", "enter", 3, true}} {
		select {
		case a := <-got:
			if a.Kind != want.kind || a.Value != want.value || len(a.Chain) != want.chain || a.PageFocused != want.focused ||
				a.Window.ID != 7 || a.Chain[1].Role != "document" {
				t.Errorf("the capture took %+v, want %s %q of %d with focus %v", a, want.kind, want.value, want.chain, want.focused)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s reached the capture", want.kind)
		}
	}
}

// TestACaptureStartedAsAnotherEndsStaysOn checks that the end of one
// capture never turns off the next: a recording stopped and started again
// at once still has its pages captured, and they are told off once after
// the second capture begins, when it ends. The first capture's end runs at
// a moment the test cannot choose, so it is tried many times, looked at a
// little later each time.
func TestACaptureStartedAsAnotherEndsStaysOn(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), &chromeAround{})
	w := desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts - Google Chrome"}
	told := func(from int) []string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return slices.Clone(p.done[from:])
	}
	for i := range 20 {
		start := len(told(0))
		first, endFirst := context.WithCancel(context.Background())
		if _, err := pages.Capture(first, func(desktop.PageAction) {}); err != nil {
			t.Fatal(err)
		}
		endFirst()
		second, endSecond := context.WithCancel(context.Background())
		if _, err := pages.Capture(second, func(desktop.PageAction) {}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(i%5) * 5 * time.Millisecond)
		if got := told(start); got[len(got)-1] != "record on" || !pages.Capturing(second, w) {
			t.Fatalf("round %d: after the first capture ended, the pages were told %q", i, got)
		}
		endSecond()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			got := told(start)
			if got[len(got)-1] == "record off" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the second capture's end never turned the pages off")
			}
		}
		// The first capture's end turns the pages off only before the
		// second begins, never after. A browser's hello during a capture
		// turns them on again, which does no harm: an "on" told twice in a
		// row counts once.
		var got []string
		for _, c := range told(start) {
			if c != "record on" || len(got) == 0 || got[len(got)-1] != c {
				got = append(got, c)
			}
		}
		if !slices.Equal(got, []string{"record on", "record off"}) && !slices.Equal(got, []string{"record on", "record off", "record on", "record off"}) {
			t.Fatalf("round %d: the pages were told %q", i, told(start))
		}
	}
}

// TestAPageActionBeforeItsWindowIsListedNamesItsBrowser checks that an
// action told from a page whose window the system does not list yet, as
// in a browser just started, is still of that browser's app as the
// system names it, "msedge" for Edge on Windows, not of a browser with no
// name.
func TestAPageActionBeforeItsWindowIsListedNamesItsBrowser(t *testing.T) {
	p := &pretendTabs{browser: "edge"}
	pages := NewPages(linked(t, p), &chromeAround{})
	got := make(chan desktop.PageAction, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := pages.Capture(ctx, func(a desktop.PageAction) { got <- a }); err != nil {
		t.Fatal(err)
	}
	p.say(`{"event":"captured","tab":20,"kind":"click","title":"Create Bank Account","address":"https://bank.example.com/create","button":"left",` +
		`"chain":[{"i":4,"r":"button","n":"Create","p":true}]}`)
	select {
	case a := <-got:
		want := map[string]string{"windows": "msedge", "darwin": "Microsoft Edge"}[runtime.GOOS]
		if want == "" {
			want = "edge"
		}
		if a.Window.App != want || a.Window.Title != "Create Bank Account" {
			t.Errorf("the action's window is %+v", a.Window)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the action was never told")
	}
}

// TestAWindowsTabsAreListedAndShown checks that a browser window's tabs
// are those of the browser window whose tab in front it shows, each with
// its address, and that a tab is shown in its own browser; a window no
// extension answers for has none.
func TestAWindowsTabsAreListedAndShown(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), nil)
	ctx := context.Background()
	w := desktop.Window{ID: 7, App: "Google Chrome", Title: "Bank Accounts - Google Chrome"}
	tabs, ok, err := pages.Tabs(ctx, w)
	want := []desktop.Tab{
		{ID: 21, Title: "Payroll", Address: "https://pay.example.com/run"},
		{ID: 20, Title: "Bank Accounts", Address: "https://bank.example.com/manage", Active: true},
	}
	if err != nil || !ok || !slices.Equal(tabs, want) {
		t.Fatalf("tabs %+v, %v, %v", tabs, ok, err)
	}
	if err := pages.ShowTab(ctx, w, 21); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	done := strings.Join(p.done, ", ")
	p.mu.Unlock()
	if done != "show 21" {
		t.Errorf("the extension was asked: %s", done)
	}
	if _, ok, _ := pages.Tabs(ctx, desktop.Window{ID: 8, App: "notes", Title: "Bank Accounts"}); ok {
		t.Error("a window of no browser had tabs")
	}
}

// TestABrowserAnswersForAWindowWhosePageItCannotSee checks that a window
// of a connected browser whose page the extension gets with no title, as
// its new tab page, is still that browser's to answer for: its tabs are
// listed, so the driver leaves to the extension what is typed in the bar
// there; while a window of another browser is not.
func TestABrowserAnswersForAWindowWhosePageItCannotSee(t *testing.T) {
	pages := NewPages(linked(t, &pretendTabs{untitled: true}), nil)
	ctx := context.Background()
	tabs, ok, err := pages.Tabs(ctx, desktop.Window{ID: 7, App: "Google Chrome", Title: "New Tab - Google Chrome"})
	if err != nil || !ok || len(tabs) != 2 || !tabs[1].Active || tabs[1].Title != "" {
		t.Fatalf("the new tab's window: %+v, %v, %v", tabs, ok, err)
	}
	if _, ok, _ := pages.Tabs(ctx, desktop.Window{ID: 8, App: "msedge", Title: "New Tab - Microsoft Edge"}); ok {
		t.Error("another browser's window was answered for")
	}
}

// TestAPageActionCarriesItsEvidenceAndOtherWays checks that what the
// extension tells with an action reaches the capture: the page around its
// element before it and what it changed, and the element's other ways to
// be found again, its label, placeholder, own words and nearest elements;
// and that a read gives each element's label and placeholder.
func TestAPageActionCarriesItsEvidenceAndOtherWays(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), &chromeAround{})
	got := make(chan desktop.PageAction, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := pages.Capture(ctx, func(a desktop.PageAction) { got <- a }); err != nil {
		t.Fatal(err)
	}
	p.say(`{"event":"captured","tab":20,"kind":"set","title":"Bank Accounts","address":"https://bank.example.com/manage","value":"Payroll USD",` +
		`"evidence":{"around":"<form>\n  <input id=\"name\">","changes":["~ textbox \"Account Name\": \"\" → \"Payroll USD\""]},` +
		`"chain":[{"i":3,"r":"textbox","n":"Account Name","l":"Account Name","h":"as the bank names it","t":"","x":["Search","No search conducted."]}]}`)
	select {
	case a := <-got:
		el := a.Chain[len(a.Chain)-1]
		if a.Evidence == nil || !strings.HasPrefix(a.Evidence.Around, "<form>") || len(a.Evidence.Changes) != 1 ||
			a.Evidence.Changes[0] != `~ textbox "Account Name": "" → "Payroll USD"` {
			t.Errorf("the evidence is %+v", a.Evidence)
		}
		if el.Label != "Account Name" || el.Placeholder != "as the bank names it" || !slices.Equal(a.Near, []string{"Search", "No search conducted."}) {
			t.Errorf("the other ways: label %q, placeholder %q, near %q", el.Label, el.Placeholder, a.Near)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no action reached the capture")
	}
	root, ok, err := pages.Tree(ctx, desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts - Google Chrome"})
	if err != nil || !ok {
		t.Fatalf("read the page: %v, %v", ok, err)
	}
	if f := find(root, func(e *desktop.Element) bool { return e.Name == "Account Name" }); f == nil || f.Label != "Account Name" || f.Placeholder != "as the bank names it" {
		t.Errorf("the read's field is %+v, want its label and placeholder", f)
	}
}

// TestAPressOnALabelReachesTheCaptureWithWhatWasPressed checks that the
// element a person pressed for another, as the label of a box, reaches the
// capture after its window and page, as the element acted on does, with
// a handle to press it by.
func TestAPressOnALabelReachesTheCaptureWithWhatWasPressed(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), &chromeAround{})
	got := make(chan desktop.PageAction, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := pages.Capture(ctx, func(a desktop.PageAction) { got <- a }); err != nil {
		t.Fatal(err)
	}
	p.say(`{"event":"captured","tab":20,"kind":"click","title":"Bank Accounts","address":"https://bank.example.com/manage","button":"left",` +
		`"chain":[{"r":"group","n":"Hobbies"},{"i":5,"r":"checkbox","n":"Sports","d":"hobbies-checkbox-1"}],` +
		`"via":[{"r":"group","n":"Hobbies"},{"i":6,"r":"text","n":"Sports","p":true}]}`)
	select {
	case a := <-got:
		if len(a.Via) != 4 || a.Via[1].Role != "document" || a.Via[2].Name != "Hobbies" || a.Via[3].Role != "text" || a.Via[3].Name != "Sports" ||
			!pages.Owns(a.Via[3].Ref) || a.Chain[len(a.Chain)-1].Role != "checkbox" {
			t.Errorf("the press came as %+v via %+v", a.Chain, a.Via)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no action reached the capture")
	}
}

// TestAPagesHoverPlaceAndTypingReachTheCapture checks that a hover the
// extension tells reaches the capture as one, and that an element's place
// among look-alikes and a set taken key by key are passed on.
func TestAPagesHoverPlaceAndTypingReachTheCapture(t *testing.T) {
	p := &pretendTabs{}
	pages := NewPages(linked(t, p), &chromeAround{})
	got := make(chan desktop.PageAction, 3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := pages.Capture(ctx, func(a desktop.PageAction) { got <- a }); err != nil {
		t.Fatal(err)
	}
	head := `{"event":"captured","tab":20,"title":"Bank Accounts","address":"https://bank.example.com/manage",`
	p.say(head + `"kind":"hover","chain":[{"i":7,"r":"group","n":"Asha"}]}`)
	p.say(head + `"kind":"click","button":"left","nth":2,"chain":[{"i":8,"r":"button","n":"Delete","p":true}]}`)
	p.say(head + `"kind":"set","value":"abc","typed":true,"chain":[{"i":9,"r":"textbox","n":"Code"}]}`)
	var seen []desktop.PageAction
	for range 3 {
		select {
		case a := <-got:
			seen = append(seen, a)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d actions reached the capture", len(seen))
		}
	}
	if seen[0].Kind != "hover" || seen[1].Nth != 2 || !seen[2].Typed || seen[2].Value != "abc" {
		t.Errorf("the capture took %+v, %+v, %+v", seen[0], seen[1], seen[2])
	}
}

// TestAFrameThePageReadsIsReadOnce checks that a frame of the page's own
// site, which the page's read reads into, is read from the page alone:
// the same frame's document as accessibility read it is left out and
// given back, so no element of it shows twice.
func TestAFrameThePageReadsIsReadOnce(t *testing.T) {
	b := &chromeAround{}
	pages := NewPages(linked(t, &pretendTabs{framed: true}), b)
	root, ok, err := pages.Tree(context.Background(), desktop.Window{ID: 7, App: "chrome", Title: "Bank Accounts - Google Chrome"})
	if err != nil || !ok {
		t.Fatalf("the window: %v, %v", ok, err)
	}
	var pays []*desktop.Element
	var walk func(e *desktop.Element)
	walk = func(e *desktop.Element) {
		if e.Name == "Pay" {
			pays = append(pays, e)
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(root)
	if len(pays) != 1 || !pages.Owns(pays[0].Ref) {
		t.Errorf("Pay was read %d times, want once, from the page: %+v", len(pays), pays)
	}
	if !slices.Contains(b.released, any("ax-pay")) {
		t.Errorf("given back: %v; want the frame as accessibility read it", b.released)
	}
}
