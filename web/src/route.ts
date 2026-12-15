// Which screen the page shows: the address's hash, such as
// #/workflows/w_1, and the way to show another.

import { useEffect, useState } from "react";

// go shows the screen at path, such as "/workflows/w_1".
export function go(path: string): void {
  location.hash = path;
}

// useRoute is the address's hash as its parts, such as ["workflows",
// "w_1"], kept up to date as it changes.
export function useRoute(): string[] {
  const [hash, setHash] = useState(location.hash);
  useEffect(() => {
    const changed = () => setHash(location.hash);
    window.addEventListener("hashchange", changed);
    return () => window.removeEventListener("hashchange", changed);
  }, []);
  return hash.replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
}
