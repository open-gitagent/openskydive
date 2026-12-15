# Driver on macOS

The macOS backend: what the driver core asks a system for, done on a Mac.
Nothing in it is seen above the `Backend` interface.

| Technology | For |
|---|---|
| The Accessibility API (`AXUIElement`) | Apps' elements: reading them, pressing, focusing, setting a value, selecting text; windows' frames, minimising, closing |
| Quartz (`CGWindowList`, `CGEvent`) | The window list, the pointer and keyboard, displays; while recording, a listen-only event tap on the person's presses and keys |
| `screencapture` | Pictures of the screen |
| AppKit | Running apps, the visible part of a display, the clipboard |

These are C and Objective-C, so the backend is the one part of the driver
built with cgo: `native_darwin.m` holds the calls into macOS (about 1,270
lines of Objective-C), `native.h` their shapes and the codes they answer,
and `backend_darwin.go` the rest.

## Interface

**To the core**: `macos.New() (*Backend, error)`, a `desktop.Backend` that
is also a `desktop.Releaser` (an element's handle is a retained
`AXUIElementRef`, given back once the core lets go), a
`desktop.TableReader` (a table's column headers; its rows are the window's
read's), a `desktop.Capturer` (recording: the person's presses and keys,
and the element at a point) and an `io.Closer` (it removes its folder for
screenshots).
`cmd/desktop-driver/backend_darwin.go` sets the program's backend to it.

**To the person who installs it**: the app that starts the driver (Comm
Head's, or Terminal while testing) needs **Accessibility** access, to read
and act on apps, and **Screen Recording** access, for pictures and other
apps' window titles. Without the first, every call says how to switch it on
in System Settings, after macOS's own prompt once; without the second,
pictures do. Recording also needs **Input Monitoring**, to see the person's
presses and keys: without it, `start_recording` says how to switch it on,
after macOS's own prompt once.

## What a caller sees

- **An app is asked to publish its elements at every read**: Electron
  apps publish a page's elements once a reader sets
  `AXManualAccessibility`, and Chrome once a reader asks the app for its
  role, which it takes for a screen reader at work. An app that just
  started may miss the first ask, so it is asked each time; the first read
  of an app waits a second for its page. A read with no page yet, or with
  almost nothing in a large window, is read again for up to 2 seconds.
- **An app whose window shows a web page is asked to publish all it
  knows** (`AXEnhancedUserInterface`, as a screen reader does), once:
  Chrome leaves values such as a checkbox's state out otherwise. Only such
  apps are asked, as some others move and size their windows slowly while
  it is on.
- **A page's tables read as on other systems**: Chrome on a Mac gives a
  cell with no name and its words in a text inside it, and the table's
  header row twice, as plain cells and as a group beside the rows. A cell
  takes its text's words as its name, and the first row of a table with
  such a group becomes its header row.
- **A window on another desktop, or of a hidden app, is listed**, by the
  title the window server gives it, so it is not taken for closed; reading
  it brings it into view first. **A minimised window** is found through the
  window server's list of window owners, which is current: AppKit's list of
  running apps goes stale in a program with no app loop, as the driver is,
  and leaves out an app started after it. Running apps are listed from
  both.
- **Minimise presses the window's minimise button**, as a person does; a
  window without one is set minimised.
- **A Mac has no maximised state.** Maximise fills the visible part of the
  window's display, the menu bar and the Dock left out; restore puts back
  the frame it had, from maximised or from minimised after maximised, and
  takes a window out of full screen. The driver keeps that frame, and
  lists the window as maximised while it has the frame it was given.
- **Bringing a window to the front waits** until its app is in front with
  that window focused, not just its app.
- **A read lists at most 3,000 elements, 80 levels deep**, and ends with a
  note when it stops short.
- **`open_app` with a launch path** opens an app bundle through Launch
  Services; a program (its path may hold spaces) or a command with its
  arguments runs as the driver's child, and ends with it.
- **Typing sends each character itself**, so the keyboard layout cannot
  change what lands; keys and shortcuts use the US layout's key codes, and
  Cmd is the core's `super`. A character with no key there is typed when
  it is pressed alone, and refused with a modifier (`cmd` and `+`).
- **Focusing an element is read back**: an app may take the set and leave
  the focus where it was, as a button does where keyboard navigation is
  off. An element that does not say it has the focus within half a
  second answers that it has no such action, so the core clicks it
  rather than type where the focus was, as on Windows.
- **Selecting text counts UTF-16 units**, as the Accessibility API does:
  the backend turns the core's characters into them with
  `desktop.UTF16Span`, as Windows does. A password field's
  text is never read, so none of it is selected and its focus is left
  where it was. Its value comes in the same call as its other attributes
  and is dropped there, never kept or shown.
- **A picture is taken in pixels and given in points**: on a Retina screen
  each block of 2×2 pixels becomes one point, so a point on the picture is
  a point on the screen. Only the part of a rectangle on the screen is
  captured, the rest black; a rectangle wholly off it is an error.
- **Listing windows asks every app with one for its windows**, each given
  half a second, so a hung app slows the list by that much, no more.
- **Pictures pass through a folder** only this user reads, because
  `screencapture` writes only to a file. The driver locks its folder while
  it runs and removes it when it closes; a driver killed while it captured
  leaves its folder, which the next driver's start removes.
- **What goes on the clipboard is marked** for clipboard managers to leave
  out of their history; the clipboard is never read. Emptying it after a
  paste empties only the driver's own text: a copy the person made since
  raises the clipboard's change count, and is left there.
- **One Accessibility call waits at most 4 seconds** on an app, then says
  the app did not answer.
- **Recording watches through a listen-only event tap** on mouse presses
  and key downs, on a thread of its own with its own run loop (the driver
  has no app loop), and lets every event pass. It only queues each press
  or key, as macOS switches off a tap whose callback is slow, and turns
  the tap back on if macOS does. A key held down repeating is one key;
  shift with a character alone types it, so it is no shortcut. A press
  reads the element at its point (`AXUIElementCopyElementAtPosition`) and
  its ancestors up to its window, as a read reads them; a Dock icon is in
  no window, so its window has only its app (`Dock`). The tap goes on
  first, so a refusal fails `start_recording` at once; then, before the
  first press is handed on, the apps with windows are asked to publish
  their elements, so a press in a web page reads what was pressed. The
  element with the keyboard focus (`Focused`) is the system-wide
  element's `AXFocusedUIElement`, its middle read from its position and
  size.

## Decisions

- **cgo, for this backend alone.** The Accessibility API, Quartz events and
  AppKit have no Go bindings in the standard library; the calls are
  Objective-C, in one file. The other systems' backends need no C
  compiler.
- **Moved, with the comments rewritten**: reading, actions, windows,
  screenshots, the clipboard, apps.
- **Recording moved with the new core's shape**: the event tap and the
  element at a point; left behind, the Accessibility notifications, the
  banner and the main thread's app loop, as the core reads the element on
  each press itself.
- **Left behind until a module needs them**: the agent cursor, a web
  page's access keys, and the call the new core no longer makes (the
  pointer's place).

## Where the code is

`internal/desktop/macos/`:

| File | Holds |
|---|---|
| `roles.go` | The package's doc; roles, key codes, modifier flags and a picture's scale, the same on every system so they are tested anywhere |
| `backend_darwin.go` | `Backend`, `New` and `Close`, and every call the core makes |
| `capture_darwin.go` | Recording: `Watch` (the event tap), `ElementAt` and `Focused` |
| `native.h`, `native_darwin.m` | The calls into macOS |
| `roles_test.go` | Tests of `roles.go`, on any computer |
| `desktop_darwin_test.go`, `testdata/` | The real-desktop test and its AppKit and web page fixtures; the screenshot folder's test |

## Tests

- **Anywhere**: the roles, flags, key codes and the keys a person
  pressed and a picture's scale.
- **On a Mac, without a desktop**: the folder screenshots pass through.
- **On a real Mac desktop** (it passes on macOS 26, arm64):
  `TestMacDesktop` drives the tools through the shared real-desktop
  checks (`internal/desktop/conformance`) against a
  native AppKit window, built from `testdata/Fixture.swift` with `swiftc`,
  and a page in Chrome, reading each effect back. It runs when
  `DRIVER_TEST_DESKTOP=1`, by hand on a Mac whose test-running app has
  Accessibility and Screen Recording access. CI cannot give a program
  those permissions, so it does not run there.

## Weak spots

- **The real-desktop test runs only by hand**, on a Mac with the two
  permissions, and does not drive every tool: `open_app`, `fill_file_path`,
  `scroll_view`, a browser's tabs and closing a window are checked on
  Windows and Linux, not yet on a Mac. Recording (`conformance.Record`) is
  in it, but has not run yet: it needs the test-running app to have Input
  Monitoring too.
- **A window an app hides but keeps** cannot be told from one on another
  desktop: it stays listed, and closing it says it is still open.
- **A window's id comes from a private call** (`_AXUIElementGetWindow`),
  found at run time; without it, an app's first window stands for all of
  them.
- **Keys use the US layout's key codes**: a shortcut's letter is the key in
  that place on another layout.
- **The driver must run in the signed-in person's session**, as on every
  system; started otherwise, it sees no desktop.
- **A browser the driver read keeps its screen-reader level on** until it
  quits, as it would after VoiceOver; it may then draw a little slower.
- **A table's header row is found by its shape** where Chrome gives it
  twice; a table whose first row holds the same words as such a group, but
  is no header, would read as one.
