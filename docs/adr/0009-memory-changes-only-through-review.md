---
status: proposed
---
# Memory changes only through a reviewed proposal; a service's own memory is off until tested

A lesson gitagent writes during a session comes back to the Console as a proposed change to the agent and reaches later sessions only once a person accepts it. A model service's own memory (stored messages, long-term memory), which the Lyzr connector's Studio agents can have, starts off, so no run depends on something hidden and no screen data is kept outside the audit; whether to turn it on is decided by a test, not assumed.

## The test

On a test Studio agent with memory on, play the bank workflow for several rows through gitagent, then the same rows with memory off, and record:

- **What the service keeps**: which messages and screen text it stores, whether a sealed value's reference or anything of a row reaches it, and where a person can see and delete it.
- **Whether it reaches later calls**: with the harness's system message replacing the Studio agent's instructions (ADR 0008), does stored memory still reach the model, and is it shared across sessions, rows or computers.
- **Whether it helps**: agent steps, failures and questions to a person on later rows, memory on against off.
- **What it costs**: tokens and time per call.

If it helps and nothing unreviewed or sensitive carries into later runs, this ADR is revised to allow it (scoped as the test shows); otherwise it stays off and memory changes only through review.
