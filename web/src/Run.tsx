// New run: a chat with the agent, from a task in words, or a workflow's
// version started on a computer, over the rows of a rows file, as recorded
// or with the agent stepping in.

import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  agentStepsIn,
  asRecorded,
  checkTargets,
  getWorkflow,
  listAgents,
  listComputers,
  listWorkflows,
  NeedsToken,
  startSession,
  type Agent,
  type Computer,
  type Input,
  type Session,
  type Step,
  type TargetFound,
  type WorkflowVersion,
} from "./api";
import { ChatForm } from "./Chat";
import { columnName, columnsProblem, readCSV, writeCSV, type Table } from "./csv";
import { go } from "./route";
import { Targets } from "./Targets";
import { ComputerSelect, ComputerState, errorText, FileProblem, harnessOn, InputFields, Outline, PageHead, whyNoAgent, workflowLabel } from "./ui";
import { TextUpload } from "./Upload";

// Carried is what Run again hands New run for a workflow: the rows the run
// played, each a cell by column, a sealed one empty; and how it played,
// with the agent that stepped in, "" for none.
interface Carried {
  rows: Record<string, string>[];
  mode: typeof asRecorded | typeof agentStepsIn;
  agent: string;
}

// carried is what Run again hands New run, by workflow: kept in this tab's
// memory only, and dropped once New run has it.
const carried = new Map<string, Carried>();

// sealedCell is how a session shows a sealed column's cell, which it never
// kept.
const sealedCell = "••••";

// runAgain opens New run for session's workflow on its computer, played
// the way session played, with the rows it played filled in, a sealed cell
// left empty for the person to type, as the Console never kept it.
export function runAgain(session: Session) {
  carried.set(session.workflow, {
    rows: (session.rows ?? []).map((r) => Object.fromEntries(Object.entries(r).map(([c, v]) => [c, v === sealedCell ? "" : v]))),
    mode: session.mode ?? (session.agent ? agentStepsIn : asRecorded),
    agent: session.agent ?? "",
  });
  go(`/run/${encodeURIComponent(session.computer)}/${encodeURIComponent(session.workflow)}`);
}

// rowsText writes rows as CSV, their columns in the order the workflow's
// rows input names them, then any it does not take, as the rows of a run
// come back with their columns in no order.
function rowsText(input: Input, rows: Record<string, string>[]): string {
  const columns = input.Columns ?? [];
  const others = [...new Set(rows.flatMap((r) => Object.keys(r)))].filter((c) => !columns.includes(c));
  return writeCSV([...columns, ...others], rows);
}

// Run is New run: the form that starts a session, a chat or a workflow's,
// opening on the one the address names. computer and workflow are the
// ones chosen on the screen the person came from, "" for none yet.
export function Run({ computer, workflow, opening }: { computer: string; workflow: string; opening: "chat" | "workflow" }) {
  const [what, setWhat] = useState(opening);
  const [computers, setComputers] = useState<Computer[]>([]);
  const [workflows, setWorkflows] = useState<WorkflowVersion[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [chosen, setChosen] = useState(computer);
  const [workflowID, setWorkflowID] = useState("");
  const [version, setVersion] = useState(0);
  const [file, setFile] = useState<WorkflowVersion | null>(null);
  // handed is what Run again handed over, if anything; its rows are the
  // form's once the workflow's file says their columns' order.
  const [handed] = useState(() => carried.get(workflow));
  const handedRows = useRef(handed?.rows ?? []);
  const [rows, setRows] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [chosenMode, setMode] = useState<typeof asRecorded | typeof agentStepsIn | "">(handed?.mode ?? "");
  const [agent, setAgent] = useState("");
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const [checking, setChecking] = useState(false);
  const [from, setFrom] = useState("");
  const [pauseAt, setPauseAt] = useState<string[]>([]);
  const [found, setFound] = useState<TargetFound[] | null>(null);

  // Rows Run again handed over are the form's now: a later New run starts
  // empty.
  useEffect(() => {
    carried.delete(workflow);
  }, [workflow]);

  useEffect(() => {
    // load reads what a session can be made of, and picks the workflow
    // asked for, or else the first, at its newest version; and the only
    // computer, when there is one alone.
    async function load() {
      try {
        const [cs, ws, as] = await Promise.all([listComputers(), listWorkflows(), listAgents()]);
        setComputers(cs);
        if (cs.length === 1) {
          setChosen((c) => c || cs[0].id);
        }
        setWorkflows(ws);
        setAgents(as);
        const w = ws.find((w) => w.id === workflow) ?? ws[0];
        if (w) {
          setWorkflowID(w.id);
          setVersion(w.version);
        }
        if (as.length > 0) {
          // The agent the run played again had, while it is still there;
          // else gitagent is the default harness: an agent in it is chosen
          // first, where there is one.
          setAgent((as.find((a) => a.id === handed?.agent) ?? as.find((a) => a.harness !== "own") ?? as[0]).id);
        }
      } catch (err) {
        setError(err instanceof NeedsToken ? "" : errorText(err));
      }
    }
    load();
  }, [workflow]);

  // The chosen version's file says which inputs and rows it takes. A value
  // typed for an input stays when another version takes it too.
  useEffect(() => {
    if (!workflowID || !version) {
      return;
    }
    let current = true;
    setFile(null);
    getWorkflow(workflowID, version).then(
      (w) => {
        if (!current) {
          return;
        }
        setFile(w);
        const rowsIn = w.workflow?.Inputs?.find((i) => i.Type === "rows");
        if (rowsIn && handedRows.current.length > 0) {
          setRows(rowsText(rowsIn, handedRows.current));
          handedRows.current = [];
        }
        const fields = (w.workflow?.Inputs ?? []).filter((i) => i.Type !== "rows");
        setValues((old) => Object.fromEntries(fields.map((i) => [i.Name, old[i.Name] ?? i.Default ?? ""])));
      },
      (err) => current && setError(errorText(err)),
    );
    return () => {
      current = false;
    };
  }, [workflowID, version]);

  // The computers are read again every 10 seconds, so the picker says
  // whether one is in use now, not as it was when the page opened.
  useEffect(() => {
    const every = setInterval(() => listComputers().then(setComputers, () => undefined), 10_000);
    return () => clearInterval(every);
  }, []);

  const chosenComputer = computers.find((c) => c.id === chosen);
  const newest = workflows.find((w) => w.id === workflowID)?.version ?? 0;
  const inputs = file?.workflow?.Inputs ?? [];
  const rowsInput = inputs.find((i) => i.Type === "rows");
  const fields = inputs.filter((i) => i.Type !== "rows");
  const table = rowsInput && rows.trim() ? readCSV(rows) : null;
  const misfit = rowsInput && table ? rowsProblem(rowsInput, table) || blankSealed(rowsInput, table) : "";
  const noAgent = whyNoAgent(chosenComputer, agents);
  // mode is how the workflow plays: the person's choice once made, and
  // until then the agent stepping in wherever the computer can run it.
  const mode = chosenMode || (noAgent ? asRecorded : agentStepsIn);
  // unread is a version saved under rules the format has since changed:
  // the Console reads no workflow from its file, and plays none.
  const unread = !!file && !file.workflow;
  const filled = !!chosenComputer && !chosenComputer.in_use && !!file && !unread && (!rowsInput || (!!table && !misfit));
  const ready = filled && (mode === asRecorded || (!noAgent && agent !== ""));

  // What a check found is of one computer, version and set of values: a
  // change to any of them takes it away.
  useEffect(() => setFound(null), [chosen, workflowID, version, rows, values]);

  // Where to start and where to pause name one version's steps.
  useEffect(() => {
    setFrom("");
    setPauseAt([]);
  }, [workflowID, version]);

  // check looks for each step's target on the computer's screen as it is,
  // with the first row's values, and shows what it found. Nothing plays.
  async function check() {
    setChecking(true);
    setError("");
    try {
      setFound(await checkTargets(chosen, { workflow: workflowID, version, inputs: values, rows_csv: rowsInput ? rows : "" }));
    } catch (err) {
      setError(errorText(err));
    }
    setChecking(false);
  }

  // start starts the session, then shows it as it plays.
  async function start(e: FormEvent) {
    e.preventDefault();
    setStarting(true);
    setError("");
    try {
      const s = await startSession({
        computer: chosen,
        workflow: workflowID,
        version,
        inputs: values,
        rows_csv: rowsInput ? rows : "",
        mode,
        agent: mode === agentStepsIn ? agent : undefined,
        from: from || undefined,
        pause_at: pauseAt.length > 0 ? pauseAt : undefined,
      });
      go(`/sessions/${encodeURIComponent(s.id)}`);
    } catch (err) {
      setError(errorText(err));
      setStarting(false);
    }
  }

  const choice = (
    <div className="choices run-what" role="radiogroup" aria-label="What to run">
      <label className="choice">
        <span className="check">
          <input type="radio" name="what" checked={what === "chat"} onChange={() => setWhat("chat")} />
          Ask the agent
        </span>
        <span className="quiet small">A task in your words. Chat with the agent and steer it as it works.</span>
      </label>
      <label className="choice">
        <span className="check">
          <input type="radio" name="what" checked={what === "workflow"} onChange={() => setWhat("workflow")} />
          Play a workflow
        </span>
        <span className="quiet small">Its recorded steps, once for each row of its rows file.</span>
      </label>
    </div>
  );
  if (what === "chat") {
    return (
      <main>
        <PageHead title="New run" lead="Give the agent a task in your words, then steer it as it works." />
        {choice}
        <ChatForm computers={computers} agents={agents} chosen={chosen} onChosen={setChosen} />
        {error && <FileProblem text={error} />}
      </main>
    );
  }

  return (
    <main>
      <PageHead title="New run" lead="Play a workflow's steps on a computer, once for each row of its rows file. The session shows each row as it plays." />
      {choice}
      <form className="grid" style={{ gap: 24 }} onSubmit={start}>
        <section className="card">
          <div className="card-head">
            <h2>Computer and workflow</h2>
          </div>
          <div className="form">
            <div className="row">
              <label className="field">
                <span>Computer</span>
                <ComputerSelect computers={computers} value={chosen} onChange={setChosen} />
              </label>
              <label className="field">
                <span>Workflow</span>
                <select
                  value={workflowID}
                  onChange={(e) => {
                    setWorkflowID(e.target.value);
                    setVersion(workflows.find((w) => w.id === e.target.value)?.version ?? 0);
                  }}
                  required
                >
                  {workflows.length === 0 && <option value="">No workflows yet: record or add one</option>}
                  {workflows.map((w) => (
                    <option key={w.id} value={w.id}>
                      {workflowLabel(w)}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field">
                <span>Version</span>
                <select value={version} onChange={(e) => setVersion(Number(e.target.value))} disabled={newest === 0}>
                  {Array.from({ length: newest }, (_, i) => newest - i).map((n) => (
                    <option key={n} value={n}>
                      Version {n}
                      {n === newest ? " (newest)" : ""}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            {chosenComputer && <ComputerState computer={chosenComputer} />}
          </div>
        </section>

        {unread && (
          <p className="notice bad">
            Version {file.version} no longer reads under the format's rules, so it cannot run.{" "}
            <a href={`#/workflows/${encodeURIComponent(file.id)}`}>Open the workflow</a>, fix its File tab, and save it as a new
            version.
          </p>
        )}
        {file && !unread && (
          <section className="card">
            <div className="card-head">
              <h2>{rowsInput ? "Rows" : "Inputs"}</h2>
              {table && !misfit && (
                <span className="quiet small">
                  {table.rows.length} {table.rows.length === 1 ? "row" : "rows"}
                </span>
              )}
            </div>
            {rowsInput && <Rows input={rowsInput} text={rows} table={table} misfit={misfit} onText={setRows} />}
            {!rowsInput && fields.length === 0 && (
              <p className="quiet">This workflow takes no rows and no inputs: it plays once.</p>
            )}
            {fields.length > 0 && (
              <div className="form">
                {rowsInput && <span className="label">Inputs</span>}
                <div className="row">
                  <InputFields fields={fields} values={values} onChange={setValues} />
                </div>
              </div>
            )}
          </section>
        )}

        <section className="card">
          <div className="card-head">
            <h2>How it plays</h2>
          </div>
          <div className="choices">
            <label className="choice">
              <span className="check">
                <input type="radio" name="mode" checked={mode === asRecorded} onChange={() => setMode(asRecorded)} />
                As recorded
              </span>
              <span className="quiet small">
                No agent. Each step plays exactly as recorded; a step whose screen changed fails with the reason.
              </span>
            </label>
            <label className="choice">
              <span className="check">
                <input
                  type="radio"
                  name="mode"
                  checked={mode === agentStepsIn}
                  onChange={() => setMode(agentStepsIn)}
                  disabled={!!noAgent}
                />
                Agent steps in
              </span>
              <span className="quiet small">
                The agent takes over only a step whose target is not found, then the workflow goes on.
              </span>
              {noAgent && <span className="faint small">{noAgent}</span>}
            </label>
          </div>
          {mode === agentStepsIn && !noAgent && (
            <>
              <label className="field">
                <span>Agent</span>
                <select value={agent} onChange={(e) => setAgent(e.target.value)} required>
                  {agents.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} {a.label} · {harnessOn(a, chosenComputer)}
                    </option>
                  ))}
                </select>
              </label>
              <p className="quiet small">
                When the agent steps in, the model sees the step in words and the screen as text, or as a screenshot when the
                text is not enough and the computer's screenshots are on, with each sealed column only as its reference, such as
                ⟪account_number⟫. The row's other values reach it as they are.
              </p>
            </>
          )}
        </section>

        {file?.workflow && (
          <TryOut
            steps={file.workflow.Steps}
            from={from}
            pauseAt={pauseAt}
            onFrom={setFrom}
            onPause={(id) => setPauseAt(pauseAt.includes(id) ? pauseAt.filter((p) => p !== id) : [...pauseAt, id])}
          />
        )}

        <div className="actions">
          <button type="submit" className="primary" disabled={starting || !ready}>
            {starting ? "Starting…" : "Start"}
          </button>
          <button
            type="button"
            onClick={check}
            disabled={checking || starting || !filled}
            title="Look for each step's target on the computer's screen as it is now. Nothing is played."
          >
            {checking ? "Checking…" : "Check the targets"}
          </button>
        </div>
        {error && <FileProblem text={error} />}
        {found && file?.workflow && <Targets steps={file.workflow.Steps} found={found} rows={!!rowsInput} />}
      </form>
    </main>
  );
}

// TryOut is where a person trying a workflow out says the step to start
// at, the steps before it left out, and the steps to pause before. It is
// closed until asked for, as a run that plays the whole workflow needs
// neither.
function TryOut({
  steps,
  from,
  pauseAt,
  onFrom,
  onPause,
}: {
  steps: Step[] | null;
  from: string;
  pauseAt: string[];
  onFrom: (id: string) => void;
  onPause: (id: string) => void;
}) {
  // side is a step's two choices; a for each has none, as its rows' steps
  // are what a run starts at and pauses before.
  function side(s: Step) {
    if (s.ForEach) {
      return null;
    }
    return (
      <span className="actions">
        <label className="check small" title="Leave out the steps before this one">
          <input type="radio" name="from" checked={from === s.ID} onChange={() => onFrom(s.ID)} />
          Start here
        </label>
        <label className="check small" title="Pause before this step each time the run comes to it">
          <input type="checkbox" checked={pauseAt.includes(s.ID)} onChange={() => onPause(s.ID)} />
          Pause before
        </label>
      </span>
    );
  }

  const chosen = [from && "starts at a step", pauseAt.length > 0 && `pauses before ${pauseAt.length}`].filter(Boolean).join(", ");
  return (
    <details className="card">
      <summary>
        <strong>Try it out</strong>
        <span className="quiet small"> · {chosen || "start at a step, or pause before one"}</span>
      </summary>
      <p className="quiet small">
        Start at a step when the computer's screen is already where that step begins: the steps before it are left out, for the
        first row only. A run pauses before each step chosen; on its page, Next step then plays one step at a time.
      </p>
      {from && (
        <p>
          <button type="button" className="link" onClick={() => onFrom("")}>
            Start at the first step
          </button>
        </p>
      )}
      <Outline steps={steps} side={side} />
    </details>
  );
}

// Rows takes the rows file, uploaded or pasted, and shows its first rows
// as the workflow will read them, its sealed cells hidden.
function Rows({
  input,
  text,
  table,
  misfit,
  onText,
}: {
  input: Input;
  text: string;
  table: Table | null;
  misfit: string;
  onText: (text: string) => void;
}) {
  const sealed = input.SealedColumns ?? [];
  return (
    <>
      <p className="quiet small">
        Its first line names the columns: {(input.Columns ?? []).map((c, i) => (
          <span key={c}>
            {i > 0 && ", "}
            <code>{c}</code>
          </span>
        ))}
        . Each line after it is a row.
      </p>
      <div className="form">
        <TextUpload label="Upload a CSV" accept=".csv,text/csv" onText={onText} />
        <label className="field">
          <span>Or paste it</span>
          <textarea value={text} onChange={(e) => onText(e.target.value)} rows={5} spellCheck={false} />
        </label>
      </div>
      {misfit && <p className="notice bad">{misfit}</p>}
      {table && table.rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>#</th>
                {table.head.map((c) => (
                  <th key={c}>
                    {c} {sealed.includes(c) && <span className="tag">Sealed</span>}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {table.rows.slice(0, 5).map((r, i) => (
                <tr key={i}>
                  <td className="faint">{i + 1}</td>
                  {table.head.map((c, j) => (
                    <td key={c}>{sealed.includes(c) && r[j] ? "•••••" : r[j]}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {table && table.rows.length > 5 && <p className="faint small">And {table.rows.length - 5} more.</p>}
    </>
  );
}

// rowsProblem is why the Console would refuse table's rows for input: text
// it cannot read as CSV, a header that gives no column name or two alike,
// a column the workflow takes that is missing, one it does not take, or no
// rows at all; "" when they fit. A header cell is compared by the name the
// Console gives it, so "Account Number" fits the column account_number.
function rowsProblem(input: Input, table: Table): string {
  if (table.problem) {
    return table.problem;
  }
  const named = columnsProblem(table.head);
  if (named) {
    return named;
  }
  const columns = input.Columns ?? [];
  const head = table.head.map(columnName);
  const missing = columns.filter((c) => !head.includes(c));
  const unknown = head.filter((c) => !columns.includes(c));
  const problems: string[] = [];
  if (missing.length > 0) {
    problems.push(`The rows have no column ${quoted(missing)}.`);
  }
  if (unknown.length > 0) {
    problems.push(`The workflow takes no column ${quoted(unknown)}.`);
  }
  if (table.rows.length === 0) {
    problems.push("There are no rows under the first line.");
  }
  return problems.join(" ");
}

// blankSealed says which rows of table have a sealed column's cell empty,
// such as "Row 2's account_number is sealed and empty: type it.", and ""
// when none has. The Console plays a blank sealed value as blank, so the
// row would type nothing there; and Run again leaves every sealed cell
// empty, as the Console never kept it.
function blankSealed(input: Input, table: Table): string {
  const head = table.head.map(columnName);
  const said: string[] = [];
  table.rows.forEach((r, i) => {
    for (const c of input.SealedColumns ?? []) {
      const j = head.indexOf(c);
      if (j >= 0 && !(r[j] ?? "").trim()) {
        said.push(`Row ${i + 1}'s ${c} is sealed and empty: type it.`);
      }
    }
  });
  if (said.length > 3) {
    return `${said.slice(0, 3).join(" ")} And ${said.length - 3} more sealed cells are empty.`;
  }
  return said.join(" ");
}

// quoted is names in quotes, joined with commas, such as "iban", "bank".
function quoted(names: string[]): string {
  return names.map((n) => `"${n}"`).join(", ");
}
