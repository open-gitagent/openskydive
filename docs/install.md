# Installing

Two parts: the **Console**, once, on a server; and on **each computer** the
agent works on, its package: Comm Head, the desktop driver and gitagent.

## The Console

On a machine with Docker:

1. Copy `deploy/console/console.env.example` to `console.env` and fill it
   in. It holds secrets: keep it out of git and readable by you alone.
   `CONSOLE_TOKEN` needs at least 32 characters (`openssl rand -hex 24`
   makes one); the Console refuses to start with a shorter one.
2. Start it, with its Postgres beside it:

   ```
   docker compose -f deploy/console/compose.yaml --env-file console.env up -d --build
   ```

3. Open `http://<the machine>:8000` and give the access token,
   `CONSOLE_TOKEN`.

The Console serves plain http itself: anywhere but a trusted network, put a
server that adds TLS in front of it, as the token crosses the network with
every call. It applies its own schema to the database as it starts, and an
update applies the new parts. The database lives in the compose file's
`postgres` volume. Each Comm Head the Console calls must be reachable from
this machine.

## A computer

Download the package for its system and processor from the release, such
as `openskydive-v0.4.0-windows-amd64.zip`, and check it against the
release's `SHA256SUMS`. Install it signed in as the person (or robot
account) the agent works as: Comm Head starts at their sign-in, in their
session, where the driver sees their desktop.

**Windows**: unzip it, then in PowerShell, in its folder:

```
powershell -ExecutionPolicy Bypass -File install.ps1
```

It installs in `C:\OpenSkydive` (`-Dir` for another folder), made so
that only that person, the system and administrators may change it; a
folder of that name someone else made first is refused. It adds the
scheduled task `OpenSkydive`, which starts Comm Head at each of their
sign-ins and again 10 seconds after it stops. Comm Head writes its log to
`commhead.log` there. For Java apps, install a 64-bit Java 8 or later
under Program Files and run its `jabswitch -enable`: the driver loads the
Java Access Bridge only from a folder only administrators change, and
reads any other Java window through UI Automation alone.

**macOS**: unpack it, then in its folder:

```
./install.sh
```

It installs in `~/Library/Application Support/OpenSkydive` and adds
the launch agent `run.openskydive.commhead`, which keeps Comm Head running.
The first time the driver reads or acts on a window, macOS asks to allow
it in System Settings, Privacy & Security, under Accessibility, and under
Screen Recording for pictures: allow both. An unsigned program is asked
again after each update.

**Linux**: unpack it, then, from a terminal in the desktop session,
`./install.sh`. It installs in `~/.local/share/openskydive`, adds
`openskydive.desktop` to the desktop's autostart list, which starts
Comm Head at each sign-in, and starts it now. The desktop must be an X11
session with its accessibility bus on (AT-SPI): the driver refuses a
Wayland session, so choose the X11 one at sign-in.

Each install checks every file against the package's `SHA256SUMS` first.
Running it again updates the programs and keeps the settings. As it ends,
it prints what the Console needs to add the computer:

```
To add this computer in the Console, give it:
  its address      https://<this computer's address>:8080
  its access token 3f0c…          (48 characters)
  its fingerprint  9b1e…          (64 hex digits)
```

The token is printed when the install made it; an update says where it is
instead. The fingerprint is that of Comm Head's certificate, made the first
time and kept in Comm Head's own folder in the cache; `commhead
fingerprint`, run from the install folder as the same person, prints it
again.

### Comm Head's settings

`commhead.env`, beside the programs, one `NAME=value` a line, read as Comm
Head starts; only the person it was installed for may read it (and, on
Windows, the computer's administrators). After a change, run the install
again from the package's folder, which restarts Comm Head and keeps the
settings, or sign out and in.

| Setting | Means |
|---|---|
| `COMMHEAD_ADDR` | The address it listens on, over https alone: `127.0.0.1:8080` as installed, this computer alone. For the Console to reach it from another machine, an address on the network, such as `0.0.0.0:8080` |
| `COMMHEAD_TOKEN` | The access token the Console gives with each call, at least 32 characters: Comm Head does not start without one. The install writes one of 48 when the file holds none that long. The same token goes in the computer's settings in the Console |
| `COMMHEAD_VAULT` and its settings | The computer's vault, Azure Key Vault or AWS Secrets Manager (`docs/modules/vault.md`). Settings the Console sent, from the Vault page, are kept in Comm Head's own folder in the cache (local app data on Windows) and win over these |

### Adding it to the Console

On the Console's Computers page, add the computer with a name, its address
as `https://<its address>:<port>` (https always: Comm Head serves nothing
else, even on the Console's own machine), and the access token and fingerprint the install
printed. Given no fingerprint, the Console pins the certificate the
computer presents then and shows its fingerprint: compare it with the one
printed on the computer before trusting it. From then on the Console
refuses any other certificate there. Then run its health check.

The same through the API, as a script would. The Console asks every call
that changes something to say it sends JSON, even one with no body:

```
curl -H "Authorization: Bearer $CONSOLE_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "Finance AVD 1", "address": "https://10.0.0.41:8080",
       "access_token": "<the token printed>", "cert_sha256": "<the fingerprint printed>"}' \
  http://<the Console>:8000/api/computers
curl -X POST -H "Authorization: Bearer $CONSOLE_TOKEN" -H "Content-Type: application/json" \
  http://<the Console>:8000/api/computers/<its id>/health-check
```

A computer whose address or certificate changes (Comm Head set up again,
or moved to another machine) has its triggers paused until a person
confirms it on the Computers page (`POST /api/computers/{id}/confirm`), so
no record goes to a computer someone repointed.

### Removing it

`uninstall.ps1` on Windows (it finds the folder from its task),
`uninstall.sh` on macOS and Linux (on Linux it finds the folder from the
autostart entry): it stops Comm Head, removes what starts it, and deletes
the folder, settings included. When Comm Head does not stop, it says so,
keeps the folder and fails; stop Comm Head and run it again. The sessions'
event files, the vault settings the Console sent and Comm Head's
certificate stay in Comm Head's cache folder, so an install again finds
those vault settings and keeps the fingerprint the Console holds.

## Unsigned programs

The programs are not signed yet (ADR 0012). A Windows computer with Smart
App Control on refuses them ("blocked by your organization's Device Guard
policy" in `commhead.log`); a Mac may say they cannot be checked, which
`install.sh` meets by clearing the download's quarantine mark. Managed
fleets with an application control policy need the programs allowed by
their administrators until they are signed. The `SHA256SUMS` beside the
archives shows a download arrived whole; it is no signature, and says
nothing of who made it.

## Building the packages

`make release` builds every package into `dist/<version>/`; `make
release RELEASE_TARGETS="windows/amd64 linux/amd64"` builds some. The
macOS ones need a Mac. gitagent goes into a package when
`bin/gitagent-<system>-<processor>` (`.exe` on Windows) is there, copied
from CI's gitagent build; for this machine's own, `bin/gitagent`, as `make
gitagent` builds it, will do. The Console's image is
`deploy/console/Dockerfile`, built from the repository's root.
