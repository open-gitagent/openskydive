// Tests of the mappings and conversions: roles, window classes, keys,
// UTF-16 text, command lines and rectangles.

package windows

import (
	"slices"
	"testing"
	"unicode/utf16"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestRolesMapToTheDriversNames checks that UI Automation's control types
// and the Java Access Bridge's role names map to the driver's roles, an
// unknown control type to group and an unknown Java role to itself, and
// that Java's states are read whole, spaces within them kept.
func TestRolesMapToTheDriversNames(t *testing.T) {
	for ct, want := range map[int32]string{50000: "button", 50002: "checkbox", 50004: "textbox", 50005: "link", 50019: "tab", 50020: "text", 50031: "button", 50033: "group", 50040: "toolbar", 99999: "group"} {
		if got := controlRole(ct); got != want {
			t.Errorf("controlRole(%d) = %q, want %q", ct, got, want)
		}
	}
	if len(controlRoles) != 41 {
		t.Errorf("%d control types mapped; UI Automation has 41 (50000-50040)", len(controlRoles))
	}
	for s, want := range map[string]string{"push button": "button", "Check Box": "checkbox", "spinbox": "spinbutton", "spin box": "spinbutton", "AWT component": "group", "new thing": "new thing"} {
		if got := javaRole(s); got != want {
			t.Errorf("javaRole(%q) = %q, want %q", s, got, want)
		}
	}
	st := javaStates("enabled,focusable,focused,single line")
	if !st["focused"] || !st["single line"] || st["checked"] || len(st) != 4 {
		t.Fatalf("states %v", st)
	}
}

// TestATablesPartsKeepTheirRoles checks that an element UI Automation
// gives as a data item, a group or a header is read as the part of a table
// it is, by its page's ARIA role or else its MSAA role, and that any other
// ARIA role leaves the control type's role.
func TestATablesPartsKeepTheirRoles(t *testing.T) {
	for _, c := range []struct {
		controlType int32
		aria        string
		msaa        int32
		want        string
	}{
		{50029, "columnheader", 0, "columnheader"}, // a page's th, a data item to UI Automation
		{50029, "gridcell", 0x1d, "gridcell"},      // the page's own role first
		{50029, "Row extra", 0, "row"},             // the first word, in any case
		{50029, "", 0x1d, "cell"},                  // a WinForms grid's cell
		{50033, "", 0x1c, "row"},                   // its row, a group to UI Automation
		{50034, "", 0x19, "columnheader"},          // its column header, a header
		{50000, "button", 0x2b, "button"},          // no part of a table
		{50029, "", 0, "row"},                      // nothing more to go on
	} {
		if got := elementRole(c.controlType, c.aria, c.msaa); got != c.want {
			t.Errorf("elementRole(%d, %q, %#x) = %q, want %q", c.controlType, c.aria, c.msaa, got, c.want)
		}
	}
}

// TestADataItemHoldingAValueAloneIsACell checks that a data item nothing
// else names is a cell when it holds a value and has no elements of its
// own, as a spreadsheet's cell does ("B2" = "INV-1001" in Excel), and a row
// otherwise, as a list's row holding its cells is; and that a role its page
// or its MSAA role gave stays.
func TestADataItemHoldingAValueAloneIsACell(t *testing.T) {
	for _, c := range []struct {
		controlType int32
		aria        string
		msaa        int32
		value       bool
		children    int
		want        string
	}{
		{50029, "", 0, true, 0, "cell"},    // a spreadsheet's cell
		{50029, "", 0, true, 3, "row"},     // a list's row, its cells inside
		{50029, "", 0, false, 0, "row"},    // a row with no value of its own
		{50029, "row", 0, true, 0, "row"},  // its page says it is a row
		{50029, "", 0x1c, true, 0, "row"},  // its MSAA role says so
		{50004, "", 0, true, 0, "textbox"}, // no data item
	} {
		if got := tableRole(c.controlType, c.aria, c.msaa, c.value, c.children); got != c.want {
			t.Errorf("tableRole(%d, %q, %#x, %v, %d) = %q, want %q", c.controlType, c.aria, c.msaa, c.value, c.children, got, c.want)
		}
	}
}

// TestEditControlsAreKnownByTheirClass checks that Win32's edit control
// and WinForms' text box are known as edit controls by their window class,
// in any case, and that a rich edit or another WinForms control is not.
func TestEditControlsAreKnownByTheirClass(t *testing.T) {
	for class, want := range map[string]bool{
		"Edit": true, "EDIT": true, "WindowsForms10.EDIT.app.0.141b42a_r6_ad1": true,
		"WindowsForms10.BUTTON.app.0.141b42a_r6_ad1": false, "RICHEDIT50W": false, "": false,
	} {
		if got := editClass(class); got != want {
			t.Errorf("editClass(%q) = %v", class, got)
		}
	}
}

// TestClassicComboboxesAreKnownByTheirClass checks that Win32's combobox
// and WinForms' built on it are known by their window class, in any case,
// and that the list a combobox drops, a WinForms button and a web page's
// window are not.
func TestClassicComboboxesAreKnownByTheirClass(t *testing.T) {
	for class, want := range map[string]bool{
		"ComboBox": true, "COMBOBOX": true, "WindowsForms10.COMBOBOX.app.0.2ae7912_r9_ad1": true,
		"ComboLBox": false, "WindowsForms10.BUTTON.app.0.141b42a_r6_ad1": false,
		"Chrome_RenderWidgetHostHWND": false, "": false,
	} {
		if got := comboClass(class); got != want {
			t.Errorf("comboClass(%q) = %v", class, got)
		}
	}
}

// TestAFileDialogsNameBoxIsKnownByItsWindows checks that the file name box
// of a system Open or Save dialog, its text box or its combobox, is known
// by the classes of the windows it sits in, as Windows 11 builds the
// dialog, and that a text box of another dialog or of File Explorer, or
// another control of the file dialog, is not.
func TestAFileDialogsNameBoxIsKnownByItsWindows(t *testing.T) {
	inDialog := []string{"FloatNotifySink", "DirectUIHWND", "DUIViewWndClassName", "#32770"}
	for _, c := range []struct {
		classes []string
		want    bool
	}{
		{append([]string{"Edit", "ComboBox"}, inDialog...), true},
		{append([]string{"ComboBox"}, inDialog...), true},
		{append([]string{"Button"}, inDialog...), false},
		{[]string{"Edit", "#32770"}, false},
		{[]string{"Edit", "ComboBox", "ComboBoxEx32", "DUIViewWndClassName", "ShellTabWindowClass", "CabinetWClass"}, false},
		{[]string{"#32770"}, false},
		{nil, false},
	} {
		if got := fileDialogField(c.classes); got != c.want {
			t.Errorf("fileDialogField(%q) = %v", c.classes, got)
		}
	}
}

// TestClassicButtonsAreKnownByTheirClass checks that WinForms' buttons and
// Win32's own are classic buttons, in any case, that only Win32's needs its
// window in front for a posted click, and that other classes, a WinForms
// text box among them, are not buttons.
func TestClassicButtonsAreKnownByTheirClass(t *testing.T) {
	for class, want := range map[string][2]bool{
		"WindowsForms10.BUTTON.app.0.141b42a_r6_ad1": {true, false},
		"windowsforms10.button.app.0.2bf8098_r9_ad1": {true, false},
		"Button": {true, true}, "BUTTON": {true, true},
		"WindowsForms10.EDIT.app.0.141b42a_r6_ad1": {false, false},
		"Chrome_RenderWidgetHostHWND":              {false, false},
		"":                                         {false, false},
	} {
		if classic, toFront := buttonClass(class); classic != want[0] || toFront != want[1] {
			t.Errorf("buttonClass(%q) = %v, %v; want %v, %v", class, classic, toFront, want[0], want[1])
		}
	}
}

// TestKeysAreExtendedWhereWindowsNeedsIt checks that exactly the arrows,
// the editing keys and the Windows key are sent as extended keys, which
// Windows otherwise reads as the number pad's.
func TestKeysAreExtendedWhereWindowsNeedsIt(t *testing.T) {
	extended := []string{"delete", "up", "down", "left", "right", "home", "end", "pageup", "pagedown", "insert"}
	for name, k := range namedKeys {
		if k.ext != slices.Contains(extended, name) {
			t.Errorf("%s: extended %v", name, k.ext)
		}
	}
	if len(namedKeys) != 27 || !modifierKeys["super"].ext || modifierKeys["ctrl"].ext {
		t.Fatalf("keys: %d named, modifiers %v", len(namedKeys), modifierKeys)
	}
}

// TestShiftJoinsModifiersInTheirOrder checks that Shift, added for a
// character that needs it, goes where the core presses it: after Ctrl,
// before Alt and the Windows key, and once.
func TestShiftJoinsModifiersInTheirOrder(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{nil, []string{"shift"}},
		{[]string{"ctrl", "alt"}, []string{"ctrl", "shift", "alt"}},
		{[]string{"shift", "super"}, []string{"shift", "super"}},
	} {
		if got := withShift(c.in); !slices.Equal(got, c.want) {
			t.Errorf("withShift(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestTextBecomesUTF16 checks the UTF-16 text is typed as, with line
// breaks of either kind as one, and the fixed buffers of the Java Access
// Bridge, written without half a surrogate pair and read up to a NUL or
// whole.
func TestTextBecomesUTF16(t *testing.T) {
	if got := textUnits("a\r\nb\rc😀"); !slices.Equal(got, []uint16{'a', '\n', 'b', '\n', 'c', 0xd83d, 0xde00}) {
		t.Fatalf("textUnits %x", got)
	}
	buf := make([]uint16, 4)
	toUTF16("ab😀", buf) // the pair does not fit after "ab" and the NUL, so it is dropped whole
	if got := fromUTF16(buf); got != "ab" {
		t.Fatalf("toUTF16 cut %q (%x)", got, buf)
	}
	if got := fromUTF16([]uint16{'h', 0xe9, 0, 'x'}); got != "hé" {
		t.Fatalf("fromUTF16 %q", got)
	}
	if got := fromUTF16([]uint16{'a', 'b'}); got != "ab" {
		t.Fatalf("a full buffer %q", got)
	}
}

// TestTypingChunksKeepSurrogatePairs checks that text sent in chunks never
// splits a surrogate pair, loses nothing, and counts a pair as one
// character.
func TestTypingChunksKeepSurrogatePairs(t *testing.T) {
	u := textUnits("ab😀c😀")
	got := chunks(u, 3)
	var flat []uint16
	for _, c := range got {
		if len(c) == 0 || len(c) > 3 {
			t.Fatalf("chunk %x", c)
		}
		if last := c[len(c)-1]; last >= 0xd800 && last < 0xdc00 {
			t.Fatalf("a chunk ends in a high surrogate: %x", got)
		}
		flat = append(flat, c...)
	}
	if !slices.Equal(flat, u) {
		t.Fatalf("chunks lost text: %x", got)
	}
	if got := chunks(nil, 4); len(got) != 0 {
		t.Fatalf("empty text %v", got)
	}
	if n := characters(u); n != 5 {
		t.Fatalf("%d characters in ab😀c😀, want 5", n)
	}
}

// TestCommandLinesAreQuotedAndSplit checks that arguments are quoted as
// CommandLineToArgvW reads them back, an argument holding a character
// cmd.exe acts on (& | < > ^ %) quoted too, that a Chromium browser alone gets
// its flags before its urls, and that a launch path splits into its
// program and its arguments.
func TestCommandLinesAreQuotedAndSplit(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{[]string{"https://example.com"}, `https://example.com`},
		{[]string{"a b", ""}, `"a b" ""`},
		{[]string{`say "hi"`}, `"say \"hi\""`},
		{[]string{`C:\dir with space\`}, `"C:\dir with space\\"`},
		{[]string{`a\\"b c`}, `"a\\\\\"b c"`},
		{[]string{`C:\no\space`}, `C:\no\space`},
		{[]string{"https://x.example/?a=1&calc"}, `"https://x.example/?a=1&calc"`},
		{[]string{"a|b", "a<b", "a>b", "a^b", "%PATH%"}, `"a|b" "a<b" "a>b" "a^b" "%PATH%"`},
	} {
		if got := quoteArgs(tc.in); got != tc.want {
			t.Errorf("quoteArgs(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
	// A page opens in a window of its own: given to a browser already
	// running, it would open as a tab of a window another page names.
	if got := launchArgs(`C:\Program Files\Google\Chrome\Application\chrome.exe`, []string{"u"}); len(got) != 6 || got[0] != "--force-renderer-accessibility" || got[4] != "--new-window" || got[5] != "u" {
		t.Fatalf("chrome args %q", got)
	}
	if got := launchArgs(`C:\Program Files (x86)\Microsoft\Edge\Application\MSEDGE.EXE`, nil); len(got) != 4 {
		t.Fatalf("edge args %q", got)
	}
	if got := launchArgs(`C:\Windows\notepad.exe`, nil); len(got) != 0 {
		t.Fatalf("notepad args %q", got)
	}
	for in, want := range map[string][2]string{
		`"C:\Program Files\App\app.exe" --a "b c"`: {`C:\Program Files\App\app.exe`, `--a "b c"`},
		`C:\Tools\app.exe --flag`:                  {`C:\Tools\app.exe`, `--flag`},
		`chrome.EXE --no-first-run x`:              {`chrome.EXE`, `--no-first-run x`},
		`C:\Start Menu\Notes.lnk`:                  {`C:\Start Menu\Notes.lnk`, ``},
		`notepad`:                                  {`notepad`, ``},
		`"C:\open quote`:                           {`C:\open quote`, ``},
	} {
		if f, a := splitCommand(in); f != want[0] || a != want[1] {
			t.Errorf("splitCommand(%s) = %q, %q; want %q, %q", in, f, a, want[0], want[1])
		}
	}
}

// TestLogicalRectanglesMapToPhysical checks that a rectangle a scaled app
// gives in its logical pixels maps to physical ones through its window's
// frame, inside the window or not, and that an unscaled window, or a frame
// that could not be read, leaves it as it is.
func TestLogicalRectanglesMapToPhysical(t *testing.T) {
	// a window at 150%: 1000 logical pixels wide, 1500 physical, its
	// logical corner at 200,100 and its physical one at 300,150
	logical := desktop.Rect{X: 200, Y: 100, W: 1000, H: 600}
	physical := desktop.Rect{X: 300, Y: 150, W: 1500, H: 900}
	for _, c := range []struct{ in, want desktop.Rect }{
		{desktop.Rect{X: 210, Y: 120, W: 40, H: 20}, desktop.Rect{X: 315, Y: 180, W: 60, H: 30}},
		{desktop.Rect{X: 1100, Y: 650, W: 400, H: 100}, desktop.Rect{X: 1650, Y: 975, W: 600, H: 150}}, // runs past the window
		{desktop.Rect{X: 150, Y: 90, W: 100, H: 20}, desktop.Rect{X: 225, Y: 135, W: 150, H: 30}},      // starts before it
	} {
		if got := mapRect(c.in, logical, physical); got != c.want {
			t.Errorf("mapRect(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
	if r := (desktop.Rect{X: 5, Y: 6, W: 7, H: 8}); mapRect(r, physical, physical) != r || mapRect(r, desktop.Rect{}, physical) != r {
		t.Error("an unscaled window, or a frame that could not be read, changed a rectangle")
	}
}

// TestARECTBecomesACornerAndASize checks that Windows' RECT, its four
// edges, becomes the driver's rectangle, a corner and a size.
func TestARECTBecomesACornerAndASize(t *testing.T) {
	if got := (rect{Left: -10, Top: 20, Right: 90, Bottom: 70}).toRect(); got != (desktop.Rect{X: -10, Y: 20, W: 100, H: 50}) {
		t.Fatalf("toRect gave %+v", got)
	}
}

// TestRectanglesIntersect checks where a rectangle overlaps a view, and
// that one wholly outside it, or of no width, overlaps it in an empty
// rectangle.
func TestRectanglesIntersect(t *testing.T) {
	view := desktop.Rect{X: 0, Y: 100, W: 400, H: 300}
	for _, c := range []struct{ in, want desktop.Rect }{
		{desktop.Rect{X: 10, Y: 150, W: 50, H: 20}, desktop.Rect{X: 10, Y: 150, W: 50, H: 20}}, // inside
		{desktop.Rect{X: 10, Y: 90, W: 50, H: 20}, desktop.Rect{X: 10, Y: 100, W: 50, H: 10}},  // half above
		{desktop.Rect{X: 10, Y: 40, W: 50, H: 20}, desktop.Rect{}},                             // scrolled out above
		{desktop.Rect{X: 10, Y: 150, W: 0, H: 20}, desktop.Rect{}},                             // a column of no width
		{desktop.Rect{X: 400, Y: 150, W: 50, H: 20}, desktop.Rect{}},                           // touching the edge
	} {
		got := intersect(c.in, view)
		if got != c.want {
			t.Errorf("intersect(%+v) = %+v, want %+v", c.in, got, c.want)
		}
		if empty(got) != (c.want == desktop.Rect{}) {
			t.Errorf("empty(%+v) = %v", got, empty(got))
		}
	}
}

// TestTheNumberPadAndPunctuationType checks that a number pad's digit and a
// punctuation key are named as the characters they type, so a field filled
// from them is seen as typed into, and that a key that types nothing is not.
func TestTheNumberPadAndPunctuationType(t *testing.T) {
	for vk, want := range map[uint32]string{0x60: "0", 0x69: "9", 0x6e: ".", 0xbd: "-", 0xbe: ".", 0x14: ""} {
		if got := typedChar(vk); got != want {
			t.Errorf("key %#x types %q, want %q", vk, got, want)
		}
	}
}

// TestAnAppsOwnBridgeLoadsOnlyFromAProtectedFolder checks which of a Java
// app's own Java Access Bridges the driver may load: one inside a folder
// only administrators change, whatever its case, never one beside a
// program in the person's own folders, nor one that ".." takes out of
// such a folder.
func TestAnAppsOwnBridgeLoadsOnlyFromAProtectedFolder(t *testing.T) {
	protected := []string{`C:\Program Files`, `C:\Program Files (x86)`, `D:\Java\jdk-21`}
	for path, want := range map[string]bool{
		`C:\Program Files\Oracle\Forms\jre\bin\windowsaccessbridge-64.dll`:      true,
		`c:\program files (x86)\App\bin\windowsaccessbridge-64.dll`:             true,
		`D:\Java\jdk-21\bin\windowsaccessbridge-64.dll`:                         true,
		`C:\Users\ada\Downloads\app\windowsaccessbridge-64.dll`:                 false,
		`C:\Program Files\..\Users\ada\bin\windowsaccessbridge-64.dll`:          false,
		`C:\Program Files Evil\windowsaccessbridge-64.dll`:                      false,
		`C:\Program Files\App\..\..\Temp\bin\windowsaccessbridge-64.dll`:        false,
		`D:\Java\jdk-21-copy\bin\windowsaccessbridge-64.dll`:                    false,
		`\\server\share\Program Files\App\bin\windowsaccessbridge-64.dll`:       false,
		`C:/Program Files/Oracle/Forms/jre/bin/windowsaccessbridge-64.dll`:      true,
		`C:\Program Files\Oracle\Forms\..\Forms\bin\windowsaccessbridge-64.dll`: true,
	} {
		if got := inFolder(path, protected); got != want {
			t.Errorf("inFolder(%s) = %v, want %v", path, got, want)
		}
	}
}

// TestACharacterTypedAsAUnicodeKeyIsNamed checks that a character typed as
// a Unicode key event (VK_PACKET), as the emoji panel, the touch keyboard
// and some remote-desktop clients send, is named as the character, so the
// field it went to is seen as typed into: a line break as Enter, a tab and
// a space by their names, and a character in two halves (an emoji) once,
// on its second half.
func TestACharacterTypedAsAUnicodeKeyIsNamed(t *testing.T) {
	var high uint16
	var got []string
	for _, u := range utf16.Encode([]rune("é✓日 \t\r😀")) {
		got = append(got, packetKey(u, &high))
	}
	want := []string{"é", "✓", "日", "space", "tab", "enter", "", "😀"}
	if !slices.Equal(got, want) {
		t.Errorf("named %q, want %q", got, want)
	}
}

// TestEveryKeyAPersonPressesIsNamed checks that a key reaches a recording
// by the driver's name for it, whatever is held with it, so a shortcut of
// a punctuation key, as Ctrl+Shift+= inserting a sheet's row, is a press
// a run can play: the named keys, the letters and digits, the number pad
// and the punctuation keys; a modifier alone is no key.
func TestEveryKeyAPersonPressesIsNamed(t *testing.T) {
	for vk, want := range map[uint32]string{
		0xbb: "=", 0x6b: "+", 0x24: "home", 0x21: "pageup", 0x7b: "f12", 0x2d: "insert", 0x2e: "delete",
		0x20: "space", 0x41: "a", 0x39: "9", 0x63: "3", 0x10: "", 0x11: "",
	} {
		if got := keyName(vk); got != want {
			t.Errorf("key %#x is named %q, want %q", vk, got, want)
		}
	}
}
