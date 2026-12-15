---
status: accepted
---
# The Console reaches Comm Head over HTTP, with events as Server-Sent Events

The Console sends requests to Comm Head and reads each session's events as a Server-Sent Events stream. WebSockets were ruled out because some enterprise networks block or drop persistent WebSocket connections, while plain HTTP requests and streamed responses pass.
