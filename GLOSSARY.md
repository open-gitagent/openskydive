# Desktop agent

An agent that works apps on computers the way a person does, and the Console
people use to record, review and run its work.

## Language

### Where the work happens

**Console**:
The web application people use to register computers, keep agents and workflows, record and start sessions.
_Avoid_: dashboard, portal, control plane

**Computer**:
A desktop the agent works on, registered in the Console by its Comm Head's https address, access token and fingerprint.
_Avoid_: machine, device, host, VM (an AVD is one kind of computer)

**Access token**:
The secret a server asks every request for, until people sign in, at least 32 characters: the Console's own, and each Comm Head's, which its install makes and the Console keeps for its computer.
_Avoid_: token (alone: that is an element's), key, password

**Fingerprint**:
The SHA-256 of Comm Head's certificate, 64 lower-case hex digits, as `commhead fingerprint` prints it. The Console pins it when the computer is added and refuses any other certificate from it after: the computer's pinned certificate.
_Avoid_: thumbprint, hash (alone), certificate id

**Paused** (triggers):
A computer whose address or certificate changed has its triggers paused: none of their records plays there until a person confirms the change.
_Avoid_: disabled, suspended, revoked (a revoked trigger takes no call at all)

**Audit log**:
Each change made through the Console, kept as it is made: who, what, to which, in words, never a secret.
_Avoid_: history, log (alone: that is a program's output)

**Health check**:
The Console asking a computer's Comm Head for its health, to tell whether the computer can take a session and, if not, why.
_Avoid_: check (alone: that is the driver's check before submit), ping, probe

**Comm Head**:
The program on a computer that takes sessions and recordings from the Console and runs them.
_Avoid_: connector, agent server, broadcaster

**Driver**:
The program on a computer that reads apps' screens and acts on them.
_Avoid_: automation engine, bot

**Package**:
What a computer is installed from: one archive per system and processor holding Comm Head, the driver, gitagent and the scripts that install, start and remove them.
_Avoid_: bundle, installer, distribution

**Element**:
One thing in an app's window a person can see or act on: a button, a field, a row, a menu item.
_Avoid_: control, widget, node

**Snapshot**:
One read of a window by the driver, under an id such as `s7`; the driver keeps the last 16.
_Avoid_: read state, capture, view

**Token**:
The name the driver gives an element in one snapshot, such as `s7:2`; it is refused once that snapshot is too old.
_Avoid_: handle, element id, selector

**Launcher**:
The system's own place for starting apps: the taskbar and Start menu, the Dock, the desktop's app menu. A click there while recording becomes an `open` step.
_Avoid_: shell (that is a command line), start menu (one launcher)

**Harness**:
The program that runs the agent's turns: sends its messages to the model and its tool calls to the driver. gitagent, beside Comm Head, by default; or Comm Head's own loop, over the model service's completions, where gitagent is not installed or the agent definition asks for it; or live, that loop over one open connection to a real-time model, when the definition asks for it.
_Avoid_: engine, runtime

### What runs

**Agent**:
A defined worker: its instructions and rules, and the model that runs it; what it may do is the session's permissions and the agent's own rules, which the guard enforces in code.
_Avoid_: bot, assistant, operator (the name of one agent)

**Connector**:
One model or agent service the product can ask: `openai`, which is also any service that speaks its API, or `lyzr`. Each has its own key, in the Console's settings and in each computer's vault.
_Avoid_: provider, integration, vendor

**Model**:
What answers an agent's turns, named in its definition as `connector:name`, such as `openai:gpt-5.5`. On a connector whose service offers agents rather than models, the name is that agent's id.
_Avoid_: LLM, engine

**Agent definition**:
The files that make an agent what it is, versioned.
_Avoid_: config, profile, agent repo

**Workflow**:
A recorded business process as reviewed steps, played for one or many rows.
_Avoid_: flow, automation, script, process

**Step**:
One action of a workflow on one element of a screen, with what must hold before and after it.
_Avoid_: task, activity

**Row**:
One request a workflow is played for: the values its steps type and pick.
_Avoid_: record, item, input line

**Input**:
What a session gives a workflow: a text value, a sealed value, or its rows.
_Avoid_: parameter, argument, variable

**Target**:
What a step acts on or checks, named as a person sees it: its window or app, the element's role and name, the row it is in; and, to tell look-alikes apart, the element's id.
_Avoid_: selector, locator, point

**Sheet row**:
A row of a spreadsheet's sheet, below its header, which an Excel step names by the value one column holds in it, never by its number (ADR 0018).
_Avoid_: row alone (a workflow's Row is the request it plays for), line, record

**Key column**:
The column, named by its header, whose value names a sheet row, as Invoice = INV-1005.
_Avoid_: id column, primary key

**Suggested fix**:
A change to a workflow that a run suggests from what the agent did when it stepped in for a step: the steps it did to get the screen ready, put before the step. A person accepts it into the workflow's next version or dismisses it; it never removes, moves or changes a recorded step's value or check. The code's verb for making one is heal (`recordings.Heal`): it heals the workflow only as a suggestion.
_Avoid_: auto-fix, self-healing (nothing changes without a person)

**Review agent**:
The model that reads a recording's draft before a person saves it, and suggests steps to delete and notes; nothing else it says is kept.
_Avoid_: reviewer (that is a person), drafter

**Target check**:
Looking for each step's target on a computer's screen as it is now, with nothing acted on: whether one element matches it, several, or none, or its window is not open. It tells what a play would find on that screen at that moment, so a target that shows only once an earlier step has acted is not found.
_Avoid_: dry run (nothing is played), validation (that is the workflow file's own rules), check (alone)

**Id**:
The name an app's own code gives an element, the same each time it shows: a web page's HTML id, a Windows Forms control's name. A read shows it as `#id`; a target may carry it to pick among elements alike, never in place of the role and name a person sees.
_Avoid_: automation id, element id (a token is not an id), selector

**Session**:
One play of a workflow (or of an agent's instruction) on one computer, with its events. The page and the audit log (`run.start`) call a session that plays a workflow a **run**, as people do; the code and the API say session.
_Avoid_: job, execution

**Talk key**:
The key a person at the computer taps twice to start speaking to a chat's agent, and presses once more to stop: Fn on macOS.
_Avoid_: hotkey, shortcut

**Steer**:
A person's say in a running session, from its page: pause it, resume it, play one step, skip a row, tell the agent something, or stop the agent's task.
_Avoid_: control (that is the recording panel's), intervene

**Chat**:
A session with no workflow: the agent does a person's tasks in words, one after another, starting with its instruction if it has one, until the person ends it.
_Avoid_: free run, ask mode (`ask` is a chat's permission mode)

**Trigger**:
Another system's way to start a workflow with no person in the Console: its signed call hands over records, played on the trigger's computer, and each record's end is called back, signed. With a schedule it plays at set times instead.
_Avoid_: webhook, integration

**Schedule**:
When a trigger plays: its times on its days, in a time zone. A trigger's records wait for its next time; a workflow that takes no rows plays at each time.
_Avoid_: cron, job

**Record**:
One row a trigger's call hands over, with the caller's own id, once per trigger.
_Avoid_: request, item, job

**Watch**:
A person viewing a computer's screen live from the Console, a picture a second; kept in the audit log as it starts, and nothing of it kept.
_Avoid_: screen share, stream, remote view

**Recording**:
A person doing a process once on a computer, captured as actions and screens.
_Avoid_: trace, capture, macro

**Rest**:
The pointer coming to a stop over an element while recording: the driver reads that element, frames it with the box, and takes a mark made by keys there.
_Avoid_: hover (alone), dwell

**Box**:
The frame the driver draws on the screen around the element the pointer rests on while recording: green when a step naming it would find one element in its window, red with how many otherwise.
_Avoid_: highlight, overlay, outline (that is a page's structure)

**Mark**:
What a person points out while recording, acting on nothing: this shows (a check), wait for this, or only when this shows (an if). Made with Ctrl+Alt+Shift and C, W or O over the element, or from the browser extension's menu; the keys are no step.
_Avoid_: annotation, assertion, flag

**Draft**:
A workflow made from a recording, not yet saved.
_Avoid_: proposal, template

### What keeps it safe

**Guard**:
What every call to the driver passes through, the runner's and the agent's: it refuses what the session does not allow, asks for an approval where it must, and keeps sealed values out of all that leaves the computer.
_Avoid_: policy engine, firewall, filter

**Permission**:
A word in a session's list that says what the guard lets through: a tool's name, `read`, `act`, `screenshots`, or `approve:` before a tool or a group.
_Avoid_: policy, scope, grant

**Sealed value**:
A value the model never sees: it is replaced by a reference everywhere but on the computer. A secret from the vault is one kind.
_Avoid_: masked value, redacted value

**Reference**:
What stands for a sealed value wherever the model may see it, written `⟪name⟫`, such as `⟪account_number_2⟫` or `⟪ebs-password⟫`. Where only part of a value showed, the guard writes a part reference, `⟪part of name⟫`, which stands for no value.
_Avoid_: placeholder, mask, token (that is an element's)

**Found value**:
A value the guard took for sensitive in what the driver read, though nobody sealed it (an IBAN, a card number, an account field's value), and sealed from then on as `⟪found_1⟫`, `⟪found_2⟫` and on.
_Avoid_: detected value, discovered secret

**Secret**:
A sealed value kept in the vault, such as an app's password, that a step names by its reference; Comm Head reads it on the computer.
_Avoid_: credential, password (one kind of secret), key

**Vault**:
Where a computer's secrets are kept, Azure Key Vault or AWS Secrets Manager, which Comm Head reads on the computer, signed in as the computer; the Console sets which vault it is, nothing secret, and can test the connection. The development vault reads them from Comm Head's own environment, and the local vault from a file the Console beside it writes as a person enters a model's key, each on a computer reached by itself alone.
_Avoid_: credential store, key store, safe

**Permission mode**:
How a chat's agent's actions that may send, submit, save or close go, chosen as the chat starts: `ask` (the default), each waits for a person's approval; `auto`, each goes without asking. A delete is refused in both, and every other rule of the guard holds. A workflow's session has none: its agent does such an action only on its own step.
_Avoid_: trust level, autopilot, bypass

**Approval**:
A person's yes or no on an action before it happens, given on the session's page: an agent's upload, or anything it does in a file dialog, always asks for one, a chat in permission mode `ask` asks one for each action that may send, submit, save or close, and a session's permissions may ask for more.
_Avoid_: confirmation, sign-off

**Memory proposal**:
A lesson an agent wrote during a session, waiting for a person to accept it into the agent's definition (ADR 0009). Not built yet: the agent's memory is off.
_Avoid_: learning, memory update
