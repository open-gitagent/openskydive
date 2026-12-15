// The workflows' screen: each workflow's newest version, each opening its
// own screen, the way to record one, and a form that adds one from its
// file.

import { useEffect, useRef, useState, type FormEvent } from "react";
import { addWorkflow, draftWorkflow, listWorkflows, NeedsToken, type WorkflowVersion } from "./api";
import { go } from "./route";
import { errorText, FileProblem, PageHead, ModelSelect, useAction, useModels, when } from "./ui";
import { TextUpload } from "./Upload";

// Workflows is the screen. When the Console asks for its access token, the
// page's frame asks the person for it.
export function Workflows() {
  const [workflows, setWorkflows] = useState<WorkflowVersion[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [drafting, setDrafting] = useState(false);
  const [error, setError] = useState("");

  // The Console lists them by name, as pickers want; this screen shows
  // the newest saved first, as the one just saved is the one looked for.
  useEffect(() => {
    listWorkflows().then(
      (ws) => setWorkflows([...ws].sort((a, b) => Date.parse(b.saved_at) - Date.parse(a.saved_at))),
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, []);

  return (
    <main>
      <PageHead
        title="Recorded once, played many times"
        lead="A workflow is a task's steps, recorded as a person does it once on a computer. A session plays it again with new inputs, row after row. Each change is saved as a new version."
      >
        <button className="quiet" onClick={() => setDrafting(!drafting)}>
          {drafting ? "Close the description" : "Draft from a description"}
        </button>
        <button className="quiet" onClick={() => setAdding(!adding)}>
          {adding ? "Close the file form" : "Add from a file"}
        </button>
        <button className="primary" onClick={() => go("/record/-")}>
          Record a workflow
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {drafting && <DraftWorkflow />}
      {adding && <AddWorkflow />}
      {workflows && workflows.length === 0 && !adding && (
        <div className="card empty">
          <p>No workflows yet. Record the first: do the task once on a computer, and the Console keeps its steps.</p>
          <div className="actions">
            <button onClick={() => go("/record/-")}>Record a workflow</button>
            <button className="link" onClick={() => setAdding(true)}>
              Or add its file
            </button>
          </div>
        </div>
      )}
      {workflows && workflows.length > 0 && (
        <div className="card flush">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Version</th>
                  <th>Saved</th>
                </tr>
              </thead>
              <tbody>
                {workflows.map((w) => {
                  const path = `/workflows/${encodeURIComponent(w.id)}`;
                  return (
                    <tr key={w.id} className="link" onClick={() => go(path)}>
                      <td>
                        <a href={`#${path}`}>{w.name}</a>
                        {w.description && <p className="quiet small">{w.description}</p>}
                      </td>
                      <td>v{w.version}</td>
                      <td className="quiet">{when(w.saved_at)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </main>
  );
}

// DraftWorkflow has a model write a workflow's first draft from a
// task described in words, then hands the file to the person to read,
// change and add. The draft's targets are the model's guesses, so the
// form says to check them on a computer.
//
// The draft shows below the form, out of sight on a short window, so the
// form says it is ready, and the page moves to it.
function DraftWorkflow() {
  const [description, setDescription] = useState("");
  const [system, setSystem] = useState("windows");
  const models = useModels();
  const [busy, setBusy] = useState(false);
  const [draft, setDraft] = useState<{ file: string; problems: string[] } | null>(null);
  const [error, setError] = useState("");
  const drafted = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (draft) {
      drafted.current?.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  }, [draft]);

  // write asks for the draft.
  async function write(e: FormEvent) {
    e.preventDefault();
    setError("");
    setBusy(true);
    setDraft(null);
    try {
      setDraft(await draftWorkflow(description, system, models.chosen));
    } catch (err) {
      setError(errorText(err));
    }
    setBusy(false);
  }

  return (
    <>
      <form className="card form" onSubmit={write}>
        <div className="card-head">
          <h2>Draft a workflow from a description</h2>
        </div>
        <p className="quiet">
          Describe the task step by step, naming the windows, fields and buttons as the screen shows them. A model writes
          a first draft of the file. Its targets are guesses: read it, add it, then use Check the targets on New run, or record
          the task, before it plays.
        </p>
        <label className="field">
          <span>The task</span>
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            rows={6}
            placeholder="Open the bank app. For each account: press Create, put the account's name in Account Name, …"
            required
          />
        </label>
        <div className="row">
          <label className="field">
            <span>System</span>
            <select value={system} onChange={(e) => setSystem(e.target.value)}>
              <option value="windows">Windows</option>
              <option value="darwin">macOS</option>
              <option value="linux">Linux</option>
            </select>
          </label>
          <label className="field">
            <span>Written by</span>
            <ModelSelect models={models} />
          </label>
        </div>
        <div className="actions">
          <button type="submit" disabled={busy || !models.chosen}>
            {busy ? "Writing…" : "Write the draft"}
          </button>
        </div>
        {draft && (
          <p className="notice good">
            The draft is ready, below: read it, change what is wrong, then press Add the workflow.{" "}
            <button type="button" className="link" onClick={() => drafted.current?.scrollIntoView({ behavior: "smooth", block: "start" })}>
              Show the draft
            </button>
          </p>
        )}
        {(error || models.error) && <p className="notice bad">{error || models.error}</p>}
      </form>
      {draft && (
        <div ref={drafted}>
          <AddWorkflow key={draft.file} title="The draft, to read and add" first={draft.file} problems={draft.problems} />
        </div>
      )}
    </>
  );
}

// AddWorkflow adds a workflow from its file, pasted or chosen, as its
// version 1, then opens it. first is a file to start from, as a draft,
// title the card's, and problems what the format finds wrong with it.
function AddWorkflow({ title = "Add a workflow from its file", first = "", problems = [] }: { title?: string; first?: string; problems?: string[] }) {
  const [file, setFile] = useState(first);
  const { busy, error, act } = useAction();

  // add saves the file, then shows the new workflow. A second click while
  // it is on its way adds nothing, as each add makes a workflow of its own.
  function add(e: FormEvent) {
    e.preventDefault();
    act("add", async () => {
      const v = await addWorkflow(file);
      go(`/workflows/${encodeURIComponent(v.id)}`);
    });
  }

  return (
    <form className="card form" onSubmit={add}>
      <div className="card-head">
        <h2>{title}</h2>
      </div>
      <p className="quiet">
        A workflow's file in YAML, as another workflow's File tab shows one. It is kept as version 1 once it keeps the format's rules.
      </p>
      <TextUpload label="Choose the file" accept=".yaml,.yml,text/yaml" onText={setFile} />
      <label className="field">
        <span>Or paste it</span>
        <textarea className="code" value={file} onChange={(e) => setFile(e.target.value)} spellCheck={false} required />
      </label>
      {problems.length > 0 && file === first && (
        <div className="notice bad">
          The format finds this wrong with the draft:
          <ul>
            {problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </div>
      )}
      <div className="actions">
        <button type="submit" disabled={busy !== ""}>
          {busy ? "Adding…" : "Add the workflow"}
        </button>
      </div>
      {error && <FileProblem text={error} />}
    </form>
  );
}
