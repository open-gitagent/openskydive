// Following a run as it plays: the run itself and its events as the Console
// streams them, and what the events say of a pause, of each step's words
// and of a chat's agent, for the run's page and for a trial shown on a
// recording's review.

import { useEffect, useState } from "react";
import { ConsoleError, followSessionEvents, getSession, NeedsToken, type Session, type SessionEvent, type Step } from "./api";
import { errorText } from "./ui";

// rowLeft is the runner's words for a row a person left (runner.errRowLeft):
// a step that ends with them was left, not failed.
export const rowLeft = "a person left the row";

// useRun follows run id, or nothing while id is "": the run, null until it
// is read, and its events from the first, each once. The stream is resumed
// after the last event read when it breaks, and the run read again as a row
// or the run ends. onError gets why following failed, and "" once it goes
// on again; it is not told when the Console asks for its access token, as
// the frame then asks the person and shows the screen afresh. A run the
// Console does not have is not asked for again.
// talkKeyPressed is the page's own event for a press of the computer's
// talk key, its detail "start" or "stop"; talkKeyFresh is how old, in
// milliseconds, a press may be and still count.
export const talkKeyPressed = "osd-talk-key";
const talkKeyFresh = 5000;

export function useRun(id: string, onError: (words: string) => void): { session: Session | null; events: SessionEvent[] } {
  const [session, setSession] = useState<Session | null>(null);
  const [events, setEvents] = useState<SessionEvent[]>([]);

  useEffect(() => {
    setSession(null);
    setEvents([]);
    if (!id) {
      return;
    }
    const stop = new AbortController();

    // newer shows a read of the run, unless the run is shown ended already
    // and this read, sent earlier and answered later, still has it playing.
    function newer(r: Session) {
      if (!stop.signal.aborted) {
        setSession((shown) => (shown?.ended_at && !r.ended_at ? shown : r));
      }
    }

    // follow reads the run, then its events until it ends. Each event read
    // moves after on, so a stream that breaks resumes past it and no event
    // shows twice.
    async function follow() {
      let after = 0;
      for (;;) {
        try {
          newer(await getSession(id));
          await followSessionEvents(
            id,
            after,
            (e) => {
              after = e.id;
              setEvents((all) => [...all, e]);
              // A press of the computer's talk key is passed to the
              // microphone as it comes: one read again later, as on a
              // page opened afterwards, is no press.
              if (e.kind === "talk_key" && Math.abs(Date.now() - Date.parse(e.at)) < talkKeyFresh) {
                window.dispatchEvent(new CustomEvent(talkKeyPressed, { detail: e.text }));
              }
              if (e.kind === "row_done" || e.kind === "session_ended") {
                getSession(id).then(newer, () => {});
              }
            },
            stop.signal,
          );
          // The stream ends with the run, or broke: which, the run says.
          const now = await getSession(id);
          newer(now);
          onError("");
          if (now.ended_at) {
            return;
          }
        } catch (err) {
          if (stop.signal.aborted || err instanceof NeedsToken) {
            return;
          }
          onError(errorText(err));
          if (err instanceof ConsoleError && err.status === 404) {
            return;
          }
        }
        if (stop.signal.aborted) {
          return;
        }
        await new Promise((r) => setTimeout(r, 1000));
      }
    }
    follow();
    return () => stop.abort();
  }, [id]);

  return { session, events };
}

// isPaused says whether the run is paused: its last pause not yet
// followed by a resume.
export function isPaused(events: SessionEvent[]): boolean {
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i].kind === "session_resumed") return false;
    if (events[i].kind === "session_paused") return true;
  }
  return false;
}

// actionsOf is each of steps' words by its id, those inside a for each or
// an if too.
export function actionsOf(steps: Step[] | null | undefined, into = new Map<string, string>()): Map<string, string> {
  for (const s of steps ?? []) {
    into.set(s.ID, s.Action);
    actionsOf(s.ForEach?.Steps, into);
    actionsOf(s.If?.Then, into);
    actionsOf(s.If?.Else, into);
  }
  return into;
}

// pausedBefore is the id of the step the run last paused before, "" when
// its computer does not say.
export function pausedBefore(events: SessionEvent[]): string {
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i].kind === "session_paused") return events[i].step ?? "";
  }
  return "";
}

// chatListens says whether a chat's agent listens: the chat has said its
// first word. Until then Comm Head is still setting the agent up, and
// would refuse a message.
export function chatListens(events: SessionEvent[]): boolean {
  return events.some((e) => ["agent_waiting", "person_message", "message", "tool_call", "task_stopped"].includes(e.kind));
}

// chatWaits says whether a chat's agent is done with its task and waits
// for the person: its last word was agent_waiting, with nothing told or
// done since.
export function chatWaits(events: SessionEvent[]): boolean {
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i].kind === "agent_waiting") {
      return true;
    }
    if (events[i].kind === "person_message" || events[i].kind === "tool_call" || events[i].kind === "message") {
      return false;
    }
  }
  return false;
}
