// The mappings and conversions the Windows code uses that call nothing in
// Windows: roles, window classes, keys, UTF-16 text, command lines, app
// names, folders and rectangles. They build and are tested on any
// computer.

package windows

import (
	"math"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// controlRoles maps UI Automation's control types to the driver's roles.
var controlRoles = map[int32]string{
	50000: "button", 50001: "calendar", 50002: "checkbox", 50003: "combobox", 50004: "textbox",
	50005: "link", 50006: "image", 50007: "listitem", 50008: "list", 50009: "menu", 50010: "menubar",
	50011: "menuitem", 50012: "progressbar", 50013: "radio", 50014: "scrollbar", 50015: "slider",
	50016: "spinbutton", 50017: "status", 50018: "tablist", 50019: "tab", 50020: "text", 50021: "toolbar",
	50022: "tooltip", 50023: "tree", 50024: "treeitem", 50025: "group", 50026: "group", 50027: "thumb",
	50028: "grid", 50029: "row", 50030: "document", 50031: "button", 50032: "window", 50033: "group",
	50034: "header", 50035: "columnheader", 50036: "table", 50037: "titlebar", 50038: "separator",
	50039: "group", 50040: "toolbar",
}

// controlRole is a control type's role, or group for one Windows added
// after these.
func controlRole(t int32) string {
	if r, ok := controlRoles[t]; ok {
		return r
	}
	return "group"
}

// ariaTableRoles are the ARIA roles of a table's parts, which are the
// driver's roles too. Chromium gives a page's rows, cells and column
// headers all as data items, so a page's own role tells them apart.
var ariaTableRoles = map[string]bool{"row": true, "cell": true, "gridcell": true, "columnheader": true, "rowheader": true}

// msaaTableRoles maps the older accessibility layer's (MSAA's) roles for a
// table's parts to the driver's: ROLE_SYSTEM_COLUMNHEADER, ROWHEADER, ROW
// and CELL. UI Automation reads a WinForms grid through that layer and
// gives its rows as groups, its cells as data items and its column
// headers as headers.
var msaaTableRoles = map[int32]string{0x19: "columnheader", 0x1a: "rowheader", 0x1c: "row", 0x1d: "cell"}

// elementRole is the role of an element read through UI Automation: the
// part of a table its page (its ARIA role, the first word of it) or its
// older accessibility layer (its MSAA role) says it is, else its control
// type's role.
func elementRole(controlType int32, aria string, msaa int32) string {
	if f := strings.Fields(strings.ToLower(aria)); len(f) > 0 && ariaTableRoles[f[0]] {
		return f[0]
	}
	if r, ok := msaaTableRoles[msaa]; ok {
		return r
	}
	return controlRole(controlType)
}

// tableRole is elementRole once the element's own elements are known: a
// data item that neither its page nor its MSAA role names is a cell when
// it holds a value and has no elements of its own, as a spreadsheet's cell
// does (Excel's "B2" = "INV-1001"), and a row otherwise, whose cells are
// its children, as a list's row is.
func tableRole(controlType int32, aria string, msaa int32, value bool, children int) string {
	f := strings.Fields(strings.ToLower(aria))
	named := len(f) > 0 && ariaTableRoles[f[0]] || msaaTableRoles[msaa] != ""
	if controlType == 50029 && !named && value && children == 0 {
		return "cell"
	}
	return elementRole(controlType, aria, msaa)
}

// editClass reports whether a window class is Win32's edit control, or
// WinForms' text box built on it (WindowsForms10.EDIT.…), both of which
// take the edit control's messages.
func editClass(class string) bool {
	return strings.EqualFold(class, "Edit") || strings.HasPrefix(strings.ToUpper(class), "WINDOWSFORMS10.EDIT.")
}

// comboClass reports whether a window class is a classic combobox:
// Win32's (ComboBox), or WinForms' built on it (WindowsForms10.COMBOBOX.…),
// both of which take the combobox's messages. The list a combobox drops is
// a window of its own (ComboLBox), which takes none of them.
func comboClass(class string) bool {
	return strings.EqualFold(class, "ComboBox") || strings.HasPrefix(strings.ToUpper(class), "WINDOWSFORMS10.COMBOBOX.")
}

// fileDialogField reports whether a window is the file name box of a
// system Open or Save dialog, its text box or its combobox, by the classes
// of the window and of the windows it sits in, its own first and its
// top-level window last. Windows builds that box as a combobox inside the
// dialog's item view (DUIViewWndClassName) inside a dialog (#32770); File
// Explorer's item view sits in a window of its own (CabinetWClass).
func fileDialogField(classes []string) bool {
	if len(classes) < 2 || !editClass(classes[0]) && !comboClass(classes[0]) || classes[len(classes)-1] != "#32770" {
		return false
	}
	return slices.Contains(classes, "DUIViewWndClassName")
}

// buttonClass reports whether a window class is a classic button, pressed
// by posting it BM_CLICK rather than through UI Automation: WinForms'
// buttons, check boxes and radio buttons (WindowsForms10.BUTTON.…), whose
// UI Automation press runs the click inside the call, so a click that
// opens a modal dialog would hold the driver until the dialog closed; and
// Win32's own (Button). toFront reports a button that takes BM_CLICK as a
// press and release of the mouse, which Windows says may fail in a window
// that is not active, so its window comes to the front first: Win32's
// does, while WinForms runs BM_CLICK as its own click.
func buttonClass(class string) (classic, toFront bool) {
	switch {
	case strings.HasPrefix(strings.ToUpper(class), "WINDOWSFORMS10.BUTTON."):
		return true, false
	case strings.EqualFold(class, "Button"):
		return true, true
	}
	return false, false
}

// javaRoles maps the Java Access Bridge's English role names to the
// driver's roles. Some arrive as the bundle's keys ("spinbox") and others
// as the header spells them ("spin box"), so both are listed, in lower
// case.
var javaRoles = map[string]string{
	"push button": "button", "toggle button": "button", "check box": "checkbox", "radio button": "radio",
	"combo box": "combobox", "text": "textbox", "password text": "textbox", "list": "list", "list item": "listitem",
	"page tab": "tab", "page tab list": "tablist", "menu": "menu", "menu item": "menuitem", "menu bar": "menubar",
	"popup menu": "menu", "label": "text", "panel": "group", "frame": "window", "dialog": "dialog", "window": "window",
	"internal frame": "group", "table": "table", "tree": "tree", "slider": "slider", "spinbox": "spinbutton",
	"spin box": "spinbutton", "scroll pane": "group", "scroll bar": "scrollbar", "viewport": "group",
	"root pane": "group", "layered pane": "group", "glass pane": "group", "separator": "separator",
	"tool bar": "toolbar", "tool tip": "tooltip", "progress bar": "progressbar", "progress monitor": "progressbar",
	"split pane": "group", "option pane": "dialog", "desktop pane": "group", "canvas": "image", "filler": "group",
	"column header": "columnheader", "row header": "rowheader", "unknown": "group", "swing component": "group",
	"awt component": "group", "html container": "document", "hyperlink": "link", "icon": "image",
	"statusbar": "status", "status bar": "status", "groupbox": "group", "group box": "group",
	"dateeditor": "textbox", "date editor": "textbox", "fontchooser": "dialog", "font chooser": "dialog",
	"paragraph": "paragraph", "header": "group", "footer": "group", "editbar": "textbox", "ruler": "group",
	"heading": "heading",
}

// javaRole is the driver's role for a Java role name. One it does not know
// passes through in lower case.
func javaRole(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if r, ok := javaRoles[s]; ok {
		return r
	}
	return s
}

// javaStates reads a Java element's English states, names joined by
// commas. No spaces are added around them, and "single line" has one of
// its own.
func javaStates(s string) map[string]bool {
	out := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out[p] = true
		}
	}
	return out
}

// vkey is a key's virtual-key code, and whether it is an extended key: the
// arrows, the editing keys beside them, and the Windows key. Those need
// KEYEVENTF_EXTENDEDKEY, or Windows reads them as the number pad's.
type vkey struct {
	vk  uint16
	ext bool
}

// typedChars are the characters of the number pad's keys and the
// punctuation keys, as a US keyboard types them. A shortcut of one is
// played on the same key of a US layout; on another, the key that types
// the character there.
var typedChars = map[uint32]string{
	0x6a: "*", 0x6b: "+", 0x6d: "-", 0x6e: ".", 0x6f: "/",
	0xba: ";", 0xbb: "=", 0xbc: ",", 0xbd: "-", 0xbe: ".", 0xbf: "/", 0xc0: "`", 0xdb: "[", 0xdc: "\\", 0xdd: "]", 0xde: "'",
}

// keyName is the core's name for a virtual key, whatever is held with
// it: a named key ("enter"), a letter or a digit, or the character a
// number pad's key or a punctuation key types (typedChar); "" for any
// other, such as a modifier.
func keyName(vk uint32) string {
	for name, k := range namedKeys {
		if uint32(k.vk) == vk {
			return name
		}
	}
	if vk >= '0' && vk <= '9' || vk >= 'A' && vk <= 'Z' {
		return strings.ToLower(string(rune(vk)))
	}
	return typedChar(vk)
}

// typedChar is the character a key with no name types, a number pad's
// digit among them, or "" for one that types none.
func typedChar(vk uint32) string {
	if vk >= 0x60 && vk <= 0x69 { // the number pad's 0 to 9
		return string(rune('0' + vk - 0x60))
	}
	return typedChars[vk]
}

// packetKey is the core's name for a character typed as a Unicode key
// event, given as its UTF-16 unit: "enter" for a line break, "tab",
// "space", or the character itself; "" for another control character. A
// character beyond the first 65536, as an emoji, comes in two halves:
// high keeps the first between calls, which gives "", and the second
// gives the character.
func packetKey(unit uint16, high *uint16) string {
	switch {
	case utf16.IsSurrogate(rune(unit)) && unit < 0xdc00:
		*high = unit
		return ""
	case utf16.IsSurrogate(rune(unit)):
		r := utf16.DecodeRune(rune(*high), rune(unit))
		*high = 0
		if r == utf8.RuneError {
			return ""
		}
		return string(r)
	}
	*high = 0
	switch unit {
	case '\r', '\n':
		return "enter"
	case '\t':
		return "tab"
	case ' ':
		return "space"
	}
	if !unicode.IsPrint(rune(unit)) {
		return ""
	}
	return string(rune(unit))
}

// namedKeys are the keys the core names, by its names for them.
var namedKeys = map[string]vkey{
	"enter": {0x0d, false}, "tab": {0x09, false}, "escape": {0x1b, false}, "backspace": {0x08, false},
	"delete": {0x2e, true}, "space": {0x20, false}, "up": {0x26, true}, "down": {0x28, true},
	"left": {0x25, true}, "right": {0x27, true}, "home": {0x24, true}, "end": {0x23, true},
	"pageup": {0x21, true}, "pagedown": {0x22, true}, "insert": {0x2d, true},
	"f1": {0x70, false}, "f2": {0x71, false}, "f3": {0x72, false}, "f4": {0x73, false},
	"f5": {0x74, false}, "f6": {0x75, false}, "f7": {0x76, false}, "f8": {0x77, false},
	"f9": {0x78, false}, "f10": {0x79, false}, "f11": {0x7a, false}, "f12": {0x7b, false},
}

// modifierKeys are the modifiers the core names, by its names for them.
var modifierKeys = map[string]vkey{
	"ctrl": {0x11, false}, "shift": {0x10, false}, "alt": {0x12, false}, "super": {0x5b, true},
}

// withShift adds Shift to modifiers the core gave, keeping the order the
// core presses them in.
func withShift(mods []string) []string {
	var out []string
	for _, m := range desktop.Modifiers {
		if m == "shift" || slices.Contains(mods, m) {
			out = append(out, m)
		}
	}
	return out
}

// textUnits is the UTF-16 that text is typed as. A carriage return before
// a line break is dropped, and a lone one becomes a line break, since a
// line break is typed as the Enter key.
func textUnits(text string) []uint16 {
	var out []uint16
	rs := []rune(text)
	for i, r := range rs {
		switch {
		case r == '\r' && i+1 < len(rs) && rs[i+1] == '\n':
			continue
		case r == '\r':
			out = append(out, '\n')
		default:
			out = utf16.AppendRune(out, r)
		}
	}
	return out
}

// characters counts the characters in UTF-16 text: a surrogate pair is
// one.
func characters(units []uint16) int {
	n := 0
	for _, u := range units {
		if u < 0xdc00 || u > 0xdfff {
			n++
		}
	}
	return n
}

// chunks splits UTF-16 text into runs of at most n units, one SendInput
// each, never between the two halves of a surrogate pair.
func chunks(units []uint16, n int) [][]uint16 {
	var out [][]uint16
	for len(units) > 0 {
		k := min(n, len(units))
		if k < len(units) && k > 1 && utf16.IsSurrogate(rune(units[k-1])) && units[k-1] < 0xdc00 {
			k-- // a high surrogate goes with its low one
		}
		out = append(out, units[:k])
		units = units[k:]
	}
	return out
}

// fromUTF16 reads a UTF-16 buffer up to its first NUL, or whole when it
// has none.
func fromUTF16(b []uint16) string {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return string(utf16.Decode(b))
}

// toUTF16 copies s into a fixed buffer and ends it with a NUL, cutting s
// to fit but never between the two halves of a surrogate pair.
func toUTF16(s string, buf []uint16) {
	u := utf16.Encode([]rune(s))
	n := min(len(u), len(buf)-1)
	if n > 0 && n < len(u) && utf16.IsSurrogate(rune(u[n-1])) && u[n-1] < 0xdc00 {
		n--
	}
	copy(buf, u[:n])
	buf[n] = 0
}

// chromiumExes are the Chromium browsers started with flags of their own.
// Chromium builds a page's elements only when a reader asks for them, and
// stops drawing, and showing to readers, a page it thinks is hidden.
var chromiumExes = map[string]bool{
	"chrome.exe": true, "msedge.exe": true, "brave.exe": true, "vivaldi.exe": true, "opera.exe": true,
	"chromium.exe": true, "thorium.exe": true, "iridium.exe": true, "browser.exe": true, "arc.exe": true,
}

// chromiumFlags turn a Chromium browser's page elements on, and its
// throttling of hidden pages off.
var chromiumFlags = []string{
	"--force-renderer-accessibility",
	"--disable-backgrounding-occluded-windows",
	"--disable-renderer-backgrounding",
	"--disable-features=CalculateNativeWinOcclusion",
}

// launchArgs are the arguments an app is started with: its urls, after
// the flags a Chromium browser needs. A Chromium browser opens the urls in
// a window of their own: one already running would open them as tabs of
// the window it last used, which another page names, as its tab in front.
func launchArgs(exe string, urls []string) []string {
	var args []string
	if chromiumExes[strings.ToLower(baseName(exe))] {
		args = append(args, chromiumFlags...)
		if len(urls) > 0 {
			args = append(args, "--new-window")
		}
	}
	return append(args, urls...)
}

// quoteArgs joins arguments into a Windows command line, quoted by the
// rules CommandLineToArgvW reads them back with. An argument holding a
// character cmd.exe acts on (& | < > ^ %) is quoted too, so a page's
// address such as "https://x/?a=1&calc" stays one argument should a
// launcher hand the line to cmd.exe.
func quoteArgs(args []string) string {
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		if a != "" && !strings.ContainsAny(a, " \t\n\v\"&|<>^%") {
			b.WriteString(a)
			continue
		}
		b.WriteByte('"')
		slashes := 0
		for _, c := range a {
			switch c {
			case '\\':
				slashes++
				continue
			case '"':
				b.WriteString(strings.Repeat(`\`, 2*slashes+1))
			default:
				b.WriteString(strings.Repeat(`\`, slashes))
			}
			slashes = 0
			b.WriteRune(c)
		}
		b.WriteString(strings.Repeat(`\`, 2*slashes))
		b.WriteByte('"')
	}
	return b.String()
}

// splitCommand splits a launch path into its program and the arguments
// after it. The program is the quoted part ("C:\Program Files\App\app.exe"
// --flag), or the path up to its .exe, .lnk, .bat or .cmd, or else the
// whole.
func splitCommand(s string) (file, args string) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, `"`); ok {
		if i := strings.Index(rest, `"`); i >= 0 {
			return rest[:i], strings.TrimSpace(rest[i+1:])
		}
		return rest, ""
	}
	low := strings.ToLower(s)
	for _, ext := range []string{".exe ", ".lnk ", ".bat ", ".cmd "} {
		if i := strings.Index(low, ext); i >= 0 {
			return s[:i+len(ext)-1], strings.TrimSpace(s[i+len(ext):])
		}
	}
	return s, ""
}

// inFolder reports whether a Windows path lies inside one of folders,
// compared as Windows compares paths: in any case, and after "..", so
// "C:\Program Files\..\Users" is not inside "C:\Program Files", nor is
// "C:\Program Files Evil".
func inFolder(p string, folders []string) bool {
	clean := func(s string) string { return path.Clean(strings.ToLower(strings.ReplaceAll(s, `\`, "/"))) }
	p = clean(p)
	return slices.ContainsFunc(folders, func(f string) bool { return strings.HasPrefix(p, clean(f)+"/") })
}

// baseName is the last part of a path written with backslashes or
// slashes.
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// toRect is a RECT as the driver gives a rectangle: its top-left corner
// and its size.
func (r rect) toRect() desktop.Rect {
	return desktop.Rect{X: int(r.Left), Y: int(r.Top), W: int(r.Right - r.Left), H: int(r.Bottom - r.Top)}
}

// mapRect maps r from one frame's coordinates to another's: a window's
// frame as its app measures it, in its own logical pixels, and as the
// screen does, in physical ones.
func mapRect(r, from, to desktop.Rect) desktop.Rect {
	if from.W <= 0 || from.H <= 0 {
		return r
	}
	sx, sy := float64(to.W)/float64(from.W), float64(to.H)/float64(from.H)
	x := func(v int) int { return to.X + int(math.Round(float64(v-from.X)*sx)) }
	y := func(v int) int { return to.Y + int(math.Round(float64(v-from.Y)*sy)) }
	x0, y0 := x(r.X), y(r.Y)
	return desktop.Rect{X: x0, Y: y0, W: x(r.X+r.W) - x0, H: y(r.Y+r.H) - y0}
}

// intersect is where two rectangles overlap, or an empty rectangle when
// they do not.
func intersect(a, b desktop.Rect) desktop.Rect {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return desktop.Rect{}
	}
	return desktop.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// empty reports whether a rectangle covers no pixel.
func empty(r desktop.Rect) bool { return r.W <= 0 || r.H <= 0 }
