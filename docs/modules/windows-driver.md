# Driver on Windows

The Windows backend: what the driver core asks a system for, done on Windows.
It reads and acts on apps through three technologies, and nothing in it is
seen above the `Backend` interface.

| Technology | For |
|---|---|
| UI Automation, over COM | Elements of ordinary apps: Win32, WinForms, WPF, Edge and Chrome pages |
| The Java Access Bridge | Elements of Java apps, Oracle Forms among them, which UI Automation cannot see into |
| Win32 | Apps, windows, the pointer and keyboard (`SendInput`), pictures (`BitBlt`), the clipboard |
| Excel's automation, over COM (IDispatch) | A workbook open in Excel: its sheet's cells read, a row inserted, cells set, a save (ADR 0018) |

Everything is a direct system call through `golang.org/x/sys/windows`; there
is no cgo, so it builds from any computer and lint checks it as Windows.

## Interface

**To the core**: `windows.New() (*Backend, error)`, a `desktop.Backend` that
is also a `desktop.Releaser` (an element's handle is a live COM reference or
a Java object, given back once the core lets go), a `desktop.TableReader`,
a `desktop.Lister` (a Java combo box's options), a `desktop.Workbooks`
(Excel's workbooks, below) and an `io.Closer`. As a table reader, the Java Access Bridge's tables give
every row, those scrolled out of view too; UI Automation's Grid places only
the cells its window's read cached, so a long grid's rows out of view come
back as rows the read does not hold. `Close() error` hands back what the
readers still hold in apps. `cmd/desktop-driver/backend_windows.go` sets
the program's backend to it.

**Inside, one reader per element technology**, kept in one list made in
`New`: the Java Access Bridge, then UI Automation. A window is offered to
each in turn, and the first that reads it reads it. The Java Access Bridge
takes a Java window, known by its class (`SunAwt…`: Swing, AWT, Oracle
Forms), when it sees it; UI Automation takes every window, so it comes
last. A reader that cannot read a window of its kind declines it, saying
why, and the window is read by the next, the read ending with that note.
Each element's handle names its reader, so an action on it goes back to
the same one. As the driver ends, every reader is closed.

**To add a third reader**, such as SAP GUI Scripting for SAP's windows:

1. Write a type with the `reader` methods (`reader_windows.go`). Its
   `reads` takes the windows of its kind by their class, and declines one
   it cannot read, saying why, as the Java Access Bridge declines a Java
   window it does not see.
2. Give the elements it reads a handle type whose `owner` is that reader.
3. Start it in `New` and put it in the list before UI Automation.

Nothing else changes: not `readerFor`, the actions or `Close`, nor the core
and the other two readers.

**Excel, through its own automation** (`excel_windows.go`). A workbook is
found by the Excel window that shows it: Excel gives each workbook a
top-level window (class `XLMAIN`), whose workbook pane (`XLDESK`, then
`EXCEL7`) gives Excel's `Window` object through
`AccessibleObjectFromWindow(OBJID_NATIVEOM)`, whose `Parent` is the
workbook. `GetActiveObject("Excel.Application")` is not used: Excel puts
itself in the running object table only once it has lost the focus, and a
probe on the laptop found none while Excel was in front; a window finds
every Excel that runs. Every call is IDispatch's `GetIDsOfNames` and
`Invoke`, by hand as UI Automation's are, on a thread of its own started
the first time a workbook is asked for, its calls queued and bounded as
the readers' are. A sheet's table is its first list object, else the
range it uses, the first row its headers; its cells are read in one call,
`Range.Formula`, a SAFEARRAY of VARIANTs, each as a person would type it
(`99.5`, a formula with its `=`), in en-US. Loading is a list object's
query refreshing (`QueryTable.Refreshing`, which a Power Query load sets
while it runs), a query table's, or `Application.CalculationState`. A row
goes into a table through `ListRows.Add`, as Ctrl+Shift+= puts it, or
into a plain range as a whole sheet row; a cell is set through its
`Formula`. A call Excel rejects while busy (a cell being edited, a dialog
open) is tried again for a second, then fails saying so.

## Invariants

- **One thread per technology.** UI Automation's objects, and the Java
  Access Bridge's, belong to the thread that made them, so every call to
  each goes through its own thread's queue. A call into an app that stops
  answering cannot be cancelled: its caller is told the app is not
  answering, and later calls fail at once rather than queue behind it.
- **Every handle is given back once.** A read's handles that the core does
  not keep, and every handle of a snapshot pushed out, are released on the
  thread that owns them.
- **A window comes to the front the way Windows allows**:
  `SetForegroundWindow`, then up to three more tries, each after a harmless
  key (`VK_NONAME`); last, the switch Alt+Tab makes
  (`SwitchToThisWindow`). Each is checked to have really brought it in
  front, a key Windows refuses does not stop the tries after it, and a
  refusal comes only after the last.
- **The process is DPI aware**, so points, bounds and pictures share one
  pixel grid.
- **A Java window the bridge cannot see is still read through UI
  Automation**, with a note saying why: `jabswitch -enable` not run, or a
  32-bit Java with no 64-bit bridge to load. The bridge of the computer's
  Java is loaded as the backend starts; without one, the bridge in a Java
  app's own Java is loaded the first time one of its windows is read, but
  only from a folder only administrators change (Program Files, or a Java
  home the computer's installers recorded in the registry) and only for
  an app with at least the driver's privilege: any program could open a
  window of Java's class with a DLL of its own making beside it, and run
  code in the driver, run as administrator for apps that are. A bridge
  refused is said on stderr and in the read's note, and the window is
  read through UI Automation.

## What a caller sees

- **A classic button is pressed by a posted click.** An element whose own
  window is a WinForms button, check box or radio button
  (`WindowsForms10.BUTTON.…`) or Win32's own (`Button`) is pressed by
  posting it `BM_CLICK`, not through UI Automation. WinForms answers UI
  Automation through its older accessibility layer, whose press runs the
  click inside the call: a button that opens a modal dialog would hold the
  UI Automation thread until the dialog closed, so the driver could not
  even read the dialog. A posted click runs once the call has returned;
  the answer says it was pressed, and a read shows what it did. WinForms
  runs `BM_CLICK` as its own click, in the background too; Win32's button
  takes it as a press and release of the mouse, which Windows says may
  fail in a window that is not active, so its window comes to the front
  first. A disabled or hidden button is refused, and so is one of an app
  with more privilege than the driver, which Windows would drop the click
  to without a word. Every other element is pressed through its control
  patterns, which WPF's and web pages' buttons run without waiting.
- **A Java element is never pressed through the bridge**: `Press` answers
  `ErrNoAction`, so the core clicks it with the pointer. The bridge runs an
  action on the app's event thread and waits for it, so an action that
  opens a modal dialog, as Oracle Forms often does, would hold every later
  bridge call until the dialog closed. A Swing combo box's option is not
  chosen through the bridge's selection either, for the same reason: its
  value is the option its selection shows; its options, for `Options`
  alone, are the items of the list in its popup, read though the popup is
  closed (none past 500); and the core opens the list and clicks the
  option with the pointer. A read shows the popup's rows only while it is
  open, as any popup.
- **A classic dropdown list has its item chosen by its own messages**: a
  Win32 or Windows Forms combobox nobody types in (`CBS_DROPDOWNLIST`)
  takes UI Automation's set as its shown text alone, and its app never
  hears of it. `SetValue` finds the item among the list's items as the
  core compares a value read back (`protocol.SameValue`), selects it, and
  posts the list's parent the change (`CBN_SELCHANGE`), as the arrow
  keys' choice tells it; an item already chosen is left alone, and a name
  the list lacks is refused, naming its items. While such a list is open,
  UI Automation cannot read its window at all. On the test VM the
  WinForms fixture's label said "chose Bank Number".
- **A file dialog's name box takes no set**: in a system Open or Save
  dialog, a set through UI Automation shows in the File name box and reads
  back, but a dialog that offered a name keeps it: Notepad's Save As,
  offering "line 1.txt", saved "line 1.txt" in its folder whatever path
  was set. So `SetValue` answers `ErrNoAction` for that box, its text box
  or its combobox, known by the classes of the windows it sits in (a
  combobox inside `DUIViewWndClassName` inside a `#32770` dialog), and the
  core types the path over the name (`fill_file_path`), or `fill_field`
  says to type it. On the test VM the fixture's Save dialog, offering
  "draft.txt", then saved "exported.txt", and Notepad saved the path
  given.
- **A Java read stops after 8 seconds**, or at the first call the app does
  not answer, and ends with a note saying only part of the window was read.
- **A slider cannot be set on ARM64**: UI Automation's RangeValue takes a
  double, which Go's ARM64 system call cannot pass, so `SetValue` answers
  `ErrNoAction` for it there (`fill_field` refuses; keys move it).
- **Selecting text gives the element the focus first**, as a drag over the
  text would, so keys typed next replace the selection; an element that
  takes no focus, like a page's text, is still selected. A Win32 edit
  control without UI Automation's Text pattern, like a WinForms text box,
  is selected through its own messages (`WM_GETTEXT`, `EM_SETSEL`). A
  password field's text is never read, so nothing in one is selected.
- **A table's parts keep their roles**: Chromium gives a page's rows, cells
  and column headers all as data items, and a WinForms grid comes through
  the older accessibility layer (MSAA) as groups, data items and headers,
  so a page's ARIA role, or else the element's MSAA role, says which part
  of a table it is. A data item neither names is a cell when it holds a
  value and has no elements of its own, as each of Excel's cells is
  (`cell "B2" = "INV-1001"`, its address as its id), and a row otherwise,
  its cells inside it, as a list's row is.
- **An element's id and class**: in a page in Edge or Chrome, the
  element's HTML id and class (UI Automation's AutomationId and ClassName
  there); Chromium's own buttons and tabs around the page show neither,
  their ids being its own (`view_1001`). In other apps, the AutomationId
  alone, the name the app's code gives a control (a Windows Forms
  control's `Name`, a WPF `x:Name`), unless it is digits alone: an unnamed
  Windows Forms control answers with a number made from its window, new
  each run. Seen on the test VM: the bank page reads `#country`, `.icon`;
  the WinForms fixture, whose controls have no names, reads none.
- **A combobox is `editable` only with the Text pattern, or a text box of
  its own**: Edge's and Chrome's `<select>`, and a Windows Forms list not
  typed in, say its value can be written, as a text field does, but
  nothing can be typed in it. Read as `editable`, the recorder took Edge's
  for a field, and a choice in its list for a click on the page under it.
  A desktop combobox typed in (the Run dialog's Open box, a Windows Forms
  `DropDown`) has the Text pattern on the text box inside it, which makes
  it `editable`. On the test VM: the fixture's "City" reads `editable`,
  its "Search By" list does not.
- **A Swing table's rows in view are worked out from the table's place**,
  as the bridge gives each cell as the renderer that draws it, with no
  place on the screen. Its rows share its height evenly, as they do unless
  the app sets a row's own height. The cells are read, with their row and
  column, but have no point to click.
- **A resized window may land a pixel or two from the size asked for.**
  Windows keeps the size of a window that is not DPI aware in its own
  scaled units, so on a screen at 150% it can take only some sizes; the
  answer says where the system placed it.
- **A picture of a rectangle wholly off the screen is an error**; one
  partly off has that part black.
- **What goes on the clipboard is kept out of Windows' clipboard history
  and cloud clipboard**, and emptying it after a paste empties only the
  driver's own text: a copy the person made since changes the
  clipboard's sequence number, and is left there.
- **`Close` waits at most 2 seconds** for the Java elements to be handed
  back, and says so when the bridge did not finish.
- **Recording** (`desktop.Capturer`): low-level mouse and keyboard hooks
  (`WH_MOUSE_LL`, `WH_KEYBOARD_LL`), on only while a recording watches, on
  a thread of their own that pumps its messages, as Windows calls such a
  hook through the queue of the thread that set it. A hook Windows refuses
  fails `start_recording` at once, saying so; hooks whose thread stops
  end the capture, which `read_recording` says. A hook only copies the
  press or key into a queue and lets it go on, as Windows takes off a hook
  that is slow; a press is handed to the core at once, which reads the
  element under the pointer while the app is still reacting. A key reaches
  the core by its name: a named key (enter, tab, an arrow…), a letter or a
  digit, with the modifiers held; a number pad's key or a punctuation key,
  whatever is held, as the character a US keyboard types, so Ctrl+Shift+=
  is a shortcut a run can play; a
  character typed as a Unicode key event (`VK_PACKET`, its scan code the
  character), as the emoji panel, the touch keyboard and some
  remote-desktop clients send, as that character, an emoji's two halves
  joined. A key typed is no step; it tells the core a field was typed
  into. The
  element with the keyboard focus (`Focused`) is UI Automation's
  `GetFocusedElement`, its middle read from its bounding rectangle. The
  element at a point is UI Automation's `ElementFromPointBuildCache`, then
  its ancestors through the control view's walker up to the top-level
  window, each with a read's properties (a password field stays
  `protected`, its value unread); an ancestor that is a row is read with
  its cells, for the row's texts. Whether the walk reached the window is
  asked before the chain is built, as a row is released there when it is
  read again with its cells. Every reference is released before the
  elements are handed back, as recording reads them and never acts on
  them. The driver's own
  `SendInput` passes through the hooks as a person's input does, which the
  real-desktop check relies on.

## How the driver ends on Windows

The program closes its backend once serving ends, with Ctrl+C and the stop
signal still caught, so a second Ctrl+C while it closes is ignored. It then
ends its process at once (`TerminateProcess`), not through the runtime's
exit: the Java Access Bridge's own unload step messages every Java app and
waits, so a Java app that stopped answering would keep the driver from ever
exiting. Should Windows refuse, it exits the usual way. A panic on the
program's main path is caught too, after the backend is closed, printed to
stderr, and ends the driver the same way with code 2.

## Where the code is

`internal/desktop/windows/`. A file for Windows alone says so by its name
(`_windows.go`), with no build line. Files without `_windows` in their name
do not call Windows, so they build and are tested on any computer: the
structs passed to Windows and their sizes, the ids and role mappings,
placing a table's cells, the thread queue.

| File | Holds |
|---|---|
| `backend_windows.go` | `Backend`, `New` and `Close`; offering a window to the readers in turn; sending each action to the reader of its element |
| `reader_windows.go` | The `reader` and `handle` interfaces, and the steps to add a third reader; what the readers share |
| `uia_windows.go` | The UI Automation reader: a window's read, its control patterns, its Grid, selecting text |
| `jab_windows.go` | The Java Access Bridge reader: finding and loading the bridge, a window's read, its tables |
| `record_windows.go` | Recording: the hooks and their thread, key names, the element at a point and its ancestors |
| `box_windows.go`, `box.go` | The recording's box (`desktop.Boxer`): a window of the driver's own on a thread it keeps, over every other, shaped by a region as a frame and its label so the element inside stays the app's own; it takes no press and no focus (`WS_EX_TRANSPARENT`, `WS_EX_NOACTIVATE`) and is a tool window with no title, so no read lists it. Where the element is, is read through UI Automation at the pointer; `box.go` holds its structs and where the frame and the label go, tested on every system |
| `win32_windows.go` | Windows and their processes, the foreground, the pointer and keyboard, an edit control's text, a classic button's posted click, the screen and its pictures, DPI awareness |
| `apps_windows.go`, `clipboard_windows.go` | The installed apps and starting one; putting text on the clipboard |
| `excel_windows.go`, `excel.go` | Excel through IDispatch: a workbook by its window, its table read, a row inserted, cells set, a save; `excel.go` holds DISPPARAMS and EXCEPINFO and puts a range's cells in rows, tested anywhere |
| `com_windows.go`, `consts_windows.go` | COM by vtable slot, BSTRs and VARIANTs; the ids, slots and flags passed to Windows |
| `layout.go` | The package's doc; the structs passed to Windows |
| `ids.go` | Roles, window classes, keys, UTF-16 text, command lines, app names, rectangles |
| `table.go`, `worker.go` | Placing a table's cells by row and column, and a table's rows in view; the thread queue |
| `desktop_windows_test.go`, `testdata/` | The real-desktop test and its WinForms, Swing and web page fixtures |

## Tests

- **Anywhere**: the structs' sizes and offsets, the role, window class and
  id mappings, placing a table's cells and finding its rows in view, the
  thread queue, which folder an app's own Java Access Bridge may load
  from, and that a pointer becomes a number
  (`uintptr(unsafe.Pointer(…))`) only in a system call's own arguments,
  where a buffer on the stack cannot move before Windows uses it.
- **On a real Windows desktop**: `TestWindowsDesktop` drives every tool
  through the shared real-desktop checks (`internal/desktop/conformance`)
  against a WinForms window (UI Automation), a Swing window (the Java Access
  Bridge) and a page in Chrome, and reads each effect back (on the WinForms
  window, a recording captures a click and a field left; on the page, its
  `<select>` reads as a dropdown, not `editable`, its search box as
  `editable` with its HTML id `#q`), a password field's text never shown
  among them; its Save dialog offers a name, which the path given must
  replace. On ARM64 it checks that setting the
  slider is refused. It runs when `DRIVER_TEST_DESKTOP=1`: in CI on
  GitHub's Windows runner (x64 only; the ARM64 runner cannot bring a window
  to the front), and by hand on the Windows test VM. `DRIVER_TEST_JAVA`
  names another Java to run the Swing window on (its `java.exe`, such as a
  32-bit Java 8's), the fixture compiled for it with `JAVA_HOME`'s
  compiler (or the path's); left out, `JAVA_HOME`'s Java runs it, or the
  path's.

## Decisions

- **`golang.org/x/sys/windows` is the first outside dependency.** Go's
  standard library has no registry access and only thin system-call
  helpers; this module needs both for apps, windows and input.
- **Moved, with the comments rewritten**: UI Automation, COM, the Java
  Access Bridge, Win32, apps, the clipboard, the thread queue, the table
  reader, the struct layouts.
- **Left behind until a module needs them**: the agent cursor and banner,
  the downloads folder, and the methods the new core no longer calls.
  Recording came back with the recording module, its hooks rewritten: the
  old ones queued a press and read its element later, on another
  goroutine, so a popup that closed on the click was gone by then.
- **The driver closes its backend when serving ends**, which hands Java
  elements back, and on Windows then ends its process at once
  (`TerminateProcess`), as described under how the driver ends.
- **Shared with the core, not copied**: `desktop.SameName` (an app by its
  name), `desktop.Interactive` (the roles a person acts on),
  `desktop.Modifiers` (the order modifiers are pressed in),
  `desktop.MaxTextRunes` (how much of an element's text is read), and
  `protocol.SameValue` and `desktop.OptionNames` (a classic list's item
  found, and its items named in a refusal, as the core does), and
  `desktop.UTF16Span` (a span of characters in the UTF-16 units Windows
  and Java count text in).

## Weak spots

- **A Swing option is typed, not yet clicked.** In CI the fixture's list
  opened on the click, but its popup's rows were not found within the
  wait (the popup may be a window of its own, outside the combo box's
  read), so the list was closed and "Bank Number" typed, which Swing
  picked, space and all; the option is never clicked so far. An editable
  Swing combo box, whose middle is its text box, and a long list's option
  out of view are typed the same way.
- **Recording on Windows has run by hand**, not yet in CI: the bank task
  in Edge, done by a scripted person (UI Automation to find, the real
  mouse and keyboard to act), on the x64 laptop and the ARM64 test VM,
  each step compared with the one before a fix.
- **A press is read after it reaches the app**, a moment after the button
  went down: a popup that closes the instant it is pressed can be gone
  first. Holding the press in the hook until its element is read would
  stop all input while an app answers, so it is not done.
- **A Java window is read whole for each read at a point** while
  recording, as UI Automation gives only its root: fine for a form, slow
  for a window of thousands of elements, where the bridge's own read at a
  point (`getAccessibleContextAt`) would be the next step. A table's cells
  have no place through the bridge, so a press on a Java table's row is
  captured as the table, which is no step.
- **A press beyond the queue's 256 waiting is dropped**, as the hook never
  waits; and the second taskbar, on another screen, is not taken as the
  launcher.

- **Excel's automation has not run from Go yet.** The object model it uses
  was checked on the laptop through PowerShell (a workbook found by its
  window, a Power Query load seen as `QueryTable.Refreshing`, a table's
  cells through `Formula`, a row put in with `ListRows.Add`, cells set, a
  save as), but Smart App Control refused every new build of the driver
  there, so the IDispatch calls by hand are checked by `go vet` and their
  structs' layouts alone; the real-desktop test does not cover Excel,
  which CI's runner does not have.
- A workbook whose data Excel was told not to load (the security bar's
  Enable Content not pressed) reads as loaded, its table empty.
- The real-desktop test runs only on x64 in CI; ARM64, like the test VM, is
  built and vetted, and tested by hand.
- A 32-bit Java app needs a 64-bit Java Access Bridge on the computer.
- A Swing table's cells have no place on the screen through the bridge, so
  one is clicked by a point on the window's screenshot; a table whose app
  gives rows heights of their own may show rows near the view's edges that
  are just out of it, or miss ones just in it.
- A panic in a goroutine other than the program's main one, such as a tool
  call's, still ends the driver through the runtime, whose exit may wait
  on a stuck Java app.
- A press can still be held up by what it opens where the element is no
  window of its own: a WinForms menu item, tool strip button, link label
  or grid cell whose click opens a modal dialog runs inside UI
  Automation's call, through the same older accessibility layer. The call
  ends after UI Automation's 10 second limit with "the app did not
  answer", the dialog still open.
- SAP GUI is read only through UI Automation for now, which sees little of
  it; SAP GUI Scripting would be the third reader.
- The driver is not signed. Smart App Control, on many new Windows 11
  computers, and an organisation's app control policy can refuse to run
  an unsigned program, so a release needs code signing with a publicly
  trusted certificate.
