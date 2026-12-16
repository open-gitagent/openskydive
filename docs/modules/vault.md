# Vault

The secrets a workflow types, such as an app's password, are kept in the
computer's vault: Azure Key Vault or AWS Secrets Manager. A step names one
by its reference,
`⟪ebs-password⟫`. At the start of a session Comm Head reads each secret the
workflow names and hands the values to the guard as sealed values, so the
driver types them and nothing else sees them. One package,
`internal/vault`: the only package that reads secrets, and only Comm Head
imports it (ADR 0010). No SDK: two calls to Azure's REST API, or AWS's,
each request signed with AWS's Signature V4 (`sign.go`).

```
 Console ──POST /api/computers/{id}/vault-test──▶ Console ──POST /v1/vault/test──▶ Comm Head
                                                                                    │
 session starts ─▶ play: w.Secrets() ─▶ vault.Read(names) ──────────────────────────┤
                                          │ values                                  ▼
                                          └──▶ guard (sealed)        1. token: login.microsoftonline.com
                                                                        (app credentials) or
                                                                        169.254.169.254 (managed identity)
                                                                     2. GET https://<vault>.vault.azure.net
                                                                        /secrets/<name>?api-version=7.4
                                                       AWS:          1. keys: the access key, or the
                                                                        instance role's from 169.254.169.254
                                                                     2. POST https://secretsmanager.<region>
                                                                        .amazonaws.com/ GetSecretValue, signed
```

## Interface

**`internal/vault`** (core: no routes; it calls Azure or AWS):

- `Vault`, a computer's vault:
  - `Read(ctx, names) (map[string]string, error)`: signs in once and reads
    each named secret. The first that fails ends it, with an error naming
    the secret and why (`ErrNotFound`, `ErrNoAccess`, or the vault not
    reached), never a value.
  - `Test(ctx) error`: signs in and asks for a secret nobody names. The
    vault's "not found" means the sign-in works, the vault answers and it
    allows reads; nothing is kept.
  - `About() protocol.Vault`: what the health check shows: its kind
    (`azure` or `aws`), its address, and how it signs in (`managed
    identity` or `app credentials`; `instance role` or `access key`).
- `NewAzure(settings, send)` and `NewAWS(settings, send)`: the two
  adapters, from Comm Head's settings; each refuses settings that cannot
  work (below). `send` is nil but in tests.
- `NewEnv(environ)`: the development vault, for trying the agent on a
  developer's computer without a cloud vault. Each secret is the variable
  `COMMHEAD_SECRET_` and its name in capitals with `-` as `_`
  (`openai-api-key` is `COMMHEAD_SECRET_OPENAI_API_KEY`), its name read in any
  capitals; a missing one names its variable. Its `About` is kind `env`,
  sign-in `none`; its test fails when no such variable is set. Comm Head
  takes it only on an address of this computer alone (`127.0.0.1`, `::1`,
  `localhost`), and the Console can never set it.
- In Comm Head's tests, a pretend vault: a map from name to value, and what
  its test says.

**Comm Head's settings** (all `COMMHEAD_*`, so the rule that keeps them from
the driver and the apps it opens covers them too):

| Variable | Means |
|---|---|
| `COMMHEAD_VAULT` | `azure` or `aws`; `env` for the development vault, refused unless `COMMHEAD_ADDR` answers this computer alone; not set for no vault. Any other value stops Comm Head at start |
| `COMMHEAD_SECRET_<NAME>` | With `env`: a secret, such as `COMMHEAD_SECRET_OPENAI_API_KEY` for the key of the agent's model |
| `COMMHEAD_VAULT_KEYS` | With `local`: the file that holds the secrets, a JSON object of each name and its value, such as `{"openai-api-key": "…"}`. The Console on the same computer writes it as a person enters a model's key (`CONSOLE_KEYS_FILE`); it is read at each session's start, so a key entered while Comm Head runs is found. `local`, as `env`, is refused unless `COMMHEAD_ADDR` answers this computer alone |
| `COMMHEAD_VAULT_URL` | The vault, `https://<name>.vault.azure.net` |
| `COMMHEAD_AZURE_CLIENT_ID` | With a managed identity: which one, when the machine has several (optional). With app credentials: the app registration (required) |
| `COMMHEAD_AZURE_TENANT_ID`, `COMMHEAD_AZURE_CLIENT_SECRET` | App credentials: both set. Neither: the machine's managed identity. One alone stops Comm Head at start |
| `COMMHEAD_AWS_REGION` | The secrets' region, such as `eu-west-1`; Secrets Manager is reached at `https://secretsmanager.<region>.amazonaws.com` |
| `COMMHEAD_AWS_ACCESS_KEY_ID`, `COMMHEAD_AWS_SECRET_ACCESS_KEY` | An IAM user's access key: both set. Neither: the EC2 machine's instance role (Amazon WorkSpaces take none, so they need a key). One alone stops Comm Head at start |

**Comm Head's routes:**

| Route | Does |
|---|---|
| `GET /v1/health` | Gains `vault`: `{"kind": "azure", "address": "https://…", "sign_in": "app credentials"}`; left out when the computer has no vault |
| `POST /v1/vault/test` | Tests the connection: `{"connected": true}`, or `{"connected": false, "problem": "…"}` |

**A session**: its workflow's secrets (`w.Secrets()`) are read once its
values are bound, before its first step, and join the sealed values the
guard holds. One that cannot be read, or a computer with no vault, ends the
session failed, naming the secrets whatever failed (a sign-in names none of
its own): `workflow wf_bank needs the vault's ebs-password: secret
"ebs-password": not allowed to read it: Forbidden (ForbiddenByRbac): Caller
is not authorized to perform action on resource.`

**The Console**: `POST /api/computers/{id}/vault-test` asks that computer's
Comm Head and answers what it said. The computer's last health check shows
its vault. `PUT /api/computers/{id}/vault` sets the computer's vault
settings, nothing secret, checked by the same rules Comm Head uses
(`protocol.AzureVaultAddress`, `protocol.CheckAWSRegion`). The page's Vault
screen shows them beside what Comm Head uses, with **Test the
connection**; it has no field for a key or a secret.

## What each failure says

| What went wrong | What the test or the session says |
|---|---|
| Wrong tenant, client id or client secret | `sign in to Azure with the app's credentials: invalid_client: AADSTS7000215: Invalid client secret provided.` |
| Not on an Azure machine, with no app credentials | `sign in with the machine's managed identity: no answer from the metadata address (outside Azure, give the app's credentials): context deadline exceeded` |
| Wrong vault address, or no network | `reach the vault https://…: … no such host` |
| The role is missing, or the vault's firewall refuses | `not allowed to read it: Forbidden (ForbiddenByRbac)` |
| No secret of that name | `secret "ebs-password": no such secret in the vault` |
| AWS: an access key AWS does not know | `sign in to AWS with the access key: UnrecognizedClientException: The security token included in the request is invalid.` (the test, at STS: `InvalidClientTokenId`) |
| AWS: a wrong secret key | `sign in to AWS with the access key: InvalidSignatureException: The request signature we calculated does not match…` |
| AWS: not on an EC2 machine, with no access key | `sign in to AWS as the machine's instance role: no answer from the metadata address (outside AWS, give an access key): …` |
| AWS: an EC2 machine with no role | `sign in to AWS as the machine's instance role: the machine has no instance role` |
| AWS: the policy does not allow the read | `secret "ebs-password": not allowed to read it: AccessDeniedException: User: arn:… is not authorized to perform: secretsmanager:GetSecretValue…`; the test says who it signed in as, and to allow `commhead-connection-test` if the policy names its secrets one by one |
| AWS: a secret stored as key/value pairs, or as binary | `secret "erp-login" holds key/value pairs: store its value as plain text` (binary: `holds binary data`) |
| AWS: a region of another partition (`cn-north-1`) | Comm Head does not start: `the AWS region "cn-north-1" is in a partition of AWS with addresses of its own, which Comm Head does not reach` |

## Invariants

- **A secret's value goes only to the guard**: never into an error, a log,
  an event, the health check or the test's answer.
- **No token, client secret, AWS secret key or session token is logged**,
  nor put in an error.
- **The token goes to the vault alone**: its address must be `https://` and
  end in `.vault.azure.net`, and no redirect is followed. An AWS secret key
  never leaves the computer: a request carries the key's id, the role's
  session token when there is one, and a signature made with the secret
  key, for the region's own Secrets Manager or STS. The region must be one
  of AWS's main partition (`eu-west-1`), as it becomes part of the address.
- **Each session signs in and reads afresh**; nothing is kept between
  sessions, so a rotated secret is used from the next one.
- **The machine's metadata address is called without a proxy** and with a
  short timeout: it answers at once on an Azure or EC2 machine and never
  elsewhere.
- **A secret's name holds only letters, digits and `-`**, the rule every
  vault accepts (Azure refuses `_`).

## How the value travels

| Where | Protected by |
|---|---|
| In Azure Key Vault, AWS Secrets Manager | The cloud encrypts it at rest |
| The cloud to Comm Head | HTTPS (TLS 1.2 or later); Go checks the vault's certificate |
| Signing in | HTTPS to Azure's sign-in; on an AVD or EC2 machine, the machine's metadata address, which never leaves the machine and carries only a token or the role's keys; an AWS secret key signs each request and is never sent (its id and a role's session token are) |
| In Comm Head | Plain text in memory, for the session only; never written to disk |
| Comm Head to the driver | A pipe between two programs on the computer |

## Decided in the design check

- **The workflow names the secrets**: the session's payload loses its
  `secrets` list, which only repeated the names the workflow refers to.
- **The `-`-only rule is the workflow's**: a reference that names no sealed
  input or column is a secret, and one holding `_` is refused when the
  workflow is parsed, so a bad name never reaches a session.
- **The Azure adapter is tested through its interface**: its addresses are
  Azure's own, and the tests give it an HTTP client that sends every call
  to a pretend Azure.
- **The vault is shown and tested from the Console's first page**, which
  the console note describes (React and TypeScript, ADR 0011).
- **Secrets stay in the vault; the Console keeps only how to reach it.** A
  computer's vault settings (kind, Azure address or AWS region, tenant and
  client ids, sign-in) are set from the Console's Vault screen and kept
  with the computer, nothing secret. A secret is read on the computer when
  a step needs it, never by the Console. Comm Head signs in as the
  machine's managed identity or instance role where it can (`identity`), so
  no key exists anywhere; where it cannot, a key is set on the computer
  itself (`key`), and the Console has no field for it, so one breach of the
  Console opens no vault.
- **The Console sends them as they are saved**, and says whether the
  computer took them; a computer that could not be reached keeps its own
  until they are saved again.
- **Comm Head takes the Console's settings at `PUT /v1/vault`** and opens
  that vault at once, for the sessions that start after; the one running
  keeps the vault it started with. It keeps them, no vault included, in its
  vault file beside its sessions folder (on Windows the local app data,
  which a pooled AVD's roaming profile does not carry to another host),
  written whole or not at all, and the file wins over its `COMMHEAD_VAULT`
  settings at the next start. A file that cannot be used, as one whose key
  sign-in has lost its key, starts Comm Head with no vault and logs why, so
  the Console can send settings again. A key is taken only from its
  own environment, and only when the settings sign in with one; signing in
  as the machine drops any key set there.
- **One interface, five adapters**: Azure, AWS, the development vault of
  Comm Head's environment, the local vault of a file on the computer, and
  a pretend vault in Comm Head's tests. Another kind of vault is one more, when a client needs
  it.
- **The settings reach Comm Head as `Config.Vault`, `Config.Azure` and
  `Config.AWS`**:
  only Comm Head may import this package, so its program fills the fields
  without naming the package, and `Serve` opens the vault before it
  starts anything else.
- **Every call to a cloud gives up after 30 seconds**, the metadata address
  after 5, so a session never waits on the vault for ever. Both adapters
  share the client that sets this and refuses redirects (`newClient`).
- **Glossary**: **Vault** added.
- **AWS Secrets Manager** is the second kind of vault
  (`COMMHEAD_VAULT=aws`):
  - it signs in two ways: as the EC2 machine's instance role, read at the
    metadata address (IMDSv2: a session token by `PUT`, then the role's
    keys), or with an access key from Comm Head's settings
    (`COMMHEAD_AWS_ACCESS_KEY_ID`, `COMMHEAD_AWS_SECRET_ACCESS_KEY`)
    anywhere else, Amazon WorkSpaces among them, which take no instance
    role;
  - it reads with `GetSecretValue` at
    `https://secretsmanager.<COMMHEAD_AWS_REGION>.amazonaws.com/`, each
    request signed with AWS's Signature V4, written with the standard
    library and tested against AWS's published test suite (`get-vanilla`
    and `post-x-www-form-urlencoded`); no SDK. That test is the one inside
    the package (`sign_test.go`), as a pretend AWS would have to sign the
    same way to check a signature: AWS's examples are the independent
    answer;
  - a secret holds its value as plain text, as in Azure: one holding
    key/value JSON is refused, saying to store the value as plain text;
  - its connection test first asks who it signed in as (STS
    `GetCallerIdentity`, which needs no permission), so a policy that names
    its secrets one by one, and so refuses the made-up name, is told apart
    from keys that do not work;
  - it is tested against a pretend AWS that checks each request is signed
    with a key it knows, for the right region and service, with the role's
    session token; a real read waits for an account.

## Where the code is

| File | Holds |
|---|---|
| `internal/vault/vault.go` | The package's doc; `Vault`; `ErrNotFound`, `ErrNoAccess` |
| `internal/vault/client.go` | What both adapters share: `newClient` (no redirects, 30 s), `network` (the proxy, but not for the metadata address), the metadata address, the test's made-up name, `reason`, `cause` |
| `internal/vault/azure.go` | `NewAzure`: the address rule, app credentials, the managed identity, `Read`, `Test`, `About` |
| `internal/vault/aws.go` | `NewAWS`: the region rule, an access key, the instance role (IMDSv2), `Read`, `Test` (STS first), `About` |
| `internal/vault/sign.go` | AWS's Signature V4 |
| `internal/vault/env.go` | `NewEnv`: the development vault, secrets from Comm Head's environment |
| `internal/vault/local.go` | `NewLocal`: the local vault, secrets from a file on the computer, for a person who runs the Console and Comm Head on their own computer |
| `internal/commhead/vault.go` | `openVault` from Comm Head's settings; `POST /v1/vault/test` |
| `internal/vault/*_test.go` | `azure_test.go` and `aws_test.go` (each against a pretend cloud), `pretend_test.go` (what they share), `sign_test.go` (AWS's examples), `env_test.go` (the development vault) |

## Seams to test

- **`Vault` through the Azure adapter**, against a pretend Azure
  (`httptest`): a read with app credentials and with a managed identity;
  each failure of the table above; the test's answers; no token or value in
  any error; no redirect followed; settings refused.
- **Comm Head**: the health check shows the vault; `POST /v1/vault/test`;
  a session naming a secret types its value through the pretend driver
  while its events hold only the reference; a secret that cannot be read
  ends the session before its first step.
- **The Console**: `vault-test` against a pretend Comm Head.
- **The UI page**: checked in a browser against the real Console and Comm
  Head (the console note says how far).
- **`Vault` through the AWS adapter**, against a pretend AWS (Secrets
  Manager, STS, an EC2 machine's metadata address): a read with an access
  key and as the instance role; each AWS failure of the table above; the
  test's answers; settings refused. **The signing**, inside the package,
  against AWS's published examples.
- **By hand**: one read and one test against a real vault with app
  credentials; for AWS, its real STS refusing a made-up key.

## Weak spots

- **The local vault's file holds its keys as they are**: only the user
  Comm Head runs as reads it (mode `0600`, or the user's own folder on
  Windows), which keeps other users out and no program that user runs.
  It is for one person's own computer; a shared computer takes a cloud
  vault.

- **Two saves of one computer's vault at once from two Consoles' tabs**
  may leave the Console showing one and the computer using the other: Comm
  Head takes them in turn, but the Console stores before it sends. The
  Vault screen's "In use" column, from the health check, says which.
- **The vault file sits in the system's cache folder** beside the sessions
  (`os.UserCacheDir`): on macOS and Linux a cache the system may clear,
  after which Comm Head goes back to its `COMMHEAD_VAULT` settings until
  the Console sends its own again.
- **The managed identity is not tested** until an AVD is at hand.
- **Azure's public cloud only** (`*.vault.azure.net`).
- **Every Comm Head on one host shares its identity** and its secrets.
- **A value is plain text in Comm Head's memory** while a session runs: an
  administrator of the computer could read it.
- **The test assumes a vault answers "forbidden" before "not found"** to a
  caller without the role: to check on a real vault by taking the role
  away once.
- **A role given on single secrets fails the test** though sessions work:
  "Key Vault Secrets User" on `ebs-password` alone refuses the made-up
  `commhead-connection-test`, and the test says "not allowed to read it".
  Give the role on the vault, or read the test's answer with that in mind.
- **The time limits are not tested**: the metadata address's 5 seconds,
  each Azure call's 30, Comm Head's 40 for a test and the Console's 45 are
  read in the code, not proved by a test, which would take that long.
- **The metadata address is not tried again** when it answers 404, 410 or
  429 while Azure updates it, as Microsoft advises; the session fails, and
  the next one tries afresh.
- **AWS has not read a real secret**: there is no account to test against
  yet. Its real STS has refused a made-up key with the message the code
  expects; Secrets Manager's answers come from AWS's documentation.
- **AWS's other partitions are refused at start**: China
  (`amazonaws.com.cn`), the isolated US regions and the European sovereign
  cloud have addresses of their own.
- **The test's hint about policies is not checked on a real account**: a
  policy naming secrets by ARN (`name-??????`) may need
  `commhead-connection-test*` for the made-up name, as the hint says.
- **An instance role's keys are read once a session** and last hours, more
  than a session needs; a session longer than they last would fail its
  next read.
- **IMDSv2 inside a container** needs the machine to let a token travel
  two hops; Comm Head runs on the machine itself, so it does not.
