---
status: accepted
---
# Runs suggest fixes to a workflow, and a person accepts them

A recorded workflow breaks where the screen differs from the recording,
or where the recording missed a step, as a Save and Next that moves a form
on. The agent already steps in for a step whose element is lost. It now
also reads the recorded steps around that step, and may do what a person
must to get the screen where the step can be done, with values only from
the step, the recorded steps or a person, never made up; never a step
still to come, and never finishing or deleting what the workflow works
on. What it did is kept as steps (`agent_did`), and the Console offers it
as a **suggested fix**: the steps put before the step. A person accepts it into the workflow's next version,
or dismisses it. Before a recording is saved, a review agent reads the
draft and suggests steps to delete and notes; nothing else.

Nothing changes a workflow without a person. A fix may only add steps
before the step the agent took over: no recorded step is removed, moved
or changed, not even pointed at another element, as a step the agent did
elsewhere may have been done wrongly, which only a person can tell; such
a run suggests no fix. A value the row gave is the row's in the fix; any
other the fix puts for every row says so, and a row's sealed value comes
back as the row's column, never as the one row's reference. Code holds a
fix to that (`recordings.Heal`), not the model's words, and a review
agent's answer is kept only as deletes of steps the recording has and
notes. What the agent did is kept whole or not at all: once it makes an
action no step can say, as keys typed or a batch, no fix is offered, as
one that left the action out would miss a step it needed. During the run
the guard holds the agent, in code, to finishing, sending or deleting
nothing off the element of the step it took over (ADR 0006).

A run also suggests a fix when the runner found a step's element another
way than its role and name, as by its label, after those found none or
several (ADR 0017). That fix renames how the one step finds its element,
to the way that found it, and changes nothing else: no step is added,
removed or moved, and no value changes (`recordings.FoundBy`). A person
accepts it as any other.

## Considered Options

- **The agent keeps to its one step**: safest, but a step the recording
  missed fails every run until someone edits the file by hand.
- **Runs change the workflow themselves**: smooth, but one odd screen
  could change what every later run does, unseen; a person's recording
  must stay theirs.
- **A fix offered only after it repeats**: fewer one-offs, but the first
  run's fix waits; instead each fix says how many runs needed it, and the
  person decides.

## Consequences

- A run with a missed step can still end done, through the agent, and
  leaves a fix that makes the next runs need no agent.
- An agent that steps in does more than one step, so it can change what
  the screen holds before the runner checks the step; the guard, the
  runner's own check of the step, and the steps after it still apply.
- Accepting a fix writes the workflow's file anew, so a comment in a file
  edited by hand is lost there.
