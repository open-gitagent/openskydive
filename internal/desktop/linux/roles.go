// What the Linux backend works out without calling the desktop: the
// driver's role and states for each element AT-SPI describes, what a D-Bus
// error means for the core, and how much two rectangles overlap, so all of
// it is tested on any computer.

// Package linux is the desktop driver's backend for Linux desktops on X11.
// AT-SPI, the accessibility service on its own D-Bus bus, reads and acts on
// apps' elements; the X server lists the windows and gives the pointer and
// keyboard (through XTEST), pictures of the screen and the clipboard.
// Wayland is not supported.
package linux

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// The AT-SPI interfaces an element may have, and D-Bus's own for
// properties.
const (
	ifAccessible = "org.a11y.atspi.Accessible"
	ifAction     = "org.a11y.atspi.Action"
	ifComponent  = "org.a11y.atspi.Component"
	ifText       = "org.a11y.atspi.Text"
	ifEditable   = "org.a11y.atspi.EditableText"
	ifValue      = "org.a11y.atspi.Value"
	ifTable      = "org.a11y.atspi.Table"
	ifSelection  = "org.a11y.atspi.Selection"
	ifProps      = "org.freedesktop.DBus.Properties"
)

// callTimeout is how long one AT-SPI call waits on an app, so a hung app
// cannot hang the driver.
const callTimeout = 2 * time.Second

// ref is an element's handle: the bus name of its app and the object's
// path there, such as ":1.42" and "/org/a11y/atspi/accessible/17". It holds
// nothing in the app, so there is nothing to give back.
type ref struct {
	Bus  string
	Path dbus.ObjectPath
}

// AT-SPI's state bits (AtspiStateType in at-spi2-core's atspi-constants.h).
const (
	stChecked    = 4
	stDefunct    = 6
	stEditable   = 7
	stEnabled    = 8
	stExpandable = 9
	stExpanded   = 10
	stFocused    = 12
	stMultiLine  = 17
	stPressed    = 20
	stSelected   = 23
	stSensitive  = 24
	stShowing    = 25
	stVisible    = 30
	stRequired   = 33
	stReadOnly   = 43
)

// states is an element's set of states as GetState gives it: two words of
// bits.
type states [2]uint32

// has reports whether the state with this bit is set.
func (s states) has(bit int) bool { return s[bit/32]&(1<<(bit%32)) != 0 }

// hidden reports an element that is gone, or neither visible nor showing,
// so neither it nor anything inside it is read. A toolkit that sets no
// state at all is taken as visible.
func (s states) hidden() bool {
	return s.has(stDefunct) || (!s.has(stVisible) && !s.has(stShowing) && s != states{})
}

// accessible is what one element's AT-SPI calls gave: its role as AT-SPI
// names it ("push button"), its name, states, interfaces and value.
type accessible struct {
	ref    ref
	role   string
	name   string
	st     states
	ifaces map[string]bool
	value  string
}

// roles maps AT-SPI's role names to the driver's, the ones web
// accessibility uses; a terminal keeps its own, which Comm Head's guard
// reads to keep the agent's keys out of it. GTK's file chooser is a widget inside its dialog,
// whose frame is the dialog itself, so it reads as a group rather than a
// second dialog.
var roles = map[string]string{
	"push button": "button", "toggle button": "button", "push button menu": "button",
	"check box": "checkbox", "radio button": "radio", "combo box": "combobox", "link": "link",
	"menu item": "menuitem", "tearoff menu item": "menuitem", "check menu item": "menuitemcheckbox",
	"radio menu item": "menuitemradio", "menu": "menu", "popup menu": "menu", "menu bar": "menubar",
	"list": "list", "list box": "listbox", "list item": "listitem", "page tab": "tab", "page tab list": "tablist",
	"slider": "slider", "spin button": "spinbutton", "scroll bar": "scrollbar", "switch": "switch",
	"table": "table", "table cell": "cell", "table row": "row", "column header": "columnheader",
	"table column header": "columnheader", "row header": "rowheader", "table row header": "rowheader",
	"tree": "tree", "tree item": "treeitem", "tree table": "treegrid", "heading": "heading",
	"paragraph": "paragraph", "label": "text", "static": "text", "text": "text", "caption": "text",
	"image": "image", "icon": "image", "frame": "window", "window": "window", "dialog": "dialog",
	"alert": "dialog", "file chooser": "group", "color chooser": "dialog", "font chooser": "dialog",
	"document web": "document", "document frame": "document", "document text": "document",
	"tool bar": "toolbar", "status bar": "status", "progress bar": "progressbar", "separator": "separator",
	"tool tip": "tooltip", "entry": "textbox", "password text": "textbox",
	"panel": "group", "filler": "group", "section": "group", "grouping": "group", "form": "group",
	"layered pane": "group", "root pane": "group", "scroll pane": "group", "viewport": "group",
	"split pane": "group", "glass pane": "group", "internal frame": "group", "redundant object": "group",
	"html container": "group", "option pane": "group", "unknown": "group", "landmark": "region", "article": "article",
	"terminal": "terminal",
}

// element is the driver's view of an element AT-SPI described. A role the
// map does not know, such as "description list", is a group, as on the
// other systems. Anything whose text can be edited is a textbox, whatever
// its role, since that is what a person types into.
func element(a *accessible) *desktop.Element {
	role, ok := roles[a.role]
	if !ok {
		role = "group"
	}
	editable := a.ifaces[ifEditable] && a.st.has(stEditable)
	if editable {
		role = "textbox"
	}
	e := &desktop.Element{Role: role, Name: a.name, Value: a.value, Ref: a.ref, Press: a.ifaces[ifAction],
		Settable: editable || (a.ifaces[ifValue] && (role == "slider" || role == "spinbutton"))}
	add := func(s string) { e.States = append(e.States, s) }
	if a.st.has(stFocused) {
		add("focused")
	}
	if a.role == "password text" {
		add("protected")
	}
	if a.st.has(stChecked) {
		add("checked")
	}
	if a.st.has(stPressed) {
		add("pressed")
	}
	if a.st.has(stSelected) {
		add("selected")
	}
	if a.st.has(stExpandable) {
		if a.st.has(stExpanded) {
			add("expanded")
		} else {
			add("collapsed")
		}
	}
	// GTK says enabled, Chromium sensitive; either is enough.
	if desktop.Interactive(role) && !a.st.has(stEnabled) && !a.st.has(stSensitive) {
		add("disabled")
	}
	if editable {
		add("editable")
	}
	if (role == "textbox" || role == "searchbox") && a.st.has(stMultiLine) { // Enter there starts a new line
		add("multiline")
	}
	if a.st.has(stRequired) {
		add("required")
	}
	if a.st.has(stReadOnly) && desktop.Interactive(role) {
		add("readonly")
	}
	// Visible but not showing: scrolled out of its view, so it has no
	// point to click.
	if a.st.has(stVisible) && !a.st.has(stShowing) {
		add("offscreen")
	}
	return e
}

// errNoAnswer is a call its app did not answer within callTimeout.
var errNoAnswer = fmt.Errorf("the app did not answer in %v (it may be busy or hung)", callTimeout)

// callErr turns a failed AT-SPI call's error into the core's: an element
// or app that is gone is ErrGone, and a method the element does not have is
// ErrNoAction. A call its app did not answer in time is errNoAnswer.
func callErr(err error) error {
	if err == nil {
		return nil
	}
	name := ""
	var de dbus.Error
	var dp *dbus.Error
	switch {
	case errors.As(err, &de):
		name = de.Name
	case errors.As(err, &dp):
		name = dp.Name
	}
	switch name {
	case "org.freedesktop.DBus.Error.UnknownObject", "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner":
		return desktop.ErrGone
	case "org.freedesktop.DBus.Error.UnknownMethod", "org.freedesktop.DBus.Error.UnknownInterface":
		return desktop.ErrNoAction
	case "org.freedesktop.DBus.Error.NoReply":
		return errNoAnswer
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errNoAnswer
	}
	return err
}

// overlap is the area two rectangles share, 0 when they do not touch.
func overlap(a, b desktop.Rect) int {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}
