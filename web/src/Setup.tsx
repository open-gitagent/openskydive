// The Setup screen: the model service's key a person enters, and what the
// computer and the browser must allow before the agent can work and hear.

import { useEffect, useState, type FormEvent } from "react";
import {
  askPermission,
  getAgent,
  getPermissions,
  getSetup,
  listAgents,
  listComputers,
  saveAgent,
  saveKey,
  type Agent,
  type Computer,
  type Setup,
  type SystemPermissions,
} from "./api";
import { go } from "./route";
import { errorText, usualModel } from "./ui";

// usualClaudeModel is the model an agent runs on with a Claude key alone.
const usualClaudeModel = "anthropic:claude-opus-5-5";

// services are the model services a key is entered for, with what each
// key gives.
const services = [
  {
    connector: "openai",
    name: "OpenAI",
    gives: "Voice and typed chats: the agent hears you as you speak and answers at once.",
    where: "platform.openai.com → API keys",
  },
  {
    connector: "anthropic",
    name: "Claude",
    gives: "Typed chats. Voice needs an OpenAI key: with a Claude key alone the microphone is off.",
    where: "console.anthropic.com → API keys",
  },
];

// usualAgent is the name of the agent the quick start adds, which Talk
// starts a chat with.
export const usualAgent = "operator";

// fitAgent sets that agent to what the keys can run, and answers the
// agents as they are then: GPT with an OpenAI key, Claude with a Claude
// key alone, both in Comm Head's own loop, which is given the screen as
// it works. An agent left on the live harness is moved too, as Talk runs
// one loop. With no key, or an agent a person
// changed to another model with a key, nothing is changed.
export async function fitAgent(keys: Record<string, boolean>): Promise<Agent[]> {
  const agents = await listAgents();
  const listed = agents.find((a) => a.name === usualAgent);
  const want = { model: keys.openai ? usualModel : usualClaudeModel, harness: "own" };
  const runs = listed && listed.harness !== "live" && keys[listed.model.split(":")[0]];
  if (!listed || runs || !(keys.openai || keys.anthropic)) {
    return agents;
  }
  const agent = await getAgent(listed.id);
  await saveAgent(agent.id, agent.version, want.model, want.harness, agent.files ?? {});
  return listAgents();
}

// SetupScreen is the Setup screen: a key for each service, then the
// permissions of the first computer, which on a person's own computer is
// this one, and the browser's microphone.
export function SetupScreen() {
  const [setup, setSetup] = useState<Setup | null>(null);
  const [computer, setComputer] = useState<Computer | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    getSetup().then(setSetup, (err) => setError(errorText(err)));
    listComputers().then((all) => setComputer(all[0] ?? null), (err) => setError(errorText(err)));
  }, []);

  if (!setup) {
    return <p className="notice">{error || "Reading the setup…"}</p>;
  }
  const ready = Object.values(setup.keys).some(Boolean);
  return (
    <div className="grid setup" style={{ gap: 24 }}>
      <section className="card form">
        <h2>1. Your model key</h2>
        <p className="quiet small">
          The agent thinks with a model service you hold a key for. The key is checked with the service, kept in a file on this
          computer that only you can read, and sent nowhere else.
        </p>
        {!setup.enter && (
          <p className="notice">
            This Console takes its keys from its settings (CONSOLE_OPENAI_KEY, CONSOLE_ANTHROPIC_KEY), so none is entered here.
          </p>
        )}
        {services.map((s) => (
          <KeyForm key={s.connector} service={s} has={!!setup.keys[s.connector]} enter={setup.enter} onSaved={setSetup} />
        ))}
      </section>
      <section className="card form">
        <h2>2. Permissions</h2>
        {computer ? <SystemRows computer={computer} /> : <p className="notice">No computer is added yet, so there is nothing to check.</p>}
        <MicrophoneRow />
      </section>
      <div className="actions">
        <button type="button" className="primary" disabled={!ready} onClick={() => go("/talk")}>
          {ready ? "Start talking" : "Enter a key first"}
        </button>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </div>
  );
}

// KeyForm is one service's key: whether the Console has one, and a box to
// enter or replace it. A key the service refuses says why and is not kept.
function KeyForm({
  service,
  has,
  enter,
  onSaved,
}: {
  service: (typeof services)[number];
  has: boolean;
  enter: boolean;
  onSaved: (s: Setup) => void;
}) {
  const [key, setKey] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  // save sends the key, then sets the agent to what the keys can run.
  async function save(e: FormEvent) {
    e.preventDefault();
    setSaving(true);
    setError("");
    try {
      const s = await saveKey(service.connector, key);
      await fitAgent(s.keys);
      setKey("");
      onSaved(s);
    } catch (err) {
      setError(errorText(err));
    }
    setSaving(false);
  }

  return (
    <form className="setup-row" onSubmit={save}>
      <div className="setup-what">
        <strong>{service.name}</strong> <span className={has ? "tag good" : "tag"}>{has ? "Key set" : "No key"}</span>
        <div className="quiet small">{service.gives}</div>
      </div>
      {enter && (
        <div className="setup-enter">
          <input
            type="password"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            placeholder={has ? "Paste a new key to replace it" : `Paste your key (${service.where})`}
            autoComplete="off"
            aria-label={`${service.name} key`}
          />
          <button type="submit" className={has ? "" : "primary"} disabled={saving || !key.trim()}>
            {saving ? "Checking…" : "Save"}
          </button>
        </div>
      )}
      {error && <p className="notice bad">{error}</p>}
    </form>
  );
}

// permissionRows are the system's permissions, with why each is needed.
const permissionRows: { name: keyof SystemPermissions; title: string; why: string }[] = [
  { name: "accessibility", title: "Accessibility", why: "Lets the agent read what is on screen, click and type." },
  { name: "screen", title: "Screen Recording", why: "Lets the agent see the screen and you watch it work." },
];

// SystemRows shows what the computer's system lets the agent do, read
// again every few seconds, as a person grants one in the system's own
// settings. Grant has the system ask and open those settings.
function SystemRows({ computer }: { computer: Computer }) {
  const [granted, setGranted] = useState<SystemPermissions | null>(null);
  const [asked, setAsked] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    let gone = false;
    const read = () =>
      getPermissions(computer.id).then(
        (p) => !gone && (setGranted(p), setError("")),
        (err) => !gone && setError(errorText(err)),
      );
    read();
    const again = setInterval(read, 3000);
    return () => {
      gone = true;
      clearInterval(again);
    };
  }, [computer.id]);

  // grant has the system ask for the permission name.
  async function grant(name: keyof SystemPermissions) {
    setAsked(name);
    try {
      setGranted(await askPermission(computer.id, name));
    } catch (err) {
      setError(errorText(err));
    }
  }

  if (!granted) {
    return <p className="notice">{error || `Asking ${computer.name}…`}</p>;
  }
  return (
    <>
      {permissionRows.map((p) => (
        <div className="setup-row" key={p.name}>
          <div className="setup-what">
            <strong>{p.title}</strong> <span className={granted[p.name] ? "tag good" : "tag"}>{granted[p.name] ? "Allowed" : "Not yet"}</span>
            <div className="quiet small">{p.why}</div>
          </div>
          {!granted[p.name] && (
            <div className="setup-enter">
              <button type="button" className="primary" onClick={() => grant(p.name)}>
                Grant…
              </button>
            </div>
          )}
          {asked === p.name && !granted[p.name] && (
            <p className="notice">
              System Settings is open: turn OpenSkydive on in the list. {p.name === "screen" && "Then quit OpenSkydive and open it again, as macOS asks."}
            </p>
          )}
        </div>
      ))}
      {error && <p className="notice bad">{error}</p>}
    </>
  );
}

// MicrophoneRow shows whether this browser lets the page hear, and asks
// for it: the browser shows its own request.
function MicrophoneRow() {
  const [state, setState] = useState<"granted" | "denied" | "prompt">("prompt");
  const [error, setError] = useState("");

  useEffect(() => {
    navigator.permissions
      ?.query({ name: "microphone" as PermissionName })
      .then((status) => {
        setState(status.state);
        status.onchange = () => setState(status.state);
      })
      .catch(() => undefined); // a browser that cannot say: the button still asks
  }, []);

  // allow asks the browser for the microphone, and lets go of it at once.
  async function allow() {
    setError("");
    try {
      const heard = await navigator.mediaDevices.getUserMedia({ audio: true });
      heard.getTracks().forEach((t) => t.stop());
      setState("granted");
    } catch (err) {
      setState("denied");
      setError(`The browser did not allow the microphone: ${errorText(err)}`);
    }
  }

  return (
    <div className="setup-row">
      <div className="setup-what">
        <strong>Microphone</strong> <span className={state === "granted" ? "tag good" : "tag"}>{state === "granted" ? "Allowed" : "Not yet"}</span>
        <div className="quiet small">Lets you speak to the agent from this page. Voice needs an OpenAI key.</div>
      </div>
      {state !== "granted" && (
        <div className="setup-enter">
          <button type="button" className="primary" onClick={allow}>
            Allow…
          </button>
        </div>
      )}
      {error && <p className="notice bad">{error}</p>}
    </div>
  );
}
