// The real browser's test of the link: Chrome started with the extension,
// which starts the driver's program as its host, which reaches the driver.

//go:build !windows

package browser

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestChromeLinksTheExtensionToTheDriver starts Chrome with the extension
// loaded and the driver's program registered as its host, and checks that
// the extension reaches the driver and says hello, with Chrome's windows,
// and answers the driver's call. It runs when DRIVER_TEST_BROWSER=1, with
// Chrome at CHROME_PATH or where it is usually installed.
func TestChromeLinksTheExtensionToTheDriver(t *testing.T) {
	l, events, _ := withChrome(t)
	select {
	case e := <-events:
		if !strings.Contains(string(e), `"event":"hello"`) || !strings.Contains(string(e), `"browser":"chrome"`) {
			t.Fatalf("the extension's first word: %s", e)
		}
		t.Logf("hello: %s", e)
	case <-time.After(30 * time.Second):
		t.Fatal("the extension never reached the driver")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := browsers(t, l, 1)[0].Call(ctx, "hello", nil)
	if err != nil || !strings.Contains(string(got), `"windows":[`) {
		t.Errorf("the hello call: %s, %v", got, err)
	}
}

// TestChromeReadsAndActsOnAPage checks a real page through the extension:
// a field by its label, a button by its aria-label alone, a dropdown with
// its choice, a button in a shadow root, a password read with no value, as
// is each field the page marks or names for a secret, and a hidden token
// not read at all; a value set as typing, which the page's
// own handler hears; a choice made; a button pressed; one far below the
// view scrolled to and pressed; a cell, words that take a press and an
// icon named by its title, each pressed; and the page's outline, its
// code's elements with what tells them apart, and no secret.
func TestChromeReadsAndActsOnAPage(t *testing.T) {
	l, _, send := withChrome(t)
	page, err := filepath.Abs("testdata/form.html")
	if err != nil {
		t.Fatal(err)
	}
	send("Target.createTarget", map[string]string{"url": "file://" + page})
	pages := NewPages(l, nil)
	ctx := context.Background()
	w := desktop.Window{ID: 1, App: "chrome", Title: "Bank Accounts"}
	var root *desktop.Element
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		r, ok, err := pages.Tree(ctx, w)
		if ok && err == nil && find(r, named("textbox", "Account Name")) != nil {
			root = r
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the page was never read: %v, %v", ok, err)
		}
	}
	all, _ := json.Marshal(root)
	t.Logf("read: %s", all)
	for _, secret := range []string{"4412-9", "tok-hidden-456", "tok-meta-123", "551234", "hunter2-clear", "8841-77"} {
		if strings.Contains(string(all), secret) {
			t.Errorf("the read holds %q", secret)
		}
	}
	// A field marked for a secret in any case, one named for a password
	// though it shows in clear, one the page masks by its style, and a
	// code typed a character a box: each protected, with no value.
	for _, name := range []string{"Code", "Sign-in word", "Card digits", "Box 1", "Box 2", "Box 3", "Box 4"} {
		if f := find(root, named("textbox", name)); f == nil || f.Value != "" || !slices.Contains(f.States, "protected") {
			t.Errorf("the field %q read as %+v, want no value, protected", name, f)
		}
	}
	for _, want := range [][2]string{{"textbox", "Account Name"}, {"button", "Search"}, {"button", "Save"}, {"button", "Inside"}, {"button", "Far"}} {
		if find(root, named(want[0], want[1])) == nil {
			t.Errorf("no %s %q in the read", want[0], want[1])
		}
	}
	if pin := find(root, named("textbox", "PIN")); pin == nil || !slices.Contains(pin.States, "protected") || pin.Value != "" {
		t.Errorf("the PIN field read as %+v", pin)
	}
	if by := find(root, named("combobox", "Search By")); by == nil || by.Value != "Bank Name" {
		t.Errorf("the dropdown read as %+v", by)
	}

	act := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	act("set the name", pages.SetValue(ctx, find(root, named("textbox", "Account Name")).Ref, "Payroll USD"))
	act("choose Bank Number", pages.SetValue(ctx, find(root, named("combobox", "Search By")).Ref, "Bank Number"))
	act("press Save", pages.Press(ctx, find(root, named("button", "Save")).Ref))
	shows(t, pages, w, "typed: Payroll USD", "chosen: number", "saved Payroll USD")
	act("press Far", pages.Press(ctx, find(root, named("button", "Far")).Ref))
	shows(t, pages, w, "far pressed")
	act("press Inside", pages.Press(ctx, find(root, named("button", "Inside")).Ref))
	shows(t, pages, w, "inside pressed")
	// What a recording names can be pressed: a table's cell, words the
	// page takes a press on, what holds such words, and an icon by its
	// title.
	for _, c := range [][3]string{{"cell", "Harbor Savings Bank", "cell pressed"}, {"text", "More details", "more shown"},
		{"text", "Payables 42", "card opened"}, {"text", "Delete row", "row deleted"}} {
		el := find(root, named(c[0], c[1]))
		if el == nil || el.Ref == nil || !el.Press {
			t.Errorf("%s %q read as %+v, want one a press acts on", c[0], c[1], el)
			continue
		}
		act("press "+c[1], pages.Press(ctx, el.Ref))
		shows(t, pages, w, c[2])
	}

	out, ok, err := pages.Outline(ctx, w)
	if !ok || err != nil {
		t.Fatalf("the outline: %v, %v", ok, err)
	}
	t.Logf("outline:\n%s", out)
	for _, want := range []string{`<input id="name" type="text" value="Payroll USD">`, `<button type="button" aria-label="Search">`,
		`<select id="by" value="number">`, `<option selected> "Bank Number"`, `<label for="name">`, `"row deleted"`, `<button type="button">`} {
		if !strings.Contains(out, want) {
			t.Errorf("the outline lacks %s", want)
		}
	}
	for _, secret := range []string{"4412-9", "tok-hidden-456", "tok-meta-123", "csrf", "551234", "hunter2-clear", "8841-77", `value="Q"`} {
		if strings.Contains(out, secret) {
			t.Errorf("the outline holds %q", secret)
		}
	}
}

// TestChromeCapturesWhatAPersonDoesInAPage checks the recorder in a real
// page, given real input: the pointer over an element draws the box
// around it, naming it and counting the elements alike, and on a page
// larger than a read says it cannot count; a field typed
// into is told as its value once
// the person presses elsewhere; a password as protected, with no value,
// and so a value shaped as a token; a
// button as a click, told with its own name though only an icon shows; a
// press on plain words as no step, unless the page takes presses there; a
// key that may submit as a press after the field it was typed in; a
// field still held when the recording asks is given by a flush; and a
// password the page then shows in clear is still told, read and outlined
// with no value. Words inside what takes a press are told as the whole of
// it, an icon alone by its title, a press on a blank part of a named
// section is no step, and a box that sends on Enter as what
// it held, then the key. A copy of a field is the field's, all of it; a
// copy of part of a text is no step, nor is one with the cursor in a field
// and nothing selected. The box leaves an element the page removes
// under a pointer at rest, as a popup closed by its own Go. A mark chosen after a right press is told on the
// element pressed, and the right press is then no step; a second mark with
// no right press since marks nothing. A key with no element focused is
// a press on the page itself.
func TestChromeCapturesWhatAPersonDoesInAPage(t *testing.T) {
	l, _, send := withChrome(t)
	file, err := filepath.Abs("testdata/form.html")
	if err != nil {
		t.Fatal(err)
	}
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": "file://" + file}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	page := attached.SessionID

	pages := NewPages(l, nil)
	var mu sync.Mutex
	var got []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flush, err := pages.Capture(ctx, func(a desktop.PageAction) {
		el := a.Chain[len(a.Chain)-1]
		line := a.Kind + " " + el.Role + " " + strconv.Quote(el.Name)
		if a.Value != "" {
			line += " = " + strconv.Quote(a.Value)
		}
		if a.Protected {
			line += " protected"
		}
		mu.Lock()
		got = append(got, line)
		mu.Unlock()
	})
	if err != nil {
		// Chrome may not have linked its extension yet: the capture
		// stands, and takes it once it says hello.
		t.Logf("the capture began before the extension: %v", err)
	}
	w := desktop.Window{App: "chrome", Title: "Bank Accounts"}
	for deadline := time.Now().Add(30 * time.Second); !pages.Capturing(ctx, w); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page never began recording")
		}
	}

	// The person: a real pointer and keyboard, through Chrome's own input.
	who := person{t: t, send: send, page: page}
	say, middle, press := who.say, who.middle, who.press
	// The box: the pointer over an element frames it, labelled with what
	// a step would name it by, and coloured by how many elements that
	// names. What it says sits in a closed shadow root, which Chrome's own
	// view of the page sees into, as the page's scripts cannot.
	box := func() string {
		var doc struct{ Root domNode }
		json.Unmarshal(send("DOM.getDocument", map[string]any{"depth": -1, "pierce": true}, page), &doc)
		return doc.Root.boxSays()
	}
	moveTo := func(selector string) {
		x, y := middle(selector)
		send("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, page)
	}
	boxSays := func(selector, want string) {
		t.Helper()
		got := ""
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got = box(); got == want {
				return
			}
		}
		t.Errorf("the box over %s says %q, want %q", selector, got, want)
	}
	for selector, want := range map[string]string{
		`button[aria-label="Search"]`:   `button "Search"|good`,
		`ul[aria-label="Banks"] button`: `button "Pick": 2 alike|bad`,
	} {
		moveTo(selector)
		boxSays(selector, want)
	}
	// A page larger than a read: one found is no proof of one, as more may
	// sit past what was counted, and the box stays grey.
	say(`(() => { const d = document.createElement("div"); d.id = "many"; d.innerHTML = '<span role="note">x</span>'.repeat(6000); document.body.append(d); return ""; })()`)
	moveTo("#status")
	moveTo(`button[aria-label="Search"]`)
	boxSays("Search on a large page", `button "Search": the page is too large to count|uncounted`)
	say(`(() => { document.getElementById("many").remove(); return ""; })()`)
	// A popup the page closes under a pointer at rest, as a click on its
	// Go does: the box no longer frames what is gone.
	moveTo("#go")
	for deadline := time.Now().Add(5 * time.Second); !strings.HasPrefix(box(), `button "Go"|`) && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	say(`(() => { document.getElementById("popup").remove(); return ""; })()`)
	gone := ""
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if gone = box(); !strings.Contains(gone, "Go") {
			break
		}
	}
	if strings.Contains(gone, "Go") {
		t.Errorf("the box still frames %q after its popup closed", gone)
	}
	typeText, key := who.typeText, who.key
	press("#name")
	typeText("Payroll USD")
	press("#pin")
	typeText("9")
	press("#ref")
	typeText("ghp_" + strings.Repeat("Example", 5)) // shaped as a token: told with no value
	press(`button[aria-label="Search"]`)
	press("#status")     // words a press does nothing to: no step
	press("#more")       // words the page takes a press on: a step
	press("#card-title") // words inside what takes the press: named as the whole of it
	press("#trash svg")  // an icon alone: named by its title
	press("#section")    // a blank part of a named section, as to leave a field: no step
	// A mark from the right-click menu: the right press only opens the
	// menu, and is no step once a mark is chosen there.
	x, y := middle("#status")
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "right", "buttons": 2, "clickCount": 1}, page)
	}
	b := browsers(t, l, 1)[0]
	var hello struct {
		Windows []struct {
			Tabs []desktop.Tab
		}
	}
	raw, err := b.Call(ctx, "hello", nil)
	if err != nil || json.Unmarshal(raw, &hello) != nil {
		t.Fatalf("the browser's tabs: %s, %v", raw, err)
	}
	var tabs []desktop.Tab
	for _, bw := range hello.Windows {
		tabs = append(tabs, bw.Tabs...)
	}
	for _, tab := range tabs {
		if tab.Title == "Bank Accounts" {
			if _, err := b.Call(ctx, "mark", map[string]any{"tab": tab.ID, "kind": "check"}); err != nil {
				t.Errorf("the mark: %v", err)
			}
			// A second mark with no right press since, as one chosen in a
			// frame the reader is not in, marks nothing.
			if _, err := b.Call(ctx, "mark", map[string]any{"tab": tab.ID, "kind": "wait"}); err != nil {
				t.Errorf("the second mark: %v", err)
			}
		}
	}
	// A copy: of a field, all of it selected, named as the field and not
	// the section around it; of part of a text, no step, as no run could
	// find that part again by the text's name.
	ctrl := func(name string, code int) {
		for _, kind := range []string{"keyDown", "keyUp"} {
			send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": name, "code": "Key" + strings.ToUpper(name), "windowsVirtualKeyCode": code, "modifiers": 2}, page)
		}
	}
	// Enter in a dropdown closes its list: no step.
	say(`(() => { document.getElementById("by").focus(); return ""; })()`)
	key("Enter", 13)
	press("#custid")
	say(`(() => { document.getElementById("custid").select(); return ""; })()`)
	ctrl("c", 67)
	say(`(() => { document.activeElement.blur(); const t = document.getElementById("refno").firstChild; const r = document.createRange(); r.setStart(t, 4); r.setEnd(t, 9); getSelection().removeAllRanges(); getSelection().addRange(r); return ""; })()`)
	ctrl("c", 67)
	say(`(() => { const n = document.getElementById("notes"); n.focus({ preventScroll: true }); const t = n.firstChild; const r = document.createRange(); r.setStart(t, 8); r.setEnd(t, 13); getSelection().removeAllRanges(); getSelection().addRange(r); return ""; })()`)
	ctrl("c", 67)
	say(`(() => { document.activeElement.blur(); getSelection().removeAllRanges(); return ""; })()`)
	ctrl("c", 67) // nothing selected: nothing copied
	press("#custid")
	ctrl("c", 67) // the cursor in a field, nothing selected: nothing copied either
	press("#chat")
	typeText("hello")
	key("Enter", 13) // the page sends what was typed, and empties the box
	time.Sleep(300 * time.Millisecond)
	press("#name")
	typeText(" x")
	key("Enter", 13)
	press("#name")
	typeText("y")
	// A password the page now shows in clear is a password still.
	press("#show")
	press("#pin")
	typeText("7")
	// A key on the page itself, no element of it focused, as Ctrl+K that
	// opens a docs site's search: a press on the page, not its words.
	say(`(() => { document.activeElement.blur(); return ""; })()`)
	ctrl("k", 75)
	flush(ctx)
	if root, ok, err := pages.Tree(ctx, w); !ok || err != nil {
		t.Errorf("read the page: %v, %v", ok, err)
	} else if pin := find(root, named("textbox", "PIN")); pin == nil || pin.Value != "" || !slices.Contains(pin.States, "protected") {
		t.Errorf("the PIN shown in clear reads as %+v, want no value, protected", pin)
	}
	if text, _, _ := pages.Outline(ctx, w); strings.Contains(text, "4412") {
		t.Errorf("the outline shows the PIN:\n%s", text)
	}
	// The last press put the cursor where the pointer was, in the text:
	// the field holds what the page says it does.
	var held struct {
		Result struct{ Value string }
	}
	json.Unmarshal(send("Runtime.evaluate", map[string]any{"returnByValue": true, "expression": `document.querySelector("#name").value`}, page), &held)

	want := []string{
		`set textbox "Account Name" = "Payroll USD"`,
		`set textbox "PIN" protected`,
		`set textbox "Reference" protected`,
		`click button "Search"`,
		`click text "More details"`,
		`click text "Payables 42"`,
		`click text "Delete row"`,
		`check text "row deleted"`,
		`copy textbox "Customer ID" = "CUST-7781"`,
		`set textbox "Message" = "hello"`,
		`press textbox "Message" = "enter"`,
		`set textbox "Account Name" = "Payroll USD x"`,
		`press textbox "Account Name" = "enter"`,
		`set textbox "Account Name" = ` + strconv.Quote(held.Result.Value),
		`click button "Show PIN"`,
		`set textbox "PIN" protected`,
		`press document "Bank Accounts" = "ctrl+k"`,
	}
	if !strings.Contains(held.Result.Value, "y") {
		t.Fatalf("the field holds %q: the last key never reached it", held.Result.Value)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("captured:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// domNode is a node of a page as Chrome's DevTools give it, shadow roots,
// closed ones too, with it.
type domNode struct {
	NodeName    string    `json:"nodeName"`
	NodeValue   string    `json:"nodeValue"`
	Attributes  []string  `json:"attributes"` // name, value, name, value…
	Children    []domNode `json:"children"`
	ShadowRoots []domNode `json:"shadowRoots"`
}

// boxColours are the box's colours, as a page's style writes them, by
// what each says.
var boxColours = map[string]string{"rgb(21, 128, 61)": "good", "rgb(220, 38, 38)": "bad", "rgb(107, 114, 128)": "uncounted"}

// boxSays is what the recorder's box under n says: its label, then its
// colour's word; "" where no box shows.
func (n domNode) boxSays() string {
	if n.NodeName == "LYDA-BOX" {
		if len(n.ShadowRoots) == 0 || len(n.ShadowRoots[0].Children) == 0 {
			return ""
		}
		frame := n.ShadowRoots[0].Children[0]
		if strings.Contains(frame.attribute("style"), "display: none") || len(frame.Children) == 0 {
			return ""
		}
		label := frame.Children[0]
		text, style := "", label.attribute("style")
		for _, c := range label.Children {
			text += c.NodeValue
		}
		for rgb, word := range boxColours {
			if strings.Contains(style, rgb) {
				return text + "|" + word
			}
		}
		return text + "|" + style
	}
	for _, c := range append(slices.Clone(n.Children), n.ShadowRoots...) {
		if says := c.boxSays(); says != "" {
			return says
		}
	}
	return ""
}

// attribute is the value of n's attribute name, "" for none.
func (n domNode) attribute(name string) string {
	for i := 0; i+1 < len(n.Attributes); i += 2 {
		if n.Attributes[i] == name {
			return n.Attributes[i+1]
		}
	}
	return ""
}

// person drives a page attached to Chrome as session page, through
// Chrome's own input, as a person's pointer and keyboard would.
type person struct {
	t    *testing.T
	send devtools
	page string
}

// say runs expression in the page, and gives its value as text.
func (p person) say(expression string) string {
	p.t.Helper()
	var got struct {
		Result struct{ Value string }
	}
	json.Unmarshal(p.send("Runtime.evaluate", map[string]any{"returnByValue": true, "expression": expression}, p.page), &got)
	return got.Result.Value
}

// middle is where the middle of the element selector names is, in the
// page's view.
func (p person) middle(selector string) (x, y float64) {
	p.t.Helper()
	at := p.say(`(() => { const b = document.querySelector(` + strconv.Quote(selector) +
		`).getBoundingClientRect(); return JSON.stringify([b.x + b.width / 2, b.y + b.height / 2]); })()`)
	var xy [2]float64
	if err := json.Unmarshal([]byte(at), &xy); err != nil {
		p.t.Fatalf("where %s is: %v (%s)", selector, err, at)
	}
	return xy[0], xy[1]
}

// press presses and lets go the left button on the element selector
// names.
func (p person) press(selector string) {
	p.t.Helper()
	x, y := p.middle(selector)
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		p.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "clickCount": 1}, p.page)
	}
}

// typeText types text where the keyboard is.
func (p person) typeText(text string) {
	p.send("Input.insertText", map[string]string{"text": text}, p.page)
}

// key presses and lets go the key name, of Windows' key code code.
func (p person) key(name string, code int) {
	for _, kind := range []string{"keyDown", "keyUp"} {
		p.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": name, "code": name, "windowsVirtualKeyCode": code}, p.page)
	}
}

// named matches an element of role and name.
func named(role, name string) func(*desktop.Element) bool {
	return func(e *desktop.Element) bool { return e.Role == role && e.Name == name }
}

// shows checks that window w's page now shows each of texts.
func shows(t *testing.T, pages *Pages, w desktop.Window, texts ...string) {
	t.Helper()
	root, ok, err := pages.Tree(context.Background(), w)
	if !ok || err != nil {
		t.Fatalf("read the page again: %v, %v", ok, err)
	}
	all, _ := json.Marshal(root)
	for _, text := range texts {
		if !strings.Contains(string(all), text) {
			t.Errorf("the page does not show %q: %s", text, all)
		}
	}
}

// withChrome starts Chrome, headless, with the extension and the driver's
// program as its host, linked to a driver's end it returns, with the
// events the extension sends and a way to send Chrome DevTools calls. It
// runs when DRIVER_TEST_BROWSER=1.
func withChrome(t *testing.T) (*Link, chan json.RawMessage, devtools) {
	t.Helper()
	if os.Getenv("DRIVER_TEST_BROWSER") != "1" {
		t.Skip("needs Chrome: set DRIVER_TEST_BROWSER=1 to run it")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(t.TempDir(), "desktop-driver")
	if out, err := exec.Command("go", "build", "-o", host, filepath.Join(root, "cmd", "desktop-driver")).CombinedOutput(); err != nil {
		t.Fatalf("build the driver: %v\n%s", err, out)
	}
	ext := filepath.Join(root, "extension")
	// A profile of its own, removed once Chrome has stopped. Chrome's
	// other processes may still write to it a moment after Chrome is
	// killed, so the removal is tried for a while, and fails no test.
	profile, err := os.MkdirTemp("", "osd-chrome")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 30 {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	hosts := filepath.Join(profile, "NativeMessagingHosts")
	os.MkdirAll(hosts, 0o700)
	manifest, _ := json.Marshal(map[string]any{"name": "run.openskydive.agent", "description": "the desktop driver", "path": host,
		"type": "stdio", "allowed_origins": []string{"chrome-extension://" + extensionID(t, ext) + "/"}})
	if err := os.WriteFile(filepath.Join(hosts, "run.openskydive.agent.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	sock := sockPath(t)
	events := make(chan json.RawMessage, 8)
	l, err := Listen(sock, func(_ *Browser, e json.RawMessage) {
		select {
		case events <- e:
		default: // a test not waiting for events drops them
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	send := chrome(t, profile, ext, sock)
	return l, events, send
}

// extensionID is the id Chrome gives the extension in dir: from the key in
// its manifest, the first 32 hex digits of its SHA-256, each written as a
// letter from a to p.
func extensionID(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Key string `json:"key"`
	}
	json.Unmarshal(b, &m)
	der, err := base64.StdEncoding.DecodeString(m.Key)
	if err != nil {
		t.Fatalf("the manifest's key: %v", err)
	}
	sum := sha256.Sum256(der)
	var id strings.Builder
	for _, c := range hex.EncodeToString(sum[:16]) {
		v := c - '0'
		if c >= 'a' {
			v = c - 'a' + 10
		}
		id.WriteRune('a' + v)
	}
	return id.String()
}

// devtools sends one DevTools call to Chrome, to the page attached as
// session when one is given, and returns its result.
type devtools func(method string, params any, session ...string) json.RawMessage

// chrome starts Chrome, headless, with profile, its host meeting the driver
// at sock, and loads the extension at ext through its debugging pipe, as
// Chrome takes an unpacked extension from the command line no more. It
// returns a way to send Chrome more DevTools calls; Chrome ends with the
// test.
func chrome(t *testing.T, profile, ext, sock string) devtools {
	t.Helper()
	path := os.Getenv("CHROME_PATH")
	if path == "" {
		path = map[string]string{"darwin": "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "linux": "google-chrome"}[runtime.GOOS]
	}
	toChrome, chromeReads, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fromChrome, chromeWrites, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--headless=new", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--remote-debugging-pipe", "--enable-unsafe-extension-debugging"}
	if os.Getenv("CI") != "" {
		// A CI runner gives Chrome no way to make its own sandbox.
		args = append(args, "--no-sandbox")
	}
	cmd := exec.Command(path, append(args, "about:blank")...)
	cmd.ExtraFiles = []*os.File{toChrome, chromeWrites} // Chrome's fd 3 reads, fd 4 writes
	cmd.Env = append(os.Environ(), "DRIVER_BROWSER_SOCKET="+sock)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Chrome at %s: %v", path, err)
	}
	// Chrome quits once its debugging pipe closes, and a pipe end no code
	// uses any more is closed by the garbage collector: so the test keeps
	// both ends until Chrome has stopped, as a test that stops sending
	// calls halfway would otherwise lose Chrome at a random step.
	t.Cleanup(func() { chromeReads.Close(); fromChrome.Close() })
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	toChrome.Close()
	chromeWrites.Close()
	r := bufio.NewReader(fromChrome)
	next := 0
	send := func(method string, params any, session ...string) json.RawMessage {
		t.Helper()
		next++
		call := map[string]any{"id": next, "method": method, "params": params}
		if len(session) > 0 {
			call["sessionId"] = session[0]
		}
		msg, _ := json.Marshal(call)
		if _, err := chromeReads.Write(append(msg, 0)); err != nil {
			t.Fatalf("send %s to Chrome: %v", method, err)
		}
		for {
			line, err := r.ReadBytes(0)
			if err != nil {
				t.Fatalf("Chrome's answer to %s: %v", method, err)
			}
			var res struct {
				ID     int             `json:"id"`
				Error  json.RawMessage `json:"error"`
				Result json.RawMessage `json:"result"`
			}
			json.Unmarshal(bytes.TrimSuffix(line, []byte{0}), &res)
			if res.ID != next {
				continue
			}
			if res.Error != nil {
				t.Fatalf("Chrome refused %s: %s", method, res.Error)
			}
			return res.Result
		}
	}
	t.Logf("loaded: %s", send("Extensions.loadUnpacked", map[string]string{"path": ext}))
	return send
}
