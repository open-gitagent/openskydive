// The page's frame: the sections down the left (folding to a rail of
// icons), the screen's bar with the theme, which screen the address's hash
// names, and the Console's access token, asked for when the Console wants
// it.

import { useEffect, useState, type FormEvent } from "react";
import { Agents } from "./Agents";
import { needsTokenEvent, saveToken } from "./api";
import { Audit } from "./Audit";
import { Computers } from "./Computers";
import { Icon } from "./Icon";
import { Jump } from "./Jump";
import { Logo, Mark } from "./Logo";
import { Overview } from "./Overview";
import { RecordingScreen, StartRecordingScreen } from "./Recording";
import { Recordings } from "./Recordings";
import { Run } from "./Run";
import { SessionScreen } from "./Session";
import { SetupScreen } from "./Setup";
import { Sessions } from "./Sessions";
import { Talk } from "./Talk";
import { Vault } from "./Vault";
import { WorkflowScreen } from "./Workflow";
import { useRoute } from "./route";
import { keep, kept } from "./ui";
import { Workflows } from "./Workflows";

// sections are the sections down the left. Talk and Setup are what a
// person on their own computer needs; the rest, for running workflows on
// many computers, is folded under Advanced until asked for.
const sections = [
  { group: "", route: "talk", name: "Talk", icon: "mic" },
  { group: "", route: "setup", name: "Setup", icon: "system" },
  { group: "Advanced", route: "overview", name: "Overview", icon: "overview" },
  { group: "Advanced", route: "runs", name: "Runs", icon: "runs" },
  { group: "Advanced", route: "workflows", name: "Workflows", icon: "workflows" },
  { group: "Advanced", route: "recordings", name: "Recordings", icon: "recordings" },
  { group: "Advanced", route: "computers", name: "Computers", icon: "computers" },
  { group: "Advanced", route: "agents", name: "Agents", icon: "agents" },
  { group: "Advanced", route: "vault", name: "Vault", icon: "vault" },
  { group: "Advanced", route: "audit", name: "Audit log", icon: "audit" },
];

// sectionOf is the section a screen belongs to: starting a recording
// belongs with the recordings, a run started or followed with runs, and no
// screen is Talk.
function sectionOf(screen: string | undefined): string {
  switch (screen) {
    case "record":
      return "recordings";
    case "run":
    case "chat":
    case "sessions":
      return "runs";
    case undefined:
      return "talk";
  }
  return screen;
}

// The themes the person may pick: "" follows the computer's.
type Theme = "" | "light" | "dark";

// nextTheme is the theme the theme button turns to, and themeWords what
// each is called.
const nextTheme: Record<Theme, Theme> = { "": "light", light: "dark", dark: "" };
const themeWords: Record<Theme, string> = { "": "Theme: as the computer", light: "Theme: light", dark: "Theme: dark" };
const themeIcons: Record<Theme, string> = { "": "system", light: "sun", dark: "moon" };

// jumpKeys are the keys that open the jump list as this computer's keyboard
// names them: "⌘K" on a Mac, "Ctrl K" on Windows and Linux.
const jumpKeys = /Mac|iPhone|iPad/.test(navigator.userAgent) ? "⌘K" : "Ctrl K";

// App is the page: the sections, the screen's bar, the token form when the
// Console asks for its token, and the screen the route names. A token given
// reloads the screen. A run's page folds the sections to a rail, unless the
// person chose otherwise.
export function App() {
  const route = useRoute();
  const [needsToken, setNeedsToken] = useState(false);
  const [reloads, setReloads] = useState(0);
  const [theme, setTheme] = useState<Theme>(() => kept("osd-theme") as Theme);
  const [foldChoice, setFoldChoice] = useState(() => kept("osd-fold"));
  const [open, setOpen] = useState(false);
  const [jumping, setJumping] = useState(false);
  const [advanced, setAdvanced] = useState(() => kept("osd-advanced") === "shown");

  useEffect(() => {
    const asked = () => setNeedsToken(true);
    window.addEventListener(needsTokenEvent, asked);
    return () => window.removeEventListener(needsTokenEvent, asked);
  }, []);

  // Ctrl or Cmd and K open the jump list, from anywhere on the page.
  useEffect(() => {
    const opened = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setJumping(true);
      }
    };
    window.addEventListener("keydown", opened);
    return () => window.removeEventListener("keydown", opened);
  }, []);

  useEffect(() => {
    const root = document.documentElement;
    if (theme) {
      root.setAttribute("data-theme", theme);
    } else {
      root.removeAttribute("data-theme");
    }
    keep("osd-theme", theme);
  }, [theme]);

  const [screen, id, sub] = route;
  useEffect(() => setOpen(false), [screen, id]);
  const section = sectionOf(screen);
  const onRun = (screen === "runs" || screen === "sessions") && !!id;
  const folded = foldChoice ? foldChoice === "folded" : onRun;
  const here = sections.find((s) => s.route === section);

  // showAdvanced shows or folds away the Advanced sections, kept for the
  // next visit.
  function showAdvanced() {
    keep("osd-advanced", advanced ? "" : "shown");
    setAdvanced(!advanced);
  }

  // fold folds or opens the sections, kept for the next visit.
  function fold() {
    const v = folded ? "open" : "folded";
    setFoldChoice(v);
    keep("osd-fold", v);
  }

  return (
    <div className={`frame${folded ? " folded" : ""}${open ? " open" : ""}`}>
      <aside className="sidebar" aria-label="Sections">
        <a className="brand" href="#/talk" aria-label="OpenSkydive, talk">
          <span className="brand-full">
            <Logo height={15} />
          </span>
          <span className="brand-mark">
            <Mark height={16} />
          </span>
        </a>
        <nav aria-label="Sections">
          {["", "Advanced"].map((g) => (
            <div key={g}>
              {g && (
                <button className="nav-group nav-advanced" onClick={showAdvanced} aria-expanded={advanced}>
                  {g} {advanced ? "▾" : "▸"}
                </button>
              )}
              {sections
                .filter((s) => s.group === g && (!g || advanced || s.route === section))
                .map((s) => (
                  <a
                    key={s.route}
                    className="nav-item"
                    href={`#/${s.route}`}
                    aria-current={section === s.route ? "page" : undefined}
                    title={folded ? s.name : undefined}
                  >
                    <Icon name={s.icon} />
                    <span className="nav-text">{s.name}</span>
                  </a>
                ))}
            </div>
          ))}
        </nav>
        <div className="sidebar-foot">
          <button className="icon-button nav-item fold-button" onClick={fold} title={folded ? "Open the sections" : "Fold the sections"}>
            <Icon name={folded ? "unfold" : "fold"} />
            <span className="nav-text">{folded ? "Open" : "Fold"}</span>
          </button>
        </div>
      </aside>
      <div className="scrim" onClick={() => setOpen(false)} />
      <div className="content">
        <header className="content-bar">
          <button className="icon-button menu-button" onClick={() => setOpen(true)} aria-label="Open the sections">
            <Icon name="menu" />
          </button>
          <span className="crumbs">
            <Mark height={12} />
            {here?.name ?? ""}
          </span>
          <div className="end">
            <button className="search-box" onClick={() => setJumping(true)} aria-label="Search workflows, computers, runs and actions">
              <Icon name="search" />
              <span>Search</span>
              <kbd>{jumpKeys}</kbd>
            </button>
            <button className="icon-button" onClick={() => setTheme(nextTheme[theme])} title={themeWords[theme]} aria-label={themeWords[theme]}>
              <Icon name={themeIcons[theme]} />
            </button>
          </div>
        </header>
        {needsToken && (
          <TokenForm
            onSaved={() => {
              setNeedsToken(false);
              setReloads((n) => n + 1);
            }}
          />
        )}
        <div key={`${route.join("/")}#${reloads}`}>{screenFor(screen, id, sub)}</div>
      </div>
      {jumping && <Jump sections={sections} onClose={() => setJumping(false)} />}
    </div>
  );
}

// screenFor is the screen a route names: Talk when it names none.
// Record, run and chat take a computer, "-" or none for the person to
// choose, and run a workflow too: #/run/-/w_1 runs w_1 on a computer to
// choose.
// Runs were once sessions: #/sessions/... still opens them.
function screenFor(screen: string | undefined, id: string | undefined, sub: string | undefined) {
  const computer = id === "-" ? "" : id ?? "";
  switch (screen) {
    case "record":
      return <StartRecordingScreen computer={computer} />;
    case "recordings":
      return id ? <RecordingScreen id={id} /> : <Recordings />;
    case "run":
      return <Run computer={computer} workflow={sub ?? ""} opening="workflow" />;
    case "chat":
      return <Run computer={computer} workflow="" opening="chat" />;
    case "runs":
    case "sessions":
      return id ? <SessionScreen id={id} /> : <Sessions />;
    case "computers":
      return <Computers />;
    case "vault":
      return <Vault />;
    case "audit":
      return <Audit />;
    case "workflows":
      return id ? <WorkflowScreen id={id} /> : <Workflows />;
    case "agents":
      return <Agents />;
    case "overview":
      return <Overview />;
    case "setup":
      return <SetupScreen />;
  }
  return <Talk />;
}

// TokenForm asks for the Console's access token, which this tab keeps until
// it closes.
function TokenForm({ onSaved }: { onSaved: () => void }) {
  const [token, setToken] = useState("");

  // save keeps the token and tries the Console again.
  function save(e: FormEvent) {
    e.preventDefault();
    saveToken(token.trim());
    onSaved();
  }

  return (
    <form className="card over form" onSubmit={save}>
      <h2>This Console asks for its access token</h2>
      <label className="field">
        <span>Access token</span>
        <input type="password" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" required />
      </label>
      <div className="actions">
        <button type="submit" className="primary">
          Continue
        </button>
      </div>
    </form>
  );
}
