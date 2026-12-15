// The card that shapes a recording's steps, on the live panel and in the
// review: an if's condition, built from an element the steps acted on or
// from a row's value, and the wraps that put steps already recorded in an
// if or in each row's steps. Also the ticks that pick those steps.

import { useId, useState, type FormEvent } from "react";
import { NeedsToken, type Control, type IfCondition, type RecordingStep } from "./api";
import { conditionText, errorText, stepTarget } from "./ui";

// changing is what a recording's control says when it is asked for while
// another is on its way, and so is not sent.
export const changing = "Another change is on its way: try again once it is done.";

// Picked is the steps the person ticked, from the first to the last,
// numbered from 0 as the recording numbers them; null when none is.
export type Picked = { first: number; last: number } | null;

// pick is the steps picked after the person ticks or unticks step n. A
// tick outside the range stretches it to n; unticking its first step
// drops that one, and unticking any other ends the range just before it.
// So the steps picked always sit next to each other, as a wrap needs.
export function pick(range: Picked, n: number): Picked {
  if (!range) {
    return { first: n, last: n };
  }
  if (n < range.first) {
    return { first: n, last: range.last };
  }
  if (n > range.last) {
    return { first: range.first, last: n };
  }
  if (n === range.first) {
    return n === range.last ? null : { first: n + 1, last: range.last };
  }
  return { first: range.first, last: n - 1 };
}

// pickedSet is every step of a range, by number, for the ticks to show.
export function pickedSet(range: Picked): Set<number> {
  if (!range) {
    return new Set();
  }
  return new Set(Array.from({ length: range.last - range.first + 1 }, (_, i) => range.first + i));
}

// ColumnField is a column of the rows: a choice of the columns when they
// are known, or typed when not, as after the page was loaded again while
// recording.
export function ColumnField({ columns, value, onChange }: { columns: string[]; value: string; onChange: (column: string) => void }) {
  if (columns.length === 0) {
    return <input value={value} onChange={(e) => onChange(e.target.value)} placeholder="The column's name" required />;
  }
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} required>
      <option value="">Choose a column</option>
      {columns.map((c) => (
        <option key={c} value={c}>
          {c}
        </option>
      ))}
    </select>
  );
}

// Condition is an if's condition as the person builds it: on the screen,
// an element by its window, role and name, shown or not shown; or on a
// row, one of its values compared with a value.
interface Condition {
  on: "screen" | "row";
  window: string;
  role: string;
  name: string;
  gone: boolean;
  column: string;
  op: string;
  value: string;
}

// noCondition is a condition not built yet.
const noCondition: Condition = { on: "screen", window: "", role: "", name: "", gone: false, column: "", op: "==", value: "" };

// operators are the comparisons the Console's conditions take, in words.
const operators: [string, string][] = [
  ["==", "is"],
  ["!=", "is not"],
  [">", "is more than"],
  [">=", "is at least"],
  ["<", "is less than"],
  ["<=", "is at most"],
];

// conditionOf is the condition as the Console takes it, or undefined while
// a part it needs is blank. A number goes unquoted, as it is then compared
// as a number: "row.amount > 10000", but "row.status == 'new'".
function conditionOf(c: Condition): IfCondition | undefined {
  if (c.on === "row") {
    const v = c.value.trim();
    if (!c.column.trim() || !v) {
      return undefined;
    }
    const literal = /^-?\d+(\.\d+)?$/.test(v) ? v : v.includes("'") ? `"${v}"` : `'${v}'`;
    return { When: `\${{ row.${c.column.trim()} ${c.op} ${literal} }}` };
  }
  if (!c.window.trim() || !c.name.trim()) {
    return undefined;
  }
  return { Shows: { Window: c.window.trim(), Role: c.role.trim() || undefined, Name: c.name.trim(), Gone: c.gone } };
}

// Seen is an element the recorded steps acted on, as an if names it.
interface Seen {
  window: string;
  role: string;
  name: string;
}

// seenElements are the elements the recorded steps acted on, each once,
// for an if to look for: those with a window and a name, as an if needs.
function seenElements(steps: RecordingStep[]): Seen[] {
  const seen = new Map<string, Seen>();
  for (const s of steps) {
    const t = stepTarget(s.step);
    if (t?.Window && t.Name) {
      seen.set(`${t.Window}\n${t.Role ?? ""}\n${t.Name}`, { window: t.Window, role: t.Role ?? "", name: t.Name });
    }
  }
  return [...seen.values()];
}

// Shape is the card that shapes a recording. While it records (live), it
// also marks what comes next: a note kept as the next step's guide, where
// each row's steps start and end, and an if around the steps to come. The
// steps picked can be put in an if or in each row's steps at any time;
// onControl throws what the Console refused, shown here.
export function Shape({
  live,
  steps,
  columns,
  picked,
  onClear,
  onControl,
}: {
  live: boolean;
  steps: RecordingStep[];
  columns: string[];
  picked: Picked;
  onClear: () => void;
  onControl: (c: Control) => Promise<void>;
}) {
  const [cond, setCond] = useState<Condition>(noCondition);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const noteID = useId();
  const condition = conditionOf(cond);
  // noRows says why each row's steps cannot be marked: with no column,
  // from a rows file or a value bound to one, a row has no values to give.
  const noRows = columns.length === 0 ? "Each row's steps need a row's values: bind a value to a column first (Value)." : "";
  const range = !picked
    ? "Steps already recorded"
    : picked.first === picked.last
      ? `Step ${picked.first + 1}`
      : `Steps ${picked.first + 1} to ${picked.last + 1}`;

  // send sends one control and says whether the Console took it; when it
  // did not, its words show, such as a wrap that cuts another if in two.
  async function send(c: Control): Promise<boolean> {
    setBusy(true);
    setError("");
    try {
      await onControl(c);
      return true;
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  // addNote keeps the note as the next step's guide.
  async function addNote(e: FormEvent) {
    e.preventDefault();
    if (await send({ kind: "note", value: note })) {
      setNote("");
    }
  }

  // wrap puts the steps picked in an if on the condition, or in each row's
  // steps.
  function wrap(kind: "wrap_if" | "wrap_each") {
    if (picked) {
      send({ kind, step: picked.first, last: picked.last, if: kind === "wrap_if" ? condition : undefined });
    }
  }

  return (
    <section className="card">
      <div className="card-head">
        <h2>{live ? "Shape what comes next" : "Shape"}</h2>
      </div>
      {live && (
        <>
          <form className="field" onSubmit={addNote}>
            <label htmlFor={noteID}>A note for the next step</label>
            <div className="actions" style={{ flexWrap: "nowrap" }}>
              <input id={noteID} value={note} onChange={(e) => setNote(e.target.value)} placeholder="Here the person checks the name" required />
              <button type="submit" className="small" disabled={busy}>
                Add note
              </button>
            </div>
          </form>
          <div className="field">
            <span>Each row's steps</span>
            <div className="actions">
              <button className="small quiet" onClick={() => send({ kind: "each_start" })} disabled={busy || !!noRows}>
                Start of each row
              </button>
              <button className="small quiet" onClick={() => send({ kind: "each_end" })} disabled={busy || !!noRows}>
                End of each row
              </button>
            </div>
            {noRows && <span className="faint small">{noRows}</span>}
          </div>
        </>
      )}
      <ConditionFields cond={cond} onChange={setCond} seen={seenElements(steps)} columns={columns} />
      {live && (
        <div className="actions">
          <button className="small" onClick={() => send({ kind: "if_start", if: condition })} disabled={busy || !condition}>
            Start only when
          </button>
          <button className="small quiet" onClick={() => send({ kind: "if_end" })} disabled={busy}>
            End only when
          </button>
          <span className="faint small">The steps between play only when the condition holds.</span>
        </div>
      )}
      <div className="field">
        <span>{range}</span>
        {picked ? (
          <div className="actions">
            <button className="small" onClick={() => wrap("wrap_if")} disabled={busy || !condition}>
              Only when… (wrap)
            </button>
            <button className="small" onClick={() => wrap("wrap_each")} disabled={busy || !!noRows}>
              For each row (wrap)
            </button>
            <button className="link" onClick={onClear}>
              Clear
            </button>
            {noRows && <span className="faint small">{noRows}</span>}
          </div>
        ) : (
          <p className="faint small">
            Tick steps in the list to put them in an if, on the condition above, or in each row's steps.
          </p>
        )}
      </div>
      {error && <p className="notice bad">{error}</p>}
    </section>
  );
}

// ConditionFields builds an if's condition: an element on the screen,
// picked from those the steps acted on or typed, shown or not shown; or a
// row's value compared with a value. Below, the condition in words.
function ConditionFields({
  cond,
  onChange,
  seen,
  columns,
}: {
  cond: Condition;
  onChange: (c: Condition) => void;
  seen: Seen[];
  columns: string[];
}) {
  const at = seen.findIndex((s) => s.window === cond.window && s.role === cond.role && s.name === cond.name);
  const built = conditionOf(cond);

  // set changes some parts of the condition.
  function set(part: Partial<Condition>) {
    onChange({ ...cond, ...part });
  }

  return (
    <div className="form">
      <span className="label">Only when</span>
      <div className="choices" style={{ gridTemplateColumns: "1fr 1fr" }}>
        <label className="choice">
          <span className="check">
            <input type="radio" name="condition-on" checked={cond.on === "screen"} onChange={() => set({ on: "screen" })} />
            An element on the screen
          </span>
        </label>
        <label className="choice">
          <span className="check">
            <input type="radio" name="condition-on" checked={cond.on === "row"} onChange={() => set({ on: "row" })} />
            A row's value
          </span>
        </label>
      </div>
      {cond.on === "screen" ? (
        <>
          {seen.length > 0 && (
            <label className="field">
              <span>Seen in the steps</span>
              <select
                value={at < 0 ? "" : String(at)}
                onChange={(e) => {
                  const s = e.target.value === "" ? undefined : seen[Number(e.target.value)];
                  set(s ? { window: s.window, role: s.role, name: s.name } : { window: "", role: "", name: "" });
                }}
              >
                <option value="">Type it below</option>
                {seen.map((s, i) => (
                  <option key={i} value={i}>
                    {`${s.name}${s.role ? ` (${s.role})` : ""} in ${s.window}`}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label className="field">
            <span>Window</span>
            <input value={cond.window} onChange={(e) => set({ window: e.target.value })} placeholder="Manage Bank Accounts" />
          </label>
          <div className="row" style={{ gridTemplateColumns: "1fr 1fr" }}>
            <label className="field">
              <span>Name</span>
              <input value={cond.name} onChange={(e) => set({ name: e.target.value })} placeholder="No results found" />
            </label>
            <label className="field">
              <span>Role, if known</span>
              <input value={cond.role} onChange={(e) => set({ role: e.target.value })} placeholder="text" />
            </label>
          </div>
          <label className="check">
            <input type="checkbox" checked={cond.gone} onChange={(e) => set({ gone: e.target.checked })} />
            When it is not shown
          </label>
        </>
      ) : (
        <>
          <label className="field">
            <span>Column</span>
            <ColumnField columns={columns} value={cond.column} onChange={(column) => set({ column })} />
          </label>
          <div className="row" style={{ gridTemplateColumns: "1fr 1fr" }}>
            <label className="field">
              <span>Is</span>
              <select value={cond.op} onChange={(e) => set({ op: e.target.value })}>
                {operators.map(([op, words]) => (
                  <option key={op} value={op}>
                    {words}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>Value</span>
              <input value={cond.value} onChange={(e) => set({ value: e.target.value })} placeholder="10000" />
            </label>
          </div>
        </>
      )}
      <p className="faint small">
        {built
          ? conditionText(built)
          : cond.on === "screen"
            ? "Give the window and the element's name."
            : "Choose a column and give a value."}
      </p>
    </div>
  );
}
