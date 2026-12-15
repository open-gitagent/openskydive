// Reading and acting on a browser's pages through the extension: which tab
// a window shows, its page as the driver's elements, and where an element
// is on the screen.

package browser

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// pageWait is the longest a page's read or action may take: a page busy
// for longer is read through accessibility instead.
const pageWait = 5 * time.Second

// loadWait is how long a page loaded into a tab may take; the extension
// answers before it, at LOAD_WAIT, loaded or not.
const loadWait = 15 * time.Second

// Pages reads and acts on a browser's pages through the extension, as the
// driver's desktop.Pages.
type Pages struct {
	link *Link
	// backend reads the browser's window through accessibility, which
	// says where the page's view is on the screen; nil when nothing
	// needs it, as in a test.
	backend desktop.Backend

	mu    sync.Mutex
	views map[int64]view // where each window's page view was last found, by window
	// seen takes what a person does in a page while a capture runs, nil
	// between captures; events are those waiting to be given to it, in
	// the order they came.
	seen   func(desktop.PageAction)
	events chan func()
	// captureMu is held while a capture starts or ends, so the end of one
	// never lands on the next; capture counts the captures started.
	captureMu sync.Mutex
	capture   int
}

// element is one of a page's elements: its browser, its tab, its number
// in the page, and the window it was read in.
type element struct {
	b       *Browser
	tab, id int64
	win     desktop.Window
}

// view is where a window's page view is on the screen, for a view of
// width by height of the page's own pixels.
type view struct {
	width, height float64
	at            desktop.Rect
}

// NewPages reads pages through link, and finds where they are on the
// screen through backend.
func NewPages(link *Link, backend desktop.Backend) *Pages {
	p := &Pages{link: link, backend: backend, views: map[int64]view{}, events: make(chan func(), 256)}
	link.Handle(p.event)
	go func() {
		for give := range p.events {
			give()
		}
	}()
	return p
}

// event takes one event of browser b's extension: a hello, after which a
// capture that runs is started in that browser too, as one opened or
// loaded while recording; and what a person did in a page, queued for the
// capture. It only queues, as it runs where the extension's answers are
// read.
func (p *Pages) event(b *Browser, raw json.RawMessage) {
	var e struct {
		Event     string `json:"event"`
		Kind      string `json:"kind"`
		Title     string `json:"title"`
		Address   string `json:"address"`
		Chain     []node `json:"chain"`
		Value     string `json:"value"`
		Button    string `json:"button"`
		Protected bool   `json:"protected"`
		Tab       int64  `json:"tab"`
		At        int64  `json:"at"`    // when, in the page's milliseconds since 1970
		Focus     bool   `json:"focus"` // the page had the keyboard focus
		// What the page showed around the action, cut here to the
		// protocol's limits whatever the extension sent.
		Evidence *protocol.Evidence `json:"evidence"`
		// Via is the element the person pressed, after the elements it
		// sits in, when it is another than the one acted on: a box's label.
		Via []node `json:"via"`
		// Nth is the element's place among those alike; Typed says the
		// page answered a set's keys themselves; Appended that a set's
		// value is what was typed at the end of a rich editor.
		Nth      int  `json:"nth"`
		Typed    bool `json:"typed"`
		Appended bool `json:"appended"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	p.mu.Lock()
	seen := p.seen
	p.mu.Unlock()
	if seen == nil {
		return
	}
	switch e.Event {
	case "hello":
		p.queue(func() {
			// Under the captures' lock, so a capture that has just ended
			// is not turned on again in this browser.
			p.captureMu.Lock()
			defer p.captureMu.Unlock()
			p.mu.Lock()
			on := p.seen != nil
			p.mu.Unlock()
			if on {
				recordIn(b, true)
			}
		})
	case "captured":
		p.queue(func() {
			ctx, cancel := context.WithTimeout(context.Background(), pageWait)
			defer cancel()
			w := p.windowOf(ctx, e.Title)
			if w.ID == 0 {
				w.App = appOf(ctx, b, w.App)
			}
			// A chain is its window and page, then the page's elements.
			chainOf := func(nodes []node) []*desktop.Element {
				chain := []*desktop.Element{{Role: "window", Name: w.Title}, {Role: "document", Name: e.Title, Value: e.Address}}
				for _, n := range nodes {
					chain = append(chain, n.element(b, e.Tab, w))
				}
				return chain
			}
			a := desktop.PageAction{Window: w, Kind: e.Kind, Chain: chainOf(e.Chain), Value: e.Value, Button: e.Button, Protected: e.Protected,
				PageFocused: e.Focus, Evidence: held(e.Evidence), Nth: max(e.Nth, 0), Typed: e.Typed, Appended: e.Appended}
			if len(e.Via) > 0 {
				a.Via = chainOf(e.Via)
			}
			if n := len(e.Chain); n > 0 {
				a.Text, a.Near = e.Chain[n-1].Text, e.Chain[n-1].Near
			}
			if e.At > 0 {
				a.At = time.UnixMilli(e.At)
			}
			seen(a)
		})
	}
}

// held holds evidence to the protocol's limits: its outline to MaxAround
// characters and its changes to MaxChanges lines; nil stays nil.
func held(e *protocol.Evidence) *protocol.Evidence {
	if e == nil {
		return nil
	}
	if r := []rune(e.Around); len(r) > protocol.MaxAround {
		e.Around = string(r[:protocol.MaxAround])
	}
	e.Changes = e.Changes[:min(len(e.Changes), protocol.MaxChanges)]
	return e
}

// browserApps are the apps the browsers the extension names run as, on
// each system, where the two differ: Edge's windows are of "msedge" on
// Windows, a Mac names each by its full name.
var browserApps = map[string]map[string]string{
	"windows": {"edge": "msedge"},
	"darwin":  {"chrome": "Google Chrome", "edge": "Microsoft Edge", "firefox": "Firefox"},
}

// appOf is the app of browser b, as the system names it, for a page whose
// window it does not list yet, as in a browser just started; or app, as
// windowOf gave it, when b does not say which browser it is.
func appOf(ctx context.Context, b *Browser, app string) string {
	raw, err := b.Call(ctx, "hello", nil)
	var h struct {
		Browser string `json:"browser"`
	}
	if err != nil || json.Unmarshal(raw, &h) != nil || h.Browser == "" {
		return app
	}
	return cmp.Or(browserApps[runtime.GOOS][h.Browser], h.Browser)
}

// queue has give run after the events queued before it; one too many is
// dropped, as nothing may hold up reading the extension.
func (p *Pages) queue(give func()) {
	select {
	case p.events <- give:
	default:
	}
}

// recordIn turns the capture on or off in every page of browser b.
func recordIn(b *Browser, on bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), pageWait)
	defer cancel()
	_, err := b.Call(ctx, "record", map[string]any{"on": on})
	return err
}

// record turns the capture on or off in every browser connected. The
// error says why none took it: none is connected, or what the last said.
func (p *Pages) record(on bool) error {
	err := ErrNoExtension
	took := false
	for _, b := range p.link.Browsers() {
		if e := recordIn(b, on); e != nil {
			err = e
			continue
		}
		took = true
	}
	if took {
		return nil
	}
	return err
}

// windowOf is the browser's window that shows the page titled title: the
// one whose own title starts with it, the focused one of several; a
// window of that title alone when the backend lists none.
func (p *Pages) windowOf(ctx context.Context, title string) desktop.Window {
	found := desktop.Window{App: "browser", Title: title}
	if p.backend == nil {
		return found
	}
	ws, err := p.backend.Windows(ctx)
	if err != nil {
		return found
	}
	matched := false
	for _, w := range ws {
		if !desktop.IsBrowser(w.App) || !strings.HasPrefix(strings.TrimSpace(w.Title), strings.TrimSpace(title)) {
			continue
		}
		if !matched || w.Focused {
			found, matched = w, true
		}
	}
	return found
}

// Capture has the extension capture what a person does in each page, as
// desktop.Pages: every action is given to seen in the order it came,
// until ctx ends. A browser that connects later is told to capture too.
// flush has every page give what it still holds, and returns once seen
// has taken it. The error is why the extension does not capture now, the
// capture standing all the same.
func (p *Pages) Capture(ctx context.Context, seen func(desktop.PageAction)) (func(context.Context), error) {
	p.captureMu.Lock()
	defer p.captureMu.Unlock()
	p.capture++
	mine := p.capture
	p.mu.Lock()
	p.seen = seen
	p.mu.Unlock()
	// A browser that does not take the capture now may still connect, or
	// answer, later: the capture stands, and the error only says why its
	// pages are not captured yet.
	err := p.record(true)
	go func() {
		<-ctx.Done()
		p.captureMu.Lock()
		defer p.captureMu.Unlock()
		if p.capture != mine {
			return // a newer capture runs: the pages are its to turn off
		}
		p.record(false)
		p.mu.Lock()
		p.seen = nil
		p.mu.Unlock()
	}()
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, pageWait)
		defer cancel()
		for _, b := range p.link.Browsers() {
			b.Call(ctx, "flush", nil) // its events come before its answer
		}
		done := make(chan struct{})
		p.queue(func() { close(done) })
		select {
		case <-done:
		case <-ctx.Done():
		}
	}, err
}

// Browsers names each browser connected whose extension answers, as it
// names itself, in the order they connected, as desktop.Pages. One whose
// extension has not been allowed to read pages, which Firefox leaves to
// the person, is named with that and how to allow it: its pages are read
// through accessibility until then.
func (p *Pages) Browsers(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	var names []string
	for _, b := range p.link.Browsers() {
		raw, err := b.Call(ctx, "hello", nil)
		var h struct {
			Browser string `json:"browser"`
			Pages   *bool  `json:"pages"`
		}
		if err != nil || json.Unmarshal(raw, &h) != nil || h.Browser == "" {
			continue
		}
		if h.Pages != nil && !*h.Pages {
			h.Browser += " (may not read pages yet: press the extension's button in its toolbar to allow it)"
		}
		names = append(names, h.Browser)
	}
	return names
}

// Capturing reports whether what a person does in window w's page is the
// extension's to capture now: a capture runs, and the page of the tab w
// shows has the recorder in it, which a browser's own pages never have.
func (p *Pages) Capturing(ctx context.Context, w desktop.Window) bool {
	p.mu.Lock()
	on := p.seen != nil
	p.mu.Unlock()
	if !on || !desktop.IsBrowser(w.App) || !p.link.Connected() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	b, tab, err := p.tabOf(ctx, w)
	if err != nil || tab == 0 {
		return false
	}
	raw, err := b.Call(ctx, "recording", map[string]any{"tab": tab})
	var r struct {
		On bool `json:"on"`
	}
	return err == nil && json.Unmarshal(raw, &r) == nil && r.On
}

// tabOf is the tab window w shows, and the browser it is in, as shownIn
// finds them. The tab is 0 for none. An error is a browser's that could
// not be asked, when no tab was found.
func (p *Pages) tabOf(ctx context.Context, w desktop.Window) (*Browser, int64, error) {
	b, bw, err := p.shownIn(ctx, w)
	if b == nil {
		return nil, 0, err
	}
	return b, bw.Tab.ID, nil
}

// helloWindow is one window of a browser, as its extension's hello tells
// it: whether it has the focus, the tab in front, and every tab.
type helloWindow struct {
	Focused bool `json:"focused"`
	Tab     *struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
	} `json:"tab"`
	Tabs []struct {
		ID     int64  `json:"id"`
		Title  string `json:"title"`
		URL    string `json:"url"`
		Active bool   `json:"active"`
	} `json:"tabs"`
}

// shownIn is the browser window that window w is, and the browser it is
// in: the one, among the windows of the browsers connected, whose tab in
// front has a title w's title starts with. Of several, it is one in a
// browser of w's app, as each says its name ("edge" for a window of
// "msedge"); then the one with the longest title; then the focused
// window's. When no title matches, a window of a browser of w's app whose
// tab in front has no title, as the new tab page, whose title a browser
// does not give the extension, is the one, the focused one first: that
// browser answers for its windows all the same. The browser is nil for
// none; an error is a browser's that could not be asked, when none was
// found.
func (p *Pages) shownIn(ctx context.Context, w desktop.Window) (*Browser, helloWindow, error) {
	title, app := strings.TrimSpace(w.Title), strings.ToLower(w.App)
	var in, blind *Browser
	var best, blindWin helloWindow
	var failed error
	bestOwn, bestLen, bestFocused := false, -1, false
	for _, b := range p.link.Browsers() {
		raw, err := b.Call(ctx, "hello", nil)
		if err != nil {
			failed = err
			continue
		}
		var h struct {
			Browser string        `json:"browser"`
			Windows []helloWindow `json:"windows"`
		}
		if err := json.Unmarshal(raw, &h); err != nil {
			failed = fmt.Errorf("read the browser's windows: %w", err)
			continue
		}
		own := h.Browser != "" && strings.Contains(app, h.Browser)
		for _, bw := range h.Windows {
			if bw.Tab == nil {
				continue
			}
			t := strings.TrimSpace(bw.Tab.Title)
			if t == "" && own && (blind == nil || bw.Focused && !blindWin.Focused) {
				blind, blindWin = b, bw
			}
			if t == "" || !strings.HasPrefix(title, t) {
				continue
			}
			better := own != bestOwn && own ||
				own == bestOwn && (len(t) > bestLen || len(t) == bestLen && bw.Focused && !bestFocused)
			if better {
				in, best, bestOwn, bestLen, bestFocused = b, bw, own, len(t), bw.Focused
			}
		}
	}
	if in == nil && blind != nil {
		return blind, blindWin, nil
	}
	if in == nil {
		return nil, helloWindow{}, failed
	}
	return in, best, nil
}

// Tabs lists window w's tabs, as desktop.Pages: those of the browser
// window it is, each address as the extension cuts it, to its scheme,
// host and path.
func (p *Pages) Tabs(ctx context.Context, w desktop.Window) ([]desktop.Tab, bool, error) {
	if !desktop.IsBrowser(w.App) || !p.link.Connected() {
		return nil, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	b, bw, err := p.shownIn(ctx, w)
	if b == nil {
		return nil, false, err
	}
	tabs := []desktop.Tab{}
	for _, t := range bw.Tabs {
		tabs = append(tabs, desktop.Tab{ID: t.ID, Title: t.Title, Address: t.URL, Active: t.Active})
	}
	return tabs, true, nil
}

// ShowTab brings tab id of window w to the front of its window, as
// desktop.Pages.
func (p *Pages) ShowTab(ctx context.Context, w desktop.Window, id int64) error {
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	b, _, err := p.shownIn(ctx, w)
	if b == nil {
		return cmp.Or(err, fmt.Errorf("no browser extension answers for window %d", w.ID))
	}
	_, err = b.Call(ctx, "show", map[string]any{"tab": id})
	return err
}

// Load loads urls in window w, as desktop.Pages: the first in the tab in
// front, the others in new tabs beside it. The browser answers once the
// first page has loaded, or after a while when it has not, so the window
// no longer shows the page before.
func (p *Pages) Load(ctx context.Context, w desktop.Window, urls []string) error {
	ctx, cancel := context.WithTimeout(ctx, loadWait)
	defer cancel()
	b, tab, err := p.tabOf(ctx, w)
	if b == nil || tab == 0 {
		return cmp.Or(err, fmt.Errorf("no browser extension answers for window %d", w.ID))
	}
	_, err = b.Call(ctx, "load", map[string]any{"tab": tab, "urls": urls})
	return err
}

// Tree reads window w, as desktop.Pages: the window as accessibility
// gives it, its tabs and toolbar and what else the browser draws, with
// its page's part, the document, read from the page instead: its name the
// page's title, its value the page's address, its elements the page's,
// then any frame's page as accessibility gives it.
// Where accessibility gives no window or no document, it is the window
// and its page alone. ok is false for a window that is no browser's, none
// the extension answers for, and a read that failed.
func (p *Pages) Tree(ctx context.Context, w desktop.Window) (*desktop.Element, bool, error) {
	if !desktop.IsBrowser(w.App) || !p.link.Connected() {
		return nil, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	b, tab, err := p.tabOf(ctx, w)
	if err != nil || tab == 0 {
		return nil, false, err
	}
	raw, err := b.Call(ctx, "read", map[string]any{"tab": tab})
	if err != nil {
		return nil, false, err
	}
	var page struct {
		Title    string  `json:"title"`
		Address  string  `json:"address"`
		Elements []node  `json:"elements"`
		Width    float64 `json:"width"`
		Height   float64 `json:"height"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, false, fmt.Errorf("read the page: %w", err)
	}
	var elements []*desktop.Element
	for _, n := range page.Elements {
		elements = append(elements, n.element(b, tab, w))
	}
	alone := &desktop.Element{Role: "window", Name: w.Title, Children: []*desktop.Element{
		{Role: "document", Name: page.Title, Value: page.Address, Children: elements}}}
	if p.backend == nil {
		return alone, true, nil
	}
	root, err := p.backend.Tree(ctx, w)
	if err != nil {
		return alone, true, nil
	}
	doc := find(root, func(e *desktop.Element) bool { return e.Role == "document" })
	if doc == nil {
		release(p.backend, root)
		return alone, true, nil
	}
	// The page's part as accessibility read it goes back; the page's own
	// read takes its place. A frame in it, a document of its own that the
	// page reader does not read, stays as accessibility read it, after
	// the page's elements. Where the document is on the screen is kept,
	// as it places the page's elements.
	var frames []*desktop.Element
	for _, c := range doc.Children {
		frames = append(frames, p.framesIn(c)...)
	}
	// A frame of the page's own site the page's read read into is the
	// page's: its document as accessibility read it, of the frame page's
	// title, goes back, so nothing of it shows twice.
	read := framesRead(elements)
	frames = slices.DeleteFunc(frames, func(f *desktop.Element) bool {
		if !read[strings.TrimSpace(f.Name)] {
			return false
		}
		release(p.backend, f)
		return true
	})
	if at, err := p.backend.Bounds(ctx, doc.Ref); err == nil && at.W > 0 && page.Width > 0 {
		p.mu.Lock()
		p.views[w.ID] = view{width: page.Width, height: page.Height, at: at}
		p.mu.Unlock()
	}
	doc.Name, doc.Value, doc.Children = page.Title, page.Address, append(elements, frames...)
	return root, true, nil
}

// framesRead are the titles of the pages of the frames the page's read
// read into, among elements and theirs.
func framesRead(elements []*desktop.Element) map[string]bool {
	out := map[string]bool{}
	var walk func([]*desktop.Element)
	walk = func(es []*desktop.Element) {
		for _, e := range es {
			if e.Role == "frame" {
				out[strings.TrimSpace(e.Value)] = true
			}
			walk(e.Children)
		}
	}
	walk(elements)
	return out
}

// framesIn gives the documents at or under e, a frame's page each, whole,
// and gives back to the backend every handle of e's that is in none.
func (p *Pages) framesIn(e *desktop.Element) []*desktop.Element {
	if e.Role == "document" {
		return []*desktop.Element{e}
	}
	var frames []*desktop.Element
	for _, c := range e.Children {
		frames = append(frames, p.framesIn(c)...)
	}
	e.Children = nil
	release(p.backend, e)
	return frames
}

// node is one element of a page's read, in the page reader's short words.
type node struct {
	ID       int64    `json:"i"`
	Role     string   `json:"r"`
	Name     string   `json:"n"`
	Value    string   `json:"v"`
	States   []string `json:"s"`
	HTMLID   string   `json:"d"`
	Press    bool     `json:"p"`
	Settable bool     `json:"e"`
	Children []node   `json:"k"`
	// Other ways to find the element again: its label's words and the
	// hint it shows empty, which a read gives too; and, on the element an
	// action names, its own words and those of the elements nearest it.
	Label       string   `json:"l"`
	Placeholder string   `json:"h"`
	Text        string   `json:"t"`
	Near        []string `json:"x"`
}

// element is n as the driver's element, in tab of browser b, shown in
// window w; one with no number, a text, has no handle.
func (n node) element(b *Browser, tab int64, w desktop.Window) *desktop.Element {
	e := &desktop.Element{Role: n.Role, Name: n.Name, Value: n.Value, States: n.States, ID: n.HTMLID, Press: n.Press, Settable: n.Settable,
		Label: n.Label, Placeholder: n.Placeholder}
	if n.ID > 0 {
		e.Ref = &element{b: b, tab: tab, id: n.ID, win: w}
	}
	for _, c := range n.Children {
		e.Children = append(e.Children, c.element(b, tab, w))
	}
	return e
}

// Outline is window w's page's outline, as desktop.Pages; ok is false as
// Tree's is.
func (p *Pages) Outline(ctx context.Context, w desktop.Window) (string, bool, error) {
	if !desktop.IsBrowser(w.App) || !p.link.Connected() {
		return "", false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	b, tab, err := p.tabOf(ctx, w)
	if err != nil || tab == 0 {
		return "", false, err
	}
	raw, err := b.Call(ctx, "outline", map[string]any{"tab": tab})
	if err != nil {
		return "", false, err
	}
	var o struct {
		Title   string `json:"title"`
		Address string `json:"address"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return "", false, fmt.Errorf("read the page's outline: %w", err)
	}
	return fmt.Sprintf("page %q at %s\n%s", o.Title, o.Address, o.Text), true, nil
}

// Owns reports whether ref is a page's element.
func (p *Pages) Owns(ref any) bool {
	_, ok := ref.(*element)
	return ok
}

// act calls the page's call on the element ref, with more params; an
// element gone from the page is desktop.ErrGone.
func (p *Pages) act(ctx context.Context, call string, ref any, more map[string]any) (json.RawMessage, error) {
	e := ref.(*element)
	params := map[string]any{"tab": e.tab, "id": e.id}
	for k, v := range more {
		params[k] = v
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	raw, err := e.b.Call(ctx, call, params)
	if err != nil && strings.Contains(err.Error(), "gone from the page") {
		return nil, fmt.Errorf("%w: %v", desktop.ErrGone, err)
	}
	return raw, err
}

// Press presses the element as the page's own click.
func (p *Pages) Press(ctx context.Context, ref any) error {
	_, err := p.act(ctx, "press", ref, nil)
	return err
}

// WatchPress has the element's page watch for the next press on it or
// inside it, as desktop.Pages: the page's "watch" call arms it and gives
// a watch's number; its "reached" call, with that number, says whether
// the press came, waiting a moment for it, as the page hears a press a
// little after it is sent.
func (p *Pages) WatchPress(ctx context.Context, ref any) (func(context.Context) bool, error) {
	raw, err := p.act(ctx, "watch", ref, nil)
	if err != nil {
		return nil, err
	}
	var w struct {
		Watch int64 `json:"watch"`
	}
	if err := json.Unmarshal(raw, &w); err != nil || w.Watch == 0 {
		return nil, fmt.Errorf("the page gave no watch for the press: %s", raw)
	}
	return func(ctx context.Context) bool {
		raw, err := p.act(ctx, "reached", ref, map[string]any{"watch": w.Watch})
		var r struct {
			Reached bool `json:"reached"`
		}
		return err == nil && json.Unmarshal(raw, &r) == nil && r.Reached
	}, nil
}

// Focus gives the element the keyboard focus. One whose tab is not the
// one in front of its window is refused: the keys sent after it go to the
// page in front, which is another page.
func (p *Pages) Focus(ctx context.Context, ref any) error {
	front, err := p.inFront(ctx, ref.(*element))
	if err != nil {
		return err
	}
	if !front {
		return errors.New("the element's tab is behind another: show it with show_tab or read the window again")
	}
	_, err = p.act(ctx, "focus", ref, nil)
	return err
}

// inFront reports whether element e's tab is the one in front of its
// window, as its browser says now. A tab closed is desktop.ErrGone.
func (p *Pages) inFront(ctx context.Context, e *element) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	raw, err := e.b.Call(ctx, "hello", nil)
	if err != nil {
		return false, err
	}
	var h struct {
		Windows []helloWindow `json:"windows"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return false, fmt.Errorf("read the browser's windows: %w", err)
	}
	for _, bw := range h.Windows {
		for _, t := range bw.Tabs {
			if t.ID == e.tab {
				return t.Active, nil
			}
		}
	}
	return false, fmt.Errorf("%w: its tab is closed", desktop.ErrGone)
}

// SetValue puts value in the element, as typing it would.
func (p *Pages) SetValue(ctx context.Context, ref any, value string) error {
	_, err := p.act(ctx, "set", ref, map[string]any{"value": value})
	return err
}

// Options names a dropdown's options.
func (p *Pages) Options(ctx context.Context, ref any) ([]string, error) {
	raw, err := p.act(ctx, "options", ref, nil)
	if err != nil {
		return nil, err
	}
	var o struct {
		Options []string `json:"options"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, fmt.Errorf("read the dropdown's options: %w", err)
	}
	return o.Options, nil
}

// SelectText is not done through the page yet: the driver selects with
// the pointer.
func (p *Pages) SelectText(context.Context, any, func(string) (int, int, error)) error {
	return desktop.ErrNoAction
}

// Bounds is where the element is on the screen: its place in the page's
// view, scaled by the view's size on the screen, which accessibility says
// as the place of the window's document.
func (p *Pages) Bounds(ctx context.Context, ref any) (desktop.Rect, error) {
	raw, err := p.act(ctx, "rect", ref, nil)
	if err != nil {
		return desktop.Rect{}, err
	}
	var r struct{ X, Y, W, H, Width, Height float64 }
	if err := json.Unmarshal(raw, &r); err != nil {
		return desktop.Rect{}, fmt.Errorf("read where the element is: %w", err)
	}
	v, err := p.view(ctx, ref.(*element).win, r.Width, r.Height)
	if err != nil {
		return desktop.Rect{}, err
	}
	scale := float64(v.at.W) / r.Width
	return desktop.Rect{X: v.at.X + int(r.X*scale), Y: v.at.Y + int(r.Y*scale), W: int(r.W * scale), H: int(r.H * scale)}, nil
}

// errNoView is a page whose view accessibility does not place.
var errNoView = errors.New("the page's view was not found on the screen")

// view is where window w's page view is on the screen, found through
// accessibility the first time, and again once the view's size in the
// page's pixels changes, as when the window is resized or zoomed.
func (p *Pages) view(ctx context.Context, w desktop.Window, width, height float64) (view, error) {
	p.mu.Lock()
	v, ok := p.views[w.ID]
	p.mu.Unlock()
	if ok && v.width == width && v.height == height {
		return v, nil
	}
	if p.backend == nil || width <= 0 {
		return view{}, errNoView
	}
	root, err := p.backend.Tree(ctx, w)
	if err != nil {
		return view{}, fmt.Errorf("find the page's view: %w", err)
	}
	defer release(p.backend, root)
	doc := find(root, func(e *desktop.Element) bool { return e.Role == "document" })
	if doc == nil {
		return view{}, errNoView
	}
	at, err := p.backend.Bounds(ctx, doc.Ref)
	if err != nil || at.W <= 0 {
		return view{}, errNoView
	}
	v = view{width: width, height: height, at: at}
	p.mu.Lock()
	p.views[w.ID] = v
	p.mu.Unlock()
	return v, nil
}

// find is the first element under root, root first, that match takes.
func find(root *desktop.Element, match func(*desktop.Element) bool) *desktop.Element {
	if match(root) {
		return root
	}
	for _, c := range root.Children {
		if f := find(c, match); f != nil {
			return f
		}
	}
	return nil
}

// release gives back the handles of a read through accessibility, on a
// backend that holds something for them.
func release(b desktop.Backend, root *desktop.Element) {
	rel, ok := b.(desktop.Releaser)
	if !ok {
		return
	}
	var refs []any
	var visit func(*desktop.Element)
	visit = func(e *desktop.Element) {
		if e.Ref != nil {
			refs = append(refs, e.Ref)
		}
		for _, c := range e.Children {
			visit(c)
		}
	}
	visit(root)
	rel.Release(refs)
}
