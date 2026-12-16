// The tools that use the pointer: clicking, double clicking and scrolling,
// on an element by its token or at a point.

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
)

const (
	// maxScroll is the most wheel notches one scroll turns.
	maxScroll = 25
	// activateWait is how long bringing a window to the front may take.
	activateWait = 5 * time.Second
)

// A drag moves in small steps, so an app sees the pointer cross its drag
// threshold and pass over the drop target, and holds at each end, so the
// app takes the press before the move and the hover before the drop.
const (
	dragStep     = 15 * time.Millisecond
	dragStepSize = 25 // pixels
	dragMinSteps = 8
	dragHold     = 150 * time.Millisecond
)

// pointArgs names what a pointer tool aims at: an element by its token, or a
// point. A point is in the window with window_id, from its top-left corner,
// or on the screen when no window is given or _points is "screen"; read off a picture that was
// shrunk, it is scaled back as that picture was.
type pointArgs struct {
	Token    string   `json:"element_token"`
	X        *float64 `json:"x"`
	Y        *float64 `json:"y"`
	WindowID int64    `json:"window_id"`
	// Points is "screen" when x and y were read off a picture of the
	// whole screen, as in a chat that is shown it: they are then a point
	// on the screen even when the window is named. Comm Head sets it.
	Points string `json:"_points"`
}

// spot is where a pointer tool acts: a point on the screen, the window it
// is meant for (nil for a bare screen point), and how answers name it.
type spot struct {
	x, y int
	w    *Window
	what string
}

// spotOf turns what a pointer tool aims at into a point on the screen. An
// element that is out of view has no point to click.
func (d *Driver) spotOf(ctx context.Context, a pointArgs) (spot, error) {
	if a.Token != "" {
		sn, n, err := d.snaps.find(a.Token)
		if err != nil {
			return spot{}, err
		}
		return d.elementSpot(ctx, a.Token, sn, n)
	}
	if a.X == nil || a.Y == nil {
		return spot{}, errors.New("give element_token, or x and y")
	}
	if math.IsNaN(*a.X) || math.IsNaN(*a.Y) || *a.X < 0 || *a.Y < 0 {
		return spot{}, errors.New("x and y must be numbers of 0 or more")
	}
	if a.WindowID != 0 {
		w, err := d.window(ctx, a.WindowID, 0)
		if err != nil {
			return spot{}, err
		}
		if w.Minimized {
			return spot{}, fmt.Errorf("window %d is minimised, so it has no place on the screen: restore it first", w.ID)
		}
		if a.Points == pointsOnScreen {
			return d.screenSpot(ctx, *a.X, *a.Y, &w)
		}
		x, y := d.pictureScale(w.ID).toScreen(*a.X, *a.Y)
		if x >= w.Bounds.W || y >= w.Bounds.H {
			return spot{}, fmt.Errorf("point %d,%d is outside window %d, which is %dx%d", x, y, w.ID, w.Bounds.W, w.Bounds.H)
		}
		return spot{x: w.Bounds.X + x, y: w.Bounds.Y + y, w: &w, what: fmt.Sprintf("point %d,%d in window %d", x, y, w.ID)}, nil
	}
	return d.screenSpot(ctx, *a.X, *a.Y, nil)
}

// pointsOnScreen is the _points of a point read off the whole screen.
const pointsOnScreen = "screen"

// screenSpot is a point read off the last picture of the whole screen.
// With w, it must lie in that window, which is brought forward before the
// pointer acts there.
func (d *Driver) screenSpot(ctx context.Context, px, py float64, w *Window) (spot, error) {
	screen, err := d.backend.Screen(ctx)
	if err != nil {
		return spot{}, fmt.Errorf("read the screen's size: %w", err)
	}
	x, y := d.pictureScale(0).toScreen(px, py)
	x, y = screen.X+x, screen.Y+y
	if !screen.contains(x, y) {
		return spot{}, fmt.Errorf("point %d,%d is outside the screen, which is %dx%d", x, y, screen.W, screen.H)
	}
	if w == nil {
		return spot{x: x, y: y, what: fmt.Sprintf("point %d,%d", x, y)}, nil
	}
	b := w.Bounds
	if x < b.X || y < b.Y || x >= b.X+b.W || y >= b.Y+b.H {
		return spot{}, fmt.Errorf("point %d,%d on the screen is outside window %d, which is at %d,%d and %dx%d", x, y, w.ID, b.X, b.Y, b.W, b.H)
	}
	return spot{x: x, y: y, w: w, what: fmt.Sprintf("point %d,%d on the screen, in window %d", x, y, w.ID)}, nil
}

// pictureScale is the scale of the last picture of a window, or of the
// whole screen for 0; a point given before any picture is taken as it is.
func (d *Driver) pictureScale(key int64) scale {
	if s, ok := d.scales[key]; ok {
		return s
	}
	return unscaled
}

// elementSpot is the middle of an element from a read.
func (d *Driver) elementSpot(ctx context.Context, token string, sn *snapshot, n *Element) (spot, error) {
	r, err := d.bounds(ctx, n.Ref)
	if err != nil {
		return spot{}, goneOr(token, err)
	}
	if r.W <= 0 || r.H <= 0 || slices.Contains(n.States, "offscreen") {
		return spot{}, fmt.Errorf("element %s is out of view: scroll it into view and read the window again", token)
	}
	x, y := r.center()
	if screen, err := d.backend.Screen(ctx); err == nil && !screen.contains(x, y) {
		return spot{}, fmt.Errorf("element %s is off the screen at %d,%d: move or scroll its window, then read it again", token, x, y)
	}
	return spot{x: x, y: y, w: &sn.window, what: describe(token, n)}, nil
}

// ready gets a spot ready for pointer input: its window to the front, and
// no other app's window covering the point, or the input would land there.
func (d *Driver) ready(ctx context.Context, s spot) error {
	if err := d.front(ctx, s.w); err != nil {
		return err
	}
	return d.coveredAt(ctx, s)
}

// front brings a window to the front unless it already has the focus.
func (d *Driver) front(ctx context.Context, w *Window) error {
	if w == nil {
		return nil
	}
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return fmt.Errorf("list windows: %w", err)
	}
	for _, x := range ws {
		if x.ID != w.ID {
			continue
		}
		if x.Focused && !x.Minimized {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, activateWait)
		defer cancel()
		if err := d.backend.Activate(ctx, x); err != nil {
			return fmt.Errorf("bring window %d to the front: %w", w.ID, err)
		}
		return nil
	}
	return fmt.Errorf("window %d is closed: find_windows lists the open ones", w.ID)
}

// coveredAt refuses a spot where another app's window lies in front of the
// spot's own, like a notification that always stays on top.
func (d *Driver) coveredAt(ctx context.Context, s spot) error {
	if s.w == nil {
		return nil
	}
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return fmt.Errorf("list windows: %w", err)
	}
	for _, x := range ws {
		if x.ID == s.w.ID {
			return nil // the rest are behind it
		}
		if x.PID != s.w.PID && !x.Minimized && x.Bounds.contains(s.x, s.y) {
			return fmt.Errorf("the point %d,%d is covered by window %d %s (%s): act on the element through accessibility, or move that window",
				s.x, s.y, x.ID, clip(x.Title, 60), x.App)
		}
	}
	return nil
}

// clickElement clicks an element or a point. A plain left click on an
// element with an action of its own runs that action, which needs no
// screen position and works even behind another window; anything else is
// a pointer click.
func (d *Driver) clickElement(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		pointArgs
		checkArgs
		Button    string   `json:"button"`
		Count     int      `json:"count"`
		Modifiers []string `json:"modifiers"`
		By        string   `json:"by"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	switch a.By {
	case "":
	case "page":
		return d.clickByPage(ctx, a.Token, a.checkArgs)
	default:
		return nil, fmt.Errorf(`by %q: leave it out, or give "page" for an element the browser extension reads`, a.By)
	}
	if a.Button == "" {
		a.Button = "left"
	}
	if !slices.Contains([]string{"left", "right", "middle"}, a.Button) {
		return nil, fmt.Errorf("button %q: use left, right or middle", a.Button)
	}
	if a.Count == 0 {
		a.Count = 1
	}
	if a.Count < 1 || a.Count > 3 {
		return nil, errors.New("count is 1, 2 or 3")
	}
	mods, err := normMods(a.Modifiers)
	if err != nil {
		return nil, err
	}
	if a.Token != "" && a.Button == "left" && a.Count == 1 && len(mods) == 0 {
		sn, n, err := d.snaps.find(a.Token)
		if err != nil {
			return nil, err
		}
		// A page's element goes with the pointer where the page can say
		// its place: a press from the page's own script carries no
		// person's gesture, and a browser then skips the history it makes
		// and refuses the windows it opens.
		if d.onPage(n.Ref) && d.placed(ctx, n.Ref) {
			return d.clickOnPage(ctx, a.Token, sn, n, a.checkArgs)
		}
		if n.Press {
			k, err := d.check(ctx, a.checkArgs, judgeClick("clicking", a.Token, n), &sn.window)
			if err != nil {
				return nil, err
			}
			err = d.pressRef(ctx, n.Ref)
			if err == nil {
				return k.wrap(acted("clicked "+describe(a.Token, n)+" by accessibility", routeAccessibility)), nil
			}
			if !errors.Is(err, ErrNoAction) {
				return k.failed(routeAccessibility, goneOr(a.Token, err))
			}
			// No action after all: click it with the pointer, checked once.
			return d.pointerAt(ctx, a.pointArgs, a.Button, a.Count, mods, func(spot) (checked, error) { return k, nil })
		}
	}
	return d.pointerAt(ctx, a.pointArgs, a.Button, a.Count, mods, func(s spot) (checked, error) {
		return d.check(ctx, a.checkArgs, d.judgeSpot(ctx, "clicking", a.Token, s), s.w)
	})
}

// clickOnPage clicks a page's element with the pointer, the page
// watching whether the click lands on the element: one that missed, as
// on a button half covered or scrolled in its box, is tried once more at
// another visible point of the element, then by the page's own press.
// The answer says reached; a click none of these reached is an error,
// never "clicked". Where the page cannot watch, the click is as any
// pointer click, reached left out.
//
// An element gone right after a click means the click acted and the page
// moved on, as a button that opens another page unloads its own before
// the page can say the press came: the click is done, reached left out,
// and nothing is pressed again, which on a slow page would press it twice.
func (d *Driver) clickOnPage(ctx context.Context, token string, sn *snapshot, n *Element, c checkArgs) (*result, error) {
	reached, werr := d.opts.Pages.WatchPress(ctx, n.Ref)
	r, err := d.pointerAt(ctx, pointArgs{Token: token}, "left", 1, nil, func(s spot) (checked, error) {
		return d.check(ctx, c, d.judgeSpot(ctx, "clicking", token, s), s.w)
	})
	if err != nil || werr != nil {
		return r, err
	}
	if reached(ctx) {
		r.structured["reached"] = true
		return r, nil
	}
	if d.movedOn(ctx, n.Ref) {
		r.text += "\nits page moved on at once: the element is gone, so the click counts as done and nothing was pressed again"
		return r, nil
	}
	if s, ok := d.otherPoint(ctx, token, sn, n); ok {
		again, werr := d.opts.Pages.WatchPress(ctx, n.Ref)
		if err := d.backend.Click(ctx, s.x, s.y, "left", 1, nil); err != nil {
			r.structured["reached"] = false
			return r, fmt.Errorf("the click did not reach %s, and another at %d,%d failed: %w", s.what, s.x, s.y, err)
		}
		if werr == nil && again(ctx) {
			r.text = fmt.Sprintf("clicked %s at %d,%d, as the click at its middle landed elsewhere", s.what, s.x, s.y)
			r.structured["reached"] = true
			return r, nil
		}
		if d.movedOn(ctx, n.Ref) {
			r.text = fmt.Sprintf("clicked %s at %d,%d, as the click at its middle landed elsewhere\n"+
				"its page moved on at once: the element is gone, so the click counts as done and nothing was pressed again", s.what, s.x, s.y)
			return r, nil
		}
	}
	if err := d.opts.Pages.Press(ctx, n.Ref); err != nil {
		r.structured["reached"] = false
		return r, fmt.Errorf("the click did not reach %s: the pointer landed elsewhere, and its page could not press it: %w", describe(token, n), goneOr(token, err))
	}
	r.text = "clicked " + describe(token, n) + " by the page, as the pointer landed elsewhere"
	r.structured["reached"], r.structured["route"] = true, routePage
	return r, nil
}

// movedOn reports whether the page's element ref is gone from its page,
// as when the click just made led to another page.
func (d *Driver) movedOn(ctx context.Context, ref any) bool {
	_, err := d.opts.Pages.Bounds(ctx, ref)
	return errors.Is(err, ErrGone)
}

// otherPoint is another visible point of a page's element than its
// middle, for a click that missed there, as one half covered: a quarter
// of the way in from each side in turn, the first on the screen and under
// no other app's window; false when it has none, as one too small.
func (d *Driver) otherPoint(ctx context.Context, token string, sn *snapshot, n *Element) (spot, bool) {
	r, err := d.bounds(ctx, n.Ref)
	if err != nil {
		return spot{}, false
	}
	screen, err := d.backend.Screen(ctx)
	if err != nil {
		return spot{}, false
	}
	mx, my := r.center()
	for _, p := range [][2]int{{r.X + r.W/4, my}, {r.X + 3*r.W/4, my}, {mx, r.Y + r.H/4}, {mx, r.Y + 3*r.H/4}} {
		s := spot{x: p[0], y: p[1], w: &sn.window, what: describe(token, n)}
		if abs(s.x-mx)+abs(s.y-my) < 2 || !screen.contains(s.x, s.y) || d.coveredAt(ctx, s) != nil {
			continue
		}
		return s, true
	}
	return spot{}, false
}

// routePage is the route of a press the page makes itself, through the
// browser extension.
const routePage = "page"

// clickByPage has the page of the element token names press it itself,
// through the browser extension, as a script's click on it does: never
// the pointer. A hidden box under a styled label, which a click at its
// place does not reach, is ticked so, and its page told it changed. An
// element no extension answers for is refused, with nothing done.
func (d *Driver) clickByPage(ctx context.Context, token string, c checkArgs) (*result, error) {
	if token == "" {
		return nil, errors.New(`by "page" needs element_token: an element the browser extension reads`)
	}
	sn, n, err := d.snaps.find(token)
	if err != nil {
		return nil, err
	}
	if !d.onPage(n.Ref) {
		return nil, fmt.Errorf(`no browser extension answers for %s, so its page cannot click it: click it without by`, describe(token, n))
	}
	k, err := d.check(ctx, c, judgeClick("clicking", token, n), &sn.window)
	if err != nil {
		return nil, err
	}
	if err := d.opts.Pages.Press(ctx, n.Ref); err != nil {
		return k.failed(routePage, goneOr(token, err))
	}
	return k.wrap(acted("clicked "+describe(token, n)+" by the page", routePage)), nil
}

// placed reports whether the screen place of the element ref is known.
func (d *Driver) placed(ctx context.Context, ref any) bool {
	_, err := d.bounds(ctx, ref)
	return err == nil
}

// doubleClickElement double clicks an element or a point with the pointer.
func (d *Driver) doubleClickElement(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		pointArgs
		checkArgs
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	return d.pointerAt(ctx, a.pointArgs, "left", 2, nil, func(s spot) (checked, error) {
		return d.check(ctx, a.checkArgs, d.judgeSpot(ctx, "double clicking", a.Token, s), s.w)
	})
}

// pointerAt clicks with the pointer where a points, once judge has checked
// the spot. Nothing is touched before the check.
func (d *Driver) pointerAt(ctx context.Context, a pointArgs, button string, count int, mods []string, judge func(spot) (checked, error)) (*result, error) {
	s, err := d.spotOf(ctx, a)
	if err != nil {
		return nil, err
	}
	k, err := judge(s)
	if err != nil {
		return nil, err
	}
	if a.Token != "" {
		if s, err = d.stillSpot(ctx, a.Token, s); err != nil {
			return k.failed(routePointer, err)
		}
	}
	if err := d.ready(ctx, s); err != nil {
		return k.failed(routePointer, err)
	}
	if err := d.backend.Click(ctx, s.x, s.y, button, count, mods); err != nil {
		return k.failed(routePointer, fmt.Errorf("click %s: %w", s.what, err))
	}
	how := "clicked"
	if count == 2 {
		how = "double clicked"
	} else if count == 3 {
		how = "triple clicked"
	}
	return k.wrap(acted(fmt.Sprintf("%s %s with the %s button%s", how, s.what, button, held(mods)), routePointer)), nil
}

// An element still moving, as a button a page animates across it, is
// pressed where it comes to rest: its place is read again stillGap apart
// until two reads agree, for at most stillFor, then taken as it is.
const (
	stillGap = 50 * time.Millisecond
	stillFor = 10 * time.Second
)

// stillSpot is spot s, at the middle of the element token names, once the
// element holds still. It is waited for after the element is judged, so
// the checks before an action read the window as the step found it.
func (d *Driver) stillSpot(ctx context.Context, token string, s spot) (spot, error) {
	_, n, err := d.snaps.find(token)
	if err != nil {
		return s, err
	}
	r, err := d.bounds(ctx, n.Ref)
	if err != nil {
		return s, goneOr(token, err)
	}
	for deadline := time.Now().Add(stillFor); time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return s, ctx.Err()
		case <-time.After(stillGap):
		}
		again, err := d.bounds(ctx, n.Ref)
		if err != nil {
			return s, goneOr(token, err)
		}
		if again == r {
			break
		}
		r = again
	}
	if r.W > 0 && r.H > 0 {
		s.x, s.y = r.center()
	}
	return s, nil
}

// judgeClick names a click on an element that may send or submit, or ""
// for any other.
func judgeClick(verb, token string, n *Element) string {
	if submits(n) {
		return verb + " " + describe(token, n)
	}
	return ""
}

// judgeSpot names a pointer action that may send or submit: one on an
// element that does, or one at a bare point where the driver cannot tell
// what it lands on, which is never taken as safe. A bare point is judged
// by the element the screen has there, as an agent that works from a
// picture of the screen clicks points; a window alone is no element.
func (d *Driver) judgeSpot(ctx context.Context, verb, token string, s spot) string {
	if token == "" {
		if c, ok := d.backend.(Capturer); ok {
			if _, chain, err := c.ElementAt(ctx, s.x, s.y); err == nil && len(chain) > 0 && chain[len(chain)-1].Role != "window" {
				if n := chain[len(chain)-1]; submits(n) {
					return fmt.Sprintf("%s %s (%s %q)", verb, s.what, n.Role, n.Name)
				}
				return ""
			}
		}
		return verb + " " + s.what + " (what is there is not known)"
	}
	_, n, err := d.snaps.find(token)
	if err != nil {
		return verb + " " + s.what
	}
	return judgeClick(verb, token, n)
}

// hoverElement puts the pointer on the middle of an element and leaves it
// there, pressing nothing, its window brought to the front first and no
// other app's window over the point, as a person points at a menu or a
// picture to show what appears only under the pointer.
func (d *Driver) hoverElement(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		Token string `json:"element_token"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Token == "" {
		return nil, errors.New("element_token required: the element to point at, from read_window")
	}
	s, err := d.spotOf(ctx, pointArgs{Token: a.Token})
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", s.w)
	if err != nil {
		return nil, err
	}
	if err := d.ready(ctx, s); err != nil {
		return k.failed(routePointer, err)
	}
	if err := d.backend.Move(ctx, s.x, s.y); err != nil {
		return k.failed(routePointer, fmt.Errorf("point at %s: %w", s.what, err))
	}
	return k.wrap(acted("pointing at "+s.what, routePointer)), nil
}

// dragElement drags from one element or point to another with the left
// button held. The window the drag starts in comes to the front, and both
// ends must be in view. The drop is judged as a click on where it lands.
func (d *Driver) dragElement(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		checkArgs
		From *pointArgs `json:"from"`
		To   *pointArgs `json:"to"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.From == nil || a.To == nil {
		return nil, errors.New("from and to required, each an element_token, or x and y")
	}
	from, err := d.spotOf(ctx, *a.From)
	if err != nil {
		return nil, fmt.Errorf("from: %w", err)
	}
	to, err := d.spotOf(ctx, *a.To)
	if err != nil {
		return nil, fmt.Errorf("to: %w", err)
	}
	k, err := d.check(ctx, a.checkArgs, d.judgeSpot(ctx, "dropping onto", a.To.Token, to), to.w)
	if err != nil {
		return nil, err
	}
	if err := d.ready(ctx, from); err != nil {
		return k.failed(routePointer, err)
	}
	if err := d.coveredAt(ctx, to); err != nil {
		return k.failed(routePointer, err)
	}
	if err := d.backend.Drag(ctx, linePath(from.x, from.y, to.x, to.y), dragStep, dragHold); err != nil {
		return k.failed(routePointer, fmt.Errorf("drag from %s to %s: %w", from.what, to.what, err))
	}
	return k.wrap(acted(fmt.Sprintf("dragged from %s to %s", from.what, to.what), routePointer)), nil
}

// linePath is a straight drag from one point to another, in steps of about
// dragStepSize pixels and at least dragMinSteps of them, ending exactly on
// the last point.
func linePath(fx, fy, tx, ty int) [][2]int {
	dist := math.Hypot(float64(tx-fx), float64(ty-fy))
	steps := max(dragMinSteps, int(dist/dragStepSize))
	path := make([][2]int, 0, steps+1)
	for i := range steps + 1 {
		f := float64(i) / float64(steps)
		path = append(path, [2]int{fx + int(math.Round(f*float64(tx-fx))), fy + int(math.Round(f*float64(ty-fy)))})
	}
	return path
}

// scrollView turns the wheel over an element or a point.
func (d *Driver) scrollView(ctx context.Context, args json.RawMessage) (*result, error) {
	var a struct {
		pointArgs
		checkArgs
		Direction string `json:"direction"`
		Amount    int    `json:"amount"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"up", "down", "left", "right"}, a.Direction) {
		return nil, fmt.Errorf("direction %q: use up, down, left or right", a.Direction)
	}
	if a.Amount == 0 {
		a.Amount = 3
	}
	if a.Amount < 1 || a.Amount > maxScroll {
		return nil, fmt.Errorf("amount is 1 to %d notches", maxScroll)
	}
	s, err := d.spotOf(ctx, a.pointArgs)
	if err != nil {
		return nil, err
	}
	k, err := d.check(ctx, a.checkArgs, "", s.w)
	if err != nil {
		return nil, err
	}
	if err := d.ready(ctx, s); err != nil {
		return k.failed(routePointer, err)
	}
	if err := d.backend.Scroll(ctx, s.x, s.y, a.Direction, a.Amount); err != nil {
		return k.failed(routePointer, fmt.Errorf("scroll over %s: %w", s.what, err))
	}
	return k.wrap(acted(fmt.Sprintf("scrolled %s %d over %s", a.Direction, a.Amount, s.what), routePointer)), nil
}
