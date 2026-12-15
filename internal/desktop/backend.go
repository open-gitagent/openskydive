// What each system's backend must do for the driver, and the shapes it hands
// back: windows and where they are on the screen.

// Package desktop is the desktop driver's core: the tools an agent or the
// runner calls, the same on every system. A Backend does each system's part.
package desktop

import (
	"context"
	"errors"
	"image"
	"time"
)

// Rect is a rectangle on the screen, in pixels.
type Rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"width"`
	H int `json:"height"`
}

// center is the rectangle's middle point.
func (r Rect) center() (int, int) { return r.X + r.W/2, r.Y + r.H/2 }

// contains reports whether a point lies inside the rectangle.
func (r Rect) contains(x, y int) bool { return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H }

// Window is a top-level window. A minimised one has no place on the screen,
// so its Bounds mean nothing.
type Window struct {
	ID        int64  `json:"window_id"`
	PID       int    `json:"pid"`
	App       string `json:"app"`
	Title     string `json:"title"`
	Bounds    Rect   `json:"bounds"`
	Focused   bool   `json:"focused"`
	Minimized bool   `json:"minimized,omitempty"`
	Maximized bool   `json:"maximized,omitempty"`
}

// App is an installed app, or a running one when PID is set.
type App struct {
	Name       string `json:"name"`
	LaunchPath string `json:"launch_path,omitempty"`
	PID        int    `json:"pid,omitempty"`
}

// Element is one element of a window, as the system's accessibility layer
// describes it.
//
// Roles use one set of names on every system, the ones web accessibility
// uses (button, checkbox, textbox, link, …), so nothing above the backend
// needs to know which system it runs on. A role a backend cannot translate
// passes through in lower case.
type Element struct {
	Role  string
	Name  string
	Value string
	// States are words such as focused, checked, selected, expanded,
	// collapsed, disabled, editable and multiline.
	States []string
	// Press is true when the element has an action that activates it, like
	// a button's.
	Press bool
	// Settable is true when its value can be set without typing.
	Settable bool
	// ID is the name the app's own code gives the element, the same each
	// time it shows: a web page's HTML id, a Windows Forms control's name.
	// Class is a web page element's HTML class attribute, its classes
	// separated by spaces. Each is "" when there is none; they tell
	// look-alike elements apart, as two "Go" buttons in two popups.
	ID, Class string
	// Label is the words of the label beside a field, and Placeholder the
	// hint an empty field shows, where the reader knows them apart from
	// the name: other ways to find the element again (ADR 0017).
	Label, Placeholder string
	// Ref is the backend's own handle on the element, for acting on it.
	Ref      any
	Children []*Element
}

// Backend is one system's part of the driver: Windows, macOS, Linux, or a
// fake in the tests. It grows as the tools that need it are moved in.
//
// Press, Focus and SetValue act through the accessibility layer. They answer
// ErrNoAction when the element has no such action, and ErrGone when it no
// longer exists. Click, Scroll, Type and Key are pointer and keyboard input:
// a click lands on whatever is at the point, and keys go to whatever has the
// focus.
type Backend interface {
	// Apps lists the installed apps and the running ones.
	Apps(ctx context.Context) ([]App, error)
	// Launch starts an app by its name or its launch path, opening urls in
	// it when given, and returns the pid it started.
	Launch(ctx context.Context, name, launchPath string, urls []string) (pid int, err error)

	// Windows lists the top-level windows, front to back.
	Windows(ctx context.Context) ([]Window, error)
	// Tree reads a window's elements, the window itself at the root. A
	// Releaser's reads each give handles of their own, never one an earlier
	// read gave, since the driver hands each read's handles back on their
	// own; a backend whose handles hold nothing may give equal ones.
	Tree(ctx context.Context, w Window) (*Element, error)
	// Activate brings a window to the front and gives it the focus,
	// restoring it if it is minimised.
	Activate(ctx context.Context, w Window) error
	// SetWindowState minimises ("minimize"), maximises ("maximize") or
	// restores ("restore") a window.
	SetWindowState(ctx context.Context, w Window, state string) error
	// PlaceWindow moves and sizes a window, restoring it first if it is
	// maximised.
	PlaceWindow(ctx context.Context, w Window, r Rect) error
	// CloseWindow asks a window to close, as its close button does, so its
	// app may ask first whether to save. The driver reads the windows again
	// to see what each of these did.
	CloseWindow(ctx context.Context, w Window) error

	// Press runs an element's own action, as clicking it would.
	Press(ctx context.Context, ref any) error
	// Focus gives an element the keyboard focus.
	Focus(ctx context.Context, ref any) error
	// SetValue replaces a field's value without typing.
	SetValue(ctx context.Context, ref any, value string) error
	// Bounds is where an element is on the screen.
	Bounds(ctx context.Context, ref any) (Rect, error)
	// SelectText reads an element's text as the app holds it now, asks
	// span which part of it to select, in characters (runes) from 0, and
	// selects that part, as dragging over it would. When span fails,
	// nothing is selected and its error is returned.
	SelectText(ctx context.Context, ref any, span func(text string) (start, end int, err error)) error

	// Click clicks count times with a button (left, right or middle) at a
	// point on the screen, with modifier keys held.
	Click(ctx context.Context, x, y int, button string, count int, mods []string) error
	// Move puts the pointer at a point on the screen and leaves it there,
	// pressing nothing.
	Move(ctx context.Context, x, y int) error
	// Scroll turns the wheel by amount notches over a point, in a direction
	// (up, down, left or right).
	Scroll(ctx context.Context, x, y int, direction string, amount int) error
	// Drag presses the left button at the path's first point, holds it for
	// hold, moves through each point a step apart, holds again, and lets go
	// at the last point. Stopped early, it moves back to the first point
	// before letting go, so nothing is dropped where it was not aimed.
	Drag(ctx context.Context, path [][2]int, step, hold time.Duration) error
	// Type types text as keystrokes.
	Type(ctx context.Context, text string) error
	// Key presses one key with modifiers held. Keys and modifiers come as
	// normKey and normMods spell them.
	Key(ctx context.Context, key string, mods []string) error
	// Screen is the whole screen's rectangle.
	Screen(ctx context.Context) (Rect, error)
	// Capture takes a picture of a rectangle of the screen. Its first pixel
	// is the rectangle's top-left corner, and any part off the screen is
	// black, so a point read off it maps back exactly.
	Capture(ctx context.Context, r Rect) (image.Image, error)
	// SetClipboard puts text on the clipboard; "" empties it.
	SetClipboard(ctx context.Context, text string) error
}

var (
	// ErrNoAction means the element has no accessibility action of that kind.
	ErrNoAction = errors.New("the element has no such accessibility action")
	// ErrGone means the element no longer exists.
	ErrGone = errors.New("the element is gone")
)

// Table is what a system's own table interface says of a table: its size,
// its column headers, and the cells of a page of its rows.
type Table struct {
	// Rows and Cols count the table's rows of data and its columns.
	Rows, Cols int
	// Headers are the column headers, "" for a column with none, or nil
	// when the system gives none.
	Headers []string
	// Cells are the page's rows, each row's cells by column. A nil row is
	// one the system could not give, and a nil cell a column the row has
	// nothing in. Cells nil means the system places no cells, and the rows
	// the window's read shows are used.
	Cells [][]*Element
}

// TableReader is a Backend whose system has a table interface of its own,
// like UI Automation's Grid or the Java Access Bridge's tables, which can
// give rows a window's read leaves out because they are scrolled away.
// Table reads up to max rows from start (0 is the first) of t, a table from
// a window's read; it answers ErrNoAction when t has no such interface.
// Cells it reads that the window's read did not hold are handed back like
// any read's.
type TableReader interface {
	Table(ctx context.Context, t *Element, start, max int) (Table, error)
}

// Lister is a Backend that names a dropdown's options while its list is
// closed, as a Java combo box's are read from its popup's list, so a value
// that is none of them is refused before anything opens. It answers
// ErrNoAction for a dropdown whose open list shows every option; any other
// error says its open list may show only some of them, as a Java popup
// shows the rows in its view.
type Lister interface {
	Options(ctx context.Context, ref any) ([]string, error)
}

// Releaser is a Backend whose element handles hold something in the app
// being read, like a COM reference on Windows or a Java object. The driver
// gives each handle back, once, when it stops holding it.
type Releaser interface {
	Release(refs []any)
}
