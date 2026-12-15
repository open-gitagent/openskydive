// Key names: every way an agent might write a key or a modifier becomes one
// spelling before a backend sees it.

package desktop

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// namedKeys are the keys with names. Any other key is a single character,
// letters in lower case, since Shift is a modifier.
var namedKeys = map[string]bool{
	"enter": true, "tab": true, "escape": true, "backspace": true, "delete": true,
	"space": true, "up": true, "down": true, "left": true, "right": true,
	"home": true, "end": true, "pageup": true, "pagedown": true, "insert": true,
	"f1": true, "f2": true, "f3": true, "f4": true, "f5": true, "f6": true,
	"f7": true, "f8": true, "f9": true, "f10": true, "f11": true, "f12": true,
}

// keyAliases are other names agents use for the named keys.
var keyAliases = map[string]string{
	"return": "enter", "esc": "escape", "del": "delete", "bksp": "backspace",
	"pgup": "pageup", "page_up": "pageup", "pgdn": "pagedown", "page_down": "pagedown",
	"ins": "insert", "spacebar": "space", "arrowup": "up", "arrowdown": "down",
	"arrowleft": "left", "arrowright": "right", "back_space": "backspace",
}

// modAliases maps every name of a modifier to its one spelling. "super" is
// the Windows key, and Command on a Mac.
var modAliases = map[string]string{
	"ctrl": "ctrl", "control": "ctrl", "ctl": "ctrl", "shift": "shift",
	"alt": "alt", "option": "alt", "opt": "alt",
	"super": "super", "cmd": "super", "command": "super", "win": "super",
	"windows": "super", "meta": "super",
}

// Modifiers are the modifiers' names, in the order they are pressed. A
// backend that adds one keeps this order.
var Modifiers = []string{"ctrl", "shift", "alt", "super"}

// normKey returns a key's one spelling: a named key, or a single printable
// character in lower case.
func normKey(s string) (string, error) {
	if s == " " {
		return "space", nil
	}
	k := strings.TrimSpace(s)
	if utf8.RuneCountInString(k) == 1 {
		r, _ := utf8.DecodeRuneInString(k)
		if !unicode.IsPrint(r) {
			return "", fmt.Errorf("key %q is not printable", s)
		}
		return string(unicode.ToLower(r)), nil
	}
	k = strings.ToLower(k)
	if alias, ok := keyAliases[k]; ok {
		k = alias
	}
	if !namedKeys[k] {
		return "", fmt.Errorf("unknown key %q: use a single character or one of enter, tab, escape, backspace, delete, space, the arrows, home, end, pageup, pagedown, insert, f1 to f12", s)
	}
	return k, nil
}

// normMods returns modifiers in their one spelling, each once, in the order
// they are pressed.
func normMods(in []string) ([]string, error) {
	seen := map[string]bool{}
	for _, s := range in {
		m, ok := modAliases[strings.ToLower(strings.TrimSpace(s))]
		if !ok {
			return nil, fmt.Errorf("unknown modifier %q: use ctrl, shift, alt or super (cmd)", s)
		}
		seen[m] = true
	}
	out := []string{}
	for _, m := range Modifiers {
		if seen[m] {
			out = append(out, m)
		}
	}
	return out, nil
}

// held writes the modifiers held for a key or a click, for an answer:
// " with ctrl+shift", or nothing when none are held.
func held(mods []string) string {
	if len(mods) == 0 {
		return ""
	}
	return " with " + strings.Join(mods, "+")
}

// shortcutParts splits a shortcut into its key and the modifiers held for
// it. The last entry is the key, the others are held. A single entry like
// "ctrl+l" is split on "+"; "ctrl++" is Ctrl with the plus key.
func shortcutParts(keys []string) (string, []string, error) {
	if len(keys) == 1 && keys[0] != "+" && strings.Contains(keys[0], "+") {
		s, plus := strings.CutSuffix(keys[0], "++")
		keys = strings.Split(s, "+")
		if plus {
			keys = append(keys, "+")
		}
	}
	if len(keys) == 0 {
		return "", nil, fmt.Errorf("keys required, like [\"ctrl\", \"l\"]")
	}
	key, err := normKey(keys[len(keys)-1])
	if err != nil {
		return "", nil, err
	}
	mods, err := normMods(keys[:len(keys)-1])
	if err != nil {
		return "", nil, err
	}
	return key, mods, nil
}
