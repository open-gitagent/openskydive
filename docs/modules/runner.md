# Runner

The runner plays a workflow's steps on the computer. For each step it finds
the window and the element a person would, by what they show, acts on it
through the driver's tools, and checks what must hold before and after. It
plays a for_each once for each row, writes each step's events as it goes,
and ends the session done, failed or stopped. A step whose target is not
on the screen, a set that did not take or a click that did not reach its
element goes to the session's agent, and the runner checks what the
agent did (the gitagent note). One package, `internal/runner`, on Comm Head;
it reaches the driver only through its tools, and every call it makes
passes the guard.

```
 sessions.Player ── runner.Play(ctx, guard, agent, workflow, bound, guard.Emit, session)
                        │  steps, rows, checks, events
                        ▼
                    Driver.Call(tool, args), Driver.Scrub(text) ── guard ── Comm Head's driver ── desktop-driver
```

## Interface

| Name | Is |
|---|---|
| `Play(ctx, d, a, w, b, from, emit, st) (outcome, why)` | Plays workflow `w` with the inputs and rows `b` binds to it, on `d`, from the step `from` names when it is not `""`: the steps before it are left out with no event, the first row begins there and the rows after it play whole, a start inside an if plays the branch that holds it without judging the condition, and a step the workflow has not ends the session failed before anything is done. It writes each event through `emit` (the guard's `Emit`, so each event's text is scrubbed), and handing a step whose target is not on the screen, whose set did not take or whose click did not reach its element to agent `a`, unless it is nil. Before each step but a for_each it asks `st` (the session, through `Steering.Before`, with the step's id, unless nil), which waits while a person has paused it, or it pauses before that step, and gives the row they asked to leave: that row, if still playing, ends `skipped` before the step starts, counts as no failed row, even under abort, and the next row plays; a step holding the one left, as an if, ends `step_failed` "a person left the row"; a skip of a row that has ended already is let go. Time paused counts toward `limits.max_minutes`, as the session's clock runs; a pause that cannot be written ends the session failed. A step the agent says only a person can decide (`Taken.Person`, its question in `Why`) ends its row `needs_person`, the `row_done` holding the question and the step reached; the app is brought back to where a row starts and the next row plays, even under abort, as nothing failed. Returns a protocol outcome (`done`, `failed`, `stopped`, `needs_person`) and why, in words; a session whose only rows not done were left by a person ends done, saying how many; one with rows waiting for a person and none failed ends `needs_person`, saying how many wait; such a step outside the rows ends the session `needs_person` with the question |
| `CheckTargets(ctx, d, w, b) ([]protocol.TargetFound, error)` | The target check: looks for the target of each step of `w` on `d`'s screen as it is, with the inputs and rows `b` binds, and says how each was found, in the workflow's order: `one` element (or its window, for a target that names no element), `several`, `none`, `no_window`, or `unknown` when the target names a value only a play gives (one an earlier step captures) or its window cannot be read; with why in words unless it is `one`. It only lists the windows and reads them, once each for the same window and text, so nothing is acted on and no event is written. A step in a for_each is looked for with the first row's values; an if's own element and both its branches are; a step that names no target, such as an open, is left out. It tells what a play would find on this screen now: a target that shows only once an earlier step has acted is `none`. An error when the windows cannot be listed or `ctx` ends |
| `Agent`, `Taken` | What the runner hands a step to: `Take(ctx, step, task) (Taken, error)`, the step in words; `Taken` says whether the agent did it and, when not, why. Which steps go, and how the runner checks them after, is the gitagent note's |
| `Driver` | What the runner sends calls to: the guard, or a pretend driver in the tests. `Call(ctx, tool, args) (json.RawMessage, error)` returns a result as the guard lets it leave, each value it holds as its reference; `Scrub(text) string` puts a text of the runner's own in that same form, to compare |
| `ErrNotSent` | The error of a call that never reached the driver: none was running before the call's context ended, Comm Head stopped it, or the context had ended already. Nothing of it ran; Comm Head's driver has already resent it while it could |
| `ErrDriverStopped` | The error of a call the driver had but did not answer before it stopped: what it asked for may or may not have happened |

Comm Head's driver returns these two errors; they live here, as the
runner, which reacts to them, may not import Comm Head.

## How a step becomes calls

Each step's texts are first filled with the session's values
(`Values.Fill`: inputs, the row, what earlier steps captured). Then:

| Step | Reads | Action |
|---|---|---|
| `open` | none | `open_app` with `name`, `launch_path`, `urls` |
| `find` | its target | none; with `capture`, what the element shows is kept under that name: a field's value, or a text's or a cell's own words, its name |
| `set` | its field | `fill_field` (by `value`), `type_keys` (by `keys`, over the field's text, selected first, as a page that reacts to each key needs; by `end`, into the field as it is, nothing selected, its page's reader putting the caret at the end of an editor without the focus and leaving it where it is in one with the focus, after a key that bolds), `fill_file_path` (by `path`: into the field the target names, or else the dialog's focused field, or else its first). By value, the field is read back after each way of putting the value, and the next way is tried while it reads otherwise: set through accessibility; then typed over its text, once (`send_shortcut` Ctrl+A, Cmd+A on a Mac, then `type_keys`; a date so typed closes with `send_key` Escape a calendar left open); then, when a list of options shows, the option that is the value, or the one that starts with it, or of several that start with it the first that holds it as whole words (a search's suggestions are each a title and its description, "Alan Turing English mathematician", best first), is clicked. A type-ahead (an editable combo box) is typed into even when it holds the text set, unless its list shows already, as only typing opens its list. A date as a native date input holds it (2026-11-23) is never typed. A time of day in the value is first written as the field writes one: in 12-hour time with AM or PM when the field shows a time so, or when the value writes AM or PM after the time itself, so a row's "14:30" goes as "2:30 PM", never "14:30 AM" where the step kept the sample's AM; a field showing 24-hour time takes it as it is. A box (a checkbox, a switch) takes `checked` or `unchecked` and is clicked only when it is not so already, then read again up to 4 times, a quarter of a second apart, as a browser may show its state late. A box still unchanged, as a hidden input a styled label lies over, is clicked once through what the person pressed for it (its target's `via`), then, when that did not turn it either and is not the same element, once through its label (an element that reads as words, named as the box is), each read again the same way. One neither click turned is pressed once by its page itself (`click_element` with `by: "page"`, through the browser extension, never the pointer), and read again the same way; a box no extension answers for is refused there. Then it is a set that did not take, to the agent. The pointer never clicks the box twice, which would turn it back. A value the field holds is followed by `send_key` Escape to the field, whatever a read shows, when the step just before clicked this very field (as the press that opens its calendar) or when the field reads `expanded` after the set, as a page's calendar may not show in a read and would take the next step's click; when Escape changed the value it is put again, once. Otherwise a date that the field holds closes, with `send_key` Escape, a calendar still open (an element named for a date, a calendar or a month, or the days of a month, 1 to 28 at least, each to press), as the press before the set may have opened it over the next step. A password field is not read back. A value is read back with its spaces, only the way a line ends aside (`\r\n` as `\n`): a field that reads "Hello there, its QA" for "Hello there, its QA " has not taken it, and is typed. One that still differs only in its spaces once typed trims what it is given: the step is done, its `step_done` saying "the field trims the spaces of its value" and what it reads. A field that still reads otherwise is a set that did not take, which goes to the agent. A field of sections (a `group` holding two or more spin buttons, as a date picker's month, day and year) has its value split at what is neither a letter nor a digit ("02/03/2001" is 02, 03 and 2001), each part typed in its own section in order (`type_keys`), never filled whole, then the group read back; a value of another number of parts is a set that did not take. A slider takes its value through accessibility, read back; one that does not take it is moved by its arrow keys (`send_key` left or right), a key at a time, each move read back, never by a click |
| `click` | its element, its expect checks | `double_click_element` for a left double click, else `click_element` with `button` and `count`. A radio or a box whose target names a `via` (what the person pressed for it, as its label) is read again after a left click, up to 4 times as a set's box is; when the click did not turn it (a radio not chosen, a box not changed), its `via` is clicked once and it is read again, then its page presses it itself once (`click_element` with `by: "page"`), and the step fails if none turned it. Never the pointer at it twice. A click the driver refuses because its element has no place on the screen yet ("is out of view", as a button a page shrinks to nothing while a setting applies) is found and sent again, up to 10 times more, a pause apart: the driver refused before acting, so nothing is done twice |
| `press` | its element or window, its expect checks | `send_key` for one key (`enter`), `send_shortcut` for a combination (`ctrl+s`), on the element when the target names one, else on the window |
| `wait_for` | until it shows, or with `gone` is gone | none; for an element, `read_window` with `wait`, `gone` and a query lets the driver wait; an element shown counts only once it is neither disabled nor busy, as a button that spins until its task is done |
| `hover` | its element | `hover_element`: the pointer rests on it, as a person rests it on a menu or a card to make what is pressed next show; the next step waits for that as for any |
| `excel` | none | one call of the driver's workbook tools, its texts filled: `wait_workbook` (`wait_loaded`, with the step's timeout, 2 minutes when it gives none), `insert_sheet_row` (`after`, `cells`), `set_sheet_cells` (`row`, `cells`), `save_workbook` (`save`; `save_as` with its `path`). The driver reads each cell back; one that reads otherwise fails the step with what it reads, and is never handed to the agent, as the workbook, not the screen, differs (ADR 0018) |
| `if` | none | plays `then` when `Values.Holds(when)`, or when `shows`'s element shows (with `gone`, does not) within the step's timeout, 3 seconds when it gives none; else `else`. Several elements alike show it, as one does (a record kept twice is still there); a window that cannot be read fails the step, never counts as not shown |
| `for_each` | none | plays its steps once for each row; with `restart: each_row`, the workflow's open steps before it play again before every row after the first (a browser's open with `window_id`, the window that open made in the session, while it is listed, so its pages load there and one window serves every row), and then, when the start page does not show the row's first element at one look (an app that signed the last row out), the steps before it that are not opens, as a sign-in, play again too |

An element is acted on by its token from the runner's own read. The reads
before an action are tried again, up to 5 more times a second apart, while
the screen does not show what the step looks for yet; an error answer
from a read (`find_windows`, `read_window`), such as a window that closed
between the list and the read, is tried again in the same way, until the
step's limit. An action is never sent again.

A step with `retry` whose target is still not there after those reads is
played again, up to `times` more, `every` apart, before it fails or goes to
the agent: a popup slow to open shows a moment later. Only a target not
found is tried again, as nothing was done then; a step that acted, even
one whose after checks fail, is never played twice.

Every action of a workflow goes with `_verify` "required", which the guard
adds, so a step that may submit (a click on a control named Save, Sign in,
OK, Yes and the like, Enter in a field, Ctrl+S…) needs `expect`. Parse
cannot tell which steps those are, as only the driver sees the element; a
step without fails at once with the driver's reason, and the runner never
sends the action again.

## Finding a target

1. `find_windows`, then, of the windows whose title holds the target's
   window text and whose app's name holds its app text, the front one
   made during the session (as the window an open step opened) rather
   than one open before it: the windows open as the session started are
   listed before its first action, and one of them is taken only when no
   other matches, the step's `step_done` saying so (`text`), once for each
   such window. But when the last action was in a window that matches,
   that one, even if another alike has come to the front (a browser window
   left open from an earlier run). An open step keeps the window
   `open_app` says it opened as the last one acted in, and, when it opens
   pages, waits up to 30 s until that window's page has loaded: its title,
   or a tab's, holds the window text the next step looks for (the first
   step after it, or the first in a for_each after it); with none to look
   for (the next is an if or another open), its title, or its tab in
   front's, is no longer "Untitled", "New tab", blank or an address
   ("demoqa.com/automation-practice-form", as a browser titles a tab while
   it loads), and that tab's address is not the blank page. Meanwhile the
   recording's window, still titled alike, would be taken. A page that
   never loads in that time (a site that is down, the browser's error page
   titled "192.168.64.1") fails the open, saying what its window shows.
   Once an open has made a window of its own, a window of that app open
   before the session is never played in, even one titled as the step
   wants: it shows a page from before, not the one opened. A
   step handed to the agent forgets the last window, as the agent acts
   through calls of its own in whichever window it finds; the windows
   made during the session still come first.
   When no window's title holds the window text but a tab of a browser
   window does (`find_windows` gives a browser's tabs when its extension
   answers for it), `show_tab` brings that tab to the front and the step
   plays in it: a browser window is titled by its tab in front, which a
   person may have changed. The target check only looks, and says which
   tab shows the page.
   When neither a window nor a tab is titled so, but exactly one window of
   the step's app (of those a step may play in) holds the step's element,
   found by its role and name or its other ways, the step plays there, its
   `step_done` saying `found in window "…", as its title changed`: an app
   may title its window by what it shows, as Notepad's "Untitled - Notepad"
   becomes "*Edge line one - Notepad" once a line is typed. With several
   such windows the step fails as before, as which is meant cannot be told.
   The target check does not do this: it says `no_window`.
   A target that names its page's `site`, as a recording's set of a
   sealed value does, plays only in a window whose tab in front shows a
   page on that site (a site given as an input, `${{ inputs.start_page }}`,
   is that address's site). Of the windows titled as it wants, it takes
   the one on the site; with none it fails, saying which site the window
   shows; with two or more it fails rather than take the front one; and a
   window whose browser gives no page address, as one the extension does
   not answer for, is never taken, as its site cannot be checked. A tab
   behind, or a retitled window, is taken only on the site too. None of
   these hands the step to the agent. A target without a site plays as
   above.
2. A target that names only a window is that window. Otherwise
   `read_window` of it, keeping to the target's name (or role) as its
   query, or the whole window when the target names a row or containers,
   since only the tree says where an element sits. The read's structured `items`
   give each line's token, role, name, value, id, states, depth and parent.
3. The elements of the target's role and name, compared as a person reads
   them: case, runs of spaces and invisible characters aside; a name the
   read cut with `…` stands for any name it starts (a name that is `…`
   alone stands for itself). A search box and a combo box are one role,
   as a search box a page turns into a combo box only once it is entered
   (a plain text box is not); a box recorded as a combo box is typed into
   and its suggestion picked.
4. With `row`, only those in a row (`row`, `listitem`, `treeitem`; a row
   directly in a row counts as one) that shows every row text as an
   element's name or value. Two such rows holding a match fail the step.
   A list's row (`row`, `listitem`, `treeitem`, `option`) named with its
   place in its list ("Harrison 408 of 1000", as a virtualized list
   shows) is found by its name without the place.
   A target in a row, or that is one, not in the read, or read
   `offscreen` (outside the view of the part of the page that scrolls
   it), is scrolled to as a person would: the wheel turned a notch at a
   time (`scroll_view`) over the middle row in view of the list (the one
   with a row out of its view, else the one with the most rows), the
   window read whole after each, until it shows in the list's view, down
   to the list's end (a notch that changes no row in view), then up to
   its start, at most 300 notches each way; a `wait_for` on a list's row
   looks so before it waits. A player that only looks never scrolls.
5. With `in`, only those within each container, outermost first, each one
   an ancestor further in than the one before.
6. With `id`, of several matches the ones with that id, when any has it
   (an id none has is left aside). With `nth`, that one. Otherwise exactly
   one must match; among several
   alike fields the one with the focus wins; any other several fail the
   step, saying how many.
7. A target with no name and no id is known by its `label`, else its
   `placeholder`, else its own `text`, among elements of its role.
8. When none matches in a read the driver cut at its usual limit (it
   says how many lines it left out), as a grid low on a long page of
   documentation, the window is read once more with as many lines as a
   page's reader gives (`max_elements` 5000), and matched again.
9. When its role and name (and id) find none, or several, and it gives no
   `nth`, the other ways it names are tried on the whole window, in order,
   each only when it finds exactly one element (in the target's row, when
   it gives one): its `id` alone, but never an element of another role, or
   with a name of its own that is not the step's (an id an app moved to a
   renamed button, a Log In become Log Out); then, among elements of its role, its
   `label`; its `placeholder`; its `text`; and its `near`, every one of
   whose words must name an element within 4 lines of it. Only when none
   finds exactly one is the element lost, to the agent or the step's
   failure. A step found another way says so first in its `step_done`'s
   `text`, "found by its label" (`protocol.FoundBy` and a Way word), for
   the Console to offer the fix that names it that way
   (`recordings.FoundBy`); the runner never changes the workflow. A way
   that holds the mark of a hidden secret or a masked token is never
   tried.

An element acted on must have a token and be neither disabled nor busy;
one that is is read again, as a form often enables its button once it is
filled. A step with a `timeout` of its own looks for an element not yet
on the screen that long, not only the few reads above; so does the step
right after an `open`, for as long as a `wait_for` waits (30 s), as an app
or a page still loading shows its first element late.

A step whose target is still not on the screen after those reads, when
the step just before it was a single left click on a combo box or a field
(what opens a list or a calendar), presses that element once more, while
it is still there, and plays the step again before the target is lost: a
press that did not open its list the first time (a page laying itself
out, the focus elsewhere) opens it the second. It is done once for a
step, and only while its target is absent, so a list that did open is
never closed by a second press; a row starts with no such click before
it.

## Checks

- **expect**, on a click or a press: each check is found and judged first,
  in the same way, then sent as the driver's `expect` argument, so the
  driver reads it again just before it acts and refuses with nothing done
  if it changed. Each goes by the token from the read it was judged on. A
  check whose element has no token (a label) goes by its name and role when
  it is in the window acted in, with no row and no nth; any other rests on
  the runner's own judgment.
- **A field changed since its set**: when a click's or a press's expect
  does not hold (the runner's own check, or the driver's "N of M fields
  in expect differ") and a field that differs was put by a set step
  played earlier for the same row (the check's target that step's), those
  set steps play again, once, each closing with Escape what it opens, and
  the step plays again; its `step_done` says "put again: "Date of
  Birth"". A field no earlier step set is never touched; a repair that
  does not hold fails the step as before, naming the field. Values come
  from the row alone, as the steps say.
- **after**, on a click, a press or a set by path: once the step has acted,
  the screen is read a second apart, up to the step's `timeout` (10 s by
  default), until every check holds.
- A check that names no window and no app is in its step's.
- A value is compared as the driver compares it (`protocol.SameValue`:
  each run of spaces and line breaks one space, none at either end, so
  Notepad's "\r" holds a recorded "\n"), so a check the runner passes,
  the driver passes too.

A check on a progress bar's value (a `progressbar` or a `meter`) holds
once the bar has reached it, its value that number or more: a bar may
move past the value between two reads.

## Comparing in the guard's form

What a read gives comes through the guard scrubbed: each value it holds,
sealed or found on the screen (an IBAN, a card number, the value of a
field labelled Sort Code), as its reference. So every text of the runner's
own that it compares with a read (a window's title or app, an element's
role and name, a row's texts, a check's value in expect or after)
goes first through `Driver.Scrub`, at compare time, after the read it is
compared with: the guard finds a labelled field's value only as it reads
it. So a sealed PIN 2026 in a window title "Report 2026" reads as "Report
⟪pin⟫" on both sides; an IBAN typed from a cell nobody sealed reads back as
`⟪found_1⟫`, and so does the runner's own text; and one value sealed in two
rows compares as the one reference a result shows. What the runner sends
(queries, values to type, expect) goes as it is; the guard swaps each
reference for its value on the way out.

## Errors and outcomes

| What happened | The step | The session |
|---|---|---|
| The screen does not show the target, or not as the step wants, after the reads | fails, saying what the screen showed | the row fails under `skip`, else it ends failed |
| The tool ran and failed (`isError`), such as the driver's own check refusing | fails with the tool's words | as above |
| A set's field gone (the driver's `"gone": true`), as a search box a page swaps for its overlay's input once entered | the call is sent once more to the element now in its place: of its role (a search box and a combo box one), named as it was, or with its label, else its hint, when it had no name; the only one such, or of several the focused one. With none, fails with the tool's words | as above |
| A call the guard refused (any other error of `Call`) | fails with it | as above |
| A read's tool failed (`isError`), such as a window that closed between the list and the read | read again, as a target not there yet, until the step's limit; then fails with the tool's words | as above |
| `ErrNotSent` | fails, the call never sent again: Comm Head's driver has resent it while it could, and through the guard a second send would be recorded, and asked of a person, twice | as above |
| `ErrDriverStopped` on an action | fails | ends failed: the action may have happened, and is never sent again |
| `ErrDriverStopped` on a read | fails | as a step failing: a read changes nothing |
| The context ends (a stop) | ends with no `step_failed`: a person's stop fails nothing | ends `stopped`, the row `stopped` |
| `limits.max_minutes` passes | fails | ends failed, saying so |
| `limits.max_steps` steps have started | the next is not started | ends failed, saying so |
| An event cannot be written | | ends failed before anything more acts |

`error_handling.on_step_failure`: `abort` (the default) ends the session at
the first failed step; `skip` ends that row failed and plays the next one,
and the steps after the for_each play too. Before the next row, every row of a for_each with `restart: each_row`, and otherwise a row that
failed, or one a person left, plays the workflow's open steps before the
for_each again (a recording's start page), so the next row starts where
the recording did, not mid-form or in a popup the failed row left; a
workflow with none plays nothing, and a row that is done goes on where it
is. A session ends `done` when every
step and every row is done, `failed` otherwise ("1 of 3 rows failed").
Limits left out are 10,000 steps and 120 minutes. A `wait_for` waits 30 s
unless its `timeout` says otherwise.

## Events

Through `emit`, each before what it records happens:

- `step_started` (`row` from 1 inside a for_each, `step`, `text` the step's
  action), then `step_done`, or `step_failed` with why. Every step that
  starts gets one of the two, but one a person's stop cut short, as a
  for_each whose row was paused when the stop came: the row ends
  `stopped` and no step is written as failed. A step that failed itself, not an if or a
  for_each through a step inside it, nor a stop or a limit, also says what
  the front window showed then (`seen`), read once more for a person to
  see why. An excel step's is its workbook's sheet as Excel's automation
  reads it, as it never acts in a window. An if is a step too, which fails when a step
  inside it does; so is a for_each, which fails with its first row that
  fails, except under `skip`: there a row that fails is skipped, and the
  for_each plays on and ends done (the session still ends failed,
  counting the failed rows), unless the session itself ends.
- `row_done` after each row, `done`, `failed` or `stopped`, with why.

The runner writes no `tool_call` or `tool_result`: the guard records every
call. `session_started` and `session_ended` are the sessions module's.
Comm Head passes the guard's `Emit` as `emit`, so the text of each event
the runner writes is scrubbed too: a step that names a value the guard
holds says its reference.

## Decided in the design check

- **Handing a step to the agent** (ADR 0005), only one whose target is
  not on the screen: a miss says so (`lost`); a check's element not there
  is a plain miss, so an after check read once the step has acted never
  sends it to the agent to act twice. A set the driver says did not take
  (its answer's `held: false`: the field reads otherwise after it) goes
  too, as the agent may get the value in by another way; it is never
  played again by the runner. So does a click the driver says did not
  reach its element (`reached: false`: the pointer landed elsewhere and
  its page could not press it), as the agent may press it another way. A
  click or press whose expect the runner can repair (a field changed
  since its set) is repaired first; only what the repair leaves goes. The gitagent note has the rest.
- **The two driver errors moved here** from Comm Head, with the `Driver`
  interface, so the runner reacts to them without importing Comm Head,
  which only `cmd/` may. Comm Head's driver returns them.
- **The runner works with references, and compares in the guard's form**:
  it never holds a sealed value, and puts its own texts through
  `Driver.Scrub` rather than asking the guard for values.
- **A call that never reached the driver is not resent by the runner**:
  Comm Head's driver does that while it can.
- **`read_window` gives its lines as data** (`items`), so the runner never
  parses the driver's text. The text is unchanged.
- **Reads are tried again, actions never.** A read changes nothing; an
  action may have pressed a button.
- **A read lost to a driver that stopped fails only its step**; an action
  so lost ends the session.
- **Several matches fail at once**, unlike a target not there yet: reading
  again rarely tells them apart, and a guess would act on the wrong record.
- **A text blank once filled is refused**, such as a row's empty cell in a
  name: it would match more than the step means.
- **A row's captured values are its own**: no row reads what an earlier
  row captured.
- **Every step counts towards `max_steps`**, a for_each and an if among
  them, as each writes its events.
- **Timing is passed in** (`timing`, as Comm Head's driver does), so the
  tests play with a short pause and a short minute.
- **Dropped from the old runner**: resuming a run where it stopped, its
  journal and in-flight marks; its own gateway and tokens; asking the
  driver whether it takes `expect`; child runs; the agent's budget; the
  trial report and review; the agent hand-off; its own guard.
- **No dependency, no new glossary word, no ADR** beyond accepting 0005.

- **A heading and text are one kind**: a page's own read names a heading
  `heading`, accessibility gives it as `text`; a target of either role
  finds the other, as a check recorded through one reader plays through
  the other.
- **A container's role is matched by its kind**: a popup recorded as a
  `window` (as accessibility gives an ERP's modal) is found as the page's
  `dialog`, and a labelled `group` as a `region` or a `form`, so a step
  recorded through either reader plays through the other.

## Where the code is

`internal/runner/`:

| File | Holds |
|---|---|
| `runner.go` | The package's doc; `Driver`, `ErrNotSent`, `ErrDriverStopped`; `Play`; walking the steps, the rows, the events, the limits and the outcome |
| `steps.go` | Each kind of step as calls, an open's wait for its page, a type-ahead's pick and a date typed; expect and after; reading again (`look`, `until`); filling targets and checks |
| `screen.go` | Finding a target: the window (the session's first, a tab behind brought to the front), the element by role and name, rows, nth, focus; comparing names as a person reads them |
| `calls.go` | Sending a call and reading its answer; actions; the windows and a read's items |
| `agent.go` | Handing a step to the agent, the step in words, and checking what the agent did |
| `targets.go` | `CheckTargets`, the target check: each step's target looked for on the screen as it is; an excel step has none |
| `excel.go` | An excel step as its workbook tool's call |
| `*_test.go` | `pretend_test.go` (a pretend driver over a screen in memory), `runner_test.go`, `steps_test.go`, `screen_test.go`, `guarded_test.go` (through the real guard), `agent_test.go` (a pretend agent), `targets_test.go` (the target check) |

## Tests

Through `Play` (with short timing), against a pretend driver that answers
`find_windows` and `read_window` from windows in memory (its text in the
driver's lines, `textbox "Sort Code" = "20-00-00"`), carries out each
action on them, refuses an action whose `expect` no longer holds, and, sent
with `_verify` "required", a click on a control named with a submit word
without `expect`, and writes down each action as a line. Its `Scrub` gives
a text as it is:

- **A step**: one step between its events; the full example workflow,
  `workflows/testdata/bank-account.yaml`, for two rows, every action
  checked.
- **Each kind of step**: open, set by value, keys and path, the clicks,
  a key and a shortcut, each with its tool and arguments.
- **Finding**: title and app, case and spaces, a cut name, the front
  window first, among windows titled alike the one last acted in, and the
  front one again after an open step, an open whose page never loads
  failing, and a browser window from before the session never played in
  once an open made its own, a name `…` alone; a row key, a row of rows, two rows
  alike; the focused field among alike; several buttons, and nth; an id
  among look-alikes, one none has left aside; the
  screen read again until a target shows or is enabled, and five more
  times when it never does.
- **Checks**: expect judged and sent by token or by name; one that does not
  hold, nothing clicked; the driver refusing a field changed meanwhile;
  after checks waited for, and timing out; wait_for showing and going, for
  an element and a window.
- **Rows and outcomes**: skip and abort; a row's own captured values;
  max_steps and max_minutes; a call not sent failing its step, sent once;
  the driver stopping mid-action; a stop, mid-step and while paused,
  failing no step; a tool's own failure; a guard's
  refusal; an event not written.
- **The window a run plays in, and how it sets** (`windows_test.go`): an
  open step's window waited for until its page loads and played in before
  a window alike left from the recording; a window open before the
  session played in when it is the only one, and said so once; a page's
  tab behind the front one brought to the front; a type-ahead typed and
  its option clicked, and none shown failing the step; a date typed over
  a field's text and its calendar closed; a value's spaces kept, typed
  when a set lost them, and a field that trims them said so; a field the
  page swaps once entered found again, focused in its place, and one gone
  with nothing in its place failing the step; a row's 24-hour time put in
  a field of 12-hour time as 12-hour time; a virtualized list scrolled a
  notch at a time to a row, down then up, a row named with its place
  found without it, and a row never shown failing the step; a date of
  sections typed a section at a time; a progress check held once the bar
  passed its value between reads.
- **A start at a step** (`from_test.go`): in the rows' steps, the first
  row from there and the next whole; inside an if's branch, whatever the
  screen shows; the last step alone; a step the workflow has not.
- **The target check** (`CheckTargets`): one element, several, none and a
  window not open; a step in a for_each with the first row's values; an
  if's element and both branches; a step with no target left out; nothing
  acted on; two steps looking for the same text sharing one read.
- **Through the real guard**, events written through its `Emit`: the
  example workflow for two rows that seal one account number, the form's
  window id holding the approver PIN's digits, every value sent to the
  driver; a window title holding a sealed PIN, an IBAN from a cell nobody
  sealed and a sort code in a field labelled Sort Code, each checked after
  typing; a click on Save without expect, refused at once; and no event
  the runner writes showing a value.

## Weak spots

- **A progress check takes the bar to grow**: a bar that counts down
  (time left) holds a check at once, as its value is above the one
  waited for from the start.
- **A list is scrolled by the wheel alone**, a notch at a time, at most
  300 each way: a list longer than that, or one that loads more rows only
  from a button, leaves a row far down it lost.
- **Proved only against the pretend driver.** A real app's timing, names
  and rows are to be checked on the Windows test computer once Comm Head
  plays sessions there.
- **A read keeps at most 300 lines.** A target in a row reads the whole
  window, and in a long table its row may be left out; the step then fails,
  saying how many lines the read left out.
- **A captured value is the element's value.** Where a system gives a
  label's or a cell's words as its name, capturing them needs the name,
  not yet done; and a value cut by the read's limit is captured cut.
- **A check sent by name** (a label, which has no token) is found by the
  driver by its exact name, case aside: named with other spacing than the
  app's, the driver refuses the action, though the runner found it.
- **`max_minutes` cuts a step short wherever it is**, an action in flight
  among them; the session then ends failed, as after any action whose
  answer never came.
- **A captured value is in the guard's form**: a value the guard holds,
  such as a sort code read in a labelled field, is captured as its
  reference. Typed again, the guard puts the value in; an if that compares
  it with a literal compares the reference.
- **A set by path cannot carry expect** (Parse keeps expect to a click or
  a press), and the driver takes a path put into a dialog whose title
  holds a submit word (Save As, Upload) as an Enter that may submit: under
  `_verify` "required" it refuses such a set.
- **An open of pages waits for the next step's window text in its own
  window**: a workflow whose step after such an open plays in another
  app's window fails the open after 30 s, as its page never shows that
  text.
- **Comparing in the guard's form fails where the guard and a person
  differ**: a window text that holds part of a sealed value ("Report 20"
  where the title shows "Report 2026" and 2026 is sealed) no longer
  matches, and a value typed in another case is not the value to the
  guard.
