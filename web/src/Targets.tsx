// What a target check found: each step of a workflow with how a
// computer's screen shows its target now; and the form that asks for one
// from a workflow's own page.

import { useEffect, useState, type FormEvent } from "react";
import { checkTargets, listComputers, type Computer, type Input, type Step, type TargetFound, type WorkflowVersion } from "./api";
import { ComputerSelect, errorText, InputFields, Outline } from "./ui";

// targetStates are the words for how a step's target was found, and how
// it reads: good when a play would find it so, bad when the step would
// fail on this screen, and later when it may well show once earlier steps
// have acted, as a window the task opens.
const targetStates: Record<TargetFound["state"], { words: string; look: "good" | "bad" | "later" }> = {
  one: { words: "Found", look: "good" },
  several: { words: "Several alike", look: "bad" },
  none: { words: "Not on the screen now", look: "later" },
  no_window: { words: "Its window is not open now", look: "later" },
  unknown: { words: "Known only in a play", look: "later" },
};

// ifState is how an if on the screen reads now: whether its condition
// holds on this screen, which is no fault either way.
function ifState(s: Step, f: TargetFound): { words: string; look: "good" | "later" } {
  const shows = f.state === "one" || f.state === "several";
  const holds = s.If?.Shows?.Gone ? !shows && f.state !== "unknown" : shows;
  return holds ? { words: "Holds now: its steps would play", look: "good" } : { words: "Does not hold now: its steps would be left out", look: "later" };
}

// Targets shows what a target check found: the workflow's steps, each
// with how the computer's screen shows its target now, and why when it is
// not found as one element. rows says the workflow plays over rows.
export function Targets({ steps, found, rows }: { steps: Step[] | null; found: TargetFound[]; rows: boolean }) {
  const by = new Map(found.map((f) => [f.step, f]));
  const count = (state: TargetFound["state"]) => found.filter((f) => f.state === state).length;
  const summary = [
    `${count("one")} found`,
    count("several") > 0 && `${count("several")} several alike`,
    count("none") > 0 && `${count("none")} not on the screen now`,
    count("no_window") > 0 && `${count("no_window")} in windows not open now`,
  ].filter(Boolean);

  // side is how step s's target was found, when it names one: an if's in
  // whether it holds now; a window not open, in a word, the windows that
  // are open given on pointing at it, as they would repeat on each step.
  function side(s: Step) {
    const f = by.get(s.ID);
    if (!f) {
      return null;
    }
    const state = s.If ? ifState(s, f) : targetStates[f.state];
    const why = f.state === "no_window" || s.If ? "" : f.text;
    return (
      <span className={`target-state ${state.look}`} title={f.text}>
        <span className="state">{state.words}</span>
        {why && <span className="faint small">{why}</span>}
      </span>
    );
  }

  return (
    <section className="card">
      <div className="card-head">
        <h2>Targets on the screen now</h2>
        <span className="quiet small">{summary.join(" · ")}</span>
      </div>
      <p className="quiet small">
        Each step's target as the computer's screen shows it now{rows && ", with the first row's values"}. Nothing was played, so
        a step whose screen comes only after earlier steps act is not on the screen yet: that is no fault.{" "}
        <span className="bad-text">Red</span> is: a target the screen it is on shows several times, which a step cannot tell
        apart. Point at a state to read why.
      </p>
      <Outline steps={steps} side={side} />
    </section>
  );
}

// CheckTargets is the target check on a workflow's own page: a computer,
// the values a run would be given, and, for a workflow over rows, one row
// to fill its steps with; then each step's target as that computer's
// screen shows it now. Nothing is played.
export function CheckTargets({ version }: { version: WorkflowVersion }) {
  const inputs: Input[] = version.workflow?.Inputs ?? [];
  const rowsInput = inputs.find((i) => i.Type === "rows");
  const fields = inputs.filter((i) => i.Type !== "rows");
  const [computers, setComputers] = useState<Computer[]>([]);
  const [computer, setComputer] = useState("");
  const [row, setRow] = useState("");
  const [values, setValues] = useState<Record<string, string>>(() => Object.fromEntries(fields.map((i) => [i.Name, i.Default ?? ""])));
  const [found, setFound] = useState<TargetFound[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    listComputers().then(
      (cs) => {
        const fit = cs.filter((c) => c.last_health_check?.health?.system === version.workflow?.System);
        setComputers(fit);
        setComputer((c) => c || fit[0]?.id || "");
      },
      (err) => setError(errorText(err)),
    );
  }, [version]);

  // check asks the computer how its screen shows each step's target.
  async function check(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setFound(null);
    try {
      const columns = rowsInput?.Columns ?? [];
      const csv = rowsInput ? columns.join(",") + "\n" + row + "\n" : "";
      setFound(await checkTargets(computer, { workflow: version.id, version: version.version, inputs: values, rows_csv: csv }));
    } catch (err) {
      setError(errorText(err));
    }
    setBusy(false);
  }

  return (
    <>
      <form className="card form" onSubmit={check}>
        <div className="card-head">
          <h2>Check the targets on a computer</h2>
        </div>
        <p className="quiet small">
          Bring the computer's screen to where the workflow starts, then check: each step's target is looked for on the screen
          as it is now. Nothing is played.
        </p>
        <div className="row">
          <label className="field">
            <span>Computer</span>
            <ComputerSelect computers={computers} value={computer} onChange={setComputer} none="No computer of this workflow's system" />
          </label>
          <InputFields fields={fields} values={values} onChange={setValues} />
        </div>
        {rowsInput && (
          <label className="field">
            <span>One row to check with</span>
            <input
              className="code"
              value={row}
              onChange={(e) => setRow(e.target.value)}
              placeholder={(rowsInput.Columns ?? []).join(",")}
              required
            />
            <span className="hint">Its values, in this order and comma between: {(rowsInput.Columns ?? []).join(", ")}.</span>
          </label>
        )}
        <div className="actions">
          <button type="submit" disabled={busy || !computer}>
            {busy ? "Checking…" : "Check the targets"}
          </button>
        </div>
        {error && <p className="notice bad">{error}</p>}
      </form>
      {found && version.workflow && <Targets steps={version.workflow.Steps} found={found} rows={!!rowsInput} />}
    </>
  );
}
