// What a run's actions did, in plain words: each driver call a step or the
// agent made, as a person would say it ("Put "15 Aug 1995" in textbox
// "Date of Birth"", "Pressed escape", "Clicked option "Lucknow""), from the
// call and its result as the session's events keep them.

// resultText is a tool result's words: the text the driver answered, read
// from the result's JSON, or from the start of one the guard cut short, or
// the event's text as it is (a failure, "failed: …").
export function resultText(text: string): string {
  try {
    const r = JSON.parse(text) as { content?: { type?: string; text?: string }[] };
    return (r.content ?? []).filter((c) => c.type === "text" && c.text).map((c) => c.text).join("\n");
  } catch {
    const m = text.match(/"text"\s*:\s*"((?:[^"\\]|\\.)*)/);
    if (m) {
      try {
        return JSON.parse(`"${m[1].replace(/… \(cut: \d+ bytes in all\)$/, "")}"`);
      } catch {
        return m[1].replace(/… \(cut: \d+ bytes in all\)$/, "");
      }
    }
    return text;
  }
}

// plain is a driver's words with each element token taken out: `clicked
// s3:12 (option "Lucknow") by the page` is `clicked option "Lucknow" by
// the page`, and a read's `  [4] textbox "Date of Birth" = ""` is
// `textbox "Date of Birth" = ""`.
export function plain(text: string): string {
  return text
    .replace(/\S+:\d+ \(([^()]*)\)/g, "$1")
    .replace(/^\s*\[\d+\]\s*/, "")
    .replace(/^checked \d+ fields?, then /, "")
    .trim();
}

// sentence is words with a capital first letter.
function sentence(words: string): string {
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// str is an input's field as text, "" when it is none.
function str(input: Record<string, unknown> | undefined, key: string): string {
  const v = input?.[key];
  return typeof v === "string" ? v : typeof v === "number" ? String(v) : "";
}

// readWords is what a read found, as the line that names what was looked
// for, such as `found textbox "Date of Birth"`, or "" when it says nothing
// useful.
function readWords(query: string, result: string): string {
  if (!query) {
    return "";
  }
  const q = query.toLowerCase();
  const line = result
    .split("\n")
    .slice(1)
    .find((l) => l.toLowerCase().includes(q));
  return line ? `: found ${plain(line)}` : `: found nothing like "${query}"`;
}

// actionWords is one driver call in plain words, from its tool, what it
// was called with, and what it answered (result, "" before it answers).
// A call the guard refused says so; a failed one ends with why.
export function actionWords(tool: string, input: Record<string, unknown> | undefined, result: string, refused: string): string {
  if (refused) {
    return `Not allowed to ${tool.replace(/_/g, " ")}: ${refused}`;
  }
  const failed = result.startsWith("failed: ") ? result.slice(8) : "";
  const said = failed ? "" : plain(resultText(result).split("\n")[0] ?? "");
  const value = str(input, "value");
  let words: string;
  switch (tool) {
    case "fill_field":
      words = said.startsWith("set ") ? `Put "${value}" in ${said.slice(4).replace(/ to .*$/, "")}` : `Put "${value}"`;
      break;
    case "type_keys":
      words = `Typed "${str(input, "text")}"`;
      break;
    case "paste_into":
      words = `Pasted "${str(input, "text")}"`;
      break;
    case "send_key":
    case "send_shortcut":
      words = said ? sentence(said.replace(/ in .*$/, "")) : `Pressed ${str(input, "key") || str(input, "keys")}`;
      break;
    case "click_element":
    case "double_click_element":
    case "scroll_view":
    case "drag_element":
    case "fill_file_path":
    case "manage_window":
      words = said ? sentence(said) : sentence(tool.replace(/_/g, " "));
      break;
    case "read_window": {
      const query = str(input, "query");
      words = (query ? `Read the window, looking for "${query}"` : "Read the window") + (failed ? "" : readWords(query, resultText(result)));
      break;
    }
    case "outline_page":
      words = "Read the page";
      break;
    case "read_table":
      words = "Read a table";
      break;
    case "read_screen":
      words = "Looked at the screen";
      break;
    case "find_windows":
      words = "Listed the windows";
      break;
    case "find_apps":
      words = "Listed the apps";
      break;
    case "find_browsers":
      words = "Listed the browsers";
      break;
    case "open_app":
      words = `Opened ${str(input, "url") || str(input, "app") || str(input, "launch_path") || "an app"}`;
      break;
    case "show_tab":
      words = "Showed a tab";
      break;
    case "run_batch": {
      const steps = input?.steps;
      words = `Did ${Array.isArray(steps) ? steps.length : "several"} actions at once`;
      break;
    }
    default:
      words = said ? sentence(said) : sentence(tool.replace(/_/g, " "));
  }
  return failed ? `${words}: failed, ${failed}` : words;
}
