// The page's icons: line icons on a 24 grid, drawn for an interface, in
// the colour of the text around them.

// paths are each icon's lines, by name.
const paths: Record<string, string> = {
  overview: "M4 4h7v7H4zM13 4h7v4h-7zM13 10h7v10h-7zM4 13h7v7H4z",
  runs: "M12 3.5a8.5 8.5 0 1 1 0 17 8.5 8.5 0 0 1 0-17zM10 8.6l5.4 3.4-5.4 3.4z",
  computers: "M3.5 4.5h17v11h-17zM9 20h6M12 15.5V20",
  workflows: "M4 4h6v5H4zM14 15h6v5h-6zM7 9v3.5a2.5 2.5 0 0 0 2.5 2.5H14",
  recordings: "M12 4a8 8 0 1 1 0 16 8 8 0 0 1 0-16zM12 9a3 3 0 1 1 0 6 3 3 0 0 1 0-6z",
  agents: "M8 8h8a3 3 0 0 1 3 3v5a3 3 0 0 1-3 3H8a3 3 0 0 1-3-3v-5a3 3 0 0 1 3-3zM12 4v4M9.5 13.5v.5M14.5 13.5v.5",
  vault: "M6 10.5h12v9.5H6zM8.5 10.5V8a3.5 3.5 0 0 1 7 0v2.5M12 14v2.5",
  audit: "M6 3h8.5L18 6.5V21H6zM9 10h6M9 13.5h6M9 17h4",
  menu: "M4 7h16M4 12h16M4 17h16",
  fold: "M14.5 6 8.5 12l6 6",
  unfold: "M9.5 6l6 6-6 6",
  sun: "M12 8a4 4 0 1 1 0 8 4 4 0 0 1 0-8zM12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M5.3 18.7l1.4-1.4M17.3 6.7l1.4-1.4",
  moon: "M19.5 14.5A8 8 0 1 1 9.5 4.5a6.5 6.5 0 0 0 10 10z",
  system: "M3.5 4.5h17v11h-17zM9 20h6M12 15.5V20M12 4.5v11",
  pause: "M8 5v14M16 5v14",
  play: "M7 4.5 19 12 7 19.5z",
  stop: "M6 6h12v12H6z",
  skip: "M5 5l9 7-9 7zM18 5v14",
  send: "M4 12 20 4l-6 16-2.5-6.5z",
  mic: "M12 3.5a3 3 0 0 1 3 3v5a3 3 0 0 1-6 0v-5a3 3 0 0 1 3-3zM6 11.5a6 6 0 0 0 12 0M12 17.5V21",
  search: "M11 4a7 7 0 1 1 0 14 7 7 0 0 1 0-14zM16.5 16.5 20 20",
};

// Icon draws the icon named name, hidden from screen readers: the button or
// link around it carries the words.
export function Icon({ name }: { name: string }) {
  return (
    <svg className="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={paths[name] ?? ""} />
    </svg>
  );
}
