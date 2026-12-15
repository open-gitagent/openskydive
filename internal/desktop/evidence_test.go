// Tests for the evidence of the driver's own capture: what the screen
// showed around an action, what the action changed, and the other ways
// to find its element.

package desktop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// studentForm is a window with a form: a labelled field with no name of
// its own, a named field, a checkbox and a Submit button, and a button
// outside the form.
func studentForm(f *fake) {
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "button", Name: "Help", Press: true, Ref: "help"},
		{Role: "form", Name: "Student", Ref: "form", Children: []*Element{
			{Role: "text", Name: "First Name"},
			{Role: "textbox", Settable: true, States: []string{"editable"}, Ref: "first"},
			{Role: "textbox", Name: "Email", Settable: true, States: []string{"editable"}, Ref: "email"},
			{Role: "checkbox", Name: "Sports", Press: true, Ref: "sports"},
			{Role: "button", Name: "Submit", Press: true, Ref: "submit"},
		}},
	}}
	for ref, y := range map[any]int{"help": 60, "first": 100, "email": 130, "sports": 160, "submit": 190} {
		f.bounds[ref] = Rect{X: 120, Y: y, W: 200, H: 20}
	}
}

// TestAClickIsCapturedWithWhatWasAroundIt checks that a click the driver
// captures itself carries the outline of the form its element sits in,
// as a read shows it, and no more of the window; and its element's
// nearest named neighbours, nearest first.
func TestAClickIsCapturedWithWhatWasAroundIt(t *testing.T) {
	f := newFake()
	studentForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 195, Button: "left"}) // Submit
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 1 || got[0].Evidence == nil {
		t.Fatalf("captured %+v", got)
	}
	want := `form "Student"
  text "First Name"
  textbox label "First Name" (editable)
  textbox "Email" (editable)
  checkbox "Sports"
  button "Submit"`
	if got[0].Evidence.Around != want {
		t.Errorf("around:\n%s\nwant\n%s", got[0].Evidence.Around, want)
	}
	if near := got[0].Target.Near; !slices.Equal(near, []string{"Sports", "Email", "First Name"}) {
		t.Errorf("near %q", near)
	}
}

// TestAFieldIsCapturedByItsLabel checks that a field with no name of its
// own, captured by the driver, carries the words of the label before it,
// what was around it, and the change of its value as a line of its
// evidence.
func TestAFieldIsCapturedByItsLabel(t *testing.T) {
	f := newFake()
	studentForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 105, Button: "left"})
	f.person(Input{Key: "a"})
	f.change("first", func(e *Element) { e.Value = "Asha" })
	f.person(Input{Key: "tab"})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 1 || got[0].Kind != protocol.CapturedSet || got[0].Target.Label != "First Name" || got[0].Evidence == nil {
		t.Fatalf("captured %+v", got)
	}
	if e := got[0].Evidence; !strings.HasPrefix(e.Around, `form "Student"`) || !slices.Equal(e.Changes, []string{`~ textbox label "First Name": "" → "Asha"`}) {
		t.Errorf("evidence %+v", e)
	}
}

// TestALookAlikeIsToldApartByWhereItIs checks that of several fields a
// target names alike, as two with no name of their own, the one the
// person was in, where the pointer pressed, gives its label: each is
// then found by its own.
func TestALookAlikeIsToldApartByWhereItIs(t *testing.T) {
	f := newFake()
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "text", Name: "First Name"},
		{Role: "textbox", Settable: true, Ref: "first"},
		{Role: "text", Name: "Last Name"},
		{Role: "textbox", Settable: true, Ref: "last"},
	}}
	f.bounds["first"] = Rect{X: 120, Y: 100, W: 200, H: 20}
	f.bounds["last"] = Rect{X: 120, Y: 130, W: 200, H: 20}
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 135, Button: "left"})
	f.person(Input{Key: "r"})
	f.change("last", func(e *Element) { e.Value = "Rao" })
	f.person(Input{Key: "tab"})
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if len(got) != 1 || got[0].Target.Label != "Last Name" || got[0].Evidence == nil ||
		!slices.Equal(got[0].Evidence.Changes, []string{`~ textbox label "Last Name": "" → "Rao"`}) {
		t.Errorf("captured %+v", got)
	}
}

// TestAClickIsCapturedWithWhatItChanged checks that a click the driver
// captures itself says what it changed once the window settled, a dialog
// that opened, a box ticked, a button gone, without holding up the next
// input, and that the actions still reach a reader in the order they
// were done.
func TestAClickIsCapturedWithWhatItChanged(t *testing.T) {
	f := newFake()
	studentForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	start := time.Now()
	f.person(Input{X: 130, Y: 195, Button: "left"}) // Submit
	if took := time.Since(start); took >= changesAfter {
		t.Errorf("the click took %s to take: its changes held up the next input", took)
	}
	f.mu.Lock()
	form := f.tree.Children[1]
	form.Children[3].States = []string{"checked"}
	form.Children = form.Children[:4] // Submit goes
	f.tree.Children = append(f.tree.Children, &Element{Role: "dialog", Name: "Thanks for submitting the form", Ref: "thanks"})
	f.mu.Unlock()
	f.person(Input{X: 130, Y: 65, Button: "left"}) // Help, at once after
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"click Submit", "click Help"}) {
		t.Fatalf("captured %v", kinds)
	}
	want := []string{`~ checkbox "Sports": "" → "checked"`, `+ dialog "Thanks for submitting the form"`, `- button "Submit"`}
	if e := got[0].Evidence; e == nil || !slices.Equal(e.Changes, want) {
		t.Errorf("the click's evidence %+v, want changes %q", e, want)
	}
	if r := c.tool("stop_recording", map[string]any{}); r.IsError || r.Structured["next"] != float64(2) {
		t.Errorf("stop_recording answered %q, %v", r.text(), r.Structured)
	}
}

// TestStoppingWaitsForTheLastClicksChanges checks that a recording
// stopped right after a click still gives that click, with what it
// changed.
func TestStoppingWaitsForTheLastClicksChanges(t *testing.T) {
	f := newFake()
	studentForm(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 130, Y: 195, Button: "left"})
	f.mu.Lock()
	f.tree.Children = append(f.tree.Children, &Element{Role: "dialog", Name: "Thanks", Ref: "thanks"})
	f.mu.Unlock()
	c.tool("stop_recording", map[string]any{})
	r := c.tool("read_recording", map[string]any{"after": 0})
	if !strings.Contains(r.text(), "1 action captured") {
		t.Fatalf("read_recording answered %q", r.text())
	}
	if got := c.captured(0); len(got) != 1 || got[0].Evidence == nil || !slices.Equal(got[0].Evidence.Changes, []string{`+ dialog "Thanks"`}) {
		t.Errorf("captured %+v", got)
	}
}

// profileCard is a window with a person's picture; resting the pointer on
// it shows a link to their profile under it, as a card's caption does.
func profileCard(f *fake) (picture, link *Element) {
	picture = &Element{Role: "image", Name: "User Avatar", Ref: "avatar"}
	link = &Element{Role: "link", Name: "View profile", Press: true, Ref: "profile"}
	f.tree = &Element{Role: "window", Name: "Notes", Ref: "window", Children: []*Element{
		{Role: "group", Name: "Users", Ref: "users", Children: []*Element{picture}},
		{Role: "button", Name: "Save", Press: true, Ref: "save"},
	}}
	f.bounds["avatar"] = Rect{X: 120, Y: 100, W: 100, H: 100}
	f.bounds["profile"] = Rect{X: 120, Y: 205, W: 100, H: 20}
	f.bounds["save"] = Rect{X: 120, Y: 400, W: 60, H: 20}
	return picture, link
}

// TestAHoverThatShowsWhatIsPressedIsCaptured checks that where the
// system tells the pointer's rests (Windows), a rest on an element that
// made the element pressed next show is captured as a hover on it, before
// the click, with what was around it then; and that a rest before a press
// on what showed already is none.
func TestAHoverThatShowsWhatIsPressedIsCaptured(t *testing.T) {
	f := newFake()
	_, link := profileCard(f)
	c := serveFake(t, f)
	c.tool("start_recording", map[string]any{})
	f.person(Input{X: 150, Y: 150, Rest: true}) // on the picture: the link shows
	f.mu.Lock()
	users := f.tree.Children[0]
	users.Children = append(users.Children, link)
	f.mu.Unlock()
	f.person(Input{X: 150, Y: 210, Rest: true})
	f.person(Input{X: 150, Y: 210, Button: "left"})
	f.person(Input{X: 130, Y: 405, Rest: true})
	f.person(Input{X: 130, Y: 405, Button: "left"}) // Save, there all along
	c.tool("stop_recording", map[string]any{})
	got := c.captured(0)
	if kinds := capturedKinds(got); !slices.Equal(kinds, []string{"hover User Avatar", "click View profile", "click Save"}) {
		t.Fatalf("captured %v", kinds)
	}
	if e := got[0].Evidence; e == nil || !strings.Contains(e.Around, `image "User Avatar"`) || strings.Contains(e.Around, "View profile") {
		t.Errorf("the hover's evidence %+v", e)
	}
}
