// Trying a recording's draft before it is saved: the rows to play, how it
// plays, the trial's progress and result on the review screen, the trials
// made before, and what Save says of them.

import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import {
  agentStepsIn,
  asRecorded,
  acceptTrialFix,
  getRecording,
  listAgents,
  listComputers,
  steerSession,
  stopSession,
  tryRecording,
  type Agent,
  type Computer,
  type Recording,
  type Session,
  type SessionEvent,
  type Step,
  type RowResult,
  type Trial,
  type TrialFix,
  type TryRecording,
} from "./api";
import { actionsOf, isPaused, pausedBefore, rowLeft, useRun } from "./follow";
import { columnName, columnsProblem, readCSV, writeCSV } from "./csv";
import { sealedOf, type Typed } from "./Sample";
import { RowBar } from "./Sessions";
import { FileProblem, harnessOn, inUseWords, outcomeState, outcomeWords, Status, Tabs, useAction, when, whyNoAgent } from "./ui";

// Failed is why a step failed in a trial, and in which rows, from 1; row 0
// is a step outside the rows.
export interface Failed {
  reason: string;
  rows: number[];
}

// failedSteps are the steps that failed in a trial, by id, from its events.
// A step a person left is not one.
function failedSteps(events: SessionEvent[]): Map<string, Failed> {
  const failed = new Map<string, Failed>();
  for (const e of events) {
    if (e.kind !== "step_failed" || !e.step || e.text === rowLeft) {
      continue;
    }
    const f = failed.get(e.step) ?? { reason: e.text ?? "", rows: [] };
    f.rows.push(e.row ?? 0);
    failed.set(e.step, f);
  }
  return failed;
}

// allDone is whether trial t ended with every row done.
function allDone(t: Trial): boolean {
  return t.outcome === "done" && t.rows_failed === 0 && t.rows_waiting === 0;
}

// triedWords is what Save says of the recording's trials: not tried yet,
// tried with every row done, or why its newest trial does not stand for
// the draft as it is. fileChanged is whether the person changed the file
// on this screen, which no trial plays.
export function triedWords(recording: Recording, fileChanged: boolean): { words: string; good: boolean } {
  const newest = (recording.trials ?? [])[0];
  if (!newest) {
    return { words: "Not tried yet.", good: false };
  }
  if (!newest.ended_at) {
    return { words: "A trial is playing now.", good: false };
  }
  if (recording.tried) {
    return fileChanged
      ? { words: "Tried with every row done, but you changed the file since: your changes were not tried.", good: false }
      : { words: "Tried: every row done.", good: true };
  }
  if (allDone(newest) || newest.tried_version < (recording.draft_version ?? 0)) {
    return { words: "The draft changed since the last trial.", good: false };
  }
  return { words: "The last trial did not end with every row done.", good: false };
}

// Tried is the trial a review screen shows: the session that plays it,
// null before it is read or when there is none, its events, the steps
// that failed in it, why it could not be followed, and start, which
// starts a new one and throws what the Console refused.
export interface Tried {
  session: Session | null;
  events: SessionEvent[];
  failed: Map<string, Failed>;
  error: string;
  start: (t: TryRecording) => Promise<void>;
}

// useTrial follows the recording's newest trial, the one started here or
// else the newest it had, so a page loaded again still shows how it went.
// onChange gets the recording read again as a trial starts and as it ends,
// for its trials and whether it counts as tried.
export function useTrial(recording: Recording, onChange: (r: Recording) => void): Tried {
  const trials = recording.trials ?? [];
  const [started, setStarted] = useState("");
  const [error, setError] = useState("");
  const current = started || trials[0]?.session || "";
  const { session, events } = useRun(current, setError);
  const ended = session?.ended_at ?? "";
  // stale is whether the recording as read still shows the trial playing,
  // or not at all, though it has ended.
  const stale = ended !== "" && !trials.find((t) => t.session === current)?.ended_at;

  useEffect(() => {
    if (stale) {
      getRecording(recording.id).then(onChange, () => {});
    }
  }, [stale, recording.id]);

  // start starts a trial and follows it.
  async function start(t: TryRecording) {
    const s = await tryRecording(recording.id, t);
    setStarted(s.id);
    getRecording(recording.id).then(onChange, () => {});
  }

  return { session, events, failed: failedSteps(events), error, start };
}

// TryCard is "Try it": the form that starts a trial of the recording's
// draft, the trial's progress while it plays and how it ended, and the
// trials made before. A recording with no draft has nothing to try.
// fileChanged is whether the person changed the file on this screen: a
// trial plays the draft's steps, not those changes. named gives a step's
// words by its id. onRemake runs a change that makes the draft again, as
// taking what a trial's agent did, and throws what the Console refused.
export function TryCard({
  recording,
  typed,
  tried,
  fileChanged,
  named,
  onRemake,
}: {
  recording: Recording;
  typed: Typed;
  tried: Tried;
  fileChanged: boolean;
  named: (id: string) => string;
  onRemake: (change: () => Promise<Recording>) => Promise<boolean>;
}) {
  const playing = !!tried.session && !tried.session.ended_at;
  const newest = (recording.trials ?? [])[0];
  // again is an earlier trial whose rows and way of playing the form takes
  // up, after a person's Try again with these rows; null for the row
  // typed while recording. Its number makes the form start afresh.
  const [again, setAgain] = useState<{ n: number; trial: Trial } | null>(null);
  const form = useRef<HTMLDivElement>(null);

  // tryAgain fills the form from trial t and brings it into view.
  function tryAgain(t: Trial) {
    setAgain((a) => ({ n: (a?.n ?? 0) + 1, trial: t }));
    form.current?.scrollIntoView({ behavior: "smooth", block: "start" });
  }
  // changedSince is whether the draft changed after the newest trial
  // ended, as by a fix taken from it: that trial no longer speaks for it.
  const changedSince = !!newest?.ended_at && newest.tried_version < (recording.draft_version ?? 0);
  return (
    <section className="card try-card">
      <div className="card-head">
        <h2>Try it</h2>
      </div>
      {!recording.draft ? (
        <p className="quiet small">A trial plays the draft: fix what stops the draft from being made first.</p>
      ) : (
        <>
          <p className="quiet small">
            Play the draft on the recording's computer before you save it, on rows you give. A step that fails is marked in the
            steps, where you can change it and try again.
          </p>
          {(recording.written ?? []).length > 0 && !recording.tried && (
            <p className="notice">
              <strong>The agent changed the draft: try it with two rows.</strong> Its changes are proven from what you recorded, and
              a second row with other values shows whether they hold for every row.
            </p>
          )}
          {changedSince && (
            <p className="notice">
              <strong>The draft changed since the last trial: try it again.</strong>
            </p>
          )}
          {tried.session && <Progress session={tried.session} events={tried.events} steps={recording.workflow?.Steps} failed={tried.failed.size} />}
          {tried.error && <p className="notice bad">{tried.error}</p>}
          <div hidden={playing} ref={form}>
            <TryForm
              key={again?.n ?? 0}
              recording={recording}
              typed={typed}
              from={again?.trial}
              fileChanged={fileChanged}
              again={!!tried.session}
              playing={playing}
              onStart={tried.start}
            />
          </div>
        </>
      )}
      <Earlier recording={recording} named={named} onRemake={onRemake} onTryAgain={recording.draft ? tryAgain : undefined} />
    </section>
  );
}

// Progress is a trial as it plays and once it has ended: its state, how
// far its rows are, the step playing or the one it paused before, Resume
// and Stop while it plays, why it ended, and a link to its run page, where
// it is steered and its questions are answered.
function Progress({ session, events, steps, failed }: { session: Session; events: SessionEvent[]; steps: Step[] | null | undefined; failed: number }) {
  const { busy, error, act } = useAction();
  const running = !session.ended_at;
  const paused = running && isPaused(events);
  const words = actionsOf(steps);
  const last = events.filter((e) => e.kind === "step_started").at(-1);
  const before = pausedBefore(events);
  let now: ReactNode = "Starting…";
  if (paused) {
    now = `Paused before: ${words.get(before) ?? (before || "its next step")}`;
  } else if (last) {
    now = `${last.row ? `Row ${last.row} · ` : ""}${last.text || words.get(last.step ?? "") || last.step}`;
  }
  return (
    <div className="trial-now" aria-live="polite">
      <div className="actions">
        <Status state={outcomeState(session.outcome)}>{running ? (paused ? "Paused" : "Playing") : outcomeWords(session.outcome)}</Status>
        {session.rows_total > 0 && <RowBar run={session} />}
      </div>
      {running && <p className="small">{now}</p>}
      {!running && session.reason && <p className={session.outcome === "done" ? "notice good" : "notice bad"}>{session.reason}</p>}
      {!running && failed > 0 && (
        <p className="small">
          {failed === 1 ? "The step that failed is" : `The ${failed} steps that failed are`} marked in the steps, each with why.
        </p>
      )}
      {!running && session.rows_waiting > 0 && (
        <p className="small">
          {session.rows_waiting === 1 ? "A row waits" : `${session.rows_waiting} rows wait`} for a person: the agent asked what to do
          there.
        </p>
      )}
      <div className="actions">
        {paused && (
          <button type="button" className="small" onClick={() => act("resume", () => steerSession(session.id, { action: "resume" }))} disabled={busy !== ""}>
            Resume
          </button>
        )}
        {running && (
          <button type="button" className="small quiet danger" onClick={() => act("stop", () => stopSession(session.id))} disabled={busy !== ""}>
            {busy === "stop" ? "Stopping…" : "Stop the trial"}
          </button>
        )}
        <a className="small" href={`#/runs/${encodeURIComponent(session.id)}`}>
          {running ? "Open its run page, to steer it or answer what it asks" : "Open its run page, for each step as it played"}
        </a>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </div>
  );
}

// rowsInputOf is the draft's rows input's columns and those of them that
// are sealed, or the recording's own when the draft names none.
function rowsInputOf(recording: Recording, typed: Typed): { columns: string[]; sealed: string[] } {
  const input = recording.workflow?.Inputs?.find((i) => i.Type === "rows");
  return input ? { columns: input.Columns ?? [], sealed: input.SealedColumns ?? [] } : { columns: typed.columns, sealed: typed.sealed };
}

// leafSteps are the steps that act, those inside a for each or an if too,
// in order: the ones a trial can pause before.
function leafSteps(steps: Step[] | null | undefined): Step[] {
  return (steps ?? []).flatMap((s) => (s.ForEach || s.If ? [...leafSteps(s.ForEach?.Steps), ...leafSteps(s.If?.Then), ...leafSteps(s.If?.Else)] : [s]));
}

// TryForm is the form that starts a trial: the rows to play, the first
// filled with the sample row's values, a sealed cell left for the person
// to type; as recorded or with an agent stepping in; a step to pause
// before; and the warning that a trial really does the task. again says a
// trial was made before, for the button's words. It stays, out of sight,
// while a trial plays (playing), so the rows given are there to try again.
function TryForm({
  recording,
  typed,
  from,
  fileChanged,
  again,
  playing,
  onStart,
}: {
  recording: Recording;
  typed: Typed;
  from?: Trial;
  fileChanged: boolean;
  again: boolean;
  playing: boolean;
  onStart: (t: TryRecording) => Promise<void>;
}) {
  const { columns, sealed } = rowsInputOf(recording, typed);
  // Row 1 starts as the row typed while recording, its sealed cells too
  // when this tab started the recording and so still holds them; or, to
  // try again as before, the rows of trial from, each sealed cell, which
  // the Console shows as ••••, left empty to type.
  const [rows, setRows] = useState<Record<string, string>[]>(() =>
    from?.rows && from.rows.length > 0
      ? from.rows.map((r) => Object.fromEntries(Object.entries(r).map(([c, v]) => [c, sealed.includes(c) || v === "••••" ? "" : v])))
      : [{ ...typed.sample, ...sealedOf.get(recording.id) }],
  );
  // how is how the rows are given: cell by cell, or pasted as CSV text.
  const [how, setHow] = useState<"table" | "paste">("table");
  const [pasted, setPasted] = useState("");
  const read = how === "paste" ? pastedRows(pasted, columns) : { rows, problem: "" };
  const [mode, setMode] = useState<TryRecording["mode"]>(from?.mode ?? asRecorded);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [agent, setAgent] = useState(from?.agent ?? "");
  const [computer, setComputer] = useState<Computer | undefined>(undefined);
  const [pauseAt, setPauseAt] = useState("");
  const { busy, error, setError, act } = useAction();
  const steps = leafSteps(recording.workflow?.Steps);
  const noAgent = whyNoAgent(computer, agents);

  // The recording's computer says whether it is free and whether an agent
  // can step in there, read again as a trial starts and ends; the agents
  // are those to choose from.
  useEffect(() => {
    listComputers().then((cs) => setComputer(cs.find((c) => c.id === recording.computer)), () => {});
    listAgents().then(
      (as) => {
        setAgents(as);
        setAgent((a) => a || (as.find((x) => x.harness !== "own") ?? as[0])?.id || "");
      },
      () => {},
    );
  }, [recording.computer, playing]);

  // cell sets row i's cell of column c.
  function cell(i: number, c: string, value: string) {
    setRows(rows.map((r, j) => (j === i ? { ...r, [c]: value } : r)));
  }

  // choose switches between the table and pasting, carrying the rows
  // over where they can be: the table's become CSV text, its sealed cells
  // left out, as pasted text is shown as it is; rows pasted without a
  // problem become the table's.
  function choose(next: "table" | "paste") {
    if (next === "paste" && how === "table") {
      const plain = rows.map((r) => Object.fromEntries(columns.filter((c) => !sealed.includes(c)).map((c) => [c, r[c] ?? ""])));
      setPasted(writeCSV(columns, plain));
    }
    if (next === "table" && how === "paste" && pasted.trim() !== "" && read.problem === "") {
      setRows(read.rows);
    }
    setHow(next);
  }

  // start starts the trial with the rows as given, each cut to the
  // draft's columns: the table's as rows, pasted text as rows_csv, which
  // the Console reads as a run's. An empty row, the first one cleared
  // included, and a sealed cell left empty, are refused here: a sealed one
  // would play as nothing typed, as the Console never fills a secret. The
  // empty row is checked first, so it is named as empty rather than as a
  // secret left out.
  function start(e: FormEvent) {
    e.preventDefault();
    if (read.problem) {
      setError(read.problem);
      return;
    }
    const sent = read.rows.map((r) => Object.fromEntries(columns.map((c) => [c, r[c] ?? ""])));
    const empty = columns.length > 0 ? sent.findIndex((r) => Object.values(r).every((v) => v === "")) : -1;
    if (empty >= 0) {
      setError(`Row ${empty + 1} is empty: give its values, or remove it.`);
      return;
    }
    const secret = missingSecret(sent, sealed);
    if (secret) {
      setError(secret);
      return;
    }
    act("start", () =>
      onStart({
        rows: columns.length > 0 && how === "table" ? sent : undefined,
        rows_csv: columns.length > 0 && how === "paste" ? pasted : undefined,
        mode,
        agent: mode === agentStepsIn ? agent : undefined,
        pause_at: pauseAt ? [pauseAt] : undefined,
      }),
    );
  }

  return (
    <form className="form" onSubmit={start}>
      {fileChanged && (
        <p className="notice">A trial plays the draft's steps: your changes to the file are saved with it, but a trial does not play them.</p>
      )}
      {columns.length > 0 && (
        <div className="field">
          <span>Rows to play</span>
          <Tabs
            tabs={[
              ["table", "Type them"],
              ["paste", "Paste rows (CSV)"],
            ]}
            chosen={how}
            onChoose={choose}
            label="How the rows are given"
            panelClass="form"
          >
            {how === "paste" ? (
              <PasteRows columns={columns} sealed={sealed} text={pasted} onText={setPasted} read={read} />
            ) : (
              <>
                {rows.map((r, i) => (
                  <fieldset key={i} className="try-row">
                    <legend>
                      Row {i + 1}
                      {i === 0 && <span className="faint"> · the row you typed</span>}
                      {i > 0 && (
                        <>
                          {" "}
                          <button type="button" className="link" onClick={() => setRows(rows.filter((_, j) => j !== i))}>
                            Remove
                          </button>
                        </>
                      )}
                    </legend>
                    {columns.map((c) => (
                      <label key={c} className="field">
                        <span>
                          {c}
                          {sealed.includes(c) && <span className="faint"> · sealed: type it</span>}
                        </span>
                        <input
                          type={sealed.includes(c) ? "password" : "text"}
                          value={r[c] ?? ""}
                          onChange={(e) => cell(i, c, e.target.value)}
                          autoComplete="off"
                        />
                      </label>
                    ))}
                  </fieldset>
                ))}
                {rows.length === 1 ? (
                  <div className="notice">
                    <p>
                      <strong>Add a second row with other values.</strong> One row cannot show a step tied to the sample row, as a click on
                      the very name you typed: only a row with other values does.
                    </p>
                    <div className="actions">
                      <button type="button" className="small" onClick={() => setRows([...rows, {}])}>
                        Add a second row
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="actions">
                    <button type="button" className="small quiet" onClick={() => setRows([...rows, {}])}>
                      Add a row
                    </button>
                  </div>
                )}
              </>
            )}
          </Tabs>
        </div>
      )}
      <div className="choices">
        <label className="choice">
          <span className="check">
            <input type="radio" name="try-mode" checked={mode === asRecorded} onChange={() => setMode(asRecorded)} />
            As recorded
          </span>
          <span className="quiet small">No agent: a step whose screen differs fails, and says why.</span>
        </label>
        <label className="choice">
          <span className="check">
            <input type="radio" name="try-mode" checked={mode === agentStepsIn} onChange={() => setMode(agentStepsIn)} disabled={!!noAgent} />
            Agent steps in
          </span>
          <span className="quiet small">The agent takes over a step whose target is not found, then the draft goes on.</span>
          {noAgent && <span className="faint small">{noAgent}</span>}
        </label>
      </div>
      {mode === agentStepsIn && !noAgent && (
        <label className="field">
          <span>Agent</span>
          <select value={agent} onChange={(e) => setAgent(e.target.value)} required>
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} {a.label} · {harnessOn(a, computer)}
              </option>
            ))}
          </select>
        </label>
      )}
      <label className="field">
        <span>Pause before, if you want</span>
        <select value={pauseAt} onChange={(e) => setPauseAt(e.target.value)}>
          <option value="">No step: play it through</option>
          {steps.map((s, i) => (
            <option key={s.ID} value={s.ID}>
              {String(i + 1).padStart(2, "0")} {s.Action}
            </option>
          ))}
        </select>
        <span className="hint">As the last submit: the trial stops before it in each row, and goes on when you resume it.</span>
      </label>
      <p className="notice bad">
        A trial really does the task on the computer, once for each row, Submit included: what it enters is entered. Give rows it is
        safe to enter, or pause before the step that sends them.
      </p>
      {computer?.in_use && <p className="notice">{inUseWords(computer.in_use)} Try it once it ends.</p>}
      <div className="actions">
        <button type="submit" className="primary" disabled={busy !== "" || playing || !!computer?.in_use || (mode === agentStepsIn && (!!noAgent || agent === ""))}>
          {busy ? "Starting…" : again ? "Try it again" : "Try it"}
        </button>
      </div>
      {error && <FileProblem text={error} />}
    </form>
  );
}

// missingSecret says which row leaves a sealed cell empty, as "Type the
// email for row 1: it is a secret, so the Console never fills it", or ""
// when none does.
function missingSecret(rows: Record<string, string>[], sealed: string[]): string {
  for (const [i, r] of rows.entries()) {
    const c = sealed.find((c) => (r[c] ?? "") === "");
    if (c) {
      return `Type the ${c} for row ${i + 1}: it is a secret, so the Console never fills it.`;
    }
  }
  return "";
}

// pastedRows reads pasted CSV text as the Console reads a trial's
// rows_csv: its first line's headers turned into column names, each line
// after it a row by those names. problem says why the Console would
// refuse it, or that it does not give the draft's columns.
function pastedRows(text: string, columns: string[]): { rows: Record<string, string>[]; problem: string } {
  if (text.trim() === "") {
    return { rows: [], problem: "Paste the rows: a first line naming the columns, then a line for each row." };
  }
  const table = readCSV(text);
  const problem = table.problem || columnsProblem(table.head);
  if (problem) {
    return { rows: [], problem };
  }
  const names = table.head.map(columnName);
  const missing = columns.filter((c) => !names.includes(c));
  const unknown = names.filter((n) => !columns.includes(n));
  if (missing.length > 0 || unknown.length > 0) {
    const said = [
      missing.length > 0 && `no column ${missing.map((c) => `"${c}"`).join(", ")}`,
      unknown.length > 0 && `the draft takes no column ${unknown.map((c) => `"${c}"`).join(", ")}`,
    ].filter(Boolean);
    return { rows: [], problem: `The first line gives ${said.join(", and ")}: the draft's columns are ${columns.join(", ")}.` };
  }
  if (table.rows.length === 0) {
    return { rows: [], problem: "There are no rows under the first line." };
  }
  return { rows: table.rows.map((cells) => Object.fromEntries(names.map((n, i) => [n, cells[i]]))), problem: "" };
}

// PasteRows is the rows given as CSV text, and those rows read back as the
// Console will read them, a sealed cell hidden, or why it would refuse
// them.
function PasteRows({
  columns,
  sealed,
  text,
  onText,
  read,
}: {
  columns: string[];
  sealed: string[];
  text: string;
  onText: (text: string) => void;
  read: { rows: Record<string, string>[]; problem: string };
}) {
  return (
    <>
      <label className="field">
        <span>Rows as CSV</span>
        <textarea className="code" rows={5} value={text} onChange={(e) => onText(e.target.value)} spellCheck={false} placeholder={columns.join(",")} />
        <span className="hint">
          The first line names the columns ({columns.join(", ")}; a header as "Date of Birth" is read as date_of_birth), then a line for
          each row. A sealed column's cells are typed here too, and sent only with this trial.
        </span>
      </label>
      {text.trim() !== "" && read.problem && <p className="notice bad">{read.problem}</p>}
      {read.rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>#</th>
                {columns.map((c) => (
                  <th key={c}>{c}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {read.rows.map((r, i) => (
                <tr key={i}>
                  <td className="faint">{i + 1}</td>
                  {columns.map((c) => (
                    <td key={c}>{sealed.includes(c) && r[c] ? "••••" : r[c] || <span className="faint">empty</span>}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

// modeWords is how a trial played, in words: as recorded, or with an agent
// stepping in, by its name, in its harness.
function modeWords(t: Trial): string {
  if (t.mode !== agentStepsIn) {
    return "As recorded";
  }
  return ["Agent steps in", t.agent_name || t.agent, t.harness === "own" ? "Comm Head's own loop" : t.harness].filter(Boolean).join(" · ");
}

// resultWords is how one row of a trial ended, in words: done, or failed
// at a step, by its words, with why; waiting for a person; left; and the
// fields a submit found emptied and put again.
function resultWords(r: RowResult | undefined, named: (id: string) => string): string {
  if (!r) {
    return "Not played";
  }
  const put = (r.repaired ?? []).length > 0 ? ` · put again: ${(r.repaired ?? []).join(", ")}` : "";
  switch (r.outcome) {
    case "done":
      return `Done${put}`;
    case "needs_person":
      return `Needs a person${r.reason ? `: ${r.reason}` : ""}${put}`;
    case "skipped":
      return `Left${put}`;
  }
  return `Failed${r.step ? ` at ${named(r.step).charAt(0).toLowerCase()}${named(r.step).slice(1)}` : ""}${r.reason ? `: ${r.reason}` : ""}${put}`;
}

// Earlier lists the trials made of the recording, newest first, each a
// card: when; how it played; the rows it was given, a sealed cell as ••••,
// each with how it ended; how many steps the agent took over; the draft it
// played and whether the draft changed since; Watch, which opens its run
// page; Try again with these rows (onTryAgain, when the draft can be
// tried); and what its agent did to get past a step, to add to the draft.
function Earlier({
  recording,
  named,
  onRemake,
  onTryAgain,
}: {
  recording: Recording;
  named: (id: string) => string;
  onRemake: (change: () => Promise<Recording>) => Promise<boolean>;
  onTryAgain?: (t: Trial) => void;
}) {
  const trials = recording.trials ?? [];
  if (trials.length === 0) {
    return null;
  }
  const newestDraft = recording.draft_version ?? Math.max(...trials.map((t) => t.tried_version));
  return (
    <details className="trials" open={trials.length <= 3 || trials.some((t) => (t.fixes ?? []).length > 0)}>
      <summary>
        <span className="label">{trials.length === 1 ? "1 trial" : `${trials.length} trials`}</span>
      </summary>
      <ol className="plain">
        {trials.map((t) => {
          const older = t.tried_version < newestDraft;
          const rows = t.rows ?? [];
          const columns = Object.keys(rows[0] ?? {});
          return (
            <li key={t.session} className="trial-card">
              <span className="actions">
                <Status state={outcomeState(t.outcome)}>{outcomeWords(t.outcome)}</Status>
                <span className="small">{when(t.started_at)}</span>
                <span className="quiet small">{modeWords(t)}</span>
              </span>
              {rows.length > 0 && (
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>#</th>
                        {columns.map((c) => (
                          <th key={c}>{c}</th>
                        ))}
                        <th>Result</th>
                      </tr>
                    </thead>
                    <tbody>
                      {rows.map((r, i) => {
                        const result = (t.row_results ?? []).find((x) => x.row === i + 1);
                        return (
                          <tr key={i}>
                            <td className="faint">{i + 1}</td>
                            {columns.map((c) => (
                              <td key={c}>{r[c] || <span className="faint">empty</span>}</td>
                            ))}
                            <td className={result && result.outcome !== "done" ? "problem small" : "small"}>{resultWords(result, named)}</td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
              {rows.length === 0 && t.failed_step && <span className="problem small">Failed at {named(t.failed_step)}</span>}
              {t.reason && <span className="quiet small">{t.reason}</span>}
              <span className="quiet small">
                {t.mode === agentStepsIn &&
                  (t.agent_steps ? `The agent took over ${t.agent_steps === 1 ? "1 step" : `${t.agent_steps} steps`}. ` : "The agent took over no step. ")}
                Played version {t.tried_version} of the draft{older ? "; the draft changed since." : ", as it stands."}
              </span>
              <span className="actions">
                <a className="btn small quiet" href={`#/runs/${encodeURIComponent(t.session)}`}>
                  Watch
                </a>
                {onTryAgain && rows.length > 0 && (
                  <button type="button" className="small quiet" onClick={() => onTryAgain(t)}>
                    Try again with these rows
                  </button>
                )}
              </span>
              {(t.fixes ?? []).map((f) => (
                <AgentDid key={f.event} recording={recording.id} session={t.session} fix={f} named={named} onRemake={onRemake} />
              ))}
            </li>
          );
        })}
      </ol>
    </details>
  );
}

// AgentDid is what a trial's agent did to get past a step: the steps it
// did first, in words, and Add these steps to the draft, which puts them
// before that step, as a saved workflow's suggested fix does. A value they
// put for every row is said so, to be checked. A fix the draft cannot
// take, as one of a trial of an earlier draft, says why.
function AgentDid({
  recording,
  session,
  fix,
  named,
  onRemake,
}: {
  recording: string;
  session: string;
  fix: TrialFix;
  named: (id: string) => string;
  onRemake: (change: () => Promise<Recording>) => Promise<boolean>;
}) {
  const { busy, error, act } = useAction();
  const [added, setAdded] = useState(false);

  // add puts the steps into the draft, which is then another version.
  function add() {
    act("add", async () => {
      if (await onRemake(() => acceptTrialFix(recording, session, fix.event))) {
        setAdded(true);
      }
    });
  }

  return (
    <div className="trial-fix">
      <span className="small">The agent got past {lower(named(fix.step))} by doing this first:</span>
      <ol className="plain small">
        {fix.added.map((a, i) => (
          <li key={i}>{a}</li>
        ))}
      </ol>
      {(fix.literal ?? []).length > 0 && (
        <p className="notice small">
          Puts {fix.literal!.map((v) => `"${v}"`).join(", ")} for every row, as the agent did for one: check it holds for all.
        </p>
      )}
      {added ? (
        <span className="quiet small">Added to the draft: try it again.</span>
      ) : (
        <div className="actions">
          <button type="button" className="small" onClick={add} disabled={busy !== ""}>
            {busy ? "Adding…" : "Add these steps to the draft"}
          </button>
        </div>
      )}
      {error && <FileProblem text={error} />}
    </div>
  );
}

// lower is words with a small first letter, to go on inside a sentence.
function lower(words: string): string {
  return words.charAt(0).toLowerCase() + words.slice(1);
}
