---
status: accepted
---
# The agent's definition is sent with each session

The Console keeps each agent's definition (agent.yaml, SOUL.md, RULES.md) and sends it with every session; Comm Head writes it to a fresh folder and starts gitagent there. An AVD needs no git access and no reinstall when an agent changes, and every session records exactly the version it ran.

## Amended

The definition holds `agent.yaml`, `SOUL.md` and `RULES.md` alone. Hooks are refused, as gitagent would run them as shell scripts on the computer, and memory comes with reviewed proposals once the Console keeps sessions (`docs/modules/agents.md`).
