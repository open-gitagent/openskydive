// Tests for what the X11 side works out without the X server: keysyms, the
// keyboard map's index, a screen picture's pixels, and what a recording
// reads from RECORD's data and the display's authority file.

package linux

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/jezek/xgb/xproto"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestKeysymsOfCharactersAndKeys checks a character's keysym (Latin-1 as
// itself, the rest as Unicode keysyms, a line break as Enter), that every
// key the core names has one, and that an unknown key is refused.
func TestKeysymsOfCharactersAndKeys(t *testing.T) {
	for r, want := range map[rune]xproto.Keysym{'a': 0x61, 'A': 0x41, 'é': 0xe9, '€': 0x010020ac, '\n': 0xff0d, '\t': 0xff09, 'ж': 0x01000436} {
		if got := runeSym(r); got != want {
			t.Errorf("runeSym(%q) = %#x, want %#x", r, got, want)
		}
	}
	for _, k := range []string{"enter", "f12", "pagedown", "a", "+", "é", "space"} {
		if _, err := keySym(k); err != nil {
			t.Errorf("keySym(%q): %v", k, err)
		}
	}
	if _, err := keySym("hyper"); err == nil {
		t.Error("an unknown key was taken")
	}
	for m, syms := range modSyms {
		if len(syms) == 0 {
			t.Errorf("no keysym presses %s", m)
		}
	}
}

// TestTypedSymsPressEnterForEachLineBreak checks that each line break is
// one Enter, whether written "\n", "\r" or "\r\n", as the other systems
// type it, and that nothing else is dropped.
func TestTypedSymsPressEnterForEachLineBreak(t *testing.T) {
	enter := namedSyms["enter"]
	got := typedSyms("a\r\nb\rc\nd")
	want := []xproto.Keysym{'a', enter, 'b', enter, 'c', enter, 'd'}
	if !slices.Equal(got, want) {
		t.Errorf("typedSyms = %#x, want %#x", got, want)
	}
	if got := typedSyms("\r\r\n"); !slices.Equal(got, []xproto.Keysym{enter, enter}) {
		t.Errorf("a lone \\r then \\r\\n = %#x, want two Enters", got)
	}
}

// TestKeymapFindsKeysAndSpares checks the keyboard map's index: where each
// keysym is and whether Shift picks it, keysyms of other layout groups
// left out, and the keycodes with no keysym kept as spares.
func TestKeymapFindsKeysAndSpares(t *testing.T) {
	// keycode 10: a, A, and á in a second group; 11: =, +; 12: nothing;
	// 13: Control_L; 14: nothing.
	km := newKeymap(10, 3, []xproto.Keysym{0x61, 0x41, 0xe1, 0x3d, 0x2b, 0, 0, 0, 0, 0xffe3, 0, 0, 0, 0, 0})
	for sym, want := range map[xproto.Keysym]keyAt{0x61: {10, false}, 0x41: {10, true}, 0x2b: {11, true}, 0xffe3: {13, false}} {
		if got, ok := km.where[sym]; !ok || got != want {
			t.Errorf("where[%#x] = %v %v, want %v", sym, got, ok, want)
		}
	}
	if _, ok := km.where[0xe1]; ok {
		t.Error("a keysym of another layout group was indexed")
	}
	if !slices.Equal(km.spares, []xproto.Keycode{12, 14}) {
		t.Errorf("spares %v, want [12 14]", km.spares)
	}
}

// TestAKeycodeIsNamedAsTheDriverNamesKeys checks that a recorded key's
// keycode gives its first keysym, named as the driver's keys are: a named
// key, a number-pad key as its twin, a character in lower case, and no
// name for a modifier's own press.
func TestAKeycodeIsNamedAsTheDriverNamesKeys(t *testing.T) {
	// keycode 10: a, A; 11: Return; 12: KP_Enter; 13: Control_L; 14: space.
	km := newKeymap(10, 2, []xproto.Keysym{0x61, 0x41, 0xff0d, 0, 0xff8d, 0, 0xffe3, 0, 0x20, 0})
	for code, want := range map[xproto.Keycode]string{10: "a", 11: "enter", 12: "enter", 13: "", 14: "space", 99: ""} {
		if got := keyName(km.sym(code)); got != want {
			t.Errorf("keycode %d is named %q, want %q", code, got, want)
		}
	}
	if got := modifiers(maskControl | maskShift); !slices.Equal(got, []string{"ctrl", "shift"}) {
		t.Errorf("the modifiers held are %v", got)
	}
}

// TestPressesAreReadFromRecordsData checks that a RECORD data reply's
// events give its key and button presses, each with where the pointer was
// (a key's too, where a mark is made) and the modifiers held, and nothing
// for a release or a motion.
func TestPressesAreReadFromRecordsData(t *testing.T) {
	event := func(typ, detail byte, x, y int16, state uint16) []byte {
		e := make([]byte, 32)
		e[0], e[1] = typ, detail
		binary.LittleEndian.PutUint16(e[20:], uint16(x))
		binary.LittleEndian.PutUint16(e[22:], uint16(y))
		binary.LittleEndian.PutUint16(e[28:], state)
		return e
	}
	body := slices.Concat(event(xproto.ButtonPress, 1, 130, 65, 0), event(xproto.ButtonRelease, 1, 130, 65, 0),
		event(xproto.KeyPress, 11, 140, 70, maskControl), event(xproto.MotionNotify, 0, 5, 5, 0))
	got := pressesIn(body)
	want := []press{{detail: 1, x: 130, y: 65}, {key: true, detail: 11, x: 140, y: 70, state: maskControl}}
	if !slices.Equal(got, want) {
		t.Errorf("presses %+v, want %+v", got, want)
	}
}

// TestTheDisplaysCookieIsFoundInTheAuthorityFile checks that the
// authority file's entry for this host and display, or a wildcard one,
// gives the cookie, and that a file without one gives none.
func TestTheDisplaysCookieIsFoundInTheAuthorityFile(t *testing.T) {
	entry := func(family uint16, addr, disp, name string, data []byte) []byte {
		out := binary.BigEndian.AppendUint16(nil, family)
		for _, f := range [][]byte{[]byte(addr), []byte(disp), []byte(name), data} {
			out = binary.BigEndian.AppendUint16(out, uint16(len(f)))
			out = append(out, f...)
		}
		return out
	}
	raw := slices.Concat(entry(256, "other", "0", "MIT-MAGIC-COOKIE-1", []byte{1}), entry(256, "box", "0", "MIT-MAGIC-COOKIE-1", []byte{2, 3}))
	if name, data := cookieIn(raw, "box", "0"); name != "MIT-MAGIC-COOKIE-1" || !slices.Equal(data, []byte{2, 3}) {
		t.Errorf("the cookie for box:0 is %q %v", name, data)
	}
	if name, _ := cookieIn(raw, "box", "1"); name != "" {
		t.Errorf("display 1 has no entry, yet gave %q", name)
	}
}

// TestToRGBAReadsChannelsByMask checks one pixel in either byte order,
// each channel found by its mask, and that a picture shorter than its
// size is refused.
func TestToRGBAReadsChannelsByMask(t *testing.T) {
	// R=0x11 G=0x22 B=0x33, red in the high byte: 0x00RRGGBB.
	lsb, err := toRGBA([]byte{0x33, 0x22, 0x11, 0x00}, 1, 1, 32, false, 0xff0000, 0xff00, 0xff)
	if err != nil || !slices.Equal(lsb.Pix, []byte{0x11, 0x22, 0x33, 0xff}) {
		t.Fatalf("least significant byte first: %v %v", lsb, err)
	}
	msb, err := toRGBA([]byte{0x00, 0x11, 0x22, 0x33}, 1, 1, 32, true, 0xff0000, 0xff00, 0xff)
	if err != nil || !slices.Equal(msb.Pix, []byte{0x11, 0x22, 0x33, 0xff}) {
		t.Fatalf("most significant byte first: %v %v", msb, err)
	}
	if _, err := toRGBA([]byte{1, 2, 3}, 1, 1, 32, false, 0xff0000, 0xff00, 0xff); err == nil {
		t.Fatal("a short picture was taken")
	}
}

// TestAWaylandSessionIsKnownByItsEnvironment checks that a session signed
// in to Wayland is known, whichever of its two variables says so, so the
// driver refuses it rather than drive XWayland's few windows, and that an
// X11 session, or one that names no type, is not taken for one.
func TestAWaylandSessionIsKnownByItsEnvironment(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"XDG_SESSION_TYPE": "wayland", "DISPLAY": ":0"}, true},
		{map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, true},
		{map[string]string{"XDG_SESSION_TYPE": "x11", "DISPLAY": ":0"}, false},
		{map[string]string{"DISPLAY": ":99"}, false},
	} {
		if got := waylandSession(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("waylandSession(%v) = %v, want %v", c.env, got, c.want)
		}
	}
}

// TestAPopupBelongsToItsWindow checks which listed window a popup, such
// as a dropdown's open list, belongs to: the one it is transient for, else
// the front window of its process, and none when neither is listed.
func TestAPopupBelongsToItsWindow(t *testing.T) {
	ws := []desktop.Window{
		{ID: 7, PID: 300, Title: "Other app"},
		{ID: 5, PID: 200, Title: "Details", Minimized: true},
		{ID: 4, PID: 200, Title: "Fixture"},
		{ID: 3, PID: 200, Title: "Fixture's second window"},
	}
	for _, c := range []struct {
		transient xproto.Window
		pid       int
		want      int64 // 0 for none
	}{
		{3, 200, 3}, // transient for a window behind its process's front one
		{0, 200, 4}, // the front window of its process that is not minimised
		{9, 200, 4}, // transient for a window not listed
		{0, 0, 0},
		{0, 400, 0},
	} {
		w, ok := popupOwner(ws, c.transient, c.pid)
		if got := map[bool]int64{true: w.ID}[ok]; got != c.want {
			t.Errorf("popupOwner(transient %d, pid %d) = %d, %v; want %d", c.transient, c.pid, w.ID, ok, c.want)
		}
	}
}
