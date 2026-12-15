// The evidence the recorder tells with each action, in a real Chrome: the
// page around the element before, what the action changed, and the
// element's other ways to be found again.

//go:build !windows

package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestChromeTellsEvidenceWithEachAction checks, on a served page given
// real input, that each action comes with its evidence (ADR 0017): the
// outline of the form its element sits in, as it was before; and what the
// action changed once the page settled: a field's value, old and new, a
// box ticked, a dialog that appeared, a page gone to; a part of the page
// too long to tell whole is cut around the element. A password's value
// and a value shaped as a token are in none of it. Each target comes with
// its label, its placeholder, its own words and the elements nearest it,
// and a read gives a field's label and placeholder. A press on the label
// of a box hidden under it names the box, and keeps the label as what was
// pressed. A field with no name, one of two, is told by its id, with no
// place among look-alikes.
func TestChromeTellsEvidenceWithEachAction(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/evidence.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	send("Emulation.setFocusEmulationEnabled", map[string]bool{"enabled": true}, who.page)

	pages := NewPages(l, nil)
	var mu sync.Mutex
	got := map[string]desktop.PageAction{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flush, err := pages.Capture(ctx, func(a desktop.PageAction) {
		mu.Lock()
		got[a.Kind+" "+a.Chain[len(a.Chain)-1].Name] = a
		mu.Unlock()
	})
	if err != nil {
		t.Logf("the capture began before the extension: %v", err)
	}
	w := desktop.Window{App: "chrome", Title: "Evidence"}
	for deadline := time.Now().Add(30 * time.Second); !pages.Capturing(ctx, w); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page never began recording")
		}
	}
	if root, ok, err := pages.Tree(ctx, w); !ok || err != nil {
		t.Fatalf("read the page: %v, %v", ok, err)
	} else if f := find(root, named("textbox", "First Name")); f == nil || f.Label != "First Name" || f.Placeholder != "as on your card" {
		t.Errorf("the read's field is %+v, want its label and placeholder", f)
	}
	const token = "ghp_ExampleExampleExampleExampleExample"
	who.press("#first")
	who.typeText("Asha")
	who.press("#sports")
	who.press("#news-label") // a box hidden under its label: the label is what was pressed
	who.press("#pin")
	who.typeText("4412-9")
	who.press("#key")
	who.typeText(token)
	who.press("#code-b") // one of two fields with no name, told apart by its id
	who.typeText("B-7")
	// A part of the page longer than the evidence holds: 300 fields, the
	// one typed in the middle one.
	who.say(`(() => { const s = document.createElement("section"); s.id = "big"; for (let i = 0; i < 300; i++) { const f = document.createElement("input"); f.id = "field-" + i; f.setAttribute("aria-label", "Field " + i); s.append(f); } document.body.append(s); return ""; })()`)
	who.say(`(() => { document.getElementById("field-150").scrollIntoView({ block: "center" }); return ""; })()`)
	who.press("#field-150")
	who.typeText("middle")
	who.say(`(() => { scrollTo(0, 0); return ""; })()`)
	who.press("#submit")
	time.Sleep(800 * time.Millisecond) // the dialog shows, and the page settles
	who.press("#close")
	who.press("#next")
	waitFor(t, who, "Next")
	flush(ctx)

	mu.Lock()
	defer mu.Unlock()
	set, ok := got["set First Name"]
	if !ok || set.Evidence == nil {
		t.Fatalf("the name's set came with no evidence: %+v of %d actions", set, len(got))
	}
	if !slices.Contains(set.Evidence.Changes, `~ textbox "First Name": "" → "Asha"`) {
		t.Errorf("the name's set changed %q", set.Evidence.Changes)
	}
	if around := set.Evidence.Around; !strings.Contains(around, `<input id="first"`) || !strings.Contains(around, `<button id="submit"`) || strings.Contains(around, "Fill it in") {
		t.Errorf("the name's set was around:\n%s\nwant the form it sits in, and no more", around)
	}
	if el := set.Chain[len(set.Chain)-1]; el.Label != "First Name" || el.Placeholder != "as on your card" || !slices.Equal(set.Near, []string{"Sports", "Newsletter", "PIN"}) {
		t.Errorf("the name's other ways: label %q, placeholder %q, near %q", el.Label, el.Placeholder, set.Near)
	}
	for line, want := range map[string]string{
		"click Sports":    `~ checkbox "Sports": "" → "checked"`,
		"click Submit":    `+ dialog "Thanks for submitting the form"`,
		"click Close":     `- dialog "Thanks for submitting the form"`,
		"click Next page": "+ page " + srv.URL + "/next.html",
	} {
		a, ok := got[line]
		if !ok || a.Evidence == nil || !slices.Contains(a.Evidence.Changes, want) {
			t.Errorf("%s changed %+v, want %s among it", line, a.Evidence, want)
		}
	}
	if a, ok := got["set Field 150"]; !ok || a.Evidence == nil || len(a.Evidence.Around) > 4000 || len(a.Evidence.Around) < 3000 ||
		!strings.Contains(a.Evidence.Around, `<input id="field-150"`) || !strings.HasPrefix(a.Evidence.Around, "…") || !strings.HasSuffix(a.Evidence.Around, "…") {
		t.Errorf("the middle field's set was around %d characters:\n%.300s", len(a.Evidence.Around), a.Evidence.Around)
	}
	if a, ok := got["click Newsletter"]; !ok || len(a.Via) == 0 || a.Via[len(a.Via)-1].Name != "Newsletter" || a.Via[len(a.Via)-1].ID != "news-label" ||
		!pages.Owns(a.Via[len(a.Via)-1].Ref) || a.Chain[len(a.Chain)-1].Role != "checkbox" {
		last := func(c []*desktop.Element) any {
			if len(c) == 0 {
				return nil
			}
			return *c[len(c)-1]
		}
		t.Errorf("the press on the hidden box's label came as %+v, via %+v", last(a.Chain), last(a.Via))
	}
	if a := got["click Sports"]; len(a.Via) != 0 {
		t.Errorf("a press on a box itself came via %+v", a.Via)
	}
	if a, ok := got["set "]; !ok || a.Nth != 0 || a.Chain[len(a.Chain)-1].ID != "code-b" {
		t.Errorf("a field with no name but an id was told %+v, nth %d: its id tells it apart", ok, a.Nth)
	}
	if a := got["click Submit"]; a.Text != "Submit" {
		t.Errorf("the Submit button's own words are %q", a.Text)
	}
	all, _ := json.Marshal(got)
	for _, secret := range []string{"4412-9", token} {
		if strings.Contains(string(all), secret) {
			t.Errorf("what was told holds %q", secret)
		}
	}
}

// TestChromeWatchesForAPress checks the page's watch for a press, which
// the driver's click arms before it presses with the real pointer: a
// press on the element, or inside it, reached it, though it lands a
// moment after the page is asked; a press elsewhere did not; and a watch
// answers once.
func TestChromeWatchesForAPress(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/evidence.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	pages := NewPages(l, nil)
	ctx := context.Background()
	var root *desktop.Element
	for deadline := time.Now().Add(30 * time.Second); root == nil; time.Sleep(200 * time.Millisecond) {
		if r, ok, err := pages.Tree(ctx, desktop.Window{App: "chrome", Title: "Evidence"}); ok && err == nil {
			root = r
		} else if time.Now().After(deadline) {
			t.Fatalf("the page was never read: %v, %v", ok, err)
		}
	}
	submit := find(root, named("button", "Submit")).Ref.(*element)
	watch := func() int64 {
		raw, err := submit.b.Call(ctx, "watch", map[string]any{"tab": submit.tab, "id": submit.id})
		var w struct{ Watch int64 }
		if err != nil || json.Unmarshal(raw, &w) != nil || w.Watch == 0 {
			t.Fatalf("watch: %s, %v", raw, err)
		}
		return w.Watch
	}
	reached := func(n int64) bool {
		raw, err := submit.b.Call(ctx, "reached", map[string]any{"tab": submit.tab, "id": submit.id, "watch": n})
		var r struct{ Reached bool }
		if err != nil || json.Unmarshal(raw, &r) != nil {
			t.Fatalf("reached: %s, %v", raw, err)
		}
		return r.Reached
	}
	n := watch()
	who.press("#submit")
	if !reached(n) {
		t.Error("a press on the element did not reach it")
	}
	if reached(n) {
		t.Error("a watch answered twice")
	}
	who.press("#close")
	n = watch()
	who.press("#first")
	if reached(n) {
		t.Error("a press elsewhere reached the element")
	}
	// A press that lands a moment after the page is asked, as the
	// system's input comes a little late, is waited for.
	n = watch()
	go func() {
		time.Sleep(200 * time.Millisecond)
		who.press("#submit")
	}()
	if !reached(n) {
		t.Error("a press that came a moment late was not waited for")
	}
}

// TestChromeAClickThatOpensAnotherPageIsDone checks, through the real
// driver, that a click on a button that opens another page is done,
// though the page it was on unloads before it can say the press came;
// and that the button is pressed once, so the next page is asked for
// once.
func TestChromeAClickThatOpensAnotherPageIsDone(t *testing.T) {
	l, _, send := withChrome(t)
	var mu sync.Mutex
	asked := 0
	files := http.FileServer(http.Dir("testdata"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next.html" {
			mu.Lock()
			asked++
			mu.Unlock()
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/opens.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	browsers(t, l, 1) // the extension has said hello
	scr := &screen{who: who, window: 1}
	d := servedDriver(t, desktop.New(scr, desktop.Options{Pages: NewPages(l, scr), Verify: desktop.VerifyOff}))
	ctx := context.Background()

	token := ""
	for deadline := time.Now().Add(30 * time.Second); token == ""; time.Sleep(200 * time.Millisecond) {
		raw, err := d.Call(ctx, "read_window", map[string]any{"window_id": 1})
		var r struct {
			Content    []struct{ Text string }
			Structured struct{ Snapshot string } `json:"structuredContent"`
		}
		if err == nil && json.Unmarshal(raw, &r) == nil && len(r.Content) > 0 {
			for _, line := range strings.Split(r.Content[0].Text, "\n") {
				if strings.Contains(line, `button "Create"`) {
					n, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "["), "]")
					token = r.Structured.Snapshot + ":" + n
				}
			}
		}
		if token == "" && time.Now().After(deadline) {
			t.Fatalf("the page's Create button was never read: %s, %v", raw, err)
		}
	}
	raw, err := d.Call(ctx, "click_element", map[string]any{"element_token": token})
	var r struct {
		IsError bool
		Content []struct{ Text string }
	}
	if err != nil || json.Unmarshal(raw, &r) != nil || r.IsError {
		t.Fatalf("the click on Create answered %s, %v; want it done", raw, err)
	}
	waitFor(t, who, "Next")
	time.Sleep(500 * time.Millisecond) // a second press would ask for the page again by now
	mu.Lock()
	defer mu.Unlock()
	if asked != 1 {
		t.Errorf("the next page was asked for %d times, want once: %s", asked, raw)
	}
}

// TestChromeReadsInsideAWrapperWithNoBox checks that a page drawn inside
// wrappers that lay out no box of their own (display: contents), as an
// app's root often is, is read and outlined whole: the chat box inside
// them is found, not left out with its wrapper.
func TestChromeReadsInsideAWrapperWithNoBox(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	send("Target.createTarget", map[string]string{"url": srv.URL + "/contents.html"})
	pages := NewPages(l, nil)
	ctx := context.Background()
	w := desktop.Window{ID: 1, App: "chrome", Title: "Test Contents"}
	var root *desktop.Element
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		r, ok, err := pages.Tree(ctx, w)
		if ok && err == nil {
			root = r
			if find(r, named("textbox", "Chat with the site")) != nil {
				break
			}
		}
		if time.Now().After(deadline) {
			read, _ := json.Marshal(root)
			t.Fatalf("the chat box inside the wrappers was never read: %v; the read: %s", err, read)
		}
	}
	outline, _, err := pages.Outline(ctx, w)
	if err != nil || !strings.Contains(outline, `<textarea id="ask"`) {
		t.Errorf("the outline leaves out the chat box: %v\n%s", err, outline)
	}
}

// TestChromeHidesAPasswordThePageShows checks that a password typed in a
// password field, which the page also shows as text, as a practice
// login's "Password: Password123", leaves the page in none of what it
// tells: not in a target's name, own words or neighbours, not in the
// evidence, not in a read or an outline. Where it shows, ⟪hidden⟫ does.
func TestChromeHidesAPasswordThePageShows(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/login.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	send("Emulation.setFocusEmulationEnabled", map[string]bool{"enabled": true}, who.page)

	pages := NewPages(l, nil)
	var mu sync.Mutex
	var got []desktop.PageAction
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flush, err := pages.Capture(ctx, func(a desktop.PageAction) {
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
	})
	if err != nil {
		t.Logf("the capture began before the extension: %v", err)
	}
	w := desktop.Window{App: "chrome", Title: "Test Login"}
	for deadline := time.Now().Add(30 * time.Second); !pages.Capturing(ctx, w); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page never began recording")
		}
	}
	who.press("#password")
	who.typeText("Password123")
	who.press("#username")
	who.typeText("student")
	who.press("#creds")
	who.press("#submit")
	time.Sleep(800 * time.Millisecond) // the page settles
	flush(ctx)

	root, ok, err := pages.Tree(ctx, w)
	if !ok || err != nil {
		t.Fatalf("read the page: %v, %v", ok, err)
	}
	outline, _, err := pages.Outline(ctx, w)
	if err != nil {
		t.Fatalf("outline the page: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	told, _ := json.Marshal(got)
	read, _ := json.Marshal(root)
	for what, text := range map[string]string{"what was captured": string(told), "the read": string(read), "the outline": outline} {
		if strings.Contains(text, "Password123") {
			t.Errorf("%s holds the password: %s", what, text)
		}
		if !strings.Contains(text, "Password: ⟪hidden⟫") {
			t.Errorf("%s does not show where the password was hidden: %s", what, text)
		}
	}
	if !slices.ContainsFunc(got, func(a desktop.PageAction) bool { return a.Kind == "set" && a.Value == "student" }) {
		t.Errorf("the username's set was not captured: %s", told)
	}
}
