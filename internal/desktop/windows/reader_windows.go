// The reader: what each technology that reads a window's elements does,
// and what the readers share.

package windows

import (
	"context"
	"errors"
	"fmt"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// reader is one technology for reading a window's elements and acting on
// them. UI Automation reads most apps; the Java Access Bridge reads Java
// apps, which UI Automation cannot see into.
//
// The Backend keeps its readers in one list, made in New, and offers each
// window to them in turn (readerFor): the first that reads it reads it.
// Every element a reader gives holds a handle that names that reader, so
// an action on the element goes back to it, on the reader's own thread.
// As the driver ends, every reader is closed.
//
// To add a third reader, such as SAP GUI Scripting for SAP's windows:
//
//  1. Write a type with these methods. Its reads takes the windows of its
//     kind, known by their class, and declines one it cannot read, saying
//     why, as the Java Access Bridge does a Java window it does not see.
//  2. Give the elements it reads a handle type whose owner is that reader.
//  3. Start it in New and put it in the list before UI Automation, which
//     reads every window and so comes last.
//
// Nothing else changes: not readerFor, the actions or Close, nor the core
// and the other readers.
type reader interface {
	// reads reports whether the reader reads a window, by its class first.
	// A window of its kind that it cannot read, it declines with why, and
	// the next reader reads it, the read ending with why as a note. err is
	// for an app that is busy, whose window is not gone.
	reads(ctx context.Context, w desktop.Window, class string) (ok bool, why string, err error)
	// tree reads a window's elements, the window itself at the root.
	tree(ctx context.Context, w desktop.Window) (*desktop.Element, error)
	// press runs an element's own action, as clicking it would.
	press(ctx context.Context, h handle) error
	// focus gives an element the keyboard focus, and waits until it has
	// it.
	focus(ctx context.Context, h handle) error
	// setValue replaces a field's value without typing.
	setValue(ctx context.Context, h handle, value string) error
	// options names a dropdown's options while its list is closed, as
	// desktop.Lister says, or answers ErrNoAction.
	options(ctx context.Context, h handle) ([]string, error)
	// selectText reads an element's text, asks span which characters to
	// select, gives the element the focus and selects them, as a drag
	// over the text would.
	selectText(ctx context.Context, h handle, span func(text string) (start, end int, err error)) error
	// bounds is where an element is on the screen, in physical pixels.
	bounds(ctx context.Context, h handle) (desktop.Rect, error)
	// table reads up to max rows from start of t, a table this reader
	// read, as desktop.TableReader describes.
	table(ctx context.Context, t *desktop.Element, start, max int) (desktop.Table, error)
	// release gives elements back, on the reader's own thread.
	release(hs []handle)
	// close hands back what the reader still holds in apps, as the driver
	// ends.
	close() error
}

// handle is an element's handle, held in its Element.Ref.
type handle interface {
	// owner is the reader that read the element.
	owner() reader
}

// handleOf is the handle in an element's Ref.
func handleOf(ref any) (handle, error) {
	h, ok := ref.(handle)
	if !ok {
		return nil, fmt.Errorf("not an element of this desktop: %T", ref)
	}
	return h, nil
}

const (
	// maxElements is the most elements one read of a window keeps.
	maxElements = 5000
)

// errProtected refuses to read a password field's text.
var errProtected = errors.New("a password field's text is never read")

// note is a line a read adds to say something about the window, such as
// why it was read only in part.
func note(s string) *desktop.Element { return &desktop.Element{Role: "note", Name: s} }
