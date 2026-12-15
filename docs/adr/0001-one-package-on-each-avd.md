---
status: accepted
---
# One package on each AVD, with Comm Head supervising gitagent and the driver

An AVD runs three programs: Comm Head, gitagent and the desktop driver. They ship and install as one package, and Comm Head is the only one started by the system: it starts, watches and restarts the other two, so an AVD has one thing to install, update and check. A single binary was ruled out because gitagent is a separate Rust program.

## Amended

Comm Head starts, watches and restarts the driver. gitagent is started by
Comm Head for each step it hands over or each chat, and ends with it; it
is not kept running. A package may come without gitagent: Comm Head then
runs the agent in its own loop (ADR 0015). The browser starts one more
copy of the driver's program as its native messaging host (ADR 0014),
which only passes messages to the driver Comm Head runs.
