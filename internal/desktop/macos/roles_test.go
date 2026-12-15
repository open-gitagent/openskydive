// Tests for what the macOS backend works out without calling macOS: roles,
// modifier flags, key codes and keys pressed, a picture's scale and text
// spans.

package macos

import (
	"slices"
	"testing"
)

// TestRoleTakesTheSubroleWhenItSaysMore checks that a subrole that says
// more wins over its role, and that a role the maps do not know is a
// group.
func TestRoleTakesTheSubroleWhenItSaysMore(t *testing.T) {
	for _, c := range []struct{ role, sub, want string }{
		{"AXButton", "", "button"},
		{"AXRadioButton", "AXTabButton", "tab"},
		{"AXTextField", "AXSearchField", "searchbox"},
		{"AXCheckBox", "AXSwitch", "switch"},
		{"AXRow", "AXOutlineRow", "treeitem"},
		{"AXButton", "AXCloseButton", "button"},
		{"AXSomethingNew", "", "group"},
	} {
		if got := role(c.role, c.sub); got != c.want {
			t.Errorf("role(%s, %s) = %s, want %s", c.role, c.sub, got, c.want)
		}
	}
	if windowButtons["AXCloseButton"] != "Close" {
		t.Error("the close button has no name")
	}
}

// TestFlagsForNamesEachModifier checks the event flags of modifiers, and
// that a modifier the backend does not know is refused.
func TestFlagsForNamesEachModifier(t *testing.T) {
	if f, ok := flagsFor([]string{"super", "shift"}); !ok || f != flagCommand|flagShift {
		t.Errorf("super+shift = %#x %v", f, ok)
	}
	if _, ok := flagsFor([]string{"hyper"}); ok {
		t.Error("an unknown modifier was taken")
	}
	if f, ok := flagsFor(nil); !ok || f != 0 {
		t.Errorf("no modifiers = %#x %v", f, ok)
	}
}

// TestDownscaleRoundsToWholePixels checks how many pixels make a point: 2
// on a Retina screen, rounded rather than cut, and never below 1.
func TestDownscaleRoundsToWholePixels(t *testing.T) {
	for _, c := range []struct{ iw, ih, w, h, sx, sy int }{
		{1600, 1200, 800, 600, 2, 2},
		{800, 600, 800, 600, 1, 1},
		{801, 599, 800, 600, 1, 1},
		{100, 100, 0, 0, 1, 1},
		{10, 10, 800, 600, 1, 1},
	} {
		if sx, sy := downscale(c.iw, c.ih, c.w, c.h); sx != c.sx || sy != c.sy {
			t.Errorf("downscale(%d,%d,%d,%d) = %d,%d, want %d,%d", c.iw, c.ih, c.w, c.h, sx, sy, c.sx, c.sy)
		}
	}
}

// TestATappedKeyIsNamedAsTheDriverNamesKeys checks that a key the person
// pressed is named as the driver names keys, with the modifiers held in
// the driver's order, and that shift with a character alone, which types
// a capital, is no modifier.
func TestATappedKeyIsNamedAsTheDriverNamesKeys(t *testing.T) {
	for _, c := range []struct {
		code  int
		flags uint64
		key   string
		mods  []string
	}{
		{36, 0, "enter", nil},
		{76, 0, "enter", nil},
		{48, flagShift, "tab", []string{"shift"}},
		{1, flagCommand, "s", []string{"super"}},
		{1, flagShift | flagControl, "s", []string{"ctrl", "shift"}},
		{0, flagShift, "a", nil},
		{63, 0, "", nil}, // the fn key: no name
	} {
		key, mods := tappedKey(c.code, c.flags)
		if key != c.key || !slices.Equal(mods, c.mods) {
			t.Errorf("tappedKey(%d, %#x) = %q %v, want %q %v", c.code, c.flags, key, mods, c.key, c.mods)
		}
	}
	if tappedButton(0) != "left" || tappedButton(1) != "right" || tappedButton(2) != "middle" {
		t.Error("tappedButton names the buttons wrongly")
	}
}

// TestKeyCodesMatchTheUSLayout checks the key table against Carbon's
// kVK_ codes, which pin each key's place on the US layout; that every
// letter has a key; and that no two names share one.
func TestKeyCodesMatchTheUSLayout(t *testing.T) {
	for k, want := range map[string]int{"a": 0, "s": 1, "z": 6, "q": 12, "1": 18, "0": 29, "enter": 36, "tab": 48, "space": 49, "escape": 53, "left": 123, "up": 126, "f1": 122, "f12": 111} {
		if got, ok := keyCodes[k]; !ok || got != want {
			t.Errorf("keyCodes[%q] = %d %v, want %d", k, got, ok, want)
		}
	}
	for c := 'a'; c <= 'z'; c++ {
		if _, ok := keyCodes[string(c)]; !ok {
			t.Errorf("no key for %q", c)
		}
	}
	seen := map[int]string{}
	for k, v := range keyCodes {
		if other, dup := seen[v]; dup {
			t.Errorf("%q and %q share key code %d", k, other, v)
		}
		seen[v] = k
	}
}

// TestStatesShowOnlyWhereTheyMeanSomething checks that collapsed is for
// what opens and editable for what holds typed text.
func TestStatesShowOnlyWhereTheyMeanSomething(t *testing.T) {
	if !expandable["combobox"] || expandable["button"] {
		t.Error("collapsed is for what opens: comboboxes, not buttons")
	}
	if !textRoles["searchbox"] || textRoles["checkbox"] {
		t.Error("editable is for text roles")
	}
}
