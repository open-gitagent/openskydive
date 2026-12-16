// The microphone beside a chat's message box: a person says a message
// in place of typing it. A live agent's model hears the recording
// itself; for any other the words are read from it first.

import { useEffect, useRef, useState } from "react";
import { hearSpeech } from "./api";
import { talkKeyPressed } from "./follow";
import { Icon } from "./Icon";
import { errorText } from "./ui";

// canRecord is whether this browser can record the microphone here. A
// browser gives none to a page loaded over http from another computer.
const canRecord = typeof MediaRecorder !== "undefined" && !!navigator.mediaDevices?.getUserMedia;

// clipRate is how many samples a second a clip holds, and clipSeconds the
// longest clip a session takes.
const clipRate = 24000;
const clipSeconds = 30;

// clipOf turns a recording into the clip a live agent's model hears: one
// channel of 16-bit samples, clipRate a second, the low byte first, in
// base64. It gives "" for a recording longer than a session takes.
async function clipOf(recording: Blob): Promise<string> {
  const audio = new AudioContext();
  try {
    const heard = await audio.decodeAudioData(await recording.arrayBuffer());
    if (heard.duration > clipSeconds) {
      return "";
    }
    const again = new OfflineAudioContext(1, Math.max(1, Math.ceil(heard.duration * clipRate)), clipRate);
    const source = again.createBufferSource();
    source.buffer = heard;
    source.connect(again.destination);
    source.start();
    const samples = (await again.startRendering()).getChannelData(0);
    const bytes = new Uint8Array(samples.length * 2);
    const view = new DataView(bytes.buffer);
    samples.forEach((v, i) => view.setInt16(i * 2, Math.round(Math.max(-1, Math.min(1, v)) * 32767), true));
    let text = "";
    for (let i = 0; i < bytes.length; i += 0x8000) {
      text += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    }
    return btoa(text);
  } finally {
    audio.close();
  }
}

// beep sounds a short tone, so a person who starts or stops listening
// with the computer's talk key hears it without seeing the page.
function beep(pitch: number) {
  const audio = new AudioContext();
  const tone = audio.createOscillator();
  const gain = audio.createGain();
  tone.frequency.value = pitch;
  gain.gain.value = 0.08;
  tone.connect(gain).connect(audio.destination);
  tone.onended = () => audio.close();
  tone.start();
  tone.stop(audio.currentTime + 0.12);
}

// Speak is the microphone button: one click starts listening, the next
// stops, and the words said are given to onWords, which sends them or
// shows them in the message box. With onClip, the recording is first
// offered as a clip, for an agent whose model hears it itself; the words
// are read from it only when onClip does not take it. Ctrl+Shift+Space
// does what the click does, from anywhere on the page, so a task is said
// without the mouse; and the computer's talk key, tapped twice, starts
// listening from any program, until its next press stops it. It shows nothing in a browser that cannot record.
export function Speak({
  disabled,
  onWords,
  onClip,
}: {
  disabled: boolean;
  onWords: (words: string) => void;
  onClip?: (clip: string) => Promise<boolean>;
}) {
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
      const recording = new Blob(parts, { type: rec.mimeType });
      if (onClip) {
        // A recording the browser cannot turn into a clip is read as
        // words, like one the agent does not take.
        const clip = await clipOf(recording).catch(() => "");
        if (clip && (await onClip(clip))) {
          setState("idle");
          return;
        }
      }
      try {
        const words = await hearSpeech(recording);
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

  // toggle starts listening, or stops it; it does nothing while the
  // words of the last recording are still being read.
  function toggle() {
    if (disabled || state === "reading") {
      return;
    }
    if (state === "listening") {
      recorder.current?.stop();
    } else {
      listen();
    }
  }
  // The key calls the newest toggle, which knows whether it listens.
  const press = useRef(toggle);
  press.current = toggle;
  useEffect(() => {
    if (!canRecord) {
      return;
    }
    const pressed = (e: KeyboardEvent) => {
      if (e.code === "Space" && e.ctrlKey && e.shiftKey && !e.repeat) {
        e.preventDefault();
        press.current();
      }
    };
    window.addEventListener("keydown", pressed);
    return () => window.removeEventListener("keydown", pressed);
  }, []);

  // The computer's talk key starts listening and stops it, each with a
  // tone; a start while listening, or a stop while not, does nothing.
  const listens = useRef(false);
  listens.current = state === "listening";
  useEffect(() => {
    if (!canRecord) {
      return;
    }
    const pressed = (e: Event) => {
      const start = (e as CustomEvent<string>).detail === "start";
      if (start !== listens.current) {
        beep(start ? 880 : 440);
        press.current();
      }
    };
    window.addEventListener(talkKeyPressed, pressed);
    return () => window.removeEventListener(talkKeyPressed, pressed);
  }, []);

  if (!canRecord) {
    return null;
  }
  return (
    <>
      <button
        type="button"
        className={state === "listening" ? "small primary" : "small quiet"}
        onClick={toggle}
        disabled={disabled || state === "reading"}
        aria-pressed={state === "listening"}
        aria-label={state === "listening" ? "Stop listening" : "Speak a message"}
        title={
          state === "listening"
            ? "Listening: click or press Ctrl+Shift+Space to stop"
            : state === "reading"
              ? "Reading what was said"
              : "Speak a message (Ctrl+Shift+Space)"
        }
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
