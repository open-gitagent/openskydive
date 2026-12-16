# Guard

What every call to the driver passes through on Comm Head: the workflow
runner's calls, and later the agent's. On the way out it applies the
session's permissions, asks a person first where they say so, records the
call, puts each sealed value in place of its reference, and has the driver
check an action that may submit. On the way back it takes every value out
of the result, and pictures too unless the session allows them. It is a
core package, `internal/guard`: no HTTP, no SQL.

```
 runner, agent ──Call(tool, args)──▶ guard ──Call(tool, args with values)──▶ Comm Head's driver
               ◀──result, scrubbed── │    ◀──result──────────────────────
               ──Emit(event)───────▶ ├─ ask: approval_asked / approval_answered
               ──Scrub(text)───────▶ └─ emit: tool_call, tool_result, and the caller's events, scrubbed
```

## Interface

| Name | Does |
|---|---|
| `New(d, rules, ask, emit)` | A guard for one session. `d` is the driver (Comm Head's `Driver` has the one method it needs, `Call`); `rules` the session's `Permissions`, its `Sealed` values by name, its `Hidden` values by name (scrubbed like a sealed value, never swapped in: the key of the agent's model), `Pictures`, the computer's screenshots setting asked on each call (nil for always), `Handed`, the target of the step handed to the agent now and its own value as the guard scrubs it (false in a chat or between steps; nil for never), and `PermissionMode`, a chat's (`ask` or `auto`; `""` outside a chat); `ask` and `emit` the session's `Run.Ask` and `Run.Emit`. Refuses a permission word it does not know, naming each, a sealed or hidden value's name that cannot be a reference or is given twice, a value under 4 characters as it is found on screen, and a permission mode it does not know |
| `Call(ctx, tool, args)` | One call of the driver's `tool`, judged, recorded, sent and scrubbed; returns the result as it may leave the computer |
| `Agent()` | The same guard as the session's agent calls it: the same values, record and reads, with the agent's own rules on each call (below). The runner calls the guard itself; Comm Head gives the agent this |
| `Browser(app)` | Whether an app's name names a browser, the only app the agent may give pages to (`msedge.exe` does): Comm Head asks it of a window whose page a chat's action keeps |
| `LooksSecret(text)` | Whether a text shows what the guard finds sensitive though nobody sealed it (a key, a token, a card number, an IBAN): Comm Head asks it of a value a recording captured |
| `RecordingTool(tool)` | Whether a tool is one of the driver's recording tools, which Comm Head never offers the agent |
| `StepTool(name)` | The tool a `run_batch` step names, as the driver reads it (`computer__click_element` and `functions.click_element` are `click_element`): what Comm Head keeps a chat's batch by |
| `Scrub(text)` | Any text bound for an event or a log, or compared with a result: every value in it as its reference, in the one form a result shows it (below) |
| `Emit(event)` | Writes an event of the session through `emit` with its text scrubbed, for the events the guard does not write itself: the runner's `step_*`, `row_done` and `agent_did`, whose actions' values, windows and names are scrubbed too |
| `ErrRefused` | What the error of a call the guard did not let go wraps |

A **reference** names a sealed value as `⟪name⟫`: lower-case letters,
digits, `_` and `-`, starting with a letter, at most 40. A workflow's sealed
cells use `_` (`⟪account_number_2⟫`); the vault's secrets use `-`, since the
vault allows no `_` in a name (`⟪ebs-password⟫`).

`Call` goes in this order:

1. **Permissions**: the tool, and for `run_batch` each step's tool, must be
   allowed. A refusal says which permission is missing. While the
   computer's screenshots are off (`Pictures`, asked on each call; the
   setting does not change while a session runs), a call that would take
   a picture is refused too, so none is taken: `read_screen`,
   `read_window` with `include_screenshot`, or a batch with such a step;
   the refusal tells the agent to read the screen as text. An agent's
   call, and each step of its batch, must also keep the agent's own rules
   (below).
2. **References**: each `⟪name⟫` is swapped for its value only where a
   call types into an element: `fill_field`'s `value`, and the `text`
   `type_keys` or `paste_into` sends to an `element_token`; and in an
   action's `expect` values, which the driver only compares (a workflow's
   check before a submit names a sealed field so). A reference anywhere
   else (a page to open, a launch path, keys, a window's title, a search,
   text typed to a window) is refused, so a value never goes to a place
   the caller chose; a batch's steps are judged each as its own tool. A
   name the guard does not hold is refused, naming only the reference
   given, never those the session holds; so is a part reference
   (`⟪part of name⟫`), which stands for no value.
3. **`_verify`**: every acting tool's arguments get `"_verify": "required"`,
   whatever the caller set, so the driver refuses an action that may submit
   unless the call says, in `expect`, what the fields must show. Reading
   tools go as they are. An agent's acting call that is not on its handed
   step's element, and does not save or close, gets `"_outward": "refuse"`
   as well (below), in a batch on each step; in a chat, `"hold"`,
   `"refuse"` or none, as its permission mode says (below).
4. **Approval**, where the permissions say so, and for an agent's
   `fill_file_path`, action in a file dialog, or save or close off its
   step (below): `ask` with a question naming
   the tool and its arguments, references and never values. A refusal, or
   no answer (the session stopped), refuses the call.
5. **`tool_call`** is emitted with the tool, the arguments as given
   (scrubbed), and `allow` or `refuse`; a refused call has why in its text,
   and stops here with an error wrapping `ErrRefused`.
6. **The driver** is called with the values in. When it answers that it
   held the action for a person (`_outward` `"hold"`: its answer's
   `held` names the action), the guard asks the person, naming what the
   driver held, and once they approve sends the call again without
   `_outward`; a refusal ends the call with an error wrapping
   `ErrRefused`, recorded as its `tool_result`. A batch is never asked
   about: its held step comes back as the driver said it, telling the
   agent to call that step alone.
7. **The result is scrubbed**: every string and object key, of every
   sealed value and every value found (below); pictures are left out, with
   a line saying so, unless the session allows screenshots and the
   computer's setting does. A number never
   is: the driver gives the screen's texts as strings, and its numbers are
   ids, places and counts. Scrubbed, window 264412, with a sealed PIN
   4412, would come back as the text `"26⟪approver_pin⟫"`. Before that,
   each `⟪` and `⟫` the screen shows is written `⟨` and `⟩`, so the only
   references in a result are the guard's own: a page that shows
   `⟪ebs-password⟫` comes back as `⟨ebs-password⟩`, and a step that types
   what it read types that text, never the secret. The extension's own
   marks come back so too, as `⟨hidden⟩` and `⟨token⟩`.
8. **`tool_result`** is emitted with the scrubbed result, each picture's
   data replaced by a note of its size (a picture is the caller's to see,
   never a record's to keep), cut to 128 KiB (saying so) so the event
   stays under the protocol's 1 MiB; or with the driver's error, scrubbed.
9. The scrubbed result is returned. A driver's error comes back with its
   text scrubbed, and `errors.Is` still finds what it wraps.

## The agent's own rules

The agent reads pages and documents anyone may have written, so a call
through `Agent()` keeps to these rules in code, whatever the permission
list or the agent's instructions say. A refused call is recorded like any
other, saying why.

- **`open_app`** opens an app by its name alone: never a `launch_path`,
  never a name with a path in it, never a shell, a terminal, a script host
  or a program that runs another (`cmd`, `powershell`, `Terminal`,
  `Ghostty`, `kgx`, `bash`, `osascript`, `Automator`, `python`, `npx`,
  `sudo` and the like, a name holding "powershell", "terminal", "prompt" or
  "console", or a script's file name such as `run.bat`). Its `urls`, `http`
  and `https` pages only, go only to a browser (`msedge`, `chrome`,
  `firefox`, `safari` and the like): any other app given an address may
  fetch and run what it holds. The driver itself never opens a script it
  finds by name on the PATH (driver-core note).
- **Keys, text and pastes** (`type_keys`, `send_key`, `send_shortcut`,
  `paste_into`, `fill_field`), a middle or a right click (which paste) and
  a drop go only to an element or a window of a read the session made
  (`read_window`, `read_table`, a tab list, or a window `find_windows` or
  `read_screen` listed), and never to a shell's or a terminal's window: one
  whose app is named as one, or whose read shows an element of the role
  `terminal` or of a terminal's class (Windows Terminal's `TermControl`,
  the console's `ConsoleWindowClass`, GTK's VTE, an editor's xterm). Nor
  to the system's launcher, where a name typed runs a program: Windows'
  Start menu, search and Task Manager (its Run new task), explorer's
  window titled Run or Taskbar, a Mac's Spotlight and Dock, a Linux
  desktop's shell, panel, KRunner or app finder; keys sent to explorer's
  process (a `pid`, with no title) count, as they go to whichever of its
  windows has the focus. An action aimed at nothing read, or at the focus
  alone, is refused: read the window first.
- **Copy, cut and paste** are refused: Ctrl or Command with C, X or V
  (Ctrl+Shift+V too), Ctrl+Insert, Shift+Insert, Shift+Delete, and a click
  on a menu item named Copy, Cut or Paste. A field may hold a sealed value
  the workflow or the agent typed, and a paste would take it to another
  window. The agent's own text goes in with `type_keys` or `paste_into`,
  whose clipboard the driver empties at once.
- **Keys that open the launcher** are refused in every mode: Ctrl+Esc,
  Ctrl+Shift+Esc, Alt+F2 and Command+Space on every system, and, off a
  Mac, any key held with the Windows key (Win+R, Win+X); on a Mac that
  key is Command, which the apps' own shortcuts use.
- **`fill_file_path`**, and any action in a system's file dialog (a window
  titled Open, Save As, File Upload and the like, or one whose read shows a
  "File name" field), go only once a person approves them: what the dialog
  picks leaves with the page. The question says which dialog ("It is in
  the “Open” window of TextEdit, a file dialog."). Bringing the dialog
  forward or minimizing it, a new document's shortcut (cmd+N, ctrl+N, as
  TextEdit opens on its Open window) and Escape pick no file, and are not
  asked. So does **`save_workbook`**, where the
  workbook is or as a path: a save may replace what its file held, and a
  save as puts a file where its path says. A workflow's own excel save
  step is not asked.
- **A sealed or found value** is typed only into the element of the step
  handed to the agent, matched as below, and only one the step's own value
  names (`Rules.Handed`'s value, the runner's `Task.Value`): a page that
  asks the agent to type another row's cell or a secret the workflow types
  elsewhere into the step's own Reply box is refused, and a step with no
  sealed value takes none. In a chat, never. A value only expected (an
  action's `expect`) is compared, never typed, so any held one may be
  named there.
- **An action that may finish, submit, send, pay or delete** goes only on
  the element of the step handed to the agent (`Rules.Handed`: its role
  and name in a window whose title and app hold the target's), or, for a
  step that names no element, in its window; or on a control whose name
  only moves a form on, every word of it one of next, continue, proceed,
  save, and, go, to, the, step, page ("Save and Next" goes, "Pay and
  continue" does not). Off its step, an action that saves or closes goes
  once a person approves it: `manage_window`'s `close`, the save shortcut
  (`send_shortcut` or `send_key`, Ctrl+S or Cmd+S), and a click on a
  `menuitem` named Save or Save as ("Save As..."). None sends anything
  away, and a save that asks where goes on in a file dialog, which asks
  again. Every other
  agent's action goes with `_outward: "refuse"`, and the driver, which
  judges what may send or submit, refuses it with nothing done
  (driver-core note).
- **In a chat** no step is handed, and its **permission mode**
  (`Rules.PermissionMode`) says how an action that may send, submit,
  save or close goes. `ask` (the default): every agent's action goes with
  `_outward: "hold"`; the driver checks it as any other (its `expect`
  fields read again, though none is required, as the person approving it
  is the check) and holds one that may send or submit, with nothing done;
  the guard asks the person about it, naming what the driver held, and
  sends it again without `_outward` once they approve: with its `expect`
  read again if it gave one, and without `_verify` if not. An action a person
  is asked about first (a file dialog's, `approve:`) is not held again.
  `auto`: such an action goes asking nobody, and without `_verify`
  `required`, so the driver does not refuse it for want of `expect` (the
  person chose that the agent goes on; fields it does give are read again).
  In both, an action on an element whose name holds delete, remove, erase
  or discard as a whole word ("Delete", "Remove account", not "Deleted
  Items"), or in a window, not a browser's, whose title holds one (a
  "Delete File" dialog's Yes), goes with `_outward: "refuse"`; and every
  other rule here holds as it is. A control that only moves a form on
  goes with none, as on a workflow's step.

The guard learns the windows and elements from every read's result as it
passes, the workflow's and the agent's, keeping the last 16 reads, as the
driver keeps them.

## The permission words

A session's `permissions` list, read by `New`:

| Word | Means |
|---|---|
| (an empty list) | Every reading and acting tool, pictures allowed, no approval. An agent's call keeps to its own rules whatever the list says (below) |
| a tool's name, such as `send_key` | That tool may be called |
| `read` | Every reading tool: `find_apps`, `find_windows`, `read_window`, `read_table`, `read_screen`, `outline_page`, `find_browsers`, `read_workbook`, `wait_workbook` |
| `act` | Every other tool: `open_app`, `manage_window`, `show_tab`, `click_element`, `double_click_element`, `hover_element`, `drag_element`, `scroll_view`, `fill_field`, `fill_file_path`, `type_keys`, `send_key`, `send_shortcut`, `highlight_text`, `paste_into`, `run_batch`, `insert_sheet_row`, `set_sheet_cells`, `save_workbook` |
| `screenshots` | Pictures of the screen may leave the computer |
| `approve:<tool or group>` | That tool, or every tool of the group, may be called once a person approves each call |

A list that is not empty names all that is allowed: `["read"]` allows
reading and nothing else, and no pictures. A word the guard does not know
is refused, never ignored, since a word ignored could be a limit not
applied.

## Found values

A value that looks sensitive in a result, or in a text given to `Scrub`, is
sealed as a **found value**, named `found_1`, `found_2` and on (skipping a
name a sealed value has): an IBAN whose mod-97 check digits hold, a card
number whose issuer prefix and Luhn digit hold, and the value of a field
(a `textbox`, `searchbox`, `combobox` or `spinbutton`) a read labels as an
account (`account number`, `iban`, `sort code`, `card number`, `bank
account` and the like) unless it shows masked (`XXXX9012`); a tab, a
window, a document or a link so named shows an address or a page's text,
and is left;
and what signs a person or a program in: a JSON web token, a token after
`Bearer`, and keys in the shapes their issuers give them (a prefix such as
`sk-` or `ghp_`, then a long run of letters and digits). From then on it
is scrubbed wherever it shows, and a call may type it back by its
reference.

## How values are found

In one pass over a text, however many values the guard holds:

- A value of letters and digits is found by them alone, with any spaces
  (a no-break space, a tab, a new line among them) or dashes between, as an
  app groups an account or card number: `1234 5678 9012`, `1234-5678-9012`.
  Any other value is found as it is, each run of spaces as one.
- A text that holds escapes is read a second time as a quoted string
  reads (`\uXXXX` with surrogate pairs, `\xXX`, `\UXXXXXXXX`, `\n` and the
  rest), and what is found maps back to the escaped text.
- Part of a value is hidden too, as `⟪part of name⟫`: six or more of its
  letters and digits in a row, one a digit. A part stands for no value, so a
  call that sends it is refused.
- Where values overlap, each character goes to the longest whole value,
  and what no whole value covers to the longest run of parts, so nothing of
  any shows. A value under two names always shows as the first by name.

## One form to compare in

`Scrub` first reads each reference in its text to a value the guard holds
as that value, in memory only, then scrubs as a result is scrubbed. So a
text that shows one value, by the value or by any reference to it, always
comes out as the same reference, the one a result shows. Two rows that
seal one account number hold `⟪account_number_1⟫` and
`⟪account_number_2⟫`; a result shows the value as the first, and `Scrub`
gives the first for both, and for `1234 5678` where the value is
`12345678`. A reference to no value, and a part reference, stay as they
are. This is how the runner compares a text of its own with a read.

The refusals and errors of `Call` are scrubbed without that first step, so
a refusal names each reference a call may use, as it is written.

## Invariants

- **No value leaves in clear**: the driver alone is sent a sealed value,
  and only to type into an element or to compare; the result, every
  event, every approval question and the guard's errors hold only its
  reference.
- **Only the guard writes a reference into a result**: a reference the
  screen shows has its brackets changed, so text a page or an app controls
  never stands for a sealed value.
- **A hidden value is never typed**: the key of the agent's model is
  scrubbed from all the guard gives back and emits, as `⟪openai-api-key⟫`,
  and no call may swap it in.
- **Every call is recorded before it goes**, refused calls too, and its
  result or error after.
- **Every action is checked before it may submit**: `_verify` "required"
  goes with each, which the driver can only make stricter.
- **A picture passes whole or not at all**: its data is not text a scrub
  can read, and it may show a value on the screen, which is why it needs
  the `screenshots` permission.
- **A batch is judged with its steps**: a `run_batch` needs its own
  permission and each step's, and asks a person once if any step needs it.
- **A tool the guard does not know is refused**, whatever the permissions,
  as it cannot tell whether that tool acts.
- **The recording tools are always refused**: a recording is the person's,
  which Comm Head runs on the driver itself, so no session, and no agent,
  ever starts or reads one.

## Decided in the design check

- **References are checked before a person is asked and before the call is
  recorded**, so a call naming a value the session lacks is recorded as
  refused, saying why, and nobody is asked about a call that cannot go.
- **`approve:<tool>` also allows the tool**: otherwise a list like
  `["read", "approve:act"]` would allow no action, and its approvals would
  never be asked.
- **Found values are kept for the guard's life**, so a value read on one
  screen can be typed on the next by its reference.
- **A sealed value's length is counted as it is found**: `1-2-3` is found
  as `123`, too short to tell from ordinary text, so it is refused.
- **The guard keeps its own list of the driver's tools**: no package but
  the driver's program may import the driver's code. Its test may, and
  checks the list against the driver's `tools/list`.
- **Numbers are never scrubbed**: they are ids, places and counts, and a
  caller reads them as numbers.
- **Approval ids are random**, so two callers in one session never share
  one.
- **Dropped from the old code**, each to come back only when a module needs
  it: copying a session's values into another session and rewriting its
  references (forks, foreign references, values by reference); the last
  four digits a model may see (hints); finding values a workflow's file
  writes into labelled fields before any read shows them; an organisation's
  own finding rules; the old gate's policy language, signed tokens, audit
  store and key service (the session's events are the audit here); and
  the old workflow guard.

## Where the code is

`internal/guard/`:

| File | Holds |
|---|---|
| `guard.go` | The package's doc; `ErrRefused`, `Driver`, `Rules`, `Guard`, `New`, `Call`, `Emit`; judging a call; scrubbing a result and its pictures; a result as its record keeps it, each picture a note of its size (`withoutPictures`); cutting a long text; the scrubbed error |
| `agent.go` | `Agent`; the agent's own rules: apps and pages it opens, windows it types into, `_outward`; what the reads showed of the windows (`screen`) |
| `permissions.go` | The driver's tools in their groups; the permission words; a refusal's reason; a batch's steps (`batchSteps`); whether a call takes a picture (`takesPicture`) |
| `sealed.go` | References and names; the check on a sealed value; the swap; `Scrub` and reading its references as values; scrubbing a JSON document, its numbers left; keeping found values |
| `match.go` | Finding the values held in a text in one pass: keys, parts, escapes, overlaps; putting references in their place |
| `find.go` | What looks sensitive: IBANs, card numbers, labelled fields, tokens; `LooksSecret` |
| `guard_test.go` | A pretend driver and session; calls through the guard; `Emit`; the tool list against the driver's |
| `scrub_test.go` | How values are found and scrubbed, through `Scrub` and `Call` |
| `agent_test.go` | The agent's own rules, `Rules.Handed` and `Rules.Hidden`, through `Agent().Call` |

## Tests

At two seams, through the interface only:

- **`Call` against a pretend driver** that keeps each call as it was sent
  and answers a set result, in a pretend session that keeps events and
  answers approvals: permissions allow or refuse, batches with their steps;
  approvals asked and their answers obeyed; references swapped in while the
  events and the result hold only references; `_verify` added to actions
  only; pictures left out without `screenshots`; each call and result
  recorded; a long result cut in its event; a driver's error passed through;
  an event written through `Emit`, its text scrubbed.
- **`Scrub`, and results through `Call`**: values grouped any way, escaped
  in any form, in parts, overlapping, under two names, among ten thousand;
  IBANs, card numbers and labelled fields found and typed back by their
  reference; numbers left as they are; a reference read as its value, so
  one value always shows as one reference.
- **The tool list**: the driver's `tools/list`, served by the driver's own
  code in the test, against the guard's read and act tools.
- **The agent's own rules, through `Agent().Call`**: apps opened by name
  alone and http and https pages only; keys and text only into a window
  read that is no terminal; a file path only once a person approves it;
  `_outward` on every action but those on the handed step's element or a
  control that moves a form on, and on none of the workflow's own; a
  save or a close off the step asked first and sent without `_outward`; a
  hidden value scrubbed everywhere and never typed; a chat in `ask`
  holding what may send, asking once and sending it again, and in `auto`
  sending it as on the step; a delete refused in both.
- The runner's tests also play workflows through the real guard
  (`internal/runner/guarded_test.go`).

## Weak spots

- **Text shaped like a credential is masked for IBANs, card numbers,
  labelled account fields, web tokens, bearer tokens and keys of known
  shapes.** A password no one sealed, or a key of a shape not listed,
  passes as it is.
- **A picture can show a sealed value.** Only the `screenshots` permission
  keeps pictures on the computer.
- **The guard's tool list must follow the driver's**: a tool added to the
  driver is refused until the guard knows it; a test fails until it does.
- **A number passes in clear**: a sealed value of digits alone that a
  result shows as a number (an id, a count) is not scrubbed there. The
  driver gives the screen's texts as strings, so only a number that
  happens to hold the digits shows them.
- **A reference read as its value meets the text beside it**: where only
  gaps part it from other digits, a part of another value may run across
  them, as it would on the screen (`⟪account_7⟫⟪part of …⟫⟪short⟫` for
  the two shown with a space between).
- **Arguments too big for an event stop the call**, as its `tool_call`
  cannot be written.
- **A value an app changes beyond its gaps** (another case, cut to fewer
  than six letters and digits) is not found, and labels are matched in
  English only.
- **Two object keys that scrub to one reference** become one key, and one
  of their values is lost from the result.
- **The scrubbed error wraps the driver's own**, whose text is not
  scrubbed: a caller that unwraps it and logs the inner error's text could
  log a value.
- **Each value found rebuilds what finds the values held**, so a session
  holding many thousands pays for it once per new value found.
- **The agent's rules know a shell or a terminal by its name, its role
  and its class**: a terminal drawn some other way, or a program that runs
  code under a name not listed, is not known. Its keys still go only to a
  window it read.
- **The clipboard is judged by its keys and its menu items' English
  names**: a page's own Copy button, a menu in another language, and a
  middle click, which pastes the selection on Linux, still copy or paste.
  Nothing empties the clipboard when a handed step ends: the driver has no
  tool to do it.
- **The launcher is known by its app and, for explorer, an English
  title**: a Run box titled in another language, and File Explorer's
  address bar, which runs a command line typed into it, are not known.
  The keys that open them are refused, but a click may still reach them
  (the Start button's menu).
- **An agent's click at a bare point may never finish anything**: the
  driver cannot tell what lies there, so it judges such a click may
  submit, and `_outward` refuses it. An app the agent sees only in
  pictures can be read and filled, not submitted.
- **The handed element is matched by its role and name in its window**,
  as a read gives them, not by the runner's whole target (its row, its
  containers): another element alike in the same window counts as it.
  While no window shows the step's title (a window renamed), an element
  alike in any window of the step's app counts, as the runner then checks
  the step there too: a page that names itself as the step's window, or
  a field alike in another window of a browser while the step's is
  closed, can receive a sealed value the agent types.
- **A workflow's sealed set without a site goes to its step's target
  wherever that is**: a recording names the page's site on a sealed set,
  and the runner then plays it only in the one window on that site. A
  workflow without it (one made before, or by hand, or a step an agent's
  fix added) is found by its window's title and the element's role and
  name, so a page titled as the step's window gets the value. The
  agent's own sealed typing on a handed step is bound by title too.
- **A chat's delete is known by a word**: the element's name, or a
  dialog's title. A trash can with no name, the Delete key in a list, or a
  page's own "Are you sure?" in a browser, which shows the page's title,
  is not known: in `ask` the person still sees the action, in `auto` it
  goes.
- **In `auto` the agent sends and submits with nobody asked**: what holds
  it is its instructions, `expect`, and the rules above.
- **A workflow's save or close is known by the call, not the screen**:
  Ctrl+S or Cmd+S alone, a menu item named Save or Save as,
  `manage_window` close. A Save button, Alt+F4, or a closing window's
  "Save" or "Don't save" is still refused off the step. An approved save
  still needs `expect` under `_verify` "required", so an agent that sends
  none is refused by the driver after the person approved, and is asked
  again when it calls again with `expect`. A chat has neither gap: the
  driver judges what may send, and a person is asked only once it has
  passed the driver's check.
