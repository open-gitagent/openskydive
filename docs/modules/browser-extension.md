# Browser extension

The driver's way into a web page itself, where the accessibility layer
shows only part of it: each element with its label, id and place, what a
person does in the page while recording, and the page's outline for the
agent. One extension for Chrome, Edge and Firefox (`extension/`, Manifest
V3, plain JavaScript with no build step), and its link to the driver
(`internal/desktop/browser`). ADR 0014 holds the decision; this note, how
it is built.

```
 page ── content script ──▶ extension (background)
                               │ native messaging: the browser starts
                               ▼ desktop-driver as its host (stdin/stdout)
                         desktop-driver browser-host
                               │ local socket, this user only
                               ▼
                         desktop-driver mcp ── the driver's tools ──▶ Comm Head: runner, guard, gitagent
```

## Interface

**`internal/desktop/browser`**:

- `ReadFrame`, `WriteFrame`: one message as browsers frame them, its length
  in four little-endian bytes, then its JSON; at most 64 MB (`ErrTooLarge`).
- `Listen(path, onEvent) (*Link, error)`: the driver's end, a socket of
  this user's alone (0600), in a folder the driver makes 0700 when it is
  not there (on macOS it is the install folder, which the installer makes
  0755; the socket's own rights and the check below hold all the same). A
  connection from another user is closed at once (`sameUser`: the
  kernel's peer credentials on macOS and Linux; on Windows the process
  the socket names, `SIO_AF_UNIX_GETPEERPID`, and the user its token
  holds; a process that cannot be asked is refused). A failure to accept
  that passes, as running out of file handles, is tried again 100 ms
  later; only closing the link ends it.
  Each host that connects is a `Browser` of its own, as each browser,
  and each profile of one, runs a host: all stay connected together. A
  connection is a browser from its first message on, so one that only
  tries the socket never counts as one.
  - `Browsers()`: those connected now. `Connected()`: whether any is.
    `Close()` closes every connection.
  - `Browser.Call(ctx, call, params) (json.RawMessage, error)`: a call
    to that browser's extension, by id; `ErrNoExtension` at once when it
    is gone, so the driver falls back to accessibility; the extension's
    own error in its words. A call over the 1 MB a browser takes from its
    host is refused before it is sent, as a browser closes a host that
    sends more. Its write ends at ctx's deadline, as a host whose browser
    hangs stops reading, and a write that fails closes the connection, as
    part of the call may have gone: the browser is then gone.
  - Each message an extension sends of its own (`{"event": …}`) goes to
    `onEvent`, and to each `Handle`r, with the browser it came from.
- `Host(ctx, in, out, path, retry)`: the native messaging host. It passes
  each message between the browser (its stdin and stdout) and the driver,
  dialling a driver not there yet, or restarted, every `retry`; it tells
  the extension each time it reaches one (`{"event": "driver"}`), and the
  extension answers with hello; and when the driver's connection closes
  (`{"event": "driver_gone"}`), so the extension turns off a recording
  no one hears. It ends when the browser closes its input.
- `SocketPath()`: the user's folder for programs (macOS: Application
  Support; Linux: `$XDG_RUNTIME_DIR`, else the config folder; Windows:
  local application data), `OpenSkydive/browser.sock`.

- `NewPages(link, backend) *Pages`: the driver's `desktop.Pages`. A
  browser's window (`desktop.IsBrowser`) is read as the page of the tab
  whose title the window's title starts with, among the windows of every
  browser connected: one in a browser of the window's own app first (each
  says its name: `edge` for a window of `msedge`), then the longest
  title, then the focused window's. A window none matches, but whose
  browser is of the window's app and shows a tab with no title in front
  (a page the extension may not see, as the new tab page, which a
  browser gives it no title for), is that browser's all the same, the
  focused one first: its tabs are listed, and what is typed in its bar
  is the extension's to tell. It is read as accessibility gives
  it, its tabs, toolbar and whatever else the browser draws, with its
  page's part, the `document`, read from the page instead (its value the
  page's address, its elements each with a handle by its browser, its tab
  and its number). A frame of the page's own site is the page reader's:
  read into as a `frame` element (named by its title, its value its
  page's title) holding its page, its elements acted on in it and placed
  on the page's screen through the frames around them; the same frame's
  document as accessibility read it is given back, so it is read once.
  Another site's frame, which the browser keeps from the reader, stays
  as accessibility read it: a document of its own after the page's
  elements, acted on through accessibility.
  So what is outside the page, as the browser's own dialogs, is still
  read and acted on through accessibility. A read that fails, or takes over 5 seconds, is
  left to accessibility. A click on a page's element goes with the real
  pointer at the place the page gives: a press from the page's own script
  carries no person's gesture, and a browser then skips the history it
  makes (Back goes nowhere) and refuses the windows it opens. Where the
  page's place on the screen is not known, the element is pressed in the
  page. Focus, set and a dropdown's options go to the page; an element gone from it is `desktop.ErrGone`.
  Focus is refused for an element whose tab is not the one in front of
  its window, by the driver and again by the extension, and the page
  refuses it while it does not have the keyboard focus half a second
  after: the keys sent after a focus are the system's and go to the page
  in front, so they would reach another page. Where an element
  is on the screen is its place in the page's view, scaled by the view's
  place on the screen, which accessibility gives as the window's
  document, found again when the view's size changes.

  - `Capture(ctx, seen) (flush, err)`: the extension captures what a
    person does in every page, until `ctx` ends; each action reaches
    `seen` in the order it came, in the browser's own window (found by
    the page's title), after the window and its page. A browser that
    connects while it runs is told to capture too. `flush` has each page
    give what it still holds, and returns once `seen` has taken it. The
    end of one capture never lands on the next, so a recording stopped
    and started again at once keeps its pages.
    `Capturing(ctx, w)`: whether window `w`'s page has the recorder in it
    now, which a browser's own pages never have.
  - `Browsers(ctx)`: the name of each browser whose extension answers,
    which the driver's `find_browsers` gives, a computer's health shows
    (`browsers`), and its card on the Console says: connected in which
    browsers, or pages read through accessibility.

**The core** (`internal/desktop/pages.go`): `Options.Pages`, consulted
before the backend for each read of a window and each action on an
element it owns. While recording, what a page's extension captures
becomes the recording's actions (`pageAction`), and the driver's own
capture leaves out a press or a key in such a page, so nothing is
captured twice; a press outside it first has the pages give the field
the person was in there, and stopping does too. Whose the keys are
follows the last press: the page's after a press in it, the driver's
own after a press elsewhere; with no press yet, or after a shortcut,
which may move to another app, the next key asks where the keyboard
focus is. A press or a key in a frame of a page is the driver's own to
capture, as the extension does not see into it. A page whose extension
does not capture, and every other app, is captured through
accessibility as before.

**`desktop-driver`** takes `browser-host`, and the browsers' own ways of
starting a host (`chrome-extension://…/`, with `--parent-window` on
Windows; Firefox's manifest and extension id), as host mode.
`DRIVER_BROWSER_SOCKET` names another socket, for tests.

**The extension** (`extension/`):

- `manifest.json`: the key that fixes its id on Chrome and Edge
  (`aolgjgifehloahplohbhbhklfgbdaifd`), its id on Firefox
  (`agent@openskydive.run`); permissions `nativeMessaging`, `scripting`,
  `contextMenus` (its own entries in the right-click menu), and every
  page, which also gives each page's title and address: no `tabs`, which
  would add those of the browser's own pages.
- `page.js`: the page's reader, put in a page when the driver first asks
  of it, or a recording starts, and in no other (turning a recording off
  and a flush leave a page without it as it is), in the extension's
  isolated world, out of the page's own scripts' reach.
  Each visible element with a role (its own, or its tag's and type's; a
  text or search box that suggests as one types, `aria-autocomplete`
  list or both, is a combo box, as a docs site's search),
  its name (aria-labelledby, aria-label, its label, alt, the text it
  shows, title, placeholder), its value, states and HTML id, a field's
  label (`l`, its `<label>`'s words, or what `aria-labelledby` points at)
  and the hint it shows empty (`h`, its placeholder), other ways to find
  it again (ADR 0017), and the texts between such elements; at most
  5000 in the page's order, and past that only what is in the view (one
  with no box of its own, as an inline link around a picture placed
  elsewhere, where what it holds is), so a dialog or menu an app puts at
  the end of a long page's body is read.
  Shadow roots, open and closed, are read as their host's children (a
  closed one through `chrome.dom.openOrClosedShadowRoot` on Chrome and
  Edge, `openOrClosedShadowRoot` on Firefox, an HTML element's alone),
  and a frame of the page's own site as the frame's. What shows is
  judged as the browser lays it out: a wrapper with no box of its own
  (`display: contents`) and an element only made invisible
  (`visibility: hidden`) are read for what they hold, as an element
  inside may show; one not laid out (`display: none`,
  `content-visibility: hidden`) or `aria-hidden` is left out with all it
  holds. A name from what an element shows takes, as accessibility
  does, the words its style puts before and after its own (`::before`,
  `::after`) where they show, but an icon font's glyphs (characters for
  a font's private use); what a shadow root's slot shows, the page's
  words put in it, else its own; and, for each part labelled for a
  person who cannot see it, its label in place of what it shows: an
  `aria-label`, a picture's alt, a drawing's `<title>`. A field for a
  file is a `button`, as is a `details` section's summary, expanded or
  collapsed. The page's `:hover` rules are read as CSS reads a
  selector (escapes, brackets), as utility classes such as
  `hover:bg-[#eee]` write them. An element with no role that takes a press (a
  click handler or a tab stop of its own, or the pointer's hand where the
  element around it has none) is read as a text of its words, or of its
  title when it shows none, as an icon, with a number to press it by; and
  every role a recording tells a press on (a cell, a list's item, a
  column's header) can be pressed. One that takes a press with no words
  and no title at all (an icon, a tree's toggle) is a nameless `button`,
  with a number to press it by. A card among cards alike (an element with
  no role, one of two or more children of its parent of the same tag and
  class, holding a button, link or box of the same role and name as
  another of them holds, as six products' "Add to cart") is read as a
  `listitem`, in a read and in a step's chain, so a step on its button
  names the card by the texts it shows, as a table's row; a row's texts
  take its links' words (a card's title is often a link) and what its
  buttons show inside them, not its buttons' names. A part of a custom
  element's shadow root takes no press of its own when the custom element
  has a role a person acts on (an option, a button), as a select's option
  drawn by its own shadow root: a press there is on the option, named by
  its role and name as a native one. A list's row (a `row`, `listitem`,
  `treeitem` or `option`) wholly outside the view of the part of the page
  that scrolls it is `offscreen`, as a virtualized list keeps a few rows
  past its view in the page. A progress bar's value (a `progressbar`
  or `meter`) is how far its task has come, `aria-valuenow`, else its
  `aria-valuetext`, as accessibility gives it; the outline shows
  `aria-valuenow`, so an action's evidence holds it. A field drawn as sections, a `group` of two
  or more spin buttons (month, day and year, as a design system's date
  field draws them), is one field: `editable`, its value its sections'
  words and what stands between them ("08/15/1995"), without the
  invisible marks a page puts around each, "" while no section has a
  value (`aria-valuenow`); a press or typing in a section is in the
  group, so the recording tells one set of the whole date when the
  field is left, never typed key by key; a set through the page is
  refused, as only keys typed in each section fill it. An element the page marks `aria-busy` is
  `busy`. Never read: scripts, styles, `<meta>`,
  hidden inputs, another site's frames, and the value of a field that holds a secret
  (`isSecret`): one of type password, or that ever was while the reader
  was in the page (a page that shows a password in clear only changes the
  field's type); one the page marks for a password, a one-time code, a
  card's number or its code (`autocomplete`, in any case); one whose name,
  id or label says it holds a secret (a word such as password, pwd, otp,
  cvv, token or secret, or api key); one the page's style masks as a
  password's (`-webkit-text-security`); and a box of a code typed a
  character a box (four or more inputs of one character, and no other). An element's number starts at a place of
  the page's own, so one kept from the page a tab showed before finds
  nothing. Actions: a press as the page's own click, a value through the
  field's own setter with its input and change events, a dropdown's
  option by its words, a rich editor's text as typed; a rich editor
  focused for typing that has not the focus gets the caret at the end of
  its text, as a press below its last line puts it, and one that has it
  keeps its caret, as after a key that bolds what comes next; an element out of
  view is scrolled to first, and before its place is given too. And the page's
  outline (`outline`): each element that says something (a field, a
  button, a link, a table's parts, one with an id or a role), indented as
  it sits, with the attributes that tell it apart (id, name, type, role,
  label, aria words, a link's address with no query, a field's value), a
  dropdown's options, and the texts between them, at most 60,000
  characters; any token put as `⟪token⟫` before it leaves the page, and
  the guard seals tokens again on the way out. gitagent reads it through
  the driver's `outline_page` when a window's read does not tell elements
  apart.
  The recorder is in `page.js` too, quiet until a recording runs
  (`record.js` turns it on in each page that opens meanwhile, as a
  content script registered only while one runs). It listens as events
  go down, before the page's own handlers:
  - a press (`mousedown`) is a click on the element it acts on: a
    label's own control, or the nearest around what was pressed that is
    a button, link, option or cell, or that takes the press with no role
    (a card around its words, named by all of them; an icon, by its
    title); a press on words that only sit there, or on a blank part of
    a section, a form or a dialog (as to leave a field), records nothing
    but the field left;
  - a press on a field is a click when it opens something: the field
    says it does (`aria-haspopup`, `aria-expanded`, its own `combobox`
    role, a date input or one a date picker's class holds), or a list,
    menu, dialog, grid or calendar that was not showing shows within
    500 ms of the press, before any typing; otherwise it only enters the
    field. Such a press is told once it is known, or at the person's next
    action, whichever comes first, keeping its own time. A press on a part
    of a widget around one such field, as a custom select's placeholder
    or frame, is a press on that field;
  - a suggestion picked from the list of the box typed into (the list the
    box names in `aria-controls`/`aria-owns`, or a popup that showed just
    under or over it after it was entered), with Enter or Tab (the option
    its `aria-activedescendant` names, or the one marked selected or
    focused) or by a press on it, is a `choose` of the option's words in
    the box, and the letters typed are no step;
  - a press in a calendar the editable date field's own press opened (a
    popup that showed for it), or a choice or typing in a list of it, as
    its month's or its year's, is no step: once the field's value changes,
    within 500 ms, that value is told as the field's `set`, in place of
    what was typed there, and the calendar is done with; a press that
    changes nothing, as to another month, is nothing, and what was typed
    is told as ever. A grid, a dialog or a calendar elsewhere in the page
    is pressed as any element;
  - an action on an ad, or in one, is never told: an element around it
    labelled or classed as an ad or sponsored, holding an ad network's
    slot (`data-ad-slot`), linking to an ad network (doubleclick.net,
    googlesyndication.com, googleadservices.com, 2mdn.net), or showing a
    "Sponsored", "Ad" or "Advertisement" badge;
  - typing or pasting marks its field, whose value is told once the
    person presses elsewhere, leaves it (Tab, a change), or the page or
    the recording ends; a date's or a time's own input (`type="date"`
    and the like) is not left by a change, which it fires at each key
    that leaves a whole date in it ("0002-12-15" as the year's first digit
    is typed), so it is told once left, with the date typed; a dropdown's
    choice at once; a secret's field,
    and a value shaped as a token (as the outline finds one), as
    protected, never its value;
  - Enter and Escape are a press after the field's value, but in a
    dropdown, whose list they close: its choice alone; in a box of
    several lines Enter is a new line and no step, unless the page takes
    it to send what was typed, as a chat's box does: the box is empty a
    moment later, and what it held is told, then the key; a copy is told
    with what it copied, from the field the cursor is in (all of its
    text, selected) or else the element whose whole text is selected; a
    copy of part of a text, with nothing selected, or of a secret or a
    token, is no step; any other shortcut is a press; typing is no
    step.
  - a right press is held: the browser's menu then shows the marks
    (Check this shows, Wait for this, Only when this shows) while a
    recording runs, and one chosen is told on the element pressed, a
    check with what a field holds, once; with none chosen, the press is
    told as a right click once something else is. One chosen in a frame
    marks nothing, as the page's reader is not there: the mark keys do.
  While a recording runs, a box follows the pointer: a frame around the
  element a press would act on, labelled with what a step would name it
  by (`radio "Select" in the row showing "Example National Bank"`),
  grey until counted, then green when that names one element of the page
  and red, with how many are alike, when it names several, so the person
  sees a step that would not play before recording it. On a page with
  more elements than a read gives (5000), one or none found stays grey,
  saying the page is too large to count. It sits in a closed shadow root
  of its own, so the page's scripts see the element that holds it and
  never what it says, takes no press, and is never read. It goes once its element is gone or has moved, looked at
  every 200 ms while it shows, as a popup closed by its own Go button
  under a pointer at rest; the next move frames what is there then.
  Each action carries when it happened, and the driver keeps it after any
  press of the person's outside the page that came first and is still
  being read through accessibility, which takes a moment. A mark's keys
  (Ctrl+Alt+Shift with C, W or O) are no shortcut step: the driver marks
  the element under the pointer.
  Each action names its element as a read does, after the elements with
  a role it sits in, a row with its cells, and says whether the page had
  the keyboard focus (`focus`). A key pressed with no element of the page
  focused, as Ctrl+K that opens a docs site's search, names no element
  (an empty chain): the driver captures it as a press in the browser's
  window, as the page's whole text would name nothing a run could find. An action whose way of naming its
  element finds several tells the element's place among them (`nth`,
  from 1, in the page's order). The pointer resting where the element
  pressed next first showed (a card that shows its link under the
  pointer) is told as a `hover` on what was pointed at, before the press,
  its evidence saying what appeared. A set whose page answered the keys
  themselves (a text it shows changed while the field was typed in,
  beyond the field and its suggestions) is told `typed`. Typing in a
  rich editor (an editable part of the page, not a field) is told as what
  it added: the editor's text as it was before the typing began (at the
  first `beforeinput` since its last set was told, as an editor may put a
  key's text in itself, with no input event), when it begins the text now, is left out, and the
  set is told `appended`, its value what was added at the end, with its
  line breaks (`"\nCall the bank"`): a run types it there, never the
  whole text over the editor's formatting. A key that bolds (Ctrl+B) is a
  press between two such additions. A rich editor's value, in a read and
  in a set, is its text a paragraph a line: a line break for each `<br>`
  and between blocks, no-break spaces as spaces, none at its very end. A range input is
  a field: its final value is a set, never a click. A press on the parts
  of a slider around its range input (its track, as a widget library
  hides the input under it) is a press on the input, and a slider pressed
  or moved by its arrow, Home, End or Page keys is told by its value once
  left, though its page moved it with no event of the input's own. A press the driver
  is about to make with the real pointer can be watched for: `watch`
  arms a watch for the next press on an element or inside it, for five
  seconds, and `reached` says, once, whether it came there, waiting up to
  half a second for one that lands late.
  An event that begins in a closed shadow root comes with its path cut
  at the root's host: its target is found in the root, at the pointer
  for a press, else as the root's focused element, down through closed
  roots inside it, so a step names what was pressed or typed in, and a
  watch sees a press land there.
  A press that acts on another element than
  the one pressed, as one on a label for the box it names (which a styled
  form hides under its label), names the box, and comes with what was
  pressed as a chain of its own (`via`), so a step means the box and may
  press the label when a click at the box misses; a press on the element
  itself, or on what only holds it, has none. A label that acts for a
  control reads as words with a number to press it by, and its HTML id.
  Its element comes with its other ways to
  be found again: its label and placeholder as a read gives them, its own
  words (`t`, at most 80 characters) and the words of the three named
  things nearest it in the part of the page it sits in, nearest first,
  what it sits in aside (`x`). Only events the browser
  itself made count (`isTrusted`), so a page's script cannot record a
  step.
  Each action comes with its evidence (`evidence`, ADR 0017), for whoever
  writes the steps: `around`, the outline, as `outline` gives lines, of
  the nearest form, dialog, section or main part its element sits in
  (else the page's body), as it was when the action was made, which for
  a press or a key is before the page reacted, cut to 4000 characters
  around the element's own line with `…` where it was cut; and
  `changes`, at most 40 lines of what differs between the page before
  the action and the page once it settled: `+ page <address>` for a page
  gone to, `~ textbox "First Name": "" → "Asha"` for a value or a state
  that changed, `+ dialog "Thanks"` for an element that appeared (with
  `= "value"` when it holds one) and `- ` for one that went, each
  element named as a step names it. The page before is looked at as the
  action's event comes; for a field typed in, at the press or key that
  entered it. The page after is looked at 600 ms on, or at the person's
  next press or key, a flush, the recording's end or the page's going,
  whichever comes first: an action is sent only then, in order, so each
  reaches the driver up to 600 ms after it was done, with its own time.
  The action that led to another page is told it (`+ page`), where the
  browser tells the page where it goes (the Navigation API). A secret's
  value is in none of it, and anything shaped as a token is `⟪token⟫`,
  in the names and values of a step's chain as well.
  A value typed now in a secret's field of the page, of 4 characters or
  more, is put as `⟪hidden⟫` in all the page sends, a call's answer and
  error and each action alike, so a page that shows its password as text
  (a practice login's "Password: Password123") never lets it out; the
  value itself never leaves the page.
- `background.js`: connects to the host `run.openskydive.agent`, again 5
  seconds after it closes; answers `{"id", "call", "params"}` with
  `{"id", "result"}` or `{"id", "error"}`; says `hello` when the driver
  is there: the browser, its version, each window's tab shown and all its
  tabs (id, title, address cut to scheme, host and path, and which is
  shown), whether the window is focused, and whether it may read every
  page (`pages`); `show` brings a tab to the front; `load` loads the
  first of its addresses in a tab, the others in new tabs beside it,
  brings its window to the front, and answers once the first has loaded
  (or after 10 s), so a run's next step never takes the page before for
  it; a press on its
  toolbar button asks the
  browser for that leave, for a person who took it away. A recording is
  turned off in every page when the driver goes, when the host's port
  closes, and before each hello (the driver turns it on again when it
  records); the recorder's content script does not outlast the browser's
  run. What a page says a person did goes on as an action's own fields
  alone, so nothing a page's process sends can pass for the answer to a
  call. While a recording runs it also tells what the person does to the
  browser itself, each with `focus` false: a page that loads with nothing
  in the page before it leading there is a `navigate` to its address.
  The page before led there when it said it started the navigation (a
  link, a form, its script: the Navigation API's trusted `navigate`,
  back and forward aside), or, where the browser does not tell pages
  that, when it told any action at all; and a page with a referrer was
  led to, but by back or forward. `record.js` says how the page was
  reached. No clock decides it, as a page may load slowly; a tab
  the person opens (not one a page's press just opened) is a `new_tab`;
  a tab brought to the front, but one just opened, is a `switch_tab`
  with its title and its address as the value. A reload is none.

## Decided in the design check

- **Native messaging, not a local web port** (ADR 0014): the browser
  starts the host for this extension alone, and no port is opened.
- **The driver alone talks to the extension**, as one more reader behind
  its tools; gitagent reaches a page through those tools and the guard.
- **`golang.org/x/sys/unix` for the peer check on macOS and Linux**: the
  standard library gives no peer credentials of a Unix socket
  (`SO_PEERCRED`, `LOCAL_PEERCRED`); the module is the one the Windows
  driver already depends on (the Windows driver note), so no new module.
- **The host is the driver's own program**, in another mode, so the
  package installs nothing more; a browser gives it its own arguments, as
  a manifest names a program and no arguments.
- **An update needs no one at the browser**: each time the driver comes
  back, as after an install, the extension reads its own files and loads
  itself again when they have changed. A store's copy never changes under
  it, so there it does nothing.
- **A driver never takes another's socket**: one that starts while
  another listens (`ErrInUse`) reads pages through accessibility alone.
- **One socket per user, a connection per browser**: Chrome, Edge and
  Firefox, and two profiles of one, are all read, each window through
  the browser that shows its page.
- **What signs a person in is never read**: a test of the extension's
  manifest and scripts (`TestTheExtensionNeverReadsWhatSignsAPersonIn`)
  holds the manifest to its three permissions and refuses the calls that
  reach cookies, storage, the network, the debugger or the page's own
  world, any fetch but of its own files, and any way for a page to
  command it; and `TestTheRecorderTakesOnlyEventsTheBrowserMade` holds
  every listener of the recorder that can tell a step to `listen`, which
  takes only events the browser made (`isTrusted`). What a field holds is
  sent only where the reader cannot tell it is a secret, and what a
  person types or copies never when it is shaped as a token.
- **A frame of the page's own site is the page reader's, another site's
  accessibility's**: the reader in the top page reaches a same-site
  frame's page itself, so no second reader is put in frames and no
  trees are stitched; another site's frame is out of its reach, as the
  browser keeps it so.
- **A page's alert, confirm and prompt are accessibility's**: the only
  ways an extension could see or answer one are the debugger or code in
  the page's own world, which it never asks for or uses. While a dialog
  is open the page's reader cannot run, so a read of the window falls to
  accessibility within 5 seconds, which shows the browser's dialog and
  presses its buttons (the driver's own capture records the press).

## Seams to test

- **The link**, against a pretend extension on a socket: a call answered,
  an error, an event heard, a browser gone, two browsers at once, a
  second driver that takes nothing from the first, a call over 1 MB
  refused, a call to a host that stops reading ended at its deadline, and
  a failure to accept that passes; on Windows, the process that
  connected found and let in as this user's.
- **The host**, between pipes and the link: both ways, a driver not there
  yet, a driver restarted, and the extension told when the driver comes
  and goes.
- **Chrome itself** (`DRIVER_TEST_BROWSER=1`; Chrome at `CHROME_PATH`, or
  where it is usually installed): Chrome, headless, loads the
  extension through its debugging pipe, starts the driver's program as
  its host, and the extension says hello to the driver and answers it;
  then a page (`testdata/form.html`) is read and acted on: a field by its
  label, a button by its aria-label alone, a button in a shadow root, a
  password with no value, hidden and meta tokens never read, a value the
  page's handler hears, a choice, a button far below the view pressed,
  and a cell, words that take a press and an icon, each pressed.
- **Chrome's widgets and the browser** (`testdata/widgets.html` and
  `next.html`, served by the test): a press on a box that says it opens
  a list, and on one whose list shows as it is pressed, each a click, and
  on a plain box no step; a suggestion picked with Enter and one by a
  press, each a choice; a date picked in a calendar, the field's set,
  the calendar's own presses no step; a sponsored link no step; an
  address loaded from outside the page a navigation, a link pressed a
  click alone; a new tab and a switch back; the focus flag; the window's
  tabs listed and one shown; a combo box read as editable.
- **Chrome's evidence** (`testdata/evidence.html`, served): a typed
  field's change, old and new, and the outline of its form alone; a box
  ticked; a dialog that appears and one that goes; the page a link leads
  to; a part of the page too long, cut around the element; a target's
  label, placeholder, own words and neighbours; a read's label and
  placeholder; and no password or token in any of it. A button that
  opens another page (`testdata/opens.html`), clicked through the real
  driver, is done and the next page asked for once, though its page
  unloads before it can say the press came. A password typed on a page
  that also shows it as text (`testdata/login.html`) is in no action,
  read or outline, `⟪hidden⟫` where it showed.
- **The practice set** (`testapps/practice/`, a page a widget kind: a
  calendar with month and year lists and no ids, a type-ahead
  multi-select, a select whose press lands on its placeholder, a form
  whose Submit lays a Thanks dialog over it, checkboxes, a box and a
  radio hidden under their labels, radios, a table with a row to pick,
  two tabs, an ad): each is recorded once by a
  scripted person in a real Chrome through the real driver, drafted by
  the recording's rules alone, and played with two other rows by the
  real runner, on a pretend screen that is the headless page; a page
  counts when the session ends done and the page holds both rows. The
  test logs the score and lists each page that does not play yet with
  why; a listed page that plays, and an unlisted one that does not, fail
  it.
- **The web's harder patterns** (`TestEdgePagesPlayWithOtherRows`, pages
  in `testdata/`), recorded and played as the practice set's are: plain
  cards alike, each with the same "Add to cart", told apart by their
  titles (`cards.html`); a select of custom elements whose options' own
  shadow roots take the press (`webselect.html`); a virtualized list of
  a thousand rows each showing its place, a row picked far down it
  (`virtual.html`), the test's screen turning Chrome's wheel; a date
  field of three sections that moves the focus on by itself
  (`sections.html`); a rich-text editor holding a line, two lines added
  at its end, part of one bold by its keys (`editor.html`); a progress
  bar stopped once it showed 75 % (`progress.html`), the run waiting for
  it before the press that stops it.
- **Chrome on modern pages' patterns** (`testdata/escaped.html`,
  `long.html`, `invisible.html`, `shadow.html`, `upload.html`,
  `details.html`, `generated.html`, served): a page whose hover rules
  name escaped utility classes, read; a dialog at the end of a page
  longer than a read, read; a button made visible in an invisible bar
  read, the bar's own words not, nor what is not laid out; closed shadow
  roots, one in an open root and one in a frame, read, outlined, set and
  pressed, and recorded, with a watch seeing a press land in one; a file
  field a button; a summary a button, collapsed then expanded; a name
  from the words a style adds, but an icon font's glyph and words it
  hides; a design system's button named through its slot, and by the
  slot's own words (`testdata/slots.html`); names from a
  picture's alt, a drawing's label and an icon's label
  (`testdata/names.html`); a ribbon's link with no box of its own past
  the limit.
- **The reader's functions** each have a name of their own, read from
  `page.js`: all sit in one scope, where a second silently replaces the
  first.
- **Chrome's box**, with a real pointer move, read through Chrome's own
  view of the page: one element named and counted as one, a look-alike as
  two, and a page too large to count left grey.
- **Firefox itself** (`DRIVER_TEST_FIREFOX=1`; Firefox at `FIREFOX_PATH`,
  or where the Developer Edition is usually installed on a Mac, as a
  release Firefox loads no unsigned extension): the Developer Edition,
  headless, with the extension in a profile and a home of the test's own,
  where it finds the test's host: it says hello as `firefox`, and a
  served page is read, a password with no value, a value set that the
  page's handler hears, and outlined.
- **Chrome's recorder**, given real input through the debugging pipe: a
  field typed into, a password, one shown in clear, an icon-only button,
  a mark after a right press,
  words inside what takes the press, an icon by its title, a box that
  sends on Enter, Enter, and a field still held at a flush, each captured
  as it should be.
- **The capture**, against pretend extensions: the recording turned on
  and off, an action in the browser's window, a flush in order, a window
  read through its own browser of three, a frame kept as accessibility
  read it, and a capture started as another ends.
- **The core's use of pages**, against a pretend `Pages`: a browser's
  window read as its page, its elements acted on there, read through
  accessibility when the extension does not answer, and outlined; keys
  taken by whoever has the focus; a press in a frame captured by the
  driver.
- **The extension's rules**, read from its files: its permissions, the
  calls it never makes, and the recorder's listeners.

## Where the code is

| File | Holds |
|---|---|
| `internal/desktop/browser/browser.go` | The package's doc, frames, errors |
| `internal/desktop/browser/link.go` | `Listen`, `Link` |
| `internal/desktop/browser/host.go` | `Host` |
| `internal/desktop/browser/socket.go`, `peer_*.go` | Where the socket is, and who may open it |
| `internal/desktop/browser/pages.go` | `Pages`: windows read as pages, actions, the capture |
| `internal/desktop/browser/testdata/form.html` | The page the real-browser tests read and record |
| `internal/desktop/browser/testdata/*.html`, `chrome_modern_test.go` | One page a pattern of modern apps, and the tests that read them |
| `extension/manifest.json`, `extension/background.js` | The extension |
| `extension/page.js`, `extension/record.js` | The page's reader and recorder, and what turns it on in a page that opens while recording |

## Weak spots

- **A card is guessed from its siblings**: children of one parent of the
  same tag and class sharing a button's role and name. Cards a page
  styles each with a class of its own are not found, and two layout
  columns alike with the same link read as two list items.
- **A rich editor's addition is only what was typed at its end**: text
  typed in its middle is told as its whole text, set over its
  formatting, as before.
- **A browser just started tells its first actions late**: its
  extension's first answers can take seconds, so a page's first actions
  may come after what was done next, and a window the system does not
  list yet is named by its browser alone (`msedge` for Edge), its
  target then matched against nothing. Starting the browser before the
  recording avoids it.
- **Chrome's real test is flaky about one run in five on a Mac**: an
  extension call can fail as its tab or browser goes away mid-test
  ("The browser is shutting down"), on the base branch as well.
- **Chrome's real test runs on macOS and Linux only**: it loads the
  extension through Chrome's debugging pipe, which Go starts only there.
- **Firefox lets no extension into a page opened from a file**
  (`file://`): such a page is read through accessibility there. Pages of
  the web are read through the extension, as the Firefox test proves.
- **Firefox's test needs its Developer Edition**, which loads an
  extension that is not signed; it is run by hand on a Mac, not in CI.
- **A person may take away the extension's leave to read every page**
  (Firefox's add-on permissions, Chrome's site access). It then says so
  in its hello, a computer's health names the browser with "may not read
  pages yet", and a press on its toolbar button asks for the leave again;
  until then its pages are read through accessibility.
- **A hover is known by what showed**: the pointer's rests since the
  last press are kept with the page as it was at each, and a hover is
  told only when the element pressed first showed at a rest; a menu that
  opens on a hover the page draws later than the rest, or a hover that
  only changes styles, is not told. A drag is not recorded, but for a
  slider's final value. A `<select>`'s choice
  is tested by hand only: Chrome's test cannot open its list.
- **What opens, what is picked and what is an ad are told by the page's
  own words**: roles, ARIA attributes and class names (`menu`,
  `datepicker`, `option`, `sponsored`). A widget that says none of them,
  a list that opens farther than 60 px from its box, or an ad with no
  such mark, is recorded as before. An ad inside a frame is the driver's
  to leave out, as the page's reader is not in frames.
- **A navigation is known by the page that loads**: where the browser
  has no Navigation API (Firefox before it), an address typed in the bar
  after any action of the page before it is taken for the page's own; a
  page's own back or forward is a navigation; an
  address typed on a page the reader is not in (a new tab's) is told by
  the page that loads, so a page the browser refuses to the reader, as
  another extension's, is never a navigation. Its address has no query.
- **What an action changed is what shows within 600 ms**, or less when
  the person acts again sooner: a page that answers later than that tells
  its change with the next action, or not at all. A page that changes on
  its own, as a clock or a feed, adds its changes to whatever action
  comes next. Each look reads the whole page, at most 5000 elements, at
  every press and every key that is a step.
- **Another site's frame is read and recorded through accessibility**,
  with its limits, and only where accessibility gives the frame as a
  document of its own; that is proved against a pretend backend, not yet
  on each system's real browser. A same-site frame the reader cannot tell
  from accessibility's by its page's title may be read twice.
- **A Windows that cannot say which process connected** to the socket
  refuses every host; its pages are then read through accessibility, and
  the driver's log does not say why. The Windows check is built and its
  test written; it has not yet run on a Windows computer.
- **Another program of the same user is trusted**: the socket's folder,
  and the browser's own list of hosts, are the user's to write, so a
  program running as the person could stand in for the driver or the
  host. The link keeps other users out, not the person's own programs.
- **The browser's own shortcuts are not recorded in a page**: one the
  page never sees, as a new tab's or the switch to another app, is left
  out, as the driver leaves a page's keys to the page.
- **Keys typed where a page opened a window of the system's**, as a
  file dialog, with no press there, are taken for the page's and lost;
  a press in the dialog puts it right.
- **A secret's field is known by what the page says of it**: a field the
  page showed in clear before the reader was in it, which neither its
  `autocomplete`, its name, id or label, nor its style marks, is read as
  any other; so is one in a shadow root that shows a password in clear,
  as the watch for a password's type does not see into shadow roots. A
  token typed or copied is known only by the shapes the outline masks.
- **A password shown as text is hidden only once it is typed**: what
  the page sent before, as the near words of a username typed before the
  password, still holds it; so does a value under 4 characters, and one
  typed in a field inside a shadow root or a frame, which the page does
  not look in for typed secrets.
- **What a page shows is read as it shows it**: a token in a page's text,
  or in a field no rule above marks, reaches the driver in a read, where
  the guard seals it before the agent sees it; a recording names a row by
  its texts as they show.
- **What the reader covers, measured**: on 34 public pages read with
  no sign-in (search, shops, maps, docs built with React, Next, Vue,
  Svelte and Angular, web-component sites, rich-text editors, a virtual
  grid, date pickers, a storybook, a drawing app, an editor; three
  showed a bot check or nothing), the read holds 1386 of the 1387
  interactive elements on screen that Chrome's accessibility tree has,
  in the top page and its own site's frames, 1344 of them by the same
  name. The names that differ differ mostly in spaces ("( 388 )" for
  "(388)", as the reader puts a space between inline parts), in an icon
  font's glyph accessibility keeps, or in a hint (`aria-describedby`,
  a placeholder drawn as an element of its own) accessibility adds.
  Still missed or read otherwise:
  - an element with no role, words or pointer of its own inside one
    that takes the press, as a link with no address inside a button
    (the button is read, and presses the same);
  - a link inside a drawing (`svg`): drawings are not read, but for the
    label or title that names them;
  - the part of a name a visible element inside an invisible one holds,
    and a name from `aria-labelledby` inside a part;
  - `aria-owns`: an owned element is read where it sits in the page,
    not under its owner;
  - `inert` content, and what a modal dialog covers, are read, where
    accessibility leaves them out;
  - a closed shadow root is read in Chrome; on Firefox only by hand;
    and the recorder's watch for a password's type, its secrets typed
    and the frames it hears look into no shadow root;
  - past 5000 elements, what is out of the view; each read, and each
    look while recording, walks the whole page (one of 22,000
    elements: about 60 ms, 30 before).
- **An element that takes a press with no role, no words and no title**
  cannot be named, so a press on it is not recorded.
- **The background wakes on the browser's start and on a tab coming to
  the front**; whether that reconnects a store's install after the
  browser restarts with no host is not proved yet.
- **A window is told from another by its tab's title**: two windows
  showing pages of one title are told apart by focus alone.
- **Where an element is on the screen** needs accessibility to give the
  page's document; a browser that gives none leaves pointer actions to
  the backend's read.
- **The extension's private key**, which packs it for an install outside
  the stores with the same id, is kept outside the repository; lost, a new
  key gives a new id, and every host manifest must name it.
