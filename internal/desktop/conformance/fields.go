// The real-desktop checks of a field's text: paste_into, fill_file_path in a
// system's file dialogs, highlight_text, a password field's text never read,
// and keys aimed at a focused field.

package conformance

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// shortcut is the system's command shortcut for a key, as send_shortcut
// takes it: Cmd and the key on a Mac, Ctrl and the key elsewhere.
func shortcut(key string) []string {
	if runtime.GOOS == "darwin" {
		return []string{"cmd", key}
	}
	return []string{"ctrl", key}
}

// PasteText checks paste_into on a window's "Name" field: the text, with
// characters beyond ASCII, arrives at once and the field shows it, by the
// keyboard route; and the clipboard is emptied afterwards, so the system's
// own paste keys aimed at the field add nothing. It leaves the field
// holding "Grace Hopper — pasted €5".
func PasteText(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	const pasted = "Grace Hopper — pasted €5"
	s := New(t, b)
	read := s.Read(pid, `textbox "Name"`)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": ""})
	read = s.Read(pid, `~(?m)textbox "Name"( [#.]\S+)*( \(|$)`) // empty: no value on its line
	a := s.OK("paste_into", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "text": pasted})
	if Route(a) != "keyboard" || a.Structured["outward"] != nil {
		t.Fatalf("paste_into the field: %s %v", a.Text, a.Structured)
	}
	read = s.Read(pid, `textbox "Name" = "`+pasted+`"`)
	s.OK("send_shortcut", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "keys": shortcut("v")})
	time.Sleep(settle)
	s.Read(pid, `textbox "Name" = "`+pasted+`"`)
}

// SetFilePath checks fill_file_path in a system's file dialogs, on a window
// whose "Open file" button opens an Open dialog titled "Choose a file", and
// whose "Export" button a Save dialog titled "Save export" that offers a
// name of its own, as an app's Save As offers the document's name; the
// window then says what each chose by the file's name: "opened
// statement.pdf", "saved exported.txt". openField and saveField are the
// lines of each dialog's read that name its file name field. The Open
// dialog takes a file's path and closes. The Save dialog's title holds a
// submit word, so its Enter is refused at _verify "required" without
// expect, the dialog left open, and goes with expect, saving under the
// path given, not the name offered.
func SetFilePath(t *testing.T, b desktop.Backend, pid int, openField, saveField string) {
	t.Helper()
	dir := t.TempDir()
	statement := filepath.Join(dir, "statement.pdf")
	if err := os.WriteFile(statement, []byte("%PDF-1.4\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", statement, err)
	}
	s := New(t, b)
	read := s.Read(pid, `button "Open file"`)
	s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Open file"`)})
	_, dialog := s.Window("Choose a file")
	read = s.readWindow(dialog, openField)
	t.Logf("the Open dialog's read:\n%s", read)
	a := s.OK("fill_file_path", map[string]any{"element_token": s.Token(read, openField), "path": statement})
	if _, open := s.listed(dialog); open || Route(a) != "keyboard" {
		t.Fatalf("fill_file_path in the Open dialog: %s (route %q)", a.Text, Route(a))
	}
	s.Read(pid, `"opened statement.pdf"`)

	read = s.Read(pid, `button "Export"`)
	s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Export"`)})
	_, dialog = s.Window("Save export")
	read = s.readWindow(dialog, saveField)
	field := s.Token(read, saveField)
	exported := filepath.Join(dir, "exported.txt")
	if a := s.Call("fill_file_path", map[string]any{"element_token": field, "path": exported, "_verify": "required"}); !refused(a) {
		t.Fatalf("fill_file_path in the Save dialog without expect was not refused: %s", a.Text)
	}
	time.Sleep(settle)
	if _, open := s.listed(dialog); !open {
		t.Fatal("a refused fill_file_path closed the Save dialog")
	}
	a = s.OK("fill_file_path", map[string]any{"element_token": field, "path": exported, "_verify": "required",
		"expect": []any{map[string]any{"element_token": field}}})
	if _, open := s.listed(dialog); open || a.Structured["outward"] != true || a.Structured["checked"] != float64(1) {
		t.Fatalf("fill_file_path in the Save dialog with expect: %s %v", a.Text, a.Structured)
	}
	s.Read(pid, `"saved exported.txt"`)
}

// SelectText checks highlight_text on a window's "Name" field: the part it
// selects, found by its text or given as characters from start to end, is
// what keys typed to the window then replace. It leaves the field holding
// "Augusta Lovelace".
func SelectText(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	s := New(t, b)
	read := s.Read(pid, `textbox "Name"`)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "value": "Grace Hopper"})
	read = s.Read(pid, `textbox "Name" = "Grace Hopper"`)
	s.OK("highlight_text", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "text": "Hopper"})
	s.OK("type_keys", map[string]any{"pid": pid, "text": "Lovelace"})
	read = s.Read(pid, `textbox "Name" = "Grace Lovelace"`)
	s.OK("highlight_text", map[string]any{"element_token": s.Token(read, `textbox "Name"`), "start": 0, "end": 5})
	s.OK("type_keys", map[string]any{"pid": pid, "text": "Augusta"})
	s.Read(pid, `textbox "Name" = "Augusta Lovelace"`)
}

// ProtectedField checks a window's password field, "Password": text typed
// into it never shows, in the answer or in a read, which gives the field
// no value; and highlight_text on it is refused, as its text is never
// read. It leaves the keyboard focus in the field.
func ProtectedField(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	const secret = "hunter2"
	s := New(t, b)
	read := s.Read(pid, `textbox "Password"`)
	if a := s.OK("type_keys", map[string]any{"element_token": s.Token(read, `textbox "Password"`), "text": secret}); strings.Contains(a.Text, secret) {
		t.Fatalf("typing into the password field answered with its text: %s", a.Text)
	}
	time.Sleep(settle)
	read = s.Read(pid, `textbox "Password"`)
	if strings.Contains(read, secret) || strings.Contains(lineWith(read, `textbox "Password"`), " = ") {
		t.Fatalf("a read shows the password field's text:\n%s", read)
	}
	a := s.Call("highlight_text", map[string]any{"element_token": s.Token(read, `textbox "Password"`), "start": 0, "end": 1})
	if !a.IsError || !strings.Contains(a.Text, "password field") || strings.Contains(a.Text, secret) {
		t.Fatalf("highlight_text in the password field: %s", a.Text)
	}
}

// ChooseOption checks a window's dropdown "Search By", which shows "Bank
// Name", offers "Bank Number" too, and whose app writes "chose" and the
// option on a change: fill_field chooses "Bank Number", the app sees the
// change, and the dropdown reads it; a value that is none of its options
// is refused.
func ChooseOption(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	s := New(t, b)
	read := s.Read(pid, `combobox "Search By"`)
	a := s.Call("fill_field", map[string]any{"element_token": s.Token(read, `combobox "Search By"`), "value": "Bank Number"})
	if a.IsError {
		t.Fatalf("fill_field on the dropdown: %s\nthe window then:\n%s", a.Text, s.Call("read_window", map[string]any{"pid": pid}).Text)
	}
	t.Logf("fill_field on the dropdown: %s (by %s)", a.Text, Route(a))
	read = s.Read(pid, "chose Bank Number")
	if line := lineWith(read, `combobox "Search By"`); !strings.Contains(line, "Bank Number") {
		t.Fatalf("after fill_field the dropdown reads %q", line)
	}
	a = s.Call("fill_field", map[string]any{"element_token": s.Token(read, `combobox "Search By"`), "value": "Bank Nmber"})
	if !a.IsError {
		t.Fatalf("fill_field with a value none of the dropdown's options answered %s", a.Text)
	}
	t.Logf("fill_field with no such option: %s", a.Text)
}

// lineWith is the first line of a read that contains what, or "".
func lineWith(read, what string) string {
	for line := range strings.SplitSeq(read, "\n") {
		if strings.Contains(line, what) {
			return line
		}
	}
	return ""
}

// ReplaceFocused checks keys aimed at a window's text field, named field,
// once it has the keyboard focus: the select-all shortcut aimed at it, then
// text typed into it, replace its value, since aiming the text there again
// keeps the selection; and fill_field on it then replaces the value too. It
// leaves the field holding "Mary Jackson".
func ReplaceFocused(t *testing.T, b desktop.Backend, pid int, field string) {
	t.Helper()
	s := New(t, b)
	box := fmt.Sprintf("textbox %q", field)
	read := s.Read(pid, box)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, box), "value": "Grace Hopper"})
	read = s.Read(pid, box+` = "Grace Hopper"`)
	at := s.Token(read, box)
	s.OK("send_shortcut", map[string]any{"element_token": at, "keys": shortcut("a")})
	s.OK("type_keys", map[string]any{"element_token": at, "text": "Katherine Johnson"})
	read = s.Read(pid, box+` = "Katherine Johnson"`)
	s.OK("fill_field", map[string]any{"element_token": s.Token(read, box), "value": "Mary Jackson"})
	s.Read(pid, box+` = "Mary Jackson"`)
}
