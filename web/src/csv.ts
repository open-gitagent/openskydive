// Reading a rows file, CSV text, as the Console reads it, and the names its
// headers give the columns, so the page finds what the Console would
// refuse before a run or a recording starts.

// Table is a CSV's head, its column names trimmed, and its rows' cells;
// problem says why the Console would refuse the text, "" when it reads.
export interface Table {
  head: string[];
  rows: string[][];
  problem: string;
}

// readCSV reads CSV text as Go's encoding/csv reads it for the Console. A
// cell in double quotes may hold commas, line breaks and "" for a quote. A
// quote in a cell that does not start with one, as `O"Brien`, is refused,
// and so is text after a quoted cell's closing quote. "\r\n" ends a line as
// "\n" does, an empty line is skipped, and every line must have as many
// cells as the first. The head's names are trimmed, as the Console trims
// them.
export function readCSV(text: string): Table {
  const s = text.replace(/\r\n/g, "\n");
  const records: { line: number; cells: string[] }[] = [];
  let line = 1;
  let i = 0;
  while (i < s.length) {
    if (s[i] === "\n") {
      i++;
      line++;
      continue;
    }
    const start = line;
    const cells: string[] = [];
    for (;;) {
      let cell = "";
      if (s[i] === '"') {
        i++;
        for (;;) {
          if (i >= s.length) {
            return refused(`Line ${start}: a quoted cell has no closing quote.`);
          }
          if (s[i] === '"' && s[i + 1] === '"') {
            cell += '"';
            i += 2;
          } else if (s[i] === '"') {
            i++;
            break;
          } else {
            if (s[i] === "\n") {
              line++;
            }
            cell += s[i];
            i++;
          }
        }
        if (i < s.length && s[i] !== "," && s[i] !== "\n") {
          return refused(`Line ${line}: there is text after a quoted cell's closing quote.`);
        }
      } else {
        while (i < s.length && s[i] !== "," && s[i] !== "\n") {
          if (s[i] === '"') {
            return refused(`Line ${line}: a cell holds a quote but does not start with one. Put the cell in quotes and write the quote twice.`);
          }
          cell += s[i];
          i++;
        }
      }
      cells.push(cell);
      if (s[i] !== ",") {
        break;
      }
      i++;
    }
    if (i < s.length) {
      i++; // the "\n" that ends the line
      line++;
    }
    records.push({ line: start, cells });
  }
  const [head, ...rows] = records;
  const ragged = rows.find((r) => r.cells.length !== head.cells.length);
  if (ragged) {
    return refused(`Line ${ragged.line} has ${ragged.cells.length} cells, not ${head.cells.length} as the first line has.`);
  }
  return { head: head ? head.cells.map((h) => h.trim()) : [], rows: rows.map((r) => r.cells), problem: "" };
}

// refused is a table the Console would refuse, and why.
function refused(problem: string): Table {
  return { head: [], rows: [], problem };
}

// columnRule is the workflow format's rule for a column's name: a lower-case
// letter, then lower-case letters, digits and "_", 30 at most.
const columnRule = /^[a-z][a-z0-9_]{0,29}$/;

// columnName is the name a rows file's header gives its column, as the
// Console makes it when a recording starts: lower case, accents dropped,
// each run of other characters one "_", none at either end. "Date of
// Birth" is "date_of_birth", "Café" is "cafe".
export function columnName(header: string): string {
  return header
    .normalize("NFKD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "");
}

// columnsProblem is why the Console would refuse the names headers give:
// a name the format does not take, as one that starts with a digit, or two
// headers that give the same name; "" when every name is good.
export function columnsProblem(headers: string[]): string {
  const seen = new Map<string, string>();
  for (const h of headers) {
    const name = columnName(h);
    if (!columnRule.test(name)) {
      return `The column "${h}" gives the name "${name}": a name starts with a letter and has 30 characters at most.`;
    }
    const other = seen.get(name);
    if (other !== undefined) {
      return `The columns "${other}" and "${h}" both give the name "${name}": rename one of them.`;
    }
    seen.set(name, h);
  }
  return "";
}

// writeCSV is rows as CSV text that readCSV reads back: the columns on the
// first line, then each row's cells in their order, a cell in quotes when
// it holds a comma, a quote or a line break, its quotes written twice.
export function writeCSV(columns: string[], rows: Record<string, string>[]): string {
  const cell = (v: string) => (/[",\r\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v);
  return [columns, ...rows.map((r) => columns.map((c) => r[c] ?? ""))].map((line) => line.map(cell).join(",")).join("\n") + "\n";
}
