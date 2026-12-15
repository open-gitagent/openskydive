// How Vite builds the page into dist/, which the Console serves; and, while
// the page is worked on (npm run dev), passes its calls to /api on to a
// Console running on this computer.

import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react()],
  server: { proxy: { "/api": "http://127.0.0.1:8000" } },
});
