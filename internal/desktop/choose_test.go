// Tests for setting a dropdown: its option chosen by name, through its list
// or by keys, and read back.

package desktop

import (
	"slices"
	"strings"
	"testing"
)

// withDropdown adds a "Search By" dropdown to the Notes window, holding
// "Bank Name", whose options show only once it is open, as a web page's
// dropdown does on some systems. Read, it is s1:4.
func withDropdown(f *fake) *fakeDropdown {
	box := &Element{Role: "combobox", Name: "Search By", Value: "Bank Name", Press: true, Ref: "searchby"}
	f.tree.Children = append(f.tree.Children, box)
	f.dropdown = &fakeDropdown{box: box, options: []string{"Bank Name", "Bank Number", "Bank Code"}}
	return f.dropdown
}

// TestADropdownIsChosenThroughItsList checks that fill_field on a dropdown
// opens it, presses the option named by the value, and reads the dropdown
// back, rather than setting its text.
func TestADropdownIsChosenThroughItsList(t *testing.T) {
	f := newFake()
	withDropdown(f)
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Number"})
	if r.IsError || !strings.Contains(r.text(), `chose "Bank Number" in s1:4 (combobox "Search By")`) {
		t.Errorf("fill_field on a dropdown answered %q", r.text())
	}
	if got, want := f.done(), []string{"press searchby", "press option Bank Number"}; !slices.Equal(got, want) {
		t.Errorf("the backend did %v, want %v", got, want)
	}
}

// withPointerDropdown is withDropdown as a Java combo box is: nothing of
// it can be pressed, the backend names its options while it is closed, a
// click on it opens it, and a click on an option in its open list chooses
// that option.
func withPointerDropdown(f *fake) *fakeDropdown {
	dd := withDropdown(f)
	dd.pointerOnly = true
	f.bounds["searchby"] = Rect{X: 120, Y: 180, W: 200, H: 20}
	for i, o := range dd.options {
		f.bounds["option "+o] = Rect{X: 120, Y: 200 + 20*i, W: 200, H: 20}
	}
	f.onClick = func(x, y int) {
		inside := func(r Rect) bool { return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H }
		if inside(f.bounds["searchby"]) {
			dd.toggle()
			return
		}
		for _, o := range dd.options {
			if dd.open && inside(f.bounds["option "+o]) {
				dd.box.Value = o
				dd.toggle()
			}
		}
	}
	return dd
}

// TestADropdownOnlyThePointerWorksIsChosenByIt checks that a dropdown
// nothing of which can be pressed, whose options the backend names while
// it is closed, as a Java combo box's, is opened with the pointer, its
// option clicked once it shows, and read back; and that an option it lacks
// is refused with nothing clicked.
func TestADropdownOnlyThePointerWorksIsChosenByIt(t *testing.T) {
	f := newFake()
	withPointerDropdown(f)
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Nmber"})
	if !r.IsError || !strings.Contains(r.text(), `has no option "Bank Nmber"`) || slices.ContainsFunc(f.done(), func(a string) bool { return strings.HasPrefix(a, "click") }) {
		t.Errorf("fill_field with no such option answered %q; the backend did %v", r.text(), f.done())
	}
	c.read()
	r = c.tool("fill_field", map[string]any{"element_token": "s2:4", "value": "Bank Number"})
	if r.IsError || r.Structured["route"] != routePointer || f.dropdown.box.Value != "Bank Number" {
		t.Fatalf("fill_field on a dropdown only the pointer works answered %q %v", r.text(), r.Structured)
	}
	want := []string{"press searchby", "click 220,190 left 1", "press option Bank Number", "click 220,230 left 1"}
	if got := f.done(); !slices.Equal(got, want) {
		t.Errorf("the backend did %v, want %v", got, want)
	}
}

// TestAnOptionOutOfTheOpenListsViewIsTyped checks that an option among a
// dropdown's options, but not among the rows its open list shows, is typed
// to the dropdown once the list is closed again, as a person picks from a
// long list by typing.
func TestAnOptionOutOfTheOpenListsViewIsTyped(t *testing.T) {
	f := newFake()
	withPointerDropdown(f).rows = 2
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Code"})
	if r.IsError || f.dropdown.box.Value != "Bank Code" {
		t.Fatalf("fill_field on an option out of view answered %q", r.text())
	}
	want := []string{"press searchby", "click 220,190 left 1", "key escape", "focus searchby", "type Bank Code"}
	if got := f.done(); !slices.Equal(got, want) {
		t.Errorf("the backend did %v, want %v", got, want)
	}
}

// TestAnOpenListThatMayShowSomeIsNoReasonToRefuse checks that when the
// backend lists a dropdown's options but this time could not, an option
// the open list does not show is typed, never refused, as the list may
// show only the rows in its view.
func TestAnOpenListThatMayShowSomeIsNoReasonToRefuse(t *testing.T) {
	f := newFake()
	dd := withPointerDropdown(f)
	dd.rows, dd.unlisted = 2, true
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Code"})
	if r.IsError || f.dropdown.box.Value != "Bank Code" || r.Structured["route"] != routeKeyboard {
		t.Errorf("fill_field on an option the open list may hide answered %q %v; the backend did %v", r.text(), r.Structured, f.done())
	}
}

// TestADropdownIsChosenByKeysWhenItsListDoesNotTake checks that when
// pressing the option leaves the dropdown as it was, the option's name is
// typed to the focused dropdown, as a person picks from a list by typing.
func TestADropdownIsChosenByKeysWhenItsListDoesNotTake(t *testing.T) {
	f := newFake()
	withDropdown(f).pressKeeps = true
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Number"})
	if r.IsError || r.Structured["route"] != routeKeyboard {
		t.Errorf("fill_field on a dropdown whose list does not take answered %q %v", r.text(), r.Structured)
	}
	if got := f.done(); !slices.Contains(got, "focus searchby") || !slices.Contains(got, "type Bank Number") {
		t.Errorf("the backend did %v, want the dropdown focused and the option typed", got)
	}
}

// TestADropdownThatTakesNoWayIsRefused checks that when neither its list
// nor keys change the dropdown, fill_field fails saying what it reads and
// which options it has.
func TestADropdownThatTakesNoWayIsRefused(t *testing.T) {
	f := newFake()
	dd := withDropdown(f)
	dd.pressKeeps, dd.typeKeeps = true, true
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Number"})
	want := `chose "Bank Number" in s1:4 (combobox "Search By"), but it reads "Bank Name"; its options: "Bank Name", "Bank Number", "Bank Code"`
	if !r.IsError || !strings.Contains(r.text(), want) {
		t.Errorf("fill_field on a dropdown that takes no way answered %q, want an error saying %q", r.text(), want)
	}
}

// TestADropdownWithoutTheOptionIsLeftAsItWas checks that a value that is
// none of the dropdown's options is refused, naming them, with no option
// pressed and the list closed again.
func TestADropdownWithoutTheOptionIsLeftAsItWas(t *testing.T) {
	f := newFake()
	dd := withDropdown(f)
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Nmber"})
	want := `s1:4 (combobox "Search By") has no option "Bank Nmber"; its options: "Bank Name", "Bank Number", "Bank Code"`
	if !r.IsError || !strings.Contains(r.text(), want) {
		t.Errorf("fill_field with no such option answered %q, want an error saying %q", r.text(), want)
	}
	if got := f.done(); slices.ContainsFunc(got, func(a string) bool { return strings.HasPrefix(a, "press option") }) || dd.open {
		t.Errorf("the backend did %v, and the list is open: %v", got, dd.open)
	}
}

// TestADropdownHoldingTheOptionIsLeftAlone checks that a dropdown already
// showing the option is not opened at all.
func TestADropdownHoldingTheOptionIsLeftAlone(t *testing.T) {
	f := newFake()
	withDropdown(f)
	c := serveFake(t, f)
	c.read()
	r := c.tool("fill_field", map[string]any{"element_token": "s1:4", "value": "Bank Name"})
	if r.IsError || len(f.done()) != 0 {
		t.Errorf("fill_field with the option already shown answered %q; the backend did %v", r.text(), f.done())
	}
}
