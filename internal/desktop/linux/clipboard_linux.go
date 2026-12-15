// The clipboard: the driver owns X's CLIPBOARD selection while it holds
// paste_into's text, and hands that text to each app that asks for it.

package linux

import (
	"errors"
	"fmt"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// clipboard holds text on X's CLIPBOARD selection. X keeps no clipboard of
// its own: the selection's owner hands its text to each app that pastes,
// so the driver owns it, through a window of its own on a connection of
// its own, for as long as it holds the text. That connection is opened the
// first time text is set.
type clipboard struct {
	once sync.Once
	err  error // why the clipboard could not start

	mu    sync.Mutex
	c     *xgb.Conn
	win   xproto.Window
	atoms map[string]xproto.Atom
	text  []byte // the text the driver holds the selection for, while it does
}

// clipTargets are what an app may ask the text as (ICCCM): the list of
// these; UTF-8 by its X name, its MIME name, and TEXT, the owner's choice;
// and the mark clipboard managers read as a password manager's copy, which
// they leave out of their history, since the text may be a secret.
var clipTargets = []string{"TARGETS", "UTF8_STRING", "text/plain;charset=utf-8", "TEXT", "x-kde-passwordManagerHint"}

// start opens the clipboard's connection, makes its window and answers
// apps' requests for the text from then on.
func (cb *clipboard) start() {
	c, err := xgb.NewConn()
	if err != nil {
		cb.err = fmt.Errorf("connect to the X display for the clipboard: %w", err)
		return
	}
	atoms := map[string]xproto.Atom{}
	for _, name := range append([]string{"CLIPBOARD"}, clipTargets...) {
		a, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
		if err != nil {
			c.Close()
			cb.err = fmt.Errorf("name the clipboard's atom %s: %w", name, err)
			return
		}
		atoms[name] = a.Atom
	}
	// An unmapped window of the driver's own owns the selection.
	screen := xproto.Setup(c).DefaultScreen(c)
	win, err := xproto.NewWindowId(c)
	if err == nil {
		err = xproto.CreateWindowChecked(c, 0, win, screen.Root, 0, 0, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check()
	}
	if err != nil {
		c.Close()
		cb.err = fmt.Errorf("make the clipboard's window: %w", err)
		return
	}
	cb.mu.Lock()
	cb.c, cb.win, cb.atoms = c, win, atoms
	cb.mu.Unlock()
	go func() {
		for {
			ev, err := c.WaitForEvent()
			if ev == nil && err == nil {
				return // the connection closed
			}
			switch e := ev.(type) {
			case xproto.SelectionRequestEvent:
				cb.answer(e)
			case xproto.SelectionClearEvent:
				cb.cleared()
			}
		}
	}()
}

// cleared drops the text once the driver no longer owns the selection. A
// SelectionClear may be stale: one queued when the driver gave the
// selection up, or another app took it, before the driver took it again
// for new text. So the X server is asked who owns it now, and the text is
// kept while the driver's window still does.
func (cb *clipboard) cleared() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	owner, err := xproto.GetSelectionOwner(cb.c, cb.atoms["CLIPBOARD"]).Reply()
	if err == nil && owner.Owner == cb.win {
		return
	}
	cb.text = nil
}

// set makes the driver the selection's owner, holding text for the apps
// that ask; given "", it gives the selection up if the driver still holds
// it. It never reads what another app put there.
func (cb *clipboard) set(text string) error {
	cb.once.Do(cb.start)
	if cb.err != nil {
		return cb.err
	}
	cb.mu.Lock()
	defer cb.mu.Unlock()
	clip := cb.atoms["CLIPBOARD"]
	if text == "" {
		owner, err := xproto.GetSelectionOwner(cb.c, clip).Reply()
		if cb.text == nil || err != nil || owner.Owner != cb.win {
			return nil // another app's now: not the driver's to empty
		}
		cb.text = nil
		return xproto.SetSelectionOwnerChecked(cb.c, xproto.WindowNone, clip, xproto.TimeCurrentTime).Check()
	}
	// The text goes to an app in one property, without ICCCM's INCR for
	// large transfers, so it must fit in one request.
	if most := int(xproto.Setup(cb.c).MaximumRequestLength)*4 - 64; len(text) > most {
		return fmt.Errorf("the text is %d bytes, more than this X server takes at once (%d): paste it in parts", len(text), most)
	}
	cb.text = []byte(text)
	if err := xproto.SetSelectionOwnerChecked(cb.c, cb.win, clip, xproto.TimeCurrentTime).Check(); err != nil {
		cb.text = nil
		return err
	}
	if owner, err := xproto.GetSelectionOwner(cb.c, clip).Reply(); err != nil || owner.Owner != cb.win {
		cb.text = nil
		return errors.New("another app kept the clipboard")
	}
	return nil
}

// answer hands the driver's text to an app that asks for the selection, as
// one of clipTargets. Anything else, or a selection the driver no longer
// holds, is refused, which ICCCM spells as a notice with no property.
func (cb *clipboard) answer(ev xproto.SelectionRequestEvent) {
	cb.mu.Lock()
	text, atoms := cb.text, cb.atoms
	cb.mu.Unlock()
	prop := ev.Property
	if prop == xproto.AtomNone { // an old client: the target names the property
		prop = ev.Target
	}
	put := func(typ xproto.Atom, format byte, n int, data []byte) {
		xproto.ChangeProperty(cb.c, xproto.PropModeReplace, ev.Requestor, prop, typ, format, uint32(n), data)
	}
	switch t := ev.Target; {
	case text == nil || ev.Selection != atoms["CLIPBOARD"]:
		prop = xproto.AtomNone
	case t == atoms["TARGETS"]:
		data := make([]byte, 4*len(clipTargets))
		for i, name := range clipTargets {
			xgb.Put32(data[4*i:], uint32(atoms[name]))
		}
		put(xproto.AtomAtom, 32, len(clipTargets), data)
	case t == atoms["UTF8_STRING"] || t == atoms["text/plain;charset=utf-8"] || t == atoms["TEXT"]:
		put(atoms["UTF8_STRING"], 8, len(text), text)
	case t == atoms["x-kde-passwordManagerHint"]:
		put(atoms["UTF8_STRING"], 8, len("secret"), []byte("secret"))
	default:
		prop = xproto.AtomNone
	}
	notify := xproto.SelectionNotifyEvent{Time: ev.Time, Requestor: ev.Requestor, Selection: ev.Selection, Target: ev.Target, Property: prop}
	xproto.SendEvent(cb.c, false, ev.Requestor, 0, string(notify.Bytes()))
}

// close closes the clipboard's connection, which gives the selection up.
func (cb *clipboard) close() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.c != nil {
		cb.c.Close()
	}
}
