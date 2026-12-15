// What a recording captures: one action of the person's, in the terms a
// workflow step carries.

package protocol

import "time"

// The kinds of action a recording captures.
const (
	CapturedClick  = "click"
	CapturedSet    = "set"
	CapturedChoose = "choose"
	CapturedPress  = "press"
	// CapturedCopy is a copy (Ctrl+C, Cmd+C): its target is where the
	// value was copied from, its value what that showed.
	CapturedCopy = "copy"
	// CapturedCheck, CapturedWait and CapturedOnlyWhen are marks a person
	// makes on an element while recording, acting on nothing: "check this
	// shows", with the value the element holds, if any; "wait for this";
	// and "only when this shows", which starts an if on the screen.
	CapturedCheck    = "check"
	CapturedWait     = "wait"
	CapturedOnlyWhen = "only_when"
	// CapturedNavigate is a browser's page changed by no press or key in
	// the page: an address typed into its own bar, a bookmark, back or
	// forward. Value is the new address, without query or fragment; Target
	// the browser's window and app.
	CapturedNavigate = "navigate"
	// CapturedNewTab is a tab the person opened in a browser, Target its
	// window; CapturedSwitchTab a tab they brought to the front, Target
	// its window titled as the tab and Value its address.
	CapturedNewTab    = "new_tab"
	CapturedSwitchTab = "switch_tab"
	// CapturedHover is the pointer resting on an element, Target, as a
	// person points at a menu or a card to make what is pressed next
	// show. A recording keeps it as a step only when what came next
	// appeared after it.
	CapturedHover = "hover"
	// CapturedExcel is what a person did in a workbook open in Excel, read
	// from Excel's own state, not its screen (ADR 0018): Excel says what.
	CapturedExcel = "excel"
)

// Captured is one action of the person's while recording, with the target
// it was done on as a step names it.
type Captured struct {
	Seq    int64     `json:"seq"`
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Target Target    `json:"target"`
	// Matches is how many elements Target matched on the screen as it was
	// captured: 1 is the only good answer, as a step must name one.
	Matches int `json:"matches"`
	// RowCounts are, for each of Target.Row's texts, how many rows with
	// such an element showed it as it was captured: a text on its row
	// alone tells the row apart by itself.
	RowCounts []int `json:"row_counts,omitempty"`
	// Value is a set's text, a choice's option, or a press's keys, such as
	// "enter" or "ctrl+s"; "" for a password field, whose value is never
	// read.
	Value     string `json:"value,omitempty"`
	Protected bool   `json:"protected,omitempty"`
	// Typed says a set's page reacted to each key as it was typed, beyond
	// the field's value (a key handler's result appearing after each), so
	// its value must be typed key by key, not set.
	Typed bool `json:"typed,omitempty"`
	// Appended says a set's value is what was typed at the end of what the
	// field held, as text added to a rich-text editor, its line breaks
	// new lines: a run types it there, keeping the field's text and its
	// formatting, never setting the whole text over them.
	Appended bool `json:"appended,omitempty"`
	// Button and Count are a click's, such as "left" and 1.
	Button string `json:"button,omitempty"`
	Count  int    `json:"count,omitempty"`
	// Launcher says the click was in the system's launcher: the taskbar,
	// the Start menu or the Dock.
	Launcher bool `json:"launcher,omitempty"`
	// Submits says the click may send or submit, as a Save does, so its
	// step must say what the fields hold just before it goes.
	Submits bool `json:"submits,omitempty"`
	// Page is the address of the browser page the action was in, without
	// its query or fragment, which may hold a session's values; "" outside
	// a browser.
	Page string `json:"page,omitempty"`
	// Evidence is what the screen showed around the action, for whoever
	// writes the steps to read; nil when the capture could not see it.
	Evidence *Evidence `json:"evidence,omitempty"`
	// Excel is what an excel action did; nil for any other.
	Excel *ExcelAction `json:"excel,omitempty"`
}

// ExcelAction is what a person did in a workbook, in the words of a
// workflow's excel step: Do is wait_loaded, insert_row, set_cells, save or
// save_as. A sheet row is named by the value its key column holds, and a
// cell by its column's header.
type ExcelAction struct {
	Workbook string `json:"workbook"`
	Sheet    string `json:"sheet,omitempty"`
	Do       string `json:"do"`
	// After is the sheet row an inserted row went after; nil for the end.
	After *SheetCell `json:"after,omitempty"`
	// Row is the sheet row whose cells were set.
	Row *SheetCell `json:"row,omitempty"`
	// Cells are the cells given values, of the row inserted or of Row.
	Cells []SheetCell `json:"cells,omitempty"`
	// Path is where a save as put the workbook.
	Path string `json:"path,omitempty"`
}

// SheetCell is a cell of a sheet row by its column's header, and the
// value it holds.
type SheetCell struct {
	Column string `json:"column"`
	Value  string `json:"value"`
}

// The most an action's evidence holds.
const (
	MaxAround  = 4000 // characters of Evidence.Around
	MaxChanges = 40   // lines of Evidence.Changes
)

// Evidence is what the screen showed around a captured action (ADR 0017):
// the outline of what its element sits in just before, as a read gives it,
// and what the action changed once the screen settled. A change is one
// line: "+ " before an element that appeared, "- " before one that went,
// "~ " before one whose value or state changed, as
// `~ textbox "Date of Birth": "" → "15 Aug 1995"`. A protected field's
// value is never in either, and neither is the page's own source.
type Evidence struct {
	Around  string   `json:"around,omitempty"`
	Changes []string `json:"changes,omitempty"`
}

// Target is an element as a workflow step names it: its window or app,
// the containers it sits in, outermost first, its role and name, the texts
// of the row it is in, and its id, the name the app's own code gives it (a
// web page's HTML id), which tells it from elements alike.
//
// Label, Placeholder, Text and Near are other ways to find it again when
// its name or id has changed: the words of the label beside it, the hint
// an empty field shows, its own words, and the words of the elements
// nearest to it, nearest first, at most 3.
type Target struct {
	Window      string      `json:"window,omitempty"`
	App         string      `json:"app,omitempty"`
	In          []Container `json:"in,omitempty"`
	Role        string      `json:"role,omitempty"`
	Name        string      `json:"name,omitempty"`
	Row         []string    `json:"row,omitempty"`
	ID          string      `json:"id,omitempty"`
	Label       string      `json:"label,omitempty"`
	Placeholder string      `json:"placeholder,omitempty"`
	Text        string      `json:"text,omitempty"`
	Near        []string    `json:"near,omitempty"`
	// Via is the element the person pressed, when it is another than the
	// one the action acts on: the label a press landed on, which acts for
	// the hidden box it names. A step means its target; Via is the way to
	// press it a person used, for when the target cannot be pressed.
	Via *Target `json:"via,omitempty"`
	// Nth is the element's position, from 1, among the elements alike in
	// role and name (and row, when it has one) in its window or container,
	// given only when it matched more than one; 0 otherwise.
	Nth int `json:"nth,omitempty"`
}

// Container is an element a target sits in, by its role and name.
type Container struct {
	Role string `json:"role,omitempty"`
	Name string `json:"name,omitempty"`
}
