// The practice set (ADR 0017): each page of testapps/practice is recorded
// once by a scripted person in a real Chrome, drafted by the recording's
// own rules, with no model, and played by the real runner with other
// rows, to see whether the page ends holding those rows' values.
//
// A test may import what the driver's program alone does: here the driver,
// the recordings, the workflows and the runner meet, as Comm Head and the
// Console join them over their wires.

//go:build !windows

package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/recordings"
	"github.com/open-gitagent/openskydive/internal/runner"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// practice is one page of the set: its file, the columns of its rows, the
// three rows (the first recorded, the other two played), what the person
// does with a row, and what the page then holds for it.
type practice struct {
	page    string
	columns []string
	rows    [3][]string
	do      func(who person, row map[string]string)
	holds   func(row map[string]string) string
}

// row is the n'th row of p, by column.
func (p practice) row(n int) map[string]string {
	out := map[string]string{}
	for i, c := range p.columns {
		out[c] = p.rows[n][i]
	}
	return out
}

// practices are the pages of the set, a widget kind each.
var practices = []practice{
	{
		page:    "thanks.html",
		columns: []string{"first_name", "email"},
		rows:    [3][]string{{"Asha", "asha@example.com"}, {"Bilal", "bilal@example.com"}, {"Chen", "chen@example.com"}},
		do: func(who person, row map[string]string) {
			who.press("#first")
			who.typeText(row["first_name"])
			who.press("#email")
			who.typeText(row["email"])
			who.press("#submit")
		},
		holds: func(row map[string]string) string { return row["first_name"] + " | " + row["email"] },
	},
	{
		// A calendar with a month and a year list and no ids: the date is
		// picked, never typed.
		page:    "calendar.html",
		columns: []string{"dob"},
		rows:    [3][]string{{"15 Aug 1995"}, {"3 Feb 2001"}, {"28 Nov 1988"}},
		do: func(who person, row map[string]string) {
			date := strings.Fields(row["dob"])
			who.press(".picker input")
			who.chooseIn(".react-datepicker__month-select", months[date[1]])
			who.chooseIn(".react-datepicker__year-select", date[2])
			who.pressOn(worded(".react-datepicker__day", date[0]))
			who.press(".save")
		},
		holds: func(row map[string]string) string { return row["dob"] },
	},
	{
		// A multi-select that suggests as one types: two letters and
		// Enter, twice.
		page:    "typeahead.html",
		columns: []string{"subject_1", "subject_2"},
		rows:    [3][]string{{"Maths", "Physics"}, {"Chemistry", "Biology"}, {"History", "Commerce"}},
		do: func(who person, row map[string]string) {
			who.press("#subjects")
			for _, c := range []string{"subject_1", "subject_2"} {
				who.typeText(row[c][:2])
				who.key("Enter", 13)
			}
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["subject_1"] + ", " + row["subject_2"] },
	},
	{
		// A dropdown whose press lands on its placeholder.
		page:    "select.html",
		columns: []string{"state"},
		rows:    [3][]string{{"Uttar Pradesh"}, {"Kerala"}, {"Punjab"}},
		do: func(who person, row map[string]string) {
			who.press("#value")
			who.pressOn(worded("#menu [role=option]", row["state"]))
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["state"] },
	},
	{
		// A group of boxes to tick, left as they are by a save.
		page:    "checkboxes.html",
		columns: []string{"hobby"},
		rows:    [3][]string{{"Sports"}, {"Reading"}, {"Music"}},
		do: func(who person, row map[string]string) {
			who.pressOn(worded("label", row["hobby"]))
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["hobby"] },
	},
	{
		// A box and a radio whose inputs are hidden under their rows: the
		// person presses their labels, which a click at the inputs misses.
		page:    "styled.html",
		columns: []string{"hobby", "gender"},
		rows:    [3][]string{{"Sports", "Male"}, {"Reading", "Female"}, {"Music", "Other"}},
		do: func(who person, row map[string]string) {
			who.pressOn(worded("label", row["hobby"]))
			who.pressOn(worded("label", row["gender"]))
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["hobby"] + " | " + row["gender"] },
	},
	{
		// Cards that show their link only under the pointer.
		page:    "hover.html",
		columns: []string{"who"},
		rows:    [3][]string{{"Asha"}, {"Bilal"}, {"Chen"}},
		do: func(who person, row map[string]string) {
			who.hoverOn(`document.querySelector("h1")`) // the pointer comes from elsewhere on the page
			who.hoverOn(worded(".card > span", row["who"]))
			who.pressOn(`document.querySelector('.open[data-who=` + strconv.Quote(row["who"]) + `]')`)
		},
		holds: func(row map[string]string) string { return row["who"] },
	},
	{
		// Elements alike, told apart by where they sit: a box with no
		// name, a Delete among three, a toggle with no words. The task
		// takes no value: it plays once.
		page: "alike.html",
		do: func(who person, _ map[string]string) {
			who.pressOn(`document.querySelectorAll("#boxes input")[1]`)
			who.pressOn(`document.querySelectorAll("#items button")[1]`)
			who.press(".toggle")
			who.press("#save")
		},
		holds: func(map[string]string) string { return "2 | Apples,Plums | open" },
	},
	{
		// A slider, moved by a press on its track and then its arrow keys.
		page:    "slider.html",
		columns: []string{"volume"},
		rows:    [3][]string{{"25"}, {"60"}, {"90"}},
		do: func(who person, row map[string]string) {
			want, _ := strconv.Atoi(row["volume"])
			who.pressAt("#volume", float64(want)/100)
			for range 100 {
				got, _ := strconv.Atoi(who.say(`document.getElementById("volume").value`))
				switch {
				case got < want:
					who.key("ArrowRight", 39)
				case got > want:
					who.key("ArrowLeft", 37)
				}
				if got == want {
					break
				}
			}
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["volume"] },
	},
	{
		// An editor in a frame of the page's own site.
		page:    "frame.html",
		columns: []string{"note"},
		rows:    [3][]string{{"Buy milk"}, {"Call Bilal"}, {"Pay rent"}},
		do: func(who person, row map[string]string) {
			for deadline := time.Now().Add(5 * time.Second); who.say(`String(!!document.getElementById("editor").contentDocument?.body)`) != "true" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			}
			who.pressOn(`document.getElementById("editor")`)
			who.typeText(row["note"])
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["note"] },
	},
	{
		// A field whose page keeps the keys pressed, not its value.
		page:    "keys.html",
		columns: []string{"code"},
		rows:    [3][]string{{"abc"}, {"xyz"}, {"pqr"}},
		do: func(who person, row map[string]string) {
			who.press("#code")
			who.typeKeys(row["code"])
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["code"] },
	},
	{
		// Radios, each named by a value a row may hold.
		page:    "radios.html",
		columns: []string{"plan"},
		rows:    [3][]string{{"Basic"}, {"Standard"}, {"Premium"}},
		do: func(who person, row map[string]string) {
			who.pressOn(worded("label", row["plan"]))
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["plan"] },
	},
	{
		// A table whose every row has the same button.
		page:    "table.html",
		columns: []string{"bank"},
		rows:    [3][]string{{"Harbor Savings Bank"}, {"Example National Bank"}, {"Lakeside Credit Union"}},
		do: func(who person, row map[string]string) {
			who.pressOn(`[...document.querySelectorAll("tr")].find((r) => r.cells[0].textContent === ` + strconv.Quote(row["bank"]) + `).querySelector("button")`)
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["bank"] },
	},
	{
		// Two tabs, the second's field not on the page until it is pressed.
		page:    "tabs.html",
		columns: []string{"name", "city"},
		rows:    [3][]string{{"Asha Rao", "Pune"}, {"Bilal Khan", "Lahore"}, {"Chen Wei", "Taipei"}},
		do: func(who person, row map[string]string) {
			who.press("#name")
			who.typeText(row["name"])
			who.press("#tab-address")
			who.press("#city")
			who.typeText(row["city"])
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["name"] + " | " + row["city"] },
	},
	{
		// An ad beside the form, pressed by mistake, and one in a frame.
		page:    "ad.html",
		columns: []string{"reader"},
		rows:    [3][]string{{"Asha"}, {"Bilal"}, {"Chen"}},
		do: func(who person, row map[string]string) {
			who.press("#reader")
			who.typeText(row["reader"])
			who.press("#ad")
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["reader"] },
	},
}

// months are the months' names by the three letters a date shows.
var months = map[string]string{"Jan": "January", "Feb": "February", "Mar": "March", "Apr": "April", "May": "May", "Jun": "June",
	"Jul": "July", "Aug": "August", "Sep": "September", "Oct": "October", "Nov": "November", "Dec": "December"}

// worded is the page's expression for the element selector names whose
// words are exactly words.
func worded(selector, words string) string {
	return `[...document.querySelectorAll(` + strconv.Quote(selector) + `)].find((e) => e.textContent.trim() === ` + strconv.Quote(words) + `)`
}

// pressOn presses and lets go the left button on the element the page's
// expression el gives.
func (p person) pressOn(el string) {
	p.t.Helper()
	at := p.say(`(() => { const b = (` + el + `).getBoundingClientRect(); return JSON.stringify([b.x + b.width / 2, b.y + b.height / 2]); })()`)
	var xy [2]float64
	if err := json.Unmarshal([]byte(at), &xy); err != nil {
		p.t.Fatalf("where %s is: %v (%s)", el, err, at)
	}
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		p.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": xy[0], "y": xy[1], "button": "left", "clickCount": 1}, p.page)
	}
}

// hoverOn moves the pointer onto the element the page's expression el
// gives, and rests there a moment.
func (p person) hoverOn(el string) {
	p.t.Helper()
	at := p.say(`(() => { const b = (` + el + `).getBoundingClientRect(); return JSON.stringify([b.x + b.width / 2, b.y + b.height / 2]); })()`)
	var xy [2]float64
	if err := json.Unmarshal([]byte(at), &xy); err != nil {
		p.t.Fatalf("where %s is: %v (%s)", el, err, at)
	}
	p.send("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": xy[0], "y": xy[1]}, p.page)
	time.Sleep(500 * time.Millisecond)
}

// pressAt presses at a share of the width of the element selector names,
// from its left, as on a slider's track.
func (p person) pressAt(selector string, share float64) {
	p.t.Helper()
	at := p.say(`(() => { const b = document.querySelector(` + strconv.Quote(selector) + `).getBoundingClientRect(); return JSON.stringify([b.x + b.width * ` +
		strconv.FormatFloat(share, 'f', 3, 64) + `, b.y + b.height / 2]); })()`)
	var xy [2]float64
	if err := json.Unmarshal([]byte(at), &xy); err != nil {
		p.t.Fatalf("where %s is: %v (%s)", selector, err, at)
	}
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		p.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": xy[0], "y": xy[1], "button": "left", "clickCount": 1}, p.page)
	}
}

// typeKeys types text a key at a time, each with its key code, as a page
// that listens to keys hears a person's keyboard.
func (p person) typeKeys(text string) {
	for _, c := range strings.ToUpper(text) {
		key := strings.ToLower(string(c))
		p.send("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": key, "text": key, "code": "Key" + string(c), "windowsVirtualKeyCode": int(c)}, p.page)
		p.send("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": "Key" + string(c), "windowsVirtualKeyCode": int(c)}, p.page)
	}
}

// chooseIn chooses, in the list selector names, the option whose words
// begin with text, by typing them while the list has the focus: a test's
// Chrome opens no list.
func (p person) chooseIn(selector, text string) {
	p.t.Helper()
	p.say(`(() => { document.querySelector(` + strconv.Quote(selector) + `).focus(); return ""; })()`)
	for _, c := range text {
		for _, kind := range []string{"keyDown", "keyUp"} {
			p.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": string(c), "text": string(c)}, p.page)
		}
	}
}

// notYet are the pages that do not play first time yet, each with why:
// the set's honest score. A page here that plays, and one not here that
// does not, both fail the test, so the list is kept true.
var notYet = map[string]string{}

// TestThePracticeSetPlaysWithOtherRows records each practice page with its
// first row, as a scripted person in a real Chrome, drafts the workflow
// from what was captured by the recording's rules alone, and plays the
// draft with the other two rows through the real driver and runner. A
// page counts when the session ends done and the page holds both rows'
// values, in order. It logs the score, "N of M pages played first time".
func TestThePracticeSetPlaysWithOtherRows(t *testing.T) {
	d, who, scr, base := practiceDriver(t, "../../../testapps/practice")
	played := 0
	for _, p := range practices {
		t.Run(p.page, func(t *testing.T) {
			text, err := record(t, d, who, base+"/"+p.page, p)
			if err != nil {
				t.Fatalf("record: %v", err)
			}
			t.Logf("the draft:\n%s", text)
			why := play(t, d, scr, text, p)
			want, known := notYet[p.page]
			switch {
			case why == "" && !known:
				played++
			case why == "" && known:
				t.Errorf("plays now, though listed as not yet: %s", want)
			case !known:
				t.Errorf("did not play: %s", why)
			default:
				t.Logf("not yet: %s (now: %s)", want, why)
			}
		})
	}
	t.Logf("SCORE: %d of %d pages played first time with rows 2 and 3's values", played, len(practices))
}

// practiceDriver serves the pages of dir and gives the driver, served as
// Comm Head reaches it, of a real Chrome whose one page the scripted
// person drives, that page's screen, and the pages' address.
func practiceDriver(t *testing.T, dir string) (*bridge, person, *screen, string) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": "about:blank"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	// The driver's reads and the person's input take turns at Chrome.
	var turn sync.Mutex
	who := person{t: t, page: attached.SessionID, send: func(method string, params any, session ...string) json.RawMessage {
		turn.Lock()
		defer turn.Unlock()
		return send(method, params, session...)
	}}
	who.send("Emulation.setFocusEmulationEnabled", map[string]bool{"enabled": true}, who.page)

	browsers(t, l, 1) // the extension has said hello
	scr := &screen{who: who, window: 1}
	driver := desktop.New(scr, desktop.Options{Pages: keeping{NewPages(l, scr), scr}, Verify: desktop.VerifyOff})
	return servedDriver(t, driver), who, scr, srv.URL
}

// record has the scripted person do p's task once, with its first row, on
// the page at address, reached as an address typed in the browser's bar,
// while the driver records; and gives the draft the recording's rules
// make of what was captured.
func record(t *testing.T, d *bridge, who person, address string, p practice) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	who.send("Page.navigate", map[string]string{"url": "about:blank"}, who.page)
	if _, err := d.Call(ctx, "start_recording", map[string]any{}); err != nil {
		return "", err
	}
	time.Sleep(time.Second) // the extension takes the recording up
	who.send("Page.navigate", map[string]string{"url": address}, who.page)
	for deadline := time.Now().Add(10 * time.Second); who.say(`typeof held`) != "function"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			return "", errors.New("the practice page never loaded")
		}
	}
	time.Sleep(500 * time.Millisecond) // the page's recorder is on
	p.do(who, p.row(0))
	time.Sleep(time.Second) // the last action settles
	if _, err := d.Call(ctx, "stop_recording", map[string]any{}); err != nil {
		return "", err
	}
	raw, err := d.Call(ctx, "read_recording", map[string]any{"after": 0})
	if err != nil {
		return "", err
	}
	var res struct {
		Structured struct {
			Captured []protocol.Captured `json:"captured"`
		} `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	if got := who.say(`held()`); got != p.holds(p.row(0)) {
		return "", fmt.Errorf("the person's own try left the page holding %q, want %q", got, p.holds(p.row(0)))
	}
	rec := recordings.New(p.columns, nil, p.row(0))
	for _, c := range res.Structured.Captured {
		t.Logf("captured: %s %s %q = %q row=%q counts=%v", c.Kind, c.Target.Role, c.Target.Name, c.Value, c.Target.Row, c.RowCounts)
		rec.Add(c)
	}
	draft, err := rec.Finish("Practice "+p.page, "darwin")
	if err != nil {
		return "", err
	}
	for _, problem := range draft.Problems {
		t.Logf("the draft's problem: %+v", problem)
	}
	for _, s := range draft.Suggestions {
		t.Logf("the draft's suggestion: %+v", s)
	}
	return draft.Text, nil
}

// play plays the draft's text with p's second and third rows through the
// real runner, with no agent, and says why the page did not end holding
// both rows' values, or "" when it did.
func play(t *testing.T, d *bridge, scr *screen, text string, p practice) string {
	t.Helper()
	who := scr.who
	// The page is left blank first, so what the recording saved on it is
	// not counted as a row's.
	who.send("Page.navigate", map[string]string{"url": "about:blank"}, who.page)
	scr.mu.Lock()
	scr.kept = nil
	scr.mu.Unlock()
	w, err := workflows.Parse([]byte(text))
	if err != nil {
		return "the draft does not parse: " + err.Error()
	}
	var rows []map[string]string
	if w.RowsInput() != nil {
		rows = []map[string]string{p.row(1), p.row(2)}
	}
	b, err := w.Bind(nil, rows)
	if err != nil {
		return "the rows do not fit the draft: " + err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var id int64
	outcome, why := runner.Play(ctx, d, nil, w, b, "", func(e protocol.Event) (protocol.Event, error) {
		id++
		e.ID = id
		if e.Kind == protocol.KindStepFailed || e.Kind == protocol.KindStepDone {
			t.Logf("%s %s row %d: %s", e.Kind, e.Step, e.Row, e.Text)
		}
		return e, nil
	}, nil)
	held := who.say(`typeof held === "function" ? held() : "no practice page shows"`)
	scr.mu.Lock()
	held = strings.Join(append(slices.Clone(scr.kept), held), "; ")
	scr.mu.Unlock()
	want := p.holds(p.row(1)) + "; " + p.holds(p.row(2))
	if len(p.columns) == 0 {
		want = p.holds(nil) // a task that takes no value plays once
	}
	switch {
	case held != want:
		return fmt.Sprintf("the page holds %q, want %q (the session ended %s: %s)", held, want, outcome, why)
	case outcome != protocol.OutcomeDone:
		return fmt.Sprintf("the page holds the rows, but the session ended %s: %s", outcome, why)
	}
	return ""
}

// screen is the desktop the driver sees in this test: one window, Chrome's
// headless page, driven through Chrome's own input as a pointer and a
// keyboard would. Each page opened counts as a new window, as a browser
// opening an address makes one.
type screen struct {
	who    person
	mu     sync.Mutex
	window int64
	// kept is what the page held each time it was loaded again.
	kept []string
}

// document is the handle of the page's part of the window.
type document struct{}

// errNoScreen is what the pretend screen answers for what a headless page
// has not: accessibility, other apps.
var errNoScreen = errors.New("the practice screen is a headless page alone")

// size is the page's view, in its own pixels.
func (s *screen) size() desktop.Rect {
	var wh [2]int
	json.Unmarshal([]byte(s.who.say(`JSON.stringify([innerWidth, innerHeight])`)), &wh)
	return desktop.Rect{W: wh[0], H: wh[1]}
}

// Apps lists Chrome alone.
func (s *screen) Apps(context.Context) ([]desktop.App, error) {
	return []desktop.App{{Name: "Google Chrome"}}, nil
}

// Launch opens the first of urls in the page, as a new window.
func (s *screen) Launch(_ context.Context, _, _ string, urls []string) (int, error) {
	if len(urls) == 0 {
		return 0, errNoScreen
	}
	// A practice page keeps what was saved in its own memory, which a
	// fresh load forgets, where a real app's server would keep it: what
	// the page held is kept here before it is loaded again, as when each
	// row starts from the start page.
	s.keep()
	s.who.send("Page.navigate", map[string]string{"url": urls[0]}, s.who.page)
	s.mu.Lock()
	s.window++
	s.mu.Unlock()
	return 1, nil
}

// keep keeps what the practice page holds before it is loaded again.
func (s *screen) keep() {
	if held := s.who.say(`typeof held === "function" ? held() : ""`); held != "" {
		s.mu.Lock()
		s.kept = append(s.kept, held)
		s.mu.Unlock()
	}
}

// keeping is the extension's view of the pages, but for a load into the
// window, as a row's restart does, before which the screen keeps what the
// practice page holds, as it does before a launch.
type keeping struct {
	*Pages
	scr *screen
}

// Load keeps what the page holds, then loads urls through the extension.
func (k keeping) Load(ctx context.Context, w desktop.Window, urls []string) error {
	k.scr.keep()
	return k.Pages.Load(ctx, w, urls)
}

// Windows lists the one window, titled as Chrome titles it.
func (s *screen) Windows(context.Context) ([]desktop.Window, error) {
	s.mu.Lock()
	id := s.window
	s.mu.Unlock()
	return []desktop.Window{{ID: id, PID: 1, App: "Google Chrome", Title: s.who.say(`document.title`) + " - Google Chrome", Bounds: s.size(), Focused: true}}, nil
}

// Tree gives the window with its page's part alone, which the page's
// reader fills in.
func (s *screen) Tree(_ context.Context, w desktop.Window) (*desktop.Element, error) {
	return &desktop.Element{Role: "window", Name: w.Title, Children: []*desktop.Element{{Role: "document", Ref: document{}}}}, nil
}

// Bounds places the page's part: the whole view.
func (s *screen) Bounds(_ context.Context, ref any) (desktop.Rect, error) {
	if _, ok := ref.(document); ok {
		return s.size(), nil
	}
	return desktop.Rect{}, desktop.ErrNoAction
}

// Click presses at a point of the page with Chrome's own pointer.
func (s *screen) Click(_ context.Context, x, y int, button string, count int, _ []string) error {
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		s.who.send("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": button, "clickCount": max(count, 1)}, s.who.page)
	}
	return nil
}

// Type types text where the keyboard is, a key at a time, as a keyboard
// does.
func (s *screen) Type(_ context.Context, text string) error {
	for _, c := range text {
		ch := string(c)
		down := map[string]any{"type": "keyDown", "key": ch, "text": ch}
		up := map[string]any{"type": "keyUp", "key": ch}
		// A letter's or a digit's key code, as a keyboard gives it, which a
		// page that listens to keys reads.
		if u := strings.ToUpper(ch); len(u) == 1 && (u[0] >= 'A' && u[0] <= 'Z' || u[0] >= '0' && u[0] <= '9') {
			down["windowsVirtualKeyCode"], up["windowsVirtualKeyCode"] = int(u[0]), int(u[0])
		}
		s.who.send("Input.dispatchKeyEvent", down, s.who.page)
		s.who.send("Input.dispatchKeyEvent", up, s.who.page)
	}
	return nil
}

// keyCodes are Windows' key codes of the keys a run presses, by name.
var keyCodes = map[string]int{"enter": 13, "tab": 9, "escape": 27, "backspace": 8, "delete": 46, "up": 38, "down": 40, "left": 37, "right": 39, "home": 36, "end": 35}

// modifierBits are the bits of a DevTools key event's modifiers, by the
// driver's name of each.
var modifierBits = map[string]int{"alt": 1, "ctrl": 2, "cmd": 4, "super": 4, "shift": 8}

// Key presses a key with Chrome's own keyboard, its modifiers held, as
// Ctrl+K; select-all, whatever the system's key for it, as Chrome's own
// command. A letter held with Ctrl, Alt or Command types nothing.
func (s *screen) Key(_ context.Context, key string, mods []string) error {
	key = strings.ToLower(key)
	event := map[string]any{"type": "keyDown"}
	bits := 0
	for _, m := range mods {
		bits |= modifierBits[m]
	}
	switch {
	case key == "a" && len(mods) == 1 && mods[0] != "shift" && mods[0] != "alt":
		event["key"], event["commands"] = "a", []string{"selectAll"}
		event["modifiers"] = map[bool]int{true: 2, false: 4}[mods[0] == "ctrl"] // Ctrl, else the Mac's Command
	case len(key) == 1 && bits&^modifierBits["shift"] != 0:
		event["key"], event["modifiers"] = key, bits
		if u := strings.ToUpper(key); u[0] >= 'A' && u[0] <= 'Z' {
			event["code"], event["windowsVirtualKeyCode"] = "Key"+u, int(u[0])
		}
	case keyCodes[key] > 0:
		name := strings.ToUpper(key[:1]) + key[1:]
		if len(key) <= 5 && slices.Contains([]string{"up", "down", "left", "right"}, key) {
			name = "Arrow" + name
		}
		event["key"], event["code"], event["windowsVirtualKeyCode"] = name, name, keyCodes[key]
		if key == "enter" {
			event["text"] = "\r"
		}
	default:
		event["key"], event["text"] = key, key
	}
	s.who.send("Input.dispatchKeyEvent", event, s.who.page)
	event["type"] = "keyUp"
	delete(event, "text")
	delete(event, "commands")
	s.who.send("Input.dispatchKeyEvent", event, s.who.page)
	return nil
}

// Screen is the page's view.
func (s *screen) Screen(context.Context) (desktop.Rect, error) { return s.size(), nil }

// Capture gives a blank picture of the size asked: no test looks at it.
func (s *screen) Capture(_ context.Context, r desktop.Rect) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, max(r.W, 1), max(r.H, 1))), nil
}

// The rest a headless page has no use for.

// Activate does nothing: the one window is in front.
func (s *screen) Activate(context.Context, desktop.Window) error { return nil }

// SetWindowState does nothing.
func (s *screen) SetWindowState(context.Context, desktop.Window, string) error { return nil }

// PlaceWindow does nothing.
func (s *screen) PlaceWindow(context.Context, desktop.Window, desktop.Rect) error { return nil }

// CloseWindow does nothing.
func (s *screen) CloseWindow(context.Context, desktop.Window) error { return nil }

// Press has nothing of its own to press: every element is the page's.
func (s *screen) Press(context.Context, any) error { return desktop.ErrNoAction }

// Focus has nothing of its own to focus.
func (s *screen) Focus(context.Context, any) error { return desktop.ErrNoAction }

// SetValue has nothing of its own to fill.
func (s *screen) SetValue(context.Context, any, string) error { return desktop.ErrNoAction }

// SelectText has nothing of its own to select in.
func (s *screen) SelectText(context.Context, any, func(string) (int, int, error)) error {
	return desktop.ErrNoAction
}

// Scroll turns Chrome's mouse wheel at a point, a notch a hundred of the
// page's pixels, as a mouse's does.
func (s *screen) Scroll(_ context.Context, x, y int, direction string, amount int) error {
	dx, dy := 0, 0
	switch direction {
	case "up":
		dy = -100 * amount
	case "down":
		dy = 100 * amount
	case "left":
		dx = -100 * amount
	case "right":
		dx = 100 * amount
	}
	s.who.send("Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": dx, "deltaY": dy}, s.who.page)
	time.Sleep(100 * time.Millisecond) // the page draws the rows scrolled to
	return nil
}

// Move puts the page's pointer at a point, as Chrome's mouse moved event
// does.
func (s *screen) Move(_ context.Context, x, y int) error {
	s.who.send("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, s.who.page)
	return nil
}

// Drag is not done here.
func (s *screen) Drag(context.Context, [][2]int, time.Duration, time.Duration) error {
	return errNoScreen
}

// SetClipboard does nothing.
func (s *screen) SetClipboard(context.Context, string) error { return nil }

// Watch sees no input of its own: the page's recorder sees all the
// person does, until ctx ends.
func (s *screen) Watch(ctx context.Context, _ func(desktop.Input)) error {
	<-ctx.Done()
	return nil
}

// ElementAt reads nothing under the pointer.
func (s *screen) ElementAt(context.Context, int, int) (desktop.Window, []*desktop.Element, error) {
	return desktop.Window{}, nil, errNoScreen
}

// Focused reads no focus.
func (s *screen) Focused(context.Context) (desktop.Rect, error) { return desktop.Rect{}, errNoScreen }

// bridge is the runner's driver in this test: the real driver, served as
// its program serves it, and called over that wire one call at a time. It
// scrubs nothing: no guard stands between, as no value here is sealed.
type bridge struct {
	mu   sync.Mutex
	in   io.Writer
	out  *bufio.Reader
	next int
}

// servedDriver serves driver d over pipes until the test ends, and gives the
// runner's end of it.
func servedDriver(t *testing.T, d *desktop.Driver) *bridge {
	t.Helper()
	callsR, callsW := io.Pipe()
	answersR, answersW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go desktop.Serve(ctx, d, callsR, answersW, "practice")
	return &bridge{in: callsW, out: bufio.NewReaderSize(answersR, 1<<20)}
}

// Call calls the driver's tool with args, and gives its result as the
// driver's program answers it.
func (b *bridge) Call(ctx context.Context, tool string, args any) (json.RawMessage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	msg, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": b.next, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	if err != nil {
		return nil, err
	}
	if _, err := b.in.Write(append(msg, '\n')); err != nil {
		return nil, fmt.Errorf("%w: %v", runner.ErrNotSent, err)
	}
	for {
		line, err := b.out.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("%w: %v", runner.ErrDriverStopped, err)
		}
		var res struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &res) != nil || res.ID != b.next {
			continue
		}
		if res.Error != nil {
			return nil, errors.New(res.Error.Message)
		}
		return res.Result, nil
	}
}

// Scrub gives text as it is: nothing is sealed here.
func (b *bridge) Scrub(text string) string { return text }
