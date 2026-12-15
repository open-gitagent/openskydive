// An agent improving a recording's draft: the card that asks it to, each
// change it made in plain words with its reason and Undo, and what it
// wanted that the Console's code could not prove.

import { useState } from "react";
import { getRecording, NeedsToken, undoWritten, writeRecording, type Op, type Recording, type RecordingStep, type Written } from "./api";
import { errorText, stepKind, stepTarget, ModelSelect, type Models } from "./ui";

// Was is a step as the list showed it before the agent changed the draft:
// its number, from 1, and its words. A step the agent deleted or merged
// away is in the list no more, so its change is told from this.
type Was = Map<string, { n: number; action: string }>;

// wasOf is the steps as the list shows them now, by id.
function wasOf(steps: RecordingStep[]): Was {
  return new Map(steps.map((s, i) => [s.id, { n: i + 1, action: s.action }]));
}

// verbs are what a step of each kind does to its element, for a step whose
// element is now named by a column.
const verbs: Record<string, string> = { Click: "clicks", Set: "fills", Choose: "chooses in", Press: "presses keys on", Wait: "waits for", Find: "reads", Point: "points at" };

// shownWords is what a line of a step's evidence says shows, in words:
// `+ dialog "Thanks for submitting"` is "Thanks for submitting shows", and
// `~ textbox "Total": "0" → "42"` is `Total shows "42"`. A line of another
// form is given as it is.
function shownWords(line: string): string {
  const m = line.match(/^[+~] \S+ "(.*?)"(?:: ".*?" → "(.*)"| = "(.*)")?$/);
  if (!m) {
    return line;
  }
  const value = m[2] ?? m[3];
  return value === undefined ? `${m[1]} shows` : `${m[1]} shows "${value}"`;
}

// range is steps' numbers, such as "steps 7–9" or "step 8": as the list
// shows them now when every one is still there, else as it showed them
// before the agent's changes (was), else, for steps neither knows, "a
// step" or "3 steps".
function range(ids: string[], now: Was, was: Was): string {
  const from = ids.every((id) => now.has(id)) ? now : was;
  const ns = ids.map((id) => from.get(id)?.n).filter((n): n is number => n !== undefined).sort((a, b) => a - b);
  if (ns.length !== ids.length || ns.length === 0) {
    return ids.length > 1 ? `${ids.length} steps` : "a step";
  }
  return ns.length === 1 ? `step ${ns[0]}` : `steps ${ns[0]}–${ns[ns.length - 1]}`;
}

// changeWords is a change in plain words: as made (done), such as "Made
// steps 7–9 one step: Put the row's dob in Date of Birth", or as the agent
// wanted it, such as "Make steps 7–9 one step". steps are the steps as
// they are now, and was as they were before the agent's changes, for the
// ones that are gone.
function changeWords(op: Op, done: boolean, steps: RecordingStep[], was: Was): string {
  const now = wasOf(steps);
  const at = (id: string | undefined) => range(id ? [id] : [], now, was);
  const step = steps.find((s) => s.id === op.step);
  const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
  switch (op.op) {
    case "delete": {
      const gone = was.get(op.step ?? "") ?? now.get(op.step ?? "");
      return `${done ? "Deleted" : "Delete"} ${at(op.step)}${gone ? `: ${gone.action}` : ""}`;
    }
    case "merge": {
      const into = steps.find((s) => s.id === op.into?.step);
      const one = done && into ? `: ${into.action}` : op.into?.value ? `, which puts ${op.into.value}` : "";
      return `${done ? "Made" : "Make"} ${range(op.steps ?? [], now, was)} one step${one}`;
    }
    case "bind": {
      const verb = step ? verbs[stepKind(step.step)] : undefined;
      if (op.field === "name") {
        return done
          ? `${cap(at(op.step))} now ${verb ?? "acts on"} the row's ${op.column}`
          : `Have ${at(op.step)} act on the element named by the row's ${op.column}`;
      }
      return done ? `${cap(at(op.step))} now puts the row's ${op.column}` : `Have ${at(op.step)} put the row's ${op.column}`;
    }
    case "check": {
      const after = (step && stepTarget(step.step)?.Name) || at(op.step);
      const shows = op.shows?.line ? shownWords(op.shows.line) : `the element of ${at(op.shows?.step)} shows what it showed`;
      return done ? `After ${after}, checks that ${shows}` : `Check, after ${after}, that ${shows}`;
    }
    case "restart":
      return done ? "Each row starts from the start page" : "Start each row from the start page";
    case "note":
      return `A note on ${at(op.step)}: ${op.text ?? ""}`;
  }
  return op.op;
}

// AgentWrites is "Let the agent improve the draft": a model reads
// what was recorded, the page before and after each action, and asks for
// changes of the few kinds the Console's code can prove from it; the rest
// are refused. Each change that stands shows in plain words with the
// agent's reason and Undo; each refused one with code's reason. onRemake
// runs a change that makes the draft again and throws what the Console
// refused.
export function AgentWrites({
  recording,
  models,
  onRemake,
}: {
  recording: Recording;
  models: Models;
  onRemake: (change: () => Promise<Recording>) => Promise<boolean>;
}) {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  // refused are the changes the agent wanted the last time it was asked
  // that code could not prove; null until it has been asked on this page.
  const [refused, setRefused] = useState<Written[] | null>(null);
  const [was, setWas] = useState<Was>(new Map());
  const written = recording.written ?? [];

  // run runs a change of the draft named name, its error shown here.
  async function run(name: string, change: () => Promise<Recording>) {
    setBusy(name);
    setError("");
    try {
      await onRemake(change);
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    } finally {
      setBusy("");
    }
  }

  // write asks the agent, keeping the steps as they were numbered before
  // it changed them, then reads the recording as it now is.
  function write() {
    const before = wasOf(recording.steps);
    run("write", async () => {
      const answer = await writeRecording(recording.id, models.chosen);
      setWas((old) => new Map([...before, ...old]));
      setRefused(answer.skipped ?? []);
      return getRecording(recording.id);
    });
  }

  // undo undoes the change numbered n; the Console answers the recording
  // as it then is.
  function undo(n: number) {
    run(`undo-${n}`, () => undoWritten(recording.id, n));
  }

  return (
    <section className="card">
      <div className="card-head">
        <h2>Let the agent improve the draft</h2>
      </div>
      <p className="quiet small">
        A model reads what you recorded, with the page before and after each thing you did (sealed values and anything that
        looks secret only as marks), and makes several presses one step, binds a value you typed to its column, adds a check of
        what a step should leave showing, or has each row start from the start page.
      </p>
      <p className="notice">
        The agent can only make changes the Console's code can prove from what you recorded: nothing is made up. To be sure the
        draft plays for every row, try it with two rows.
      </p>
      <div className="actions">
        <ModelSelect models={models} />
        <button className="small" disabled={!models.chosen || busy !== ""} onClick={write}>
          {busy === "write" ? "Reading what you recorded…" : written.length > 0 ? "Ask it again" : "Improve the draft"}
        </button>
      </div>
      {refused && written.length === 0 && refused.length === 0 && <p className="notice good">The agent found nothing to change.</p>}
      {written.length > 0 && (
        <div className="grid" style={{ gap: 10 }}>
          <span className="label">{written.length === 1 ? "The change it made" : `The ${written.length} changes it made`}</span>
          {written.map((w) => (
            <div key={w.n} className="grid" style={{ gap: 4 }}>
              <p>{changeWords(w.op, true, recording.steps, was)}</p>
              {w.op.why && <p className="quiet small">{w.op.why}</p>}
              <div className="actions">
                <button className="small quiet" disabled={busy !== ""} onClick={() => undo(w.n)}>
                  {busy === `undo-${w.n}` ? "Undoing…" : "Undo"}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}
      {refused && refused.length > 0 && (
        <div className="grid" style={{ gap: 10 }}>
          <span className="label">What it wanted but could not be proven</span>
          {refused.map((w, i) => (
            <div key={i} className="grid" style={{ gap: 4 }}>
              <p>{changeWords(w.op, false, recording.steps, was)}</p>
              <p className="problem small">Not made: {w.skipped}</p>
            </div>
          ))}
        </div>
      )}
      {(error || models.error) && <p className="notice bad">{error || models.error}</p>}
    </section>
  );
}
