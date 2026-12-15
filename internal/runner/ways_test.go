// Tests for finding a step's element another way when its role and name
// find none, or several: by its id alone, its label, its placeholder, its
// own words, or what is near it.

package runner

import (
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

// TestAnElementIsFoundAnotherWayWhenItsNameFindsNone checks that a step
// whose role and name find no element, or several, finds it by the next
// way that finds exactly one, in order: its id alone, its label, its
// placeholder, its own words, what is near it; that the step's step_done
// says which; and that a way finding several is passed over for the next.
func TestAnElementIsFoundAnotherWayWhenItsNameFindsNone(t *testing.T) {
	form := func() *pretend {
		return newPretend(win(1, "msedge", "Form",
			&item{Role: "text", Name: "Mobile"},
			&item{Token: "*", Role: "textbox", ID: "mobile", Label: "Mobile", Placeholder: "10 digits", Text: "phone"},
			&item{Role: "text", Name: "Filler one"},
			&item{Role: "text", Name: "Filler two"},
			&item{Role: "text", Name: "Filler three"},
			&item{Role: "text", Name: "Filler four"},
			&item{Role: "text", Name: "Date of Birth"},
			&item{Token: "*", Role: "textbox", ID: "dob-2", Label: "Date of Birth", Placeholder: "dd MMM yyyy", Text: "birth"},
			&item{Token: "*", Role: "button", Name: "Go"},
			&item{Token: "*", Role: "button", Name: "Go", Label: "Search"},
		))
	}
	for way, target := range map[string]string{
		"id":          `role: textbox, name: Birth date, id: dob-2`,
		"label":       `role: textbox, name: Birth date, id: gone, label: Date of Birth`,
		"placeholder": `role: textbox, name: Birth date, label: No such label, placeholder: dd MMM yyyy`,
		"text":        `role: textbox, name: Birth date, text: birth`,
		"neighbours":  `role: textbox, name: Birth date, near: [Date of Birth]`,
	} {
		f := form()
		s := run(t, f, workflow(`
  - {id: birth, action: Put the date., set: {window: Form, `+target+`, value: x}}
`), nil, nil)
		if s.outcome != protocol.OutcomeDone || f.windows[0].items[7].Value != "x" {
			t.Errorf("by its %s: ended %s: %s", way, s.outcome, s.why)
			continue
		}
		if got := s.events[len(s.events)-1].Text; !strings.HasPrefix(got+";", protocol.FoundBy+way+";") {
			t.Errorf("by its %s: step_done says %q", way, got)
		}
	}
	f := form()
	s := run(t, f, workflow(`
  - {id: go, action: Search., click: {window: Form, role: button, name: Go, label: Search}}
  - {id: lost, action: Put it., set: {window: Form, role: textbox, name: Birth date, label: Nowhere, near: [Nothing]}}
`), nil, nil)
	same(t, "events", s.lines(), []string{"step_started go", "step_done go", "step_started lost",
		`step_failed lost: no textbox "Birth date" in window "Form"`})
	if got := s.events[1].Text; !strings.HasPrefix(got, protocol.FoundBy+"label") {
		t.Errorf("of two buttons alike, the one by its label: step_done says %q", got)
	}
}

// TestAWayHidingASecretFindsNothing checks that a way of finding that
// holds the mark of a hidden secret is never tried: it is no value, and
// would match whatever else was hidden on the screen. The format refuses
// such a target, so the finder is asked itself.
func TestAWayHidingASecretFindsNothing(t *testing.T) {
	r := &reading{Items: []item{{Token: "s1:1", Role: "textbox", Label: protocol.Hidden, Parent: -1}}}
	if el, by := another(r, workflows.Target{Role: "textbox", Label: protocol.Hidden}); el != nil {
		t.Errorf("found by its %s", by)
	}
	if el, _ := another(r, workflows.Target{Role: "textbox", Near: []string{protocol.Hidden}}); el != nil {
		t.Error("found by a hidden neighbour")
	}
}

// TestAnElementWithNoNameIsKnownByItsLabel checks that a target with no
// name and no id is found by its label first, then its placeholder, then
// its own words, among elements of its role, as a fix that names an
// element by its label writes it.
func TestAnElementWithNoNameIsKnownByItsLabel(t *testing.T) {
	f := newPretend(win(1, "msedge", "Form",
		&item{Token: "*", Role: "textbox", Label: "Mobile", Placeholder: "10 digits"},
		&item{Token: "*", Role: "textbox", Label: "Date of Birth", Placeholder: "dd MMM yyyy"}))
	s := run(t, f, workflow(`
  - {id: birth, action: Put the date., set: {window: Form, role: textbox, label: Date of Birth, value: x}}
  - {id: mobile, action: Put the number., set: {window: Form, role: textbox, placeholder: 10 digits, value: "y"}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone || f.windows[0].items[1].Value != "x" || f.windows[0].items[0].Value != "y" {
		t.Errorf("ended %s: %s", s.outcome, s.why)
	}
	for _, e := range s.events {
		if strings.HasPrefix(e.Text, protocol.FoundBy) {
			t.Errorf("a target named by its label says it was found another way: %q", e.Text)
		}
	}
}

// TestAnIDNamingAnotherControlIsNoWayToFindIt checks that an element
// found by its id alone is not acted on when its role or name differs
// from the step's, as a Log In button whose id became the Log Out
// button's: that way is skipped and the step lost; and that an id is
// still a way for a step that names no element by its name.
func TestAnIDNamingAnotherControlIsNoWayToFindIt(t *testing.T) {
	f := newPretend(win(1, "msedge", "App", &item{Token: "*", Role: "button", Name: "Log Out", ID: "login"}))
	s := run(t, f, workflow(`
  - {id: login, action: Log in., click: {window: App, role: button, name: Log In, id: login}}
`), nil, nil)
	if s.outcome != protocol.OutcomeFailed || len(f.done()) != 0 {
		t.Errorf("a renamed control: ended %s; actions %v", s.outcome, f.done())
	}
	g := newPretend(win(1, "msedge", "App", &item{Token: "*", Role: "textbox", Name: "Search", ID: "q"}))
	s = run(t, g, workflow(`
  - {id: search, action: Search., set: {window: App, role: textbox, label: Find, id: q, value: x}}
`), nil, nil)
	if s.outcome != protocol.OutcomeDone {
		t.Errorf("a step named by its id: ended %s: %s", s.outcome, s.why)
	}
}
