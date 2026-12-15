// The microphone beside a chat's message box: a person says a message
// in place of typing it, and reads the words before sending them.

import { useEffect, useRef, useState } from "react";
import { hearSpeech } from "./api";
import { Icon } from "./Icon";
import { errorText } from "./ui";

// canRecord is whether this browser can record the microphone here. A
// browser gives none to a page loaded over http from another computer.
const canRecord = typeof MediaRecorder !== "undefined" && !!navigator.mediaDevices?.getUserMedia;

// Speak is the microphone button: one click starts listening, the next
// stops, and the words said are given to onWords, for the message box to
// show. Nothing is sent to the agent here: speech is misheard now and
// then, so the person reads the words and sends them. It shows nothing in
// a browser that cannot record.
export function Speak({ disabled, onWords }: { disabled: boolean; onWords: (words: string) => void }) {
  const [state, setState] = useState<"idle" | "listening" | "reading">("idle");
  const [problem, setProblem] = useState("");
  const recorder = useRef<MediaRecorder | null>(null);

  // A person who leaves the chat while speaking is no longer heard, and
  // what they said so far goes nowhere.
  useEffect(
    () => () => {
      const rec = recorder.current;
      if (rec) {
        rec.onstop = null;
        rec.stream.getTracks().forEach((t) => t.stop());
      }
    },
    [],
  );

  // listen asks the browser for the microphone and records until stopped;
  // the clip then goes to the Console, which answers with its words.
  async function listen() {
    setProblem("");
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch {
      setProblem("The browser gave no microphone: allow it for this page, then try again");
      return;
    }
    const parts: Blob[] = [];
    const rec = new MediaRecorder(stream);
    rec.ondataavailable = (e) => parts.push(e.data);
    rec.onstop = async () => {
      // The browser shows the microphone as in use until its tracks stop.
      stream.getTracks().forEach((t) => t.stop());
      recorder.current = null;
      setState("reading");
      try {
        const words = await hearSpeech(new Blob(parts, { type: rec.mimeType }));
        if (words) {
          onWords(words);
        } else {
          setProblem("No words were heard");
        }
      } catch (err) {
        setProblem(errorText(err));
      }
      setState("idle");
    };
    recorder.current = rec;
    rec.start();
    setState("listening");
  }

  if (!canRecord) {
    return null;
  }
  return (
    <>
      <button
        type="button"
        className={state === "listening" ? "small primary" : "small quiet"}
        onClick={() => (state === "listening" ? recorder.current?.stop() : listen())}
        disabled={disabled || state === "reading"}
        aria-pressed={state === "listening"}
        aria-label={state === "listening" ? "Stop listening" : "Speak a message"}
        title={state === "listening" ? "Listening: click to stop" : state === "reading" ? "Reading what was said" : "Speak a message"}
      >
        <Icon name={state === "listening" ? "stop" : "mic"} />
      </button>
      {problem && (
        <span className="speak-problem bad-text small" role="status">
          {problem}
        </span>
      )}
    </>
  );
}
