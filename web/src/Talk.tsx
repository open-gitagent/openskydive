// The Talk screen, where the page opens: one box to say what the agent
// should do on this computer, which starts a chat and shows it.

import { useEffect, useState, type FormEvent } from "react";
import { checkHealth, getSetup, listComputers, startChat, type Agent, type Computer, type Setup } from "./api";
import { go } from "./route";
import { fitAgent, usualAgent } from "./Setup";
import { errorText, whyNoAgent } from "./ui";

// Talk starts a chat on the first computer, which on a person's own
// computer is this one, with the agent the keys can run: the live agent
// when there is one, which hears speech and watches the screen. A Console
// with no key yet shows the Setup screen first. A chat already going is
// opened, not started twice.
export function Talk() {
  const [setup, setSetup] = useState<Setup | null>(null);
  const [computers, setComputers] = useState<Computer[] | null>(null);
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [task, setTask] = useState("");
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    const failed = (err: unknown) => setError(errorText(err));
    getSetup()
      .then((s) => {
        if (s.enter && !Object.values(s.keys).some(Boolean)) {
          go("/setup");
        }
        setSetup(s);
        return fitAgent(s.keys);
      })
      .then(setAgents, failed);
    // Whether the agent can work on the computer is known from its health,
    // which a computer just added was never asked for.
    listComputers()
      .then(async (all) => {
        if (all[0]) {
          await checkHealth(all[0].id).catch(() => undefined); // what is wrong is said below, from the computer
        }
        return listComputers();
      })
      .then(setComputers, failed);
  }, []);

  if (!setup || !computers || !agents) {
    return <p className="notice">{error || "Getting ready…"}</p>;
  }
  const computer = computers[0];
  const agent = agents.find((a) => a.name === usualAgent) ?? agents[0];
  const live = agent?.harness === "live";
  const blocked = !computer
    ? "No computer is added yet: add this one under Advanced, Computers."
    : !agent
      ? "No agent is added yet: add one under Advanced, Agents."
      : whyNoAgent(computer, agents);

  // start starts the chat with what was typed, or with nothing to speak
  // to it at once, then shows it.
  async function start(e: FormEvent) {
    e.preventDefault();
    setStarting(true);
    setError("");
    try {
      const s = await startChat(computer.id, agent.id, task.trim(), "ask", live);
      go(`/runs/${encodeURIComponent(s.id)}`);
    } catch (err) {
      setError(errorText(err));
      setStarting(false);
    }
  }

  return (
    <form className="talk" onSubmit={start}>
      <h1>What should I do on this computer?</h1>
      <p className="quiet">
        {live
          ? "Type it, or start and speak: tap Fn twice to talk, and once more to send. Say something new at any time to change the task."
          : "Type it, then tell the agent more while it works. Voice needs an OpenAI key."}
      </p>
      <textarea
        rows={3}
        value={task}
        onChange={(e) => setTask(e.target.value)}
        placeholder="Open Slack and tell the team I am running ten minutes late."
        maxLength={2000}
        autoFocus
      />
      {computer?.in_use?.chat ? (
        <div className="actions">
          <a href={`#/runs/${encodeURIComponent(computer.in_use.id)}`}>Open the chat in progress</a>
        </div>
      ) : (
        <div className="actions">
          <button type="submit" className="primary" disabled={starting || !!blocked || !!computer?.in_use}>
            {starting ? "Starting…" : task.trim() ? "Start" : live ? "Start and speak" : "Start"}
          </button>
        </div>
      )}
      {blocked && <p className="notice">{blocked}</p>}
      {error && <p className="notice bad">{error}</p>}
      <p className="quiet small">
        {agent && `${agent.name} runs on ${agent.model.replace(":", ", ")}. `}
        It asks before it sends, submits, saves or closes, and never deletes. <a href="#/setup">Setup</a> holds your key and the
        permissions.
      </p>
    </form>
  );
}
