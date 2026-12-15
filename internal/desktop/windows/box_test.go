// Tests for where the recording's box goes around an element.

package windows

import (
	"testing"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestTheBoxSitsAroundItsElementWithItsLabelOverIt checks that the box's
// window is the element's place grown by the frame's edge, with the label
// over it, the frame then starting under the label; that the label goes
// under an element at the top of the screen, which has no room over it;
// and that a label wider than the element widens the window.
func TestTheBoxSitsAroundItsElementWithItsLabelOverIt(t *testing.T) {
	l := layoutOf(desktop.Rect{X: 100, Y: 200, W: 80, H: 30}, 60, 20, 2)
	if l.window != (desktop.Rect{X: 98, Y: 178, W: 84, H: 54}) || l.frame != (rect{0, 20, 84, 54}) || l.label != (rect{0, 0, 60, 20}) {
		t.Errorf("with room over it: %+v", l)
	}
	l = layoutOf(desktop.Rect{X: 100, Y: 5, W: 80, H: 30}, 120, 20, 2)
	if l.window != (desktop.Rect{X: 98, Y: 3, W: 120, H: 54}) || l.frame != (rect{0, 0, 84, 34}) || l.label != (rect{0, 34, 120, 54}) {
		t.Errorf("at the top of the screen: %+v", l)
	}
}
