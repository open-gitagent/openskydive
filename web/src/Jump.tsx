// The jump list: a box over the screen that finds a computer, a workflow, a
// run or an action by its words and opens it, from the top bar's search or
// with Ctrl or Cmd and K.

import { useEffect, useId, useMemo, useRef, useState } from "react";
import { listComputers, listSessions, listWorkflows } from "./api";
import { go } from "./route";
import { runName, when, workflowLabel } from "./ui";

// Kind is what a place in the jump list is, as the list shows it.
type Kind = "Action" | "Section" | "Workflow" | "Computer" | "Run";

// Place is one place the jump list goes to: its words, what it is, and its
// route.
interface Place {
  words: string;
  kind: Kind;
  to: string;
}

// actions are the things the jump list always offers to start.
const actions: Place[] = [
  { words: "Run a workflow", kind: "Action", to: "/run/-" },
  { words: "Ask the agent", kind: "Action", to: "/chat/-" },
  { words: "Record a workflow", kind: "Action", to: "/record/-" },
];

// runsShown is how many runs, the newest, the jump list offers; older ones
// are found on the Runs screen. foundShown is how many places it lists at
// once, few enough to read down.
const runsShown = 50;
const foundShown = 30;

// Jump is the jump list, open until it goes somewhere or onClose. It offers
// the actions and the frame's sections at once, and reads the computers,
// workflows and runs as it opens.
export function Jump({ sections, onClose }: { sections: { route: string; name: string }[]; onClose: () => void }) {
  const [text, setText] = useState("");
  const always = useMemo<Place[]>(() => [...actions, ...sections.map((s) => ({ words: s.name, kind: "Section" as const, to: `/${s.route}` }))], [sections]);
  const [places, setPlaces] = useState<Place[]>(always);
  const [chosen, setChosen] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const id = useId();

  // The list takes the focus as it opens, and gives it back to what had it,
  // as the search button, when it closes.
  useEffect(() => {
    const before = document.activeElement;
    input.current?.focus();
    return () => {
      if (before instanceof HTMLElement) {
        before.focus();
      }
    };
  }, []);

  useEffect(() => {
    Promise.all([listComputers(), listWorkflows(), listSessions(runsShown)]).then(
      ([cs, ws, ss]) => {
        const names = new Map(ws.map((w) => [w.id, w.name]));
        setPlaces([
          ...always,
          ...ws.map((w): Place => ({ words: workflowLabel(w), kind: "Workflow", to: `/workflows/${encodeURIComponent(w.id)}` })),
          ...cs.map((c): Place => ({ words: c.name, kind: "Computer", to: "/computers" })),
          ...ss.map(
            (s): Place => ({
              words: `${runName(s, names)} · ${when(s.started_at)}`,
              kind: "Run",
              to: `/runs/${encodeURIComponent(s.id)}`,
            }),
          ),
        ]);
      },
      () => {}, // the actions and sections alone still go somewhere
    );
  }, [always]);

  const found = useMemo(() => {
    const words = text.trim().toLowerCase().split(/\s+/).filter(Boolean);
    return places.filter((p) => words.every((w) => `${p.words} ${p.kind}`.toLowerCase().includes(w))).slice(0, foundShown);
  }, [text, places]);

  // open goes to place p and closes the list.
  function open(p: Place | undefined) {
    if (p) {
      go(p.to);
      onClose();
    }
  }

  // keyDown moves the choice with the arrows, opens it with Enter, and
  // closes the list with Escape.
  function keyDown(e: React.KeyboardEvent) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setChosen((n) => Math.min(n + 1, found.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setChosen((n) => Math.max(n - 1, 0));
    } else if (e.key === "Enter") {
      open(found[chosen]);
    } else if (e.key === "Escape") {
      onClose();
    }
  }

  return (
    <div className="jump-scrim" onClick={onClose}>
      <div className="jump" role="dialog" aria-modal="true" aria-label="Jump to" onClick={(e) => e.stopPropagation()}>
        <input
          ref={input}
          role="combobox"
          aria-expanded="true"
          aria-controls={`${id}-list`}
          aria-activedescendant={found[chosen] ? `${id}-${chosen}` : undefined}
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setChosen(0);
          }}
          onKeyDown={keyDown}
          placeholder="Find a workflow, a computer, a run or an action"
          aria-label="Find"
        />
        {found.length === 0 && <p className="faint">Nothing goes by those words.</p>}
        <ul role="listbox" id={`${id}-list`} aria-label="Places">
          {found.map((p, i) => (
            <li
              key={`${p.kind}:${p.to}:${p.words}`}
              id={`${id}-${i}`}
              role="option"
              aria-selected={i === chosen}
              onMouseEnter={() => setChosen(i)}
              onClick={() => open(p)}
            >
              <span>{p.words}</span>
              <span className="kind tag">{p.kind}</span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}
