// The page reader on the patterns modern web apps are built with, in a
// real Chrome: each a page of testdata that holds one pattern, read
// through the extension as the driver reads a page.

//go:build !windows

package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// readServed opens testdata's page in Chrome, served, and reads it through
// the extension until the read holds an element of role and name, which
// it gives with the window and the pages that read it. It fails the test
// with the last read when none comes within 15 seconds.
func readServed(t *testing.T, page, title, role, name string) (*desktop.Element, *Pages, desktop.Window) {
	t.Helper()
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	send("Target.createTarget", map[string]string{"url": srv.URL + "/" + page})
	pages := NewPages(l, nil)
	w := desktop.Window{ID: 1, App: "chrome", Title: title}
	var root *desktop.Element
	var err error
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		var r *desktop.Element
		var ok bool
		if r, ok, err = pages.Tree(context.Background(), w); ok && err == nil {
			root = r
			if el := find(r, named(role, name)); el != nil {
				return root, pages, w
			}
		}
	}
	read, _ := json.Marshal(root)
	t.Fatalf("no %s %q in the read: %v; the read: %s", role, name, err, read)
	return nil, nil, w
}

// TestChromeReadsAPageWithEscapedClassNames checks that a page whose style
// sheets hold hover rules on class names with escaped characters, as
// utility classes name them ("hover:underline"), is read: the reader asks
// which elements those rules name, and a selector cut at an escape would
// fail the whole read. A rule naming its element by an attribute names
// it too.
func TestChromeReadsAPageWithEscapedClassNames(t *testing.T) {
	root, _, _ := readServed(t, "escaped.html", "Test Escaped", "button", "Docs")
	for _, name := range []string{"Blog", "Card"} {
		if el := find(root, named("heading", name)); el == nil || !el.Press {
			t.Errorf("the heading %q a hover rule names read as %+v, want one a press acts on", name, el)
		}
	}
}

// TestChromeReadsWhatShowsOnALongPage checks that a page longer than a
// read still gives what shows in its view: a dialog the page's script
// put at the end of the body, over the page, as apps put their dialogs
// and menus, is read though more elements than a read gives come before
// it; so is a link that lays out no box of its own around a picture in
// the view, as a ribbon's.
func TestChromeReadsWhatShowsOnALongPage(t *testing.T) {
	root, _, _ := readServed(t, "long.html", "Test Long", "button", "Accept all")
	if find(root, named("link", "Source code")) == nil {
		t.Error("no link \"Source code\" in the read")
	}
}

// TestChromeReadsAVisibleElementInAnInvisibleOne checks that an element
// made visible inside one made invisible (visibility: hidden), as a
// toolbar that shows its menu button alone, is read and outlined, while
// the invisible element's own words and buttons are not, nor anything in
// an element not shown at all (display: none).
func TestChromeReadsAVisibleElementInAnInvisibleOne(t *testing.T) {
	root, pages, w := readServed(t, "invisible.html", "Test Invisible", "button", "Open menu")
	for _, gone := range [][2]string{{"button", "Hidden action"}, {"text", "Bar title"}, {"button", "Never shown"}} {
		if find(root, named(gone[0], gone[1])) != nil {
			t.Errorf("the read holds %s %q, which does not show", gone[0], gone[1])
		}
	}
	out, _, err := pages.Outline(context.Background(), w)
	if err != nil || !strings.Contains(out, `"Open menu"`) || strings.Contains(out, "Hidden action") || strings.Contains(out, "Never shown") {
		t.Errorf("the outline: %v\n%s", err, out)
	}
}

// TestChromeReadsAndActsInClosedShadowRoots checks that the parts a custom
// element keeps in a closed shadow root, which the page's other scripts
// cannot reach, are read, outlined and acted on as any other: a field by
// its label there, a button, a button in a closed root inside an open
// one, and one in a frame of the page's own site.
func TestChromeReadsAndActsInClosedShadowRoots(t *testing.T) {
	root, pages, w := readServed(t, "shadow.html", "Test Shadow", "button", "Pay now")
	ctx := context.Background()
	holder := find(root, named("textbox", "Card holder"))
	if holder == nil || find(root, named("button", "Deep inside")) == nil || find(root, named("button", "Framed")) == nil {
		t.Fatalf("the closed roots' field, deep button and framed button are not all read")
	}
	if err := pages.SetValue(ctx, holder.Ref, "Asha"); err != nil {
		t.Fatal(err)
	}
	if err := pages.Press(ctx, find(root, named("button", "Pay now")).Ref); err != nil {
		t.Fatal(err)
	}
	shows(t, pages, w, "paid Asha")
	out, _, err := pages.Outline(ctx, w)
	if err != nil || !strings.Contains(out, `"Pay now"`) || !strings.Contains(out, `<input id="holder"`) {
		t.Errorf("the outline: %v\n%s", err, out)
	}
}

// TestChromeCapturesInClosedShadowRoots checks that what a person does in
// a closed shadow root is recorded as what they did it to, not the custom
// element around it: a field typed into, by its label there, and a button
// pressed, in a root inside an open one too; and that the driver's watch
// for a press sees one land there.
func TestChromeCapturesInClosedShadowRoots(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/shadow.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	send("Emulation.setFocusEmulationEnabled", map[string]bool{"enabled": true}, who.page)

	pages := NewPages(l, nil)
	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flush, err := pages.Capture(ctx, func(a desktop.PageAction) {
		el := a.Chain[len(a.Chain)-1]
		mu.Lock()
		got = append(got, a.Kind+" "+el.Role+" "+strconv.Quote(el.Name)+" "+strconv.Quote(a.Value))
		mu.Unlock()
	})
	if err != nil {
		t.Logf("the capture began before the extension: %v", err)
	}
	w := desktop.Window{ID: 1, App: "chrome", Title: "Test Shadow"}
	for deadline := time.Now().Add(30 * time.Second); !pages.Capturing(ctx, w); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page never began recording")
		}
	}
	// pressAt presses the middle of the part a closed root holds, found
	// through the root the page keeps on its window.
	pressAt := func(part string) {
		at := who.say(`(() => { const b = ` + part + `.getBoundingClientRect(); return JSON.stringify([b.x + b.width / 2, b.y + b.height / 2]); })()`)
		var xy [2]float64
		if err := json.Unmarshal([]byte(at), &xy); err != nil {
			t.Fatalf("where %s is: %v (%s)", part, err, at)
		}
		for _, kind := range []string{"mousePressed", "mouseReleased"} {
			send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": xy[0], "y": xy[1], "button": "left", "clickCount": 1}, who.page)
		}
	}
	pressAt(`payRoot.querySelector("input")`)
	who.typeText("Asha")
	pressAt(`payRoot.querySelector("button")`)
	root, _, err := pages.Tree(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	deep := find(root, named("button", "Deep inside"))
	if deep == nil {
		t.Fatal("the button in the closed root is not read")
	}
	watched, err := pages.WatchPress(ctx, deep.Ref)
	if err != nil {
		t.Fatal(err)
	}
	pressAt(`deepRoot.querySelector("button")`)
	if !watched(ctx) {
		t.Error("the watch did not see the press land on the button in the closed root")
	}
	flush(ctx)
	want := []string{`set textbox "Card holder" "Asha"`, `click button "Pay now" ""`, `click button "Deep inside" ""`}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("captured:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestChromeReadsAFileFieldAsAButton checks that a field for a file, which
// a person presses to choose one, reads as a button by its label, as
// Chrome's accessibility tree has it, and not as a box to type in, which
// a step would try to fill.
func TestChromeReadsAFileFieldAsAButton(t *testing.T) {
	root, _, _ := readServed(t, "upload.html", "Test Upload", "button", "Resume")
	if el := find(root, named("button", "Resume")); !el.Press || el.Settable {
		t.Errorf("the file field read as %+v, want one a press acts on and nothing is typed in", el)
	}
}

// TestChromeReadsADetailsSummaryAsAButton checks that the summary of a
// section a person opens and closes (details) reads as a button, as
// Chrome's accessibility tree has it, collapsed, then expanded once it
// is pressed.
func TestChromeReadsADetailsSummaryAsAButton(t *testing.T) {
	root, pages, w := readServed(t, "details.html", "Test Details", "button", "Shipping costs")
	summary := find(root, named("button", "Shipping costs"))
	if !summary.Press || !slices.Contains(summary.States, "collapsed") {
		t.Errorf("the summary read as %+v, want one a press acts on, collapsed", summary)
	}
	if err := pages.Press(context.Background(), summary.Ref); err != nil {
		t.Fatal(err)
	}
	root, _, err := pages.Tree(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	if summary = find(root, named("button", "Shipping costs")); summary == nil || !slices.Contains(summary.States, "expanded") {
		t.Errorf("the summary pressed read as %+v, want expanded", summary)
	}
}

// TestChromeNamesAnElementByWordsItsStyleAdds checks that words a style
// sheet puts before or after an element's own (::before, ::after) name
// it, as Chrome's accessibility tree does, as an icon button's whose only
// words are its style's; a glyph of an icon font, which is no word, does
// not, and the button is named by its title; nor do words the style adds
// and hides, as a tab's copy of its words kept for their room in bold.
func TestChromeNamesAnElementByWordsItsStyleAdds(t *testing.T) {
	root, _, _ := readServed(t, "generated.html", "Test Generated", "button", "Settings")
	for _, want := range [][2]string{{"link", "More →"}, {"button", "Close"}, {"link", "Issues"}} {
		if find(root, named(want[0], want[1])) == nil {
			read, _ := json.Marshal(root)
			t.Errorf("no %s %q in the read: %s", want[0], want[1], read)
		}
	}
}

// TestChromeNamesAnElementByThePartsItHolds checks that a button or a link
// named by what it shows takes each part's own label, as Chrome's
// accessibility tree does: a picture's alt, a drawing's label, an icon's
// label in place of its glyph, and a picture's alt beside words.
func TestChromeNamesAnElementByThePartsItHolds(t *testing.T) {
	root, _, _ := readServed(t, "names.html", "Test Names", "button", "Close")
	for _, want := range [][2]string{{"link", "Home"}, {"button", "Delete row"}, {"link", "Cart 3 items"}} {
		if find(root, named(want[0], want[1])) == nil {
			read, _ := json.Marshal(root)
			t.Errorf("no %s %q in the read: %s", want[0], want[1], read)
		}
	}
}

// TestChromeNamesAnElementByWhatItsSlotsShow checks that a button in a
// custom element's shadow root is named by the words the page puts in it
// through a slot, as Chrome's accessibility tree names it, and by the
// slot's own words when the page puts none.
func TestChromeNamesAnElementByWhatItsSlotsShow(t *testing.T) {
	root, _, _ := readServed(t, "slots.html", "Test Slots", "button", "Save draft")
	if find(root, named("button", "Untitled")) == nil {
		t.Error("no button \"Untitled\" in the read")
	}
}
