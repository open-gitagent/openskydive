// The vault screen: for each computer, how its Comm Head reaches the vault
// its secrets are kept in, as set here and as in use there, with the way to
// change and test it; and the secrets the workflows refer to.

import { useEffect, useState, type FormEvent } from "react";
import {
  checkHealth,
  getWorkflow,
  listComputers,
  listWorkflows,
  NeedsToken,
  setVault,
  testVault,
  type Computer,
  type Vault as VaultInUse,
  type VaultSet,
  type VaultSettings,
  type VaultTest,
  type WorkflowVersion,
} from "./api";
import { errorText, PageHead, signInWords, type State, Status, useAction, vaultNames, vaultTestWords } from "./ui";
import "./Admin.css";

// Vault is the screen. When the Console asks for its access token, the
// page's frame asks the person for it.
export function Vault() {
  const [computers, setComputers] = useState<Computer[] | null>(null);
  const [error, setError] = useState("");

  // load reads the computers again, after any change to one.
  async function load() {
    try {
      setComputers(await listComputers());
      setError("");
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    }
  }

  useEffect(() => {
    load();
  }, []);

  return (
    <main>
      <PageHead
        title="Where secrets are kept"
        lead="Secrets stay in your own vault. Each computer reads one only when a step needs it. The Console keeps only how to reach the vault, never a secret or a key."
      />
      {error && <p className="notice bad">{error}</p>}
      {computers && computers.length === 0 && (
        <div className="card empty">
          <p>No computers yet. Add one first, then set here where its secrets are kept.</p>
          <a className="btn quiet" href="#/computers">
            Go to computers
          </a>
        </div>
      )}
      {computers?.map((c) => (
        <VaultCard key={c.id} computer={c} onChanged={load} />
      ))}
      <Secrets />
    </main>
  );
}

// described is the vault that settings v name, as Comm Head's health check
// would describe it once started with them: an AWS vault's address is its
// region's, and each way of signing in has Comm Head's own words.
function described(v: VaultSettings): VaultInUse {
  if (v.kind === "aws") {
    return {
      kind: "aws",
      address: `https://secretsmanager.${v.region}.amazonaws.com`,
      sign_in: v.sign_in === "key" ? "access key" : "instance role",
    };
  }
  return { kind: "azure", address: v.address ?? "", sign_in: v.sign_in === "key" ? "app credentials" : "managed identity" };
}

// sameVault reports whether the settings set here are the vault Comm Head
// uses, or both are none. Comm Head gives its Azure address without a last
// "/", so one typed with it is still the same.
function sameVault(set: VaultSettings | undefined, inUse: VaultInUse | undefined): boolean {
  if (!set || !inUse) {
    return !set && !inUse;
  }
  const want = described(set);
  const address = (a: string) => a.replace(/\/+$/, "").toLowerCase();
  return want.kind === inUse.kind && address(want.address) === address(inUse.address) && want.sign_in === inUse.sign_in;
}

// cardStatus is a card's status: whether the settings set here are the
// ones in use on the computer, known only once a health check reached it.
function cardStatus(set: VaultSettings | undefined, known: boolean, same: boolean): [State, string] {
  if (!known) {
    return ["idle", "Not checked"];
  }
  if (same) {
    return set ? ["done", "In use"] : ["idle", "No vault"];
  }
  return ["idle", set ? "Not in use yet" : "Not kept here"];
}

// VaultCard is one computer's vault: as set here, as in use there, and
// what can be done with it.
function VaultCard({ computer, onChanged }: { computer: Computer; onChanged: () => void }) {
  const [editing, setEditing] = useState(false);
  // sent is what saving answered: whether the computer took the settings.
  const [sent, setSent] = useState<VaultSet | null>(null);
  const { busy, error, act } = useAction();
  const [test, setTest] = useState<VaultTest | null>(null);
  const set = computer.vault?.kind ? computer.vault : undefined;
  const last = computer.last_health_check;
  const inUse = last?.health?.vault;
  const known = !!last?.health;
  const same = known && sameVault(set, inUse);
  const [state, words] = cardStatus(set, known, same);

  return (
    <article className="card">
      <div className="card-head">
        <h2>{computer.name}</h2>
        <Status state={state}>{words}</Status>
      </div>
      <div className="vault-sides">
        <section>
          <span className="label">Set here</span>
          {set ? <SetHere vault={set} /> : <p className="quiet">None</p>}
        </section>
        <section>
          <span className="label">In use on the computer</span>
          {inUse ? (
            <dl className="facts">
              <dt>Vault</dt>
              <dd>{vaultNames[inUse.kind] ?? inUse.kind}</dd>
              <dt>Address</dt>
              <dd>
                <code>{inUse.address}</code>
              </dd>
              <dt>Sign-in</dt>
              <dd>{signInWords(inUse.sign_in)}</dd>
            </dl>
          ) : (
            <p className="quiet">
              {known ? "None" : last ? "Not known: its last health check did not reach Comm Head" : "Not checked yet"}
            </p>
          )}
        </section>
      </div>
      {sent && (
        <p className={sent.vault_sent ? "notice good" : "notice bad"}>
          {sent.vault_sent
            ? "Sent: the computer uses this vault from its next run."
            : `Kept here, not sent: ${sent.vault_problem ?? "the computer did not take them"}.`}
        </p>
      )}
      {set && !same && <StartWith vault={set} />}
      {!set && inUse?.kind === "env" && (
        <p className="notice">
          Comm Head reads its secrets from its own environment, a vault for development that is set on the computer, not here.
          Change, to have it read them from AWS or Azure instead.
        </p>
      )}
      {!set && inUse && inUse.kind !== "env" && (
        <p className="notice">
          Comm Head uses the vault it was started with, which is not kept here. Change, to keep how it reaches that vault here as
          well.
        </p>
      )}
      {editing && (
        <VaultEditor
          computer={computer}
          onCancel={() => setEditing(false)}
          onSaved={(r) => {
            setEditing(false);
            setSent(r);
            onChanged();
          }}
        />
      )}
      <div className="actions">
        {!editing && <button onClick={() => setEditing(true)}>Change</button>}
        <button
          className="quiet"
          title="Tests the vault Comm Head uses now"
          onClick={() => act("test", async () => setTest(await testVault(computer.id)))}
          disabled={busy !== ""}
        >
          {busy === "test" ? "Testing…" : "Test the connection"}
        </button>
        <button
          className="link"
          onClick={() =>
            act("health", async () => {
              await checkHealth(computer.id);
              onChanged();
            })
          }
          disabled={busy !== ""}
        >
          {busy === "health" ? "Checking…" : "Health check"}
        </button>
      </div>
      {test && (
        <p className={test.connected ? "notice good" : "notice bad"}>
          {vaultTestWords(test)}
        </p>
      )}
      {error && <p className="notice bad">{error}</p>}
    </article>
  );
}

// SetHere is a computer's vault settings as set here, each in words.
function SetHere({ vault }: { vault: VaultSettings }) {
  return (
    <dl className="facts">
      <dt>Vault</dt>
      <dd>{vaultNames[vault.kind]}</dd>
      {vault.kind === "aws" ? (
        <>
          <dt>Region</dt>
          <dd>
            <code>{vault.region}</code>
          </dd>
        </>
      ) : (
        <>
          <dt>Address</dt>
          <dd>
            <code>{vault.address}</code>
          </dd>
        </>
      )}
      {vault.tenant_id && (
        <>
          <dt>Tenant id</dt>
          <dd>
            <code>{vault.tenant_id}</code>
          </dd>
        </>
      )}
      {vault.client_id && (
        <>
          <dt>Client id</dt>
          <dd>
            <code>{vault.client_id}</code>
          </dd>
        </>
      )}
      <dt>Signs in</dt>
      <dd>{vault.sign_in === "key" ? "With a key on the computer" : "As the machine itself"}</dd>
    </dl>
  );
}

// keyLines are the settings a key sign-in needs on the computer itself,
// with placeholders for their values, which the Console never holds; none
// for signing in as the machine.
function keyLines(v: VaultSettings): string[] {
  if (v.sign_in !== "key") {
    return [];
  }
  if (v.kind === "aws") {
    return ["COMMHEAD_AWS_ACCESS_KEY_ID=<from the IAM user>", "COMMHEAD_AWS_SECRET_ACCESS_KEY=<from the IAM user>"];
  }
  return ["COMMHEAD_AZURE_CLIENT_SECRET=<from the app registration>"];
}

// StartWith says that the computer does not use these settings yet, and
// what makes it: saving them again once it can be reached, and for a key
// sign-in, the key set on that computer first.
function StartWith({ vault }: { vault: VaultSettings }) {
  const keys = keyLines(vault);
  return (
    <div className="notice vault-start">
      <p>The computer does not use these yet. Save them again once it can be reached.</p>
      {keys.length > 0 && (
        <>
          <p className="quiet small">A key sign-in also needs the key set where its Comm Head runs, which the Console never holds:</p>
          <pre>{keys.join("\n")}</pre>
        </>
      )}
    </div>
  );
}

// awsRegions are the AWS regions the editor offers, each with its place;
// another is typed.
const awsRegions = [
  ["us-east-1", "N. Virginia"],
  ["us-east-2", "Ohio"],
  ["us-west-1", "N. California"],
  ["us-west-2", "Oregon"],
  ["ca-central-1", "Canada"],
  ["sa-east-1", "São Paulo"],
  ["eu-west-1", "Ireland"],
  ["eu-west-2", "London"],
  ["eu-west-3", "Paris"],
  ["eu-central-1", "Frankfurt"],
  ["eu-north-1", "Stockholm"],
  ["me-central-1", "UAE"],
  ["ap-south-1", "Mumbai"],
  ["ap-southeast-1", "Singapore"],
  ["ap-southeast-2", "Sydney"],
  ["ap-northeast-1", "Tokyo"],
  ["ap-northeast-2", "Seoul"],
];

// otherRegion is the region list's choice that lets the person type one.
const otherRegion = "other";

// startingSettings are what the editor starts from: the settings set here;
// else the vault Comm Head uses, as its last health check tells; else none.
function startingSettings(c: Computer): VaultSettings {
  if (c.vault?.kind) {
    return c.vault;
  }
  const u = c.last_health_check?.health?.vault;
  const signIn = u?.sign_in === "app credentials" || u?.sign_in === "access key" ? "key" : "identity";
  switch (u?.kind) {
    case "azure":
      return { kind: "azure", address: u.address, sign_in: signIn };
    case "aws":
      return { kind: "aws", region: u.address.match(/secretsmanager\.([a-z0-9-]+)\./)?.[1] ?? "", sign_in: signIn };
  }
  return { kind: "", sign_in: "identity" };
}

// sent is what saving settings v sends: only what its kind uses, trimmed.
function sent(v: VaultSettings): VaultSettings {
  switch (v.kind) {
    case "azure":
      return {
        kind: "azure",
        address: v.address?.trim(),
        tenant_id: v.sign_in === "key" ? v.tenant_id?.trim() || undefined : undefined,
        client_id: v.client_id?.trim() || undefined,
        sign_in: v.sign_in,
      };
    case "aws":
      return { kind: "aws", region: v.region?.trim(), sign_in: v.sign_in };
  }
  return { kind: "", sign_in: "identity" };
}

// VaultEditor changes how a computer's Comm Head reaches its vault. It has
// no field for a key or a secret: those are set on the computer itself.
function VaultEditor({ computer, onSaved, onCancel }: { computer: Computer; onSaved: (r: VaultSet) => void; onCancel: () => void }) {
  const [v, setV] = useState(() => startingSettings(computer));
  const [typing, setTyping] = useState(() => !!v.region && !awsRegions.some(([r]) => r === v.region));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const kinds: [VaultSettings["kind"], string, string][] = [
    ["", "None", "This computer reads no secrets."],
    ["aws", vaultNames.aws, "Secrets in an AWS account, read in one of its regions."],
    ["azure", vaultNames.azure, "Secrets in an Azure key vault, read at its address."],
  ];

  // change sets part of the settings.
  function change(part: Partial<VaultSettings>) {
    // A client id is an app's with a key and an identity's without one:
    // another sign-in clears it, and the tenant a key needed.
    const cleared = part.sign_in && part.sign_in !== v.sign_in ? { tenant_id: "", client_id: "" } : {};
    setV({ ...v, ...cleared, ...part });
  }

  // chooseRegion takes a region from the list, or opens the field to type
  // one.
  function chooseRegion(r: string) {
    setTyping(r === otherRegion);
    change({ region: r === otherRegion ? "" : r });
  }

  // save sends the settings; the Console says what is wrong with them, if
  // anything.
  async function save(e: FormEvent) {
    e.preventDefault();
    setError("");
    setSaving(true);
    try {
      onSaved(await setVault(computer.id, sent(v)));
    } catch (err) {
      setError(errorText(err));
      setSaving(false);
    }
  }

  return (
    <form className="form vault-editor" onSubmit={save}>
      <div className="choices">
        {kinds.map(([kind, name, words]) => (
          <label key={kind} className="choice">
            <span className="check">
              <input type="radio" name={`kind-${computer.id}`} checked={v.kind === kind} onChange={() => change({ kind })} />
              {name}
            </span>
            <span className="quiet small">{words}</span>
          </label>
        ))}
      </div>
      {v.kind === "aws" && (
        <div className="row">
          <label className="field">
            <span>Region</span>
            <select value={typing ? otherRegion : v.region ?? ""} onChange={(e) => chooseRegion(e.target.value)} required>
              <option value="" disabled>
                Choose a region
              </option>
              {awsRegions.map(([r, place]) => (
                <option key={r} value={r}>
                  {r} · {place}
                </option>
              ))}
              <option value={otherRegion}>Another region…</option>
            </select>
          </label>
          {typing && (
            <label className="field">
              <span>Its name</span>
              <input
                value={v.region ?? ""}
                onChange={(e) => change({ region: e.target.value })}
                placeholder="ap-east-1"
                required
              />
            </label>
          )}
        </div>
      )}
      {v.kind === "azure" && (
        <div className="row">
          <label className="field">
            <span>Vault address</span>
            <input
              value={v.address ?? ""}
              onChange={(e) => change({ address: e.target.value })}
              placeholder="https://acme-finance-kv.vault.azure.net"
              required
            />
            <span className="hint">In Azure: the Key Vault's Overview, Vault URI.</span>
          </label>
        </div>
      )}
      {v.kind !== "" && (
        <div className="choices">
          <label className="choice">
            <span className="check">
              <input
                type="radio"
                name={`sign-in-${computer.id}`}
                checked={v.sign_in === "identity"}
                onChange={() => change({ sign_in: "identity" })}
              />
              The machine's identity (recommended)
            </span>
            <span className="quiet small">Managed identity on Azure, the instance role on AWS. No key exists anywhere.</span>
          </label>
          <label className="choice">
            <span className="check">
              <input
                type="radio"
                name={`sign-in-${computer.id}`}
                checked={v.sign_in === "key"}
                onChange={() => change({ sign_in: "key" })}
              />
              A key on the computer
            </span>
            <span className="quiet small">
              For a machine outside the cloud. The key is set on that computer; the Console never holds it.
            </span>
          </label>
        </div>
      )}
      {v.kind === "azure" && <AzureIDs v={v} change={change} />}
      <div className="actions">
        <button type="submit" disabled={saving}>
          {saving ? "Saving…" : "Save"}
        </button>
        <button type="button" className="link" onClick={onCancel}>
          Cancel
        </button>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </form>
  );
}

// AzureIDs are the Azure ids a sign-in needs, with an example and where
// each is found. With the machine's identity, no tenant is needed, and a
// client id only for an identity the person made (user-assigned); with a
// key, both the tenant and the app registration's client id.
function AzureIDs({ v, change }: { v: VaultSettings; change: (c: Partial<VaultSettings>) => void }) {
  const key = v.sign_in === "key";
  return (
    <div className="row">
      {key && (
        <label className="field">
          <span>Tenant ID</span>
          <input
            value={v.tenant_id ?? ""}
            onChange={(e) => change({ tenant_id: e.target.value })}
            placeholder="9b1d4c3e-2f6a-4e8b-a7d5-1c0e9f3b6a24"
            required
            autoComplete="off"
          />
          <span className="hint">In Azure: Microsoft Entra ID, Overview, Tenant ID.</span>
        </label>
      )}
      <label className="field">
        <span>Client ID{key ? "" : ", if any"}</span>
        <input
          value={v.client_id ?? ""}
          onChange={(e) => change({ client_id: e.target.value })}
          placeholder={key ? "5e8a7c2d-1f3b-4a6e-b9d0-7c2e4f8a1b35" : "Empty for the usual system-assigned identity"}
          required={key}
          autoComplete="off"
        />
        <span className="hint">
          {key
            ? "In Azure: the app registration's Overview, Application (client) ID."
            : "Only for a user-assigned identity: its Client ID, from its Overview."}
        </span>
      </label>
    </div>
  );
}

// SecretUse is one secret the workflows refer to, by its name, with the
// workflows that refer to it.
interface SecretUse {
  name: string;
  workflows: WorkflowVersion[];
}

// referenceRule finds each reference ⟪name⟫ in a workflow's file, as the
// Console's own rule does. In a saved file, each one is a secret's.
const referenceRule = /⟪([a-z][a-z0-9_-]{0,39})⟫/g;

// secretsUsed reads every workflow's newest file and gathers the secrets
// they refer to, by name.
async function secretsUsed(): Promise<SecretUse[]> {
  const listed = await listWorkflows();
  const files = await Promise.all(listed.map((w) => getWorkflow(w.id)));
  const byName = new Map<string, SecretUse>();
  listed.forEach((w, i) => {
    for (const [, name] of (files[i].file ?? "").matchAll(referenceRule)) {
      const use = byName.get(name) ?? { name, workflows: [] };
      if (!use.workflows.includes(w)) {
        use.workflows.push(w);
      }
      byName.set(name, use);
    }
  });
  return [...byName.values()].sort((a, b) => a.name.localeCompare(b.name));
}

// Secrets is the card of the secrets the workflows refer to, each with the
// workflows that use it.
function Secrets() {
  const [uses, setUses] = useState<SecretUse[] | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    secretsUsed().then(setUses, (err) => setError(err instanceof NeedsToken ? "" : errorText(err)));
  }, []);

  return (
    <section className="card">
      <div className="card-head">
        <h2>Secrets the workflows use</h2>
      </div>
      <p className="quiet">
        A step refers to a secret by its name, such as <code>⟪erp-password⟫</code>. Its value is only in the vault: the
        computer reads it there when the step plays, and the Console never sees it.
      </p>
      {error && <p className="notice bad">{error}</p>}
      {!uses && !error && <p className="faint">Reading the workflows…</p>}
      {uses && uses.length === 0 && <p className="faint">No workflow refers to a secret yet.</p>}
      {uses && uses.length > 0 && (
        <div className="table-wrap">
          <table className="secrets">
            <thead>
              <tr>
                <th>Secret</th>
                <th>Used by</th>
              </tr>
            </thead>
            <tbody>
              {uses.map((u) => (
                <tr key={u.name}>
                  <td>
                    <code>{u.name}</code>
                  </td>
                  <td>
                    <ul className="secret-uses">
                      {u.workflows.map((w) => (
                        <li key={w.id}>
                          <a href={`#/workflows/${encodeURIComponent(w.id)}`}>{w.name}</a>
                        </li>
                      ))}
                    </ul>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
