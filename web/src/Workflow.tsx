// One workflow's screen: a version's inputs and steps, its file to change
// and save as a new version, and the sessions that played the workflow.

import { Fragment, useEffect, useState, type FormEvent } from "react";
import {
  ConsoleError,
  getWorkflow,
  listComputers,
  listSessions,
  NeedsToken,
  saveWorkflow,
  type Input,
  type Session,
  type WorkflowVersion,
} from "./api";
import { go } from "./route";
import { computerName, errorText, FileProblem, outcomeState, outcomeWords, Outline, PageHead, Status, systemNames, Tabs, took, when } from "./ui";
import { SuggestedFixes } from "./Fixes";
import { CheckTargets } from "./Targets";
import { TriggersTab } from "./Triggers";
import { TextUpload } from "./Upload";

// Tab is one of the screen's tabs.
type Tab = "steps" | "file" | "sessions" | "triggers";

// tabs are the screen's tabs, in order, with their names.
const tabs: [Tab, string][] = [
  ["steps", "Steps"],
  ["file", "File"],
  ["sessions", "Sessions"],
  ["triggers", "Triggers"],
];

// WorkflowScreen is workflow id's screen: its newest version, or the one
// chosen, in its tabs. The newest is kept apart from the one shown, as
// the versions to choose from run up to it.
export function WorkflowScreen({ id }: { id: string }) {
  const [newest, setNewest] = useState<WorkflowVersion | null>(null);
  const [shown, setShown] = useState<WorkflowVersion | null>(null);
  const [tab, setTab] = useState<Tab>("steps");
  const [saved, setSaved] = useState(0);
  const [error, setError] = useState("");

  useEffect(() => {
    getWorkflow(id).then(
      (v) => {
        setNewest(v);
        setShown(v);
      },
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, [id]);

  // show reads version n, and shows it.
  async function show(n: number) {
    try {
      setShown(await getWorkflow(id, n));
      setSaved(0);
      setError("");
    } catch (err) {
      setError(errorText(err));
    }
  }

  // keep shows a version just saved, now the newest.
  function keep(v: WorkflowVersion) {
    setNewest(v);
    setShown(v);
    setSaved(v.version);
  }

  // refresh reads the newest version again after someone saved one
  // meanwhile, so it can be chosen; the version shown, and any change to
  // its file, stay as they are.
  async function refresh() {
    try {
      setNewest(await getWorkflow(id));
    } catch (err) {
      setError(errorText(err));
    }
  }

  if (!newest || !shown) {
    return (
      <main>
        <a className="back" href="#/workflows">
          ← Workflows
        </a>
        {error ? <p className="notice bad">{error}</p> : <p className="quiet">Reading the workflow…</p>}
      </main>
    );
  }
  return (
    <main>
      <a className="back" href="#/workflows">
        ← Workflows
      </a>
      <PageHead title={newest.name} lead={newest.description || "No description"}>
        <select
          aria-label="Version"
          value={shown.version}
          onChange={(e) => show(Number(e.target.value))}
          style={{ width: "auto" }}
        >
          {Array.from({ length: newest.version }, (_, i) => newest.version - i).map((n) => (
            <option key={n} value={n}>
              {n === newest.version ? `v${n}, the newest` : `v${n}`}
            </option>
          ))}
        </select>
        <button className="primary" onClick={() => go(`/run/-/${encodeURIComponent(id)}`)}>
          Run
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {!newest.workflow && (
        <div className="notice bad">
          <p>
            Version {newest.version}, the newest, no longer reads under the format's rules: it cannot run, and no trigger can be
            made for it, until a fixed file is saved as a new version. Its File tab shows the file, and saving a change there names each line still to fix.
          </p>
          {tab !== "file" && (
            <button className="small" onClick={() => setTab("file")}>
              Open the File tab
            </button>
          )}
        </div>
      )}
      <Tabs tabs={tabs} chosen={tab} onChoose={setTab} label="The workflow" panelClass="tab-panel">
        {tab === "steps" && <SuggestedFixes workflow={id} newest={newest.version} onSaved={keep} />}
        {tab === "steps" && <StepsTab version={shown} newest={newest.version} onFile={() => setTab("file")} />}
        {tab === "file" && (
          <FileTab key={shown.version} id={id} from={shown} newest={newest.version} saved={saved === shown.version} onSaved={keep} onConflict={refresh} />
        )}
        {tab === "sessions" && <SessionsTab id={id} />}
        {tab === "triggers" && (
          <TriggersTab
            id={id}
            system={newest.workflow?.System ?? ""}
            columns={newest.workflow?.Inputs?.find((i) => i.Type === "rows")?.Columns ?? []}
          />
        )}
      </Tabs>
    </main>
  );
}

// StepsTab is a version's system, inputs and steps. A version saved under
// rules the format has since changed cannot be read that way, only as its
// file.
//
// Its target check is made afresh for each version: the values typed and
// what a check found belong to one version's inputs and steps.
function StepsTab({ version, newest, onFile }: { version: WorkflowVersion; newest: number; onFile: () => void }) {
  const wf = version.workflow;
  if (!wf) {
    return (
      <div className="card empty">
        <p>
          Version {version.version} no longer reads under the format's rules, so its steps cannot be shown here. Its file still
          can: fix it there and save it as a new version.
        </p>
        <button onClick={onFile}>Open its file</button>
      </div>
    );
  }
  return (
    <>
      <section className="card">
        <dl className="facts">
          <dt>System</dt>
          <dd>{systemNames[wf.System] ?? wf.System}</dd>
          <dt>Version</dt>
          <dd>
            v{version.version}, saved {when(version.saved_at)}
            {version.version < newest && <span className="faint small"> · the newest is v{newest}</span>}
          </dd>
          <dt>Inputs</dt>
          <dd>
            <Inputs inputs={wf.Inputs} />
          </dd>
        </dl>
      </section>
      <section className="card">
        <Outline steps={wf.Steps} />
      </section>
      <CheckTargets key={version.version} version={version} />
    </>
  );
}

// Inputs is what a session gives a version, one input to a line.
function Inputs({ inputs }: { inputs: Input[] | null | undefined }) {
  if (!inputs || inputs.length === 0) {
    return <span className="quiet">None</span>;
  }
  return (
    <ul className="grid" style={{ gap: 6 }}>
      {inputs.map((input) => (
        <li key={input.Name}>
          {input.Name} <InputKind input={input} />
        </li>
      ))}
    </ul>
  );
}

// InputKind is how an input is given: rows by their columns, the sealed
// among them marked; a sealed value marked so; a text with its default,
// if it has one.
function InputKind({ input }: { input: Input }) {
  switch (input.Type) {
    case "rows":
      return (
        <>
          <span className="faint small">a rows file with</span>{" "}
          {(input.Columns ?? []).map((c) => (
            <Fragment key={c}>
              <span className="tag">{input.SealedColumns?.includes(c) ? `${c} · sealed` : c}</span>{" "}
            </Fragment>
          ))}
        </>
      );
    case "sealed":
      return <span className="tag">Sealed</span>;
  }
  return <span className="faint small">{input.Default ? `text, "${input.Default}" unless given` : "text"}</span>;
}

// FileTab is a version's file, to change here or replace with one chosen
// from the computer, and save as the version after the newest, newest: an
// older version saved so becomes the newest again. When someone saved a
// version meanwhile, it says so rather than save over it.
function FileTab({
  id,
  from,
  newest,
  saved,
  onSaved,
  onConflict,
}: {
  id: string;
  from: WorkflowVersion;
  newest: number;
  saved: boolean;
  onSaved: (v: WorkflowVersion) => void;
  onConflict: () => void;
}) {
  const [file, setFile] = useState(from.file ?? "");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  // unchanged is the newest version's own file, which saving would only
  // copy into a version that differs in nothing.
  const unchanged = from.version === newest && file === (from.file ?? "");

  // save saves the file as the version after the newest. The button waits
  // for the answer, so a double click is not taken for someone else's save.
  // A 409 is either that version saved by someone meanwhile ("already
  // saved: …") or a name another workflow has, whose words say so.
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setSaving(true);
    try {
      onSaved(await saveWorkflow(id, newest, file));
    } catch (err) {
      setSaving(false);
      if (err instanceof ConsoleError && err.status === 409 && err.message.startsWith("already saved")) {
        setError(`Someone saved version ${newest + 1} meanwhile: open the newest, make your change there, and save again.`);
        onConflict();
        return;
      }
      setError(errorText(err));
    }
  }

  return (
    <form className="card form" onSubmit={save}>
      <div className="card-head">
        <h2>Version {from.version}'s file</h2>
        <span className="faint small">saved {when(from.saved_at)}</span>
      </div>
      {saved && <p className="notice good">Saved as version {from.version}.</p>}
      {from.version < newest && (
        <p className="notice">
          This is version {from.version}. Saving it makes it version {newest + 1}, the newest; the versions between stay as they are.
        </p>
      )}
      <TextUpload label="Replace it with a file" accept=".yaml,.yml,text/yaml" onText={setFile} />
      <textarea
        className="code"
        aria-label="Workflow file (YAML)"
        value={file}
        onChange={(e) => setFile(e.target.value)}
        spellCheck={false}
        required
      />
      <div className="actions">
        <button type="submit" disabled={unchanged || saving}>
          {saving ? "Saving…" : `Save as version ${newest + 1}`}
        </button>
        {unchanged && <span className="faint small">Change the file to save it.</span>}
      </div>
      {error && <FileProblem text={error} />}
    </form>
  );
}

// sessionsShown is how many of the workflow's newest sessions the Sessions
// tab lists.
const sessionsShown = 200;

// SessionsTab is the sessions that played the workflow, any version,
// newest first, the newest sessionsShown of them, each opening its
// own screen.
function SessionsTab({ id }: { id: string }) {
  const [sessions, setSessions] = useState<Session[] | null>(null);
  const [older, setOlder] = useState(false);
  const [computers, setComputers] = useState(new Map<string, string>());
  const [error, setError] = useState("");

  useEffect(() => {
    Promise.all([listSessions(sessionsShown, { workflow: id }), listComputers()]).then(
      ([ss, cs]) => {
        setSessions(ss);
        setOlder(ss.length === sessionsShown);
        setComputers(new Map(cs.map((c) => [c.id, c.name])));
      },
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, [id]);

  if (error) {
    return <p className="notice bad">{error}</p>;
  }
  if (!sessions) {
    return <p className="quiet">Reading the sessions…</p>;
  }
  if (sessions.length === 0) {
    return (
      <div className="card empty">
        <p>No sessions of this workflow yet. Run it on a computer to play it.</p>
        <button onClick={() => go(`/run/-/${encodeURIComponent(id)}`)}>Run</button>
      </div>
    );
  }
  return (
    <>
      <div className="card flush">
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Status</th>
                <th>Version</th>
                <th>Computer</th>
                <th>Started</th>
                <th>Took</th>
              </tr>
            </thead>
            <tbody>
              {sessions.map((s) => {
                const path = `/sessions/${encodeURIComponent(s.id)}`;
                return (
                  <tr key={s.id} className="link" onClick={() => go(path)}>
                    <td>
                      <Status state={outcomeState(s.outcome)}>{outcomeWords(s.outcome)}</Status>
                    </td>
                    <td>v{s.workflow_version}</td>
                    <td>{computerName(computers, s.computer)}</td>
                    <td>
                      <a href={`#${path}`}>{when(s.started_at)}</a>
                    </td>
                    <td className="quiet">{took(s.started_at, s.ended_at)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>
      {older && <p className="quiet small">The newest {sessionsShown} sessions of this workflow are listed; older ones are kept, and open from their links.</p>}
    </>
  );
}

