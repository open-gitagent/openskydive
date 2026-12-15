---
status: accepted
---
# The browser extension talks only to the driver, through native messaging

A web page shows the accessibility layer only part of itself: a button
with an icon and no name, a menu that opens on hover, a list that loads as
it scrolls, a field that formats what is typed, a popup laid over another.
Recording and playing such pages through accessibility alone misses steps
and fails rows. A browser extension reads the page itself: each element,
its label, its id, where it is, and what the page does when it is pressed.
So the computer's package gains an extension for Chrome, Edge and Firefox,
built from one source.

The extension talks to the desktop driver only, through the browsers' own
native messaging: the browser starts `desktop-driver browser-host`, named
in a small manifest the package installs, and talks to it over its
standard input and output. The browser starts that program only for the
extension the manifest names, so no other extension, and no web page, can.
The host passes each message to the driver running in the person's session
over a local socket (a Unix domain socket, on Windows too) in a folder of
the user's own, and the driver checks the process at the other end runs as
that user: by the kernel's peer credentials on macOS and Linux, and on
Windows by the process the socket names and the user its token holds. No
network port is opened. A local web port, which any page the
person visits can try, was ruled out for that reason, and as browsers
tighten what a page may send to one.

The driver uses the extension as one more reader, behind the tools it
already has: a browser window whose tab the extension answers for is read
and acted on through the page, and any other, or one whose extension does
not answer within 5 seconds, through accessibility as before. So the runner,
the guard and the agent change nothing: gitagent reaches a page only
through the driver's tools, through the guard, never the extension itself.
A recorded step keeps what a person sees (role, name, row, containers) and,
from the page, the element's HTML id, so a step recorded with the
extension plays without it, and the other way round. The agent
also gains a read of the page's outline: its structure, texts, labels and
ids, with scripts, styles, hidden values and anything shaped like a token
left out, scrubbed by the guard like every other result.

The extension never reads what signs a person in: it asks for no
permission over cookies, the network, the debugger, history or the tabs,
reads no cookie, storage or request header, never reads the value of a
field it can tell holds a secret, sends nothing shaped as a token from
what a person types or copies, and takes orders only from the host, never
from a page. Comm Head's own token never reaches it. A test of the
extension's source refuses those calls, so the rule holds as it grows.

The cost is a second way to find an element, kept in step with the first,
and one more thing to install: the extension by the organisation's browser
policy or from the browsers' stores, and the host's manifest by the
package. Java forms and desktop apps gain nothing from it, and keep the
accessibility readers.
