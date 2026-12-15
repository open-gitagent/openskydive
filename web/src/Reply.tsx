// An agent's reply as a person reads it: the little markdown agents write,
// bold, italics, lists, code and links, shown as React elements, never as
// HTML, so nothing in a reply can add markup to the page.

import { Fragment, type ReactNode } from "react";

// Block is one part of a reply: a paragraph, a list, or a block of code.
type Block = { kind: "para"; lines: string[] } | { kind: "list"; ordered: boolean; items: string[] } | { kind: "code"; text: string };

// bullet and numbered match a list item's start, as "- milk" or "2. eggs".
const bullet = /^\s*[-*+]\s+/;
const numbered = /^\s*\d+[.)]\s+/;

// Reply shows text as an agent wrote it, its markdown read.
export function Reply({ text }: { text: string }) {
  return (
    <div className="reply">
      {blocks(text).map((b, i) =>
        b.kind === "code" ? (
          <pre key={i} className="code">
            {b.text}
          </pre>
        ) : b.kind === "list" ? (
          b.ordered ? (
            <ol key={i}>
              {b.items.map((it, j) => (
                <li key={j}>{inline(it)}</li>
              ))}
            </ol>
          ) : (
            <ul key={i}>
              {b.items.map((it, j) => (
                <li key={j}>{inline(it)}</li>
              ))}
            </ul>
          )
        ) : (
          <p key={i}>
            {b.lines.map((line, j) => (
              <Fragment key={j}>
                {j > 0 && <br />}
                {inline(line)}
              </Fragment>
            ))}
          </p>
        ),
      )}
    </div>
  );
}

// blocks splits text into its paragraphs, lists and code blocks: a blank
// line ends a paragraph or a list, a line starting "- " or "1. " is a list
// item, and lines between two ``` lines are code. A heading's "#" marks
// are dropped and its line kept as a paragraph of its own.
function blocks(text: string): Block[] {
  const out: Block[] = [];
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const last = out[out.length - 1];
    if (line.trim().startsWith("```")) {
      const code: string[] = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith("```"); i++) {
        code.push(lines[i]);
      }
      out.push({ kind: "code", text: code.join("\n") });
    } else if (line.trim() === "") {
      out.push({ kind: "para", lines: [] }); // ends what came before; dropped below
    } else if (bullet.test(line) || numbered.test(line)) {
      const ordered = numbered.test(line);
      const item = line.replace(ordered ? numbered : bullet, "");
      if (last?.kind === "list" && last.ordered === ordered) {
        last.items.push(item);
      } else {
        out.push({ kind: "list", ordered, items: [item] });
      }
    } else if (/^#{1,6}\s/.test(line)) {
      out.push({ kind: "para", lines: [`**${line.replace(/^#+\s+/, "")}**`] }, { kind: "para", lines: [] });
    } else if (last?.kind === "list" && /^\s+/.test(line)) {
      last.items[last.items.length - 1] += " " + line.trim(); // an item that goes on to the next line
    } else if (last?.kind === "para") {
      last.lines.push(line);
    } else {
      out.push({ kind: "para", lines: [line] });
    }
  }
  return out.filter((b) => b.kind !== "para" || b.lines.length > 0);
}

// inlinePart matches, in turn: `code`, **bold** or __bold__, *italics*
// or _italics_, and a [link](address). An underscore inside a word, as in
// account_number, is not italics: _ must start and end a word.
const inlinePart = /`([^`\n]+)`|\*\*(.+?)\*\*|__(.+?)__|\*([^*\s](?:[^*]*?[^*\s])?)\*|(?<![\w])_([^_\s](?:[^_]*?[^_\s])?)_(?![\w])|\[([^\]\n]+)\]\(([^)\s]+)\)/g;

// inline shows one line's code, bold, italics and links; a link is shown
// as its words and its address, as text, never as a link to follow.
function inline(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  let at = 0;
  for (const m of text.matchAll(inlinePart)) {
    if (m.index > at) {
      out.push(text.slice(at, m.index));
    }
    const [, code, bold1, bold2, em1, em2, words, address] = m;
    const k = out.length;
    if (code !== undefined) {
      out.push(<code key={k}>{code}</code>);
    } else if (bold1 !== undefined || bold2 !== undefined) {
      out.push(<strong key={k}>{inline(bold1 ?? bold2)}</strong>);
    } else if (em1 !== undefined || em2 !== undefined) {
      out.push(<em key={k}>{inline(em1 ?? em2)}</em>);
    } else {
      out.push(words === address ? words : `${words} (${address})`);
    }
    at = m.index + m[0].length;
  }
  if (at < text.length) {
    out.push(text.slice(at));
  }
  return out;
}
