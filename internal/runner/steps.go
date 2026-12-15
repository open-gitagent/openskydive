// How each kind of step becomes calls to the driver: the reads that find
// its target and judge its checks, tried again while the screen settles,
// then its one action, then its after checks.

package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/open-gitagent/openskydive/internal/workflows"
)

// leaf plays a step that acts or reads. Parse lets a step have exactly one
// block, so a step that is none of the others is a wait_for.
func (p *player) leaf(ctx context.Context, s *workflows.Step, v *scope) error {
	switch {
	case s.Open != nil:
		return p.open(ctx, s.Open, v)
	case s.Find != nil:
		return p.find(ctx, s.Find, v)
	case s.Set != nil:
		return p.set(ctx, s, v)
	case s.Click != nil:
		return p.click(ctx, s, v)
	case s.Press != nil:
		return p.press(ctx, s, v)
	case s.Hover != nil:
		return p.hover(ctx, s, v)
	case s.Excel != nil:
		return p.excel(ctx, s, v)
	}
	return p.waitFor(ctx, s, v)
}

// hover points the pointer at its element and leaves it there
// (hover_element), as a person rests it on a menu or a card to make what
// is pressed next show; the next step then waits for that as for any.
func (p *player) hover(ctx context.Context, s *workflows.Step, v *scope) error {
	t, err := v.target(*s.Hover)
	if err != nil {
		return err
	}
	var at spot
	err = p.look(ctx, func(ws []window) (err error) {
		at, err = p.locate(ctx, ws, t)
		var m *miss
		if errors.As(err, &m) && m.lost {
			// The words a card is named by show in a read as the card
			// alone: the pointer rests on the card.
			if card, ok := ownCard(t); ok {
				at, err = p.locate(ctx, ws, card)
			}
		}
		if err == nil && at.el.Token == "" {
			err = fmt.Errorf("%s is nothing the pointer can rest on", describe(at))
		}
		return err
	})
	if err != nil {
		return err
	}
	p.found = at.by
	return p.act(ctx, at.win, "hover_element", map[string]any{"element_token": at.el.Token})
}

// open starts an app, or brings its window up, by its name or its launch
// path, with any URLs it should open. In a row's restart, a browser's
// pages load into the window this open made before, while it is listed:
// the driver loads them there when the browser's extension answers for
// it, and else opens a window as ever.
func (p *player) open(ctx context.Context, o *workflows.Open, v *scope) error {
	args := map[string]any{}
	for key, text := range map[string]string{"name": o.App, "launch_path": o.Path} {
		if text == "" {
			continue
		}
		filled, err := v.values.Fill(text)
		if err != nil {
			return err
		}
		args[key] = filled
	}
	if len(o.URLs) > 0 {
		urls := make([]string, len(o.URLs))
		for i, u := range o.URLs {
			filled, err := v.values.Fill(u)
			if err != nil {
				return err
			}
			urls[i] = filled
		}
		args["urls"] = urls
	}
	if p.before == nil {
		// The windows open before the session, listed before it acts; a
		// list that fails only leaves no window preferred.
		p.windows(ctx)
	}
	if id := p.windowOf[o]; p.restarting && id != 0 && len(o.URLs) > 0 {
		if ws, err := p.windows(ctx); err == nil && slices.ContainsFunc(ws, func(w window) bool { return w.ID == id }) {
			args["window_id"] = id
		}
	}
	var opened struct {
		Window int64 `json:"window_id"`
	}
	if err := p.actInto(ctx, window{}, "open_app", args, &opened); err != nil {
		return err
	}
	p.lastWindow = opened.Window
	if opened.Window != 0 && !p.before[opened.Window] {
		if p.windowOf == nil {
			p.windowOf = map[*workflows.Open]int64{}
		}
		p.windowOf[o] = opened.Window
	}
	if opened.Window == 0 || len(o.URLs) == 0 {
		return nil
	}
	// A browser's new window is titled "Untitled", "New tab" or the
	// address it loads until its page has loaded, and a step looking for
	// the page by its title would take another window alike meanwhile. It
	// has loaded once its title, or a tab's, holds what the next step
	// looks for; with nothing to look for, once its title is no
	// placeholder.
	//
	// A page that never loads, as a site that is down ("192.168.64.1",
	// the browser's error page), fails the open: a window alike from
	// before the session would otherwise be played in.
	want := ""
	if p.next != "" {
		want, _ = v.values.Fill(p.next)
	}
	own := !p.before[opened.Window]
	shows := "nothing: it is not on the screen"
	err := p.until(ctx, p.load, func(ws []window) error {
		i := slices.IndexFunc(ws, func(w window) bool { return w.ID == opened.Window })
		if i < 0 {
			return &miss{why: "the window opened is not listed yet"}
		}
		if own {
			if p.made == nil {
				p.made = map[string]bool{}
			}
			p.made[ws[i].App] = true
		}
		shows = strconv.Quote(ws[i].Title)
		switch {
		case want != "" && p.titled(ws[i], want):
			return nil
		case want == "" && loaded(ws[i]):
			return nil
		}
		return &miss{why: "the page opened is still loading"}
	})
	switch {
	case err == nil || ctx.Err() != nil:
		return ctx.Err()
	case want != "":
		return fmt.Errorf("the window it opened shows %s, not %q, after %s", shows, want, p.load)
	}
	return fmt.Errorf("the window it opened shows %s, not a page that has loaded, after %s", shows, p.load)
}

// titled reports whether window w, or one of its tabs, is titled with the
// window text want, as a result shows it.
func (p *player) titled(w window, want string) bool {
	want = p.d.Scrub(want)
	return holds(w.Title, want) || slices.ContainsFunc(w.Tabs, func(t tab) bool { return holds(t.Title, want) })
}

// blankTitles start the title of a browser window or tab whose page has
// not loaded yet.
var blankTitles = []string{"untitled", "new tab", "about:blank", "loading"}

// loaded reports whether window w shows a page that has loaded: its title,
// or its tab in front's, no longer blank, and that tab's address not the
// browser's blank page.
func loaded(w window) bool {
	title := w.Title
	for _, t := range w.Tabs {
		if t.Active {
			title = t.Title
			if a := fold(t.Address); a == "" || a == "about:blank" || strings.HasSuffix(a, "://newtab/") || strings.HasSuffix(a, "://newtab") {
				return false
			}
		}
	}
	title = fold(title)
	// A browser titles a tab with the address it loads until the page
	// names itself: "demoqa.com/automation-practice-form".
	address := !strings.Contains(title, " ") && strings.ContainsAny(title, "./")
	return title != "" && !address && !slices.ContainsFunc(blankTitles, func(b string) bool { return strings.HasPrefix(title, b) })
}

// find finds an element and, when the step says so, keeps its value under
// the step's capture name, as the read shows it: a value the guard holds
// is kept as its reference, which the guard swaps back when it is typed.
func (p *player) find(ctx context.Context, f *workflows.Find, v *scope) error {
	t, err := v.target(f.Target)
	if err != nil {
		return err
	}
	var at spot
	err = p.look(ctx, func(ws []window) (err error) {
		at, err = p.locate(ctx, ws, t)
		return err
	})
	p.found = at.by
	if err == nil && f.Capture != "" {
		v.values.Captured[f.Capture] = shown(at.el)
	}
	return err
}

// shown is what an element shows: a field's value, or a text's or a
// cell's own words, which it gives as its name.
func shown(el *item) string {
	if el.Value != "" || fieldRoles[el.Role] {
		return el.Value
	}
	return el.Name
}

// set puts a value in a field: through accessibility (fill_field), as
// keystrokes (type_keys) over its text or at its end, or as a whole path
// in an Open or Save dialog (fill_file_path), which may send a file at
// once and so may have after checks. Set by value, the field is read back and the value put another
// way until it holds (put).
func (p *player) set(ctx context.Context, s *workflows.Step, v *scope) error {
	st := s.Set
	t, err := v.target(st.Target)
	if err != nil {
		return err
	}
	value, err := v.values.Fill(st.Value)
	if err != nil {
		return err
	}
	var at spot
	err = p.look(ctx, func(ws []window) (err error) {
		if st.By == workflows.ByPath && t.Role == "" && t.Name == "" {
			at, err = p.pathField(ctx, ws, t)
		} else {
			at, err = p.actionable(ctx, ws, t)
		}
		return err
	})
	if err != nil {
		return err
	}
	p.found = at.by
	switch st.By {
	case workflows.ByKeys:
		// Over the field's text, as a set puts its value in place of
		// what the field held: a page that reacts to each key sees each.
		if field(*at.el) {
			err = p.selectAll(ctx, &at)
		}
		if err == nil {
			err = p.actOn(ctx, &at, "type_keys", map[string]any{"text": value})
		}
	case workflows.ByEnd:
		// Into the field as it is: its page's reader puts the caret at the
		// end of its text when the field has not the focus already, and
		// where the step before left it when it has, after a key that
		// bolds what comes next.
		err = p.actOn(ctx, &at, "type_keys", map[string]any{"text": value})
	case workflows.ByPath:
		err = p.act(ctx, at.win, "fill_file_path", map[string]any{"element_token": at.el.Token, "path": value})
	default:
		value = timeAsShown(value, at.el.Value)
		err = p.put(ctx, at, t, value, p.openedBy != nil && sameElement(p.openedBy.Click.Target, st.Target))
	}
	var te *toolError
	switch {
	case errors.As(err, &te) && te.notHeld:
		return &untaken{te.Error()}
	case err != nil:
		return err
	}
	return p.after(ctx, s, st.Target, v)
}

// ownCard is, for a target that is the words its innermost container is
// named by, as a card's name inside the card, that container as a target
// of its own; ok is false for any other.
func ownCard(t workflows.Target) (workflows.Target, bool) {
	if len(t.In) == 0 || t.Name == "" {
		return t, false
	}
	inner := t.In[len(t.In)-1]
	if !sameName(inner.Name, t.Name) {
		return t, false
	}
	return workflows.Target{Window: t.Window, App: t.App, In: t.In[:len(t.In)-1], Role: inner.Role, Name: inner.Name}, true
}

// optionRoles are the roles of the options a list of suggestions shows.
var optionRoles = map[string]bool{"option": true, "listitem": true, "menuitem": true}

// put puts value in the field at, which target t names, by value, and
// reads the field back after each way of putting it, as an app may take
// one way and not another:
//
// It is set through accessibility (fill_field). A field that then reads
// otherwise is typed into, over its text, once. When a list of options
// then shows, the option that is the value, or the one option that starts
// with it, is chosen. A field that still reads otherwise is a set that
// did not take, which the agent may get in another way.
//
// A type-ahead (an editable combo box) is typed into even when it holds
// the text set, unless its list shows already: only typing opens its
// list, and set as text it would show the text with no option chosen. A
// date as a native date input holds it (2026-11-23) is never typed, as
// typing garbles such an input; a calendar a typed date leaves open is
// closed with Escape. A password field's value is never read, so its set
// is taken as it is.
func (p *player) put(ctx context.Context, at spot, t workflows.Target, value string, opened bool) error {
	if boxRoles[at.el.Role] {
		return p.tick(ctx, at, t, value)
	}
	if at.el.Role == "slider" {
		return p.slide(ctx, at, t, value)
	}
	if at.el.Role == "group" {
		if parts := p.sections(ctx, at, t); len(parts) > 1 {
			return p.typeSections(ctx, at, t, value, parts)
		}
	}
	// A box recorded as a combo box is one still, though its page makes
	// it one only once it is entered, as a search box with suggestions.
	typeAhead := (at.el.Role == "combobox" || t.Role == "combobox") && slices.Contains(at.el.States, "editable")
	err := p.actOn(ctx, &at, "fill_field", map[string]any{"value": value})
	var te *toolError
	if err != nil && !errors.As(err, &te) {
		return err
	}
	if slices.Contains(at.el.States, "protected") {
		return err
	}
	held, reads := err == nil, ""
	if held {
		held, reads = p.holds(ctx, at, t, value)
	}
	switch {
	case held && !typeAhead:
		return p.closeAfter(ctx, at, t, value, opened)
	case typeAhead:
		if chose, err := p.choose(ctx, at, value, false); chose || err != nil {
			return err
		}
	}
	if _, iso := time.Parse("2006-01-02", strings.TrimSpace(value)); iso == nil || value == "" {
		if held {
			return nil
		}
		return p.notTaken(at, value, reads, err)
	}
	if err := p.selectAll(ctx, &at); err != nil {
		return err
	}
	if err := p.actOn(ctx, &at, "type_keys", map[string]any{"text": value}); err != nil {
		return err
	}
	if err := p.closeAfter(ctx, at, t, value, opened); err != nil {
		return err
	}
	if chose, err := p.choose(ctx, at, value, typeAhead); chose || err != nil {
		return err
	}
	if held, reads = p.holds(ctx, at, t, value); held {
		return nil
	}
	return p.trimmed(at, value, reads)
}

// closeAfter closes what a set into the field at, which target t finds,
// may have left open over what the next step acts on: when the step just
// before clicked this very field (opened), as one whose press opens a
// calendar, or when the field reads expanded after the set, it sends
// Escape to the field, whether or not a read shows what is open, as a
// page's calendar may not show in a read; and when Escape changed the
// value, puts it again, once. Otherwise it closes a calendar a read shows
// (closeCalendar).
func (p *player) closeAfter(ctx context.Context, at spot, t workflows.Target, value string, opened bool) error {
	again, err := p.locateIn(ctx, at.win, t)
	expanded := err == nil && again.el != nil && slices.Contains(again.el.States, "expanded")
	if !opened && !expanded {
		return p.closeCalendar(ctx, at, value)
	}
	if err := p.act(ctx, at.win, "send_key", map[string]any{"element_token": at.el.Token, "key": "escape"}); err != nil {
		return err
	}
	if held, _ := p.holds(ctx, at, t, value); held {
		return nil
	}
	err = p.act(ctx, at.win, "fill_field", map[string]any{"element_token": at.el.Token, "value": value})
	var te *toolError
	if err != nil && !errors.As(err, &te) {
		return err
	}
	if held, reads := p.holds(ctx, at, t, value); !held {
		return p.notTaken(at, value, reads, nil)
	}
	return nil
}

// sameElement reports whether two targets name one element: the same
// window, app, role, name and id, as a click and the set after it on the
// field it opened.
func sameElement(a, b workflows.Target) bool {
	return a.Window == b.Window && a.App == b.App && a.Role == b.Role && a.Name == b.Name && a.ID == b.ID &&
		(a.Name != "" || a.ID != "" || a.Label == b.Label)
}

// closeCalendar closes, with Escape in the field at, a calendar open
// once a date has been put in it, as the press before the set opened it
// or the typing did: left open, it lies over what the next step acts on.
// A value that is no date reads nothing and closes nothing.
func (p *player) closeCalendar(ctx context.Context, at spot, value string) error {
	if !looksLikeDate(value) {
		return nil
	}
	r, err := p.read(ctx, at.win, "")
	if err != nil || !calendarOpen(r.Items) {
		return nil
	}
	return p.act(ctx, at.win, "send_key", map[string]any{"element_token": at.el.Token, "key": "escape"})
}

// maxSlides is the most arrow keys a slider is moved by, one at a time.
const maxSlides = 200

// slide puts value in the slider at: through accessibility, read back;
// a slider that does not take it there is moved by its arrow keys, a key
// at a time, from the value it shows to the one wanted, each move read
// back, never by a click, whose place on the bar no step can know. A
// slider whose keys do not move it, or move it past the value, is a set
// that did not take.
func (p *player) slide(ctx context.Context, at spot, t workflows.Target, value string) error {
	err := p.act(ctx, at.win, "fill_field", map[string]any{"element_token": at.el.Token, "value": value})
	var te *toolError
	if err != nil && !errors.As(err, &te) {
		return err
	}
	held, reads := p.holds(ctx, at, t, value)
	if held {
		return nil
	}
	want, ok := number(value)
	if !ok {
		return p.notTaken(at, value, reads, nil)
	}
	for range maxSlides {
		now, ok := number(reads)
		if !ok {
			break
		}
		key := "right"
		if now > want {
			key = "left"
		}
		if err := p.act(ctx, at.win, "send_key", map[string]any{"element_token": at.el.Token, "key": key}); err != nil {
			return err
		}
		if held, reads = p.holds(ctx, at, t, value); held {
			return nil
		}
		next, ok := number(reads)
		if !ok || next == now || (now < want) != (next < want) && next != want {
			break // it did not move, or went past the value
		}
	}
	return p.notTaken(at, value, reads, nil)
}

// sections are the spin buttons in the group at, which target t names,
// in order, that can be typed in: the sections of a field drawn as
// several, as a design system's date picker draws month, day and year.
// None when the group holds fewer than two, or a whole read of its window
// does not find it.
func (p *player) sections(ctx context.Context, at spot, t workflows.Target) []*item {
	r, err := p.read(ctx, at.win, "")
	if err != nil {
		return nil
	}
	group, err := pick(r, p.scrubbed(t), at.win)
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(r.Items, func(it item) bool { return it.Token == group.Token })
	var parts []*item
	for j := i + 1; j < len(r.Items) && r.Items[j].Depth > r.Items[i].Depth; j++ {
		if it := &r.Items[j]; it.Role == "spinbutton" && it.Token != "" {
			parts = append(parts, it)
		}
	}
	return parts
}

// typeSections puts value in a field of sections (parts, the group at's
// spin buttons): its parts, split at what is neither a letter nor a
// digit ("02/03/2001" is 02, 03 and 2001), each typed in its own section,
// in order, as a person types a date section by section; then the group
// is read back whole. A value with another number of parts than the
// field has sections is a set that did not take.
func (p *player) typeSections(ctx context.Context, at spot, t workflows.Target, value string, parts []*item) error {
	pieces := strings.FieldsFunc(value, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(pieces) != len(parts) {
		return &untaken{fmt.Sprintf("%s has %d sections, and %q has %d parts", describe(at), len(parts), value, len(pieces))}
	}
	for i, part := range parts {
		if err := p.act(ctx, at.win, "type_keys", map[string]any{"element_token": part.Token, "text": pieces[i]}); err != nil {
			return err
		}
	}
	if held, reads := p.holds(ctx, at, t, value); !held {
		return p.notTaken(at, value, reads, nil)
	}
	return nil
}

// number reads text as a number, spaces aside.
func number(text string) (float64, bool) {
	n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	return n, err == nil
}

// boxRoles are the roles of a box a set turns on or off.
var boxRoles = map[string]bool{"checkbox": true, "switch": true, "menuitemcheckbox": true}

// boxReads is how many times a box is read again after a click before
// the step decides it did not turn: a browser's accessibility may show its
// state a moment late. They are a quarter of the pause between two reads
// apart, a second in all.
const boxReads = 4

// tick makes the box at ticked, for the value "checked", or not ticked,
// for "unchecked". It clicks it only when it is not so already, as a box
// an earlier row or run left ticked must not be turned back, and reads it
// again after, a few times. A box the click did not turn, as a hidden
// input a styled label lies over, is clicked through its label, once;
// one still unturned is pressed by its page itself (click_element by
// "page"), once, never the pointer: a second click at the box would turn
// it back.
// Any other value is refused.
func (p *player) tick(ctx context.Context, at spot, t workflows.Target, value string) error {
	want := value == "checked"
	if !want && value != "unchecked" {
		return fmt.Errorf("a box is set to checked or unchecked, not %q", value)
	}
	if slices.Contains(at.el.States, "checked") == want {
		return nil
	}
	if err := p.act(ctx, at.win, "click_element", map[string]any{"element_token": at.el.Token}); err != nil {
		return err
	}
	turned, label, err := p.turned(ctx, at, t, want)
	if turned || err != nil {
		return err
	}
	pressed, turned, err := p.via(ctx, at, t, want)
	if turned || err != nil {
		return err
	}
	if label != nil && label.Token != pressed {
		if err := p.act(ctx, at.win, "click_element", map[string]any{"element_token": label.Token}); err != nil {
			return err
		}
		if turned, _, err = p.turned(ctx, at, t, want); turned || err != nil {
			return err
		}
	}
	// Neither click turned it, as a hidden box under a styled label: its
	// page presses it itself, once, where the browser extension answers.
	again, err := p.locateIn(ctx, at.win, t)
	if err != nil || again.el == nil {
		return &untaken{fmt.Sprintf("%s is not %s after a click on it or on its label", describe(at), value)}
	}
	var refused *toolError
	if err := p.act(ctx, at.win, "click_element", map[string]any{"element_token": again.el.Token, "by": "page"}); errors.As(err, &refused) {
		return &untaken{fmt.Sprintf("%s is not %s after a click on it or on its label, and its page could not press it: %s", describe(at), value, refused.text)}
	} else if err != nil {
		return err
	}
	if turned, _, err = p.turned(ctx, at, t, want); turned || err != nil {
		return err
	}
	return &untaken{fmt.Sprintf("%s is not %s after a click on it, on its label, or by its page", describe(at), value)}
}

// via presses, once, the element the person pressed for the box at (its
// target t's via), as the label a styled form shows in place of a box it
// hides, and reads the box again after. It gives the token pressed, ""
// when t has no via or the via is not found, and whether the box then
// shows want.
func (p *player) via(ctx context.Context, at spot, t workflows.Target, want bool) (string, bool, error) {
	if t.Via == nil {
		return "", false, nil
	}
	by, err := p.locateIn(ctx, at.win, *t.Via)
	if err != nil || by.el == nil || by.el.Token == "" || by.el.Token == at.el.Token {
		return "", false, nil
	}
	if err := p.act(ctx, at.win, "click_element", map[string]any{"element_token": by.el.Token}); err != nil {
		return by.el.Token, false, err
	}
	turned, _, err := p.turned(ctx, at, t, want)
	return by.el.Token, turned, err
}

// turned reads the box at again, as target t finds it, up to boxReads
// times a little apart, and reports whether it shows want; with, when it
// does not, its label to press instead: an element of the box's window
// that reads as words (text, a label) named as the box is named or
// labelled, not the box itself. A box that cannot be read again is taken
// as turned: the click was sent once, and is not sent again.
func (p *player) turned(ctx context.Context, at spot, t workflows.Target, want bool) (bool, *item, error) {
	for i := range boxReads {
		if i > 0 {
			select {
			case <-ctx.Done():
				return false, nil, ctx.Err()
			case <-time.After(p.pause / 4):
			}
		}
		again, err := p.locateIn(ctx, at.win, t)
		if err != nil || again.el == nil {
			return true, nil, nil
		}
		if slices.Contains(again.el.States, "checked") == want {
			return true, nil, nil
		}
	}
	r, err := p.read(ctx, at.win, "")
	if err != nil {
		return false, nil, nil
	}
	name := cmp.Or(at.el.Name, at.el.Label)
	for i := range r.Items {
		it := &r.Items[i]
		if it.Token != "" && it.Token != at.el.Token && (textRoles[it.Role] || it.Role == "label") && name != "" && sameName(it.Name, name) {
			return false, it, nil
		}
	}
	return false, nil, nil
}

// notTaken is the error of a set the field at does not hold: the driver's
// own words when it said so (err), else what the field reads instead.
func (p *player) notTaken(at spot, value, reads string, err error) error {
	if err != nil {
		return &untaken{err.Error()}
	}
	return &untaken{fmt.Sprintf("%s reads %q, not %q", describe(at), reads, value)}
}

// holds reads the field at again, as target t finds it, and reports
// whether it now holds value, in the form a read shows it; with what it
// reads. Spaces count, as a value whose spaces matter ("Hello there, its
// QA ", a fixed-width code) must not pass without them; only the way a
// line ends is aside, as Windows turns "\n" into "\r\n". A field that
// cannot be read again is taken to hold it: the driver checked the set
// itself.
func (p *player) holds(ctx context.Context, at spot, t workflows.Target, value string) (bool, string) {
	again, err := p.locateIn(ctx, at.win, t)
	if err != nil || again.el == nil {
		return true, ""
	}
	return lineEnds.Replace(again.el.Value) == lineEnds.Replace(p.d.Scrub(value)), again.el.Value
}

// lineEnds puts each line break as "\n".
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// trimmed judges a field that reads otherwise than value once it was both
// set and typed (reads, what it reads): when only its spaces differ, the
// field itself trims what it is given, as no way of putting it kept them,
// so the step is done and says so; any other reads is a set that did not
// take.
func (p *player) trimmed(at spot, value, reads string) error {
	if strings.Join(strings.Fields(reads), " ") != strings.Join(strings.Fields(p.d.Scrub(value)), " ") {
		return p.notTaken(at, value, reads, nil)
	}
	p.note = strings.TrimPrefix(p.note+"; the field trims the spaces of its value: it reads "+strconv.Quote(reads), "; ")
	return nil
}

// choose clicks, in the list of options the window of the field at shows,
// the option that is value, or the one option that starts with it, or of
// several the first that starts with it as whole words, and reports
// whether it chose one. With wait, it reads again while none
// shows yet, as a list opens a moment after the text is typed.
func (p *player) choose(ctx context.Context, at spot, value string, wait bool) (bool, error) {
	want := p.d.Scrub(value)
	var option *item
	find := func([]window) error {
		r, err := p.read(ctx, at.win, value)
		if err != nil {
			return err
		}
		var named, starting []*item
		for i := range r.Items {
			it := &r.Items[i]
			switch {
			case it.Token == "" || !optionRoles[it.Role]:
			case sameName(it.Name, want):
				named = append(named, it)
			case strings.HasPrefix(fold(it.Name), fold(want)):
				starting = append(starting, it)
			}
		}
		// Of several that start with it, the first that holds it as whole
		// words, as a search's suggestions are each a title and its
		// description ("Alan Turing English mathematician"), best first: a
		// person takes the top one for the title typed.
		whole := slices.IndexFunc(starting, func(it *item) bool { return strings.HasPrefix(fold(it.Name), fold(want)+" ") })
		switch {
		case len(named) > 0:
			option = named[0]
		case len(starting) == 1:
			option = starting[0]
		case whole >= 0:
			option = starting[whole]
		default:
			return &miss{why: fmt.Sprintf("the list of %s shows no option %q", describe(at), value)}
		}
		return nil
	}
	err := find(nil)
	if err != nil && wait {
		err = p.look(ctx, find)
	}
	var m *miss
	var te *toolError
	switch {
	case errors.As(err, &m), errors.As(err, &te):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, p.act(ctx, at.win, "click_element", map[string]any{"element_token": option.Token})
}

// dateLayouts are the ways a date field may write a date.
var dateLayouts = []string{"2 Jan 2006", "2 January 2006", "Jan 2, 2006", "January 2, 2006", "Jan 2 2006",
	"1/2/2006", "2006-01-02", "2.1.2006", "2-1-2006", "2006/1/2"}

// looksLikeDate reports whether value is written as a date, as "23 Nov
// 2026" or "11/23/2026".
func looksLikeDate(value string) bool {
	value = strings.TrimSpace(value)
	return slices.ContainsFunc(dateLayouts, func(layout string) bool {
		_, err := time.Parse(layout, value)
		return err == nil
	})
}

// clock finds a time of day in a text, as "14:30" or "2:30 PM": its hour,
// its minutes, and the AM or PM after it, if any.
var clock = regexp.MustCompile(`\b([01]?\d|2[0-3]):([0-5]\d)\b(\s*([AaPp][Mm])\b)?`)

// twelveHours finds a time a field shows in 12-hour time, as "3:05 PM".
var twelveHours = regexp.MustCompile(`\b(1[0-2]|0?[1-9]):[0-5]\d\s*[AaPp][Mm]\b`)

// timeAsShown is value with each time of day in it written as the field
// that shows shown writes one: in 12-hour time, with AM or PM, when the
// field shows such a time, or when value writes AM or PM after the time
// itself. A row's 24-hour time ("14:30") is so put as "2:30 PM", never as
// "14:30 AM", where a step kept the sample's AM after the row's time. A
// time already in 12-hour time, and any time in a field that shows
// 24-hour time, is left as it is.
func timeAsShown(value, shown string) string {
	field12 := twelveHours.MatchString(shown)
	return clock.ReplaceAllStringFunc(value, func(time string) string {
		m := clock.FindStringSubmatch(time)
		hour, _ := strconv.Atoi(m[1])
		mark := m[4]
		if mark == "" && !field12 || mark != "" && hour >= 1 && hour <= 12 {
			return time
		}
		half := "AM"
		if hour >= 12 {
			half = "PM"
		}
		if mark == strings.ToLower(mark) && mark != "" {
			half = strings.ToLower(half)
		}
		if hour = hour % 12; hour == 0 {
			hour = 12
		}
		return strconv.Itoa(hour) + ":" + m[2] + " " + half
	})
}

// selectAll selects all the text of the field at, so what is typed next
// takes its place.
func (p *player) selectAll(ctx context.Context, at *spot) error {
	all := "ctrl+a"
	if p.w.System == "darwin" {
		all = "super+a"
	}
	return p.actOn(ctx, at, "send_shortcut", map[string]any{"keys": []string{all}})
}

// actOn sends tool, with args, to the element at. When the driver answers
// that the element is gone, as a search box a page swaps for its overlay's
// input once it is entered, it is sent once more to the element now in
// its place (replaced), which at then is; with none, the answer stands.
func (p *player) actOn(ctx context.Context, at *spot, tool string, args map[string]any) error {
	args["element_token"] = at.el.Token
	err := p.act(ctx, at.win, tool, args)
	var te *toolError
	if !errors.As(err, &te) || !te.gone {
		return err
	}
	now, ok := p.replaced(ctx, *at)
	if !ok {
		return err
	}
	*at = now
	args["element_token"] = at.el.Token
	return p.act(ctx, at.win, tool, args)
}

// replaced finds the element that took the place of the one at, which is
// gone: an element of its role (or one taken for it), named as it was, or
// with its label or its hint (placeholder) when it had no name; the only
// one such in its window, or of several the one with the focus. ok is
// false when none is.
func (p *player) replaced(ctx context.Context, at spot) (spot, bool) {
	r, err := p.read(ctx, at.win, "")
	if err != nil {
		return spot{}, false
	}
	was := *at.el
	var alike []*item
	for i := range r.Items {
		it := &r.Items[i]
		if it.Token == "" || !sameRole(it.Role, was.Role) {
			continue
		}
		switch {
		case was.Name != "" && sameName(it.Name, was.Name),
			was.Name == "" && was.Label != "" && sameName(it.Label, was.Label),
			was.Name == "" && was.Label == "" && was.Placeholder != "" && sameName(it.Placeholder, was.Placeholder):
			alike = append(alike, it)
		}
	}
	if len(alike) > 1 {
		alike = slices.DeleteFunc(alike, func(it *item) bool { return !slices.Contains(it.States, "focused") })
	}
	if len(alike) != 1 {
		return spot{}, false
	}
	return spot{win: at.win, el: alike[0], by: at.by}, true
}

// calendar reports whether an element is a date picker's calendar: a
// dialog or grid named for a date or a month, as "Choose Date".
func calendar(it item) bool {
	name := fold(it.Name)
	return (it.Role == "dialog" || it.Role == "grid") &&
		(strings.Contains(name, "date") || strings.Contains(name, "calendar") || strings.Contains(name, "month"))
}

// calendarOpen reports whether a read shows a calendar open: an element
// named as one, or the days of a month, 1 to 28 at least, each an element
// to press, whatever the calendar is named.
func calendarOpen(items []item) bool {
	days := map[int]bool{}
	for _, it := range items {
		if calendar(it) {
			return true
		}
		if d, err := strconv.Atoi(strings.TrimSpace(it.Name)); err == nil && d >= 1 && d <= 31 && it.Token != "" {
			days[d] = true
		}
	}
	return len(days) >= 28
}

// pathField finds where a set by path puts its path when its target names
// only the dialog: the dialog's field that has the focus, or else its
// first field.
func (p *player) pathField(ctx context.Context, ws []window, t workflows.Target) (spot, error) {
	w, err := p.findWindow(ctx, ws, t)
	if err != nil {
		return spot{}, err
	}
	r, err := p.read(ctx, w, "")
	if err != nil {
		return spot{win: w}, err
	}
	var first *item
	for i := range r.Items {
		it := &r.Items[i]
		switch {
		case it.Token == "" || !field(*it):
		case slices.Contains(it.States, "focused"):
			return spot{win: w, el: it}, nil
		case first == nil:
			first = it
		}
	}
	if first == nil {
		return spot{win: w}, &miss{why: fmt.Sprintf("window %q shows no field for a path", w.Title), lost: true}
	}
	return spot{win: w, el: first}, nil
}

// click clicks an element: a left double click with double_click_element,
// any other with click_element, its button and count. Its expect checks
// go with it for the driver to read again just before it clicks.
func (p *player) click(ctx context.Context, s *workflows.Step, v *scope) error {
	c := s.Click
	t, err := v.target(c.Target)
	if err != nil {
		return err
	}
	checks, err := v.checks(s.Expect, c.Target)
	if err != nil {
		return err
	}
	var at spot
	tool := "click_element"
	for tries := 0; ; tries++ {
		var expect []map[string]any
		err = p.look(ctx, func(ws []window) (err error) {
			if at, err = p.actionable(ctx, ws, t); err != nil {
				return err
			}
			expect, err = p.expect(ctx, ws, checks, at.win)
			return err
		})
		if err != nil {
			return err
		}
		p.found = at.by
		args := map[string]any{"element_token": at.el.Token}
		if c.Count == 2 && (c.Button == "" || c.Button == "left") {
			tool = "double_click_element"
		} else {
			if c.Button != "" {
				args["button"] = c.Button
			}
			if c.Count > 1 {
				args["count"] = c.Count
			}
		}
		if len(expect) > 0 {
			args["expect"] = expect
		}
		err = p.act(ctx, at.win, tool, args)
		if !unplaced(err) || tries >= placeTries {
			break
		}
		if err := p.rest(ctx); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	// A radio or a box the person pressed through another element, as
	// the label a styled form shows in its place, is read again: when
	// the click did not turn it, it is pressed that way.
	if want, toggle := turnsTo(at.el); toggle && tool == "click_element" && c.Button == "" && t.Via != nil {
		if err := p.turnedAfterClick(ctx, at, t, want); err != nil {
			return err
		}
	}
	return p.after(ctx, s, c.Target, v)
}

// placeTries is how many more times a click whose element the driver has
// no place on the screen for yet, as one with no size, finds it and is
// sent again, a pause apart: a page lays such an element out a few
// seconds later, as a button it shrinks to nothing while a setting
// applies. The driver refuses such a click before it acts, so nothing is
// done twice.
const placeTries = 10

// unplaced reports whether err is the driver's refusal of an element it
// has no place on the screen for, nothing done.
func unplaced(err error) bool {
	var te *toolError
	return errors.As(err, &te) && strings.Contains(te.text, "is out of view")
}

// turnedAfterClick reads the radio or box at, which a click was sent to,
// and when it does not show want, as one a styled form hides under its
// label, presses it through what the person pressed for it (its via),
// then by its page itself (click_element by "page"), each once and read
// again after, never the pointer at it twice, which would turn a box
// back. A radio or box none of them turns fails the step.
func (p *player) turnedAfterClick(ctx context.Context, at spot, t workflows.Target, want bool) error {
	turned, _, err := p.turned(ctx, at, t, want)
	if turned || err != nil {
		return err
	}
	if _, turned, err = p.via(ctx, at, t, want); turned || err != nil {
		return err
	}
	var refused *toolError
	if err := p.act(ctx, at.win, "click_element", map[string]any{"element_token": at.el.Token, "by": "page"}); errors.As(err, &refused) {
		return &untaken{fmt.Sprintf("%s is not %s after a click on it or on what the person pressed for it, and its page could not press it: %s",
			describe(at), turnWord(want), refused.text)}
	} else if err != nil {
		return err
	}
	if turned, _, err = p.turned(ctx, at, t, want); turned || err != nil {
		return err
	}
	return &untaken{fmt.Sprintf("%s is not %s after a click on it, on what the person pressed for it, or by its page", describe(at), turnWord(want))}
}

// turnsTo is what a click turns el to, as a radio or a box: checked for a
// radio and a box not ticked, unchecked for a box ticked; toggle is false
// for any other element.
func turnsTo(el *item) (want, toggle bool) {
	switch {
	case el.Role == "radio" || el.Role == "menuitemradio":
		return true, true
	case boxRoles[el.Role]:
		return !slices.Contains(el.States, "checked"), true
	}
	return false, false
}

// turnWord names the state want as a set of a box writes it.
func turnWord(want bool) string {
	if want {
		return "checked"
	}
	return "unchecked"
}

// press presses keys in the target's element when it names one, else in
// its window: one key with send_key, a combination such as "ctrl+s" with
// send_shortcut. Its expect checks go with it, as a click's do.
func (p *player) press(ctx context.Context, s *workflows.Step, v *scope) error {
	pr := s.Press
	t, err := v.target(pr.Target)
	if err != nil {
		return err
	}
	checks, err := v.checks(s.Expect, pr.Target)
	if err != nil {
		return err
	}
	var at spot
	var expect []map[string]any
	err = p.look(ctx, func(ws []window) (err error) {
		if t.Role == "" && t.Name == "" {
			at, err = p.locate(ctx, ws, t)
		} else {
			at, err = p.actionable(ctx, ws, t)
		}
		if err != nil {
			return err
		}
		expect, err = p.expect(ctx, ws, checks, at.win)
		return err
	})
	if err != nil {
		return err
	}
	p.found = at.by
	args := map[string]any{}
	if at.el != nil {
		args["element_token"] = at.el.Token
	} else {
		args["window_id"] = at.win.ID
	}
	tool := "send_key"
	if keys := strings.TrimSpace(pr.Keys); keys != "+" && strings.Contains(keys, "+") {
		tool, args["keys"] = "send_shortcut", []string{keys}
	} else {
		args["key"] = keys
	}
	if len(expect) > 0 {
		args["expect"] = expect
	}
	if err := p.act(ctx, at.win, tool, args); err != nil {
		return err
	}
	return p.after(ctx, s, pr.Target, v)
}

// waitFor waits, up to the step's timeout, for its target to show, or with
// gone to be gone. For an element, the driver waits within its read of the
// window, reading as often as it can; the runner then judges the target
// itself, by its whole name and its row, on a read of its own.
func (p *player) waitFor(ctx context.Context, s *workflows.Step, v *scope) error {
	wf := s.WaitFor
	t, err := v.target(wf.Target)
	if err != nil {
		return err
	}
	limit := timeout(s, waitTimeout)
	deadline := time.Now().Add(limit)
	return p.until(ctx, limit, func(ws []window) error {
		w, err := p.findWindow(ctx, ws, t)
		var gone *miss
		switch {
		case wf.Gone && errors.As(err, &gone):
			return nil
		case err != nil:
			return err
		case t.Role == "" && t.Name == "" && wf.Gone:
			return &miss{why: fmt.Sprintf("window %q is still open", w.Title)}
		case t.Role == "" && t.Name == "":
			return nil
		}
		if inList(t) && !wf.Gone {
			// A list's row may show only once the list is scrolled to it,
			// which no wait for it to show would do.
			if at, err := p.locate(ctx, ws, t); err == nil && at.el != nil && ready(*at.el) {
				return nil
			}
		}
		query := t.Name
		if query == "" {
			query = t.Role
		}
		seconds := min(max(int(math.Ceil(time.Until(deadline).Seconds())), 1), 60)
		err = p.call(ctx, "read_window", map[string]any{"window_id": w.ID, "query": query, "wait": seconds, "gone": wf.Gone}, nil)
		var te *toolError
		if err != nil && !errors.As(err, &te) { // a wait the driver ended unmet is judged all the same
			return err
		}
		at, err := p.locate(ctx, ws, t)
		switch {
		case wf.Gone && errors.As(err, &gone):
			return nil
		case wf.Gone && err == nil:
			return &miss{why: describe(at) + " still shows"}
		case err == nil && at.el != nil && !ready(*at.el):
			// What a person waits for is something to act on: shown, and
			// neither disabled nor busy, as a button that spins until its
			// task is done.
			return &miss{why: describe(at) + " shows, but is disabled or busy"}
		}
		return err
	})
}

// ready reports whether an element can be acted on now: neither disabled
// nor busy.
func ready(it item) bool {
	return !slices.Contains(it.States, "disabled") && !slices.Contains(it.States, "busy")
}

// shows judges an if on the screen: whether its element shows, looking
// until it does or the step's timeout passes, as a page shows what it
// loaded a moment after; with gone, whether it does not. An element the
// screen shows more than once, or a window that cannot be read, is an
// error, never taken as not shown.
func (p *player) shows(ctx context.Context, s *workflows.Step, v *scope) (bool, error) {
	sh := s.If.Shows
	t, err := v.target(sh.Target)
	if err != nil {
		return false, err
	}
	err = p.until(ctx, timeout(s, showsTimeout), func(ws []window) error {
		_, err := p.locate(ctx, ws, t)
		return err
	})
	var m *miss
	var sv *several
	switch {
	case err == nil, errors.As(err, &sv):
		return !sh.Gone, nil // several alike show it as well as one
	case errors.As(err, &m) && m.lost && ctx.Err() == nil:
		return sh.Gone, nil
	}
	return false, err
}

// expect judges a step's expect checks on the screen before it acts, and
// gives them in the driver's form, so the driver reads them again just
// before it acts: each check by the token from the read it was judged on.
// A check whose element has no token goes by its name and role when it is
// in the window acted in and named alone, with no row and no nth, as the
// driver finds such a field by name there; any other is left to the
// runner's own judgment.
func (p *player) expect(ctx context.Context, ws []window, checks []workflows.Check, in window) ([]map[string]any, error) {
	var out []map[string]any
	for i, c := range checks {
		at, err := p.check(ctx, ws, c)
		if err != nil {
			return nil, &expectFailed{fmt.Errorf("expect %d: %w", i+1, err)}
		}
		m := map[string]any{}
		switch {
		case at.el.Token != "":
			m["element_token"] = at.el.Token
		case at.win.ID == in.ID && c.Name != "" && len(c.Row) == 0 && c.Nth == 0 && c.ID == "":
			m["name"] = c.Name
			if c.Role != "" {
				m["role"] = c.Role
			}
		default:
			continue
		}
		if c.Value != nil {
			m["value"] = *c.Value
		}
		if c.Checked != nil {
			m["checked"] = *c.Checked
		}
		out = append(out, m)
	}
	return out, nil
}

// expectFailed is a check of a step's expect that did not hold, judged by
// the runner before the step acted.
type expectFailed struct{ err error }

// Error says which check did not hold, and why.
func (e *expectFailed) Error() string { return e.err.Error() }

// Unwrap gives why the check did not hold.
func (e *expectFailed) Unwrap() error { return e.err }

// repaired gives a click or a press whose expect did not hold, err, one
// more go when the fields that differ were put by set steps played earlier
// for the same row (v.sets), as a later click that landed on a calendar
// left open changed a date: those set steps play again, once, each
// closing what it opens, and the step plays again; its step_done then
// says what was put again. A field no earlier step set is never touched,
// and a repair that does not hold leaves err as it was.
func (p *player) repaired(ctx context.Context, s *workflows.Step, v *scope, err error) error {
	var ef *expectFailed
	var te *toolError
	if s.Click == nil && s.Press == nil || len(s.Expect) == 0 || len(v.sets) == 0 ||
		!errors.As(err, &ef) && !(errors.As(err, &te) && strings.Contains(te.text, "in expect differ")) {
		return err
	}
	target := targetOf(s)
	checks, cerr := v.checks(s.Expect, target)
	ws, werr := p.windows(ctx)
	if cerr != nil || werr != nil {
		return err
	}
	var again []*workflows.Step
	for i, c := range checks {
		var m *miss
		if _, cerr := p.check(ctx, ws, c); c.Value == nil || !errors.As(cerr, &m) {
			continue
		}
		want := s.Expect[i].Target
		if want.Window == "" && want.App == "" {
			want.Window, want.App = target.Window, target.App
		}
		if j := slices.IndexFunc(v.sets, func(set *workflows.Step) bool { return sameElement(set.Set.Target, want) }); j >= 0 && !slices.Contains(again, v.sets[j]) {
			again = append(again, v.sets[j])
		}
	}
	if len(again) == 0 {
		return err
	}
	var put []string
	for _, set := range again {
		// Put again as after the press that opened it, so what it opens
		// is closed before the step goes again.
		p.openedBy = &workflows.Step{Click: &workflows.Click{Target: set.Set.Target}}
		if serr := p.set(ctx, set, v); serr != nil {
			return err
		}
		put = append(put, called(set.Set.Target))
	}
	p.openedBy = nil
	if lerr := p.leaf(ctx, s, v); lerr != nil {
		return err
	}
	p.note = strings.TrimPrefix(p.note+"; put again: "+strings.Join(put, ", "), "; ")
	return nil
}

// called names a target's element in a step's words: its name in quotes,
// or its role.
func called(t workflows.Target) string {
	if t.Name != "" {
		return strconv.Quote(t.Name)
	}
	return cmp.Or(t.Role, "element")
}

// after waits, once a step has acted, up to its timeout, until every one
// of its after checks holds. target is the step's own, whose window a
// check that names none is in.
func (p *player) after(ctx context.Context, s *workflows.Step, target workflows.Target, v *scope) error {
	if len(s.After) == 0 {
		return nil
	}
	checks, err := v.checks(s.After, target)
	if err != nil {
		return err
	}
	return p.until(ctx, timeout(s, afterTimeout), func(ws []window) error {
		for i, c := range checks {
			if _, err := p.check(ctx, ws, c); err != nil {
				return fmt.Errorf("after %d: %w", i+1, err)
			}
		}
		return nil
	})
}

// look runs try, the reads a step makes before it acts, on a fresh list of
// the windows each time, until it finds what it looks for or it has tried
// rereads times more, a pause apart; while what it looks for is not on
// the screen at all, as long as the step's own timeout (p.lookFor). Only
// an error a later read may clear is tried again.
func (p *player) look(ctx context.Context, try func(ws []window) error) error {
	deadline := time.Now().Add(p.lookFor)
	for again := 0; ; again++ {
		ws, err := p.windows(ctx)
		if err == nil {
			err = try(ws)
		}
		if err == nil || !notYet(err) {
			return err
		}
		// A step with a timeout of its own looks for an element not there
		// yet that long, as a page that shows it late.
		var m *miss
		late := errors.As(err, &m) && m.lost && time.Now().Before(deadline)
		if again >= rereads && !late {
			return err
		}
		if err := p.rest(ctx); err != nil {
			return err
		}
	}
}

// until runs try on a fresh list of the windows, a pause apart, until it
// holds or limit has passed, and then says what it last saw. Only an error
// a later read may clear is tried again.
func (p *player) until(ctx context.Context, limit time.Duration, try func(ws []window) error) error {
	deadline := time.Now().Add(limit)
	for {
		ws, err := p.windows(ctx)
		if err == nil {
			err = try(ws)
		}
		switch {
		case err == nil || !notYet(err):
			return err
		case time.Now().After(deadline):
			return fmt.Errorf("waited %s: %w", limit, err)
		}
		if err := p.rest(ctx); err != nil {
			return err
		}
	}
}

// rest waits the pause between two reads of the screen, or until ctx ends.
func (p *player) rest(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(p.pause):
		return nil
	}
}

// target fills a target's texts with the scope's values. A text that is
// blank once filled, such as a row's empty cell, is refused: a blank
// window, name or row text would match more than the step meant.
func (v *scope) target(t workflows.Target) (workflows.Target, error) {
	t.Row, t.In, t.Near = slices.Clone(t.Row), slices.Clone(t.In), slices.Clone(t.Near)
	texts := []*string{&t.Window, &t.App, &t.Site, &t.Role, &t.Name, &t.Label, &t.Placeholder, &t.Text}
	for i := range t.Row {
		texts = append(texts, &t.Row[i])
	}
	for i := range t.Near {
		texts = append(texts, &t.Near[i])
	}
	for i := range t.In {
		texts = append(texts, &t.In[i].Role, &t.In[i].Name)
	}
	for _, text := range texts {
		if *text == "" {
			continue
		}
		filled, err := v.values.Fill(*text)
		if err != nil {
			return t, err
		}
		if strings.TrimSpace(filled) == "" {
			return t, fmt.Errorf("%q is blank once filled, so it would match more than the step means", *text)
		}
		*text = filled
	}
	if t.Site != "" {
		// A site given as an input is that input's address's site:
		// "https://test.pay.example.com/home" is on
		// "https://test.pay.example.com".
		site := workflows.SiteOf(t.Site)
		if site == "" {
			return t, fmt.Errorf("site %q is no web page's address", t.Site)
		}
		t.Site = site
	}
	if t.Via != nil {
		via, err := v.target(*t.Via)
		if err != nil {
			return t, err
		}
		t.Via = &via
	}
	return t, nil
}

// checks fills a step's checks with the scope's values. A check that names
// no window and no app is in the step's target's.
func (v *scope) checks(list []workflows.Check, target workflows.Target) ([]workflows.Check, error) {
	out := make([]workflows.Check, len(list))
	for i, c := range list {
		if c.Window == "" && c.App == "" {
			c.Window, c.App = target.Window, target.App
		}
		t, err := v.target(c.Target)
		if err != nil {
			return nil, err
		}
		c.Target = t
		if c.Value != nil {
			value, err := v.values.Fill(*c.Value)
			if err != nil {
				return nil, err
			}
			c.Value = &value
		}
		out[i] = c
	}
	return out, nil
}
