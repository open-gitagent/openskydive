// The recording's box on the screen: a frame around the element the
// pointer rests on, labelled with what a step would name it by.

package desktop

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Boxer is a Backend that can draw the recording's box on the screen,
// over every window, taking no press and shown in no read.
type Boxer interface {
	// BoxAt frames the element at x, y, as ElementAt reads it, with
	// label beside it: green when good, red otherwise.
	BoxAt(ctx context.Context, x, y int, label string, good bool) error
	// Unbox takes the box away.
	Unbox(ctx context.Context) error
}

// box frames the element the pointer came to rest on at x, y, whose read
// gave chain in window w, labelled with what a step would name it by:
// green when that names one element of its window, red, with how many,
// when it names several or none, so the person sees a step that would not
// play before recording it. Nothing a step could name has no box, and a
// page its extension captures has the page's own.
func (d *Driver) box(ctx context.Context, w Window, chain []*Element, err error, x, y int) {
	b, ok := d.backend.(Boxer)
	if !ok {
		return
	}
	if err != nil || len(chain) < 2 || coarse(w, chain) || d.inPage(ctx, w, chain) {
		b.Unbox(ctx)
		return
	}
	t := targetOf(w, chain)
	n, _ := d.matches(ctx, w, t)
	b.BoxAt(ctx, x, y, boxLabel(t, n), n == 1)
}

// unbox takes the box away, on a backend that draws one.
func (d *Driver) unbox(ctx context.Context) {
	if b, ok := d.backend.(Boxer); ok {
		b.Unbox(ctx)
	}
}

// boxLabel is what the box says of target t, which n elements match: its
// role and name, the row it is in, and how many are alike when not one,
// as `radio "Select" in the row showing "Example National Bank": 3 alike`.
func boxLabel(t protocol.Target, n int) string {
	label := strings.TrimSpace(t.Role + " " + strconv.Quote(t.Name))
	if len(t.Row) > 0 {
		var texts []string
		for _, text := range t.Row[:min(len(t.Row), 3)] {
			texts = append(texts, strconv.Quote(text))
		}
		label += " in the row showing " + strings.Join(texts, ", ")
	}
	if n != 1 {
		label += fmt.Sprintf(": %d alike", n)
	}
	return label
}
