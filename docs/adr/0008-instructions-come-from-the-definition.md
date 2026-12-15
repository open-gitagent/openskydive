---
status: proposed
---
# The model follows the definition's instructions, not its service's

The system message a harness sends holds the definition's SOUL.md and RULES.md, and they are what the model follows. A connector whose models are agents with instructions of their own, as the Lyzr connector's Studio agents are, has those replaced by that system message for the call: the Studio agent supplies the model, its credentials and its service's guardrails, and its own instructions are kept to one line saying so, so nobody edits them expecting an effect.
