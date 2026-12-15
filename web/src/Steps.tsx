// A run's steps as they play: its events folded into parts, row by row,
// each step with what happened inside it, and the pane that shows every
// step of the workflow, numbered and grouped by row, the one playing kept
// in view, each opening on its actions in plain words.

import { useEffect, useRef, useState } from "react";
import { chat, modeOf, type RowResult, type Session, type SessionEvent, type Step } from "./api";
import { actionWords } from "./doing";
import { chatListens, chatWaits, isPaused, pausedBefore, rowLeft } from "./follow";
import { Icon } from "./Icon";
import { clock, outcomeState, outcomeWords, Status, type State } from "./ui";

// Played is one step as it played: its words, when it started and ended,
// how it ended and why, what the screen showed when it failed, whether the
// agent took it over, how it was done when not as named (its step_done's
// words, as "found by its label; put again: Date of Birth"), how many
// steps it sits in, as a step in an if, and what happened inside it, in
// order. A step that holds the rows, such as a for each, plays them below
// as parts of their own.
export interface Played {
  key: string;
  step: string;
  words: string;
  at: string;
  ended: string;
  state: State;
  reason: string;
  seen: string;
  agent: boolean;
  how: string;
  depth: number;
  holdsRows: boolean;
  notes: Note[];
}

// Note is one thing that happened inside a step: why it went to the agent,
// a message, an approval asked or answered, or the tool calls it made.
export type Note = { kind: "handed" | "said" | "told" | "asked" | "answered"; text: string; decision?: string } | { kind: "calls"; calls: Call[] };

// Call is one tool call: the tool, what it was called with, the guard's
// decision and why it refused, what the driver answered ("" before it
// answers), and how many times running the same call was made, as a find
// read again while a page loads.
export interface Call {
  tool: string;
  input?: Record<string, unknown>;
  decision: string;
  why: string;
  result: string;
  times: number;
}

// Part is a stretch of the run: one row's steps, or the steps played
// outside the rows, before or after them. at is its first event's time,
// ended its row_done's; notes are what happened outside any step.
export interface Part {
  key: string;
  row: number;
  at: string;
  ended: string;
  outcome: string;
  reason: string;
  notes: Note[];
  steps: Played[];
}

// stepKey names a step of a row, such as "2/s4": the same step plays once
// for each row.
function stepKey(e: SessionEvent): string {
  return `${e.row ?? 0}/${e.step ?? ""}`;
}

// timeline is a run's events as parts, row by row, each step with what
// happened inside it.
//
// A row's events come together, so a part ends where the row changes. Tool
// calls, their results and approvals name no row or step: they belong to
// the step that started last. A step that was still playing when the rows
// began holds them.
export function timeline(events: SessionEvent[]): Part[] {
  const parts: Part[] = [];
  const steps = new Map<string, Played>();
  let current: Played | undefined;

  // partFor is the part an event of row goes in: the last part when it is
  // that row's, else a new one.
  function partFor(row: number, at: string): Part {
    const last = parts[parts.length - 1];
    if (last && last.row === row) {
      return last;
    }
    if (last && !last.row && row) {
      for (const s of last.steps) {
        if (s.state === "running") {
          s.holdsRows = true;
        }
      }
    }
    const p: Part = { key: row ? `row-${row}` : `part-${parts.length}`, row, at, ended: "", outcome: "", reason: "", notes: [], steps: [] };
    parts.push(p);
    return p;
  }

  // notesOf is where a note goes: its step's notes, or its part's when it
  // belongs to no step.
  function notesOf(step: Played | undefined, row: number, at: string): Note[] {
    return step ? step.notes : partFor(row, at).notes;
  }

  for (const e of events) {
    const row = e.row ?? 0;
    const played = e.step ? steps.get(stepKey(e)) : undefined;
    switch (e.kind) {
      case "step_started": {
        const part = partFor(row, e.at);
        const s: Played = {
          key: stepKey(e),
          step: e.step ?? "",
          words: e.text || e.step || "",
          at: e.at,
          ended: "",
          state: "running",
          reason: "",
          seen: "",
          agent: false,
          how: "",
          depth: part.steps.filter((o) => o.state === "running").length,
          holdsRows: false,
          notes: [],
        };
        steps.set(s.key, s);
        part.steps.push(s);
        current = s;
        break;
      }
      case "step_done":
        if (played) {
          played.state = "done";
          played.ended = e.at;
          played.how = e.text ?? "";
        }
        break;
      case "step_failed":
        if (played) {
          // A step holding the one a person left, as an if, ends so too:
          // left, not failed.
          played.state = e.text === rowLeft ? "idle" : "failed";
          played.ended = e.at;
          played.reason = e.text ?? "";
          played.seen = e.seen ?? "";
        }
        break;
      case "step_handed":
        if (played) {
          played.agent = true;
        }
        notesOf(played, row, e.at).push({ kind: "handed", text: e.text ?? "" });
        break;
      case "message":
        notesOf(played ?? current, row, e.at).push({ kind: "said", text: e.text ?? "" });
        break;
      case "person_message":
        notesOf(current, row, e.at).push({ kind: "told", text: e.text ?? "" });
        break;
      case "approval_asked":
        notesOf(current, row, e.at).push({ kind: "asked", text: e.text ?? "" });
        break;
      case "approval_answered":
        notesOf(current, row, e.at).push({ kind: "answered", text: e.text ?? "", decision: e.decision });
        break;
      case "tool_call": {
        const notes = notesOf(current, row, e.at);
        const call: Call = { tool: e.tool ?? "", input: e.input, decision: e.decision ?? "", why: e.decision === "refuse" ? e.text ?? "" : "", result: "", times: 1 };
        const last = notes[notes.length - 1];
        if (last?.kind === "calls") {
          last.calls.push(call);
        } else {
          notes.push({ kind: "calls", calls: [call] });
        }
        break;
      }
      case "tool_result": {
        // A result answers the latest call of its tool with none yet; a
        // call made again with the same answer counts as one, made twice.
        const notes = current?.notes ?? parts[parts.length - 1]?.notes ?? [];
        const last = notes[notes.length - 1];
        if (last?.kind !== "calls") {
          break;
        }
        const call = [...last.calls].reverse().find((c) => c.tool === e.tool && c.result === "" && !c.why);
        if (!call) {
          break;
        }
        call.result = e.text ?? "";
        const i = last.calls.indexOf(call);
        const prev = last.calls[i - 1];
        if (prev && i === last.calls.length - 1 && prev.tool === call.tool && prev.result === call.result && JSON.stringify(prev.input) === JSON.stringify(call.input)) {
          prev.times++;
          last.calls.pop();
        }
        break;
      }
      case "row_done": {
        const part = parts.find((p) => p.row === row) ?? partFor(row, e.at);
        part.outcome = e.outcome ?? "";
        part.reason = e.text ?? "";
        part.ended = e.at;
        break;
      }
      case "session_ended": {
        // A step a person's stop cut short has no end of its own: it ends
        // with the session, not left playing.
        for (const part of parts) {
          for (const s of part.steps) {
            if (s.state === "running") {
              s.state = "idle";
              s.ended = e.at;
              s.reason = e.outcome === "stopped" ? "stopped before it finished" : (e.text ?? "the run ended before it finished");
            }
          }
        }
        break;
      }
    }
  }
  return parts;
}

// Leaf is one step of the workflow as the steps pane lists it: its id, its
// number, from 1, as the outline numbers the steps that act (0 for an if,
// which holds steps), its words, and how many ifs it sits in.
interface Leaf {
  id: string;
  n: number;
  action: string;
  depth: number;
}

// Plan is a workflow's steps as the steps pane lists them: those before
// its rows, those of each row (null when it has no rows), and those after.
export interface Plan {
  before: Leaf[];
  rows: Leaf[] | null;
  after: Leaf[];
}

// planOf is the plan of a workflow's steps, numbered in order as the
// outline numbers them, or null when its steps are not known.
export function planOf(steps: Step[] | null | undefined): Plan | null {
  if (!steps) {
    return null;
  }
  let n = 0;
  // walk lists steps at depth, the steps inside an if one deeper.
  function walk(list: Step[] | null | undefined, depth: number): Leaf[] {
    return (list ?? []).flatMap((s): Leaf[] => {
      if (s.If || s.ForEach) {
        return [{ id: s.ID, n: 0, action: s.Action, depth }, ...walk(s.If?.Then ?? s.ForEach?.Steps, depth + 1), ...walk(s.If?.Else, depth + 1)];
      }
      return [{ id: s.ID, n: ++n, action: s.Action, depth }];
    });
  }
  const at = steps.findIndex((s) => s.ForEach);
  if (at < 0) {
    return { before: walk(steps, 0), rows: null, after: [] };
  }
  const before = walk(steps.slice(0, at), 0);
  const rows = walk(steps[at].ForEach?.Steps, 0);
  return { before, rows, after: walk(steps.slice(at + 1), 0) };
}

// Shown is one step as the pane lists it: its number (0 for none), its
// words, how many ifs it sits in, and how it played, if it has.
export interface Shown {
  key: string;
  n: number;
  words: string;
  depth: number;
  played?: Played;
}

// ShownPart is one stretch of the pane: its row (0 outside the rows), its
// title, how it played, if it has, and its steps.
export interface ShownPart {
  key: string;
  row: number;
  title: string;
  part?: Part;
  steps: Shown[];
}

// merged is leaves, each with how it played in part, then any step part
// played that leaves do not hold, as of an earlier draft; part's steps as
// they played when the plan is not known. A step that holds the rows is
// left out: its rows are parts of their own.
function merged(leaves: Leaf[] | null, part: Part | undefined, row: number): Shown[] {
  const played = (part?.steps ?? []).filter((s) => !s.holdsRows);
  if (!leaves) {
    return played.map((p) => ({ key: p.key, n: 0, words: p.words, depth: p.depth, played: p }));
  }
  const used = new Set<string>();
  const shown = leaves.map((l): Shown => {
    const p = played.find((s) => s.step === l.id && !used.has(s.key));
    if (p) {
      used.add(p.key);
    }
    return { key: p?.key ?? `${row}/${l.id}`, n: l.n, words: p?.words || l.action, depth: l.depth, played: p };
  });
  return [...shown, ...played.filter((p) => !used.has(p.key)).map((p) => ({ key: p.key, n: 0, words: p.words, depth: p.depth, played: p }))];
}

// shownParts are a run's parts as the pane lists them: with its plan, the
// steps before the rows, each row's steps, those still to play among
// them, and the steps after; a stretch the run played between two rows,
// to bring the app back to where a row starts, as it played. Without a
// plan, the parts as they played.
export function shownParts(plan: Plan | null, parts: Part[], rowsTotal: number): ShownPart[] {
  if (!plan || !plan.rows) {
    if (parts.length <= 1) {
      return [{ key: "steps", row: 0, title: "Steps", part: parts[0], steps: merged(plan?.before ?? null, parts[0], 0) }];
    }
    return parts.map((p, i) => ({ key: p.key, row: p.row, title: p.row ? `Row ${p.row}` : i === 0 ? "Steps" : "Then", part: p, steps: merged(null, p, p.row) }));
  }
  const rowAt = parts.map((p) => p.row > 0);
  const firstRow = rowAt.indexOf(true);
  const lastRow = rowAt.lastIndexOf(true);
  const before = firstRow < 0 ? parts.find((p) => !p.row) : firstRow > 0 ? parts[0] : undefined;
  const after = lastRow >= 0 ? parts.slice(lastRow + 1).find((p) => !p.row) : undefined;
  const rows = Math.max(rowsTotal, 0, ...parts.map((p) => p.row));
  const out: ShownPart[] = [];
  if (plan.before.length > 0 || before) {
    out.push({ key: "before", row: 0, title: "Before the rows", part: before, steps: merged(plan.before, before, 0) });
  }
  for (let r = 1; r <= rows; r++) {
    const at = parts.findIndex((p) => p.row === r);
    const back = at > firstRow && at > 0 && !parts[at - 1].row ? parts[at - 1] : undefined;
    if (back && back.steps.length > 0) {
      out.push({ key: back.key, row: 0, title: "Back to where a row starts", part: back, steps: merged(null, back, 0) });
    }
    out.push({ key: `row-${r}`, row: r, title: `Row ${r}`, part: at >= 0 ? parts[at] : undefined, steps: merged(plan.rows, at >= 0 ? parts[at] : undefined, r) });
  }
  if (plan.after.length > 0 || after) {
    out.push({ key: "after", row: 0, title: "After the rows", part: after, steps: merged(plan.after, after, 0) });
  }
  return out;
}

// nowStep is the step playing now: the innermost started that has not
// ended, in the last stretch that played one, with its stretch; null for
// none.
export function nowStep(shown: ShownPart[]): { part: ShownPart; step: Shown } | null {
  for (let i = shown.length - 1; i >= 0; i--) {
    const running = shown[i].steps.filter((s) => s.played?.state === "running");
    const step = running.filter((s) => s.n > 0).at(-1) ?? running.at(-1);
    if (step) {
      return { part: shown[i], step };
    }
  }
  return null;
}

// Caption is the line under a run's screen: what is happening, and its
// tone: ok while it plays or once done, warn while a person is awaited,
// bad once it failed, muted otherwise.
export interface Caption {
  text: string;
  tone: "ok" | "bad" | "warn" | "muted";
}

// captionOf says what is happening in a run now: how it ended; a person
// asked for (waiting, the question, "" for none); paused before a step; the
// row and step playing, as "Row 2 of 3 · step 9: Put the row's dob in Date
// of Birth"; between two steps, that it plays; in a chat, whether the agent
// works or waits for the next task, as a chat has no steps; or that it is
// starting.
export function captionOf(session: Session, shown: ShownPart[], events: SessionEvent[], waiting: string): Caption {
  if (session.ended_at) {
    const state = outcomeState(session.outcome);
    const words = outcomeWords(session.outcome);
    return { text: session.reason ? `${words}: ${session.reason}` : words, tone: state === "done" ? "ok" : state === "failed" ? "bad" : "muted" };
  }
  if (waiting) {
    return { text: `Waiting for a person: ${waiting}`, tone: "warn" };
  }
  if (isPaused(events)) {
    const id = pausedBefore(events);
    const s = shown.flatMap((p) => p.steps).find((x) => x.key.endsWith(`/${id}`));
    return { text: s ? `Paused before ${s.n ? `step ${s.n}: ` : ""}${s.words}` : "Paused before its next step", tone: "warn" };
  }
  const now = nowStep(shown);
  if (!now && modeOf(session) === chat) {
    if (!chatListens(events)) {
      return { text: "Starting the agent…", tone: "muted" };
    }
    return chatWaits(events) ? { text: "The agent waits for the next task", tone: "muted" } : { text: "The agent is working", tone: "ok" };
  }
  if (!now) {
    return events.some((e) => e.kind === "step_started") ? { text: "Playing", tone: "ok" } : { text: "Starting…", tone: "muted" };
  }
  const row = now.part.row ? `Row ${now.part.row} of ${session.rows_total} · ` : "";
  const step = now.step.n ? `step ${now.step.n}: ` : "";
  return { text: `${row}${step}${now.step.words}`, tone: "ok" };
}

// partStatus is a stretch's state and its words: its row's outcome;
// playing while the run plays it; not played, or waiting, for a row the run
// has not reached; otherwise failed when one of its own steps failed, else
// done. A row the run left without its row_done, as when Comm Head itself
// stopped, is not finished.
function partStatus(p: ShownPart, session: Session): [State, string] {
  const part = p.part;
  if (part?.outcome) {
    return [outcomeState(part.outcome), outcomeWords(part.outcome)];
  }
  if (!part) {
    return ["idle", session.ended_at ? "Not played" : "Waiting"];
  }
  if (!session.ended_at && part.steps.some((s) => s.state === "running")) {
    return ["running", "Playing"];
  }
  if (p.row) {
    return ["idle", session.ended_at ? "Not finished" : "Waiting"];
  }
  return part.steps.some((s) => s.state === "failed" && !s.holdsRows) ? ["failed", "Failed"] : ["done", "Done"];
}

// rowWords is a row's values in words, such as "Acme · 1200 · ••••", as
// the Console gives them, a sealed column's as "••••", and how the row
// ended beyond its outcome: the step it stopped at, by its number in
// numbers, and why, and the fields put again.
function rowWords(session: Session, row: number, numbers: Map<string, number>, columns: string[]): { cells: string; result: string } {
  const values = session.rows?.[row - 1] ?? {};
  const cells = inOrder(Object.keys(values), columns)
    .map((c) => values[c])
    .filter(Boolean)
    .join(" · ");
  const r: RowResult | undefined = session.row_results?.find((x) => x.row === row);
  if (!r) {
    return { cells, result: session.row_outcomes?.find((x) => x.row === row)?.text ?? "" };
  }
  const at = r.step ? `at step ${numbers.get(r.step) || r.step}` : "";
  const why = r.outcome !== "done" ? [at, r.reason].filter(Boolean).join(": ") : "";
  const put = (r.repaired ?? []).length > 0 ? `put again: ${(r.repaired ?? []).join(", ")}` : "";
  return { cells, result: [why, put].filter(Boolean).join(" · ") };
}

// StepsPane is every step of the run's workflow, numbered and grouped by
// row: each row's values and how it ended on its head, each step's state,
// the one playing marked and kept in view until the person scrolls away,
// then a button back to it. With few stretches every one is open; else
// the one playing and those that failed are, and any opens or folds on its
// head.
export function StepsPane({ shown, session, columns }: { shown: ShownPart[]; session: Session; columns: string[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [following, setFollowing] = useState(true);
  const [opened, setOpened] = useState<Map<string, boolean>>(new Map());
  const now = nowStep(shown);
  const nowKey = session.ended_at ? "" : now?.step.key ?? "";
  const numbers = new Map(shown.flatMap((p) => p.steps).map((s) => [s.key.slice(s.key.indexOf("/") + 1), s.n]));

  // The step playing is kept in view while the person follows the run.
  useEffect(() => {
    if (following && nowKey) {
      box.current?.querySelector(".run-step.now")?.scrollIntoView({ block: "nearest" });
    }
  }, [nowKey, following]);

  if (shown.every((p) => p.steps.length === 0)) {
    return <p className="quiet run-scroll">{session.ended_at ? "No steps were played." : "Waiting for the first step…"}</p>;
  }
  return (
    <div className="run-follow">
      <div className="run-scroll" ref={box} onWheel={() => setFollowing(false)} onTouchMove={() => setFollowing(false)}>
        <ol className="run-parts">
          {shown.map((p) => {
            const [state, words] = partStatus(p, session);
            const open = opened.get(p.key) ?? (shown.length <= 3 || state === "running" || state === "failed" || p.key === now?.part.key);
            const row = p.row ? rowWords(session, p.row, numbers, columns) : { cells: "", result: "" };
            return (
              <li key={p.key} className={`run-part${state === "running" ? " live" : ""}`}>
                <button className="run-part-head" aria-expanded={open} onClick={() => setOpened((m) => new Map(m).set(p.key, !open))}>
                  <Icon name="unfold" />
                  <span className="label">{p.title}</span>
                  <span className="run-part-cells">
                    {row.cells && <span>{row.cells}</span>}
                    {row.result && <span className={state === "failed" ? "problem small" : "quiet small"}>{row.result}</span>}
                  </span>
                  <Status state={state}>{words}</Status>
                </button>
                {open && (
                  <div className="run-part-body">
                    {p.part?.notes.map((n, i) => (
                      <NoteLine key={i} note={n} />
                    ))}
                    <ol className="run-steps">
                      {p.steps.map((s) => (
                        <StepLine key={s.key} step={s} now={s.key === nowKey} />
                      ))}
                    </ol>
                  </div>
                )}
              </li>
            );
          })}
        </ol>
      </div>
      {!following && nowKey && (
        <button className="small run-jump" onClick={() => setFollowing(true)}>
          Back to the step playing
        </button>
      )}
    </div>
  );
}

// stepWords are what a step's mark says to a screen reader, by its state.
const stepWords: Record<State, string> = { running: "Playing", done: "Done", failed: "Failed", idle: "Not played" };

// StepLine is one step: its number, its mark, its words, Agent when the
// agent took it over, how it was done when not as named, its time, and,
// open, its actions in plain words, the raw calls a click further. The
// agent's words show at the step whether it is open or not, and so does
// why it failed. The step playing, and one the agent took over, open by
// themselves.
function StepLine({ step, now }: { step: Shown; now: boolean }) {
  const p = step.played;
  const [open, setOpen] = useState<boolean | null>(null);
  const [raw, setRaw] = useState(false);
  const calls = (p?.notes ?? []).flatMap((n) => (n.kind === "calls" ? n.calls : []));
  const shown = open ?? (now || !!p?.agent);
  const indent = step.depth ? { paddingLeft: step.depth * 20 } : undefined;
  const state: State = p?.state ?? "idle";
  const mark = p ? stepWords[state] : "Not played yet";
  return (
    <li className={`run-step${now ? " now" : ""}${p ? "" : " pending"}`} style={indent}>
      <div className="run-step-line">
        <span className="run-step-n faint">{step.n ? String(step.n).padStart(2, "0") : ""}</span>
        <span className="run-mark">
          <span className={`status ${state}`} role="img" aria-label={mark} title={mark} />
        </span>
        <span className="run-step-words">
          {step.words}
          {p?.agent && (
            <>
              {" "}
              <span className="tag agent">Agent</span>
            </>
          )}
          {p?.how && <span className="quiet small run-step-how">{p.how}</span>}
        </span>
        <span className="run-step-when">
          {p && <time dateTime={p.ended || p.at}>{clock(p.ended || p.at)}</time>}
          {calls.length > 0 && (
            <button type="button" className="link small" aria-expanded={shown} onClick={() => setOpen(!shown)}>
              {shown ? "Hide" : `${calls.length} ${calls.length === 1 ? "action" : "actions"}`}
            </button>
          )}
        </span>
      </div>
      {(p?.notes ?? []).map((n, i) => (n.kind === "calls" ? null : <NoteLine key={i} note={n} />))}
      {shown && calls.length > 0 && (
        <div className="run-actions">
          <ol className="plain small">
            {calls.map((c, i) => (
              <li key={i} className={c.decision === "refuse" || c.result.startsWith("failed: ") ? "problem" : undefined}>
                {actionWords(c.tool, c.input, c.result, c.why)}
                {c.times > 1 && <span className="faint"> ×{c.times}</span>}
              </li>
            ))}
          </ol>
          <button type="button" className="link small" onClick={() => setRaw(!raw)}>
            {raw ? "Hide the calls" : "Show the calls"}
          </button>
          {raw && (
            <pre className="run-raw">
              {calls.map((c) => `${c.tool} ${JSON.stringify(c.input ?? {})}${c.why ? `\n  refused: ${c.why}` : ""}${c.result ? `\n  → ${c.result}` : ""}`).join("\n\n")}
            </pre>
          )}
        </div>
      )}
      {p?.state === "failed" && p.reason && <p className="run-note problem">{p.reason}</p>}
      {p?.state === "failed" && p.seen && (
        <details className="run-note run-seen">
          <summary>What the screen showed</summary>
          <pre>{p.seen}</pre>
        </details>
      )}
    </li>
  );
}

// NoteLine is one thing that happened inside a step but its calls, which
// the step lists in words: the agent's reason to take it, its words, a
// person's, or an approval.
function NoteLine({ note }: { note: Note }) {
  switch (note.kind) {
    case "calls":
      return null;
    case "handed":
      return <p className="run-note">Handed to the agent: {note.text}</p>;
    case "said":
      return <p className="run-note run-said">{note.text}</p>;
    case "told":
      return <p className="run-note">A person told the agent: {note.text}</p>;
    case "asked":
      return <p className="run-note">A person is asked: {note.text}</p>;
    case "answered":
      return (
        <p className={note.decision === "approve" ? "run-note" : "run-note problem"}>
          {note.decision === "approve" ? "A person approved" : "A person refused"}
          {note.text && `: ${note.text}`}
        </p>
      );
  }
}

// inOrder is keys in the order of columns, the workflow's own, any key it
// does not name after them, as found.
export function inOrder(keys: string[], columns: string[]): string[] {
  const known = columns.filter((c) => keys.includes(c));
  return [...known, ...keys.filter((k) => !known.includes(k))];
}
