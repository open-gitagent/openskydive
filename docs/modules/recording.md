# Recording

A person does a task once on a computer, and each click, field and choice
becomes a workflow step as they go: the Console shows the steps live, and
on stop a small finish step turns them into a workflow to review. No model
is needed, and no drafter rebuilds afterwards what the person meant: the
recorder captures each action already in the runner's terms, the target a
step will carry.

```
 the person, on the computer
   │  button down, keys
   ▼
 driver: the element under the pointer, read on button down, before the
         app reacts: its window, app, containers, role, name, its row's
         texts, how many elements that target matches; a field's value
         read when the person leaves it, never a typed character
   │  read_recording
   ▼
 Comm Head ── GET /v1/recordings/{id}/events (SSE) ──▶ Console
                                                      recordings.Recording
                                                        Add(captured)   → steps, live
                                                        Mark(a control) → for each, if, note, delete…
                                                        Finish()        → workflow, problems, suggestions
```

**A chat saved as a workflow** comes the same way, its actions the
agent's, not a person's: Comm Head keeps each action of a chat's agent
that worked on the screen as a `Captured`, as for a step the agent took
over (ADR 0016), and writes each task's as an `agent_did` event of no step
(gitagent note). Save as workflow on the chat's page sends
`POST /api/sessions/{id}/recording`, and the Console adds them in order,
with `Add`, to a new recording of no rows file, then `Finish`es it: a
stopped recording, noting the chat, reviewed, tried and saved as any
(console note). A chat holds no sealed values a person gave, but the
guard seals a value it finds sensitive (an IBAN, a card number) and the
action keeps its reference, `⟪found_1⟫`; the Console makes such a value
the field's sealed input, as a password field's (`sealedInput`), so the
draft never types the one value the chat had. Nothing in this package
changes for it: an agent's actions are `Captured` like a person's, with
no evidence but a hover's, which is the window as the agent last read it,
so the hover is a step when the next action's element was not in it.

```
 chat's agent ── guard ── driver
   │  each action that worked (did.go)
   ▼
 Comm Head: agent_did, no step, after each task ──▶ Console keeps the events
                                                      POST /api/sessions/{id}/recording
                                                        New(), Add(each), Finish()
                                                        → a stopped recording, from_chat
```

## Interface

**`internal/recordings`** (core: no HTTP, no SQL):

- `Heal(file, step, did, n, row) (Fix, error)`: a fix to a workflow from
  what the agent did for a step it took over in a run (ADR 0016), in row
  `n` (from 1; 0 outside one) whose plain cells are `row`: the actions it
  did to get the screen ready become steps just before the step, in its
  block, as `Add` makes a person's actions steps (a value or an element's
  name equal to the row's cell is that column's; a click, and a key that
  may submit, checks before it acts); `Fix.Literal` are the values put for
  every row. A value typed as this row's sealed cell's reference
  (`⟪account_number_2⟫` in row 2) is that column, `${{ row.account_number
  }}`, so each row types its own, and a sealed input's reference is that
  input; a fix holding any other reference the workflow does not name
  (another row's cell, a value the guard found on the screen, a secret the
  workflow never names) is none. It only adds, and only when sure: the
  agent's last action must be the step itself as written (its keys, its
  value, its button and count) on the element and in the window and app
  the step names (a row's value there filled with the row's; its id too,
  when the step names one, so nameless fields are told apart); no action
  before it may act on that element (the same id when both have one, else
  the same name); and no step it adds may repeat one
  the workflow may play in as many places just before the step, across a
  block's edge too (before the if whose branch the step starts, the end
  of the row before for a step first in each row's, the end of either
  branch of an if before it). Otherwise, or for a step the workflow does
  not have, or one that names its element or value by an input or a
  captured value, which a fix cannot know, there is no fix, and the error
  says why.
- `Start(header, sealed, sample) (*Recording, error)`: a recording for a
  workflow over rows whose file has the header cells `header` as a person
  writes them (`Name,Email,Mobile`): each becomes its column's name
  (`workflows.ColumnNames`: `name`, `email`, `mobile`), `sealed` and
  `sample`'s cells named alike, as written or as named already. A header
  the names refuse, and a sealed or sample cell it has not, are refused
  as the recording starts, naming them, so nobody records to the end for
  no draft. `Columns()`, `Sealed()` and `Sample()` (a sealed column left
  out) are what the Console's recording view gives the page as
  `columns`, `sealed` and `sample`.
- `New(columns, sealed, sample)`: a recording for a workflow over rows
  with these columns, those of `sealed` sealed; `sample` is one row the
  person will type, so a value equal to one of its cells is bound to that
  column as it is captured.
- `Add(protocol.Captured)`: one action of the person's, turned into a step
  or merged into the last one (a field typed again keeps its last value).
  Each line break in its texts is taken as `\n`: Notepad gives a lone
  `\r`, which the YAML writer puts in a block it cannot read back.
  A mark the person made on an element, acting on nothing, becomes:
  `check`, an `after` check of the step before it when that is a click,
  a press or a set by path, with the value the element held (bound to a
  column when it equals the sample's cell), or of the element showing when
  it holds none, so a save can check its status line; after any other
  step, or none, a wait for the element, its value not checked, as the
  format has no check of its own; `wait`, a `wait_for` step, which takes
  no retry even in a window the click before opened, as it waits by
  itself; `only_when`, the start of an if on the screen, the steps until
  its end going inside.
- `Mark(Mark)`: a control of the recording panel: delete a step, change a
  step's value (a column, a vault secret, a fixed text), a note, the start
  and end of each row, an if and its end, and a wrap: steps already
  recorded, numbered from one to another, put in an if or in each row's
  steps. A wrap takes in whole a block its range opens or closes at its
  edges, and is refused when it would cut one in two. A start or end that
  would not nest is refused as it is clicked (an end whose start is not
  the one open innermost, each row's start inside another), and a start
  still open at Stop runs to the end of the steps, so a mark never costs
  the draft. A reset (`reset`) drops every step and mark so far, the
  recording going on, for a person who wants to start again. Removing a
  mark (`remove_mark`, by its number in `Marks`)
  removes its block's other mark too, the steps kept. Removing each row's
  start or end, the person's or the draft's own, turns each row off: the
  draft marks no row's steps by itself again, and its steps play once,
  each column they read an input of the run (sealed for a sealed column),
  a note (`each_rows_off`) saying so. The control `each_rows` (`on` or
  `off`, `MarkEachRows`) turns it back on, or off, while recording or
  after; marking or wrapping each row's steps turns it on.
- `Marks()`: the each-row and if marks, each with the number of steps
  before it and its words, for the panel to show between the steps, and
  each row's start and end the draft set by itself where no person marked
  them (`Auto`), from the first step that uses a row's value, which a
  person removes as their own.
- `Copy()`: a copy that takes a change alone, so the Console tries a change
  to a stopped recording on the copy and keeps it only if the draft can
  still be made (the Console's controls).
- `Steps()`: the steps so far, each with how many elements its target
  matched when captured (1: green; any other: red) and its bindings, and
  each that may submit with what it expects (rule 12).
- `Evidence() []StepEvidence`: for each step, the captured actions behind
  it (the one that made it and those merged into it), each with what the
  screen showed around it (ADR 0017): never part of the workflow's file.
  A sealed sample value shows in it as its column's reference
  (`⟪account_number⟫`), and what looks like a secret as `⟪hidden⟫`.
  So it does in an action as a store keeps it (`Stored`): in every text
  of the action, its page's address, its element's id and the id and row
  of the label pressed for it among them, as a page may show the value
  anywhere (`account-4410003`, `.../accounts/4410003`).
- `Rewrite(ops []Op) ([]Applied, error)`, `Written() []Applied`,
  `Undo(n int) error`: the only way a model changes a draft. An `Op` is
  one of `delete`, `merge`, `bind`, `check`, `restart`, `note` (JSON:
  `op`, `step`, `steps`, `into{step,value}`, `field`, `column`,
  `shows{step|line}`, `text`, `why`); each is applied only when the
  recording's own evidence and sample row prove it, and otherwise skipped
  with a reason (`Applied{Op, N, Skipped}`: `N` its number to undo it by,
  from 1, or `Skipped` why not):
  - `delete`: the step exists, and keeps no value another step reads.
  - `merge`: the steps are next to each other, `into.step` is one of them
    and a field, the last line of their evidence saying that field
    changed (`~ textbox "Date of Birth": … → "15 Aug 1995"`) ends on the
    value, and the value is that very text, holding nothing of the sample
    row, or the column (`${{ row.dob }}`) whose sample cell is that text,
    never a sealed one: evidence shows its cell as `⟪account_number⟫`,
    which a page can show as well, so only what the person typed puts a
    sealed value in a field. The kept step becomes a set of the field,
    with the evidence of all.
  - `bind`: the step's value (`field: value`) or its element's name
    (`name`) is the column's sample cell exactly, spaces at the ends
    aside; a name never to a sealed column.
  - `check`: the step is a click or a press, and the line is in its own
    evidence word for word (or, by `shows.step`, is its line about that
    step's element), saying an element appeared (`+`) or changed (`~`). A
    box's state line checks it is ticked; a text that is a plain sample
    cell becomes its column; one that holds part of the sample row, a
    reference (a sealed column's among them), a mark for a hidden value or
    a masked token, or only state words, is refused.
  - `restart`: the draft plays rows, and does not restart yet.
  - `note`: the step exists; the text, 1 to 1000 characters, is its guide.
  Once all are applied the draft must still be a workflow the format
  reads: while it is not, the last applied is undone and reported so.
  `Undo(n)` puts back the steps an applied operation changed or removed,
  with their evidence, the others staying in force.
- `FoundBy(file, step, way) (Fix, error)`: the fix for a step whose
  element a run found another way than its name (the runner's
  `step_done` says which): the step names its element by that way alone
  (`id`, `label`, `placeholder` or `text`), the name, and the id unless
  that is the way, left out. `Fix.Renamed` says so in words.
- `Finish()`: the workflow, as text the format reads, with the problems to
  fix before it is saved and the suggestions to accept or drop. The checks
  of a step's target pass over an open step and an excel step, which name
  no element on the screen. When the
  YAML writer cannot write it, the error names the step whose text broke
  it, by its number and id, not lines of the file.

**`protocol.Captured`**: one action, in the runner's terms: its kind
(`click`, `set`, `choose`, `press`, `copy`, or a mark: `check`, `wait`,
`only_when`), its target (window, app, containers,
role, name, row texts, and the element's id when it has one, as a web
page's HTML id), how many elements the target matched (of several alike,
those with its id when any has it), and its
value (a set's text, a choice's option, a press's keys); a password field
gives no value. A click in the system's launcher (taskbar, Start menu,
Dock) says so.

Each action also carries **evidence** (ADR 0017) and its target **other
ways to find it**. In a page, the extension tells both and the driver
passes them on unchanged. Elsewhere the driver's own capture fills them
from reads of the window:

- `evidence.around`: the outline, as a read's lines, of the form, dialog
  or named group the element sits in (else its page, else its window),
  cut to 4000 characters around the element. For a click, a mark or a
  copy it is from the read made at the press; for a field, from a read
  once it is left.
- `evidence.changes`: for a click, what differs between the read at the
  press and one 600 ms later, at most 40 lines: `+ dialog "Thanks"`,
  `- button "Submit"`, `~ checkbox "Sports": "" → "checked"`,
  `+ page <address>`, and `+ window "…"` or `- window "…"` for a window
  its app opened or its own closing. That read runs beside the capture,
  so the next input is taken at once; a reader is given the click once
  its changes are known, still in order. For a field left, the one line
  of its value, `~ textbox "First Name": "" → "Asha"`; never a
  password's.
- `label`: the label its reader names, or the text just before the
  field with no control between; `near`: the words of its three nearest
  named neighbours in what it sits in, nearest first; `text`: its own
  words when they are not its name, never a field's value. Of several
  elements a target names alike, the one where the person pressed gives
  them. `placeholder` comes only from a reader that knows it (a page).

**Comm Head**: `POST /v1/recordings` starts one (one at a time, never
while a session plays), `GET /v1/recordings/{id}/events` streams what is
captured (SSE, as a session's events), `POST /v1/recordings/{id}/stop`.

**The driver**: `start_recording`, `read_recording` (what was captured
after a number, waiting a moment for more), `stop_recording`; each
system's backend reports button presses and keys, and the element at a
point. `start_recording` is refused, with the system's reason, when the
system will not let the driver watch, as a Mac without Input Monitoring;
it waits 300 ms for that, as every system refuses at once. A capture
that ends by itself later, as when the display goes away, keeps what it
captured: `read_recording` gives that, then fails saying why. A backend
that can draw on the screen (`Boxer`) frames the
element the pointer rests on while a recording runs, green when a step
naming it would name one element of its window, red, with how many,
otherwise; a page its extension captures has the page's own box. A
press takes the box away, as what it framed may close under a pointer
at rest (a popup's Go); on Windows the pointer, still there, rests again
once the app has answered and is framed anew. **A
mark** is made on the computer, with nothing clicked: in a
web page with the browser extension, from the right-click menu (Check
this shows, Wait for this, Only when this shows), the right press that
opened the menu then being no step; anywhere, by resting the pointer on
the element and pressing Ctrl+Alt+Shift with C, W or O, three modifiers
at once, which no app takes for itself. The keys are no step. The
element is read as the keys are pressed, not as it was when the pointer
came to rest, so a status the person waited for is marked as it shows
now; the pointer is where the keys say (a Mac and Linux tell it with
each key), or else where it last came to rest (Windows).

## Rules, each from a bug the old drafter had

1. **A step comes only from the person's own click or key** (an
   app filling a field is never a step), and never from a press on a
   part that holds others and takes no press itself (a section, a form,
   a dialog, a table), as a blank part pressed to leave a field: a click
   on it could never play.
2. **A field's value is read when the person leaves it**, from the field,
   again a moment apart until two reads agree (the key that leaves can come
   before the app has taken the keys typed just before), and counts for
   that field only; a field something else covers then, as a browser's
   list of saved entries opened over it, is read from its window's tree.
   While the person types into a field it is also read again a tenth of a
   second after each key, the last value kept: a key that closes the
   field's window, as Enter in a Save As dialog, leaves nothing to read
   when it is taken. A field gone when left holds that last value when
   the read began a tenth of a second after the last key; else its set
   holds no value, which the draft shows as a problem, never what it held
   when entered (a Save As dialog's old name, which would save over the
   old file). No keystroke is recorded, and Shift with a key is
   typing, not a shortcut; so is Option on a Mac, which types an accent
and deletes or moves by a word, and Ctrl with Alt on Windows, which is
how AltGr types "@" or "€" on many keyboards. Enter in a field the
system marks as of several lines, or in an app's editable document (as
Notepad's "Text editor", which Windows does not mark), is a new line
there, no step, unless Ctrl or another key is held with it; a browser's
document, or one named for a message, as a chat's, still leaves on it. A field the person types into without pressing
   on it (one a page put the cursor in, one Tab moved to, one whose label
   was clicked) is entered on the first key typed: the driver reads which
   element has the keyboard focus (`Focused`). A paste (Ctrl+V, Cmd+V,
   Shift+Insert) is typing, and a field typed into is a step even when it
   reads as it did when entered, as a paste can land before the first
   read. A shortcut that edits a field's text (Ctrl+A, Ctrl+X, Ctrl+Z,
   Ctrl+Y, Ctrl+Backspace, Ctrl+Delete; Cmd on a Mac), or that moves its
   cursor in the field the person is in (Ctrl with an arrow, Home or
   End), is no step: the person is still in the field, and one that
   changes its text (all but select all and the moves) counts as typing
   into it. The keys that move the cursor (the arrows, Home, End, Page Up,
   Page Down), Shift held or not, are no step in a field or a dropdown,
   whose value once left says what they did; a field Tab reached is
   entered on them, with nothing typed. Every other key is a press of its
   own: Enter, Escape, a function key, Insert, a shortcut (Ctrl+Shift+=
   included, a punctuation key named as a US keyboard types it). In no
   field, the keys that move, and Space, Backspace or Delete (Shift held
   or not, as Shift+Space selects a sheet's row), are presses too. A key
   pressed in a field leaves it first, its value captured, and is a press
   on it; in no field, on the element with the keyboard focus, or on its
   window when that has no name; with no focus to read, as on the
   taskbar, it is no step, as a press in no window could never be
   played. On Windows a shortcut
   of the Windows key (Windows+A, Windows+D, or a Mac's Cmd+A a VM
   passes on as Windows+A) is no step: it acts on the system, not an
   app; the launcher's keys (Windows, Windows+S, Windows+R) still count. In a browser whose extension is there, the page itself says
   what the person did (the browser extension's note): a press before
   the page reacts to it, a field's value once left, a dropdown's choice,
   so none of the above is guessed from where the pointer was; the
   driver's own capture leaves that page out. What the page tells and
   what the driver captures keep the order they happened in: a page's
   press, choice, copy or mark that came after an input the driver is
   still reading is held until that input is captured, never waited
   for, as the input may be asking the pages to give what they hold. A
   page's field is told only once it is left, often by that very input
   (a press in another app takes the focus from the browser), so its
   set is kept before the input. A window whose read at a point gives only its root, as a Java
   window gives UI Automation on Windows, is read whole: a press is the
   deepest element whose place holds it, and the field with the keyboard
   focus the one the read marks focused.
3. **A pick in a list keeps its row's texts and its containers**,
   the row's own buttons' words left out, as every row has the same Edit
   and Delete (a link's words, and the words a button shows inside it,
   kept, as a row's title often is one); a
   card among plain cards alike reads as a list's item, so a button it
   shares with the others ("Add to cart") is keyed on the card's texts:
   each row text equal to a sample cell is bound to that column. When one
   is, the others are left out, as another row's show otherwise (a bank's
   name beside its number), unless no bound text told the row apart as it
   was recorded: the driver says how many rows showed each text
   (`row_counts`), and a bank's number shown on each of its branches keeps
   the branch's name too. A row none of whose texts is bound keeps them as
   they show; `nth` only when several elements still match. A set's own
   value, which its row or card shows once it is set (a docs example
   around a field), keys no row.
   A list's row named with its place ("Harrison 408 of 1000", as a
   virtualized list names its rows) is named without it, and a wait for
   a row whose name is a sample cell is bound to its column, so each row
   waits for its own wherever it sits.
4. **A click in the launcher becomes `open`** with the app of the first
   action after it that names one, as a key pressed while the
   app starts may name none; until then it opens the button's label
   without what Windows' taskbar adds ("- 1 running window pinned"). A
   name typed into the Start menu's search or the Run box is the same
   open, and the launcher's keys and buttons (Windows, Windows+R, the
   Enter or OK that starts what was found) are no step; Windows' keys on
   Windows only, as on a Mac "super" is Command.
4b. **The browser's own bar is never a page.** A key pressed while the
   browser's own part (its address bar, its toolbar) has the focus is
   never pinned to a page's element: what is typed in the bar is no
   step, and Enter there is a `navigate` to the bar's text, the browser's
   window its target, where no extension answers for the window, when
   that text is an address (cut to scheme, host and path; words searched
   for are none); where one does, the extension tells the navigation and
   the driver keeps nothing. A copy in the bar, or a mark over it, is no
   step either. A window counts as the extension's whenever
   its browser's extension is connected, even when it cannot name the
   tab, as a new tab page's. There, a press on the browser's own parts
   outside the page, as its New Tab button or a tab, is no step either:
   the extension tells the new tab or the page it opens. In a window the extension answers for, a key in no field is
   never pinned to a page either: a read of the focus can find an element
   of a page the extension cannot see, as an ad on a new tab page, while
   the keys went to the bar. A key the extension tells is a press on the
   page's element only when the page had the keyboard focus, as it says
   with each action. What it tells of the browser itself is captured on
   the browser's window: a `navigate` with the page's address, a
   `new_tab`, and a `switch_tab` by the tab's title and address.
   A dialog a page opens (alert, confirm, prompt), which the browser
   draws outside the page where its extension cannot see it, is the
   page's, not the browser's own: through accessibility, its field is
   a field and its buttons are clicks on the dialog, with or without the
   extension.
4c. **A press that opens something is a step** (read through
   accessibility; the extension does the same in a page). A press on a
   field is a click as well as entering it when the field says it opens
   something (a combobox's role, a date's, an expanded or collapsed
   state, a date picker's id or class), or when it might (a search box,
   or a word such as date, time, birth, search or select in its name, id
   or class) and within half a second a list, menu, dialog or calendar
   shows right next to it, in its window, that was not there before; a
   window of its app opening elsewhere, as an autofill popup, does not
   count. A plain field is only entered, at once. Presses in what it opened are kept until the field is
   left: a click on a suggestion of a box that suggests as it is typed
   into, or Enter with one selected, is a `choose` of that suggestion in
   the box (Enter with none selected, as in a search box, leaves the box
   and is a press); a new value the field then holds, as a date picked in its
   calendar, is a set of the field to it, and no click on a day pinned
   to one month; otherwise the presses are the steps.
5. **A dropdown's choice is a set of its option's name**, which the driver
   chooses when it plays; Enter or Escape that closes its list is part of
   the choice, no step: a list a press on the dropdown opened, and no
   pick in it closed since (Java does not say its list is open), or one
   the app says is open. With the list closed, Enter is a step, as a
   dialog's default button takes it. While a press keeps a list open, a
   press under its dropdown, as wide as it and within 300 pixels, is a
   pick in the list, not a click on what the list covers (Java draws it
   in the window); so is one above it, when the dropdown has less than
   300 pixels of screen below it, where its list opens upward. A second
   press on the dropdown closes its list, so the press after it is a
   click again.
6. **A password field is never read**: its step's value is the vault
   secret the person names, or else a sealed input, named after the
   field within 40 characters. A submit after it checks the field is
   there, never its value, which no read gives.
7. **A value equal to a sample cell is bound to its column**:
   `${{ row.bank }}`. So is a click's element whose whole name, spaces at
   either end aside, is one plain cell of the sample, as a radio "Male"
   for the row's gender: it is named `${{ row.gender }}`, its words "Click
   the row's gender.", and each row clicks the element named by its own
   value (Female, Other). A sealed column, a cell of under two characters
   and a value two columns share are never taken for a name.
8. **A step after a click that opened a window looks again** for its
   target (`retry`), as a popup is slow to open.
9. **A press read first as the page is read again** after a read of the
   window, as a browser builds a part of its page only once something
   reads it (seen on Edge on Windows); a press still on the page is no
   step.
10. **A press in an open dropdown's list is no step**, even in a popup
    window of its own, as Edge draws it: the choice is the option the
    dropdown shows once it is left. Edge's `<select>` says its value can
    be written, as a text field does, so it read as `editable` and was
    recorded as a field: neither rule applied, and the press in its list
    became a stray click on the results cell under it. On Windows a
    combobox is `editable` only with the Text pattern (a box typed in).
11. **The same pick twice in a row is one step**, and a pick's row texts
    leave out its own label (a radio's "Select").
12. **A click or a key that may submit expects the fields filled before
    it** (a choice picked from a box's list or suggestions, `choose`, is
    checked as there and not by its value, as a box may show the pick
    otherwise or clear once it is made), since the last submit, each with its value, so the driver checks
    them just before it acts, as it refuses a submit without; with none
    filled, its own element. What it expects is worked out from the steps
    as they stand, each time the steps are read or the draft is made, so a
    value changed, a step deleted or a copy deleted in the panel is
    checked as it is now. A field a suggestion picked from its list filled
    is not checked for what was typed into it, and a submit in a dialog
    checks only the dialog's fields, as it covers the page behind. The
    driver says which clicks may submit, by its own rule; which keys may,
    this package judges by a copy of the driver's rule (`keySubmits` in
    `internal/desktop/check.go`, which a core package may not import):
    Ctrl+S, Cmd+S or F10 anywhere, a key that closes a window, Enter
    anywhere (also in a grid's cell, which the driver lets go: a check
    there does no harm), Space on a button, link or menu item or in a
    window. A key pressed in a window, with no field filled before it, has
    nothing to check: it is a problem to fix in the file.
12b. **A sign-in tried again keeps the try that worked**: a submit on
    the same element as the one just before it (the same keys on it),
    with nothing between but fields filled and waits, each field filled
    again with the value the first try gave it, a password among them,
    and the first try having opened no other page or window (`+ page`,
    `+ window`), drops the first try's submit and its fills of those
    fields. Only a failed try is submitted again with the same values, as
    a password mistyped, which no read tells from the right one; kept, a
    run would type the one sealed input twice and sign in on the first
    try. Another user's name, a step between, or no password keeps both.
13. **A press told by both the driver and a page's extension is kept
    once**: a click on one element (the same id, or the same role and
    name, in one window), pressed within a second by the time each says
    the person pressed, however late it is told, as the driver tells one
    itself when it cannot hear in time that the page is captured, as at a
    browser's start, and as a press that opens a date field's calendar,
    which the page tells only once the calendar shows.
13b. **A hover that made the next press show is kept** (Windows, where
    the system tells the pointer's rests; a page's hovers are its
    extension's). A click on an element that was in none of its window's
    lines at the latest rest, within 6 s, on another element of that
    window is captured after a `hover` on the element rested on, with
    the outline around it then; the recording keeps it as a step when
    what was pressed next appeared after it.
14. **A press is read where the pointer rested** before it, as the person
    saw the screen, not after the app reacted (Windows; the others read at
    the press). A key pressed since the rest, which may have scrolled or
    filtered what is there, has the press read at the press instead, and a
    turn of the wheel makes the pointer rest, and be read, anew. A browser's window is named by its page, and a target's
    containers are those within the page. Another app's window is named
    by its whole title, but for a document marked unsaved with a leading
    `*`: the mark goes and, when the title ends with its app's name after
    " - ", so does the document's part before it (`*m - Notepad` is
    `Notepad`), as that name comes from text typed or restored and
    changes as the person types. A saved document's title
    (`notes.txt - Notepad`) is kept whole, telling it from another open.
15. **A page reached through the browser's own bar is an open of its
    address**: the extension tells a navigation no press or key in the
    page made (an address typed into the bar, a bookmark, back or
    forward, `navigate`), and it becomes an `open` of the browser at that
    address, the text typed into the bar and its Enter, the steps just
    before in the browser's own parts, giving way to it; as the first
    action, it opens the start page (below). A new tab (`new_tab`) is no
    step, the navigation after it is, told by the driver from the bar's
    text and by the extension from the page's address: a navigation to
    the host the last open went to, in the same browser, is that open,
    given the page's full address; one to another host right after an
    open of the same browser, nothing between, as an address mistyped and
    corrected, takes that open's place, the start page's address too;
    nor is a switch of tabs
    (`switch_tab`), as the runner brings a step's page's tab to the front
    itself.
    **A recording that starts in a browser opens its page first**: the
    first action's page address (the page element's value, its query and
    fragment left out, as they may hold a session's values) becomes an
    `open` of the browser at `${{ inputs.start_page }}`, before any mark,
    with `start_page` an input whose default is the address (a sealed
    sample value in it written as its column's reference, so the draft
    holds no sealed value, and a run refuses to open it); a launcher's
    open of the browser opens the page instead, and the values and keys
    in the browser's own parts before it (the address typed into its bar,
    the Enter after it) are dropped, the open doing what they did. So a run on a computer
    nobody prepared opens the page, and a run can give another address.
    Deleting that step drops the input.
    **A set of a sealed value in a page names the page's site**: a
    password's sealed input, a vault secret or a sealed column's cell set
    in a browser page gets `site`, the page address's scheme, host and
    port (`https://sso.example.org`), or `${{ inputs.start_page }}` when
    the page is on the start page's site, so a run given a test system's
    address follows it. The runner then types the value only into a
    window whose page is on that site. Steps an agent's fix adds name no
    site.
16. **A copy and a paste are kept as values, never as keys**: a copy
    (Ctrl+C, Cmd+C, Ctrl+Insert) is a `find` of where it was copied from
    (the field the person is in; else the field with the keyboard focus,
    as one Tab reached; else the element at the last press, as a text
    selected by dragging over it, unless a key that moves came since) that keeps what it shows under a
    name from its words (`capture: reference`); a field later set to that
    same value is set from it (`${{ captured.reference }}`), so a run moves
    each row's own value, through accessibility, never the clipboard. The
    driver never reads the clipboard. A copied text named by the very value
    copied, which differs on each run, is a problem to fix by its label or
    row. Deleting a copy's step sets each field set from it back to the
    value it was given. A copy is of a whole element's value: in a page
    with the extension, a copy of part of one is no step, as a run could
    not find that part again, and the value pasted from it is kept as
    typed; elsewhere it keeps the whole element's value.
17. **Work in Excel is read from the workbook, never its screen** (ADR
    0018). Excel's own state is what changed: typed cell to cell with Tab,
    the screen's cell editor is gone or holds the next cell's keys by the
    time a cell is left, and a cell's address moves as a row goes in. So
    where the backend reaches Excel's automation (`Workbooks`, Windows),
    the driver reads every workbook Excel shows as the recording starts,
    and again 50 ms after each point a person commits something in one of
    Excel's windows (a press, or a key that is not typing: Tab, Enter, an
    arrow, a shortcut, F12, Enter in its Save As dialog), and compares the
    read with the last (`recordbook.go`): a sheet row more is a row
    inserted after the row before it, named by its key, or at the end;
    cells that differ are cells set in a row named by its key; a new path
    is a save as, the path Excel now holds; a workbook become saved is a
    save. A key is the first column, left to right, whose value in the
    row no other row holds. Each is a `CapturedExcel` action
    (`Captured.Excel`, an `ExcelAction`), the cells typed into a row just
    inserted or set gathered into its one action until another row or
    workbook is worked in, and the first of a workbook preceded by a
    `wait_loaded`. A read while either is loading (a query refreshing)
    only replaces the last, so a load is no change; a read Excel refuses,
    as while a cell is edited, changes nothing, the next read finding all
    since; formulas are left out, as Excel computes them; a change of
    another shape (a row deleted, rows sorted, two rows inserted between
    reads) is not captured, and the driver says so on stderr. Nothing of
    Excel's screen is captured: no click on a cell, no key, no Save As
    dialog's field. `Add` makes each an excel step, a key's and a cell's
    value equal to the sample's cell bound to its column whole, as a set's
    is; a save at the end, after each row's steps, is left out of them, so
    a workbook is saved once.

## Finish

- **For each row**: the steps from the first any of whose texts reads a
  row's value (`Step.ReadsRow`: a target's window, name, containers or
  row, a value, a check, an if's condition), to the end, as the steps
  after the last value (its save) belong to the row too; it starts at the
  outermost block holding that step, so the block stays whole, and an if
  still open at Stop ends there with it. Or the steps between the
  person's marks.
- **The rows input's columns** are the rows file's. A recording made with
  no rows file, as one from a chat, has the columns its steps read
  (`workflows.RowColumns`), each once in the order first read: those a
  person bound values to with Value, typing each column's name, which the
  review names as a rows file's header is named (`IBAN` is `iban`).
- **Ids** come from what a step does and what it acts on
  (`click-create`, `set-account-name`, `keep-reference` for a copy,
  `each-row`, `only-when`), with a number after one taken; each draft
  names a block alike.
- **Problems, before saving**: a step whose target matched several
  elements, or none, on the screen it was captured on; one that puts
  nothing in a field, as a value picked from a calendar the recording did
  not see; one read empty right after its value was set, as a late
  read of a field something covered gives, which keeps the value; a
  key that may submit with nothing to check before it (rule 12); a step
  on an advertisement (its element, or a container it sits in, named
  "Advertisement" or "Sponsored", or an id from an ad host such as
  doubleclick, googlesyndication or 2mdn), whose content changes from one
  visit to the next; a click on one day of a calendar (a cell, button or
  option in a container named for a date or a calendar), which plays only
  in that month and never takes a row's date; and a step on an element
  with no name, no id and no row's texts, which a run finds by its role
  alone. Each says what to do; none stops the save.
- **Words**: a step's words name its element by its name in quotes, or,
  with none, by its role and its id ("the combobox \"subjectsInput\""),
  or its role alone; never `""`.
- **What the person pressed for it**: a press the capture tells as acting
  on another element than the one pressed (a label for the box it names)
  is a step on the box, whose target keeps the label as `via`, in the
  step's window, its name bound to the row's column as the step's is.
- **A hover that showed what came next** (`hover`): the pointer resting on
  an element is a step, "Point at X.", before the next action, when that
  action's element appeared after it (the hover's evidence shows it
  appearing, or the screen around the hover did not show it); otherwise,
  or when another hover came first, no step. Nor is it when the action
  before the hover shows that element appearing, as a day of the calendar
  a press on a date field opened, or a row's Select a search's Go showed:
  the press made it show, not the pointer. A page measures a hover's
  evidence from that press, so it says the element appeared then too.
- **Look-alikes**: a step keeps the position (`nth`) its capture gave among
  elements alike, as the second of two Delete buttons, and is then no
  problem of several matches; two fields alike typed in turn are two
  steps.
- **A progress the person waited for**: a press made over two seconds
  after the action before it, while a progress bar moved (its value in
  the press's evidence another than in that action's, or that action's
  evidence showing it changing), adds to
  that action's step, a click or a press, a check that the bar shows the
  value it showed at the press (its evidence's outline, `aria-valuenow`),
  by its role and id, waited for up to two minutes, as a task's speed
  differs from run to run: an upload stopped at 75 % stops there in a
  run.
- **Typed key by key**: a set the capture says the page took key by key
  (`typed`, a key handler reacting to each) is a set `by: keys`.
- **Text added to a rich editor**: a set the capture says was added at
  the end of what the editor held (`appended`) is a set `by: end`, "Type
  … at the end of …": a row's value in it bound with the line breaks and
  spaces around it kept, but for those its sample cell holds itself
  ("\nNote for " is "\n${{ row.line }}" for the cell "Note for "); added
  again with no step between, one addition. A step that may submit after
  it expects the editor there, with no value, as what it holds whole is
  its text before and what was added.
- **The person's waits**: when a person waited over two seconds before
  acting on an element that the action before showed appearing, becoming
  enabled or no longer busy (`~ … "disabled" → …`, `"busy"`), or that the
  screen around it did not show, the draft waits for it first (`wait_for`,
  "Wait for X, as the person did."), with a timeout of half as long again
  as the person waited, ten seconds to two minutes; a wait the person
  marked for it wins. A check made after a long wait waits as long (the
  step's `timeout`).
- **A row's value wherever it shows**: a sample cell of three characters
  or more, of one column alone and not sealed, found inside a longer text
  is bound there: a target's name ("Select ${{ row.leaf }}"), a
  container's name, a window's title (search results titled "Search
  Results for '${{ row.crate }}'", or such a cell whole), a row's text, a
  check's value, a field's value (an
  editor that held "Your content goes here." before the row's words were
  typed after it sets "Your content goes here.${{ row.text }}"); never
  a choice's, whose option, words and all, is the list's own. A choice
  of an option whose words are the cell and then a description after a
  space, as a search's suggestion "Ada Lovelace English mathematician
  (1815–1852)", is the column alone: each row's suggestion has its own
  description, and the run picks the option titled by the row's value.
  A container's name that is such a cell whole, as a card named for the
  row's person, is bound to
  its column too, so each row acts in its own card. An id made from it (as
  `add-to-cart-sauce-labs-backpack` from "Sauce Labs Backpack") is left
  out. An element named by a cell whole, in a row none of whose texts is
  a cell whole but one holds it among other words (a search result's link
  "serde" beside its heading "serde v1.0.229"), is found in the row
  showing the row's value alone: the row's other texts (a description, a
  count of downloads) are row one's result, which no other row shows.
  A check in each row's steps of a number no column gave, as a total
  made from row one's items, is dropped, the draft saying so in a note
  (`dropped_check`).
- **A step's other ways**: its target keeps the label, placeholder, own
  words and nearest neighbours the capture told, each only when it holds
  nothing of the sample row, nothing that looks secret and no mark: a way
  naming the sample's value would find the sample's element in every row.
  A value or a name that holds a mark (`⟪hidden⟫`, `⟪token⟫`) is never a
  step's: the field takes a sealed input, as a password field does, and
  an element so named is a problem.
- **Each row starts where the first did**: what works for the first row
  must work for the next. When the evidence is clear, the draft sets the
  for_each's `restart: each_row` itself and says so in a note
  (`Draft.Notes`: `kind` `restart_each_row`, the `step` that showed it,
  and why in `text`): the last action of each row's steps made a dialog or
  a page appear (`+ dialog`, `+ page`), or the steps turn a checkbox or a
  switch, which the next row would find as this one left it. A person
  turns it off, or on, with the control `restart` (`MarkRestart`, value
  `off` or `on`), while recording or after. Less clear, it is only
  suggested ("start each row from the start page", `restart_each_row`,
  accepted with `Accept`): the screen the last action was done on did not
  hold the first row step's element, and the action did not bring it
  back. A box clicked in each row's steps with the restart turned off is
  a problem.
- **A box is made ticked, not clicked**: a click on a checkbox or a
  switch whose evidence shows what it became
  (`~ checkbox "Sports": "" → "checked"`) is a set of the box to `checked`
  or `unchecked` ("Tick the row's hobby."), which a run plays only when
  the box is not so already; a submit after it checks the box is ticked.
- **A press that opens what a row step acts in belongs to the row**: each
  row's steps start at the click just before their first step when it is
  on the very element that step acts on (a field whose press opens its
  calendar), when its evidence shows that step's element appearing (an
  option of the list it opened), or, with no evidence, when it is a click
  on a field followed by a pick in a list; and so on back, for a popup
  opened from a popup. A later row would otherwise find nothing open.
- **Two choices in one box**: a second `choose` in the box of the step
  before is that step's new value, as a field left again keeps its last,
  unless its evidence shows the box did not take the choice as its value
  (`~ combobox "Subjects": "Ph" → ""`, a box of several values): it is
  then a step of its own, so each row saves every one.
- **A submit checks only fields still on the screen**: a field the
  evidence of the steps since shows gone (`- textbox "Name"`, a tab left
  for another) and not come back (`+ textbox "Name"`) is left out of the
  submit's checks.
- **Suggestions**: find it first, when a search on a row's value, on the
  page and in no if, comes before a button, link, menu item or words the
  page takes presses on that create the record; a search in a
  dialog is a picker's, which looks up a value to choose, and never
  offered. Accepted (`Accept`), the
  steps after the search, to the end of the row's, play only when the
  search does not show the row's value, looked for up to 5 seconds. A check on a status text
  that showed after a save comes once the driver captures the
  texts a save makes show.

## Seams to test

- **`recordings.Recording`** through `Add`, `Mark`, `Steps` and `Finish`,
  with the bank flow's actions: what each rule writes, the for each, the
  problems and suggestions, and that `Finish`'s text is a workflow the
  format reads.
- **Comm Head's routes** against a pretend driver; **the driver's tools**
  against its pretend computer's presses and keys.
- **A chat saved as a recording**: Comm Head's chat with a pretend agent
  and driver keeping what worked (gitagent note); the Console's route
  making the draft from those actions (console note).
- **Each system's capture** in its real-desktop test: a click and a field
  captured with their targets.
- **The driver's typing**, against its pretend computer: a field the page
  put the cursor in, a paste whose value landed before the read, and Tab
  into the next field, each a set.

## Where the code is

| File | Holds |
|---|---|
| `internal/protocol/recording.go` | `Captured`, `Target`, `Container`: one action on the wire |
| `internal/recordings/recordings.go` | `Recording`: `New`, `Add`, `Mark`, `Steps`, `Finish`, and the rules above |
| `internal/recordings/recordings_test.go` | Each rule, the panel's controls and the finish, with the bank flow's actions |
| `internal/desktop/record.go` | The driver's `start_recording`, `read_recording`, `stop_recording`: how each press and key becomes what is captured, a field read when left |
| `internal/desktop/recordbook.go` | Work in a workbook read from Excel's state at each point a person commits something, and the change captured as excel actions |
| `internal/recordings/excel.go` | An excel action as an excel step, its values bound, its action in words |
| `internal/desktop/point.go` | Reading the element under the pointer and the one with the keyboard focus |
| `internal/desktop/target.go` | The target of what was captured, and how many elements it matches |
| `internal/desktop/pages.go` | What a page's extension tells of the person's actions, kept in order with the driver's own |
| `internal/desktop/box.go` | The box around the element the pointer rests on |
| `internal/desktop/evidence.go` | The evidence and the other ways the driver's own capture gives |
| `internal/console/recordings.go` | The Console's routes: a recording started on a computer, followed into a `Recording`, the panel's controls, the draft on stop; held in memory until its draft is saved |
| `internal/console/fromchat.go` | A chat saved as a recording: its agent's `agent_did` actions added in order, a sealed value made the field's sealed input |
| `internal/commhead/did.go` | What a chat's agent did, kept as `Captured` actions for a chat to be saved as a recording |
| `internal/desktop/windows/record_windows.go` | Windows' capture: low-level mouse and keyboard hooks, and the element at a point through UI Automation |
| `internal/desktop/conformance/record.go` | The shared real-desktop check: a click and a field left, captured with their targets |
| `internal/desktop/macos/capture_darwin.go` | On a Mac: the person's presses and keys through a listen-only event tap (Input Monitoring), the element at a point through the Accessibility API |
| `internal/desktop/linux/record_linux.go` | Linux's capture: presses and keys through X's RECORD, the element at a point through AT-SPI; checked by `conformance.Record` in Docker |
| `internal/commhead/recordings.go` | Comm Head's routes: the recording started on the driver, read from it, streamed as `captured` events, stopped |

## Weak spots

- **Excel's recording has run on the pretend workbook alone**: Smart App
  Control refused every new build of the driver on the laptop, so the
  reads at each commit, and how soon after Tab Excel lets itself be read
  while the next value is typed, are not yet seen on a real Excel. A row
  inserted above the first sheet row, or after a row no column names
  alone, is not captured; opening the workbook is the person's, not a
  step.

- **A chat's draft is what the agent did, not what it meant.** A task
  the agent did by a way no step can say (a click on a point, keys sent
  to a window whose focus is no known field, an element only a read
  inside a batch named, several pages opened at once) leaves that action
  out, and the draft may then miss a step: Try
  it shows where. An app the agent opened by a name with no action in it
  after is opened by that name, which the runner gives `open_app` as the
  agent did. A value the agent typed that the guard did not take for
  sensitive is kept as typed, for the person to bind to a column with
  Value. Its draft has no rows file: values that differ per row are
  bound to columns with Value, which become the draft's rows input.

- **A page's word and the driver's own are ordered as they arrive.** A
  page's action reaches the driver up to 600 ms after it happened, once
  its changes are known; a press in a desktop app within that time is
  kept before it, though it came after.
- **Evidence through accessibility is as good as the app's tree**: a
  press on a key (Enter, a shortcut) has none, a field's is read after
  it changed, and a change slower than 600 ms is missed.

- **What a press opened is looked for half a second, read twice.** A
  press on a field that might open something, and does not say so,
  costs a wait and two reads of its window before the next input is
  taken; a list or calendar slower than that, or one opened by a field
  with no telling word, is missed.
- **A suggestion taken with Enter is known only if the list marks it
  selected**; otherwise Enter is kept as a press, and a box that clears
  loses the pick through accessibility (a page's is told by the
  extension).

- **An id an app reuses hides look-alikes.** A target whose id singles out
  one element counts as matching one, so an app that gives several
  elements the same id, or numbers its ids by place ("item-3"), keeps the
  review from flagging a target that matched several, and the runner acts
  on whichever holds that id.
- **A recording lives in the Console's memory** until its draft is saved
  as a workflow: a Console restarted while one runs loses it, and its
  computer's Comm Head ends it once nobody has followed it for 2 minutes.
  A recording whose Comm Head restarted ends with the steps captured
  before, saying why.

- **One recording takes one path**: an if's else is left empty unless
  recorded again.
- **A check's value is lost when it becomes a wait**: "check this shows"
  after a field typed into, a copy, a wait or an open is a wait for the
  element, as only a click, a press or a set by path takes an after check
  and the format has no check step of its own.
- **Which keys may submit is a copy of the driver's rule**: a change to
  `keySubmits` in the driver must be made here too (`pressSubmits`).
- **A mark's keys reach the app too**: the driver watches keys and holds
  none back, so an app that does take Ctrl+Alt+Shift with C, W or O for
  itself acts on it. A mark's keys are not shown on the computer's
  screen: the Record screen says them.
- **The box on the screen** (green or red around the element under the
  pointer, labelled with what a step would name it by) is drawn in a
  browser's page by its extension, and anywhere else on Windows by the
  driver, once the pointer rests (`desktop.Boxer`, `box.go`). On macOS
  and Linux it is not drawn outside a page yet. In a Java window, whose
  elements UI Automation does not see, the label is the element's and the
  frame the window's. The driver's box stays where it is while the
  pointer moves, until it rests again.
- **Linux is X11 only**, as the driver is.
- **A desktop box that sends on Enter is recorded as typing.** In a
  field of several lines Enter is a new line; a chat app's box that
  sends what it holds on Enter loses that send as a step (a page's is
  told by the extension, which sees the box empty). Windows does not
  mark a field as of several lines, so Enter there is still a press,
  but for an app's editable document, as Notepad's.
- **A page's choice or press told while the driver reads an earlier
  press is ordered by the two clocks**, the page's and the system's; a
  set is ordered by when it is told.
- **Edge's hit-test is stale over a popup just opened**: right after a
  lookup popup opens over another, UI Automation can answer a point with
  the element of the popup beneath (the Company popup's Go read as the
  Cash Account's "Search: Company" button under it). A press read later,
  or after the window is read whole, finds the right one, so it shows only
  sometimes; not fixed yet.
