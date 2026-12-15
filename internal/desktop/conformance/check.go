// The real-desktop check of the check before an action that may submit.

package conformance

import (
	"fmt"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// CheckBeforeSubmit checks expect and _verify on a window with a "Submit"
// button that counts its presses (the window shows "not submitted", then
// "submitted 1", "submitted 2", ...), a "Name" field and a "Remember"
// checkbox. A click on Submit, or Space or Enter on it, whose expect
// differs from the window is refused with nothing done; a click whose
// expect matches goes, with both fields counted as checked; and with
// _verify "required", every click, key, typing or paste that may submit,
// aimed at Submit or at the field, is refused without expect. Each refusal
// is read back: the count does not move and the field keeps its value. It
// leaves the count one higher than it found it.
func CheckBeforeSubmit(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	s := New(t, b)
	read := s.Read(pid, `button "Submit"`)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": "Grace"})
	read = s.Read(pid, `textbox "Name" = "Grace"`)
	n := submissions(read)
	submit := s.Token(read, `button "Submit"`)
	wrong := []any{map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": "Ada"}}
	if a := s.Call("click_element", map[string]any{"element_token": submit, "expect": wrong}); !refused(a) {
		t.Fatalf("a click on Submit whose expect differs was not refused: %s", a.Text)
	}
	for _, key := range []string{"space", "enter"} {
		if a := s.Call("send_key", map[string]any{"element_token": submit, "key": key, "expect": wrong}); !refused(a) {
			t.Fatalf("%s on Submit whose expect differs was not refused: %s", key, a.Text)
		}
	}
	time.Sleep(settle)
	read = s.Read(pid, `textbox "Name" = "Grace"`)
	if submissions(read) != n {
		t.Fatalf("a refused click or key pressed Submit:\n%s", read)
	}

	remember := hasState(read, `checkbox "Remember"`, "checked")
	a := s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Submit"`), "expect": []any{
		map[string]any{"name": "name", "role": "textbox", "value": "Grace"},
		map[string]any{"element_token": s.Token(read, `checkbox "Remember"`), "checked": remember},
	}})
	if a.Structured["checked"] != float64(2) || a.Structured["outward"] != true {
		t.Fatalf("a click on Submit whose expect matches: %s %v", a.Text, a.Structured)
	}
	read = s.Read(pid, fmt.Sprintf(`"submitted %d"`, n+1))

	submit, name := s.Token(read, `button "Submit"`), s.Token(read, `textbox "Name"`)
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"click_element", map[string]any{"element_token": submit}},
		{"send_key", map[string]any{"element_token": submit, "key": "space"}},
		{"send_key", map[string]any{"element_token": submit, "key": "enter"}},
		// keys that send nothing, aimed at Submit, since the driver may
		// click it to give it the focus
		{"send_key", map[string]any{"element_token": submit, "key": "tab"}},
		{"type_keys", map[string]any{"element_token": submit, "text": "x"}},
		{"paste_into", map[string]any{"element_token": submit, "text": "x"}},
		// an Enter in the form's field may submit it as Submit would
		{"send_key", map[string]any{"element_token": name, "key": "enter"}},
		{"type_keys", map[string]any{"element_token": name, "text": "\n"}},
	} {
		c.args["_verify"] = "required"
		if a := s.Call(c.tool, c.args); !refused(a) {
			t.Fatalf("%s %v without expect was not refused: %s", c.tool, c.args, a.Text)
		}
	}
	time.Sleep(settle)
	if read := s.Read(pid, `textbox "Name" = "Grace"`); submissions(read) != n+1 {
		t.Fatalf("a refused click, key or paste pressed Submit:\n%s", read)
	}
}
