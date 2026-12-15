// Tests for what the Linux backend works out from AT-SPI's answers without
// calling the desktop: roles and states, D-Bus errors, overlaps.

package linux

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// set is a state set with the given bits on.
func set(bits ...int) states {
	var s states
	for _, b := range bits {
		s[b/32] |= 1 << (b % 32)
	}
	return s
}

// TestElementTakesTheDriversRolesAndStates checks that AT-SPI's roles and
// states become the driver's: a button that presses, an editable field, a
// checkbox neither enabled nor sensitive, a label scrolled out of view, a
// progress bar that cannot be set, a password field, a text area, a
// terminal, which Comm Head's guard keeps the agent's keys out of, and
// roles the map does not know, which are groups as on the other systems.
func TestElementTakesTheDriversRolesAndStates(t *testing.T) {
	shown := []int{stVisible, stShowing}
	for _, c := range []struct {
		in       accessible
		role     string
		states   []string
		press    bool
		settable bool
	}{
		{accessible{role: "push button", st: set(append(shown, stEnabled, stSensitive)...), ifaces: map[string]bool{ifAction: true}}, "button", nil, true, false},
		{accessible{role: "text", st: set(append(shown, stEnabled, stEditable, stFocused)...), ifaces: map[string]bool{ifEditable: true, ifText: true}}, "textbox", []string{"focused", "editable"}, false, true},
		{accessible{role: "check box", st: set(append(shown, stChecked)...), ifaces: map[string]bool{ifAction: true}}, "checkbox", []string{"checked", "disabled"}, true, false},
		{accessible{role: "label", st: set(stVisible)}, "text", []string{"offscreen"}, false, false},
		{accessible{role: "progress bar", st: set(shown...), ifaces: map[string]bool{ifValue: true}}, "progressbar", nil, false, false},
		{accessible{role: "slider", st: set(append(shown, stEnabled)...), ifaces: map[string]bool{ifValue: true}}, "slider", nil, false, true},
		{accessible{role: "password text", st: set(append(shown, stEnabled, stEditable)...), ifaces: map[string]bool{ifEditable: true}}, "textbox", []string{"protected", "editable"}, false, true},
		{accessible{role: "entry", st: set(append(shown, stEnabled, stEditable, stMultiLine)...), ifaces: map[string]bool{ifEditable: true}}, "textbox", []string{"editable", "multiline"}, false, true},
		{accessible{role: "combo box", st: set(append(shown, stEnabled, stExpandable)...)}, "combobox", []string{"collapsed"}, false, false},
		{accessible{role: "terminal", st: set(append(shown, stEnabled, stFocused)...), ifaces: map[string]bool{ifText: true}}, "terminal", []string{"focused"}, false, false},
		{accessible{role: "some new role", st: set(shown...)}, "group", nil, false, false},
		{accessible{role: "description list", st: set(shown...)}, "group", nil, false, false},
	} {
		e := element(&c.in)
		if e.Role != c.role || !slices.Equal(e.States, c.states) || e.Press != c.press || e.Settable != c.settable {
			t.Errorf("%s: got %s %v press %v settable %v, want %s %v press %v settable %v",
				c.in.role, e.Role, e.States, e.Press, e.Settable, c.role, c.states, c.press, c.settable)
		}
	}
}

// TestHiddenIsGoneOrNeitherVisibleNorShowing checks which elements a read
// leaves out: a gone one, one neither visible nor showing; but not one
// whose toolkit sets no state at all.
func TestHiddenIsGoneOrNeitherVisibleNorShowing(t *testing.T) {
	for _, c := range []struct {
		s    states
		want bool
	}{
		{set(stDefunct, stVisible), true},
		{set(stEnabled), true},
		{states{}, false},
		{set(stShowing), false},
		{set(stVisible), false},
	} {
		if got := c.s.hidden(); got != c.want {
			t.Errorf("hidden(%v) = %v, want %v", c.s, got, c.want)
		}
	}
}

// TestCallErrGivesTheCoresErrors checks that D-Bus errors, as a value or
// a pointer, become the core's: a gone object or app ErrGone, a missing
// method ErrNoAction, and no reply, or a call's time running out,
// errNoAnswer, which says the app did not answer.
func TestCallErrGivesTheCoresErrors(t *testing.T) {
	for name, want := range map[string]error{
		"org.freedesktop.DBus.Error.UnknownObject":  desktop.ErrGone,
		"org.freedesktop.DBus.Error.ServiceUnknown": desktop.ErrGone,
		"org.freedesktop.DBus.Error.NameHasNoOwner": desktop.ErrGone,
		"org.freedesktop.DBus.Error.UnknownMethod":  desktop.ErrNoAction,
	} {
		if got := callErr(dbus.Error{Name: name}); !errors.Is(got, want) {
			t.Errorf("%s: %v", name, got)
		}
		if got := callErr(dbus.NewError(name, nil)); !errors.Is(got, want) {
			t.Errorf("*%s: %v", name, got)
		}
	}
	for _, err := range []error{dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply"}, fmt.Errorf("call: %w", context.DeadlineExceeded)} {
		if got := callErr(err); !errors.Is(got, errNoAnswer) || !strings.Contains(got.Error(), "did not answer") {
			t.Errorf("%v: %v", err, got)
		}
	}
	if callErr(nil) != nil {
		t.Error("no error became one")
	}
}

// TestOverlapIsTheSharedArea checks the area two rectangles share, and 0
// for two that do not touch.
func TestOverlapIsTheSharedArea(t *testing.T) {
	if got := overlap(desktop.Rect{W: 10, H: 10}, desktop.Rect{X: 5, Y: 5, W: 10, H: 10}); got != 25 {
		t.Errorf("overlap = %d, want 25", got)
	}
	if got := overlap(desktop.Rect{W: 1, H: 1}, desktop.Rect{X: 5, W: 1, H: 1}); got != 0 {
		t.Errorf("overlap of apart rectangles = %d", got)
	}
}
