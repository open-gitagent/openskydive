# Driver on Linux

The Linux backend: what the driver core asks a system for, done on a Linux
desktop that runs X11. Nothing in it is seen above the `Backend` interface.

| Technology | For |
|---|---|
| AT-SPI, over D-Bus | Apps' elements: reading them, pressing, focusing, setting a value, selecting text; tables |
| X11 and the window manager's EWMH | The window list; bringing a window to the front, minimising, maximising, moving, sizing and closing it; pictures of the screen; the clipboard |
| XTEST, an X11 extension | The pointer and keyboard |
| Desktop entries (freedesktop.org) | The installed apps, and the command that starts each |

Both protocols are spoken in Go, with no C, so the backend builds from any
computer and lint checks it as Linux.

## Interface

**To the core**: `linux.New() (*Backend, error)`, a `desktop.Backend` that
is also a `desktop.TableReader` (AT-SPI's Table: a table's size, its column
headers, and each cell by row and column), a `desktop.Capturer` (a
recording's presses and keys, the element at a point, and the element with
the keyboard focus, found by reading the front window for the element
whose states say focused, as AT-SPI has no call that names it) and an
`io.Closer` (it drops its
connections, which gives up the clipboard). It is no `desktop.Releaser`: an
element's handle is its app's bus name and the object's path there, which
holds nothing in the app, so two reads of one element give equal handles.
`cmd/desktop-driver/backend_linux.go` sets the program's backend to it.

**To the desktop it runs on**: `$DISPLAY` names an X server with XTEST; a
window manager that follows EWMH runs; and a D-Bus session with at-spi2-core
gives the accessibility bus's address (without a session bus, the
`AT_SPI_BUS` property at-spi leaves on the X root window does). The driver
connects to the accessibility bus on the first read, not at start, so a
desktop without one still takes input, and it switches accessibility on as
it connects, which GTK apps act on. Each step of finding and joining
that bus waits at most 10 seconds (time for the session bus to start
at-spi's launcher), and no session bus is started for it: a bus that
takes the connection but never answers would otherwise hold every
AT-SPI call behind it. Chromium and the apps built on it
publish their elements only when started with accessibility on: `open_app`
starts every app with `ACCESSIBILITY_ENABLED=1`, which they read.

## What a caller sees

- **A window's elements are found by its app's pid** on the accessibility
  bus, and among that app's windows by the window's title, else by where it
  is on the screen. An app that publishes no elements is answered with how
  to start it so it does.
- **A read walks at most 5,000 elements, 64 levels deep**, asking 12 at a
  time, and each AT-SPI call waits at most 2 seconds on its app before it
  says the app did not answer. A window with more ends with a note to
  narrow with `query`, and a read in which the app did not answer for some
  elements ends with a note saying how many are missing. Hidden elements,
  and what they hold, are left out; one visible but scrolled out of its
  view is marked `offscreen`, so it is not clicked. A role the driver does
  not know is a `group`, as on the other systems.
- **A field's text is read whole**, up to the core's limit, and a page's
  rich editor gives each of its lines, where its own text holds only a mark
  for each. A password field's text is never read: it has no value in a
  read, and none of it is selected.
- **`fill_field` sets text only where the app gives AT-SPI's EditableText.**
  GTK's fields do; a Chromium page's do not, so there `fill_field` says to
  type instead (`type_keys` or `paste_into`). A slider or a spin button
  takes a number through Value.
- **A dropdown's value is its chosen option**, the selected child through
  AT-SPI's Selection, or that of the menu within it, as Chromium gives one:
  a combo box has no text of its own. Choosing one presses the option in
  its opened menu, as the core does on every system; checked on GTK's
  combo box and a Chromium page's `<select>`.
- **An element that has the focus already is not focused again**, since
  GTK's entry selects all its text each time it takes the focus, which
  would undo a selection made in it.
- **Selecting text gives the element the focus first**, as a drag over it
  would, so keys typed next replace the selection. AT-SPI counts characters
  as the core does, so no offsets are turned. In a rich editor, where the
  read shows lines its own text holds only marks for, a part of a line is
  not found, and the answer says to select with the keyboard or a drag.
- **Windows are managed through the window manager**, as EWMH and ICCCM
  have it: brought to the front with `_NET_ACTIVE_WINDOW`, minimised with
  `WM_CHANGE_STATE`, maximised and restored with `_NET_WM_STATE`, moved and
  sized with `_NET_MOVERESIZE_WINDOW`, and closed with `_NET_CLOSE_WINDOW`
  (else the window's own `WM_DELETE_WINDOW`), so its app may ask first
  whether to save; an app is never killed. Without a window manager, a
  window is raised and given the focus directly, and minimise, maximise and
  restore are refused. An app takes keys only once a window manager has
  made its window active, so a desktop needs one.
- **A window's bounds are its client area**, the frame the window manager
  draws around it left out; a move or resize places the client area.
- **Typing presses each character's key** on the X server's keyboard map,
  with Shift where the character needs it; a line break, whether `"\n"`,
  `"\r"` or `"\r\n"`, is one Enter, as on the other systems. A character
  the layout has no key for is typed on a spare keycode mapped to it for
  the moment, and the keycode is given back after. X tells every client
  of each such change to the keyboard map, so the driver's connection
  reads and drops what X sends it unasked: the X library stops reading
  replies once 5,000 such events wait unread, and every call would hang.
- **The screen's size is read again each time** it is needed, for a
  picture, a point or the pointer, so a display resized while the driver
  runs is seen at once.
- **Pictures are read from the root window**, each colour found by the
  visual's mask for it. A rectangle partly off the screen has that part
  black; one wholly off it is an error.
- **The clipboard is a selection the driver owns.** X keeps no clipboard
  of its own: the owner of the `CLIPBOARD` selection hands its text to each
  app that pastes. The driver owns it while it holds `paste_into`'s text,
  through a window of its own on a connection of its own, and gives it up
  when the text is emptied or the driver closes. Told it lost the
  selection, it first asks the X server who owns it now, so a notice
  queued before it took the selection again does not drop new text. The
  text is marked for
  clipboard managers to leave out of their history, and what another app
  put on the clipboard is never read.
- **The installed apps come from desktop entries** in `$XDG_DATA_HOME` and
  `$XDG_DATA_DIRS`, the user's first; an entry that is hidden, runs in a
  terminal, or whose `TryExec` program is missing is left out. `open_app`
  takes a launch path (an entry's command as `find_apps` shows it), an
  app's name or its entry's id, or a program on the `PATH`, and starts it in
  a session of its own, so it outlives the driver.

## Decisions

- **Two outside dependencies, both pure Go.** `github.com/godbus/dbus/v5`
  speaks D-Bus, which AT-SPI runs over, and `github.com/jezek/xgb` speaks
  X11 and its XTEST extension. The standard library speaks neither, and
  without cgo the backend builds and is vetted from any computer.
- **X11 only.** On Wayland, AT-SPI still reads apps, but no program may
  list other apps' windows, send them input or take pictures of the screen
  except through the desktop's portals, which ask the person first; the
  driver must do these unattended. A session signed in to Wayland
  (`XDG_SESSION_TYPE=wayland`, or `WAYLAND_DISPLAY` set) is refused as
  the driver starts: its X display is XWayland's, which lists only the
  apps that run on X, takes input only for them and gives pictures black
  where a Wayland app is, each without an error.
- **Moved, with the comments rewritten**: AT-SPI reading and actions,
  tables, the X11 windows, input and pictures, the clipboard, desktop
  entries.
- **Recording takes the person's presses and keys from X's RECORD
  extension**, which hands a connection every key and button press the
  server delivers, whichever window takes it, the driver's own XTEST input
  among them. The context is made on the driver's connection; its data
  comes on a second connection the driver dials and reads itself, as the
  X library matches one reply to each request and RECORD answers its one
  request with a reply for every event. A key is named from the keyboard
  map's first keysym (so a capital comes as its letter with Shift held);
  a modifier's own press, the wheel and a key with no name are not
  reported. X11 only: a Wayland session has no RECORD. A server without
  RECORD fails `start_recording` at once, saying so; data that stops
  before the recording does ends the capture with an error, which
  `read_recording` says.
- **The element at a point** is AT-SPI's `GetAccessibleAtPoint`, asked
  down from the front window's frame there, then the deepest element's
  parents followed back up to the frame: a browser answers with its
  deepest element at once, which would skip the rows and containers a
  step's target names. A popup on top at the point, as a dropdown's open
  list (a window the window manager does not manage, so in no list), is
  in the window it is transient for, else the front window of its
  process; that window is given alone, and the core reads it whole and
  finds the element by its place, as the popup's elements lie under no
  element at the point on the window's frame.
- **Left behind until a module needs them**: AT-SPI's events, the banner
  window, and the calls the new core no longer makes (the clipboard's
  change count, the pointer's place, the downloads folder).
- **Shared with the core, not copied**: `desktop.SameName` (an app by its
  name), `desktop.Interactive` (the roles a person acts on),
  `desktop.MaxTextRunes` (how much of an element's text is read) and
  `desktop.Pad` (a picture of a rectangle partly off the screen).
- **The real-desktop test runs in Docker**, on an X desktop the image
  brings up, so it runs the same in CI and on any computer with Docker,
  Linux or not.

## Where the code is

`internal/desktop/linux/`. A file for Linux alone says so by its name
(`_linux.go`), with no build line. Files without `_linux` in their name do
not call the desktop, so they build and are tested on any computer.

| File | Holds |
|---|---|
| `roles.go` | The package's doc; AT-SPI's interfaces and states, the driver's role and states for an element, what a D-Bus error means, overlaps |
| `x11.go` | Keysyms, the keyboard map's index, a picture's pixels; a recorded key's name, the presses in RECORD's data, the display's cookie |
| `apps.go` | Desktop entries, their command lines, and the command `open_app` runs |
| `backend_linux.go` | `Backend`, `New` and `Close`, and each call the core makes, handed to AT-SPI or X |
| `atspi_linux.go` | The accessibility bus; a window's frame and its read; pressing, focusing, setting a value, selecting text |
| `bus.go` | Connecting to a D-Bus bus within a time limit |
| `table_linux.go` | Reading a table through AT-SPI's Table |
| `x11_linux.go` | The X connection: windows and the window manager, the pointer and keyboard, pictures |
| `clipboard_linux.go` | Owning the `CLIPBOARD` selection and answering apps that paste |
| `record_linux.go` | Recording: the presses and keys through RECORD on a raw second connection, and the element at a point through AT-SPI |
| `apps_linux.go` | The running and installed apps; starting one |
| `roles_test.go`, `x11_test.go`, `apps_test.go`, `bus_test.go` | Tests of the files without `_linux`, on any computer |
| `desktop_linux_test.go`, `testdata/` | The real-desktop test, its GTK fixture and web page, and the image and script it runs in |

## Tests

- **Anywhere**: a Wayland session known by its environment, a bus that
  never answers given up on, which window a popup belongs to, roles and
  states, D-Bus errors, overlaps, keysyms, the keyboard map, a picture's
  pixels, a recorded key's name, the presses in RECORD's data, the
  display's cookie, desktop entries and their command lines, and finding
  an app by its launch path, name or id.
- **On a real X desktop**: `TestLinuxDesktop` drives every tool through the
  shared real-desktop checks (`internal/desktop/conformance`) against a GTK
  window, from `testdata/fixture.py`, and a page in Chromium, reading each
  effect back. It runs when `DRIVER_TEST_DESKTOP=1`. `make desktop-linux`
  builds the test for Linux on the machine's architecture, builds the image
  in `testdata/` (Debian with Xvfb, fluxbox as the window manager,
  at-spi2-core, GTK and Chromium), and runs the test in it, after the
  window manager says it runs. CI runs it on GitHub's Ubuntu runner
  (`desktop-linux.yml`); by hand it runs on any computer with Docker.
- **What a Chromium page cannot pass**: `conformance.ReplaceFocused` sets
  its field with `fill_field`, which a Chromium page's field refuses (see
  above), so it runs on the GTK window; on the page, the test checks that
  `fill_field` is refused and that the select-all shortcut and text aimed
  at the search box replace its value.

## Weak spots

- **Wayland is not supported**: the driver needs an X11 session, so a
  desktop that signs in to Wayland must be switched to X11 first; the
  driver refuses to start in a Wayland session, saying so. The refusal
  is tested by its environment alone, not on a real Wayland desktop.
- **A Chromium page's fields cannot be set through accessibility**, so an
  agent types or pastes into them.
- **`highlight_text` cannot select inside a rich editor's lines**, such as
  a page's `contenteditable`: each line is an element of its own, and the
  editor's own text holds only a mark for it, so the text the read shows
  is not the text the selection counts in. Selecting across lines would
  need a selection in several elements at once, which AT-SPI's Text does
  not take.
- **A window on another workspace reads as closed.** Window managers that
  unmap the windows of the workspaces not shown, as fluxbox does, leave
  them neither viewable nor minimised, and the window list leaves out an
  unmapped window that is not minimised, since that is also how an app
  hides one. The window is listed again once its workspace is shown.
- **Only fluxbox is tested.** Other window managers follow EWMH too, but
  may place, maximise or restore a window differently.
- **A read asks each element at least four calls**, each a round trip to
  its app, so a large page reads in seconds rather than milliseconds.
- **Typing a character the layout lacks** waits about 30 milliseconds for
  apps to learn of the borrowed key, so text full of such characters types
  slowly.
- **The clipboard's text goes in one request**, without ICCCM's transfer
  in parts, so text larger than the X server takes at once (about 256 KB)
  is refused; the core's limit of 10,000 characters stays well below it.
- **The driver must run in the signed-in person's session**, as on every
  system, with `$DISPLAY` and the session's D-Bus; started otherwise, it
  sees no desktop.
