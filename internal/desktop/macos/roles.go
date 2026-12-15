// What the macOS backend works out without calling macOS: the driver's role
// for each Accessibility role, key codes and modifier flags and the keys a
// person pressed, and the size of a picture, so all of it is tested on any
// computer.

// Package macos is the desktop driver's backend for macOS: the
// Accessibility API reads and acts on apps' elements, Quartz events are the
// pointer and keyboard, and screencapture takes pictures. It runs with the
// Accessibility and Screen Recording permissions of the app that starts
// the driver.
package macos

import (
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// roles maps the Accessibility API's roles to the driver's.
var roles = map[string]string{
	"AXApplication":        "application",
	"AXWindow":             "window",
	"AXSheet":              "dialog",
	"AXDrawer":             "group",
	"AXButton":             "button",
	"AXMenuButton":         "button",
	"AXDisclosureTriangle": "button",
	"AXPopUpButton":        "combobox",
	"AXComboBox":           "combobox",
	"AXCheckBox":           "checkbox",
	"AXRadioButton":        "radio",
	"AXTextField":          "textbox",
	"AXTextArea":           "textbox",
	"AXSecureTextField":    "textbox",
	"AXStaticText":         "text",
	"AXHeading":            "heading",
	"AXLink":               "link",
	"AXImage":              "image",
	"AXSlider":             "slider",
	"AXIncrementor":        "spinbutton",
	"AXProgressIndicator":  "progressbar",
	"AXBusyIndicator":      "progressbar",
	"AXLevelIndicator":     "progressbar",
	"AXMenuBar":            "menubar",
	"AXMenuBarItem":        "menuitem",
	"AXMenu":               "menu",
	"AXMenuItem":           "menuitem",
	"AXToolbar":            "toolbar",
	"AXTabGroup":           "tablist",
	"AXTable":              "table",
	"AXOutline":            "tree",
	"AXBrowser":            "tree",
	"AXList":               "list",
	"AXRow":                "row",
	"AXColumn":             "column",
	"AXCell":               "cell",
	"AXWebArea":            "document",
	"AXScrollArea":         "group",
	"AXSplitGroup":         "group",
	"AXGroup":              "group",
	"AXLayoutArea":         "group",
	"AXSplitter":           "separator",
	"AXScrollBar":          "scrollbar",
	"AXValueIndicator":     "thumb",
	"AXDateField":          "textbox",
	"AXColorWell":          "button",
	"AXRuler":              "group",
	"AXGrowArea":           "group",
	"AXRelevanceIndicator": "progressbar",
	"AXHelpTag":            "tooltip",
	"AXDockItem":           "button",
}

// subroles are the subroles that say more than their role: a radio button
// whose subrole is a tab button is a tab.
var subroles = map[string]string{
	"AXSearchField":        "searchbox",
	"AXTabButton":          "tab",
	"AXSwitch":             "switch",
	"AXToggle":             "switch",
	"AXSecureTextField":    "textbox",
	"AXCloseButton":        "button",
	"AXMinimizeButton":     "button",
	"AXZoomButton":         "button",
	"AXFullScreenButton":   "button",
	"AXOutlineRow":         "treeitem",
	"AXTableRow":           "row",
	"AXDialog":             "dialog",
	"AXSystemDialog":       "dialog",
	"AXStandardWindow":     "window",
	"AXFloatingWindow":     "window",
	"AXDescriptionList":    "list",
	"AXContentList":        "list",
	"AXDefinitionList":     "list",
	"AXLandmarkNavigation": "group",
}

// role is the driver's role for an element: its subrole's when that says
// more, else its role's, else "group" for a role the maps do not know.
func role(r, sub string) string {
	if s, ok := subroles[sub]; ok {
		return s
	}
	if s, ok := roles[r]; ok {
		return s
	}
	return "group"
}

// windowButtons name a title bar's buttons, which AppKit leaves untitled.
var windowButtons = map[string]string{"AXCloseButton": "Close", "AXMinimizeButton": "Minimize", "AXZoomButton": "Zoom", "AXFullScreenButton": "Full screen"}

// expandable are the roles that open and close, so a closed one is shown
// collapsed. Chromium gives every element an expanded state, so the others
// show only when they are open.
var expandable = map[string]bool{"combobox": true, "treeitem": true, "menuitem": true, "row": true}

// textRoles are the roles that hold text a person types into.
var textRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "document": true}

// The modifier flags of a Quartz event (CGEventFlags).
const (
	flagShift   = 0x20000
	flagControl = 0x40000
	flagOption  = 0x80000
	flagCommand = 0x100000
)

// modifierFlags are the event flags for the driver's modifier names; super
// is the Command key.
var modifierFlags = map[string]uint64{"shift": flagShift, "ctrl": flagControl, "alt": flagOption, "super": flagCommand}

// keyNames are the driver's names of macOS's key codes, keyCodes the other
// way round; the keypad's Enter (76) is enter too.
var keyNames = func() map[int]string {
	m := map[int]string{76: "enter"}
	for name, code := range keyCodes {
		m[code] = name
	}
	return m
}()

// tappedKey is a key the person pressed, as a recording takes it: its name
// and the modifiers held, in the driver's order; "" for a key the driver
// has no name for. Shift with a character alone types a capital or a
// sign, not a shortcut, so it is left out.
func tappedKey(code int, flags uint64) (string, []string) {
	key, ok := keyNames[code]
	if !ok {
		return "", nil
	}
	var mods []string
	for _, m := range desktop.Modifiers {
		if flags&modifierFlags[m] != 0 {
			mods = append(mods, m)
		}
	}
	if len(mods) == 1 && mods[0] == "shift" && utf8.RuneCountInString(key) == 1 {
		mods = nil
	}
	return key, mods
}

// tappedButton is a mouse button by its number in a Quartz event: 0 is the
// left, 1 the right, and any other the middle.
func tappedButton(n int) string {
	switch n {
	case 0:
		return "left"
	case 1:
		return "right"
	}
	return "middle"
}

// keyCodes are macOS's virtual key codes (kVK_… in Carbon's headers): the
// named keys, and the keys of the US layout for a character, which is
// where a shortcut's letter is found.
var keyCodes = map[string]int{
	"enter": 36, "tab": 48, "space": 49, "backspace": 51, "escape": 53, "delete": 117, "insert": 114,
	"home": 115, "end": 119, "pageup": 116, "pagedown": 121,
	"left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12, "w": 13, "e": 14, "r": 15,
	"y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29,
	"]": 30, "o": 31, "u": 32, "[": 33, "i": 34, "p": 35, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44,
	"n": 45, "m": 46, ".": 47, "`": 50,
}

// flagsFor are the event flags for modifiers, and false for a modifier it
// does not know.
func flagsFor(mods []string) (uint64, bool) {
	var f uint64
	for _, m := range mods {
		v, ok := modifierFlags[m]
		if !ok {
			return 0, false
		}
		f |= v
	}
	return f, true
}

// downscale is how many pixels of a screenshot make one point on each axis,
// from the picture's size and the points it covers: 2 on a Retina screen.
func downscale(imgW, imgH, w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return 1, 1
	}
	return max(1, (imgW+w/2)/w), max(1, (imgH+h/2)/h)
}
