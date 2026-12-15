---
status: accepted
---
# Comm Head reads secrets from the vault on the computer, signed in as the computer

A workflow types passwords, such as an app's sign-in. They live in the client's vault, Azure Key Vault or AWS Secrets Manager, where the client's admins add, change and rotate them. Comm Head reads each secret a session's workflow names, on the computer, at the session's start, and hands its value to the guard as a sealed value. It signs in as the machine itself on its cloud's machines (an Azure managed identity on an AVD, an EC2 instance role), and with credentials from its settings anywhere else (an Azure app registration's, an AWS access key; the test VM, a Mac, a Linux desktop, Amazon WorkSpaces, which take no instance role). Which vault a computer reads is set either on the computer, in Comm Head's settings, or from the Console's Vault screen, which keeps and sends only what is not secret: the vault's kind, an Azure vault's address or an AWS region, the tenant and client ids, and whether Comm Head signs in as the machine or with a key. A key is never set from the Console: it is taken only from Comm Head's own settings on the computer, and the Console has no field for one. The Console sees the vault in use through the health check, and can ask Comm Head to test the connection.

## Considered Options

- **The Console reads the secret and sends it with the session**: the value would cross the network, sit in the Console's memory, and come close to Postgres and the Console's logs; one Console would hold every computer's secrets.
- **Comm Head reads it, with credentials the Console sends**: one breach of the Console would open every computer's vault.
- **Comm Head reads it, at any address the Console sends**: a Console that could set any address could point Comm Head at a server of its own and catch Comm Head's Azure token. The Console does set the address, as setting it by hand on every computer did not scale, so Comm Head takes only an address of Azure's own vaults (`https://<name>.vault.azure.net`, nothing after) or an AWS region of the main partition, checked on both sides, follows no redirect, and sends its token nowhere else.
- **A cloud service reads it on the computer's behalf**, as some automation tools do: it needs a cloud service we do not run, and the value still travels to the computer.
- **The computer's own store** (Windows Credential Manager, macOS Keychain, Linux Secret Service): nothing to sign in to, but every computer is set by hand and nothing rotates centrally. Perhaps later, for test machines.

## Consequences

- A secret's value never leaves the computer: only its name reaches the Console, an event, a log or the model.
- A Console that is breached can point a computer at another vault in the same cloud, one the attacker owns: the computer's identity has no role there, so its reads fail and its sessions with them, and no secret is given up; nor does the token reach a server the attacker can read it on. It cannot make Comm Head sign in with a key, as it holds none.
- A rotated secret is used from the next session on, as each session reads afresh.
- On a cloud's own machine no password is installed; elsewhere the app's client secret or the access key is, in Comm Head's settings, and must be rotated like any other.
- The identity belongs to the machine: every Comm Head on one multi-session host reads the same secrets. Teams whose secrets must stay apart need separate vaults or separate hosts.
- A session that names a secret on a computer with no vault, or one that cannot be read, fails before its first step, naming the secret and never its value.
- Another kind of vault is another adapter behind the same interface, added when a client needs one and has an account to test it against.
- No SDK: two calls to Azure's REST API (a token, then the secret), and AWS's request signing (Signature V4), with the standard library.
