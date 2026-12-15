---
status: accepted
---
# A trigger is a signed push and a signed callback

Another system starts a workflow by pushing records to the Console: a call
to the trigger's address, with no Console token, signed with the
trigger's own secret (HMAC-SHA256 over the time and the body, refused more
than five minutes off; the same signed call sent again, as one overheard
would be, answers its records as duplicates and queues none again).
Each record has the caller's own id, kept once per
trigger, so a record sent again is answered as a duplicate and never plays a
second time; only a record that ended not done (failed, needing a person,
or left) is queued again by its id sent again, as the caller's way to try
once more or send it corrected. As a failed record comes back, a record ends
failed only when its row is known not to have been done; where the Console
cannot know (it ended the session itself, its computer gone, or the row
was in progress when the session ended) the record ends needing a person.
No record is sent to a computer the Console holds no access token for. A
scheduled time plays once, on one computer. Each record's end is called
back to the caller's address, signed with a second secret, and sent again
for about an hour until the caller answers 2xx; a caller slow to answer
holds up only its own callbacks. Rotating a trigger replaces both secrets
at once, with no time of grace: calls signed with the old secret are
refused from then, and every callback sent after, a retry of one due
before among them, is signed with the new callback secret, so a caller
takes the new secrets before it rotates, or checks a callback with both
for the hour of retries. The caller keeps its records in its own database and
an outbox of calls to send again; the Console never reads that database.

Reading the caller's database (polling a table, or a query it gives) was
ruled out: it needs credentials to their system, a schema we would follow
as it changes, and a network path into it. Holding a connection open (a
queue both sides read) was ruled out for now: it is one more service to run
on both sides, for traffic a call a record carries well. The cost of a
push is that the caller signs calls and checks callbacks, a few lines in
any language, and must send again when the Console is down; the Console
answers a call only once the records are kept, so a call that got a 202
is never lost: its records play, unless the trigger is revoked, when they
fail and nothing is called back.

A record's fields are sealed at rest until it ends, and never reach a log,
the audit log or a callback: a callback carries the record's id, its
status, a message with each field's value put as its column's reference,
and the caller's own context.
