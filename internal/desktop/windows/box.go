// The recording's box: the structs its window is made with, and where its
// frame and its label go around an element.

package windows

import "github.com/open-gitagent/openskydive/internal/desktop"

// wndClassEx is WNDCLASSEXW.
type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

// paintStruct is PAINTSTRUCT.
type paintStruct struct {
	DC                 uintptr
	Erase              int32
	Paint              rect
	Restore, IncUpdate int32
	Reserved           [32]byte
}

// layout is where the box's parts are, in the window's own pixels: the
// frame around the element, and the label over it, or under it when the
// element is at the top of the screen.
type layout struct {
	window       desktop.Rect // on the screen
	frame, label rect
	edge         int32
}

// layoutOf lays the box out around at, for a label w wide and h high.
func layoutOf(at desktop.Rect, w, h, edge int) layout {
	above := at.Y-edge-h >= 0
	l := layout{edge: int32(edge)}
	l.window = desktop.Rect{X: at.X - edge, Y: at.Y - edge, W: max(at.W+2*edge, w), H: at.H + 2*edge + h}
	l.frame = rect{0, 0, int32(at.W + 2*edge), int32(at.H + 2*edge)}
	l.label = rect{0, l.frame.Bottom, int32(w), l.frame.Bottom + int32(h)}
	if above {
		l.window.Y -= h
		l.frame.Top, l.frame.Bottom = int32(h), int32(h)+l.frame.Bottom
		l.label = rect{0, 0, int32(w), int32(h)}
	}
	return l
}
