# Driver core

The part of the desktop driver that is the same on every system: the tools an
agent or the runner calls, how a window is read and its elements named, and
the check before an action that may submit. It runs as its own program,
`desktop-driver`, which Comm Head starts and talks to over MCP on stdin and
stdout. Each system's part, a backend, plugs in below it.

```
 Comm Head ──MCP over stdio──▶ server     one JSON-RPC message per line
                                  │
                                  ▼
                               the tools  read a window, click, type, …
                                  │
                                  ▼  Backend
                     Windows · macOS · Linux · a fake for tests
```

## Interface

**To Comm Head: the MCP tools, and nothing else.** Comm Head, the runner and
the guard reach the driver only through its tools and their results. No other
package imports the driver's Go code; `cmd/desktop-driver` alone does.

| Group | Tool | Does |
|---|---|---|
| Reading | `find_apps` | Installed apps, and the running ones with their process ids |
| | `find_windows` | Top-level windows, front to back; a browser window the extension answers for with its tabs (`tabs`: each one's `id`, `title`, `address` without its query or fragment, and `active`) |
| | `read_window` | A window's elements as an indented list, each one a person can act on with a token; its structured part gives the same lines as `items` (token, role, name, value, id, class, label, placeholder, states, depth, parent) for a program to read, with the window's `app` and `named`, the name a step gives the window (a browser's, its page's title alone; another app's, its whole title, but for an unsaved `*` document's, which drops the mark and, before its app's name, the document's part). A line shows an element's id and class as CSS writes them, `[3] textbox "Search" = "jp" #q .field (editable)`: a web page's HTML id and class, or the name an app's code gives a control, which tell look-alike elements apart. The classes are cut at 40 characters. A field's label and placeholder come after its value, `[4] textbox label "First Name" placeholder "As on your passport"`: the label its reader names (a page's extension), or else the text just before the field with no control between, left out when it only says the field's name again; a `query` matches on both, so a step finds a field with no name of its own |
| | `outline_page` | A browser window's page as its own code outlines it, through the browser extension: each element that says something, indented as it sits, with its id, name, label and attributes; never a script, style, meta tag, hidden input or password, any token as `⟪token⟫`. Refused, saying to read the window, where no extension reads the page |
| | `find_browsers` | The browsers whose extension is connected to the driver, by name (`chrome`, `edge`, `firefox`); none when pages are read through accessibility alone. A computer's health names them |
| | `read_table` | The table, grid, list or tree an element is in, row by row |
| | `read_screen` | A picture of the whole screen and the window list |
| Acting | `open_app` | Starts an app and waits for its window: a new one; or, for an app already running, its front window by the pid started, a browser's by its name, or the same app's window whose title changed, as Excel's does when given a file it hands to the Excel already running. Given `window_id`, a browser's window its extension answers for, and urls, it loads them in that window's tab in front instead (`Pages.Load`) and answers that window; else it opens as ever |
| | `manage_window` | Focus, minimise, maximise, restore, move, resize or close a window; list and pick a browser's tabs |
| | `show_tab` | Brings a browser window's tab to the front by its id from `find_windows`, through the extension, and the window with it; answers the window as it then is |
| | `click_element`, `double_click_element` | A click on an element by its token (or, failing that, at a point). `click_element` with `by: "page"` has the page press the element itself through the browser extension, never the pointer, as a hidden box under its label needs; refused for an element no extension answers for. Its route is `page`. On a page's element the extension answers for, the page watches for the click: the answer says `reached`; a click that landed elsewhere is tried once more at another visible point of the element, under no other window, then by the page's own press, and one none of these reached is an error, never "clicked". An element gone from its page right after a click means the page moved on, as a button that opens another page: the click is done, the answer says so, and nothing is pressed again. Where the page cannot watch, and outside a page, `reached` is left out. The pointer goes to an element once it holds still: after its expect checks, its place is read again 50 ms apart until two reads agree, for at most 10 seconds, as a button a page animates across it is pressed where it comes to rest. One with no size is refused, "out of view", nothing done |
| | `hover_element` | Puts the pointer on an element's middle and leaves it there, pressing nothing, its window brought forward and no other app's window over the point: what shows only under the pointer (a menu, a caption) shows |
| | `type_keys` | Types text into an element as keystrokes |
| | `fill_field` | Replaces a field's value through accessibility, without typing, and reads it back |
| | `paste_into` | Pastes text into a field at once through the clipboard |
| | `fill_file_path` | Puts a whole path into an Open or Save dialog's file name field, through accessibility, or typed over what it holds (select all, then type) where the backend takes no set, as Windows' file dialogs; reads the field back, then presses Enter |
| | `highlight_text` | Selects some text in an element, as dragging over it would |
| | `send_key`, `send_shortcut` | One key with modifiers held; a shortcut such as Ctrl+L |
| | `scroll_view` | Wheel notches over an element or a point |
| | `drag_element` | Drags from one element or point to another |
| Workbooks | `read_workbook` | A workbook open in Excel, read through Excel's own automation (ADR 0018): its path, whether it is saved or still loading, and a sheet's headers and rows (at most 200), each cell as a person would type it |
| | `wait_workbook` | Waits, up to `timeout` seconds (60 by default, at most 600), until two reads half a second apart find the workbook not loading (no query refreshing, nothing calculating) with as many sheet rows: a workbook just opened may not have started its query |
| | `insert_sheet_row` | Inserts a sheet row after the one row whose cell in a column (by its header) holds a value, or at the end, sets its cells by header, and reads them back: a cell that reads otherwise is `held: false` |
| | `set_sheet_cells` | Sets cells, by header, of the one sheet row a column's value names, and reads them back |
| | `save_workbook` | Saves a workbook where it is, or as a `path`, and reads back that it is saved there |
| Batching | `run_batch` | Up to 50 actions in order, stopping at the first that fails |
| Recording | `start_recording` | Starts capturing the person's own presses and keys as the actions a workflow's steps carry; refused, with the system's reason, when the system will not let the driver watch |
| | `read_recording` | What was captured after a number, waiting up to 30 seconds for more, and for a click whose changes are still being read (about 600 ms), so actions come in the order they were done; once the capture has ended by itself, what it captured before, then why it ended |
| | `stop_recording` | Stops, capturing the field the person is still in |

The recording tools are Comm Head's own, never offered to an agent; the
Recording module's note says what is captured and by which rules.

**To each system: the `Backend` interface.** A backend lists and launches
apps; lists, activates, minimises, maximises, restores, places and closes
windows; reads a window's accessibility tree as `Element`s; acts on an
element through accessibility (`Press`, `Focus`, `SetValue`, `SelectText`,
`Bounds`); sends pointer and keyboard input (`Click`, `Move`, `Scroll`,
`Drag`, `Type`, `Key`); puts text on the clipboard; and captures the screen. A
backend whose element handles hold something in the app being read (a COM
reference, a Java object) gets each one back when the driver lets go
(`Releaser`). One whose system has a table interface of its own reads
tables through it (`TableReader`, giving a `Table`), for rows a window's
read leaves out. One that can name a dropdown's options while its list is
closed, as a Java combo box's, does (`Lister`), and answers `ErrNoAction`
for a dropdown whose open list shows them all. One that can watch the
person's own presses and keys, and say which element is at a point and
which has the keyboard focus, lets the driver record (`Capturer`); one
that can draw on the screen frames the element under the pointer while a
recording runs (`Boxer`). One that reaches a spreadsheet app's own
automation reads and changes its workbooks (`Workbooks`: which windows
are the app's, the workbook a window shows, a workbook by name, a sheet
row inserted or its cells set by index, a save), Excel's on Windows; the
core finds a row by its key and a column by its header, so each backend
works by index alone.

**To the browser extension: `Pages`** (ADR 0014). A browser window whose
page the extension answers for is read and acted on through the page,
and what a person does in it while recording is told by the page; any
other window, and a page whose read fails, goes through the backend. It
also lists a browser window's tabs and shows one (`Tabs`, `ShowTab`), so
a step finds its page in a tab behind the one in front, and watches for a
press on an element (`WatchPress`), so a click knows it reached it. The
interface is here, and its one adapter in `internal/desktop/browser`,
because that package imports this one.

**Shared with the backends**: a few helpers each backend needs exactly as
the core has them, so the two never drift apart. `SameName` finds an app by
the name an agent gives, as `open_app` does; `IsBrowser` says which apps
are web browsers, whose pages the extension may read; `Interactive` says which roles
a person acts on, the elements worth saying are disabled; `Modifiers` is the
order modifier keys are pressed in; `MaxTextRunes` is how much of an
element's text is read; `Pad` makes a picture of a rectangle that runs off
the screen, black where it does; `protocol.SameValue` compares an option's
name or a value as a read back does (the expect check uses it too), and `OptionNames` names a dropdown's options in
a refusal, so a backend that chooses an option picks and refuses as the
core would; `UTF16Span` turns a span of characters into UTF-16 units, as
Windows, Java and macOS count text; `SameBook` matches a workbook by its
name, with or without its extension, and `Formula` says which values
Excel would read as a formula, which no cell is given. They are for the backends alone; Comm Head
and everything above the driver still reach it only through its tools.

**Configuration**, from the environment when the driver starts:

| Variable | Means |
|---|---|
| `DRIVER_SCREENSHOTS` | `on` (default) or `off`: at `off`, no picture of the screen leaves the driver |
| `DRIVER_VERIFY` | `warn` (default), `required` or `off`: what an action that may submit gets without `expect` |

A value the driver does not know is refused when it starts, never guessed.

## Invariants

- **An element is named by a token, never guessed by pixels.** A read of a
  window gives each element a person can act on a number; `s7:2` is element
  2 of read `s7`. The driver keeps the last 16 reads; a token from an older
  one, or for an element that has gone, is refused, so nothing acts on a
  stale screen.
- **Roles have one vocabulary on every system** (`button`, `textbox`,
  `checkbox`, …), so nothing above a backend knows which system it runs on.
- **A read is bounded**: at most 300 elements by default, and 16 KiB of field
  values.
- **An action that may send or submit is judged before anything is
  touched.** Those are: a click on a control named with a submit word (Send,
  Save, Pay, Delete, …) or on any Yes or OK; Ctrl+S, Cmd+S or F10; an Enter
  (or Ctrl+J or Ctrl+M, which a terminal and many fields take as one)
  in a field or a message box, or where the element is not known, whatever
  is held with it, except a plain Enter in a grid's cell (a grid cell, or
  a field whose ancestors, read at its middle, hold a grid, as a
  spreadsheet's, the element read there being the field itself, so a
  window over it counts as no grid), where Enter moves to the next cell;
  a plain table does not count, as pages lay forms out in tables;
  except a plain Enter in a search box (the role, or "search" or "find"
  in its name, as a browser's "Address and search bar"), which looks
  something up and sends nothing; Enter aimed at a window alone is judged
  by the field with the keyboard focus in it, read at its place on the
  screen or, where another window lies over that place (OpenSkydive's own
  panel over a browser's address bar), the field the window's own read
  marks focused; and
  except a plain Enter in an app's multi-line editor (an editable
  `document`, as Notepad's "Text editor", or an editable `textbox` marked
  `multiline`), where Enter starts a new line, unless it is in a browser's
  window (a page's form may send on any Enter) or named for a message (a
  chat's box sends); Space or Enter on a submit control; closing a window, by
  its button or by a key (Alt+F4, Ctrl+W, Cmd+W, Cmd+Q); a click or a drop
  at a bare point where the screen has a submit control, or no element
  the driver can read (a window alone is none); Enter in a file dialog titled with a submit word; and any
  keys, typing or paste aimed at a submit control, since the driver may
  click that control to give it the focus. Any action may carry `expect` (fields and the
  values or checked states they must show); the driver reads them again just
  before acting and refuses, with nothing done, if one differs. A field
  named by a name one element has is found whatever role is given with it
  ("text field" for a `textbox`); the role only picks one of several. Without
  `expect`, `DRIVER_VERIFY` decides: a note, a refusal, or nothing. A
  judgment the driver cannot make counts as may-submit, never as safe.
- **Every action's answer carries the check's findings**: `outward`, `checked` (how many
  fields), `unchecked`, `unjudged`, and its `route` (accessibility,
  page for a press the page made itself, keyboard, pointer, or launch
  for an app started; a batch gives the most
  intrusive of its steps', launch the most). No code in Comm Head acts on
  them: they are the record of what the check judged, kept with each
  call's result in the session's `tool_result` event, and what the
  conformance tests compare across systems. A set or a choice sent that
  did not take (the field reads otherwise after it) also says `held:
  false`, which the runner reads to tell it from a refusal.
- **A browser's window behind another is brought to the front** before an
  action in it: a browser lets a page behind sleep, where a value set does
  not take and a read gives the value before. Other apps take actions
  behind, and stay where they are. An action the check refuses outright is
  refused first, and moves no window. An
  action that fails after touching the app still gives its findings, and
  a failed batch keeps those of every step that ran, the failing one too.
- **Comm Head can make one call stricter, never looser**: `_verify:
  "required"` on a call, or on a batch for every step; and `_outward:
  "refuse"`, which refuses an action the driver judges may send or submit
  outright, `expect` or not and whatever `DRIVER_VERIFY` says. Comm Head's
  guard sets it on an agent's action that is not on the element of the
  step the agent was handed (the guard note). `_outward: "hold"` checks
  such an action as any other, the fields of its `expect` read again
  though `expect` is not required (a person approves it, seeing the
  screen), and only then holds it, nothing done, answering `isError` with "held,
  nothing done" and `structuredContent` `{"outward": true, "held": what}`,
  what naming the action (`clicking button "Send"`): the guard sets it in
  a chat that asks first, asks a person, and sends the call again without
  it once they approve. In a batch, a held step stops the batch, its text
  telling the agent to call it alone. Any other word in either is
  refused.
- **Points read off a picture map back to the screen.** A picture larger
  than 1568 pixels on its longest side is shrunk, and the driver keeps its
  scale, measured against the screen area it shows, so a high-density
  screen maps right. A screen point is on the `read_screen` picture, from
  its top-left corner; a window point is on the window's. With `_points:
  "screen"`, which Comm Head sets in a chat shown the whole screen, a
  point is on the screen's picture even when a window is named: the
  window is brought forward and the point must lie in it. A model shown
  the screen named the window with a point read off the screen, and the
  click landed the window's offset away. A point in a minimised window is
  refused.
- **`run_batch` runs reading tools too**, gives the pictures they took, and
  takes a tool named with a prefix (`computer__click_element`, `functions.click_element`). One that
  fails, or is stopped, says in its structured part the step it stopped
  at (`stopped_at`, from 1), so the steps before it are known to have run
  whole, as a chat's kept actions need.
- **An action on an element gone from its window says so**: its text
  says to read the window again, and its `structuredContent` holds
  `"gone": true` (with whatever else the action gave), so a program can
  tell it from any other failure: a page may have put another element in
  its place, as a search box swapped for its overlay's input.
- **`paste_into` empties the clipboard afterwards**, even when stopped, so
  the text does not linger there.
- **`fill_field` reads the field back** for up to 2 seconds, until it shows
  the value (runs of spaces and line breaks counting as one space), and
  fails saying what it reads otherwise: an app may take a set without
  error and keep its old value, as a web dropdown did, and a step must
  not go on as if it were set. A password field gives no value to read,
  so its set is not checked, and the answer says so. The answer shows the
  value as it was given, spaces at its ends kept, so a reader sees what
  was set; the runner reads the field back itself, spaces counting.
- **`type_keys` reads a field back too**, as an app on a slow computer
  loses keys typed fast (Notepad on an ARM VM got "edge as test" for "edge
  ask test"): the field must then hold the text, letters and digits
  compared in lower case, as a field may lay them out its own way
  ("12/15/2026" for "12152026"). A field that held nothing is typed over
  again once, a key at a time, 50 ms apart; one that held text is not, as
  where the cursor put the text is unknown. A field that still does not
  hold it fails the call (`held: false`), saying what it holds. Not read
  back: text with a line break, whose Enter may send what the field
  holds; a password field; a field that reads empty after the typing, as
  one that gives no value, whose answer says the typing is not checked.
- **A dropdown's option is chosen, never its text set.** `fill_field` on a
  combobox that is not a text field (or one that takes a set as text but
  does not show it) presses the option named by the value: in its list,
  opened first when its options show only then; failing that, the
  option's name typed to the dropdown, as typing picks in a list. Where
  the backend has no action to press the dropdown or the option (a Java
  combo box), the pointer clicks it. Each way is read back. A value that
  is none of its options is refused, naming them, with nothing chosen and
  the list closed again: its options are the ones a backend names while
  the list is closed (`Lister`: a Java combo box's, read from its popup's
  list only then, never in a read), else those its open list shows. One
  the backend names that the open list does not show, as one far down a
  long list, is typed. A dropdown already showing the value is left
  alone.
- **Serve stops when told to**, by Comm Head or a signal, even while its
  input stays open; it never answers a notification.
- **One bad message or call never ends the driver.** A line that is not
  JSON is answered as a parse error; one longer than 16 MiB is read to its
  end, dropped and answered as an invalid request, and the next line is
  read whole. A tool call that panics, as on an odd tree a backend gives,
  is answered as that call's failure, with the stack on stderr, and the
  calls behind it still run. While recording, an input or a page's action
  whose reading panics is lost alone.
- **A workbook's cells never take a formula.** A value starting with
  `=`, or with `+`, `-` or `@` that is no number, is refused before any
  cell is set, so a row's value cannot become code in the person's
  workbook. A sheet row is named by a key column's value that one row
  alone holds; none, or several, is refused with nothing done. A save as
  never replaces a file, and keeps the workbook's kind of file.
- **One call at a time.** The server runs calls in order; a desktop has one
  pointer and one keyboard.

## Decided in the design check

- **The tools are the whole interface above the driver.** The old core
  exported helpers (`MessageBox`, `KeySends`, `Submits`, `SelectsText`,
  `Flat`, …) that the runner, the drafter and the gateway imported, so about
  35 files outside the driver depended on its insides. Here the runner and
  the guard live in Comm Head, another process, and read what they need
  from the tools' results: the driver says in its result that an action
  may submit. The layout test gets a rule: only `cmd/desktop-driver` and
  the backends import `internal/desktop`. The few helpers the backends
  share with the core (`SameName`, `Interactive`, `Modifiers`,
  `MaxTextRunes`, `Pad`) are exported for them alone, so a backend matches
  the core rather than copying it.
- **Left out for now**, each to come back only when a module needs it:
  the agent cursor drawn on the screen and the human pace (later, for
  people watching), the live view's frames (if a person is to watch a
  computer), the list of downloaded files, and the two hidden calls only
  the old gateway used. Recording came back with the Recording module.
- **Settings are named `DRIVER_…`**, not the old `CA_DESKTOP_…`.
- **The tools have names of their own**, saying what each does in our words
  (`read_window`, `fill_field`, `run_batch`), not the old names, which
  matched another driver's.
- **The `Backend` interface grew with the tools**, one slice at a time,
  rather than arriving whole.
- **A Yes or OK always counts as may-submit.** The old driver read the
  dialog's texts to tell whether a Yes deletes or pays; here, a judgment the
  driver cannot make is never taken as safe.

## Learned from the real desktops

- **A table's row may hold no cells**: AppKit gives its rows fields and
  texts. A row of a table or grid with no cell elements takes its items as
  its cells, each one a column, and a table's column elements add no rows.
- **A browser's own buttons ignore an accessibility press**: Edge answers
  one on its Back button and does nothing. In a browser's window, a button
  outside the page (Back, Refresh, the toolbar's) is read with no action
  of its own, so `click_element` clicks it with the pointer; the page's
  buttons keep their action.
- **A window may drop out of the list for a moment**: on a Mac, one coming
  back from the Dock is in no list while it animates. `manage_window`
  counts a window as closed only once it has been missing for 600 ms.

## Where the code is

`cmd/desktop-driver/` is the program: `main.go` (its commands and
settings, and the browser extension's native messaging host) and
`backend.go` (`newBackend`, which each system's module sets).
`internal/desktop/` is the core:

| File | Holds |
|---|---|
| `backend.go` | The package's doc; `Rect`, `Window`, `App`, `Element`, `Table`; the `Backend`, `Releaser`, `TableReader` and `Lister` interfaces; `ErrNoAction`, `ErrGone` |
| `driver.go` | `Options`, `Driver` and `New`, which registers every tool with its schema; how one call is run and answered |
| `server.go` | `Serve`: the MCP conversation, with tool calls one at a time and cancellation; a line too long and a call that panics, each refused alone |
| `elements.go` | Reading a tree into lines, numbering, snapshots and tokens; finding an element again by its path |
| `read.go`, `wait.go` | `read_window`, its wait, re-reading an element, handing handles back |
| `table.go` | `read_table`, through a backend's `TableReader` where it has one |
| `apps.go`, `windows.go` | `find_apps`, `open_app`; `find_windows`, `manage_window`, a browser's tabs |
| `pointer.go` | `click_element`, `double_click_element`, `drag_element`, `scroll_view`; bringing a window to the front, refusing a covered point |
| `keyboard.go`, `keys.go` | `type_keys`, `send_key`, `send_shortcut`; key and modifier names |
| `fields.go`, `text.go` | `fill_field`, `fill_file_path`; `highlight_text`, `paste_into` |
| `choose.go` | A dropdown's option chosen by name, through its list (pressed, or clicked with the pointer) or by keys |
| `check.go` | The check before an action that may submit: the modes, `expect`, its findings |
| `batch.go` | `run_batch` |
| `image.go`, `screen.go` | Shrinking pictures and their scale, and `Pad` for a backend's picture that runs off the screen; `read_screen` |
| `pages.go` | The `Pages` interface and `PageAction`; `outline_page`, `find_browsers`; a window read and acted on through its page or the backend |
| `record.go` | `Input`, the `Capturer` interface; `start_recording`, `read_recording`, `stop_recording`; how each press and key becomes what is captured |
| `point.go` | Reading the element under the pointer and the one with the keyboard focus, in a window that gives nothing at a point too |
| `target.go` | How a captured element is named (window, containers, row, id), and how many elements of its window that names |
| `box.go` | The `Boxer` interface, and the box around the element the pointer rests on while recording |
| `evidence.go` | What the driver's own capture says of an action (ADR 0017): the outline around its element, what a click changed, the element's label, own words and neighbours |
| `utf16.go` | `UTF16Span`, a span of characters in UTF-16 units, for the backends whose systems count text so |
| `workbook.go` | `Book`, `Sheet`, the `Workbooks` interface, `SameBook`, `Formula`; the workbook tools, a sheet row found by its key and cells by header, read back |
| `recordbook.go` | Recording in a workbook: read again at each point a person commits something, and the change since the last read captured as excel actions |
| `*_test.go` | `fake_test.go` (the pretend desktop), `client_test.go` (a client that talks MCP to the driver as Comm Head will), and one test file per tool file |

The layout test holds the rule that only `cmd/desktop-driver` and the
backends import `internal/desktop`.

## Tests

At one seam: MCP tool calls over stdio against a fake backend, which holds
windows and element trees in memory and records every action. Each tool is
moved with its tests, one slice at a time. The real-desktop checks run in the
system modules.

## Weak spots

- **Only Windows reads an element's id and class so far**: a Mac and
  Linux give the same pages' ids through the Accessibility API and AT-SPI,
  not read yet.
- **The fake backend can only show that the core calls the backend
  rightly**; whether a real app reacts is for each system's real-desktop
  checks, in the Windows, macOS and Linux driver modules.
- **On a system with no backend** (none but Windows, macOS and Linux),
  `desktop-driver mcp` says it has none and stops.
- **The shared real-desktop checks (`conformance`) need a real backend to
  mean anything**: they run in each system's real-desktop test, on Windows
  in CI, on Linux in Docker (and CI), and on a Mac by hand.
- **Trimmed, to come back if a run shows the need**: noticing a person's own
  copy while the driver pastes (each system counts clipboard changes its
  own way); judging a letter that presses a control by its access key;
  reading a dialog's texts to tell what its Yes does; and comparing a
  field's value with its digits grouped (an account number shown as
  `1234 5678`), which belongs with the guard's sealed values. Today a
  value matches only exactly, spaces aside, so a field that reformats
  what it is given (an input mask) fails `fill_field`'s read back.
- **A multi-line editor is known by its role and states**: Windows marks
  no text box `multiline`, so there only an editable document (Notepad's,
  WordPad's) takes Enter as a new line, and a multi-line box still counts
  as a field. An app outside a browser whose editable document or
  multi-line box sends on Enter, under a name that says no message, has
  its Enter taken for typing.
- **Left out until a module needs them**: the agent cursor, the human
  pace, the live view's frames, the list of downloaded files.
- **`start_recording` waits 300 ms for the capture to fail**, as a
  backend has no way to say it has started: every system refuses at once
  (no permission, no hook), and one that fails later is told by
  `read_recording`.
