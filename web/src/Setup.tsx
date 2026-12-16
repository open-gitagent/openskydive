// The Setup screen: the model service's key a person enters, and what the
// computer and the browser must allow before the agent can work and hear.

import { useEffect, useState, type FormEvent } from "react";
import {
  askPermission,
  checkHealth,
  getAgent,
  getPermissions,
  getSetup,
  listAgents,
  listComputers,
  saveAgent,
  saveKey,
  setSettings,
  type Agent,
  type Computer,
  type Permissions,
  type Setup,
  type SystemPermissions,
} from "./api";
import { go } from "./route";
import { errorText, keep, kept, usualModel } from "./ui";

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
      <section className="card form">
        <h2>3. How the agent works</h2>
        <AsksRow />
        <ThinksRow />
        {computer && <PicturesRow computer={computer} onChanged={setComputer} />}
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

// asksKey is where this browser keeps whether Talk's agent asks first.
const asksKey = "talk-permissions";

// talkPermissions is the permission mode Talk starts its chat in: the
// agent asks before it sends, saves or closes, unless the person chose on
// the Setup screen that it does not.
export function talkPermissions(): Permissions {
  return kept(asksKey) === "auto" ? "auto" : "ask";
}

// AsksRow is the choice whether Talk's agent asks before an action that
// sends, saves or closes something. It holds for the next chat.
function AsksRow() {
  const [asks, setAsks] = useState(talkPermissions() === "ask");

  // choose keeps the choice in this browser.
  function choose(on: boolean) {
    keep(asksKey, on ? "ask" : "auto");
    setAsks(on);
  }

  return (
    <div className="setup-row">
      <div className="setup-what">
        <strong>Approvals</strong> <span className={asks ? "tag good" : "tag"}>{asks ? "Asks first" : "Does not ask"}</span>
        <div className="quiet small">
          {asks
            ? "The agent asks you before it sends, saves or closes something. You answer in the island."
            : "The agent goes on without asking."}{" "}
          A change holds from the next chat.
        </div>
      </div>
      <div className="setup-enter">
        <button type="button" onClick={() => choose(!asks)}>
          {asks ? "Do not ask" : "Ask first"}
        </button>
      </div>
    </div>
  );
}

// thinksKey is where this browser keeps whether Talk's model thinks.
const thinksKey = "talk-thinking";

// talkThinks reports whether Talk's model thinks before each answer: off
// unless the person turned it on on the Setup screen, as a person waits on
// each step.
export function talkThinks(): boolean {
  return kept(thinksKey) === "on";
}

// ThinksRow is the choice whether Talk's model thinks before each answer:
// slower, and more careful with a task of several steps. It holds for the
// next chat.
function ThinksRow() {
  const [thinks, setThinks] = useState(talkThinks());

  // choose keeps the choice in this browser.
  function choose(on: boolean) {
    keep(thinksKey, on ? "on" : "off");
    setThinks(on);
  }

  return (
    <div className="setup-row">
      <div className="setup-what">
        <strong>Thinking</strong> <span className={thinks ? "tag good" : "tag"}>{thinks ? "On" : "Off"}</span>
        <div className="quiet small">
          {thinks
            ? "The model thinks before each step: one to three seconds slower, more careful with longer tasks."
            : "The model answers at once: fastest."}{" "}
          A change holds from the next chat.
        </div>
      </div>
      <div className="setup-enter">
        <button type="button" onClick={() => choose(!thinks)}>
          {thinks ? "Turn off" : "Turn on"}
        </button>
      </div>
    </div>
  );
}

// PicturesRow is the computer's screenshots setting: whether a picture of
// its screen is taken for the agent and sent to the model. Its Comm Head
// keeps it, and changes it only between chats.
function PicturesRow({ computer, onChanged }: { computer: Computer; onChanged: (c: Computer) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const now = computer.last_health_check?.health?.screenshots;

  // send sends the setting, and reads the computer again to show it.
  async function send(screenshots: "on" | "off") {
    setBusy(true);
    setError("");
    try {
      await setSettings(computer.id, { screenshots });
      await checkHealth(computer.id);
      const all = await listComputers();
      onChanged(all.find((c) => c.id === computer.id) ?? computer);
    } catch (err) {
      setError(errorText(err));
    }
    setBusy(false);
  }

  if (!now) {
    return null;
  }
  return (
    <div className="setup-row">
      <div className="setup-what">
        <strong>Screen pictures</strong> <span className={now === "on" ? "tag good" : "tag"}>{now === "on" ? "On" : "Off"}</span>
        <div className="quiet small">
          {now === "on"
            ? "The model is sent a picture of the screen before each step, which is the fast way."
            : "No picture of the screen is taken for the agent or sent to the model. It reads windows as text, which is slower."}
          {computer.in_use && " It changes between chats: end this chat first."}
        </div>
      </div>
      <div className="setup-enter">
        <button type="button" disabled={busy || !!computer.in_use} onClick={() => send(now === "on" ? "off" : "on")}>
          {now === "on" ? "Turn off" : "Turn on"}
        </button>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </div>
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
