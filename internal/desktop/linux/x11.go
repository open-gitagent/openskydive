// What the X11 side works out without calling the X server: whether the
// session is Wayland's, the keysym of each key and character, the keyboard
// map's index, a screen picture's pixels, which window a popup belongs
// to, and what a recording reads from RECORD's data and the display's
// authority file, so all of it is tested on any computer.

package linux

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math/bits"
	"strings"
	"unicode/utf8"

	"github.com/jezek/xgb/xproto"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// popupOwner is the listed window a popup belongs to, such as a
// dropdown's open list, which the window list leaves out: the window it
// is transient for, else the front window of its process that is not
// minimised. ws are the windows front to back; false when none is.
func popupOwner(ws []desktop.Window, transient xproto.Window, pid int) (desktop.Window, bool) {
	for _, w := range ws {
		if transient != 0 && w.ID == int64(transient) {
			return w, true
		}
	}
	for _, w := range ws {
		if pid > 0 && w.PID == pid && !w.Minimized {
			return w, true
		}
	}
	return desktop.Window{}, false
}

// waylandSession reports whether the session signed in to Wayland, as env
// (os.Getenv) says. Its X display is then XWayland's, which lists only
// the apps that run on X, takes input only for them and gives pictures
// black where a Wayland app is, each without an error.
func waylandSession(env func(string) string) bool {
	return env("XDG_SESSION_TYPE") == "wayland" || env("WAYLAND_DISPLAY") != ""
}

// namedSyms are the keysyms of the core's named keys (X11's keysymdef.h).
var namedSyms = map[string]xproto.Keysym{
	"enter": 0xff0d, "tab": 0xff09, "escape": 0xff1b, "backspace": 0xff08, "delete": 0xffff,
	"space": 0x20, "up": 0xff52, "down": 0xff54, "left": 0xff51, "right": 0xff53,
	"home": 0xff50, "end": 0xff57, "pageup": 0xff55, "pagedown": 0xff56, "insert": 0xff63,
	"f1": 0xffbe, "f2": 0xffbf, "f3": 0xffc0, "f4": 0xffc1, "f5": 0xffc2, "f6": 0xffc3,
	"f7": 0xffc4, "f8": 0xffc5, "f9": 0xffc6, "f10": 0xffc7, "f11": 0xffc8, "f12": 0xffc9,
}

// modSyms are the keysyms that can press each modifier, the first one the
// keyboard has being used.
var modSyms = map[string][]xproto.Keysym{
	"ctrl":  {0xffe3, 0xffe4},         // Control_L, Control_R
	"shift": {0xffe1, 0xffe2},         // Shift_L, Shift_R
	"alt":   {0xffe9, 0xffea, 0xffe7}, // Alt_L, Alt_R, Meta_L
	"super": {0xffeb, 0xffec},         // Super_L, Super_R
}

// runeSym is a character's keysym: a line break is Enter and a tab Tab,
// Latin-1 is its own keysym, and anything else is the Unicode keysym
// 0x01000000 plus its code point, as "€" is 0x010020ac.
func runeSym(r rune) xproto.Keysym {
	switch r {
	case '\n', '\r':
		return namedSyms["enter"]
	case '\t':
		return namedSyms["tab"]
	}
	if (r >= 0x20 && r <= 0x7e) || (r >= 0xa0 && r <= 0xff) {
		return xproto.Keysym(r)
	}
	return xproto.Keysym(0x01000000 | uint32(r))
}

// typedSyms are the keysyms that type text, one for each character. A
// line break is one Enter however it is written: "\n", "\r", or "\r\n".
func typedSyms(text string) []xproto.Keysym {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	out := make([]xproto.Keysym, 0, len(text))
	for _, r := range text {
		out = append(out, runeSym(r))
	}
	return out
}

// keySym is the keysym of a key as the core spells it: a named key, or one
// character.
func keySym(key string) (xproto.Keysym, error) {
	if s, ok := namedSyms[key]; ok {
		return s, nil
	}
	r, n := utf8.DecodeRuneInString(key)
	if n == len(key) && r != utf8.RuneError {
		return runeSym(r), nil
	}
	return 0, fmt.Errorf("unknown key %q", key)
}

// keymap is the X server's keyboard map: where each keysym is, and the
// keycodes with no keysym at all, which typing borrows for a character the
// layout has no key for.
type keymap struct {
	first  xproto.Keycode
	per    int // keysyms each keycode has
	syms   []xproto.Keysym
	where  map[xproto.Keysym]keyAt
	spares []xproto.Keycode
}

// keyAt is where a keysym is: its keycode, and whether Shift picks it.
type keyAt struct {
	code  xproto.Keycode
	shift bool
}

// newKeymap indexes a keyboard map as GetKeyboardMapping gives it: per
// keysyms for each keycode from first on. Only the first two of each
// keycode's keysyms count, the ones a key gives alone and with Shift; the
// rest belong to other layout groups that typing does not switch to.
func newKeymap(first xproto.Keycode, per int, syms []xproto.Keysym) *keymap {
	km := &keymap{first: first, per: per, syms: syms, where: map[xproto.Keysym]keyAt{}}
	for i := 0; per > 0 && (i+1)*per <= len(syms); i++ {
		code := first + xproto.Keycode(i)
		empty := true
		for level, s := range syms[i*per : (i+1)*per] {
			if s == 0 {
				continue
			}
			empty = false
			if _, seen := km.where[s]; !seen && level <= 1 {
				km.where[s] = keyAt{code: code, shift: level == 1}
			}
		}
		if empty {
			km.spares = append(km.spares, code)
		}
	}
	return km
}

// sym is a keycode's first keysym: the key as it is labelled, Shift
// aside; 0 for a keycode the map does not have.
func (km *keymap) sym(code xproto.Keycode) xproto.Keysym {
	i := (int(code) - int(km.first)) * km.per
	if code < km.first || i >= len(km.syms) {
		return 0
	}
	return km.syms[i]
}

// keyName is a keysym's name as the driver names keys: a named key, a
// number-pad key as its twin, or a Latin-1 character in lower case; "" for
// a modifier's own press or a key the driver has no name for.
func keyName(s xproto.Keysym) string {
	for name, sym := range namedSyms {
		if sym == s {
			return name
		}
	}
	if s == 0xff8d { // KP_Enter
		return "enter"
	}
	if (s > 0x20 && s <= 0x7e) || (s >= 0xa0 && s <= 0xff) {
		return strings.ToLower(string(rune(s)))
	}
	return ""
}

// X's modifier bits in an event's state, as a usual keyboard maps them
// (Mod1 is Alt, Mod4 Super).
const (
	maskShift   = 1
	maskControl = 4
	maskMod1    = 8
	maskMod4    = 0x40
)

// modifiers names the modifiers held in an event's state.
func modifiers(state uint16) []string {
	var out []string
	for _, m := range []struct {
		mask uint16
		name string
	}{{maskControl, "ctrl"}, {maskShift, "shift"}, {maskMod1, "alt"}, {maskMod4, "super"}} {
		if state&m.mask != 0 {
			out = append(out, m.name)
		}
	}
	return out
}

// press is one press RECORD gave: a key or a button, by its keycode or
// button number, where the pointer was and the modifiers held.
type press struct {
	key    bool
	detail byte
	x, y   int
	state  uint16
}

// pressesIn reads the key and button presses among the events of a
// RECORD data reply: each a core event of 32 bytes, its type, its detail,
// the pointer on the screen and the modifiers held.
func pressesIn(body []byte) []press {
	var out []press
	for ; len(body) >= 32; body = body[32:] {
		ev := body[:32]
		p := press{detail: ev[1], x: int(int16(binary.LittleEndian.Uint16(ev[20:]))), y: int(int16(binary.LittleEndian.Uint16(ev[22:]))),
			state: binary.LittleEndian.Uint16(ev[28:])}
		switch ev[0] & 0x7f {
		case xproto.KeyPress:
			p.key = true
		case xproto.ButtonPress:
		default:
			continue
		}
		out = append(out, p)
	}
	return out
}

// cookieIn finds a display's cookie in an authority file's bytes: the
// entry for this host, or a wildcard one, for the display or any. Each
// entry is a family, then the address, display, name and data, each after
// its big-endian length.
func cookieIn(raw []byte, host, display string) (string, []byte) {
	const familyLocal, familyWild = 256, 65535
	for len(raw) >= 2 {
		family := binary.BigEndian.Uint16(raw)
		raw = raw[2:]
		var fields [4][]byte
		for i := range fields {
			if len(raw) < 2 {
				return "", nil
			}
			n := int(binary.BigEndian.Uint16(raw))
			raw = raw[2:]
			if len(raw) < n {
				return "", nil
			}
			fields[i], raw = raw[:n], raw[n:]
		}
		addr, disp, name := string(fields[0]), string(fields[1]), string(fields[2])
		if (family == familyWild || family == familyLocal && addr == host) && (disp == "" || disp == display) && name == "MIT-MAGIC-COOKIE-1" {
			return name, fields[3]
		}
	}
	return "", nil
}

// toRGBA turns a screen picture of 32-bit pixels into RGBA, each channel
// found by the visual's mask for it, so no byte order is assumed. Each row
// is padded to padBits.
func toRGBA(data []byte, w, h, padBits int, msbFirst bool, rm, gm, bm uint32) (*image.RGBA, error) {
	stride := w * 4
	if padBits > 32 {
		stride = (w*32 + padBits - 1) / padBits * padBits / 8
	}
	if len(data) < stride*h {
		return nil, errors.New("the screen's picture is shorter than its size")
	}
	rs, gs, bs := bits.TrailingZeros32(rm), bits.TrailingZeros32(gm), bits.TrailingZeros32(bm)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := data[y*stride : y*stride+w*4]
		out := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for i := 0; i < len(row); i += 4 {
			var p uint32
			if msbFirst {
				p = uint32(row[i])<<24 | uint32(row[i+1])<<16 | uint32(row[i+2])<<8 | uint32(row[i+3])
			} else {
				p = uint32(row[i]) | uint32(row[i+1])<<8 | uint32(row[i+2])<<16 | uint32(row[i+3])<<24
			}
			out[i], out[i+1], out[i+2], out[i+3] = byte((p&rm)>>rs), byte((p&gm)>>gs), byte((p&bm)>>bs), 255
		}
	}
	return img, nil
}
