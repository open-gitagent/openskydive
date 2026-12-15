// A browser's pages, read and acted on through its extension when it
// answers for the window, and through accessibility when it does not.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Pages is a browser extension's view of the pages it is in (ADR 0014):
// a window whose shown page it answers for is read and acted on through
// the page, any other through the backend's accessibility, so the tools
// work the same either way.
type Pages interface {
	// Tree reads window w's page, root first, as Backend.Tree reads a
	// window; ok is false when no extension answers for w, which is then
	// read through accessibility.
	Tree(ctx context.Context, w Window) (root *Element, ok bool, err error)
	// Owns reports whether ref is a page's element, which the rest act on.
	Owns(ref any) bool
	// Press runs a page element's own action, as Backend.Press does.
	Press(ctx context.Context, ref any) error
	// Focus gives a page's element the keyboard focus.
	Focus(ctx context.Context, ref any) error
	// SetValue replaces a page field's value without typing.
	SetValue(ctx context.Context, ref any, value string) error
	// Bounds is where a page's element is on the screen, or an error
	// when the page's place on the screen is not known.
	Bounds(ctx context.Context, ref any) (Rect, error)
	// SelectText selects the part of a page element's text that span
	// names, as Backend.SelectText does.
	SelectText(ctx context.Context, ref any, span func(text string) (start, end int, err error)) error
	// Options names a dropdown's options, as Lister does.
	Options(ctx context.Context, ref any) ([]string, error)
	// Outline is window w's page's code as an outline: its elements that
	// say something, indented as they sit, with what tells them apart; ok
	// is false when no extension answers for w.
	Outline(ctx context.Context, w Window) (outline string, ok bool, err error)
	// Capture has the extension capture what a person does in each page,
	// every action given to seen in order, until ctx ends. flush has the
	// pages give what they still hold, as a field typed into and not left
	// yet, to seen before it returns. An error says why no page is
	// captured now; the capture stands, as a browser may come later.
	Capture(ctx context.Context, seen func(PageAction)) (flush func(context.Context), err error)
	// Capturing reports whether what a person does in window w's page is
	// the extension's to capture now, so the driver's own capture leaves
	// it out.
	Capturing(ctx context.Context, w Window) bool
	// Browsers names each browser whose extension is connected now, as
	// "chrome" or "edge".
	Browsers(ctx context.Context) []string
	// Tabs lists window w's tabs, in the browser's order; ok is false when
	// no extension answers for w.
	Tabs(ctx context.Context, w Window) (tabs []Tab, ok bool, err error)
	// ShowTab brings tab id of window w to the front of its window.
	ShowTab(ctx context.Context, w Window, id int64) error
	// Load loads urls in window w: the first in its tab in front, any
	// others in new tabs beside it. An error says no extension answers
	// for w, or the browser would not load them.
	Load(ctx context.Context, w Window, urls []string) error
	// WatchPress has the page of element ref watch, for a moment, for the
	// next press that lands on the element or inside it; reached, called
	// once a press was sent, says whether the page saw it there. An error
	// says the page cannot watch, and nothing is known.
	WatchPress(ctx context.Context, ref any) (reached func(context.Context) bool, err error)
}

// Tab is one tab of a browser's window, as its extension tells it: its
// id, its page's title and address (scheme, host and path, as a query or
// a fragment may hold a session's values), and whether it is the one in
// front.
type Tab struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Address string `json:"address"`
	Active  bool   `json:"active"`
}

// PageAction is what a person did in a page, as its extension saw it, in
// the page's own events: a press before the page reacted to it, a field's
// value once it changed, a dropdown's choice.
type PageAction struct {
	// Window is the browser's window the page shows in.
	Window Window
	// Kind is the action's, as protocol.Captured's: click, set, choose,
	// press or copy; or a mark the person made on the element: check,
	// wait or only_when; or what the person did to the browser itself:
	// navigate (an address the page did not lead to, as one typed in the
	// browser's bar, in Value), new_tab or switch_tab, whose Chain is the
	// window and its page alone.
	Kind string
	// Chain is the element acted on, after its window, its page (a
	// document whose value is the page's address) and the elements it
	// sits in, as ElementAt gives one.
	Chain []*Element
	// Value is a set's text, a choice's option, a press's keys, or what a
	// copy copied; Button a click's; Protected a password field's set,
	// which has no value.
	Value     string
	Button    string
	Protected bool
	// At is when the person did it, as the page saw it; zero when the
	// page does not say.
	At time.Time
	// PageFocused says the page had the keyboard focus when it was done:
	// false for what was done to the browser itself, outside the page.
	PageFocused bool
	// Evidence is what the page showed around the action, as the
	// extension saw it: nil when it tells none. Text is the element's own
	// words and Near those of the elements nearest to it, nearest first,
	// two more ways to find it again; its label and placeholder are the
	// last element of Chain's.
	Evidence *protocol.Evidence
	Text     string
	Near     []string
	// Via is the element the person pressed, as Chain gives the element
	// acted on, when it is another: the label of the box the action acts
	// on. Nil when the person pressed the element itself.
	Via []*Element
	// Nth is the element's place, from 1, among those alike when the way a
	// step names it matched several, as the page counted them; 0 for one.
	// Typed says a set's page answered the keys themselves, so its value
	// is typed, not set. Appended says a set's value is what was typed at
	// the end of a rich editor, to be typed there.
	Nth      int
	Typed    bool
	Appended bool
}

// browserKinds are what a browser's extension tells of the browser
// itself, with no element of a page: a page opened from its bar, a
// bookmark, back or forward; a new tab; a tab brought to the front.
var browserKinds = map[string]bool{protocol.CapturedNavigate: true, protocol.CapturedNewTab: true, protocol.CapturedSwitchTab: true}

// pageAction takes what a person did in a page. One that came after an
// input of the person's still being taken is held until that input is
// captured, then captured after it (untake), so the two keep the order
// they happened in. It is held, not waited for: a flush that input asks
// for goes through the same queue of the page's word, and must not stand
// behind it.
//
// A field's set is never held for the input: the page tells it only once
// the field is left, and the person often leaves it by that very input,
// as a press in another app takes the focus from the browser. Its time
// is when it was told, not when it was typed, so it is kept first.
func (d *Driver) pageAction(ctx context.Context, rec *recording, a PageAction) {
	defer lost("a page's action")
	if len(a.Chain) < 2 || len(a.Chain) < 3 && !browserKinds[a.Kind] && a.Kind != protocol.CapturedPress {
		return // the window and its page alone name nothing, but done to the browser itself, or a key on the page itself
	}
	rec.mu.Lock()
	after := a.Kind != protocol.CapturedSet && !a.At.IsZero() && rec.taking.Before(a.At)
	if !rec.taking.IsZero() && (rec.draining || len(rec.held) > 0 || after) {
		rec.held = append(rec.held, a)
		rec.mu.Unlock()
		return
	}
	rec.mu.Unlock()
	d.capturePage(ctx, rec, a)
}

// capturePage turns what a person did in a page into what the recording
// captures, after any field of a desktop app the person was still in.
// What was done to the browser itself is captured on its window; a key is
// pinned to a page's element only when the page had the keyboard focus.
func (d *Driver) capturePage(ctx context.Context, rec *recording, a PageAction) {
	if c, ok := d.backend.(Capturer); ok {
		d.leave(ctx, c, rec)
	}
	browser := protocol.Target{Window: windowName(a.Window), App: a.Window.App}
	switch a.Kind {
	case protocol.CapturedNavigate:
		rec.add(protocol.Captured{Kind: a.Kind, Target: browser, Matches: 1, Value: a.Value, Evidence: a.Evidence})
		return
	case protocol.CapturedNewTab:
		rec.add(protocol.Captured{Kind: a.Kind, Target: browser, Matches: 1, Evidence: a.Evidence})
		return
	case protocol.CapturedSwitchTab:
		// The tab brought to the front, by its page's title and address.
		browser.Window = strings.TrimSpace(a.Chain[1].Name)
		rec.add(protocol.Captured{Kind: a.Kind, Target: browser, Matches: 1, Value: a.Value, Evidence: a.Evidence})
		return
	case protocol.CapturedPress:
		if !a.PageFocused {
			return // a key done while the browser's own part had the focus: no page's element took it
		}
		if len(a.Chain) == 2 {
			// A key on the page itself, no element of it focused, as Ctrl+K
			// that opens a docs site's search: pressed in the window, as the
			// page's whole text names nothing a run could find.
			rec.add(protocol.Captured{Kind: a.Kind, Target: browser, Matches: 1, Value: a.Value, Page: pageOf(a.Window, a.Chain), Evidence: a.Evidence})
			return
		}
	}
	el := a.Chain[len(a.Chain)-1]
	t := targetOf(a.Window, a.Chain)
	if len(a.Via) >= 3 {
		via := targetOf(a.Window, a.Via)
		t.Via = &via
	}
	t.Text = lineText(a.Text, maxOwnText)
	t.Nth = a.Nth
	for _, near := range a.Near[:min(len(a.Near), maxNear)] {
		t.Near = append(t.Near, lineText(near, maxOwnText))
	}
	page := pageOf(a.Window, a.Chain)
	switch a.Kind {
	case protocol.CapturedClick:
		at := a.At
		if at.IsZero() {
			at = time.Now()
		}
		if rec.toldBefore(t, at, true) {
			return // the driver kept it already, not knowing in time the page was captured
		}
		n, counts := d.matches(ctx, a.Window, t)
		rec.add(protocol.Captured{Kind: a.Kind, Target: t, Matches: n, RowCounts: counts, Button: a.Button, Count: 1, Submits: submits(el), Page: page, Evidence: a.Evidence})
	case protocol.CapturedCopy, protocol.CapturedCheck, protocol.CapturedWait, protocol.CapturedOnlyWhen, protocol.CapturedHover:
		n, counts := d.matches(ctx, a.Window, t)
		rec.add(protocol.Captured{Kind: a.Kind, Target: t, Matches: n, RowCounts: counts, Value: a.Value, Page: page, Evidence: a.Evidence})
	case protocol.CapturedSet, protocol.CapturedChoose, protocol.CapturedPress:
		rec.add(protocol.Captured{Kind: a.Kind, Target: t, Matches: 1, Value: a.Value, Protected: a.Protected, Typed: a.Typed, Appended: a.Appended,
			Page: page, Evidence: a.Evidence})
	}
}

// inPage reports whether a press at the end of chain, in window w, is in
// a page its extension captures: one under the page's document, and in
// no frame of it, a document of its own, which the extension does not
// see into.
func (d *Driver) inPage(ctx context.Context, w Window, chain []*Element) bool {
	documents := 0
	for _, e := range chain {
		if e.Role == "document" {
			documents++
		}
	}
	return d.opts.Pages != nil && documents == 1 && d.opts.Pages.Capturing(ctx, w)
}

// outlinePage gives a browser window's page's outline, for an agent to
// read the page's own code where a read of its elements is not enough.
func (d *Driver) outlinePage(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		PID      int   `json:"pid"`
		WindowID int64 `json:"window_id"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	w, err := d.window(ctx, a.WindowID, a.PID)
	if err != nil {
		return nil, err
	}
	if d.opts.Pages == nil {
		return nil, errors.New("no browser extension is on this computer: read the window with read_window")
	}
	text, ok, err := d.opts.Pages.Outline(ctx, w)
	switch {
	case err != nil:
		return nil, fmt.Errorf("outline window %d's page: %w", w.ID, err)
	case !ok:
		return nil, fmt.Errorf("window %d shows no page the browser extension reads: read it with read_window", w.ID)
	}
	return &result{text: fmt.Sprintf("window %d %q, its page's outline:\n%s", w.ID, w.Title, text),
		structured: map[string]any{"window_id": w.ID}}, nil
}

// findBrowsers names the browsers whose extension is connected, so a
// person, or a computer's health, can tell whether pages are read through
// the extension or through accessibility alone.
func (d *Driver) findBrowsers(ctx context.Context, _ json.RawMessage) (*result, error) {
	names := []string{}
	if d.opts.Pages != nil {
		names = append(names, d.opts.Pages.Browsers(ctx)...)
	}
	text := "no browser's extension is connected: pages are read through accessibility"
	if len(names) > 0 {
		text = "the browser extension is connected in: " + strings.Join(names, ", ")
	}
	return &result{text: text, structured: map[string]any{"browsers": names}}, nil
}

// tree reads window w: through its page when the extension answers for
// it, otherwise through accessibility; a field read with no label gets
// the text just before it as one (fillLabels). A page read that fails is read
// through accessibility too, so a page the extension cannot read is still
// read.
func (d *Driver) tree(ctx context.Context, w Window) (*Element, error) {
	if d.opts.Pages != nil {
		if root, ok, err := d.opts.Pages.Tree(ctx, w); ok && err == nil {
			pointerOnly(w, root)
			fillLabels(root, d.onPage)
			return root, nil
		}
	}
	root, err := d.backend.Tree(ctx, w)
	if err == nil && root != nil {
		pointerOnly(w, root)
		fillLabels(root, d.onPage)
	}
	return root, err
}

// pointerOnly marks the buttons of a browser's own, outside its page, as
// Back and Refresh, as having no action of their own, so a click on one
// goes with the pointer: Edge answers an accessibility press on its Back
// button and does nothing.
func pointerOnly(w Window, root *Element) {
	if !IsBrowser(w.App) || root == nil {
		return
	}
	var walk func(e *Element)
	walk = func(e *Element) {
		if e.Role == "document" {
			return // the page's own buttons keep their action
		}
		if e.Role == "button" {
			e.Press = false
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(root)
}

// onPage reports whether ref is a page's element.
func (d *Driver) onPage(ref any) bool {
	return d.opts.Pages != nil && d.opts.Pages.Owns(ref)
}

// pressRef presses the element ref, through its page or accessibility.
func (d *Driver) pressRef(ctx context.Context, ref any) error {
	if d.onPage(ref) {
		return d.opts.Pages.Press(ctx, ref)
	}
	return d.backend.Press(ctx, ref)
}

// focus gives the element ref the keyboard focus.
func (d *Driver) focus(ctx context.Context, ref any) error {
	if d.onPage(ref) {
		return d.opts.Pages.Focus(ctx, ref)
	}
	return d.backend.Focus(ctx, ref)
}

// setValue puts value in the element ref.
func (d *Driver) setValue(ctx context.Context, ref any, value string) error {
	if d.onPage(ref) {
		return d.opts.Pages.SetValue(ctx, ref, value)
	}
	return d.backend.SetValue(ctx, ref, value)
}

// bounds is where the element ref is on the screen.
func (d *Driver) bounds(ctx context.Context, ref any) (Rect, error) {
	if d.onPage(ref) {
		return d.opts.Pages.Bounds(ctx, ref)
	}
	return d.backend.Bounds(ctx, ref)
}

// selectText selects the span of the element ref's text.
func (d *Driver) selectText(ctx context.Context, ref any, span func(text string) (int, int, error)) error {
	if d.onPage(ref) {
		return d.opts.Pages.SelectText(ctx, ref, span)
	}
	return d.backend.SelectText(ctx, ref, span)
}
