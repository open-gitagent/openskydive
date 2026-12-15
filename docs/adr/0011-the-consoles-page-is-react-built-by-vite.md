---
status: proposed
---
# The Console's page is React and TypeScript, built by Vite

The Console's UI starts with one page, the computers, and grows to the screens people work in all day: workflows to review and edit, recordings to turn into drafts, sessions whose events arrive live, approvals to answer. It is written in React and TypeScript, built by Vite into static files the Console serves from a folder (`web/dist`, or `CONSOLE_WEB`). TypeScript checks the page against the shapes the API answers; React keeps screens that change while a person looks at them in order.

## Considered Options

- **Plain HTML and JavaScript, built into the Console's program**: no Node at all, and enough for the computers page; but the editors and the live session screens would grow a hand-made way of updating the page, with nothing to check the code against the API.
- **Pages made by the Go server from templates**: no Node either, but the live events and editors need code in the browser anyway, so the page would be written twice over.

## Consequences

- Building the Console needs Node (24) and npm: `make web`, `make check`, CI, and the Console's image when packaging makes it. `go build` does not, as the page is served from a folder, not built into the program.
- The page has packages of its own, pinned to exact versions and locked in `web/package-lock.json`, to be updated like any dependency: `react` and `react-dom`; and to build it, `vite`, `@vitejs/plugin-react` (Vite's own plugin for React's JSX and fast reload), `typescript`, and `@types/react` and `@types/react-dom`, React's types for TypeScript. The page has no tests of its own yet: Node's own test runner would need no new package, and waits for a decision (the console note's weak spots).
- The page's types repeat the API's shapes by hand (`web/src/api.ts`); a change to an answer in `protocol` or the Console means a change there too.
