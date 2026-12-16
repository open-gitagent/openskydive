// What the agent is doing in a chat, as a list a person can follow: what
// they said, each action in plain words as it starts and how it went,
// and what the agent answered.

import { useEffect, useRef, useState } from "react";
import type { SessionEvent } from "./api";
import { answerState, toolTitle } from "./Chat";

// Line is one line of the list: the person's words, an action of the
// agent's, the agent's words, or a note such as a stop.
interface Line {
  id: number;
  kind: "you" | "step" | "agent" | "note";
  text: string;
  // An action's: under way, done, or failed with why.
  state?: "doing" | "done" | "failed";
  why?: string;
}

// short keeps the start of words that may be long, as a text typed.
function short(words: unknown, most = 48): string {
  const text = typeof words === "string" ? words : "";
  return text.length > most ? text.slice(0, most - 1) + "…" : text;
}

// askedWords says an approval's question in plain words: "Allow
// click_element with {"x":234,"y":416}?" becomes "Clicking at 234, 416?".
// A question in another form, or one whose arguments were cut short, is
// shown as it is.
export function askedWords(text: string): string {
  const asked = /^Allow (\w+) with (\{.*\})\?(.*)$/s.exec(text);
  if (!asked) {
    return text;
  }
  try {
    return `${stepWords(asked[1], JSON.parse(asked[2]))}?${asked[3]}`;
  } catch {
    return text;
  }
}

// stepWords says an action in plain words from its tool and what it was
// called with, and why when the agent said, such as "Opening Google
// Chrome" or "Clicking to start a new document". A click's place on the
// screen is said only when no why is given, as it tells a person little.
export function stepWords(tool: string, input: Record<string, unknown> = {}): string {
  const why = short(input.why, 80).trim();
  if (!why) {
    return actionWords(tool, input);
  }
  const words = tool === "click_element" || tool === "double_click_element" ? "Clicking" : actionWords(tool, input);
  return /^to /i.test(why) ? `${words} ${why}` : `${words}: ${why}`;
}

// actionWords says an action in plain words from its tool and what it was
// called with, such as "Opening Google Chrome" or "Typing “hello”"; a
// tool it does not know is named as it is.
function actionWords(tool: string, input: Record<string, unknown>): string {
  const keys = (list: unknown) => (Array.isArray(list) ? list.join("+") : "");
  switch (tool) {
    case "open_app": {
      const pages = Array.isArray(input.urls) ? input.urls.map((u) => String(u).replace(/^https?:\/\/(www\.)?/, "").split(/[/?]/)[0]) : [];
      return `Opening ${short(input.name) || "an app"}${pages.length ? ` at ${pages.join(", ")}` : ""}`;
    }
    case "click_element":
    case "double_click_element":
      return typeof input.x === "number" ? `Clicking at ${input.x}, ${input.y}` : "Clicking";
    case "type_keys":
    case "paste_into":
      return `Typing “${short(input.text)}”`;
    case "fill_field":
      return `Filling in “${short(input.value)}”`;
    case "send_key":
      return `Pressing ${[keys(input.modifiers), String(input.key ?? "")].filter(Boolean).join("+")}`;
    case "send_shortcut":
      return `Pressing ${keys(input.keys)}`;
    case "read_window":
    case "read_table":
    case "outline_page":
      return "Reading the window";
    case "read_screen":
      return "Looking at the screen";
    case "find_windows":
    case "find_apps":
      return "Checking what is open";
    case "manage_window":
      return input.action === "focus" ? "Bringing the window forward" : `Window: ${short(input.action)}`;
    case "scroll":
      return "Scrolling";
    case "run_batch": {
      const steps = Array.isArray(input.steps) ? (input.steps as { tool?: string; args?: Record<string, unknown> }[]) : [];
      return steps.map((s) => stepWords(s.tool ?? "", s.args)).join(", then ") || "Doing several actions";
    }
  }
  return toolTitle(tool);
}

// whyOf is the first sentence of why an action failed, from the guard's
// words or the driver's answer.
function whyOf(result: string): string {
  let text = result.replace(/^failed: /, "");
  try {
    text = (JSON.parse(result) as { content?: { text?: string }[] }).content?.[0]?.text ?? text;
  } catch {
    // the guard's own words, not JSON
  }
  return short(text.split(/[.:\n]/)[0], 90);
}

// linesOf turns a chat's events into its list. spoken is what stands in
// for words the agent heard as sound, which says nothing to read.
function linesOf(events: SessionEvent[], spoken: string): Line[] {
  const lines: Line[] = [];
  for (const e of events) {
    if (e.kind === "person_message" && e.text && e.text !== spoken) {
      lines.push({ id: e.id, kind: "you", text: e.text });
    } else if (e.kind === "tool_call" && e.tool) {
      const refused = e.decision === "refuse";
      lines.push({ id: e.id, kind: "step", text: stepWords(e.tool, e.input), state: refused ? "failed" : "doing", why: refused ? whyOf(e.text ?? "") : undefined });
    } else if (e.kind === "tool_result") {
      const step = [...lines].reverse().find((l) => l.kind === "step" && l.state === "doing");
      if (step) {
        const went = answerState(e.text ?? "");
        step.state = went === "done" ? "done" : "failed";
        step.why = went === "done" ? undefined : whyOf(e.text ?? "");
      }
    } else if (e.kind === "message" && e.text) {
      lines.push({ id: e.id, kind: "agent", text: e.text });
    } else if (e.kind === "task_stopped") {
      lines.push({ id: e.id, kind: "note", text: "Stopped." });
    }
  }
  return lines;
}

// Activity is the list of a chat: the newest lines, the last in view. While
// the agent works with no action under way it is asking its model, shown
// as a line that counts the seconds, so a person sees it has not stopped.
// heard is what the person just said, shown before the chat has it.
export function Activity({ events, spoken, working, heard }: { events: SessionEvent[]; spoken: string; working: boolean; heard: string }) {
  const lines = linesOf(events, spoken).slice(-40);
  const thinking = working && lines.at(-1)?.state !== "doing";
  const [waited, setWaited] = useState(0);
  const end = useRef<HTMLLIElement>(null);
  const newest = events.at(-1)?.id ?? 0;
  useEffect(() => {
    setWaited(0);
    if (!thinking) {
      return;
    }
    const tick = window.setInterval(() => setWaited((s) => s + 1), 1000);
    return () => window.clearInterval(tick);
  }, [thinking, newest]);
  useEffect(() => {
    end.current?.scrollIntoView({ block: "nearest" });
  }, [newest, thinking, heard]);

  if (lines.length === 0 && !heard && !thinking) {
    return null;
  }
  return (
    <ol className="activity" aria-live="polite">
      {lines.map((l) => (
        <li key={l.id} className={`activity-line ${l.kind} ${l.state ?? ""}`}>
          <span className="activity-mark" aria-hidden="true" />
          <span className="activity-text">
            {l.text}
            {l.why && <span className="activity-why"> · {l.why}</span>}
          </span>
        </li>
      ))}
      {heard && (
        <li className="activity-line you sending">
          <span className="activity-mark" aria-hidden="true" />
          <span className="activity-text">{heard}</span>
        </li>
      )}
      {thinking && (
        <li className="activity-line step doing">
          <span className="activity-mark" aria-hidden="true" />
          <span className="activity-text">
            Working out the next step… <span className="activity-why">{waited > 0 ? `${waited}s` : ""}</span>
          </span>
        </li>
      )}
      <li ref={end} className="activity-end" />
    </ol>
  );
}
