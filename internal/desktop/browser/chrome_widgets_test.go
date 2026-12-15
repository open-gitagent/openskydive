// The recorder in a real Chrome, on a page of the widgets that open on a
// press, suggest as a person types and pick a date, and what the person
// does to the browser itself: an address typed, a new tab, a switch.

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

// TestChromeCapturesWidgetsAndTheBrowser checks the recorder on a served
// page, given real input: a press on a box that says it opens a list is a
// click, and so is one on a box whose list appears as it is pressed,
// while a press that only enters a box is no step; a suggestion picked
// with Enter, or by a press on it, is a choice of its words in the box,
// and the letters typed are no step; a date picked in a calendar is the
// date field's value, with no step for the calendar's own presses; a
// press on a sponsored tile is no step; a slider whose page moves its
// hidden range input itself, by a press on its track and its arrow keys,
// is a set of its value once left. Then the browser: an address the
// page did not lead to, as one typed in the bar, is a navigation; a link
// pressed is a click alone; a new tab and a switch back are told; and
// each action says whether the page had the keyboard focus. The window's
// tabs are listed with their addresses, and one is brought to the front.
func TestChromeCapturesWidgetsAndTheBrowser(t *testing.T) {
	l, _, send := withChrome(t)
	// The test's own server, where a page asked for slowly comes a
	// moment late, as a busy site's does.
	files := http.FileServer(http.Dir("testdata"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("slow") {
			time.Sleep(1500 * time.Millisecond)
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	base := srv.URL
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": base + "/widgets.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	// A headless page never has the keyboard focus unless told it does,
	// as a person's page in front would.
	send("Emulation.setFocusEmulationEnabled", map[string]bool{"enabled": true}, who.page)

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
		if !a.PageFocused {
			line += " (not in the page)"
		}
		mu.Lock()
		got = append(got, line)
		mu.Unlock()
	})
	if err != nil {
		t.Logf("the capture began before the extension: %v", err)
	}
	w := desktop.Window{App: "chrome", Title: "Widgets"}
	for deadline := time.Now().Add(30 * time.Second); !pages.Capturing(ctx, w); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the page never began recording")
		}
	}
	// A press told at once is told once a moment has passed, as the
	// recorder waits to see what it opened.
	settle := func() { time.Sleep(700 * time.Millisecond) }

	// A box that suggests as one types, by its role or by its suggestions
	// (aria-autocomplete), is read as a combo box a value is typed in.
	if root, ok, err := pages.Tree(ctx, w); !ok || err != nil {
		t.Fatalf("read the page: %v, %v", ok, err)
	} else {
		for _, name := range []string{"State", "Subjects"} {
			if box := find(root, named("combobox", name)); box == nil || !box.Settable || !slices.Contains(box.States, "editable") {
				t.Errorf("the combo box %q read as %+v, want one a value is typed in", name, box)
			}
		}
	}
	who.press("#state") // says it opens a list: a click
	settle()
	who.press("#city") // its list appears as it is pressed: a click
	settle()
	who.press("#plain") // only entered: no step
	settle()
	who.press("#subject")
	who.typeText("co")
	who.key("Enter", 13) // the first suggestion, picked with Enter
	who.typeText("co")
	who.press("#suggestions div:nth-child(2)") // the second, picked by a press
	who.press("#dob")                          // opens a calendar: a click
	settle()
	who.press("#next-month") // in the calendar: no step
	// The calendar's own month and year lists: a choice in either is part
	// of picking the date, no step of its own.
	// A list is chosen in by its option's first letter, typed while it has
	// the focus, as Chrome opens no list it is told to in a test.
	letter := func(text string) {
		for _, kind := range []string{"keyDown", "keyUp"} {
			who.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": text, "text": text}, who.page)
		}
	}
	who.say(`(() => { document.getElementById("cal-month").focus(); return ""; })()`)
	letter("A")
	who.say(`(() => { document.getElementById("cal-year").focus(); return ""; })()`)
	letter("1")
	settle()
	if got := who.say(`document.getElementById("cal-month").value + "/" + document.getElementById("cal-year").value`); got != "7/1990" {
		t.Errorf("the calendar's lists hold %q, want the keys to have chosen 7/1990", got)
	}
	who.press("#day") // the date picked: the field's value
	settle()
	who.press("#result") // a grid's cell, after the calendar is done: a click
	who.press("#dob")    // the calendar again: a click
	settle()
	who.say(`(() => { document.getElementById("dob").select(); return ""; })()`)
	who.typeText("25 Nov 2026") // typed, then the calendar pressed but not picked from
	who.press("#next-month")
	settle()
	who.press("#ad") // a sponsored tile: no step
	// A select whose press lands on its placeholder, not its box: the press
	// that opens its list, a click on the box.
	who.press("#rs-placeholder")
	settle()
	who.press("#up")
	who.press("#ok")
	// A slider whose page moves its hidden range input itself, on a press
	// on its track and on its arrow keys, with no event of the input's:
	// its value once left, and no click on the track. It sits at the
	// page's foot, scrolled to first.
	who.say(`(() => { document.getElementById("vol-rail").scrollIntoView(); return ""; })()`)
	who.press("#vol-rail")
	who.key("ArrowRight", 39)
	who.key("ArrowRight", 39)
	if got := who.say(`document.getElementById("volume").value`); got != "52" {
		t.Errorf("the slider holds %s, want the press and the keys to have moved it to 52", got)
	}
	who.press("#vol-rail-end")
	who.say(`(() => { scrollTo(0, 0); return ""; })()`)
	flush(ctx)

	// The browser itself: an address typed in its bar at once, which the
	// page did not lead to, then a link pressed in that page; then a link
	// to a page that sets no referrer and loads slowly, a click alone.
	send("Page.navigate", map[string]string{"url": base + "/next.html"}, who.page)
	waitFor(t, who, "Next")
	who.press("#back")
	waitFor(t, who, "Widgets")
	who.press("#quiet")
	waitFor(t, who, "Next")
	who.press("#back")
	waitFor(t, who, "Widgets")
	// A new tab, a moment later, and a switch back to the page.
	time.Sleep(1200 * time.Millisecond)
	var opened struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": "about:blank"}), &opened)
	time.Sleep(time.Second)
	// The new tab's window, whose page the extension cannot see, is still
	// the browser's to answer for.
	if _, ok, err := pages.Tabs(ctx, desktop.Window{App: "chrome", Title: "New Tab - Google Chrome"}); !ok || err != nil {
		t.Errorf("the new tab's window is not answered for: %v, %v", ok, err)
	}
	send("Target.activateTarget", map[string]string{"targetId": made.TargetID})
	time.Sleep(time.Second)
	flush(ctx)

	// The window's tabs, each with its address, and one brought to the
	// front.
	tabs, ok, err := pages.Tabs(ctx, w)
	i := slices.IndexFunc(tabs, func(tab desktop.Tab) bool { return tab.Address == base+"/widgets.html" && tab.Active })
	if !ok || err != nil || i < 0 {
		t.Errorf("the window's tabs: %+v, %v, %v", tabs, ok, err)
	} else if err := pages.ShowTab(ctx, w, tabs[i].ID); err != nil {
		t.Errorf("show the page's tab: %v", err)
	}

	want := []string{
		`click combobox "State"`,
		`click textbox "City"`,
		`choose combobox "Subjects" = "Computer Science"`,
		`choose combobox "Subjects" = "Commerce"`,
		`click textbox "Date of Birth"`,
		`set textbox "Date of Birth" = "23 Nov 2026"`,
		`click gridcell "Row one"`,
		`click textbox "Date of Birth"`,
		`set textbox "Date of Birth" = "25 Nov 2026"`,
		`click combobox "State of residence"`,
		`click option "Uttar Pradesh"`,
		`click button "OK"`,
		`set slider "Volume" = "52"`,
		`navigate document "Next" = "` + base + `/next.html" (not in the page)`,
		`click link "Back to widgets"`,
		`click link "Next quietly"`,
		`click link "Back to widgets"`,
		`new_tab document "" (not in the page)`,
		`switch_tab document "Widgets" = "` + base + `/widgets.html" (not in the page)`,
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Errorf("captured:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// waitFor waits for the page the person drives to be titled title.
func waitFor(t *testing.T, who person, title string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); who.say(`document.title`) != title; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the page never showed %q", title)
		}
	}
}
