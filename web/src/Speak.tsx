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

// loud is the least loudness, from 0 to 1, above which the person is
// taken to be speaking, and quietFor how many milliseconds of quiet end
// what they were saying.
const loud = 0.02;
const quietFor = 1200;

// A sound is speech once it was loud for this many looks, a tenth of a
// second each: a key, a click or a cough is shorter. While the agent
// works it takes more, as what is sent then stops what the agent is
// doing.
const looksForSpeech = 3;
const looksToInterrupt = 6;

// clipOf turns a recording into the clip a live agent's model hears: one
// channel of 16-bit samples, clipRate a second, the low byte first, in
// base64. The first skip seconds, in which nobody spoke, are left out. It
// gives "" for a recording longer than a session takes.
async function clipOf(recording: Blob, skip: number): Promise<string> {
  const audio = new AudioContext();
  try {
    const heard = await audio.decodeAudioData(await recording.arrayBuffer());
    const length = heard.duration - skip;
    if (length > clipSeconds) {
      return "";
    }
    const again = new OfflineAudioContext(1, Math.max(1, Math.ceil(length * clipRate)), clipRate);
    const source = again.createBufferSource();
    source.buffer = heard;
    source.connect(again.destination);
    source.start(0, skip);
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
// shows them in the message box. While it listens, each thing said goes
// as soon as the person pauses, so nobody waits for a click to be heard. With onClip, the recording is first
// offered as a clip, for an agent whose model hears it itself; the words
// are read from it only when onClip does not take it. Ctrl+Shift+Space
// does what the click does, from anywhere on the page, so a task is said
// without the mouse; and the computer's talk key, tapped twice, starts
// listening from any program, until its next press stops it. It shows
// nothing in a browser that cannot record.
//
// With orb it is drawn as the Talk screen's orb, a large round button
// that shows listening, or the agent working (busy), by how it moves.
export function Speak({
  disabled,
  onWords,
  onClip,
  orb,
  busy,
}: {
  disabled: boolean;
  onWords: (words: string) => void;
  onClip?: (clip: string) => Promise<boolean>;
  orb?: boolean;
  busy?: boolean;
}) {
  const [state, setState] = useState<"idle" | "listening">("idle");
  const [problem, setProblem] = useState("");
  // hush ends the listening under way; null while not listening.
  const hush = useRef<(() => void) | null>(null);
  // The newest of what the page gave, for a recording that ends later.
  const given = useRef({ onWords, onClip, busy });
  given.current = { onWords, onClip, busy };

  // A person who leaves the chat while speaking is no longer heard, and
  // what they said last goes nowhere.
  useEffect(() => () => hush.current?.(), []);

  // said sends one thing the person said: as a clip when the agent's
  // model hears it itself, else as the words read from it. A recording
  // the browser cannot turn into a clip is read as words too.
  async function said(recording: Blob, skip: number) {
    const { onWords, onClip } = given.current;
    if (onClip) {
      const clip = await clipOf(recording, skip).catch(() => "");
      if (clip && (await onClip(clip))) {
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
  }

  // listen asks the browser for the microphone and listens until
  // stopped. Each thing said is sent when the person has been quiet for
  // quietFor after it, and the microphone goes on listening for the next.
  //
  // The microphone's loudness is looked at ten times a second. It is
  // loud when above loud and above three times the room's own noise,
  // which is followed while nobody speaks; loud for long enough, it is
  // speech. A recording in which nobody spoke is dropped, and begun again
  // every clipSeconds so that none grows long.
  async function listen() {
    setProblem("");
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch {
      setProblem("The browser gave no microphone: allow it for this page, then try again");
      return;
    }
    const audio = new AudioContext();
    // A browser may hold a new one still until the page is used, and a
    // still one hears nothing.
    audio.resume().catch(() => undefined);
    const meter = audio.createAnalyser();
    audio.createMediaStreamSource(stream).connect(meter);
    const samples = new Float32Array(meter.fftSize);
    let rec: MediaRecorder;
    let spoke = false;
    let loudLooks = 0;
    let room = 0;
    let began = 0;
    let first = 0;
    let quietSince = 0;
    let over = false;
    // release gives the microphone back: the browser shows it as in use
    // until its tracks stop.
    const release = () => {
      stream.getTracks().forEach((t) => t.stop());
      audio.close();
    };

    // record begins the next recording on the open microphone.
    const record = () => {
      const parts: Blob[] = [];
      const mine = new MediaRecorder(stream);
      mine.ondataavailable = (e) => parts.push(e.data);
      mine.onstop = () => {
        // What was said starts a little before it was first loud.
        const heard = spoke;
        const skip = Math.max(0, (first - began - 400) / 1000);
        if (over) {
          release();
        } else {
          record();
        }
        if (heard) {
          said(new Blob(parts, { type: mine.mimeType }), skip);
        }
      };
      spoke = false;
      loudLooks = 0;
      began = Date.now();
      rec = mine;
      mine.start();
    };
    const look = window.setInterval(() => {
      meter.getFloatTimeDomainData(samples);
      const now = Date.now();
      const level = Math.sqrt(samples.reduce((sum, v) => sum + v * v, 0) / samples.length);
      if (level > Math.max(loud, room * 3)) {
        if (loudLooks === 0) {
          first = now;
        }
        loudLooks++;
        quietSince = now;
        spoke = spoke || loudLooks >= (given.current.busy ? looksToInterrupt : looksForSpeech);
      } else {
        room = room * 0.95 + level * 0.05;
        // A short sound followed by quiet was no speech.
        if (!spoke && now - quietSince > quietFor) {
          loudLooks = 0;
        }
      }
      const ended = spoke ? now - quietSince > quietFor : now - began > clipSeconds * 1000;
      if (ended && rec.state === "recording") {
        rec.stop();
      }
    }, 100);
    hush.current = () => {
      over = true;
      hush.current = null;
      window.clearInterval(look);
      // A recording that has stopped already releases the microphone
      // when its end is handled.
      if (rec.state === "recording") {
        rec.stop();
      }
      setState("idle");
    };
    record();
    setState("listening");
  }

  // toggle starts listening, or stops it; what was being said when it
  // stops is still sent.
  function toggle() {
    if (disabled) {
      return;
    }
    if (hush.current) {
      hush.current();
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
        className={orb ? `orb ${state === "listening" ? "listening" : busy ? "working" : ""}` : state === "listening" ? "small primary" : "small quiet"}
        onClick={toggle}
        disabled={disabled}
        aria-pressed={state === "listening"}
        aria-label={state === "listening" ? "Stop listening" : "Speak a message"}
        title={
          state === "listening"
            ? "Listening: what you say is sent when you pause. Click or press Ctrl+Shift+Space to stop"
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
