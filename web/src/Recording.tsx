// The recording screens: the form that starts a recording on a computer,
// and the live panel, where each step shows as the person does it, with
// the controls that shape it, until it stops and its draft is reviewed.

import { Fragment, useEffect, useRef, useState, type FormEvent } from "react";
import { go } from "./route";
import {
  getRecording,
  listComputers,
  NeedsToken,
  recordingControl,
  startRecording,
  stopRecording,
  type Computer,
  type Control,
  type Recording,
  type RecordingMark,
  type RecordingStep,
} from "./api";
import { columnName, columnsProblem, readCSV } from "./csv";
import { Review } from "./Review";
import { SamplePanel, sealedOf, typedFor, typedOf } from "./Sample";
import { changing, ColumnField, pick, pickedSet, Shape, type Picked } from "./Shape";
import { ComputerSelect, errorText, otherWays, PageHead, Status, stepKind, stepTarget, targetText } from "./ui";
import { TextUpload } from "./Upload";

// StartRecordingScreen is the form that starts a recording on a computer,
// the one given or one the person chooses: the workflow's name, and the
// rows file whose first row the person will type, so each value typed is
// bound to its column as it is captured.
export function StartRecordingScreen({ computer }: { computer: string }) {
  const [computers, setComputers] = useState<Computer[] | null>(null);
  const [chosen, setChosen] = useState(computer);
  const [name, setName] = useState("");
  const [rowsText, setRowsText] = useState("");
  const [sealed, setSealed] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const { headers, columns, sample, problem } = firstRows(rowsText);

  useEffect(() => {
    listComputers().then(
      (cs) => {
        setComputers(cs);
        if (cs.length === 1) {
          setChosen((c) => c || cs[0].id); // the only computer, chosen for the person
        }
      },
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, []);

  // start starts the recording, then shows its live panel.
  async function start(e: FormEvent) {
    e.preventDefault();
    setStarting(true);
    setError("");
    try {
      const seal = sealed.filter((c) => columns.includes(c));
      const rec = await startRecording({ computer: chosen, name: name.trim(), columns, sealed: seal, sample });
      // The tab keeps the row for the panel beside the steps, a sealed
      // column's cell left out of it; the sealed cells stay in this tab's
      // memory alone, for a trial's first row.
      const plain = Object.fromEntries(Object.entries(sample).filter(([c]) => !seal.includes(c)));
      typedOf.set(rec.id, { columns, sample: plain, sealed: seal });
      sealedOf.set(rec.id, Object.fromEntries(Object.entries(sample).filter(([c]) => seal.includes(c))));
      go(`/recordings/${encodeURIComponent(rec.id)}`);
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
      setStarting(false);
    }
  }

  // seal ticks or unticks a column as holding secrets.
  function seal(column: string, on: boolean) {
    setSealed(on ? [...sealed, column] : sealed.filter((s) => s !== column));
  }

  return (
    <main>
      <PageHead
        title="Record a workflow"
        lead="Do the task once on the computer. Each click, and each field you leave, becomes a step as you go; you shape the steps while you record or once you stop."
      />
      <form className="card form" onSubmit={start}>
        <div className="row">
          <label className="field">
            <span>Computer</span>
            <ComputerSelect computers={computers} value={chosen} onChange={setChosen} />
          </label>
          <label className="field">
            <span>The workflow's name</span>
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Create bank accounts" required />
          </label>
        </div>
        <div className="field">
          <span>Rows file (CSV)</span>
          <TextUpload label="Choose a CSV file" accept=".csv,text/csv" onText={setRowsText} />
          <textarea
            className="code"
            style={{ minHeight: 120 }}
            value={rowsText}
            onChange={(e) => setRowsText(e.target.value)}
            placeholder={"bank,account_number\nHarbor Savings Bank,4410003"}
            aria-label="Rows, as CSV"
            spellCheck={false}
          />
          <span className="hint">
            Or paste it here. Its first line names the columns; the line after it is the row you will type.
          </span>
          {problem && <p className="notice bad">{problem}</p>}
        </div>
        {columns.length > 0 && (
          <div className="field">
            <span>The row to type</span>
            <p className="quiet small">
              While recording, type exactly these values, which stay beside the steps: each value typed is then bound to its
              column, by the name the workflow gives it. Tick a column that holds a secret: its values are sealed, and never
              stored.
            </p>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Column</th>
                    <th>Its name in the workflow</th>
                    <th>Type this</th>
                    <th>Sealed</th>
                  </tr>
                </thead>
                <tbody>
                  {columns.map((c, i) => (
                    <tr key={c}>
                      <td>{headers[i]}</td>
                      <td>
                        <span className="tag">{c}</span>
                      </td>
                      <td>
                        {!sample[c] ? <span className="faint">empty</span> : <code>{sealed.includes(c) ? "••••" : sample[c]}</code>}
                      </td>
                      <td>
                        <label className="check">
                          <input type="checkbox" checked={sealed.includes(c)} onChange={(e) => seal(c, e.target.checked)} />
                          Secret
                        </label>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
        <div className="actions">
          <button type="submit" className="primary" disabled={starting || problem !== ""}>
            {starting ? "Starting…" : "Start recording"}
          </button>
        </div>
        {error && <p className="notice bad">{error}</p>}
      </form>
      <WhileRecording computer={computers?.find((c) => c.id === chosen)} browsers={browsersChecked(computers?.find((c) => c.id === chosen))} />
    </main>
  );
}

// browsersChecked are the browsers computer's last health check found
// with the extension connected, or undefined with no check. Before a
// recording starts the Console checks each computer every minute, so the
// last check is recent enough for the form.
function browsersChecked(computer?: Computer): string[] | undefined {
  const health = computer?.last_health_check?.health;
  return health ? (health.browsers ?? []) : undefined;
}

// WhileRecording says what a person sees on the computer while recording,
// the box, and how to mark an element, which nothing on the computer
// itself says; and, for computer, whether its browser extension is
// connected in browsers, as without it a web page is recorded through
// accessibility, with weaker steps, and nothing on the computer says so.
// browsers not known says nothing either way.
function WhileRecording({ computer, browsers }: { computer?: Computer; browsers?: string[] | null }) {
  return (
    <section className="card guide">
      <h2>While you record</h2>
      {browsers && browsers.length === 0 && (
        <p className="notice bad">
          No browser extension is connected on {computer?.name ?? "the computer"}: a web page is recorded through
          accessibility, with weaker steps, as a calendar's day or a suggestion picked. Turn the extension on in the browser
          before you record: a recording checks it as it starts.
        </p>
      )}
      {browsers?.length ? (
        <p className="quiet small">The browser extension is connected in {browsers.join(", ")}: web pages are read through the page.</p>
      ) : null}
      <dl className="facts">
        <dt>The box</dt>
        <dd>
          Rest the pointer on an element and a frame shows around it, with the name its step will carry.{" "}
          <span className="good-text">Green</span>: the step will find exactly this element.{" "}
          <span className="bad-text">Red</span>, with how many are alike: the step would match several; pick one that
          tells it apart, as its row, or fix the step once you stop. Shown in web pages with the browser extension, and in
          Windows apps.
        </dd>
        <dt>Marks</dt>
        <dd>
          Mark an element with nothing clicked, so the workflow checks it when it plays:
          <ul className="plain">
            <li>
              <strong>Check this shows</strong>: the step before it must leave it showing, as a "Record saved" message.
            </li>
            <li>
              <strong>Wait for this</strong>: the workflow waits until it shows.
            </li>
            <li>
              <strong>Only when this shows</strong>: the steps you record next play only when it shows, until you press End
              only when.
            </li>
          </ul>
          In a web page, right-click the element and choose the mark under OpenSkydive. Anywhere else, rest the
          pointer on it and press <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Shift</kbd> with <kbd>C</kbd>, <kbd>W</kbd> or{" "}
          <kbd>O</kbd>.
        </dd>
      </dl>
    </section>
  );
}

// RecordingScreen is a recording's live panel, read again every second
// while it runs, and its review once it has stopped.
export function RecordingScreen({ id }: { id: string }) {
  const [rec, setRec] = useState<Recording | null>(null);
  const [computer, setComputer] = useState<Computer | undefined>(undefined);
  const [picked, setPicked] = useState<Picked>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [controlError, setControlError] = useState("");
  // answered counts the recordings shown from a control's answer, so a read
  // sent before one, and answered after it, is dropped as older.
  const answered = useRef(0);
  // sending is true while a control is on its way, so a second click, as a
  // double click on Delete, is not sent: the step after would go too.
  const sending = useRef(false);

  useEffect(() => {
    let stopped = false;
    // read reads the recording, and again a second later while it runs.
    async function read() {
      const seen = answered.current;
      try {
        const r = await getRecording(id);
        if (answered.current === seen) {
          setRec(r);
          setError("");
        }
        if (r.stopped) {
          return;
        }
      } catch (err) {
        setError(err instanceof NeedsToken ? "" : errorText(err));
      }
      if (!stopped) {
        setTimeout(read, 1000);
      }
    }
    read();
    return () => {
      stopped = true;
    };
  }, [id]);

  // The recording's computer is read once, for its name: whether its
  // browser extension is connected is the recording's own, as its start
  // found it, since a health check taken while it records waits behind the
  // recording and names no browser.
  const on = rec?.computer;
  useEffect(() => {
    if (!on) {
      return;
    }
    listComputers().then((cs) => setComputer(cs.find((c) => c.id === on)), () => undefined);
  }, [on]);

  // apply sends one of the panel's controls and shows the recording as it
  // then is; it throws what the Console refused, and a control asked for
  // while another is on its way, which it does not send, so the step or
  // the note it was for keeps what the person typed. A delete moves the
  // steps after it up by one, and a wrap is done, so either clears the
  // ticks.
  async function apply(c: Control) {
    if (sending.current) {
      throw new Error(changing);
    }
    sending.current = true;
    try {
      const r = await recordingControl(id, c);
      answered.current++;
      setRec(r);
    } finally {
      sending.current = false;
    }
    if (c.kind === "delete" || c.kind.startsWith("wrap_")) {
      setPicked(null);
    }
  }

  // act pauses, resumes, starts again or stops the recording, its error
  // shown beside those buttons.
  async function act(name: string, f: () => Promise<Recording>) {
    setBusy(name);
    setControlError("");
    try {
      const r = await f();
      answered.current++;
      setRec(r);
    } catch (err) {
      setControlError(err instanceof NeedsToken ? "" : errorText(err));
    } finally {
      setBusy("");
    }
  }

  if (!rec) {
    return <main>{error ? <p className="notice bad">{error}</p> : <p className="quiet">Reading the recording…</p>}</main>;
  }
  const typed = typedFor(rec);
  const columns = typed.columns;
  if (rec.stopped) {
    return <Review recording={rec} typed={typed} onChange={setRec} />;
  }
  const chosen = pickedSet(picked);
  return (
    <main>
      <a className="back" href="#/recordings">
        ← Recordings
      </a>
      <PageHead
        title={rec.name}
        lead={
          rec.paused
            ? "Paused: what you do on the computer now is not recorded."
            : "Do the task on the computer: each click, and each field you leave, shows here as a step."
        }
      >
        {rec.paused ? <Status state="idle">Paused</Status> : <Status state="running">Recording</Status>}
      </PageHead>
      {error && <p className="notice bad">The recording could not be read: {error}</p>}
      <div className="split">
        <section className="card">
          <div className="card-head">
            <h2>Steps</h2>
            <span className="label">
              {rec.steps.length} {rec.steps.length === 1 ? "step" : "steps"}
            </span>
          </div>
          {rec.steps.length === 0 && rec.marks.length === 0 ? (
            <p className="empty">No steps yet: click or type on the computer.</p>
          ) : (
            <div className="outline">
              {rec.steps.map((s, i) => (
                <Fragment key={s.id}>
                  {marksAt(rec.marks, i, apply)}
                  <LiveStep
                    n={i}
                    step={s}
                    columns={columns}
                    picked={chosen.has(i)}
                    onPick={() => setPicked(pick(picked, i))}
                    onControl={(c) => apply({ ...c, step: i })}
                  />
                </Fragment>
              ))}
              {marksAt(rec.marks, rec.steps.length, apply)}
            </div>
          )}
          {rec.steps.some((s) => s.matches !== 1) && (
            <p className="faint small">
              A step marked "matched" names several elements on its screen, or none: once you stop, name it more exactly,
              by its container or its row, in the file.
            </p>
          )}
        </section>
        <aside>
          <section className="card">
            <div className="actions">
              <button
                className="quiet"
                onClick={() => act("pause", () => recordingControl(id, { kind: rec.paused ? "resume" : "pause" }))}
                disabled={busy !== ""}
              >
                {rec.paused ? "Resume" : "Pause"}
              </button>
              <button
                className="quiet danger"
                onClick={() => {
                  if (confirm("Start again? Every step and block recorded so far is dropped; the recording goes on.")) {
                    act("reset", () => recordingControl(id, { kind: "reset" }));
                  }
                }}
                disabled={busy !== "" || (rec.steps.length === 0 && rec.marks.length === 0)}
                title="Drop every step recorded so far and go on recording"
              >
                Start again
              </button>
              <button className="primary" onClick={() => act("stop", () => stopRecording(id))} disabled={busy !== ""}>
                {busy === "stop" ? "Stopping…" : "Stop and review"}
              </button>
            </div>
            {controlError && <p className="notice bad">{controlError}</p>}
          </section>
          <SamplePanel typed={typed} />
          <Shape live steps={rec.steps} columns={columns} picked={picked} onClear={() => setPicked(null)} onControl={apply} />
        </aside>
      </div>
      <WhileRecording computer={computer} browsers={rec.browsers} />
    </main>
  );
}

// marksAt are the marks with at steps before them, each as a LiveMark
// whose Remove sends remove_mark with the mark's number.
function marksAt(marks: RecordingMark[], at: number, onControl: (c: Control) => Promise<void>) {
  return marks.map((m, k) => m.at === at && <LiveMark key={`mark-${k}`} mark={m} onRemove={() => onControl({ kind: "remove_mark", step: k })} />);
}

// LiveMark is an each-row or if mark between a recording's steps, in
// words, with the button that removes its block: its start and end go,
// its steps stay.
function LiveMark({ mark, onRemove }: { mark: RecordingMark; onRemove: () => Promise<void> }) {
  const [error, setError] = useState("");

  // remove sends the removal, its error shown beside the mark.
  async function remove() {
    setError("");
    try {
      await onRemove();
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    }
  }

  return (
    <div className="step mark">
      <span className="n" />
      <span className="kind">{mark.kind.startsWith("each") ? "Each row" : "If"}</span>
      <div className="what">
        <span className="quiet">{mark.text}</span>
        {error && <span className="problem small">{error}</span>}
      </div>
      <div className="side actions">
        <button className="link danger" onClick={remove} title="Remove this block's start and end; its steps stay">
          Remove
        </button>
      </div>
    </div>
  );
}

// LiveStep is step n of a live recording, numbered from 0: its kind, its
// words, where its element is, its guide, and a tick that picks it for a
// wrap. A step whose element matched several on its screen, or none, is
// marked; a set's value can be changed, and any step deleted.
function LiveStep({
  n,
  step,
  columns,
  picked,
  onPick,
  onControl,
}: {
  n: number;
  step: RecordingStep;
  columns: string[];
  picked: boolean;
  onPick: () => void;
  onControl: (c: Control) => Promise<void>;
}) {
  const [changing, setChanging] = useState(false);
  const [error, setError] = useState("");
  const target = stepTarget(step.step);

  // send sends a control about this step, its error shown under it.
  async function send(c: Control) {
    setError("");
    try {
      await onControl(c);
      setChanging(false);
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    }
  }

  return (
    <div className={`step${picked ? " selected" : ""}${step.matches !== 1 ? " bad" : ""}`}>
      <span className="n">
        <label className="check" title="Choose this step">
          <input type="checkbox" checked={picked} onChange={onPick} aria-label={`Choose step ${n + 1}`} />
          {String(n + 1).padStart(2, "0")}
        </label>
      </span>
      <span className="kind">{stepKind(step.step)}</span>
      <div className="what">
        <span>{step.action}</span>
        {target && <span className="target">{targetText(target)}</span>}
        {otherWays(target) && <span className="faint small">{otherWays(target)}</span>}
        {step.guide && <span className="faint small">{step.guide}</span>}
        {changing && (
          <ValueForm columns={columns} onValue={(value) => send({ kind: "value", value })} onCancel={() => setChanging(false)} />
        )}
        {error && <span className="problem small">{error}</span>}
      </div>
      <div className="side actions">
        {step.matches !== 1 && (
          <span className="tag" title="Name it more exactly: by its container or its row">
            Matched {step.matches}
          </span>
        )}
        {step.step.Set && (
          <button className="small quiet" onClick={() => setChanging(!changing)}>
            Value
          </button>
        )}
        <button className="link danger" onClick={() => send({ kind: "delete" })}>
          Delete
        </button>
      </div>
    </div>
  );
}

// ValueForm gives a set step a new value: one of the row's columns, a
// column's name typed as the Console names a rows file's header ("IBAN"
// is iban), a secret from the computer's vault by its name, or a fixed
// text, each written as the workflow format writes it.
export function ValueForm({ columns, onValue, onCancel }: { columns: string[]; onValue: (value: string) => void; onCancel: () => void }) {
  const [from, setFrom] = useState("column");
  const [text, setText] = useState("");

  // done hands on the value.
  function done(e: FormEvent) {
    e.preventDefault();
    const t = text.trim();
    onValue(from === "column" ? `\${{ row.${columnName(t)} }}` : from === "secret" ? `⟪${t}⟫` : text);
  }

  return (
    <form className="form" style={{ marginTop: 8 }} onSubmit={done}>
      <div className="row">
        <label className="field">
          <span>Its value comes from</span>
          <select
            value={from}
            onChange={(e) => {
              setFrom(e.target.value);
              setText("");
            }}
          >
            <option value="column">A column of the row</option>
            <option value="secret">A secret from the vault</option>
            <option value="text">A fixed text</option>
          </select>
        </label>
        <label className="field">
          <span>{from === "column" ? "Column" : from === "secret" ? "The secret's name" : "Text"}</span>
          {from === "column" ? (
            <ColumnField columns={columns} value={text} onChange={setText} />
          ) : (
            <input
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder={from === "secret" ? "ebs-password" : "Bank Number"}
              required
            />
          )}
        </label>
      </div>
      <div className="actions">
        <button type="submit" className="small">
          Use it
        </button>
        <button type="button" className="link" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  );
}

// firstRows reads a rows file as the Console would: its headers, from its
// first line, the names they give the columns, as the workflow will use
// them, and its first row by name; problem says why the Console would
// refuse the text or the names.
function firstRows(text: string): { headers: string[]; columns: string[]; sample: Record<string, string>; problem: string } {
  const table = readCSV(text);
  const columns = table.head.map(columnName);
  const sample: Record<string, string> = {};
  columns.forEach((c, i) => {
    sample[c] = table.rows[0]?.[i] ?? "";
  });
  return { headers: table.head, columns, sample, problem: table.problem || columnsProblem(table.head) };
}
