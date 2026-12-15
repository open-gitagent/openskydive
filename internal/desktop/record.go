// Recording: the person's own presses and keys, captured as the actions a
// workflow's steps carry, through a backend that can watch them.

package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Input is one of the person's own presses or keys while recording: a
// button pressed at a point on the screen, or a key by name ("enter",
// "tab", "a") with the modifiers held.
type Input struct {
	// X and Y are where the button went down; with a key, where the
	// pointer was, both 0 when the system does not say, as Windows', whose
	// rests say instead.
	X, Y   int
	Button string
	Key    string
	Mods   []string
	// Rest says the pointer came to rest at X, Y, with nothing pressed:
	// what is under it is read then, so a press there is what the person
	// saw before the app reacted to it, as a popup the press opens covers
	// the button that opened it.
	Rest bool
	// At is when it happened, as the system saw it; zero when the backend
	// does not say, and it is then taken as when the recording takes it.
	At time.Time
}

// Capturer is a Backend that can watch the person's own presses and keys,
// and say which element is at a point, for recording. Watch calls seen
// with each, in order, from the moment a button goes down, before the app
// reacts, until ctx ends. ElementAt gives the element at a point on the
// screen with its ancestors, the window's root first. Focused gives where
// the element that has the keyboard focus is, in ElementAt's units, so a
// field the person types into without pressing on it is read there.
type Capturer interface {
	Watch(ctx context.Context, seen func(Input)) error
	ElementAt(ctx context.Context, x, y int) (Window, []*Element, error)
	Focused(ctx context.Context) (Rect, error)
}

var (
	// partRoles are the roles of what holds other elements: a press on a
	// blank part of one that takes no press itself is no step. The same
	// roles as the browser extension's PARTS, so a page read either way
	// records the same press.
	partRoles = map[string]bool{"group": true, "region": true, "form": true, "dialog": true, "alertdialog": true,
		"document": true, "main": true, "navigation": true, "banner": true, "contentinfo": true, "complementary": true,
		"article": true, "toolbar": true, "menubar": true, "tablist": true, "radiogroup": true, "table": true, "grid": true,
		"list": true, "listbox": true, "tree": true, "tabpanel": true, "rowgroup": true, "figure": true, "window": true}
	// cursorKeys are the keys that, alone or with Shift, move the cursor
	// or what is selected: in a field, in its text or among a dropdown's
	// options; in none, among a sheet's cells or a list's items.
	cursorKeys = map[string]bool{"home": true, "end": true, "left": true, "right": true, "up": true, "down": true,
		"pageup": true, "pagedown": true}
)

const (
	// watchStarts is how long start_recording waits for the capture of
	// presses and keys to fail: a system refuses it at once, as with no
	// permission to watch the keyboard, so a capture still running then
	// has started. One that fails later is told by read_recording.
	watchStarts = 300 * time.Millisecond
	// settleReads and settlePause are how many more times, and how far
	// apart, a field left is read until two reads agree.
	settleReads = 6
	settlePause = 150 * time.Millisecond
	// keyTaken is how long an app may take to show a key typed into a
	// field: a read of the field begun that long after the last key holds
	// it.
	keyTaken = 100 * time.Millisecond
)

// launcher reports whether w is the system's launcher, where a click or
// a name typed starts an app: Windows' taskbar, Start menu, its search and
// its Run box, the Mac's Dock, a Linux desktop's panel.
func launcher(w Window) bool {
	switch strings.ToLower(w.App) {
	case "dock", "startmenuexperiencehost", "searchhost", "plasmashell", "xfce4-panel", "gnome-shell":
		return true
	case "explorer":
		return w.Title == "Taskbar" || w.Title == "Run"
	}
	return false
}

// launchKeys are the keys that open Windows' launcher: its Start menu, its
// search, and its Run box.
var launchKeys = map[string]bool{"super": true, "super+s": true, "super+r": true}

// launchKey reports whether keys open the system's launcher: on Windows
// only, as on a Mac "super" is Command, whose Cmd+S saves.
func launchKey(keys string) bool {
	return runtime.GOOS == "windows" && launchKeys[keys]
}

// systemKey reports whether a key is a shortcut of Windows itself, the
// Windows key held with it, as Windows+A opening the quick settings, or a
// Mac's Cmd+A that a VM passes on as Windows+A: no step, as it acts on no
// app a run plays in. The launcher's keys (launchKey) still count. On
// Windows only, as on a Mac "super" is Command, whose shortcuts are the
// apps' own.
func systemKey(in Input) bool {
	keys := strings.Join(append(slices.Clone(in.Mods), in.Key), "+")
	return runtime.GOOS == "windows" && in.Key != "" && slices.Contains(in.Mods, "super") && !launchKey(keys)
}

// recording is one recording: what was captured, and the field or
// dropdown the person is in, whose value is read when they leave it.
type recording struct {
	mu       sync.Mutex
	captured []protocol.Captured
	more     chan struct{} // closed and replaced when more is captured
	field    *entered
	// noField is true once a key typed found the focus in no field, so
	// the keys after it do not ask again until a press or a leave.
	noField bool
	// pressX and pressY are where the last press was, pressed whether
	// there was one: a copy of text selected by dragging over it is of
	// the element the drag began on.
	pressX, pressY int
	pressed        bool
	rested         *rested
	before         *rested // the rest before rested, for a hover
	running        bool
	stop           context.CancelFunc
	done           chan struct{}
	// settling are the captured actions, by number, whose changes are
	// still being read: a reader is given the actions before the first of
	// them, so each still comes in the order it was done.
	settling map[int64]bool
	// failed is why the capture of presses and keys ended by itself, nil
	// while it runs or once it was stopped.
	failed error
	// keys says whose the keys a person types are to capture: a page's
	// extension's after a press in such a page, the driver's own after a
	// press elsewhere, and not known at the start and after a shortcut,
	// which may move to another app; the next key then asks where the
	// keyboard focus is. flushPages has the pages give what they still
	// hold; nil when no extension captures.
	keys       keysOf
	flushPages func(context.Context)
	// taking is when the input the recording is taking now happened, zero
	// between inputs. A page's action that came after it is held until it
	// is captured, as reading what is under the pointer takes a moment,
	// and the page's word of what came after can arrive first; draining
	// says the input is captured and what was held is being captured.
	taking   time.Time
	held     []PageAction
	draining bool
	// clicks are the last clicks kept, each with who told it, so one told
	// by both the driver and a page's extension is kept once.
	clicks []toldClick
	// book is what the recording knows of the workbooks a person works
	// in, read through a spreadsheet app's automation; nil where the
	// backend has none.
	book *bookWatch
}

// toldClick is a click kept: on what, when the person pressed, and
// whether a page's extension told it, not the driver's own capture.
type toldClick struct {
	target protocol.Target
	at     time.Time
	page   bool
}

// twiceTold is how far apart the driver's capture of a press and a
// page's word of it may come and still be the one press: a person does
// not press the same element twice that fast but as a double-click,
// which each tells as one.
const twiceTold = time.Second

// toldBefore reports whether the other teller, the driver or a page's
// extension, kept a click on target t (the same id, or the same role and
// name, in the same window) pressed within twiceTold of at, the time of
// the press itself, however late it was told, as the
// driver does when it could not tell in time that the page was captured;
// that click is then matched, and matches no later one. If not, the click
// is kept as told by page or by the driver.
func (rec *recording) toldBefore(t protocol.Target, at time.Time, page bool) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for i, c := range rec.clicks {
		same := c.target.ID != "" && c.target.ID == t.ID || c.target.Role == t.Role && c.target.Name == t.Name
		if c.page != page && c.target.Window == t.Window && same && c.at.Sub(at).Abs() < twiceTold {
			rec.clicks = slices.Delete(rec.clicks, i, i+1)
			return true
		}
	}
	rec.clicks = append(rec.clicks[max(0, len(rec.clicks)-7):], toldClick{target: t, at: at, page: page})
	return false
}

// keysOf is whose the keys typed are to capture.
type keysOf int

const (
	keysUnknown keysOf = iota // asked of the keyboard focus at the next key
	keysPage                  // a page's extension's
	keysOwn                   // the driver's own
)

// rested is what was under the pointer where it last came to rest, and
// when it was read. A key may change what is there, as Page Down scrolls
// a page under a pointer that stays still, so after one only the place
// is kept, its chain nil.
type rested struct {
	x, y  int
	w     Window
	chain []*Element
	at    time.Time
	// lines are what the window showed then, to tell whether what a later
	// press is on showed already, or came with this rest (a hover).
	lines []shownLine
}

// hoverKept is how long a rest before a press may have made what is
// pressed show: a person points at a card, then moves to the link it
// showed.
const hoverKept = 2 * restKept

// restKept is how long what was under the pointer at rest stands for a
// press there: a person rests on a control, then clicks it.
const restKept = 3 * time.Second

// entered is a field or dropdown the person pressed into, or typed into
// with the cursor already there: where it is, its target, what it held
// then, and whether a key was typed or pasted into it since. A field typed
// into is a step even when it reads as it did, as a paste can land before
// the field is first read.
type entered struct {
	x, y   int
	w      Window // the window it is in
	target protocol.Target
	value  string
	choice bool
	// opened is a dropdown whose list a press on it opened, and no pick
	// in the list or second press on it has closed since: an app may not
	// say so, as Java's does not. box is where the dropdown is, below
	// which its list opens, or above it when there is no room below.
	opened bool
	box    Rect
	above  bool
	secret bool
	lines  bool // a field of several lines, where Enter starts a new one
	bar    bool // a field of the browser's own, outside its page, as its address bar
	// opens is a field whose press opened something, as a calendar or a
	// list; picks are the presses in what it opened, kept until the field
	// is left: the value it then holds says what they did.
	opens bool
	picks []protocol.Captured
	typed bool
	page  string
	// keyAt is when the last key was typed into it. last is its value as
	// last read while the person typed, and lastAt when that read began;
	// following is open while it is read so, and closed once that ends. A
	// key that closes the field's window, as Enter in a Save As dialog,
	// leaves nothing to read when it is taken: last is what it held.
	keyAt     time.Time
	last      string
	lastAt    time.Time
	following chan struct{}
}

// startRecording starts watching the person's presses and keys. It
// answers once the capture has started, or with the system's reason when
// it refuses; read_recording gives what is captured.
func (d *Driver) startRecording(ctx context.Context, _ json.RawMessage) (*result, error) {
	c, ok := d.backend.(Capturer)
	if !ok {
		return nil, errors.New("recording is not available on this system")
	}
	if d.rec != nil && d.rec.running {
		return nil, errors.New("a recording is already running: stop it first")
	}
	watch, stop := context.WithCancel(context.WithoutCancel(ctx))
	rec := &recording{more: make(chan struct{}), running: true, stop: stop, done: make(chan struct{})}
	d.watchBooks(ctx, rec)
	if d.opts.Pages != nil {
		// A browser with no extension, or none running, captures nothing
		// itself: the driver's own capture then takes its pages too.
		flush, err := d.opts.Pages.Capture(watch, func(a PageAction) { d.pageAction(watch, rec, a) })
		rec.flushPages = flush
		if err != nil {
			// Said on stderr, which Comm Head logs: why a browser's pages
			// are recorded through accessibility this time.
			fmt.Fprintf(os.Stderr, "desktop-driver: recording: no browser extension captures yet: %v\n", err)
		} else {
			fmt.Fprintln(os.Stderr, "desktop-driver: recording: the browser extension captures its pages")
		}
	}
	go func() {
		defer close(rec.done)
		err := c.Watch(watch, func(in Input) { d.take(watch, c, rec, in) })
		if watch.Err() != nil {
			return // stopped
		}
		if err == nil {
			err = errors.New("the system stopped telling the person's presses and keys")
		}
		rec.mu.Lock()
		rec.failed = err
		rec.wake()
		rec.mu.Unlock()
	}()
	select {
	case <-rec.done:
		stop()
		return nil, fmt.Errorf("start recording: %w", rec.failed)
	case <-time.After(watchStarts):
	}
	d.rec = rec
	return &result{text: "recording: the person's presses and keys are captured as steps until stop_recording",
		structured: map[string]any{"recording": true}}, nil
}

// readRecording gives what was captured after the number after, waiting
// up to wait seconds for something when there is nothing yet, and for an
// action whose changes are still being read.
func (d *Driver) readRecording(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		After int `json:"after"`
		Wait  int `json:"wait"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	rec := d.rec
	if rec == nil {
		return nil, errors.New("no recording: start one with start_recording")
	}
	// An action whose changes are still being read is waited for too, so
	// a reader that waits is given every action done so far.
	until := time.After(time.Duration(min(a.Wait, 30)) * time.Second)
	for waiting := a.Wait > 0; waiting; {
		rec.mu.Lock()
		more := rec.more
		ready := len(rec.settling) == 0 && (len(rec.captured) > a.After || rec.failed != nil)
		rec.mu.Unlock()
		if ready {
			break
		}
		select {
		case <-more:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-until:
			waiting = false
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	n := rec.settled()
	if rec.failed != nil && n <= a.After && len(rec.settling) == 0 {
		return nil, fmt.Errorf("the recording stopped capturing: %w", rec.failed)
	}
	got := slices.Clone(rec.captured[min(max(a.After, 0), n):n])
	return &result{text: fmt.Sprintf("%s captured after %d", count(len(got), "action"), a.After),
		structured: map[string]any{"captured": got, "next": n}}, nil
}

// stopRecording stops watching, captures the field the person was still
// in, and keeps what was captured for read_recording.
func (d *Driver) stopRecording(ctx context.Context, _ json.RawMessage) (*result, error) {
	rec := d.rec
	if rec == nil || !rec.running {
		return nil, errors.New("no recording is running")
	}
	// The pages give what they still hold first, while their capture
	// runs: once it has stopped, nothing more of theirs is taken.
	if rec.flushPages != nil {
		rec.flushPages(ctx)
	}
	rec.stop()
	<-rec.done
	d.unbox(ctx)
	if c, ok := d.backend.(Capturer); ok {
		d.leave(ctx, c, rec)
	}
	d.stopBooks(ctx, rec)
	// The last click's changes are still being read for a moment.
	rec.mu.Lock()
	for len(rec.settling) > 0 && ctx.Err() == nil {
		more := rec.more
		rec.mu.Unlock()
		select {
		case <-more:
		case <-ctx.Done():
		}
		rec.mu.Lock()
	}
	n := len(rec.captured)
	rec.running = false
	rec.mu.Unlock()
	return &result{text: fmt.Sprintf("stopped: %s captured", count(n, "action")), structured: map[string]any{"next": n}}, nil
}

// take turns one of the person's inputs into what it captures. A mark's
// keys mark the element under the pointer, and are no step. A press
// first leaves the field or dropdown the person was in, then reads the
// element under the pointer: pressing into a field or a dropdown is no
// step, anything else is a click. A key that leaves a field captures it,
// enter as a press too; a shortcut is a press. A key typed, shift held or
// not, or a paste, is no step, as the field's value is read when it is
// left; it enters the field with the cursor when the person is in none
// yet, as one a page put the cursor in, or one Tab moved to.
func (d *Driver) take(ctx context.Context, c Capturer, rec *recording, in Input) {
	defer lost("an input")
	if !in.Rest {
		if in.At.IsZero() {
			in.At = time.Now() // when it came, before any read, where the system does not say
		}
		rec.mu.Lock()
		rec.taking = in.At
		rec.mu.Unlock()
		defer d.untake(ctx, rec)
	}
	if d.inBook(ctx, rec, in) {
		return // in a workbook: read from the workbook, not the screen
	}
	if kind := markOf(in); kind != "" {
		d.marked(ctx, c, rec, in, kind)
		return
	}
	if systemKey(in) {
		// No step; and as it may open the system's own panel, the next
		// key asks again where it lands.
		rec.mu.Lock()
		rec.keys = keysUnknown
		rec.mu.Unlock()
		return
	}
	if in.Key != "" {
		shortcut := !typingMods(in.Mods)
		rec.mu.Lock()
		if r := rec.rested; r != nil {
			rec.rested = &rested{x: r.x, y: r.y}
		}
		keys := rec.keys
		// A shortcut that edits text, or one that moves the cursor in the
		// field the person is in, keeps them there: no step.
		editing := edits(in) || rec.field != nil && !rec.field.choice && moves(in)
		// Enter in a field of several lines starts a new line: typing.
		newLine := in.Key == "enter" && !shortcut && rec.field != nil && rec.field.lines
		rec.mu.Unlock()
		if keys == keysUnknown {
			// No press says where the person is, as with a field a page
			// put the cursor in, or after Alt+Tab: the focus does, where
			// an extension captures pages at all. It is read once: a
			// field found there, in no page, is entered with that same
			// read, as the person types on while it is made.
			keys = keysOwn
			if rec.flushPages != nil {
				x, y, w, chain, err := d.focusedAt(ctx, c)
				switch {
				case err == nil && d.inPage(ctx, w, chain):
					keys = keysPage
				case pastes(in) || editing || !shortcut && typing(in.Key):
					rec.focusIn(x, y, w, chain, err, true)
				case !shortcut && cursorKeys[in.Key]:
					rec.focusIn(x, y, w, chain, err, false)
				}
			}
		}
		rec.mu.Lock()
		rec.keys = keys
		if shortcut && !editing {
			// A shortcut may move to another app, as Alt+Tab does: the
			// next key is asked again where it lands. One that edits a
			// field's text keeps the person in it.
			rec.keys = keysUnknown
		}
		rec.mu.Unlock()
		if keys == keysPage {
			return // typed in a page its extension captures: the page says what it made
		}
		if !typing(in.Key) && !pastes(in) && !copies(in) {
			// A key that moves, as Tab or an arrow, leaves the last
			// press behind: a copy after it is not of what was pressed.
			rec.mu.Lock()
			rec.pressed = false
			rec.mu.Unlock()
		}
		switch {
		case in.Key == "tab" && !shortcut:
			d.leave(ctx, c, rec) // tab and shift+tab move between fields: no step
		case copies(in):
			d.copied(ctx, c, rec)
		case editing && !changes(in):
			// Selecting all, or moving the cursor, changes nothing in the
			// field: the person is still in it, and leaving it as it was
			// is no step.
		case pastes(in) || editing || newLine || !shortcut && typing(in.Key):
			inField := d.typed(ctx, c, rec, in.At)
			if !inField && !pastes(in) && !editing && utf8.RuneCountInString(in.Key) > 1 {
				// Space, Backspace or Delete in no field acts on what has
				// the focus, as Shift+Space selects a sheet's row.
				d.keyPress(ctx, c, rec, in, shortcut)
			}
		case !shortcut && cursorKeys[in.Key]:
			if !d.inField(ctx, c, rec) {
				d.keyPress(ctx, c, rec, in, shortcut) // as Down moves to a sheet's next cell
			}
		default:
			d.keyPress(ctx, c, rec, in, shortcut)
		}
		return
	}
	if in.Rest {
		w, chain, lines, err := d.restAt(ctx, c, in.X, in.Y)
		if err == nil {
			rec.mu.Lock()
			rec.before, rec.rested = rec.rested, &rested{x: in.X, y: in.Y, w: w, chain: chain, at: time.Now(), lines: lines}
			rec.mu.Unlock()
		}
		d.box(ctx, w, chain, err, in.X, in.Y)
		return
	}
	rec.mu.Lock()
	rec.pressX, rec.pressY, rec.pressed = in.X, in.Y, true
	rec.mu.Unlock()
	// What the box frames may close under a pointer at rest, as a popup's
	// Go does: the box goes, and the next rest frames what is there then.
	d.unbox(ctx)
	w, chain, err := rec.restedAt(in.X, in.Y)
	if chain == nil {
		w, chain, err = d.pointAt(ctx, c, in.X, in.Y)
	}
	if err == nil && d.inPage(ctx, w, chain) {
		// The page's extension captures the press, before the page reacts.
		d.leave(ctx, c, rec)
		rec.mu.Lock()
		rec.keys = keysPage
		rec.mu.Unlock()
		return
	}
	rec.mu.Lock()
	was := rec.keys
	if was == keysPage && err == nil && w.Title == "" && IsBrowser(w.App) {
		// A window of the browser's with no title, opened from the page
		// the person works in: a dropdown's list, or the right-click
		// menu. The page tells what was chosen there; accessibility may
		// read what lies under it instead, as a table's cell.
		rec.mu.Unlock()
		return
	}
	rec.keys = keysOwn
	rec.mu.Unlock()
	if was != keysOwn && rec.flushPages != nil {
		// Out of a page: the field the person was in there comes first.
		rec.flushPages(ctx)
	}
	if err == nil && rec.toggled(w, chain) {
		return // on the dropdown the person is in: its list opens or closes
	}
	if err == nil && rec.onOpener(w, chain) {
		return // on the field the person is in, which opened what it opens: no step
	}
	if err == nil && rec.inOpened(w, chain) {
		// A press in what the field the person is in opened, as a day in
		// its calendar: kept until the field is left.
		t := targetOf(w, chain)
		s := d.look(ctx, w, t, &[2]int{in.X, in.Y})
		s.fill(&t)
		pick := protocol.Captured{Kind: protocol.CapturedClick, Target: t, Matches: s.n, RowCounts: s.counts, Button: in.Button, Count: 1,
			Submits: submits(chain[len(chain)-1]), Page: pageOf(w, chain), Evidence: s.evidence(nil)}
		rec.mu.Lock()
		if rec.field != nil {
			rec.field.picks = append(rec.field.picks, pick)
		}
		rec.mu.Unlock()
		return
	}
	if err == nil && len(chain) > 0 && (rec.inList(w, chain[len(chain)-1], in.X, in.Y) || d.listOpen(ctx, c, rec)) {
		// A choice in an open dropdown's list, which closes it: captured
		// when the dropdown is left.
		rec.mu.Lock()
		if rec.field != nil {
			rec.field.opened = false
		}
		rec.mu.Unlock()
		return
	}
	d.leave(ctx, c, rec)
	if err != nil || len(chain) < 2 || coarse(w, chain) {
		// Nothing under the pointer but the window or the page: no step.
		// Said on stderr, which Comm Head logs, so a press the recording
		// missed can be told from one it never got.
		fmt.Fprintf(os.Stderr, "desktop-driver: recording: the press at %d,%d is no step: %s\n", in.X, in.Y, pressWhy(err, chain))
		return
	}
	el := chain[len(chain)-1]
	switch {
	case partRoles[el.Role] && !el.Press:
		// A blank part of a section, as pressed to leave a field: it holds
		// others and takes no press, so a click on it could never play.
		fmt.Fprintf(os.Stderr, "desktop-driver: recording: the press at %d,%d is no step: only %s %q, which holds others\n", in.X, in.Y, el.Role, el.Name)
	case rec.enterAt(in.X, in.Y, w, chain, true, false):
		rec.mu.Lock()
		e := rec.field
		rec.mu.Unlock()
		if e != nil && e.choice {
			box, err := d.bounds(ctx, el.Ref)
			if err != nil || el.Ref == nil || box.W <= 0 {
				// A window read whole gives its elements with no handle: the
				// dropdown is found in it again.
				box, _ = d.placeIn(ctx, w, e.target)
			}
			screen, serr := d.backend.Screen(ctx)
			rec.mu.Lock()
			e.box = box
			e.above = serr == nil && screen.Y+screen.H-(box.Y+box.H) < listReach
			rec.mu.Unlock()
		}
		if e != nil && !e.choice && !e.secret && !e.bar && d.opens(ctx, w, chain) {
			// A field that opens something on a press, as a date field its
			// calendar: the press is a step too, which a run needs to open it.
			t := targetOf(w, chain)
			rec.mu.Lock()
			e.opens = true
			rec.mu.Unlock()
			if !rec.toldBefore(t, in.At, false) { // a page's extension tells it too, once what it opens shows
				s := d.look(ctx, w, t, &[2]int{in.X, in.Y})
				s.fill(&t)
				rec.addThen(protocol.Captured{Kind: protocol.CapturedClick, Target: t, Matches: s.n, RowCounts: s.counts, Button: in.Button, Count: 1,
					Page: pageOf(w, chain), Evidence: s.evidence(nil)}, d.changesOf(ctx, w, s))
			}
		}
	case optionRoles[el.Role] && slices.ContainsFunc(chain, func(e *Element) bool { return e.Role == "combobox" }):
		// An option in a dropdown's list: the choice is captured once the
		// dropdown is left, as the option it then shows.
	case browserOwn(w, chain) && d.answersFor(ctx, w):
		// The browser's own parts, as its New Tab button or a tab: its
		// extension tells the new tab or the page it opens instead.
		fmt.Fprintf(os.Stderr, "desktop-driver: recording: the press at %d,%d is no step: the browser's own %s %q\n", in.X, in.Y, el.Role, el.Name)
	default:
		t := targetOf(w, chain)
		if rec.toldBefore(t, in.At, false) {
			return // the page's extension told it already
		}
		d.hovered(ctx, rec, w, el)
		s := d.look(ctx, w, t, &[2]int{in.X, in.Y})
		s.fill(&t)
		rec.addThen(protocol.Captured{Kind: protocol.CapturedClick, Target: t, Matches: s.n, RowCounts: s.counts, Button: in.Button, Count: 1,
			Launcher: launcher(w), Submits: submits(el), Page: pageOf(w, chain), Evidence: s.evidence(nil)}, d.changesOf(ctx, w, s))
	}
}

// keyPress captures a key that is a step of its own, held with the
// modifiers in.Mods (a shortcut when shortcut is true): it leaves the
// field the person is in, then is a press there, or else on the element
// with the keyboard focus. Enter or Escape that closes a dropdown's list
// is part of its choice, and Enter in a box that suggests the suggestion
// it chose; a key in the browser's own bar is never a press on the page.
func (d *Driver) keyPress(ctx context.Context, c Capturer, rec *recording, in Input, shortcut bool) {
	rec.mu.Lock()
	opened := rec.field != nil && rec.field.choice && rec.field.opened
	rec.mu.Unlock()
	closes := !shortcut && (in.Key == "enter" || in.Key == "escape") && (opened || d.listOpen(ctx, c, rec))
	if d.pickKey(ctx, c, rec, in, shortcut) {
		return // Enter in a box that suggests: the suggestion it chose
	}
	if d.barKey(ctx, c, rec, in, shortcut) {
		return // in the browser's own bar: never a press on the page
	}
	t := d.leave(ctx, c, rec)
	if closes {
		return // it closes the dropdown's open list: part of the choice, captured as left
	}
	if t == nil {
		t = d.focusTarget(ctx, c)
	}
	if t == nil {
		return // no window to press it in: a step that could never be played
	}
	keys := strings.Join(append(slices.Clone(in.Mods), in.Key), "+")
	rec.add(protocol.Captured{Kind: protocol.CapturedPress, Target: *t, Matches: 1, Value: keys})
}

// hovered captures, before a click on el in window w, the hover that
// made el show: the latest rest of the pointer, within hoverKept, on
// another element of w, while el was in none of w's lines. Only a system
// that tells the pointer's rests (Windows) gives one.
func (d *Driver) hovered(ctx context.Context, rec *recording, w Window, el *Element) {
	rec.mu.Lock()
	rests := []*rested{rec.rested, rec.before}
	rec.mu.Unlock()
	head := headOf(el)
	for _, r := range rests {
		switch {
		case r == nil || r.chain == nil || r.w.ID != w.ID || time.Since(r.at) > hoverKept || len(r.lines) == 0:
		case headOf(r.chain[len(r.chain)-1]) == head:
			continue // the rest on el itself, before its press
		case coarse(r.w, r.chain) || slices.ContainsFunc(r.lines, func(l shownLine) bool { return l.head == head }):
		default:
			t := targetOf(r.w, r.chain)
			s := d.look(ctx, r.w, t, &[2]int{r.x, r.y})
			s.fill(&t)
			var lines []string
			for _, l := range r.lines {
				lines = append(lines, l.line)
			}
			rec.add(protocol.Captured{Kind: protocol.CapturedHover, Target: t, Matches: s.n, RowCounts: s.counts, Page: pageOf(r.w, r.chain),
				Evidence: &protocol.Evidence{Around: aroundLines(lines, headOf(r.chain[len(r.chain)-1]))}})
		}
		return
	}
}

// lost says on stderr, which Comm Head logs, that a panic in reading
// what a person did lost it, as on an odd tree a backend gives; the
// recording goes on. It is deferred, as recover works only there.
func lost(what string) {
	if p := recover(); p != nil {
		fmt.Fprintf(os.Stderr, "desktop-driver: recording: %s was lost: %v\n%s", what, p, debug.Stack())
	}
}

// untake ends the input being taken, once it is captured: the page's
// actions held while it was are captured after it, in the order they
// came, and one that comes meanwhile goes behind them.
func (d *Driver) untake(ctx context.Context, rec *recording) {
	rec.mu.Lock()
	rec.draining = true
	rec.mu.Unlock()
	for {
		rec.mu.Lock()
		if len(rec.held) == 0 {
			rec.taking, rec.draining = time.Time{}, false
			rec.mu.Unlock()
			return
		}
		a := rec.held[0]
		rec.held = rec.held[1:]
		rec.mu.Unlock()
		func() {
			defer lost("a page's action")
			d.capturePage(ctx, rec, a)
		}()
	}
}

// markKeys are the keys that, with Ctrl, Alt and Shift all held, mark
// the element the pointer rests on while recording: three modifiers at
// once, which no app takes for itself.
var markKeys = map[string]string{"c": protocol.CapturedCheck, "w": protocol.CapturedWait, "o": protocol.CapturedOnlyWhen}

// markOf is the mark a key makes, "" for any other input: Ctrl+Alt+Shift
// with C ("check this shows"), W ("wait for this") or O ("only when this
// shows").
func markOf(in Input) string {
	if len(in.Mods) != 3 || !slices.Contains(in.Mods, "ctrl") || !slices.Contains(in.Mods, "alt") || !slices.Contains(in.Mods, "shift") {
		return ""
	}
	return markKeys[in.Key]
}

// marked captures a mark of kind, made by the keys in, on the element
// under the pointer, with what it holds, after the field the person was
// still in. The pointer is where the keys say, or else where it last came
// to rest, and the element there is read as it is now: what the person
// waited for may have shown since the pointer came to rest. It acts on
// nothing, and a mark over nothing a step could name is none.
func (d *Driver) marked(ctx context.Context, c Capturer, rec *recording, in Input, kind string) {
	rec.mu.Lock()
	r, keys := rec.rested, rec.keys
	rec.mu.Unlock()
	if keys != keysOwn && rec.flushPages != nil {
		rec.flushPages(ctx)
	}
	d.leave(ctx, c, rec)
	x, y, known := in.X, in.Y, in.X != 0 || in.Y != 0
	if !known && r != nil {
		x, y, known = r.x, r.y, true
	}
	var w Window
	var chain []*Element
	var err error
	if known {
		w, chain, err = d.freshAt(ctx, c, x, y)
	}
	if !known || err != nil || len(chain) < 2 || coarse(w, chain) || browserOwn(w, chain) {
		fmt.Fprintln(os.Stderr, "desktop-driver: recording: the mark is over nothing a step could name: rest the pointer on an element of a window or a page first")
		return
	}
	el := chain[len(chain)-1]
	t := targetOf(w, chain)
	s := d.look(ctx, w, t, &[2]int{x, y})
	s.fill(&t)
	value := el.Value
	if slices.Contains(el.States, "protected") {
		value = "" // a password is never read
	}
	rec.add(protocol.Captured{Kind: kind, Target: t, Matches: s.n, RowCounts: s.counts, Value: value, Page: pageOf(w, chain), Evidence: s.evidence(nil)})
}

// enterAt enters the field or dropdown at the end of chain, at x, y in
// window w, as the one the person is in, and reports whether it was one;
// pressed says a press entered it, which opens a dropdown's list, and
// typed that a key was typed into it already.
func (rec *recording) enterAt(x, y int, w Window, chain []*Element, pressed, typed bool) bool {
	el := chain[len(chain)-1]
	t := targetOf(w, chain)
	page := pageOf(w, chain)
	bar := browserOwn(w, chain)
	switch {
	case el.Role == "combobox" && !slices.Contains(el.States, "editable"):
		rec.enter(&entered{x: x, y: y, w: w, target: t, value: el.Value, choice: true, opened: pressed, typed: typed, page: page})
	case fieldRoles[el.Role] || el.Settable && !interactive[el.Role]:
		// A control that also takes a value, as a web page's radio does
		// on Windows, is clicked, not typed into.
		rec.enter(&entered{x: x, y: y, w: w, target: t, value: el.Value, secret: slices.Contains(el.States, "protected"),
			lines: slices.Contains(el.States, "multiline") || multiLine(el, &w), bar: bar, typed: typed, page: page})
	default:
		return false
	}
	return true
}

// pickKey takes Enter in a box that suggests as it is typed into, whose
// press opened its list, and reports whether it did: Enter chooses the
// suggestion the list has selected, captured as that choice in the box,
// or else what the box then holds; never a set of what was typed and a
// press of Enter.
func (d *Driver) pickKey(ctx context.Context, c Capturer, rec *recording, in Input, shortcut bool) bool {
	rec.mu.Lock()
	e := rec.field
	if e == nil || !e.opens || e.target.Role != "combobox" || in.Key != "enter" || shortcut {
		rec.mu.Unlock()
		return false
	}
	rec.mu.Unlock()
	option := d.selectedBeside(ctx, e.w, e.target)
	if option == "" {
		return false // nothing chosen, as in a search box: the box left, and Enter pressed
	}
	rec.mu.Lock()
	if rec.field == e {
		rec.field, rec.noField = nil, false
	}
	rec.mu.Unlock()
	rec.add(protocol.Captured{Kind: protocol.CapturedChoose, Target: e.target, Matches: 1, Value: option, Page: e.page})
	return true
}

// barKey takes a key that leaves the field the person is in when that
// field is the browser's own, as its address bar, and reports whether it
// did. Such a key is never a press on the page. Enter there opens what
// the bar holds: where the browser's extension answers for the window it
// tells that navigation itself; else it is captured here, as the bar's
// text. Any other key leaves the bar, no step.
func (d *Driver) barKey(ctx context.Context, c Capturer, rec *recording, in Input, shortcut bool) bool {
	rec.mu.Lock()
	e := rec.field
	if e == nil || !e.bar {
		rec.mu.Unlock()
		return false
	}
	rec.field, rec.noField = nil, false
	rec.mu.Unlock()
	if in.Key != "enter" || shortcut || d.answersFor(ctx, e.w) {
		return true
	}
	if address := addressIn(d.settled(ctx, c, rec, e)); address != "" {
		rec.add(protocol.Captured{Kind: protocol.CapturedNavigate, Target: protocol.Target{Window: windowName(e.w), App: e.w.App}, Matches: 1, Value: address})
	}
	return true
}

// answersFor reports whether the browser's extension answers for window
// w, so its pages tell what the person does there: its navigations, its
// keys, its new tabs.
func (d *Driver) answersFor(ctx context.Context, w Window) bool {
	if d.opts.Pages == nil || !IsBrowser(w.App) {
		return false
	}
	if _, ok, err := d.opts.Pages.Tabs(ctx, w); ok && err == nil {
		return true
	}
	// A page it cannot name, as a new tab page, is still its browser's:
	// the extension tells what is done there to the browser itself.
	app := strings.ToLower(w.App)
	return slices.ContainsFunc(d.opts.Pages.Browsers(ctx), func(name string) bool {
		name, _, _ = strings.Cut(name, " ") // "firefox (may not read pages yet: …)"
		return name != "" && strings.Contains(app, name)
	})
}

// addressIn is the address a text typed into a browser's bar opens, cut
// to its scheme, host and path, as the extension cuts one: a query or a
// fragment may hold a session's values. Words searched for, as "bank
// pricing", are no address: "".
func addressIn(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, " \t") {
		return ""
	}
	u, err := url.Parse(text)
	if err == nil && u.Scheme == "file" {
		return "file://" + u.Path
	}
	if err != nil || u.Host == "" {
		host, _, _ := strings.Cut(text, "/")
		if !strings.Contains(host, ".") {
			return ""
		}
		if u, err = url.Parse("https://" + text); err != nil || u.Host == "" {
			return ""
		}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	return u.Scheme + "://" + u.Host + path
}

// browserOwn reports whether the last element of chain, read in window w,
// is one of a browser's own parts outside its page, as its address bar,
// which never gives a step but the navigation Enter there makes; a
// dialog its page opened (inPageDialog) is none.
func browserOwn(w Window, chain []*Element) bool {
	return IsBrowser(w.App) && !inDocument(chain) && !inPageDialog(chain)
}

// inPageDialog reports whether the last element of chain is in a dialog
// outside any page, as a browser draws the alert, confirm or prompt a
// page opens: the page's, though the browser draws it, so its field and
// its buttons are steps as the page's own are, read through
// accessibility, as the page's extension cannot see them.
func inPageDialog(chain []*Element) bool {
	return slices.ContainsFunc(chain[:max(len(chain)-1, 0)], func(e *Element) bool { return e.Role == "dialog" || e.Role == "alertdialog" })
}

// inDocument reports whether the last element of chain is inside a page,
// a document, rather than a browser's own part, as its address bar.
func inDocument(chain []*Element) bool {
	return slices.ContainsFunc(chain[:max(len(chain)-1, 0)], func(e *Element) bool { return e.Role == "document" })
}

// typed notes a key typed or pasted at time at, and reports whether the
// person is in a field. In none, it reads the
// element with the keyboard focus and enters it when it is a field, so a
// field the person never pressed on is still read when they leave it.
// Focus in no field is asked again only after a press or a leave, not at
// each key. The field is marked typed into, and read again a moment after
// the key (follow).
func (d *Driver) typed(ctx context.Context, c Capturer, rec *recording, at time.Time) bool {
	rec.mu.Lock()
	e, noField := rec.field, rec.noField
	rec.mu.Unlock()
	if e == nil && !noField {
		x, y, w, chain, err := d.focusedAt(ctx, c)
		rec.focusIn(x, y, w, chain, err, true)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	e = rec.field
	if e == nil || e.choice {
		return e != nil
	}
	e.typed, e.keyAt = true, at
	if !e.secret && e.following == nil {
		e.following = make(chan struct{})
		go d.follow(ctx, c, rec, e)
	}
	return true
}

// inField reports whether the person is in a field or a dropdown: when
// in none yet, the element with the keyboard focus is entered when it is
// one, as one Tab reached, with nothing typed into it.
func (d *Driver) inField(ctx context.Context, c Capturer, rec *recording) bool {
	rec.mu.Lock()
	e, noField := rec.field, rec.noField
	rec.mu.Unlock()
	if e == nil && !noField {
		x, y, w, chain, err := d.focusedAt(ctx, c)
		rec.focusIn(x, y, w, chain, err, false)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.field != nil
}

// follow reads field e again keyTaken after each key typed into it, until
// a read has begun that long after the last key, or the person has left
// it, or it can no longer be read there, keeping the last value read.
func (d *Driver) follow(ctx context.Context, c Capturer, rec *recording, e *entered) {
	// It ends under the lock, so a key typed as it ends finds it ended and
	// starts another.
	end := func() {
		if e.following != nil {
			close(e.following)
			e.following = nil
		}
	}
	defer func() {
		rec.mu.Lock()
		end()
		rec.mu.Unlock()
	}()
	defer lost("a read of a field typed into")
	for read := true; ; {
		rec.mu.Lock()
		if !read || e.held() || rec.field != e || ctx.Err() != nil {
			end()
			rec.mu.Unlock()
			return
		}
		wait := time.Until(e.keyAt.Add(keyTaken))
		rec.mu.Unlock()
		select {
		case <-ctx.Done():
			continue
		case <-time.After(wait):
		}
		began := time.Now()
		var value string
		if value, read = d.valueAt(ctx, c, e); read {
			rec.mu.Lock()
			e.last, e.lastAt = value, began
			rec.mu.Unlock()
		}
	}
}

// held reports whether the last read of field e while it was typed into
// began keyTaken after the last key, so it holds every key typed.
func (e *entered) held() bool {
	return !e.lastAt.IsZero() && !e.lastAt.Before(e.keyAt.Add(keyTaken))
}

// followed waits for the reads of field e while it was typed into to end.
func followed(ctx context.Context, rec *recording, e *entered) {
	rec.mu.Lock()
	following := e.following
	rec.mu.Unlock()
	if following == nil {
		return
	}
	select {
	case <-following:
	case <-ctx.Done():
	}
}

// focusIn enters the field the keyboard focus was read in, at x, y in
// window w, typed says as one a key was typed into; when the read failed,
// or found no field, the keys after it do not ask again until a press or
// a leave.
func (rec *recording) focusIn(x, y int, w Window, chain []*Element, err error, typed bool) {
	rec.mu.Lock()
	e := rec.field
	rec.mu.Unlock()
	if e != nil {
		return
	}
	if err != nil || len(chain) < 2 || !rec.enterAt(x, y, w, chain, false, typed) {
		rec.mu.Lock()
		rec.noField = true
		rec.mu.Unlock()
	}
}

// typingMods reports whether keys held with a key still type with it, or
// edit a field's text, rather than make a shortcut: Shift alone, as for a
// capital; Option on a Mac, which types an accent and deletes or moves by
// a word; Ctrl with Alt on Windows, which is how AltGr types "@" or "€"
// on many keyboards.
func typingMods(mods []string) bool {
	held := slices.DeleteFunc(slices.Clone(mods), func(m string) bool { return m == "shift" })
	switch {
	case len(held) == 0:
		return true
	case runtime.GOOS == "darwin":
		return slices.Equal(held, []string{"alt"})
	case runtime.GOOS == "windows":
		return slices.Equal(held, []string{"ctrl", "alt"})
	}
	return false
}

// typing reports whether a key, with only typingMods held, types into a
// field: a character, a space, or a deletion; not a move, as an arrow.
func typing(key string) bool {
	return utf8.RuneCountInString(key) == 1 || key == "space" || key == "backspace" || key == "delete"
}

// editKeys are the keys that, with Ctrl (Cmd on a Mac), edit the text of
// the field the person is in: select all, cut, undo and redo, and delete
// a word.
var editKeys = map[string]bool{"a": true, "x": true, "z": true, "y": true, "backspace": true, "delete": true}

// edits reports whether a key is a shortcut that edits a field's text, as
// Ctrl+A before typing over what it holds: no step, as the field's value
// once left says what it did. Shift may be held too, as Ctrl+Shift+Z
// redoes.
func edits(in Input) bool {
	mods := slices.DeleteFunc(slices.Clone(in.Mods), func(m string) bool { return m == "shift" })
	return editKeys[in.Key] && slices.Equal(mods, commandMods())
}

// changes reports whether an editing shortcut changes a field's text, as
// a cut or an undo does, not only what is selected in it, as select all
// does.
func changes(in Input) bool {
	return edits(in) && in.Key != "a"
}

// moveKeys are the keys that, with Ctrl (Cmd on a Mac), move the cursor in
// a field's text: by a word, or to its start or end.
var moveKeys = map[string]bool{"home": true, "end": true, "left": true, "right": true, "up": true, "down": true}

// moves reports whether a key moves the cursor in a field's text with
// Ctrl held, Shift too when it selects as it moves, as Ctrl+End before
// typing at a field's end.
func moves(in Input) bool {
	mods := slices.DeleteFunc(slices.Clone(in.Mods), func(m string) bool { return m == "shift" })
	return moveKeys[in.Key] && slices.Equal(mods, commandMods())
}

// copies reports whether a key is a copy: Ctrl+C, or Cmd+C on a Mac, and
// Ctrl+Insert.
func copies(in Input) bool {
	return in.Key == "c" && slices.Equal(in.Mods, commandMods()) || in.Key == "insert" && slices.Equal(in.Mods, []string{"ctrl"})
}

// copied captures a copy as what it was copied from, so a run moves each
// row's own value instead of the clipboard's: the field the person is in,
// with what it holds; else the field with the keyboard focus, as one Tab
// reached; or else the element at the last press, as a text selected by
// dragging over it, with what it shows. The clipboard is never read, and a
// password field's copy is no step, as its value never is; nor is a copy
// from the browser's own bar, which gives no step but its navigation.
func (d *Driver) copied(ctx context.Context, c Capturer, rec *recording) {
	rec.mu.Lock()
	e, x, y, pressed := rec.field, rec.pressX, rec.pressY, rec.pressed
	rec.mu.Unlock()
	if e != nil {
		if !e.secret && !e.bar {
			rec.add(protocol.Captured{Kind: protocol.CapturedCopy, Target: e.target, Matches: 1, Value: d.settled(ctx, c, rec, e), Page: e.page})
		}
		return
	}
	if _, _, w, chain, err := d.focusedAt(ctx, c); err == nil && len(chain) >= 2 && fieldRoles[chain[len(chain)-1].Role] {
		el := chain[len(chain)-1]
		if !slices.Contains(el.States, "protected") && !browserOwn(w, chain) {
			rec.add(protocol.Captured{Kind: protocol.CapturedCopy, Target: targetOf(w, chain), Matches: 1, Value: el.Value, Page: pageOf(w, chain)})
		}
		return
	}
	if !pressed {
		return
	}
	w, chain, err := d.pointAt(ctx, c, x, y)
	if err != nil || len(chain) < 2 || coarse(w, chain) || browserOwn(w, chain) {
		return
	}
	el := chain[len(chain)-1]
	value := el.Value
	if value == "" && !fieldRoles[el.Role] {
		value = el.Name // a text's or a cell's own words are its name
	}
	t := targetOf(w, chain)
	s := d.look(ctx, w, t, &[2]int{x, y})
	s.fill(&t)
	rec.add(protocol.Captured{Kind: protocol.CapturedCopy, Target: t, Matches: s.n, RowCounts: s.counts, Value: value, Page: pageOf(w, chain), Evidence: s.evidence(nil)})
}

// pastes reports whether a key is a paste: Ctrl+V, or Cmd+V on a Mac, and
// Shift+Insert.
func pastes(in Input) bool {
	return in.Key == "v" && slices.Equal(in.Mods, commandMods()) || in.Key == "insert" && slices.Equal(in.Mods, []string{"shift"})
}

// leave captures the field or dropdown the person is in, as they leave it:
// a set of what a field holds now, when it changed, or the option a
// dropdown shows now; a password field is set with no value, as it is
// never read. It returns the target of what was left, or nil.
func (d *Driver) leave(ctx context.Context, c Capturer, rec *recording) *protocol.Target {
	rec.mu.Lock()
	e := rec.field
	rec.field, rec.noField = nil, false
	var picks []protocol.Captured
	if e != nil {
		picks = e.picks
	}
	rec.mu.Unlock()
	if e == nil {
		return nil
	}
	// The reads made while it was typed into end first, as what is kept of
	// it below changes its target.
	followed(ctx, rec, e)
	if e.bar {
		return nil // the browser's own bar: its text is no step, its Enter at most a navigation
	}
	value := e.value
	if !e.secret {
		value = d.settled(ctx, c, rec, e)
	}
	// left reads the field's window once it is left, for what is kept of
	// it: the other ways to find the field, what is around it, and the
	// change of its value, never a password's.
	left := func(changed bool) *protocol.Evidence {
		s := d.look(ctx, e.w, e.target, &[2]int{e.x, e.y})
		s.fill(&e.target)
		if !changed || value == e.value {
			return s.evidence(nil)
		}
		head := cmp.Or(s.head, strings.TrimSpace(e.target.Role+" "+strconv.Quote(e.target.Name)))
		return s.evidence([]string{fmt.Sprintf("~ %s: %s → %s", head, clip(e.value, lineWidth), clip(value, lineWidth))})
	}
	switch {
	case e.secret:
		ev := left(false)
		rec.add(protocol.Captured{Kind: protocol.CapturedSet, Target: e.target, Matches: 1, Protected: true, Page: e.page, Evidence: ev})
	case e.target.Role == "combobox" && slices.ContainsFunc(picks, func(p protocol.Captured) bool { return optionRoles[p.Target.Role] }):
		// A suggestion picked from what the box showed as it was typed
		// into: the choice of that suggestion, whatever the box shows now.
		option := ""
		for _, p := range picks {
			if optionRoles[p.Target.Role] {
				option = p.Target.Name // the last one picked
			}
		}
		ev := left(true)
		rec.add(protocol.Captured{Kind: protocol.CapturedChoose, Target: e.target, Matches: 1, Value: option, Page: e.page, Evidence: ev})
	case len(picks) > 0 && (value == e.value || value == ""):
		// The presses in what the field opened set no value in it, as a
		// calendar's next month, or one cleared once it was chosen:
		// they are the steps.
		for _, p := range picks {
			rec.add(p)
		}
	case value == e.value && !e.typed:
	case e.choice:
		ev := left(true)
		rec.add(protocol.Captured{Kind: protocol.CapturedChoose, Target: e.target, Matches: 1, Value: value, Page: e.page, Evidence: ev})
	default:
		ev := left(true)
		rec.add(protocol.Captured{Kind: protocol.CapturedSet, Target: e.target, Matches: 1, Value: value, Page: e.page, Evidence: ev})
	}
	return &e.target
}

// settled is the value of the field or dropdown e now, read until two
// reads a pause apart agree: the key that left it can come before the app
// has taken the keys typed just before, as a paste or quick typing does.
// A field whose middle something else covers, as a list of saved entries
// opened over it, is read from its window's tree instead.
//
// A field no longer there, as one whose window the key that left it
// closed, holds what was last read while the person typed into it, when
// that read came after the last key; else, never typed into, what it held
// when entered. A field typed into and never read since the last key
// holds "": what it held when entered is stale, and a Save As dialog's old
// name kept would save over the old file.
func (d *Driver) settled(ctx context.Context, c Capturer, rec *recording, e *entered) string {
	value, ok := d.valueAt(ctx, c, e)
	if !ok {
		// Covered or gone: its window's tree, read once, as a whole read
		// takes far longer than one at a point.
		if value, ok := d.valueIn(ctx, e.w, e.target); ok {
			return value
		}
		followed(ctx, rec, e)
		rec.mu.Lock()
		defer rec.mu.Unlock()
		switch {
		case !e.typed || e.choice:
			return e.value
		case e.held():
			return e.last
		}
		// Said on stderr, which Comm Head logs.
		fmt.Fprintf(os.Stderr, "desktop-driver: recording: %s %q was gone when left, and not read since the last key typed: its value is not kept\n", e.target.Role, e.target.Name)
		return ""
	}
	for range settleReads {
		select {
		case <-ctx.Done():
			return value
		case <-time.After(settlePause):
		}
		again, ok := d.valueAt(ctx, c, e)
		if !ok || again == value {
			return value
		}
		value = again
	}
	return value
}

// valueAt reads what field e holds at its place, and whether what is
// there is still e, by its role and name.
func (d *Driver) valueAt(ctx context.Context, c Capturer, e *entered) (string, bool) {
	_, chain, err := d.pointAt(ctx, c, e.x, e.y)
	if err != nil || len(chain) == 0 {
		return "", false
	}
	now := chain[len(chain)-1]
	return now.Value, now.Name == e.target.Name && now.Role == e.target.Role
}

// popupRoles are the roles of what a press on a field may open beside
// it: a list, a menu, a dialog, a calendar's grid.
var popupRoles = map[string]bool{"listbox": true, "menu": true, "dialog": true, "alertdialog": true, "grid": true, "tree": true}

// openerRoles are the roles of a field that opens a list or a calendar
// on a press, as a box that suggests as it is typed into, or a date.
var openerRoles = map[string]bool{"combobox": true, "date": true, "datepicker": true, "time": true}

// pickerWords in a field's id or class say it opens a calendar, as a
// page's date picker names its field.
var pickerWords = []string{"datepicker", "date-picker", "calendar", "flatpickr", "pikaday"}

// mightOpenWords in a field's name, id or class say a press on it may
// open a calendar or a list of suggestions, which is then looked for; a
// field with none of them is only entered, at once.
var mightOpenWords = []string{"date", "time", "birth", "calendar", "pick", "search", "suggest", "complete", "select"}

// opensWithin is how long after a press on a field what it opens has to
// show, for the press to count as opening it.
const opensWithin = 500 * time.Millisecond

// opens reports whether a press on the field at the end of chain, in
// window w, opens something: the field says so, by its role, a state
// saying its list is expanded or collapsed, or an id or class of a date
// picker's; or it might, by its role (a search box) or a word in its
// name, id or class, and within opensWithin a list, a menu, a dialog or
// a calendar shows next to it, in its window, that was not there before.
// A window of its app opening elsewhere, as an autofill popup, does not
// count.
func (d *Driver) opens(ctx context.Context, w Window, chain []*Element) bool {
	el := chain[len(chain)-1]
	words := strings.ToLower(el.ID + " " + el.Class)
	if openerRoles[el.Role] || slices.Contains(el.States, "expanded") || slices.Contains(el.States, "collapsed") ||
		slices.ContainsFunc(pickerWords, func(p string) bool { return strings.Contains(words, p) }) {
		return true
	}
	words = strings.ToLower(el.Name + " " + words)
	if el.Role != "searchbox" && !slices.ContainsFunc(mightOpenWords, func(m string) bool { return strings.Contains(words, m) }) {
		return false
	}
	t := targetOf(w, chain)
	before := d.popupKeys(ctx, w, t)
	select {
	case <-ctx.Done():
		return false
	case <-time.After(opensWithin):
	}
	return slices.ContainsFunc(d.popupKeys(ctx, w, t), func(k string) bool { return !slices.Contains(before, k) })
}

// popupKeys names each list, menu, dialog and calendar next to the one
// element target t names in window w, as popupsBeside finds them, by its
// role, name and place, so two reads can be compared.
func (d *Driver) popupKeys(ctx context.Context, w Window, t protocol.Target) []string {
	var keys []string
	d.popupsBeside(ctx, w, t, func(popups []*Element) {
		for _, p := range popups {
			r, _ := d.bounds(ctx, p.Ref)
			keys = append(keys, fmt.Sprintf("%s %q %v", p.Role, p.Name, r))
		}
	})
	return keys
}

// selectedBeside is the name of the option selected in a list beside the
// one element target t names, as a box's suggestions mark the one Enter
// takes; "" for none.
func (d *Driver) selectedBeside(ctx context.Context, w Window, t protocol.Target) string {
	name := ""
	d.popupsBeside(ctx, w, t, func(popups []*Element) {
		for _, p := range popups {
			each(p, func(e *Element, _ []*Element) {
				if name == "" && optionRoles[e.Role] && slices.Contains(e.States, "selected") {
					name = strings.TrimSpace(e.Name)
				}
			})
		}
	})
	return name
}

// besideReach is how far from a field the list or calendar it opens
// starts: right under it, or right over it.
const besideReach = 40

// popupsBeside reads window w and gives use, while the read is held, the
// lists, menus, dialogs and calendars beside the one element target t
// names: as wide as it in part, starting within besideReach below it or
// ending within besideReach above it, and not around it. use is not
// called when there are none.
func (d *Driver) popupsBeside(ctx context.Context, w Window, t protocol.Target, use func(popups []*Element)) {
	root, err := d.tree(ctx, w)
	if err != nil {
		return
	}
	defer d.release(root, nil, nil)
	field := onlyIn(root, t)
	if field == nil {
		return
	}
	at, err := d.bounds(ctx, field.Ref)
	if err != nil || at.W <= 0 {
		return
	}
	var around, popups []*Element
	each(root, func(e *Element, up []*Element) {
		if e == field {
			around = up
		}
		if popupRoles[e.Role] {
			popups = append(popups, e)
		}
	})
	popups = slices.DeleteFunc(popups, func(p *Element) bool {
		if slices.Contains(around, p) {
			return true
		}
		r, err := d.bounds(ctx, p.Ref)
		if err != nil || r.W <= 0 || r.X >= at.X+at.W || r.X+r.W <= at.X {
			return true
		}
		below := r.Y >= at.Y+at.H && r.Y < at.Y+at.H+besideReach
		above := r.Y+r.H <= at.Y && r.Y+r.H > at.Y-besideReach
		return !below && !above
	})
	if len(popups) > 0 {
		use(popups)
	}
}

// onOpener reports whether a press, whose read gave chain in window w, is
// on the field the person is in, which a press opened something with.
func (rec *recording) onOpener(w Window, chain []*Element) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	e := rec.field
	return e != nil && e.opens && w.ID == e.w.ID && len(chain) > 0 && names(e.target, chain[len(chain)-1])
}

// inOpened reports whether a press, whose read gave chain in window w, is
// in what the field the person is in opened: in another window of its
// app, as a list drawn in a popup window, or in a list, menu, dialog or
// calendar the field is not inside.
func (rec *recording) inOpened(w Window, chain []*Element) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	e := rec.field
	if e == nil || !e.opens || w.App != e.target.App || len(chain) < 2 {
		return false
	}
	if w.ID != e.w.ID {
		return true
	}
	return slices.ContainsFunc(chain[1:], func(a *Element) bool {
		return popupRoles[a.Role] && !slices.ContainsFunc(e.target.In, func(in protocol.Container) bool { return in.Role == a.Role && in.Name == a.Name })
	})
}

// toggled reports whether a press, whose read gave chain in window w, is
// on the dropdown the person is in, and then turns whether its list is
// open: a second press closes the list the first opened, which an app
// that never says its list is open, as Java, does not tell.
func (rec *recording) toggled(w Window, chain []*Element) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	e := rec.field
	if e == nil || !e.choice || w.ID != e.w.ID {
		return false
	}
	on := slices.ContainsFunc(chain, func(el *Element) bool { return names(e.target, el) })
	if on {
		e.opened = !e.opened
	}
	return on
}

// inList reports whether a press on el at x, y, in window w, is a choice
// in the list of the dropdown the person opened: an option, anything in
// another window of the dropdown's app, as Edge and GTK draw the list in a
// popup window of its own, or, while a press keeps it open, anything
// where its list lies, as Java draws the list in the window over what is
// beneath and does not say so.
func (rec *recording) inList(w Window, el *Element, x, y int) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	e := rec.field
	if e == nil || !e.choice || w.App != e.target.App {
		return false
	}
	return w.ID != e.w.ID || optionRoles[el.Role] || e.opened && inReach(e.box, e.above, x, y)
}

// listReach is how far from its dropdown a list a press opened reaches,
// as an app that draws it in the dropdown's own window does not say; a
// dropdown with less room than this below it may open its list above.
const listReach = 300

// inReach reports whether x, y is where the list of a dropdown at box
// lies: as wide as it, within listReach below it, or above it too when
// the list may open there.
func inReach(box Rect, above bool, x, y int) bool {
	if box.W <= 0 || x < box.X || x >= box.X+box.W {
		return false
	}
	below := y >= box.Y+box.H && y < box.Y+box.H+listReach
	return below || above && y < box.Y && y >= box.Y-listReach
}

// restedAt is what was under the pointer where it came to rest, when a
// press at x, y is there, within a couple of pixels, and soon enough;
// a nil chain otherwise.
func (rec *recording) restedAt(x, y int) (Window, []*Element, error) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	r := rec.rested
	if r == nil || abs(r.x-x) > 2 || abs(r.y-y) > 2 || time.Since(r.at) > restKept {
		return Window{}, nil, nil
	}
	return r.w, r.chain, nil
}

// abs is the size of n.
func abs(n int) int {
	return max(n, -n)
}

// listOpen reports whether the dropdown the person opened still shows
// expanded: a press then is a choice in its list, wherever the system
// places it, as Edge draws a list where Windows sees nothing and reads a
// press there as the page under it.
func (d *Driver) listOpen(ctx context.Context, c Capturer, rec *recording) bool {
	rec.mu.Lock()
	e := rec.field
	rec.mu.Unlock()
	if e == nil || !e.choice {
		return false
	}
	_, chain, err := c.ElementAt(ctx, e.x, e.y)
	if err != nil || len(chain) == 0 {
		return false
	}
	now := chain[len(chain)-1]
	return now.Role == e.target.Role && now.Name == e.target.Name && slices.Contains(now.States, "expanded")
}

// enter notes the field or dropdown the person pressed into.
func (rec *recording) enter(e *entered) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.field = e
}

// add keeps one captured action, numbered from 1, and wakes a reader
// waiting for more. An action in the launcher, or a key that opens it,
// says so, as the recording turns what starts an app into its opening.
func (rec *recording) add(c protocol.Captured) {
	rec.addThen(c, nil)
}

// addThen keeps captured action c as add does and, when changes is given,
// has it read, off the path the person's inputs are taken on, what the
// action changed: until it answers, a reader is given the actions before
// this one alone, and then this one with those changes in its evidence.
func (rec *recording) addThen(c protocol.Captured, changes func() []string) {
	if launcher(Window{App: c.Target.App, Title: c.Target.Window}) || c.Kind == protocol.CapturedPress && launchKey(c.Value) {
		c.Launcher = true
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	c.Seq = int64(len(rec.captured) + 1)
	c.At = time.Now().UTC()
	rec.captured = append(rec.captured, c)
	if changes == nil {
		rec.wake()
		return
	}
	if rec.settling == nil {
		rec.settling = map[int64]bool{}
	}
	rec.settling[c.Seq] = true
	go func() {
		var changed []string
		func() {
			defer lost("what a click changed")
			changed = changes()
		}()
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if kept := &rec.captured[c.Seq-1]; len(changed) > 0 {
			around := ""
			if kept.Evidence != nil {
				around = kept.Evidence.Around
			}
			kept.Evidence = &protocol.Evidence{Around: around, Changes: changed}
		}
		delete(rec.settling, c.Seq)
		rec.wake()
	}()
}

// settled is how many captured actions a reader may be given: those
// before the first whose changes are still being read. mu is held.
func (rec *recording) settled() int {
	for i, c := range rec.captured {
		if rec.settling[c.Seq] {
			return i
		}
	}
	return len(rec.captured)
}

// wake wakes a reader waiting for more: an action captured, or the
// capture ended. mu is held.
func (rec *recording) wake() {
	close(rec.more)
	rec.more = make(chan struct{})
}
