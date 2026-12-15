// The computers' screen: each computer the Console knows, its health and
// its vault, with a health check, a test of the vault, the way to record
// or run a workflow on it, ask the agent there or watch its screen, and to
// change or remove it; and the form that adds one.

import { useEffect, useState, type FormEvent } from "react";
import {
  addComputer,
  checkHealth,
  confirmComputer,
  deleteComputer,
  listComputers,
  NeedsToken,
  setSettings,
  testVault,
  updateComputer,
  type Computer,
  type Settings,
  type VaultTest,
} from "./api";
import { go } from "./route";
import { Screen } from "./Screen";
import { agentWords, errorText, inUseWords, PageHead, signInWords, Status, systemNames, useAction, vaultNames, vaultTestWords, when } from "./ui";

// Computers is the screen. When the Console asks for its access token, the
// page's frame asks the person for it.
export function Computers() {
  const [computers, setComputers] = useState<Computer[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState("");

  // load reads the computers again, after any change to them.
  async function load() {
    try {
      setComputers(await listComputers());
      setError("");
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    }
  }

  // The computers are read again every 10 seconds while the page is open,
  // so a session that starts or ends elsewhere shows as it is.
  useEffect(() => {
    load();
    const every = setInterval(load, 10_000);
    return () => clearInterval(every);
  }, []);

  return (
    <main>
      <PageHead
        title="Where workflows run"
        lead="Each computer runs Comm Head, which records and plays workflows there. Its vault holds the secrets a workflow types: it is set on the computer and only tested here."
      >
        <button className="primary" onClick={() => setAdding(true)} disabled={adding}>
          Add a computer
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {adding && (
        <AddComputer
          onAdded={() => {
            setAdding(false);
            load();
          }}
          onCancel={() => setAdding(false)}
        />
      )}
      {computers && computers.length === 0 && !adding && (
        <div className="card empty">
          <p>No computers yet. Add the first: its name and its Comm Head's address.</p>
          <button onClick={() => setAdding(true)}>Add a computer</button>
        </div>
      )}
      <div className="grid two">
        {computers?.map((c) => (
          <ComputerCard key={c.id} computer={c} onChanged={load} />
        ))}
      </div>
    </main>
  );
}

// ComputerCard is one computer: its health, its vault, and what can be done
// with it.
function ComputerCard({ computer, onChanged }: { computer: Computer; onChanged: () => void }) {
  const { busy, error, act } = useAction();
  const [vaultTest, setVaultTest] = useState<VaultTest | null>(null);
  const [editing, setEditing] = useState(false);
  const [watching, setWatching] = useState(false);
  const last = computer.last_health_check;
  const health = last?.health;
  const vault = health?.vault;
  const ready = !!last && !last.problem;

  // send sends the computer's screenshots setting to its Comm Head, which
  // keeps it; the card then shows it from the health check that came back.
  async function send(screenshots: Settings["screenshots"]) {
    await setSettings(computer.id, { screenshots });
    onChanged();
  }

  // confirmChange lets the computer's triggers play again. Its Comm Head is
  // checked first: one that cannot be reached at the new address or with
  // the new certificate would fail every trigger, so the person is asked
  // before confirming it anyway.
  function confirmChange() {
    act("confirm", async () => {
      const hc = await checkHealth(computer.id).catch(() => undefined);
      const why = hc ? hc.problem : "the health check did not answer";
      if (!hc?.health && !confirm(`Its Comm Head could not be reached at ${computer.address}: confirm anyway?\n\n${why}`)) {
        onChanged();
        return;
      }
      await confirmComputer(computer.id);
      onChanged();
    });
  }

  // remove forgets the computer, once the person says so.
  function remove() {
    if (confirm(`Remove ${computer.name}? Its sessions stay; the Console forgets how to reach it.`)) {
      act("remove", async () => {
        await deleteComputer(computer.id);
        onChanged();
      });
    }
  }

  return (
    <article className="card">
      <div className="card-head">
        <h2>{computer.name}</h2>
        {!last ? <Status state="idle">Not checked</Status> : ready ? <Status state="done">Ready</Status> : <Status state="failed">Not ready</Status>}
      </div>
      {computer.in_use && (
        <p className="notice">
          <Status state="running">In use</Status> {inUseWords(computer.in_use)}
        </p>
      )}
      {computer.triggers_paused && (
        <div className="notice bad">
          <p>
            Its triggers wait: its address or its certificate changed. Check the certificate below against what{" "}
            <code>commhead fingerprint</code> prints on the computer, then confirm, and they play here again.
          </p>
          <div className="actions">
            <button className="small" onClick={confirmChange} disabled={busy !== ""}>
              {busy === "confirm" ? "Confirming…" : "Confirm"}
            </button>
          </div>
        </div>
      )}
      <dl className="facts">
        <dt>Comm Head</dt>
        <dd>
          <code>{computer.address}</code>
          {computer.has_access_token && <span className="faint small"> · access token set</span>}
        </dd>
        {computer.cert_sha256 && (
          <>
            <dt>Certificate</dt>
            <dd>
              <code className="fingerprint">{computer.cert_sha256}</code>
              <span className="faint small">
                The one the Console holds this computer to. It must match what <code>commhead fingerprint</code> prints there.
              </span>
            </dd>
          </>
        )}
        <dt>System</dt>
        <dd>{health ? systemNames[health.system] ?? health.system : "—"}</dd>
        <dt>Driver</dt>
        <dd>{health ? health.driver : "—"}</dd>
        <dt>Agent</dt>
        <dd>{agentWords(health)}</dd>
        <dt>Browser extension</dt>
        <dd>
          {health
            ? health.browsers?.length
              ? `Connected in ${health.browsers.join(", ")}: pages are read through the page`
              : "Not connected: pages are read through accessibility"
            : "—"}
        </dd>
        <dt>Screenshots</dt>
        <dd>
          {!health ? (
            "—"
          ) : !health.screenshots ? (
            <span className="quiet small">Its Comm Head is too old to have this setting: update it.</span>
          ) : (
            <>
              <label className="check">
                <input
                  type="checkbox"
                  checked={health.screenshots === "on"}
                  disabled={busy !== "" || !!computer.in_use}
                  onChange={(e) => act("settings", () => send(e.target.checked ? "on" : "off"))}
                />
                The agent may take screenshots
              </label>
              <p className="quiet small">
                {health.screenshots === "on"
                  ? "The agent reads the screen as text, and takes a screenshot when the text is not enough."
                  : "No screenshot is taken for the agent: it reads the screen as text alone. Watching the screen live still works."}
                {computer.in_use && " It changes between sessions: change it once this one ends."}
              </p>
            </>
          )}
        </dd>
        <dt>Checked</dt>
        <dd>{last ? when(last.at) : "Never"}</dd>
      </dl>
      {last?.problem && <p className="notice bad">{last.problem}</p>}
      <section className="card" style={{ background: "var(--sunk)" }}>
        <div className="card-head">
          <span className="label">Vault</span>
          <button className="small quiet" onClick={() => act("vault", async () => setVaultTest(await testVault(computer.id)))} disabled={busy !== ""}>
            {busy === "vault" ? "Testing…" : "Test the vault"}
          </button>
        </div>
        {vault ? (
          <div className="grid" style={{ gap: 4 }}>
            <span>{vaultNames[vault.kind] ?? vault.kind}</span>
            <code className="faint">{vault.address}</code>
            <span className="quiet small">{signInWords(vault.sign_in)}</span>
          </div>
        ) : (
          <p className="quiet">{health ? "No vault set on this computer: it reads no secrets." : "Shown after a health check."}</p>
        )}
        {vaultTest && (
          <p className={vaultTest.connected ? "notice good" : "notice bad"}>
            {vaultTestWords(vaultTest)}
          </p>
        )}
      </section>
      {editing ? (
        <EditComputer
          computer={computer}
          onDone={() => {
            setEditing(false);
            onChanged();
          }}
        />
      ) : (
        <div className="actions">
          <button onClick={() => go(`/record/${encodeURIComponent(computer.id)}`)}>Record</button>
          <button onClick={() => go(`/run/${encodeURIComponent(computer.id)}`)}>Run</button>
          <button onClick={() => go(`/chat/${encodeURIComponent(computer.id)}`)}>Ask the agent</button>
          <button className="quiet" onClick={() => setWatching(!watching)} aria-pressed={watching}>
            {watching ? "Stop watching" : "Watch the screen"}
          </button>
          <button
            className="quiet"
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
          <button className="link" onClick={() => setEditing(true)}>
            Change
          </button>
          <button className="link danger" onClick={remove} disabled={busy !== ""}>
            Remove
          </button>
        </div>
      )}
      {watching && <Screen computer={computer.id} />}
      {error && <p className="notice bad">{error}</p>}
    </article>
  );
}

// addressRule is what a Comm Head's address must be, as the Console checks
// it: Comm Head serves only HTTPS, with its own certificate, which the
// Console always holds it to, on this computer too.
const addressRule = "https:// and the host, with its port if not 443, as https://10.0.0.59:8080: Comm Head serves only https, on this computer too.";

// tokenHint says where a Comm Head's access token is found.
const tokenHint = "COMMHEAD_TOKEN, from the computer's Comm Head settings; the install printed it with the fingerprint.";

// FingerprintField takes the fingerprint of a Comm Head's certificate, as
// `commhead fingerprint` prints it on the computer, under label. Left
// empty, the Console holds the computer to the certificate it shows when
// added or moved, which its card then shows to compare.
function FingerprintField({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  return (
    <label className="field">
      <span>{label}</span>
      <input
        className="code"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete="off"
        spellCheck={false}
        pattern="\s*[0-9a-fA-F]{64}\s*"
        title="64 hexadecimal characters, as commhead fingerprint prints them"
        placeholder="64 hexadecimal characters"
      />
      <span className="hint">
        What <code>commhead fingerprint</code> prints on the computer. Left empty for a new address, the Console takes the
        certificate the computer shows then: compare it on the computer's card.
      </span>
    </label>
  );
}

// AddComputer is the form that adds a computer by its Comm Head's address.
// The address starts empty, with an example as its placeholder: one filled
// in would be added as it is if the person missed it. onCancel closes the
// form, adding nothing.
function AddComputer({ onAdded, onCancel }: { onAdded: () => void; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [accessToken, setAccessToken] = useState("");
  const [fingerprint, setFingerprint] = useState("");
  const { busy, error, act } = useAction();

  // add adds the computer and checks its health at once, so its card
  // shows what it is.
  function add(e: FormEvent) {
    e.preventDefault();
    act("add", async () => {
      const c = await addComputer(name.trim(), address.trim(), accessToken, fingerprint.trim().toLowerCase());
      await checkHealth(c.id).catch(() => undefined); // its card says what went wrong
      onAdded();
    });
  }

  return (
    <form className="card form" onSubmit={add}>
      <div className="card-head">
        <h2>Add a computer</h2>
      </div>
      <div className="row">
        <label className="field">
          <span>Name</span>
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Finance AVD 1" required />
        </label>
        <label className="field">
          <span>Comm Head's address</span>
          <input value={address} onChange={(e) => setAddress(e.target.value)} placeholder="https://10.0.0.59:8080" required />
          <span className="hint">{addressRule}</span>
        </label>
        <label className="field">
          <span>Access token</span>
          <input type="password" value={accessToken} onChange={(e) => setAccessToken(e.target.value)} autoComplete="off" required />
          <span className="hint">{tokenHint}</span>
        </label>
      </div>
      <FingerprintField label="Certificate fingerprint, if you have it" value={fingerprint} onChange={setFingerprint} />
      <div className="actions">
        <button type="submit" disabled={busy !== ""}>
          {busy ? "Adding…" : "Add and check"}
        </button>
        <button type="button" className="quiet" onClick={onCancel} disabled={busy !== ""}>
          Cancel
        </button>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </form>
  );
}

// EditComputer changes a computer's name, address, access token or
// certificate. With the same address an empty token keeps the one it has,
// and a fingerprint given pins the new certificate its Comm Head made; a
// new address needs the token again, as the Console forgets what belonged
// to the old one. A new address or certificate pauses its triggers until a
// person confirms it on the card.
function EditComputer({ computer, onDone }: { computer: Computer; onDone: () => void }) {
  const [name, setName] = useState(computer.name);
  const [address, setAddress] = useState(computer.address);
  const [accessToken, setAccessToken] = useState("");
  const [fingerprint, setFingerprint] = useState("");
  const { busy, error, act } = useAction();
  // moved is whether the address changes, which forgets the token and the
  // certificate the old address had.
  const moved = address.trim() !== computer.address;

  // save sends the change.
  function save(e: FormEvent) {
    e.preventDefault();
    act("save", async () => {
      await updateComputer(computer.id, name.trim(), address.trim(), accessToken || undefined, fingerprint.trim().toLowerCase() || undefined);
      onDone();
    });
  }

  return (
    <form className="form" onSubmit={save}>
      <label className="field">
        <span>Name</span>
        <input value={name} onChange={(e) => setName(e.target.value)} required />
      </label>
      <label className="field">
        <span>Comm Head's address</span>
        <input value={address} onChange={(e) => setAddress(e.target.value)} required />
        <span className="hint">{addressRule}</span>
      </label>
      {moved && (
        <p className="notice">
          A new address forgets this computer's access token and its certificate, as they belong to the Comm Head at the old one.
          Give the token again, and the new certificate's fingerprint if you have it.
        </p>
      )}
      <label className="field">
        <span>{moved ? "Access token" : "New access token"}</span>
        <input
          type="password"
          value={accessToken}
          onChange={(e) => setAccessToken(e.target.value)}
          autoComplete="off"
          placeholder={moved ? "" : "Empty keeps the one it has"}
          required={moved}
        />
        {moved && <span className="hint">{tokenHint}</span>}
      </label>
      <FingerprintField
        label={moved ? "Certificate fingerprint, if you have it" : "New certificate fingerprint, if its Comm Head made a new one"}
        value={fingerprint}
        onChange={setFingerprint}
      />
      {(moved || fingerprint.trim() !== "") && (
        <p className="quiet small">Its triggers wait once this is saved, until you confirm the new {moved ? "address" : "certificate"} on its card.</p>
      )}
      <div className="actions">
        <button type="submit" disabled={busy !== ""}>
          {busy ? "Saving…" : "Save"}
        </button>
        <button type="button" className="link" onClick={onDone}>
          Cancel
        </button>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </form>
  );
}
