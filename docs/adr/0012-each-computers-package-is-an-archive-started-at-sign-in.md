---
status: accepted
---
# Each computer's package is an archive and an install script, started at sign-in

A computer's package (ADR 0001) is one archive per system and processor:
a `.zip` for Windows, a `.tar.gz` for macOS and Linux. It holds Comm Head,
the desktop driver, gitagent when it was built for that system, an
install, a start and an uninstall script, and `SHA256SUMS`, which the
install script checks before it copies anything. Comm Head starts at the
sign-in of the person it works for, in their session: a scheduled task at
logon on Windows, a launch agent on macOS, the desktop's autostart list on
Linux, which every freedesktop desktop reads, unlike a systemd user
service, which many leave without a display. It is installed for that
person alone and needs no administrator: on Windows in a folder of its own
on `C:` (`C:\OpenSkydive`), on macOS in
`~/Library/Application Support/OpenSkydive`, on Linux in
`~/.local/share/openskydive`. Its settings are a `commhead.env`
file there, closed to other people, loaded into the environment by the
start script. The Console ships as a container image, with Postgres beside
it in a compose file.

A system service was ruled out: it runs outside the signed-in desktop,
where the driver sees no window. An MSI and a signed macOS app were left
for later: they need signing to be worth it, and signing waits for the
company's certificates. Until then the programs are unsigned, so a Windows
computer with Smart App Control, or an application control policy, may
refuse them; on macOS the install clears the download's quarantine mark
from its own folder, so Gatekeeper does not check those programs. The
release adds signing, with no change to the package, once the certificates
exist.

## Amended

Comm Head now serves https alone with its own certificate and needs an
access token (ADR 0003), so the install also writes a random 48-character
token into `commhead.env` when it holds none long enough, and prints it
with the certificate's fingerprint, which the person gives the Console.
On Windows the install folder is made with its access in the one call
that makes it. The `SHA256SUMS` inside a package, and the one beside the
archives, show only that the files arrived whole: anyone who can change an
archive can change its sums. Signing the programs and the release is what
will prove who made them, and waits for the certificates.
