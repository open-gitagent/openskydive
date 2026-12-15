---
status: proposed
---
# Excel is recorded and played through its own automation

Excel recorded through the screen lost most of what a person did. Values
typed cell to cell with Tab were read from Excel's in-cell editor, which
is gone or holds the next cell's keys by the time the cell is left: eight
of ten values were lost or cut. Inserting a row (Ctrl+Shift+=) was no
step at all, cells were named by address (`A6`), which moves as soon as a
row goes in, and a Save As name was read from the dialog after it closed,
so it named the source workbook. Played, such a draft overwrites a cell.

A person's task in a workbook is said in its own terms: wait until the
workbook has loaded its data, put a row after the one where Invoice is
INV-1005 or at the end, fill its cells by their column's header, save.
So Excel is now recorded and played through Excel's own automation
interface (COM), not through the screen:

- **A step names a workbook, a sheet, a row by a key column's value, and
  columns by their header**, never a cell's address or a row's number:
  `excel: {workbook: lines.xlsx, sheet: Lines, do: insert_row, after:
  {column: Invoice, value: INV-1005}, cells: [{column: Amount, value:
  "${{ row.amount }}"}]}`. What it does is one of `wait_loaded` (until no
  query refreshes and nothing calculates), `insert_row` (after a row, or
  at the end, with its cells), `set_cells` (of the row where a column
  holds a value), `save`, and `save_as` (a path). A value may come from
  the row, as any step's.
- **A recording reads Excel's state, not its screen.** At each point a
  person commits something (Tab, Enter, a press, a shortcut, a save) the
  driver reads the sheet's cells and the workbook's name and path, and
  compares them with the last read: a row more is a row inserted, cells
  that differ are cells set, a new path is a Save As, a workbook become
  saved is a save. Each is named by a key column's value, the first
  column whose value is the row's alone.
- **Each step is checked by reading the cells back**, as a set step reads
  its field back.

## Considered Options

- **The screen, with more rules**: no new interface, but Excel's grid
  shows only what is in view, its editor exists only while a cell is
  edited, and a row's address moves when a row goes in; each rule would
  be a guess about timing.
- **A library that reads and writes the file**: no Excel needed, but the
  person's task is in the open workbook (its data is loaded by Excel from
  a server), and a file written behind Excel's back is overwritten by
  Excel's next save.
- **Office scripts or macros**: Excel's own language, but they run code a
  workflow carries inside the person's Excel, need trust settings changed,
  and do not record a person's work outside them.

## Consequences

- Windows and the desktop Excel only; elsewhere the Excel steps are
  refused with the reason.
- The workbook must be open in the person's Excel; a step finds it by its
  name among Excel's windows.
- Nothing but cells, rows and saves goes through it: no macro is run and
  no formula is written (a value starting with `=` is refused), so a row's
  value cannot become code.
- A Save As puts a file where its path says, so the guard counts it as a
  file action: an agent's is asked of a person, as a file dialog's is; a
  workflow's own step saves as it says.
- What the person did outside a sheet's rows (a format, a chart, a sort, a
  row deleted) is not recorded.
