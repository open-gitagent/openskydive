// The agents' screen: the agent definitions the Console keeps, each with
// the model that runs it, the editor that adds or changes one, and what
// the model services offer.

import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import {
  addAgent,
  ConsoleError,
  getAgent,
  listAgents,
  listModels,
  NeedsToken,
  saveAgent,
  type Agent,
  type Offered,
} from "./api";
import { errorText, modelChoices, PageHead, Tabs, usualLiveModel, usualModel, when, type ModelChoice } from "./ui";

// Agents is the screen. editing is the agent being changed, "new" for one
// being added, or null when the editor is closed.
export function Agents() {
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [offered, setOffered] = useState<Offered[] | null>(null);
  const [offeredFailed, setOfferedFailed] = useState<unknown>(null);
  const [editing, setEditing] = useState<Agent | "new" | null>(null);
  const [error, setError] = useState("");

  // load reads the agent definitions again, after any change to them.
  async function load() {
    try {
      setAgents(await listAgents());
      setError("");
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    }
  }

  useEffect(() => {
    load();
    listModels().then(setOffered, setOfferedFailed);
  }, []);

  const choices = modelChoices(offered ?? []);
  return (
    <main>
      <PageHead
        title="Agents that step in"
        lead="An agent here is a definition (agent.yaml, SOUL.md, RULES.md) and the model that runs it. In a session it takes over only a step whose target is not found."
      >
        <button className="primary" onClick={() => setEditing(editing === "new" ? null : "new")}>
          {editing === "new" ? "Close" : "Add an agent"}
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {editing && (
        <AgentEditor
          key={editing === "new" ? "new" : editing.id}
          agent={editing === "new" ? null : editing}
          choices={choices}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            load();
          }}
        />
      )}
      {agents && agents.length === 0 && !editing && (
        <div className="card empty">
          <p>No agents yet. Add the first: its files, and the model that runs it.</p>
          <button onClick={() => setEditing("new")}>Add an agent</button>
        </div>
      )}
      <div className="grid two">
        {agents?.map((a) => (
          <AgentCard key={a.id} agent={a} model={choices.find((m) => m.ref === a.model)} onChange={() => setEditing(a)} />
        ))}
      </div>
      <ModelsOffered offered={offered} failed={offeredFailed} />
    </main>
  );
}

// AgentCard is one agent definition's newest version: what it is, the
// model that runs it, by its name there when the Console's services list
// it, and when it was saved.
function AgentCard({ agent, model, onChange }: { agent: Agent; model: ModelChoice | undefined; onChange: () => void }) {
  return (
    <article className="card">
      <div className="card-head">
        <h2>{agent.name}</h2>
        <span className="tag">{agent.label}</span>
      </div>
      <p className="quiet">{agent.description}</p>
      <dl className="facts">
        <dt>Runs on</dt>
        <dd>
          <code>{agent.model}</code>
          {model && model.name !== agent.model.slice(model.connector.length + 1) && <span className="faint small"> · {model.name}</span>}
        </dd>
        <dt>Harness</dt>
        <dd>{harnessNames[agent.harness] ?? agent.harness}</dd>
        <dt>Version</dt>
        <dd>{agent.version}</dd>
        <dt>Saved</dt>
        <dd>{when(agent.saved_at)}</dd>
      </dl>
      <div className="actions">
        <button className="quiet" onClick={onChange}>
          Change
        </button>
      </div>
    </article>
  );
}

// files are a definition's files in the order the editor shows them.
const files = ["agent.yaml", "SOUL.md", "RULES.md"];

// fileHints say what each file holds, as the Console checks it.
const fileHints: Record<string, string> = {
  "agent.yaml":
    "Three fields and no other: name (lower-case letters, digits and -, starting with a letter), version (a label such as 0.1.0) and description.",
  "SOUL.md": "Who the agent is and how it works. It must not be blank.",
  "RULES.md": "What it must and must not do. It may be left empty.",
};

// starter is a new agent's files: a definition that passes the Console's
// checks, to be made the agent's own.
const starter: Record<string, string> = {
  "agent.yaml": [
    "name: new-agent",
    "version: 0.1.0",
    "description: Takes over a workflow's step whose target is not found, through the desktop tools.",
    "",
  ].join("\n"),
  "SOUL.md": [
    "# New agent",
    "",
    "You work the apps on a computer's desktop as a careful person would, through",
    "the desktop tools and nothing else. A workflow plays its recorded steps on",
    "its own; you are given a step only when its target is not found on the",
    "screen. Do that one step, as the step says, and stop.",
    "",
    "## How to work",
    "",
    "1. Find the window with `find_windows`.",
    "2. Read the window with `read_window` before you act.",
    "3. Act on elements by their tokens: `fill_field`, `click_element`,",
    "   `type_keys`, `send_key`.",
    "4. Read the window again and check the step's effect before you say you",
    "   are done.",
    "",
  ].join("\n"),
  "RULES.md": [
    "# Rules",
    "",
    "- Do only the step you are given.",
    "- Touch only the app the step names.",
    "- Type sealed values (`⟪name⟫`) exactly as written.",
    "- Never guess between elements that look alike: say a person must decide.",
    "- Never accept a security, certificate, sign-in or elevation prompt.",
    "",
  ].join("\n"),
};

// harnessNames are the harnesses an agent runs in, in words.
const harnessNames: Record<string, string> = {
  gitagent: "gitagent (the default)",
  own: "Comm Head's own loop",
  live: "Live: one open connection to a real-time model",
};

// AgentEditor adds an agent, or changes agent: the model that runs it and
// its three files, each on its own tab. choices are the models the
// Console's services list, offered as the person types; a model of a
// service the Console has no key for is typed by name.
function AgentEditor({
  agent,
  choices,
  onClose,
  onSaved,
}: {
  agent: Agent | null;
  choices: ModelChoice[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [loaded, setLoaded] = useState<Agent | null>(null);
  const [texts, setTexts] = useState<Record<string, string> | null>(agent ? null : starter);
  const [model, setModel] = useState(agent?.model ?? usualModel);
  const [harness, setHarness] = useState(agent?.harness ?? "gitagent");
  const [tab, setTab] = useState(files[0]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const card = useRef<HTMLFormElement>(null);

  // The editor comes into view; a change starts from the agent's files as
  // last saved.
  useEffect(() => {
    card.current?.scrollIntoView({ behavior: "smooth", block: "start" });
    if (agent) {
      getAgent(agent.id).then(
        (a) => {
          setLoaded(a);
          setTexts(a.files ?? {});
          setModel(a.model);
          setHarness(a.harness);
        },
        (err) => setError(errorText(err)),
      );
    }
  }, [agent]);

  // save sends the files, RULES.md left out when empty. A change is saved
  // as the version after the one it was read from.
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!texts) {
      return;
    }
    const sent = Object.fromEntries(Object.entries(texts).filter(([name, text]) => name !== "RULES.md" || text.trim() !== ""));
    setSaving(true);
    setError("");
    try {
      if (loaded) {
        await saveAgent(loaded.id, loaded.version, model.trim(), harness, sent);
      } else {
        await addAgent(model.trim(), harness, sent);
      }
      onSaved();
    } catch (err) {
      setError(
        err instanceof ConsoleError && err.status === 409
          ? "Someone saved a newer version of this agent meanwhile. Copy your change, close, and change the newer version."
          : errorText(err),
      );
      setSaving(false);
    }
  }

  // chooseHarness takes the harness h, and with it the usual model of its
  // kind when the model is still the usual one of the other kind: the live
  // harness needs a real-time model, the others one that is not.
  function chooseHarness(h: string) {
    setHarness(h);
    setModel((m) => {
      if (h === "live") {
        return m.trim() === usualModel ? usualLiveModel : m;
      }
      return m.trim() === usualLiveModel ? usualModel : m;
    });
  }

  const listID = useId();
  return (
    <form className="card form" ref={card} onSubmit={save}>
      <div className="card-head">
        <h2>{agent ? `Change ${agent.name}` : "Add an agent"}</h2>
        {loaded && <span className="faint small">from version {loaded.version}</span>}
      </div>
      <label className="field">
        <span>Model that runs it</span>
        <input value={model} onChange={(e) => setModel(e.target.value)} list={listID} placeholder={usualModel} spellCheck={false} required />
        <datalist id={listID}>
          {choices.map((m) => (
            <option key={m.ref} value={m.ref}>
              {m.name}
            </option>
          ))}
        </datalist>
        <span className="faint small">
          A connector and a name, such as <code>{usualModel}</code>. The computer's vault must hold that connector's key, named as{" "}
          <code>{(model.split(":")[0].trim() || "openai") + "-api-key"}</code>.
        </span>
      </label>
      <label className="field">
        <span>Harness that runs it</span>
        <select value={harness} onChange={(e) => chooseHarness(e.target.value)}>
          {Object.entries(harnessNames).map(([value, words]) => (
            <option key={value} value={value}>
              {words}
            </option>
          ))}
        </select>
        <span className="faint small">
          gitagent runs it beside Comm Head. Its own loop Comm Head runs itself, with the same tools and guard; a computer
          without gitagent runs every agent there. Live is that loop on one open connection to a real-time model, such as{" "}
          <code>{usualLiveModel}</code>, which answers fastest.
        </span>
      </label>
      <Tabs tabs={files.map((name): [string, string] => [name, name])} chosen={tab} onChoose={setTab} label="The definition's files" panelClass="form">
        {texts ? (
          <>
            <p className="faint small">{fileHints[tab]}</p>
            <textarea
              className="code"
              aria-label={tab}
              value={texts[tab] ?? ""}
              onChange={(e) => setTexts({ ...texts, [tab]: e.target.value })}
              spellCheck={false}
            />
          </>
        ) : (
          !error && <p className="quiet">Reading its files…</p>
        )}
      </Tabs>
      <div className="actions">
        <button type="submit" disabled={saving || !texts}>
          {saving ? "Saving…" : "Save"}
        </button>
        <button type="button" className="link" onClick={onClose}>
          Cancel
        </button>
      </div>
      {error && (
        <div className="notice bad">
          {error.split("\n").map((line, i) => (
            <p key={i}>{line}</p>
          ))}
        </div>
      )}
    </form>
  );
}

// ModelsOffered is what each model service the Console has a key for
// offers, which a definition can run on: a connector to a part, closed
// until opened, as a service may list a hundred models. failed is why
// they could not be listed.
function ModelsOffered({ offered, failed }: { offered: Offered[] | null; failed: unknown }) {
  return (
    <section>
      {failed instanceof ConsoleError && failed.status === 503 ? (
        <p className="notice">
          The Console has no key for a model service, so it lists no models: set CONSOLE_OPENAI_KEY or CONSOLE_ANTHROPIC_KEY. An agent can still be
          given its model by name.
        </p>
      ) : failed && !(failed instanceof NeedsToken) ? (
        <p className="notice bad">{errorText(failed)}</p>
      ) : null}
      {offered?.map((o) => (
        <details className="card" key={o.connector}>
          <summary>
            <code>{o.connector}</code> <span className="faint small">· {o.problem ? "not listed" : `${o.models.length} to run an agent on`}</span>
          </summary>
          {o.problem && <p className="notice bad">{o.problem}</p>}
          {o.models.length > 0 && (
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Name it as</th>
                    <th>Called</th>
                    <th>Description</th>
                  </tr>
                </thead>
                <tbody>
                  {o.models.map((m) => (
                    <tr key={m.id}>
                      <td>
                        <code>
                          {o.connector}:{m.id}
                        </code>
                      </td>
                      <td>
                        {m.name}
                        {m.model && <span className="faint small"> · {m.model}</span>}
                      </td>
                      <td className="quiet small">{m.description}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </details>
      ))}
    </section>
  );
}
