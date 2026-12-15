// Tests for the store: one suite, run on Memory and, when
// CONSOLE_TEST_POSTGRES names a database, on Postgres.

package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/triggers"
)

// keeper is what both adapters do.
type keeper interface {
	computers.Store
	triggers.Store
	SaveWorkflow(ctx context.Context, v WorkflowVersion) (WorkflowVersion, error)
	Workflows(ctx context.Context) ([]WorkflowVersion, error)
	WorkflowVersion(ctx context.Context, id string, n int) (WorkflowVersion, error)
	SaveAgent(ctx context.Context, v AgentVersion) (AgentVersion, error)
	Agents(ctx context.Context) ([]AgentVersion, error)
	AgentVersion(ctx context.Context, id string, n int) (AgentVersion, error)
	AddSession(ctx context.Context, s Session) error
	Sessions(ctx context.Context) ([]Session, error)
	NewestSessions(ctx context.Context, workflow string, trials bool, limit int) ([]Session, error)
	Trials(ctx context.Context, recording string, limit int) ([]Session, error)
	TrialHeads(ctx context.Context, recordings []string) (map[string]TrialHead, error)
	PutRecording(ctx context.Context, r Recording) error
	Recording(ctx context.Context, id string) (Recording, error)
	Recordings(ctx context.Context, limit int) ([]Recording, error)
	StillRecording(ctx context.Context) ([]Recording, error)
	DeleteRecording(ctx context.Context, id string) error
	Session(ctx context.Context, id string) (Session, error)
	AddEvent(ctx context.Context, session string, e Event) error
	Events(ctx context.Context, session string, after int64) ([]Event, error)
	EventsOfKind(ctx context.Context, session string, kinds ...string) ([]Event, error)
	EventsOfKindIn(ctx context.Context, sessions []string, kinds ...string) (map[string][]Event, error)
	LastEventID(ctx context.Context, session string) (int64, error)
	EndSession(ctx context.Context, id, outcome, reason string) error
	ForgetSession(ctx context.Context, id string) error
	Following(ctx context.Context) ([]Session, error)
	AddAudit(ctx context.Context, e AuditEntry) error
	Audit(ctx context.Context, limit int) ([]AuditEntry, error)
}

// testKey is the key the tests seal access tokens with.
var testKey = bytes.Repeat([]byte{7}, 32)

// eachStore runs test on a new Memory and, when CONSOLE_TEST_POSTGRES
// names a database, on it, emptied first.
func eachStore(t *testing.T, test func(t *testing.T, s keeper)) {
	t.Run("memory", func(t *testing.T) { test(t, NewMemory()) })
	t.Run("postgres", func(t *testing.T) { test(t, openTestPostgres(t, testKey)) })
}

// openTestPostgres opens the database CONSOLE_TEST_POSTGRES names, with
// its tables emptied, sealing tokens with key. The test is skipped when
// none is named.
func openTestPostgres(t *testing.T, key []byte) *Postgres {
	t.Helper()
	url := os.Getenv("CONSOLE_TEST_POSTGRES")
	if url == "" {
		t.Skip("needs Postgres: set CONSOLE_TEST_POSTGRES to a database's URL (make db starts one) to run it")
	}
	p, err := Open(context.Background(), url, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if _, err := p.pool.Exec(context.Background(), "TRUNCATE computers, workflow_versions, agent_versions, session_events, sessions, audit, trigger_records, triggers, recordings"); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestComputersAreKeptAndTheirNamesOnce checks a computer added, read,
// listed, changed with its last health check, refused a name another has
// in other capitals, and removed.
func TestComputersAreKeptAndTheirNamesOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		c := computers.Computer{ID: "c_1", Name: "Finance AVD", Address: "http://10.0.0.59:8080", AccessToken: "tok"}
		if err := s.PutComputer(ctx, c); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
		c.LastHealthCheck = &computers.HealthCheck{At: at, Health: &protocol.Health{Protocols: []int{1}, Driver: "running"}, Problem: ""}
		c.Name = "Finance AVD 1"
		if err := s.PutComputer(ctx, c); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetComputer(ctx, "c_1")
		switch {
		case err != nil:
			t.Fatal(err)
		case got.Name != "Finance AVD 1" || got.AccessToken != "tok" || got.LastHealthCheck == nil ||
			!got.LastHealthCheck.At.Equal(at) || got.LastHealthCheck.Health == nil || got.LastHealthCheck.Health.Driver != "running":
			t.Errorf("read back %+v", got)
		}
		other := computers.Computer{ID: "c_2", Name: "FINANCE avd 1", Address: "http://10.0.0.60:8080"}
		if err := s.PutComputer(ctx, other); !errors.Is(err, computers.ErrNameTaken) {
			t.Errorf("a name taken in other capitals: %v", err)
		}
		other.Name = "Payroll AVD"
		if err := s.PutComputer(ctx, other); err != nil {
			t.Fatal(err)
		}
		if list, err := s.ListComputers(ctx); err != nil || len(list) != 2 {
			t.Errorf("listed %v, %v", list, err)
		}
		if err := s.DeleteComputer(ctx, "c_1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetComputer(ctx, "c_1"); !errors.Is(err, computers.ErrNotFound) {
			t.Errorf("a removed computer read: %v", err)
		}
		if err := s.DeleteComputer(ctx, "c_1"); !errors.Is(err, computers.ErrNotFound) {
			t.Errorf("a removed computer removed again: %v", err)
		}
	})
}

// TestTheAccessTokenIsSealed checks that Postgres never holds a Comm Head
// access token in plain, and that a store with another key cannot read
// it.
func TestTheAccessTokenIsSealed(t *testing.T) {
	p := openTestPostgres(t, testKey)
	ctx := context.Background()
	if err := p.PutComputer(ctx, computers.Computer{ID: "c_1", Name: "A", Address: "http://a:8080", AccessToken: "tok-in-plain"}); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := p.pool.QueryRow(ctx, "SELECT access_token FROM computers WHERE id = 'c_1'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || bytes.Contains(raw, []byte("tok-in-plain")) {
		t.Errorf("the table holds the token as %q", raw)
	}
	q, err := Open(ctx, os.Getenv("CONSOLE_TEST_POSTGRES"), bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if _, err := q.GetComputer(ctx, "c_1"); err == nil {
		t.Error("a store with another key read the token")
	}
}

// TestTriggerSecretsAndRecordFieldsAreSealed checks that Postgres never
// holds a trigger's secrets or a record's fields in plain.
func TestTriggerSecretsAndRecordFieldsAreSealed(t *testing.T) {
	p := openTestPostgres(t, testKey)
	ctx := context.Background()
	if err := p.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1",
		Secret: "trs-in-plain", CallbackSecret: "tcs-in-plain"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"account_number": "4410003"}, Status: triggers.Queued}}); err != nil {
		t.Fatal(err)
	}
	var secret, callback, fields []byte
	if err := p.pool.QueryRow(ctx, "SELECT secret, callback_secret FROM triggers WHERE id = 'trg_1'").Scan(&secret, &callback); err != nil {
		t.Fatal(err)
	}
	if err := p.pool.QueryRow(ctx, "SELECT fields FROM trigger_records WHERE trigger_id = 'trg_1' AND id = 'r1'").Scan(&fields); err != nil {
		t.Fatal(err)
	}
	for plain, raw := range map[string][]byte{"trs-in-plain": secret, "tcs-in-plain": callback, "4410003": fields} {
		if len(raw) == 0 || bytes.Contains(raw, []byte(plain)) {
			t.Errorf("the table holds %s as %q", plain, raw)
		}
	}
}

// TestASealedValueOpensOnlyInItsOwnRow checks that a secret kept is bound
// to its row and column: a computer's address changed in the database, a
// trigger's two secrets swapped, or a record's fields copied to another
// record, can no longer be opened, while the rows left alone still are;
// and that a computer's token is bound to its certificate and pause too.
func TestASealedValueOpensOnlyInItsOwnRow(t *testing.T) {
	p := openTestPostgres(t, testKey)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := p.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.PutComputer(ctx, computers.Computer{ID: "c_1", Name: "A", Address: "http://a:8080", AccessToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE computers SET address = 'http://elsewhere:8080' WHERE id = 'c_1'")
	if _, err := p.GetComputer(ctx, "c_1"); err == nil {
		t.Error("a token opened for an address changed in the database")
	}
	for name, edit := range map[string]string{
		"a certificate":       "UPDATE computers SET cert_sha256 = repeat('e', 64) WHERE id = 'c_2'",
		"its triggers' pause": "UPDATE computers SET triggers_paused = false WHERE id = 'c_2'",
	} {
		c := computers.Computer{ID: "c_2", Name: "B", Address: "https://b:8443", AccessToken: "tok-b", CertSHA256: strings.Repeat("a", 64), Paused: true}
		if err := p.PutComputer(ctx, c); err != nil {
			t.Fatal(err)
		}
		if got, err := p.GetComputer(ctx, "c_2"); err != nil || got.AccessToken != "tok-b" {
			t.Fatalf("the computer as kept: %+v, %v", got, err)
		}
		exec(edit)
		if _, err := p.GetComputer(ctx, "c_2"); err == nil {
			t.Errorf("a token opened for %s changed in the database", name)
		}
	}
	for _, id := range []string{"trg_1", "trg_2"} {
		if err := p.SaveTrigger(ctx, triggers.Trigger{ID: id, WorkflowID: "w_1", Name: id, ComputerID: "c_1", Secret: "trs_" + id, CallbackSecret: "tcs_" + id}); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE triggers SET secret = callback_secret, callback_secret = secret WHERE id = 'trg_1'")
	if _, err := p.Trigger(ctx, "trg_1"); err == nil {
		t.Error("a trigger's secrets opened once swapped")
	}
	if got, err := p.Trigger(ctx, "trg_2"); err != nil || got.Secret != "trs_trg_2" {
		t.Errorf("a trigger left alone: %+v, %v", got, err)
	}
	if _, err := p.AddRecords(ctx, "trg_2", []triggers.Record{{ID: "r1", Fields: map[string]string{"name": "Ada"}, Status: triggers.Queued},
		{ID: "r2", Fields: map[string]string{"name": "Grace"}, Status: triggers.Queued}}); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE trigger_records SET fields = (SELECT fields FROM trigger_records WHERE trigger_id = 'trg_2' AND id = 'r1') WHERE trigger_id = 'trg_2' AND id = 'r2'")
	if _, err := p.TriggerRecord(ctx, "trg_2", "r2"); err == nil {
		t.Error("a record's fields opened in another record")
	}
	if got, err := p.TriggerRecord(ctx, "trg_2", "r1"); err != nil || got.Fields["name"] != "Ada" {
		t.Errorf("a record left alone: %+v, %v", got, err)
	}
}

// TestSecretsAreSealedAnewOnlyAsTheirMigrationApplies checks that the
// secrets of a database from before secrets were bound (schema 8) are
// bound to their rows as migrations 009 and 011 apply, and read as before;
// and that afterwards a value bound less, written to the database with the
// sealing table's mark set back, is never opened.
func TestSecretsAreSealedAnewOnlyAsTheirMigrationApplies(t *testing.T) {
	p := openTestPostgres(t, testKey)
	ctx := context.Background()
	url := os.Getenv("CONSOLE_TEST_POSTGRES")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := p.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	n := p.aead.NonceSize()
	sealed := func(plain string, bound []byte) []byte {
		nonce := make([]byte, n)
		rand.Read(nonce)
		return p.aead.Seal(nonce, nonce, []byte(plain), bound)
	}
	exec(`DROP TABLE sealing;
		DROP INDEX sessions_newest, sessions_newest_of_workflow, sessions_followed, session_events_kind, trigger_records_running, trigger_records_newest;
		ALTER TABLE computers DROP COLUMN cert_sha256, DROP COLUMN triggers_paused;
		ALTER TABLE sessions DROP COLUMN trial_of, DROP COLUMN permission_mode;
		DROP TABLE recordings;
		DELETE FROM schema_version WHERE version >= 9`)
	exec("INSERT INTO computers (id, name, address, access_token) VALUES ('c_1', 'A', 'http://a:8080', $1)", sealed("tok-before", nil))
	exec("INSERT INTO triggers (id, workflow_id, name, computer_id, secret, callback_secret) VALUES ('trg_1', 'w_1', 'T', 'c_1', $1, $2)",
		sealed("trs-before", nil), sealed("tcs-before", nil))
	upgraded, err := Open(ctx, url, testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	if got, err := upgraded.GetComputer(ctx, "c_1"); err != nil || got.AccessToken != "tok-before" {
		t.Fatalf("the token sealed before: %+v, %v", got, err)
	}
	if got, err := upgraded.Trigger(ctx, "trg_1"); err != nil || got.Secret != "trs-before" || got.CallbackSecret != "tcs-before" {
		t.Fatalf("the trigger's secrets sealed before: %+v, %v", got, err)
	}
	var raw []byte
	if err := p.pool.QueryRow(ctx, "SELECT access_token FROM computers WHERE id = 'c_1'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := p.aead.Open(nil, raw[:n], raw[n:], tokenBinding("c_1", "http://a:8080", "", false)); err != nil {
		t.Errorf("the token is not bound to its computer, certificate and pause: %v", err)
	}

	for name, value := range map[string][]byte{
		"bound to nothing":                 sealed("tok-forged", nil),
		"bound to its id and address only": sealed("tok-forged", boundTo("computers.access_token", "c_1", "http://a:8080")),
	} {
		exec("UPDATE computers SET access_token = $1 WHERE id = 'c_1'", value)
		exec("UPDATE sealing SET version = 1")
		again, err := Open(ctx, url, testKey)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := again.GetComputer(ctx, "c_1"); err == nil {
			t.Errorf("a token %s, written after the migrations with the mark set back, opened: %q", name, got.AccessToken)
		}
		again.Close()
	}
}

// TestVersionsAreSavedInTurn checks that a workflow's and an agent's
// versions are kept in turn: the next one saved, one saved first by
// someone else refused, one above none refused, the newest and each read
// back, and each workflow listed by its newest version.
func TestVersionsAreSavedInTurn(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		save := func(id string, n int, name string) error {
			_, err := s.SaveWorkflow(ctx, WorkflowVersion{WorkflowID: id, Version: n, Name: name, File: "name: " + name + "\n"})
			return err
		}
		for _, err := range []error{save("w_1", 1, "Payroll"), save("w_1", 2, "Payroll"), save("w_2", 1, "Bank accounts")} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := save("w_1", 2, "Payroll"); !errors.Is(err, ErrConflict) {
			t.Errorf("version 2 saved again: %v", err)
		}
		if err := save("w_1", 5, "Payroll"); !errors.Is(err, ErrNotFound) {
			t.Errorf("version 5 above version 2: %v", err)
		}
		newest, err := s.WorkflowVersion(ctx, "w_1", 0)
		if err != nil || newest.Version != 2 || newest.File != "name: Payroll\n" || newest.SavedAt.IsZero() {
			t.Errorf("the newest: %+v, %v", newest, err)
		}
		if _, err := s.WorkflowVersion(ctx, "w_9", 0); !errors.Is(err, ErrNotFound) {
			t.Errorf("a workflow none saved: %v", err)
		}
		list, err := s.Workflows(ctx)
		if err != nil || len(list) != 2 || list[0].Name != "Bank accounts" || list[1].Version != 2 {
			t.Errorf("listed %+v, %v", list, err)
		}

		a := AgentVersion{AgentID: "a_1", Version: 1, Name: "operator", Label: "0.1.0", Model: "openai:gpt-5.5", Files: map[string]string{"SOUL.md": "Be careful."}, Harness: "own"}
		if _, err := s.SaveAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveAgent(ctx, a); !errors.Is(err, ErrConflict) {
			t.Errorf("an agent's version 1 saved again: %v", err)
		}
		got, err := s.AgentVersion(ctx, "a_1", 1)
		if err != nil || got.Files["SOUL.md"] != "Be careful." || got.Model != "openai:gpt-5.5" || got.Harness != "own" {
			t.Errorf("the agent read back: %+v, %v", got, err)
		}
		if agents, err := s.Agents(ctx); err != nil || len(agents) != 1 {
			t.Errorf("agents listed %+v, %v", agents, err)
		}
	})
}

// TestASessionKeepsEachEventOnce checks a session added and listed, with
// the trigger that started it, its events kept once each in order and read
// after an id or by their kinds, then ended and forgotten, when it is no
// longer followed.
func TestASessionKeepsEachEventOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		ses := Session{ID: "s_1", ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 2, Rows: []map[string]string{{"bank": "XB National"}}, TriggerID: "trg_1"}
		if err := s.AddSession(ctx, ses); err != nil {
			t.Fatal(err)
		}
		if err := s.AddSession(ctx, ses); !errors.Is(err, ErrConflict) {
			t.Errorf("a session added twice: %v", err)
		}
		for _, e := range []Event{{1, "session_started", []byte(`{"id":1}`)}, {2, "step_started", []byte(`{"id":2}`)},
			{2, "step_started", []byte(`{"id":2}`)}, {3, "row_done", []byte(`{"id":3,"outcome":"done"}`)}} {
			if err := s.AddEvent(ctx, "s_1", e); err != nil {
				t.Fatal(err)
			}
		}
		events, err := s.Events(ctx, "s_1", 1)
		if err != nil || len(events) != 2 || events[0].ID != 2 || string(events[1].Raw) != `{"id":3,"outcome":"done"}` {
			t.Errorf("the events after 1: %+v, %v", events, err)
		}
		if last, err := s.LastEventID(ctx, "s_1"); err != nil || last != 3 {
			t.Errorf("the last event: %d, %v", last, err)
		}
		if rows, err := s.EventsOfKind(ctx, "s_1", "row_done", "usage"); err != nil || len(rows) != 1 || rows[0].ID != 3 {
			t.Errorf("the row_done and usage events: %+v, %v", rows, err)
		}
		if following, err := s.Following(ctx); err != nil || len(following) != 1 {
			t.Errorf("following %+v, %v", following, err)
		}
		if err := s.EndSession(ctx, "s_1", "done", "every step done"); err != nil {
			t.Fatal(err)
		}
		if err := s.ForgetSession(ctx, "s_1"); err != nil {
			t.Fatal(err)
		}
		got, err := s.Session(ctx, "s_1")
		if err != nil || got.EndedAt.IsZero() || got.Outcome != "done" || !got.Forgotten || got.Rows[0]["bank"] != "XB National" || got.TriggerID != "trg_1" {
			t.Errorf("the session read back: %+v, %v", got, err)
		}
		if following, err := s.Following(ctx); err != nil || len(following) != 0 {
			t.Errorf("following once forgotten %+v, %v", following, err)
		}
		if _, err := s.Session(ctx, "s_9"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a session none added: %v", err)
		}
		if err := s.AddSession(ctx, Session{ID: "s_2", ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1}); err != nil {
			t.Fatal(err)
		}
		list, err := s.Sessions(ctx)
		if err != nil || !slices.EqualFunc(list, []Session{{ID: "s_2"}, {ID: "s_1"}}, func(a, b Session) bool { return a.ID == b.ID }) {
			t.Errorf("sessions listed %+v, %v", list, err)
		}
	})
}

// TestTheAuditLogKeepsEachChangeNewestFirst checks that each change is kept
// with when it was made, and read back the newest first, as many as asked.
func TestTheAuditLogKeepsEachChangeNewestFirst(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		for _, e := range []AuditEntry{
			{Actor: "this computer", Action: "computer.add", Subject: "c_1", Detail: "Windows laptop"},
			{Actor: "this computer", Action: "workflow.save", Subject: "w_1", Detail: "Bank accounts, version 1"},
			{Actor: "the Console's token", Action: "run.start", Subject: "s_1", Detail: "Bank accounts v1 on Windows laptop"},
		} {
			if err := s.AddAudit(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.Audit(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Action != "run.start" || got[0].Actor != "the Console's token" || got[1].Subject != "w_1" ||
			got[0].At.IsZero() || got[0].ID <= got[1].ID {
			t.Errorf("the newest two: %+v", got)
		}
	})
}

// TestAComputersVaultIsKept checks that a computer's vault settings are
// kept and read back whole, and that a computer with none reads none.
func TestAComputersVaultIsKept(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		v := protocol.VaultSettings{Kind: "azure", Address: "https://finance.vault.azure.net", TenantID: "t-1", ClientID: "c-1", SignIn: "key"}
		for _, c := range []computers.Computer{{ID: "c_1", Name: "Finance AVD", Address: "http://10.0.0.5:8080", Vault: &v},
			{ID: "c_2", Name: "Payroll AVD", Address: "http://10.0.0.6:8080"}} {
			if err := s.PutComputer(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
		one, err := s.GetComputer(ctx, "c_1")
		if err != nil || one.Vault == nil || *one.Vault != v {
			t.Errorf("kept %+v, %v", one.Vault, err)
		}
		if two, err := s.GetComputer(ctx, "c_2"); err != nil || two.Vault != nil {
			t.Errorf("one with none: %+v, %v", two.Vault, err)
		}
	})
}

// TestAComputersCertificateAndPauseAreKept checks that a computer's pinned
// certificate and whether its triggers are paused are kept and read back.
func TestAComputersCertificateAndPauseAreKept(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		pin := strings.Repeat("ab", 32)
		if err := s.PutComputer(ctx, computers.Computer{ID: "c_1", Name: "Finance AVD", Address: "https://10.0.0.5:8443", CertSHA256: pin, Paused: true}); err != nil {
			t.Fatal(err)
		}
		if c, err := s.GetComputer(ctx, "c_1"); err != nil || c.CertSHA256 != pin || !c.Paused {
			t.Errorf("kept %+v, %v", c, err)
		}
	})
}

// TestTriggersAndTheirRecordsAreKept checks a trigger kept, read with its
// secrets and schedule, changed and listed, when it last fired never going
// back; its records added once each, a repeated id a duplicate unless its
// record ended not done, which queues it again, and the callback of its
// last play then leaves it so; the queued ones oldest first with their
// fields, a record taken by a session keeping none; the running ones
// across triggers; and a record's callback due until it is sent.
func TestTriggersAndTheirRecordsAreKept(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		fired := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
		tr := triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1", MoreComputerIDs: []string{"c_2", "c_3"}, CallbackURL: "https://hooks.example.com",
			Secret: "trs_one", CallbackSecret: "tcs_one", FiredAt: fired,
			Schedule: &triggers.Schedule{Days: []string{"mon"}, Times: []string{"09:00"}, Zone: "Asia/Kolkata"}}
		if err := s.SaveTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
		tr.Secret, tr.FiredAt = "trs_two", fired.Add(-time.Hour)
		if err := s.SaveTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
		got, err := s.Trigger(ctx, "trg_1")
		if err != nil || got.Secret != "trs_two" || got.CallbackSecret != "tcs_one" || got.Revoked || got.CreatedAt.IsZero() {
			t.Fatalf("read back %+v, %v", got, err)
		}
		if !slices.Equal(got.Computers(), []string{"c_1", "c_2", "c_3"}) {
			t.Errorf("its computers read back %q", got.Computers())
		}
		if got.Schedule == nil || !slices.Equal(got.Schedule.Times, []string{"09:00"}) || got.Schedule.Zone != "Asia/Kolkata" || !got.FiredAt.Equal(fired) {
			t.Errorf("its schedule read back %+v, fired %s; a fire saved earlier never goes back", got.Schedule, got.FiredAt)
		}
		if fresh, err := s.FireTrigger(ctx, "trg_1", fired, fired.Add(24*time.Hour)); err != nil || !fresh {
			t.Fatalf("its next time claimed: %v, %v", fresh, err)
		}
		if got, err := s.Trigger(ctx, "trg_1"); err != nil || !got.FiredAt.Equal(fired.Add(24*time.Hour)) || got.Secret != "trs_two" {
			t.Errorf("fired %s, %v; want the time claimed kept, and nothing else changed", got.FiredAt, err)
		}
		gone := triggers.Trigger{ID: "trg_gone", WorkflowID: "w_1", Name: "Old requests", ComputerID: "c_1", Secret: "trs_gone", CallbackSecret: "tcs_gone"}
		if err := s.SaveTrigger(ctx, gone); err != nil {
			t.Fatal(err)
		}
		if err := s.RevokeTrigger(ctx, "trg_gone"); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveTrigger(ctx, gone); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Trigger(ctx, "trg_gone"); err != nil || !got.Revoked {
			t.Errorf("a revoked trigger saved again unrevoked: %+v, %v; a revoke is for good", got, err)
		}
		if all, err := s.Triggers(ctx); err != nil || len(all) != 2 {
			t.Errorf("listed %+v, %v", all, err)
		}
		if _, err := s.Trigger(ctx, "trg_none"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a trigger that is not there: %v", err)
		}

		record := func(id, name string) triggers.Record {
			return triggers.Record{TriggerID: "trg_1", ID: id, Fields: map[string]string{"name": name}, Context: "form " + id, Status: "queued"}
		}
		fresh, err := s.AddRecords(ctx, "trg_1", []triggers.Record{record("r1", "Ada"), record("r2", "Grace")})
		if err != nil || !slices.Equal(fresh, []bool{true, true}) {
			t.Fatalf("added %v, %v", fresh, err)
		}
		fresh, err = s.AddRecords(ctx, "trg_1", []triggers.Record{record("r2", "Grace again"), record("r3", "Linus")})
		if err != nil || !slices.Equal(fresh, []bool{false, true}) {
			t.Fatalf("added again %v, %v", fresh, err)
		}
		queued, err := s.QueuedRecords(ctx, "trg_1", 10)
		if err != nil || len(queued) != 3 || queued[0].ID != "r1" || queued[1].Fields["name"] != "Grace" {
			t.Fatalf("queued %+v, %v", queued, err)
		}
		r := queued[0]
		r.Status, r.SessionID, r.Row, r.Fields = "running", "s_1", 1, nil
		if err := s.PutRecord(ctx, r); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r1"); err != nil || got.Status != "running" || got.SessionID != "s_1" || got.Row != 1 || got.Fields != nil || got.Context != "form r1" {
			t.Errorf("the record taken: %+v, %v", got, err)
		}
		if running, err := s.RunningRecords(ctx); err != nil || len(running) != 1 || running[0].ID != "r1" {
			t.Errorf("running %+v, %v", running, err)
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		r.Status, r.Message, r.CallbackDue = "done", "every step done", now
		if err := s.PutRecord(ctx, r); err != nil {
			t.Fatal(err)
		}
		if due, err := s.DueCallbacks(ctx, now.Add(time.Second), 10); err != nil || len(due) != 1 || due[0].ID != "r1" {
			t.Errorf("due %+v, %v", due, err)
		}
		r.Attempts, r.CallbackDue = 1, time.Time{}
		if err := s.PutRecord(ctx, r); err != nil {
			t.Fatal(err)
		}
		if due, err := s.DueCallbacks(ctx, now.Add(time.Hour), 10); err != nil || len(due) != 0 {
			t.Errorf("due once sent %+v, %v", due, err)
		}
		if list, err := s.Records(ctx, "trg_1", 2); err != nil || len(list) != 2 || list[0].ID != "r3" || list[0].Fields != nil {
			t.Errorf("records %+v, %v; want the newest two first, without their fields", list, err)
		}

		// A record that ended done stays a duplicate; one that ended not
		// done is queued again, at the end, with the fields sent again.
		queued, _ = s.QueuedRecords(ctx, "trg_1", 10)
		r2 := queued[0]
		r2.Status, r2.Message, r2.SessionID, r2.Row, r2.Fields, r2.Attempts, r2.CallbackDue = "failed", "no bank", "s_1", 2, nil, 3, now
		if err := s.PutRecord(ctx, r2); err != nil {
			t.Fatal(err)
		}
		fresh, err = s.AddRecords(ctx, "trg_1", []triggers.Record{record("r1", "Ada again"), record("r2", "Grace, corrected")})
		if err != nil || !slices.Equal(fresh, []bool{false, true}) {
			t.Fatalf("sent again %v, %v", fresh, err)
		}
		queued, err = s.QueuedRecords(ctx, "trg_1", 10)
		if err != nil || len(queued) != 2 || queued[0].ID != "r3" || queued[1].ID != "r2" || queued[1].Fields["name"] != "Grace, corrected" {
			t.Fatalf("queued after r2 was sent again %+v, %v", queued, err)
		}
		if got := queued[1]; got.Message != "" || got.SessionID != "" || got.Row != 0 || got.Attempts != 0 || !got.CallbackDue.IsZero() {
			t.Errorf("r2 queued again keeps its last play: %+v", got)
		}

		// The callback of r2's last play, sent meanwhile, leaves it queued,
		// and leaves it as it is once its new play has failed too.
		r2.Attempts, r2.CallbackError, r2.CallbackDue = 4, "not heard", now.Add(time.Minute)
		if err := s.PutCallback(ctx, r2); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r2"); err != nil || got.Status != "queued" || got.Attempts != 0 || got.CallbackError != "" {
			t.Errorf("r2 after its last play's callback: %+v, %v", got, err)
		}
		again := queued[1]
		again.Status, again.Message, again.CallbackDue = "failed", "no bank again", now
		if err := s.PutRecord(ctx, again); err != nil {
			t.Fatal(err)
		}
		if err := s.PutCallback(ctx, r2); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r2"); err != nil || got.Attempts != 0 || !got.CallbackDue.Equal(now) {
			t.Errorf("r2's new play after its last play's callback: %+v, %v", got, err)
		}
		r3 := queued[0]
		r3.Status = "done"
		if err := s.PutRecord(ctx, r3); err != nil {
			t.Fatal(err)
		}
		r3.Attempts, r3.CallbackError, r3.CallbackDue = 1, "not heard", now.Add(time.Minute)
		if err := s.PutCallback(ctx, r3); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r3"); err != nil || got.Attempts != 1 || got.CallbackError != "not heard" || !got.CallbackDue.Equal(now.Add(time.Minute)) {
			t.Errorf("r3 after its callback: %+v, %v", got, err)
		}
	})
}

// TestBothStoresRefuseAndOrderAlike checks where the two adapters once
// differed: an event of a session the store does not have is not found; a
// version below 1 is refused as such, not as one saved first; workflows and
// agents of one name, in any capitals, are listed by id; a name taken is
// named as it was asked for; and a record kept again keeps its caller's
// context.
func TestBothStoresRefuseAndOrderAlike(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		if err := s.AddEvent(ctx, "s_none", Event{ID: 1, Kind: "session_started", Raw: []byte(`{"id":1}`)}); !errors.Is(err, ErrNotFound) {
			t.Errorf("an event of a session the store does not have: %v", err)
		}
		_, err := s.SaveWorkflow(ctx, WorkflowVersion{WorkflowID: "w_0", Version: 0, Name: "Zero", File: "name: Zero\n"})
		if err == nil || errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "versions start at 1") {
			t.Errorf("version 0 saved: %v", err)
		}
		for _, id := range []string{"w_d", "w_b", "w_a", "w_c"} {
			if _, err := s.SaveWorkflow(ctx, WorkflowVersion{WorkflowID: id, Version: 1, Name: map[bool]string{true: "payroll", false: "Payroll"}[id < "w_c"], File: "name: Payroll\n"}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveAgent(ctx, AgentVersion{AgentID: "a" + id[1:], Version: 1, Name: "Operator", Files: map[string]string{}}); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.Workflows(ctx)
		if err != nil || !slices.EqualFunc(list, []WorkflowVersion{{WorkflowID: "w_a"}, {WorkflowID: "w_b"}, {WorkflowID: "w_c"}, {WorkflowID: "w_d"}},
			func(a, b WorkflowVersion) bool { return a.WorkflowID == b.WorkflowID }) {
			t.Errorf("workflows of one name listed %+v, %v; want by id", list, err)
		}
		agents, err := s.Agents(ctx)
		if err != nil || !slices.EqualFunc(agents, []AgentVersion{{AgentID: "a_a"}, {AgentID: "a_b"}, {AgentID: "a_c"}, {AgentID: "a_d"}},
			func(a, b AgentVersion) bool { return a.AgentID == b.AgentID }) {
			t.Errorf("agents of one name listed %+v, %v; want by id", agents, err)
		}
		if err := s.PutComputer(ctx, computers.Computer{ID: "c_1", Name: "Finance AVD", Address: "http://10.0.0.5:8080"}); err != nil {
			t.Fatal(err)
		}
		err = s.PutComputer(ctx, computers.Computer{ID: "c_2", Name: "FINANCE avd", Address: "http://10.0.0.6:8080"})
		if !errors.Is(err, computers.ErrNameTaken) || !strings.Contains(err.Error(), `"FINANCE avd"`) {
			t.Errorf("a name taken: %v; want the name asked for", err)
		}
		if err := s.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_a", Name: "Bank requests", ComputerID: "c_1", Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"name": "Ada"}, Context: "form 1", Status: triggers.Queued}}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: "r1", Status: triggers.Running, SessionID: "s_1", Row: 1}); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r1"); err != nil || got.Context != "form 1" || got.Status != triggers.Running {
			t.Errorf("a record kept again: %+v, %v; want its context kept", got, err)
		}
	})
}

// TestDueCallbacksAreTakenPerTrigger checks that the callbacks due are
// taken up to the limit for each trigger, the longest due first, so one
// trigger's many due, its caller down, never hide another's.
func TestDueCallbacksAreTakenPerTrigger(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Millisecond)
		due := map[string]time.Duration{"a1": -4 * time.Minute, "a2": -3 * time.Minute, "a3": -2 * time.Minute, "b1": -time.Minute}
		for _, id := range []string{"trg_a", "trg_b"} {
			if err := s.SaveTrigger(ctx, triggers.Trigger{ID: id, WorkflowID: "w_1", Name: id, ComputerID: "c_1", Secret: "trs_" + id, CallbackSecret: "tcs_" + id}); err != nil {
				t.Fatal(err)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(due)) {
			trigger := "trg_" + id[:1]
			if _, err := s.AddRecords(ctx, trigger, []triggers.Record{{ID: id, Fields: map[string]string{"name": id}, Status: triggers.Queued}}); err != nil {
				t.Fatal(err)
			}
			if err := s.PutRecord(ctx, triggers.Record{TriggerID: trigger, ID: id, Status: triggers.Done, CallbackDue: now.Add(due[id])}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.DueCallbacks(ctx, now, 2)
		if err != nil || !slices.EqualFunc(got, []triggers.Record{{ID: "a1"}, {ID: "a2"}, {ID: "b1"}}, func(a, b triggers.Record) bool { return a.ID == b.ID }) {
			t.Errorf("due %+v, %v; want a1, a2 of trg_a and b1 of trg_b", got, err)
		}
	})
}

// TestARecordIsKeptOnlyWhileItsStatusIsAsRead checks that a record kept on
// the status it was read with is kept while it still has it, and is left as
// it is, and said not kept, once another change came first: a record a
// session took is not then failed by a revoke, nor one a revoke failed
// then taken.
func TestARecordIsKeptOnlyWhileItsStatusIsAsRead(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		if err := s.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1", Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"name": "Ada"}, Status: triggers.Queued}}); err != nil {
			t.Fatal(err)
		}
		queued, err := s.QueuedRecords(ctx, "trg_1", 10)
		if err != nil || len(queued) != 1 {
			t.Fatalf("queued %+v, %v", queued, err)
		}
		taken := queued[0]
		taken.Status, taken.SessionID, taken.Row = triggers.Running, "s_1", 1
		if kept, err := s.PutRecordIf(ctx, taken, triggers.Queued); err != nil || !kept {
			t.Fatalf("taken by a session: %v, %v", kept, err)
		}
		failed := queued[0]
		failed.Status, failed.Message, failed.Fields = triggers.Failed, "the trigger was revoked before it played", nil
		if kept, err := s.PutRecordIf(ctx, failed, triggers.Queued); err != nil || kept {
			t.Errorf("failed after a session took it: %v, %v; want it left", kept, err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r1"); err != nil || got.Status != triggers.Running || got.SessionID != "s_1" || got.Fields["name"] != "Ada" {
			t.Errorf("the record: %+v, %v; want it running in s_1 with its fields", got, err)
		}
	})
}

// TestTheNewestSessionsAreReadWithoutTheirRows checks that the newest
// sessions, of every workflow or of one, are read the newest first, as
// many as asked, each with its rows counted but not read; and that a
// session read alone counts its rows too.
func TestTheNewestSessionsAreReadWithoutTheirRows(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		for i, w := range []string{"w_1", "w_2", "w_1", "w_1"} {
			ses := Session{ID: fmt.Sprintf("s_%d", i+1), ComputerID: "c_1", WorkflowID: w, WorkflowVersion: 1,
				Rows: slices.Repeat([]map[string]string{{"bank": "Harbor Savings Bank"}}, i+1)}
			if err := s.AddSession(ctx, ses); err != nil {
				t.Fatal(err)
			}
		}
		ids := func(list []Session) []string {
			var out []string
			for _, s := range list {
				out = append(out, s.ID)
			}
			return out
		}
		newest, err := s.NewestSessions(ctx, "", false, 2)
		if err != nil || !slices.Equal(ids(newest), []string{"s_4", "s_3"}) {
			t.Fatalf("the newest two: %v, %v", ids(newest), err)
		}
		if got := newest[0]; got.Rows != nil || got.RowCount != 4 || got.WorkflowID != "w_1" {
			t.Errorf("the newest read %+v; want its four rows counted, not read", got)
		}
		if of, err := s.NewestSessions(ctx, "w_1", false, 10); err != nil || !slices.Equal(ids(of), []string{"s_4", "s_3", "s_1"}) {
			t.Errorf("workflow w_1's: %v, %v", ids(of), err)
		}
		if one, err := s.Session(ctx, "s_2"); err != nil || one.RowCount != 2 || len(one.Rows) != 2 {
			t.Errorf("one session read: %+v, %v", one, err)
		}
	})
}

// TestTheEventsOfKindOfManySessionsAreReadAtOnce checks that the events of
// some kinds of several sessions are read in one go, each session's in
// order, a session with none of them, or none at all, left out.
func TestTheEventsOfKindOfManySessionsAreReadAtOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		for _, id := range []string{"s_1", "s_2", "s_3"} {
			if err := s.AddSession(ctx, Session{ID: id, ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1}); err != nil {
				t.Fatal(err)
			}
		}
		for _, e := range []struct {
			session string
			Event
		}{{"s_1", Event{2, "row_done", []byte(`{"id":2}`)}}, {"s_1", Event{1, "usage", []byte(`{"id":1}`)}}, {"s_1", Event{3, "step_started", []byte(`{"id":3}`)}},
			{"s_2", Event{1, "step_started", []byte(`{"id":1}`)}}, {"s_3", Event{1, "row_done", []byte(`{"id":1}`)}}} {
			if err := s.AddEvent(ctx, e.session, e.Event); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.EventsOfKindIn(ctx, []string{"s_1", "s_2", "s_9"}, "row_done", "usage")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || len(got["s_1"]) != 2 || got["s_1"][0].ID != 1 || got["s_1"][1].Kind != "row_done" || string(got["s_1"][1].Raw) != `{"id":2}` {
			t.Errorf("read %+v; want s_1's usage then row_done alone", got)
		}
	})
}

// TestATrialIsKeptApartFromTheRuns checks that a session that tries a
// recording's draft says which recording; that the newest sessions leave
// trials out unless they are asked for; and that a recording's trials are
// read on their own, the newest first, their rows counted, not read.
func TestATrialIsKeptApartFromTheRuns(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		for _, ses := range []Session{
			{ID: "s_1", ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1},
			{ID: "s_2", ComputerID: "c_1", WorkflowVersion: 3, TrialOf: "rec_1", Rows: []map[string]string{{"bank": "Harbor Savings Bank"}}},
			{ID: "s_3", ComputerID: "c_1", WorkflowVersion: 4, TrialOf: "rec_1"},
			{ID: "s_4", ComputerID: "c_1", WorkflowVersion: 1, TrialOf: "rec_2"},
		} {
			if err := s.AddSession(ctx, ses); err != nil {
				t.Fatal(err)
			}
		}
		ids := func(list []Session) []string {
			var out []string
			for _, s := range list {
				out = append(out, s.ID)
			}
			return out
		}
		if one, err := s.Session(ctx, "s_2"); err != nil || one.TrialOf != "rec_1" || one.WorkflowVersion != 3 {
			t.Errorf("the trial read: %+v, %v", one, err)
		}
		if runs, err := s.NewestSessions(ctx, "", false, 10); err != nil || !slices.Equal(ids(runs), []string{"s_1"}) {
			t.Errorf("the newest sessions: %v, %v; want the run alone", ids(runs), err)
		}
		if all, err := s.NewestSessions(ctx, "", true, 10); err != nil || !slices.Equal(ids(all), []string{"s_4", "s_3", "s_2", "s_1"}) {
			t.Errorf("the newest with trials: %v, %v", ids(all), err)
		}
		trials, err := s.Trials(ctx, "rec_1", 10)
		if err != nil || !slices.Equal(ids(trials), []string{"s_3", "s_2"}) || trials[1].Rows != nil || trials[1].RowCount != 1 {
			t.Errorf("recording rec_1's trials: %+v, %v", trials, err)
		}
		if newest, err := s.Trials(ctx, "rec_1", 1); err != nil || !slices.Equal(ids(newest), []string{"s_3"}) {
			t.Errorf("its newest trial: %v, %v", ids(newest), err)
		}
	})
}

// TestAChatsPermissionModeIsKept checks that a chat is kept with its
// permission mode, read back alone and among the newest, and that a
// workflow's session has none.
func TestAChatsPermissionModeIsKept(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		for _, ses := range []Session{
			{ID: "s_1", ComputerID: "c_1", WorkflowID: "w_1", WorkflowVersion: 1},
			{ID: "s_2", ComputerID: "c_1", AgentID: "a_1", AgentVersion: 1, PermissionMode: "auto"},
		} {
			if err := s.AddSession(ctx, ses); err != nil {
				t.Fatal(err)
			}
		}
		if one, err := s.Session(ctx, "s_2"); err != nil || one.PermissionMode != "auto" {
			t.Errorf("the chat read: %+v, %v", one, err)
		}
		newest, err := s.NewestSessions(ctx, "", false, 10)
		if err != nil || len(newest) != 2 || newest[0].PermissionMode != "auto" || newest[1].PermissionMode != "" {
			t.Errorf("the newest sessions: %+v, %v", newest, err)
		}
	})
}

// TestRecordingsAreKept checks that a recording is kept with its state,
// read back whole, changed in place; that the list gives the newest first
// without their states, up to its limit; that those still recording are
// read with their states; that a recording's trials are counted with the
// newest, for many recordings in one read; and that a recording removed is
// gone, its trials kept.
func TestRecordingsAreKept(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		at := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
		for i, r := range []Recording{
			{ID: "rec_1", ComputerID: "c_1", Name: "Bank accounts", StartedAt: at, StoppedAt: at.Add(time.Minute), Steps: 4, DraftVersion: 2, SavedAs: "w_1", State: []byte(`{"actions":[1]}`)},
			{ID: "rec_2", ComputerID: "c_1", Name: "Payroll", StartedAt: at.Add(time.Hour), Steps: 1, State: []byte(`{"actions":[]}`)},
			{ID: "rec_3", ComputerID: "c_2", Name: "Vendors", StartedAt: at.Add(2 * time.Hour), StoppedAt: at.Add(3 * time.Hour), Steps: 7, DraftVersion: 1, State: []byte(`{}`)},
		} {
			if err := s.PutRecording(ctx, r); err != nil {
				t.Fatalf("put %d: %v", i, err)
			}
		}
		one, err := s.Recording(ctx, "rec_1")
		if err != nil || one.Name != "Bank accounts" || !one.StartedAt.Equal(at) || !one.StoppedAt.Equal(at.Add(time.Minute)) ||
			one.Steps != 4 || one.DraftVersion != 2 || one.SavedAs != "w_1" || string(one.State) != `{"actions": [1]}` && string(one.State) != `{"actions":[1]}` {
			t.Errorf("rec_1 read: %+v, %v", one, err)
		}
		one.Steps, one.State = 5, []byte(`{"actions":[1,2]}`)
		if err := s.PutRecording(ctx, one); err != nil {
			t.Fatal(err)
		}
		if again, _ := s.Recording(ctx, "rec_1"); again.Steps != 5 || !strings.Contains(string(again.State), "2") {
			t.Errorf("rec_1 changed: %+v", again)
		}
		list, err := s.Recordings(ctx, 2)
		if err != nil || len(list) != 2 || list[0].ID != "rec_3" || list[1].ID != "rec_2" || list[0].State != nil || list[0].Steps != 7 || !list[1].StoppedAt.IsZero() {
			t.Errorf("the newest two: %+v, %v", list, err)
		}
		still, err := s.StillRecording(ctx)
		if err != nil || len(still) != 1 || still[0].ID != "rec_2" || string(still[0].State) == "" {
			t.Errorf("those still recording: %+v, %v", still, err)
		}
		for _, ses := range []Session{
			{ID: "s_1", ComputerID: "c_1", WorkflowVersion: 1, TrialOf: "rec_1"},
			{ID: "s_2", ComputerID: "c_1", WorkflowVersion: 2, TrialOf: "rec_1"},
			{ID: "s_3", ComputerID: "c_2", WorkflowVersion: 1, TrialOf: "rec_3"},
		} {
			if err := s.AddSession(ctx, ses); err != nil {
				t.Fatal(err)
			}
		}
		heads, err := s.TrialHeads(ctx, []string{"rec_1", "rec_2", "rec_3"})
		if err != nil || len(heads) != 2 || heads["rec_1"].Count != 2 || heads["rec_1"].Newest.ID != "s_2" || heads["rec_3"].Count != 1 {
			t.Errorf("the trials counted: %+v, %v", heads, err)
		}
		if err := s.DeleteRecording(ctx, "rec_1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Recording(ctx, "rec_1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("rec_1 once removed: %v", err)
		}
		if err := s.DeleteRecording(ctx, "rec_1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("rec_1 removed twice: %v", err)
		}
		if trials, _ := s.Trials(ctx, "rec_1", 10); len(trials) != 2 {
			t.Errorf("the trials of a recording removed: %+v", trials)
		}
	})
}

// TestATriggersTimeIsClaimedOnce checks that a trigger's time is claimed by
// moving when it last fired from the time read to the new one, only while
// it is still the time read: one claim of a time is taken, a second of the
// same refused, and a claim given back moves it back.
func TestATriggersTimeIsClaimedOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		for _, fired := range []time.Time{{}, time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)} {
			id := "trg_" + fmt.Sprint(fired.Unix())
			if err := s.SaveTrigger(ctx, triggers.Trigger{ID: id, WorkflowID: "w_1", Name: id, ComputerID: "c_1", Secret: "trs_1", CallbackSecret: "tcs_1", FiredAt: fired}); err != nil {
				t.Fatal(err)
			}
			due := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
			if claimed, err := s.FireTrigger(ctx, id, fired, due); err != nil || !claimed {
				t.Fatalf("fired %s: a time claimed first: %v, %v", fired, claimed, err)
			}
			if claimed, err := s.FireTrigger(ctx, id, fired, due); err != nil || claimed {
				t.Errorf("fired %s: the same time claimed again: %v, %v", fired, claimed, err)
			}
			if back, err := s.FireTrigger(ctx, id, due, fired); err != nil || !back {
				t.Errorf("fired %s: the claim given back: %v, %v", fired, back, err)
			}
			if got, err := s.Trigger(ctx, id); err != nil || !got.FiredAt.Equal(fired) {
				t.Errorf("fired %s: after the claim was given back, fired %s, %v", fired, got.FiredAt, err)
			}
		}
	})
}

// TestATriggersChangesEachKeepOnlyTheirOwn checks that a rotate, a change
// of computers and a revoke each change only what is theirs, so one made
// from a trigger read before another never undoes it.
func TestATriggersChangesEachKeepOnlyTheirOwn(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		if err := s.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1", Secret: "trs_one", CallbackSecret: "tcs_one"}); err != nil {
			t.Fatal(err)
		}
		if err := s.RotateTrigger(ctx, "trg_1", "trs_two", "tcs_two"); err != nil {
			t.Fatal(err)
		}
		if err := s.MoveTrigger(ctx, "trg_1", "c_2", []string{"c_3"}); err != nil {
			t.Fatal(err)
		}
		if err := s.RevokeTrigger(ctx, "trg_1"); err != nil {
			t.Fatal(err)
		}
		got, err := s.Trigger(ctx, "trg_1")
		if err != nil || got.Secret != "trs_two" || got.CallbackSecret != "tcs_two" || !slices.Equal(got.Computers(), []string{"c_2", "c_3"}) || !got.Revoked {
			t.Errorf("after a rotate, a move and a revoke: %+v, %v; want each kept", got, err)
		}
		for name, err := range map[string]error{"rotate": s.RotateTrigger(ctx, "trg_none", "a", "b"), "move": s.MoveTrigger(ctx, "trg_none", "c_1", nil),
			"revoke": s.RevokeTrigger(ctx, "trg_none")} {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("a %s of a trigger that is not there: %v", name, err)
			}
		}
	})
}

// TestARevokedTriggerKeepsNoRecord checks that a revoked trigger's call
// keeps no record, said so, however it raced the revoke.
func TestARevokedTriggerKeepsNoRecord(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		if err := s.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1", Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
			t.Fatal(err)
		}
		if err := s.RevokeTrigger(ctx, "trg_1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"name": "Ada"}, Status: triggers.Queued}}); !errors.Is(err, triggers.ErrRevoked) {
			t.Errorf("records of a revoked trigger: %v", err)
		}
		if _, err := s.TriggerRecord(ctx, "trg_1", "r1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a revoked trigger kept a record: %v", err)
		}
	})
}

// TestARecordIsReceivedWhenItsCallSays checks that a record is received at
// the time its call gives, on the Console's own clock, as the schedule it
// waits for is; and that one sent again still comes after its last play.
func TestARecordIsReceivedWhenItsCallSays(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		if err := s.SaveTrigger(ctx, triggers.Trigger{ID: "trg_1", WorkflowID: "w_1", Name: "Bank requests", ComputerID: "c_1", Secret: "trs_1", CallbackSecret: "tcs_1"}); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 11, 23, 8, 59, 0, 0, time.UTC)
		if _, err := s.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"name": "Ada"}, Status: triggers.Queued, ReceivedAt: at}}); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r1"); err != nil || !got.ReceivedAt.Equal(at) {
			t.Fatalf("received %s, %v; want %s", got.ReceivedAt, err, at)
		}
		if err := s.PutRecord(ctx, triggers.Record{TriggerID: "trg_1", ID: "r1", Status: triggers.Failed}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRecords(ctx, "trg_1", []triggers.Record{{ID: "r1", Fields: map[string]string{"name": "Ada"}, Status: triggers.Queued, ReceivedAt: at.Add(-time.Hour)}}); err != nil {
			t.Fatal(err)
		}
		if got, err := s.TriggerRecord(ctx, "trg_1", "r1"); err != nil || !got.ReceivedAt.After(at) {
			t.Errorf("sent again by a clock behind: received %s, %v; want after its last play's %s", got.ReceivedAt, err, at)
		}
	})
}

// TestARecordingKeepsTheChatItCameFrom checks that a recording made from
// a chat keeps the chat's session, read back alone and in the list, which
// reads no state; and that a recording a person made names none.
func TestARecordingKeepsTheChatItCameFrom(t *testing.T) {
	eachStore(t, func(t *testing.T, s keeper) {
		ctx := context.Background()
		at := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
		for _, r := range []Recording{
			{ID: "rec_1", ComputerID: "c_1", Name: "Pay a supplier", StartedAt: at, StoppedAt: at, FromSession: "s_chat", State: []byte(`{}`)},
			{ID: "rec_2", ComputerID: "c_1", Name: "Payroll", StartedAt: at.Add(time.Hour), StoppedAt: at.Add(time.Hour), State: []byte(`{}`)},
		} {
			if err := s.PutRecording(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if one, err := s.Recording(ctx, "rec_1"); err != nil || one.FromSession != "s_chat" {
			t.Errorf("rec_1 read: %+v, %v", one, err)
		}
		list, err := s.Recordings(ctx, 10)
		if err != nil || len(list) != 2 || list[0].FromSession != "" || list[1].FromSession != "s_chat" {
			t.Errorf("the list: %+v, %v", list, err)
		}
	})
}
