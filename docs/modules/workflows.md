# Workflows

A workflow is a recorded business process written as reviewed steps, played
for one row or many. This module reads its file, checks it against the
format's rules, binds a session's values and rows to it, and fills the
expressions in its steps. One package, `internal/workflows`, a core package:
no HTTP, no SQL, and nothing of the driver's code. The Console keeps the
files and their versions; the runner on Comm Head plays them.

```
 Console ── saves the text, versions it ──▶ session payload: workflow {id, version, file}
                                                     │
 Comm Head: runner ── Parse(file) ── w.Bind(values, rows) ──▶ plays steps,
                                         │                    Values.Fill / Values.Holds
                                         └─ Bound.Sealed ──▶ guard
```

## The file

```yaml
name: Add supplier bank accounts
description: Fill the Bank Account form for each supplier and submit it.
system: windows
inputs:
  - {name: company, type: text, default: Acme Ltd}
  - {name: approver_pin, type: sealed}
  - name: accounts
    type: rows
    columns: [supplier, bank, branch, account_number]
    sealed_columns: [account_number]
error_handling:
  on_step_failure: skip
limits: {max_steps: 400, max_minutes: 60}
steps:
  - id: open-finance
    action: Open the finance app.
    open: {app: Finance}
  - id: password
    action: Type the finance app's password.
    set: {window: Sign In, role: textbox, name: Password, value: ⟪finance-password⟫}
  - id: each-account
    action: Add each supplier's bank account.
    for_each:
      rows: accounts
      steps:
        - id: account-number
          action: Type the account number.
          set:
            window: New Bank Account
            role: textbox
            name: Account Number
            value: ${{ row.account_number }}
        - id: submit
          action: Submit the bank account.
          click: {window: New Bank Account, role: button, name: Submit}
          expect:
            - {role: textbox, name: Account Number, value: "${{ row.account_number }}"}
          after:
            - {window: Bank Accounts, role: text, name: Status, value: Saved}
          timeout: 20s
```

`internal/workflows/testdata/bank-account.yaml` is a full example, which
`Example()` gives as text: the Console shows it to the model that
drafts a workflow from a description.

**At the top:**

| Field | Means |
|---|---|
| `name`, `description` | What the workflow does, for people. `name` is required |
| `system` | `windows`, `darwin` or `linux`: the system it was recorded on, and the only one it plays on. Required |
| `inputs` | What a session gives it (below) |
| `error_handling.on_step_failure` | `abort`: a failed step stops the session (the default). `skip`: the row fails and the next one plays |
| `limits.max_steps`, `limits.max_minutes` | Bounds on a session; left out or 0, the runner's own |
| `steps` | At least one |

**Inputs**: each has a `name` and a `type`:

| Type | Is |
|---|---|
| `text` | A value the model may see. With a `default`, the session may leave it out |
| `sealed` | A value given with the session that the model never sees; no default, as it would sit in the file |
| `rows` | The rows a `for_each` plays, with their `columns`, and `sealed_columns`, those whose cells are sealed. At most one rows input |

**A step** has an `id`, an `action` (what it does, in words), an optional
`guide` (a note for whoever takes it), and exactly one of:

| Block | Does |
|---|---|
| `open` | Starts an app by its name (`app`) or launch `path`, with any `urls` |
| `find` | Finds a target, and may `capture` its value under a name |
| `set` | Puts a `value` in a target, `by` `value` (the default, through accessibility), `keys` (typed), `end` (typed at the end of what the field holds, keeping it and its formatting, as text added to a rich-text editor; a line break a new line) or `path` (a whole path in an Open or Save dialog, which the target's window names). A checkbox or a switch takes `checked` or `unchecked`: what it must be once the step is done |
| `click` | Clicks a target, with a `button` (`left`, `right`, `middle`) and a `count` (1 to 3) |
| `press` | Presses `keys`, such as `enter` or `ctrl+s`, in a window, or in an element of it |
| `wait_for` | Waits for a target to show, or with `gone: true`, to be gone |
| `hover` | Points the pointer at a target's element and leaves it there, as a person rests it on a menu or a card to make what is pressed next show |
| `excel` | Acts in a workbook open in Excel through Excel's own automation, not its screen (ADR 0018): below |
| `for_each` | Plays its `steps` once for each row of the rows input it names in `rows`; with `restart: each_row`, each row starts where the first did (the open steps before it play again before every row after the first), as rows that end on another screen than they start on need |
| `if` | Plays `then` when its condition holds, and `else` otherwise: `when`, on the session's values, or `shows`, an element on the screen (with `gone: true`, its absence), looked for up to the step's `timeout` |

and may also have `expect` (checks just before a click or press), `after`
(checks once a click, a press or a set by path has acted), `timeout` (how
long it waits) and, on a find, a set, a click or a press, `retry`
(`{times: 3, every: 2s}`: how many more times, from 1 to 10, it looks for a
target not yet on the screen, and how long apart, at most a minute).

**An excel step** names the `workbook` (its name, as `lines.xlsx`, the
extension may be left out), the `sheet` (the one in front when left out)
and what it does, `do`:

| `do` | Does | Takes |
|---|---|---|
| `wait_loaded` | Waits until the workbook has loaded its data: no query refreshing, nothing calculating; with the step's `timeout` | |
| `insert_row` | Inserts a sheet row after the one `after` names, or at the end when it names none, and sets its `cells` | `after`, `cells` |
| `set_cells` | Sets `cells` of the sheet row `row` names | `row`, `cells` |
| `save` | Saves the workbook where it is | |
| `save_as` | Saves it as `path` | `path` |

A sheet row is named by a key column's value, `{column: Invoice, value:
INV-1005}`, never by its number, and a cell by its column's header,
`{column: Amount, value: "${{ row.amount }}"}`:

```yaml
  - id: add-line
    action: Insert a row after the row's invoice.
    excel:
      workbook: lines.xlsx
      sheet: Lines
      do: insert_row
      after: {column: Invoice, value: "${{ row.after_invoice }}"}
      cells:
        - {column: Invoice, value: "${{ row.invoice }}"}
        - {column: Amount, value: "${{ row.amount }}"}
```

**A target** names what a person sees, never a point: `window` (part of the
window's title) or `app` (part of its app's name), `in` (the containers the
element sits in, outermost first, each by its `role`, `name` or both: the
Results table in the "Search and Select: Bank Name" popup), `role`, `name`,
`row` (the texts the element's row shows, such as a record's key values),
`nth` (one of several matches, from 1) and `id` (the name the app's own
code gives the element, as a web page's HTML id: among several alike by the
rest, the one with it; an id none has, as once a page changed, is left
aside, so it never fails a step on its own; a recording writes it). It may
also give other ways to find the element when those find none or
several, each tried in turn and only when it finds exactly one: `label`
(the words of the label beside it), `placeholder` (the hint it shows while
empty), `text` (its own words) and `near` (the words of the elements
nearest to it). A target with no name and no id is known by the first of
label, placeholder and text it gives. It may name `via`, the element the
person pressed for it, in its window, by its role, name and id as a
target names one (a role or a name is needed): the label of a box or a
radio a styled form hides under it, which a run presses when a click at
the element itself does not turn it. It may name `site`, the site of
the browser page it is in: a scheme, host and port
(`https://pay.example.com`, nothing after the host) or an expression
whose address is on it (`${{ inputs.start_page }}`, so a run given a test
system's address follows it). A recording names it on a set of a sealed
value, and a run plays such a target only in the one window whose page
is on that site (see the runner). A workflow without it plays as before.
**A check** is a target with a `value` it must
show or whether it is `checked`; it may leave out its window and app, which
are then its step's.

**Expressions**, in a target's texts, `open`'s texts, a set's value and a
check's value: `${{ inputs.company }}`, `${{ row.supplier }}` (inside a
`for_each`), `${{ captured.sort_code }}`, quoted texts, numbers, `true`,
`false`, `null`, and the comparisons `==`, `!=`, `<`, `<=`, `>`, `>=`. An if's
`when` is one such expression, with or without `${{ }}`.

**Secrets**: a value may name a secret in the vault directly as `⟪name⟫`; the
session lists the names (`Secrets`), and Comm Head reads them on the computer.

## Rules

Parse refuses a file that breaks any of these, naming each problem with its
place and line:

- The file is read strictly: a field the format does not have (a step that
  names a driver tool among them) or a field given twice is refused. It is
  one YAML document, with no anchors or aliases (`&`, `*`): their copies
  multiply, so a file of a few hundred bytes could take hours to read on
  Comm Head.
- A text is typed as written: a value out of quotes that YAML reads as
  another (`012345`, an octal number, as `5349`; `1.50` as `1.5`; `+44` as
  `44`; `True` as `true`; `0x1F`, `1_000`) is refused at its place, asking
  for quotes; one YAML reads as written (`100`, `08`, `true`, a date) is
  taken. So is a text tagged `!!str`, as the reader does not keep the tag
  (`!!str 012` is read as `10`), and `null` or `~` where a text goes, read
  as nothing; an empty block, as an if's `else:` left empty, is taken. The
  numbers and yes-or-no fields (`max_steps`, `max_minutes`, `count`,
  `nth`, `times`, `gone`, `checked`) are left to the reader. `Marshal`
  writes a workflow so each text reads back as it was: the YAML writer
  leaves `.inf`, `.NaN` and the like out of quotes, and Marshal quotes
  them; a recording's draft and a fix are written with it. A workflow
  saved before a rule refused it no longer starts: the Console answers
  which line of which step to fix, and a trigger on it ends its time and
  its records saying so.
- Names follow one rule, so each can be a reference or a path: an input's
  and a captured value's are lower-case letters, digits and `_`, starting
  with a letter, at most 40; a secret's holds lower-case letters, digits
  and `-`, never `_`, as the vault names its secrets (`⟪ebs-password⟫`);
  a column's at most 30, so a sealed
  cell's reference `⟪column_n⟫` stays within 40. A step's id may also hold
  `-`, at most 64, and is unique in the file.
- Each field holds what the format allows: `on_step_failure` is `abort` or
  `skip`; the limits are not below 0. An input is declared once, with a
  type. Only a text input has a `default`. Only a rows input has `columns`,
  at least one, each named once; its `sealed_columns` are among them, each
  named once. A step's `guide` is at most 1000 characters. `open` names its
  app or path; a set `by` `keys`, `end` or `path` has a value; `press` names its
  keys; `button` and `count` are as in the table above. A `for_each` and an
  if's `then` have steps, and an `if` has one condition, `when` or `shows`,
  whose target names its element. A `row`'s texts are not
  blank, and `nth` counts from 1.
- A step does exactly one thing. An element's target names its window or
  app and the element by its role or name; a window's target (press,
  wait_for, a set by path) needs only the window or app, and an element
  too when it gives a `row`. A check names its element by its role or name.
- An excel step names its workbook and a `do` it knows, and takes only
  the fields that `do` does (a save takes no cells); `set_cells` names its
  row and at least one cell; a key and a cell name their column, a cell's
  column once (case aside); `save_as` names its path. A cell's value is
  never one Excel would read as a formula: one starting with `=`, or with
  `+`, `-` or `@` that is no number (`-5` is a number, `+cmd|...` is not),
  so a value cannot become code in the workbook; the driver keeps the same
  rule for a row's values. A sealed value goes into no excel step.
- No `for_each` inside another, at any depth. A `for_each` names the rows
  input.
- `expect` belongs to a click or press, at most 15 checks: each is a read of
  the screen, and the driver keeps only its last 16 reads. `after` belongs to
  a click, a press or a set by path. `timeout` is at most 10 minutes, and only
  on a `wait_for`, an `if` on the screen, an excel `wait_loaded`, or a
  step with `after`.
- An expression is closed with `}}` and names something: an input that
  exists and is not the rows input; a `row.` column of the rows input,
  inside a `for_each` only; a value some `find` captures. A value a `find`
  inside a `for_each` captures is read only inside that `for_each`: the
  runner gives each row its own copy of the captured values, so after the
  `for_each` the row's are gone and a step reading one would fail as it
  plays. The problem names the step that captures it.
- A set's value is a sealed value alone (`${{ row.account_number }}`,
  `⟪finance-password⟫`) or plain text, never both, since the runner can
  judge a field that holds a sealed value only when it holds that alone.
- A sealed value is never compared: the runner holds only its reference.
- A reference in a step is a secret's: well formed, never a sealed input's
  own (write `${{ inputs.x }}`), and without `_`, which the vault refuses
  (`⟪finance_password⟫` is refused, saying to write `⟪finance-password⟫`).
  So it is never one a sealed cell will have (`⟪account_number_1⟫`), and
  the guard is never given two values for one reference.

## Interface

| Call | Does |
|---|---|
| `Parse(text []byte) (*Workflow, error)` | Reads and checks a file. A file the YAML reader cannot read gives one problem, where reading stopped; one it can is checked in full and every problem is listed, by line |
| `Problems(err error) []Problem` | The problems in Parse's error, also when wrapped; nil for any other error |
| `Problem{Path, ID, Line, Message}` | Where (`steps[1].set.value`, `""` for the file), the step's id, the line (0 when there is nothing to point at), and what is wrong |
| `(*Workflow).Secrets() []string` | The secrets the steps name, each once, sorted |
| `(*Workflow).Bind(values, rows) (*Bound, error)` | Binds a session's values (`map[string]string`) and rows (`[]map[string]string`) |
| `Bound{Inputs, Rows, Sealed}` | The inputs, a default where no value was given; the rows; each sealed value replaced by its reference, the values in `Sealed` (name → value) for the guard alone |
| `Values{Inputs, Row, Captured}.Fill(text) (string, error)` | Puts the values in each `${{ }}` of a step's text |
| `Values{...}.Holds(condition) (bool, error)` | Judges an if's `when` |
| `(*Workflow).Around(id, n) (before, after []Step)` | Up to `n` of the steps that act before step `id`, in play order, and `n` after: what an agent taking that step over reads. A for_each is left out, its steps taken in; so is an if the step is in, of whose steps only the branch holding the step is taken in. An if the step is not in is given as itself, its steps left out, as either branch may have played or may play |
| `RowColumns(steps) []string` | The columns of the row the steps read, those inside their blocks among them, each once in the order first read: a rows input's columns where no rows file named them, as for a recording made from a chat |
| `(*Step).ReadsRow() bool` | Whether one of the step's own texts, or its if's condition, reads a row's value (`${{ row.bank }}`, `row.amount > 0`); the steps inside its blocks are not its own. A recording starts each row's steps at the first such step |
| `Marshal(w) ([]byte, error)` | The workflow as its file's text, each text reading back as it was |
| `ColumnName(cell) string`, `ColumnNames(header) ([]string, error)` | A rows file's header cell as a column's name, as the page names it: lower case, accents dropped (those that decompose, as `é`), each run of other characters than a to z and digits one `_`, none at either end; a name already so is itself. `ColumnNames` refuses a header with a cell whose name the format does not take (none, a digit first, over 30) or two cells giving one name, naming them. A recording's start and a run's rows file both name their header so |
| `HasStep(steps, id) bool` | Whether one of the steps, or a step inside one, has id |
| `(*Workflow).RowsInput() *Input` | The rows input, or nil |

`Workflow` and its parts are plain structs the runner reads; `TypeText`,
`TypeSealed`, `TypeRows` and `ByValue`, `ByKeys`, `ByPath` name the format's
words.

**Bind** refuses a value for an input the workflow does not have, or for the
rows input; an input with no value and no default; rows for a workflow with
no rows input, or none for one with; a row missing a column, or with one the
rows input does not have; a value or a cell, sealed or not, that holds a
reference. The guard puts a sealed value in place of every reference it
holds, so a cell `⟪account_number_2⟫` would type row 2's sealed value, and
`⟪ebs-password⟫` a secret, into whatever field the cell goes in. Its error
names every misfit by its input, or its row and column, and never a value. A
sealed input becomes `⟪name⟫`; a sealed cell `⟪column_n⟫`, n the row's
number from 1, so each row's value has a reference of its own. A blank sealed
value stays blank: there is nothing to hide.

**Fill and Holds** refuse an expression whose value they do not hold, such
as a value a skipped step would have captured, rather than fill it as blank:
a blank window or name would match more than the step meant. Text equals
text; a side that is a number literal compares as numbers (`"25000" ==
25000.0` holds, `"25000" == '25000.0'` does not); an order holds only between
numbers. A text equals `true` or `false` when it says that word, in any case
and spaces aside: `row.active == false` holds for a cell `" FALSE "`. A value
alone holds when it is not blank, not 0 and not false, as a literal or as
text: a row's cells and captured values are always text, so a cell `"0"` or
`" False "` does not hold.

## Decided in the design check

- **YAML is read with `github.com/goccy/go-yaml` v1.19.2**, the module's one
  new dependency. The standard library has no YAML reader. This one refuses a
  field a struct does not have and a key given twice, its errors carry the
  line where reading stopped, and its parser gives the line of every key, so
  each problem points at the line to fix. The old code used the same version.
- **`system` is required.** Apps, window titles and keys differ from one
  system to another (`ctrl+s` against `cmd+s`), so a workflow plays only on
  the system it was recorded on; the Console can match it to a computer's
  health, which names its system the same way.
- **A target's `row` is a list** of the texts the row shows. The old file
  joined several with `" | "`, which split a value holding `" | "` in two.
- **Every step has an id.** Events name the step they are about, and a step
  without one cannot be followed from one version to the next.
- **The input types are `text`, `sealed` and `rows`**, in the glossary's
  words; `sealed_columns` likewise.
- **Name clashes are refused when the file is read**, not when a session
  starts, so the person who wrote the file sees them.
- **Bind is strict**, as Comm Head reads the session: an input or a column
  it does not know is refused, never ignored.
- **The Console keeps the text exactly as saved**, so this package neither
  writes a workflow back nor hashes or versions one.
- **Left for later**, each until the module that needs it: `repeat`,
  approve and validate steps, `checkpoint`,
  `ask_agent` and steps the agent plays (the runner and the agent), a model
  budget, a step's reference files, `sensitive_fields` (the guard), the
  `[n]` date part in expressions, keys held with a click, a `wait_for` on a
  value or capturing one, and an `expect` step of its own. Strict reading
  makes adding one later safe: an older runner refuses a file with a field
  it does not know rather than skip what it asks.
- **No glossary words beyond four, and no ADR**: Input, Target, Reference and
  Secret are added; none of these choices is hard to undo.

## Where the code is

`internal/workflows/`:

| File | Holds |
|---|---|
| `workflow.go` | The package's doc; `Workflow` and its parts; `Parse`, `Secrets`, `ReadsRow`, `RowColumns`, `Around`, `HasStep`, `RowsInput`; `walk`, and each step's blocks and texts |
| `validate.go` | The rules: the top, the inputs and columns, each step, its blocks, checks and timeout, its expressions and references |
| `problems.go` | `Problem`, `Problems`; the line of each problem; a second document, anchors and aliases, and texts YAML reads as another value, each found in the file's outline |
| `bind.go` | `Bound`, `Bind` |
| `expr.go` | `Values`, `Fill`, `Holds`; reading and comparing expressions |
| `references.go` | The name rule; writing and finding `⟪name⟫` |
| `excel.go` | The excel step: `Excel`, `KeyCell`, `Cell`, the `Excel…` words; its texts and its rules |

## Tests

At three seams, through the package's own calls:

- **Parse, from files** in `testdata/`: `bank-account.yaml`, a realistic
  workflow (a for_each over rows with a sealed column, a secret, a find that
  captures by a row of two values, an if, a press, a click with expect and
  after checks, a wait for the form to close), read in full; one small file
  per rule broken, each giving that one problem at its path and line, in one
  table; a file with several problems, all listed in the order of the file;
  `Problems` on a wrapped error and another error. Workflows written in the
  test: a secret named with `-`; captured values read where they have
  one (a capture outside a `for_each` read inside and after it, a row's
  capture read in an `if` of its `for_each`); texts out of quotes, taken
  when read as written and refused, by step and path, when not; the steps
  around one, an if beside it given as itself; which steps read a row.
- **Bind**: defaults, sealed inputs and cells, a blank sealed cell, the
  caller's rows unchanged; every misfit named in one error, never a value;
  a reference in a text or sealed value, or a plain or sealed cell, refused
  by its input or its row and column; rows matched to the rows input.
- **The excel step** (`excel_test.go`): a workbook task read in full (a
  wait, a row after a key, one at the end, cells set, a save as), its
  values reading the row; each of its rules broken once, at its path.
- **Fill and Holds**: values, literals and comparisons put in; conditions
  judged as text and as numbers; a text compared with `true` or `false`; a
  text `0` or `false`, in any case, not holding; a value not held refused.

## Weak spots

- **A field the format gained is refused by an older Comm Head**, whose
  reader refuses fields it does not know: a target's `id`, a step's
  `retry` or `guide`. Update Comm Head before playing a workflow that has
  one. The protocol's version is now 2 (protocol note), so a Console and a
  Comm Head of different versions say the computer needs updating before
  a session is sent.
- **Keys are checked only when a step plays.** Their names live in the
  driver's code, which no other package may import, so a mistyped key is
  refused by the driver, not when the file is read.
- **The YAML reader stops at its first error** and says it in its own words
  ("string was used where sequence is expected"), less plain than the rules'.
- **A captured value read before its `find` is not refused here.** The rules
  check where a value is captured, not in what order, so a step that reads
  `captured.x` before the step that captures it fails as it plays.
- **Only the text `0` is 0 as a condition alone**: a cell `"0.00"` or `"00"`
  holds. Compare it with a number, `row.amount == 0`, to judge it as one.
- **How short a sealed value may be is not checked here.** A value of one or
  two characters would be found everywhere when the guard hides it; the
  guard sets that rule.
- **Numbers with separators are text**: `"1,250.00" > 1000` does not hold.
- **A missing top-level field has no line**: the file has nothing to point at.
