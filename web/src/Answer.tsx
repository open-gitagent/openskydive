// Answering the rows a run stopped at for a person: each row's question,
// its values to correct, an answer for the agent, and the rows played
// again in a new run.

import { useEffect, useState, type FormEvent } from "react";
import { agentStepsIn, asRecorded, getWorkflow, startSession, type Input, type Session } from "./api";
import { go } from "./route";
import { errorText, FileProblem, InputFields } from "./ui";

// Waiting is one row that waits for a person: its place, the question and
// the step it stopped at, its cells as the person corrects them, their
// answer for the agent, and whether it plays again.
interface Waiting {
  row: number;
  question: string;
  step: string;
  cells: Record<string, string>;
  answer: string;
  again: boolean;
}

// AnswerRows is the card under an ended run whose rows wait for a person:
// for each, its question, its values (a sealed one typed again, as it was
// never kept), and, with an agent, an answer the agent reads with each of
// the row's steps; then the rows chosen play again in a new run of the
// same workflow version, on the same computer, the same way.
export function AnswerRows({ session }: { session: Session }) {
  const [inputs, setInputs] = useState<Input[]>([]);
  const [values, setValues] = useState<Record<string, string>>({});
  const [rows, setRows] = useState<Waiting[]>(() =>
    (session.row_outcomes ?? [])
      .filter((o) => o.outcome === "needs_person")
      .map((o) => ({
        row: o.row,
        question: o.text ?? "",
        step: o.step ?? "",
        cells: { ...(session.rows?.[o.row - 1] ?? {}) },
        answer: "",
        again: true,
      })),
  );
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);

  // The workflow's version says the rows' columns, which are sealed, and
  // the other inputs, which the new run takes again.
  useEffect(() => {
    getWorkflow(session.workflow, session.workflow_version).then(
      (w) => {
        const all = w.workflow?.Inputs ?? [];
        setInputs(all);
        setValues(Object.fromEntries(all.filter((i) => i.Type !== "rows").map((i) => [i.Name, i.Default ?? ""])));
      },
      (err) => setError(errorText(err)),
    );
  }, [session.workflow, session.workflow_version]);

  const rowsInput = inputs.find((i) => i.Type === "rows");
  const columns = rowsInput?.Columns ?? [];
  const sealed = new Set(rowsInput?.SealedColumns ?? []);
  const fields = inputs.filter((i) => i.Type !== "rows");
  const chosen = rows.filter((r) => r.again);

  // change changes row i as edit says.
  function change(i: number, edit: (w: Waiting) => Waiting) {
    setRows((old) => old.map((w, j) => (j === i ? edit(w) : w)));
  }

  // playAgain starts the new run with the rows chosen, then shows it.
  async function playAgain(e: FormEvent) {
    e.preventDefault();
    setStarting(true);
    setError("");
    try {
      const s = await startSession({
        computer: session.computer,
        workflow: session.workflow,
        version: session.workflow_version,
        inputs: values,
        rows: chosen.map((r) => r.cells),
        mode: session.agent ? agentStepsIn : asRecorded,
        agent: session.agent || undefined,
        agent_version: session.agent_version,
        answers: session.agent ? chosen.map((r) => r.answer.trim()) : undefined,
        answering: session.id,
      });
      go(`/sessions/${encodeURIComponent(s.id)}`);
    } catch (err) {
      setError(errorText(err));
      setStarting(false);
    }
  }

  if (rows.length === 0) {
    return null;
  }
  return (
    <form className="card answer-rows" onSubmit={playAgain}>
      <div className="card-head">
        <h2>{rows.length === 1 ? "A row waits for you" : `${rows.length} rows wait for you`}</h2>
        <span className="quiet small">
          {session.agent ? "Answer, correct its values if need be, and play it again." : "Correct its values, then play it again."}
        </span>
      </div>
      {rows.map((w, i) => (
        <fieldset key={w.row} className="answer-row">
          <legend>
            <label className="check">
              <input type="checkbox" checked={w.again} onChange={(e) => change(i, (x) => ({ ...x, again: e.target.checked }))} />
              Row {w.row}
              {w.step && <span className="faint"> · stopped at step {w.step}</span>}
            </label>
          </legend>
          <p className="answer-question">{w.question || "The agent asked for a person here."}</p>
          <div className="row">
            {columns.map((c) => (
              <label key={c} className="field">
                <span>
                  {c}
                  {sealed.has(c) && <span className="faint"> (sealed: type it again)</span>}
                </span>
                <input
                  type={sealed.has(c) ? "password" : "text"}
                  value={w.cells[c] ?? ""}
                  autoComplete="off"
                  required={w.again}
                  disabled={!w.again}
                  onChange={(e) => change(i, (x) => ({ ...x, cells: { ...x.cells, [c]: e.target.value } }))}
                />
              </label>
            ))}
          </div>
          {session.agent && (
            <label className="field">
              <span>Your answer, which the agent reads with this row's steps</span>
              <textarea
                rows={2}
                value={w.answer}
                disabled={!w.again}
                placeholder="Such as: pick the row whose currency is CAD."
                onChange={(e) => change(i, (x) => ({ ...x, answer: e.target.value }))}
              />
            </label>
          )}
        </fieldset>
      ))}
      {fields.length > 0 && (
        <div className="grid" style={{ gap: 8 }}>
          <p className="quiet small">
            The workflow's other inputs, for the new run. The run before kept none of their values: each starts from its
            default, or empty, so give again what it was given.
          </p>
          <div className="row">
            <InputFields fields={fields} values={values} onChange={setValues} />
          </div>
        </div>
      )}
      {error && <FileProblem text={error} />}
      <div className="answer-actions">
        <button className="btn primary" type="submit" disabled={starting || chosen.length === 0 || !rowsInput}>
          {starting ? "Starting…" : chosen.length === 1 ? "Play this row again" : `Play these ${chosen.length} rows again`}
        </button>
      </div>
    </form>
  );
}
