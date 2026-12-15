---
status: accepted
---
# A recording is saved once it has been seen to play

A recording used to become steps by fixed rules alone: a press is a click,
a press on a field enters it, keys go to what has the focus. Each new kind
of widget needed a new rule (a date picker, a type-ahead, a list that
opens on a press), and some faults no rule can see: a row that ends on
another screen than it starts on, a checkbox a second row unticks, a
value tied to the sample row. A person found them only by playing the
saved workflow and reading why it failed.

A recording is now made a workflow in three moves, and nothing is saved
on a guess:

1. **Evidence.** For each thing the person does, the recording keeps what
   they did, the page or window just before and just after (the outline a
   read gives, never the page's whole source), and the ways its element
   can be found again: its role and name, its label, its id, its words,
   what it sits in. The fixed rules stay as the first reading of it.
2. **The agent writes the steps.** After Stop, an agent reads the
   evidence and the sample row and writes the draft: one step for what
   several presses did together (a month, a year and a day pressed is
   "Date of Birth shows the row's date"), each step with what must be
   true once it is done. A person sees what it changed from the first
   reading, and keeps or undoes each change. Sealed values and what looks
   secret never go to the agent.
3. **A trial.** Before Save, the person may **try** the draft: it plays
   on the recording's computer, in a fresh window, on rows the person
   gives, the sample row first and a second row with other values. The
   second row is what shows a step tied to the sample. A step that fails
   says so on the recording's screen, where it can be changed and tried
   again; with an agent, what the agent did to get past it is offered as
   a fix, as for a saved workflow (ADR 0016).

When a workflow plays, every step that puts or chooses a value checks
what the screen then shows; a step that does not reach it tries the other
ways it knows, then the agent, and the fix is kept only once a person
accepts it.

A trial really does the task: a form is sent, twice. The person chooses
the rows, and may have the trial pause before a step, as the last
submit. A draft may still be saved untried; the screen says it was not.

## Considered Options

- **More rules in the recorder**: no model at recording time, but three
  rounds of fixes on one practice site still left steps wrong, and faults
  that only show on a second row stay unseen.
- **The agent writes the workflow from the recording, untried**: one
  move less, but a model's draft can miss a step or name the wrong
  element, and the person learns it at the first real run.
- **The agent plays every run**: nothing to record or save, but each run
  is slow, costs a model's time, and may differ from the last.
- **A trial required before every Save**: nothing unproven is ever
  saved, but a task that cannot be done twice (a payment, a record that
  must be unique) could then never be saved.

## Consequences

- Stopping a recording takes the agent some seconds, and needs a model; with
  no agent the first reading alone is the draft, as before.
- A trial uses the computer and does real work on it; its sessions are
  kept, marked as trials, apart from a workflow's runs.
- A recording carries more: a before and an after for each action, held
  in memory with it and gone when it is let go of.
- New kinds of widget should need no new rule: what the page showed
  before and after is the evidence, whatever drew it.
