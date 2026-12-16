// Tests for Serve: Comm Head refusing a vault it cannot use, and shutting
// down while a Console reads the events of a session that is still
// running.

package commhead

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
	"github.com/open-gitagent/openskydive/internal/vault"
)

// logLines is a writer that hands each line logged to a channel, dropping
// it when nobody reads.
type logLines chan string

// Write hands the line to the channel.
func (l logLines) Write(b []byte) (int, error) {
	select {
	case l <- string(b):
	default:
	}
	return len(b), nil
}

// serving starts Serve with cfg, its address, sessions folder, driver and
// certificate filled in, and returns where it listens, the fingerprint it
// logged, a client that trusts that certificate alone, as the Console
// does, the cancel that stops it, and what Serve returned.
func serving(t *testing.T, cfg Config) (addr string, fingerprint string, client *http.Client, stop context.CancelFunc, served chan error) {
	t.Helper()
	cfg.Addr, cfg.Build = "127.0.0.1:0", "test"
	if cfg.SessionsDir == "" {
		cfg.SessionsDir = t.TempDir()
	}
	cfg.DriverCommand = []string{os.Args[0], "pretend-driver", "answer", filepath.Join(t.TempDir(), "record")}
	cfg.CertFile, cfg.KeyFile = certFiles(t)
	logged := make(logLines, 64)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	served = make(chan error, 1)
	go func() { served <- Serve(ctx, cfg, log.New(logged, "", 0)) }()
	for addr == "" {
		select {
		case line := <-logged:
			if _, after, ok := strings.Cut(line, "is listening on https://"); ok {
				addr, fingerprint, _ = strings.Cut(strings.TrimSpace(after), ", its certificate's fingerprint ")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Comm Head never said where it listens")
		}
	}
	return addr, fingerprint, pinnedClient(fingerprint), stop, served
}

// pinnedClient is an HTTPS client that takes the server's certificate only
// when its fingerprint is fingerprint, as the Console checks Comm Head's.
func pinnedClient(fingerprint string) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, // the fingerprint is checked instead
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if sum := sha256.Sum256(raw[0]); hex.EncodeToString(sum[:]) != fingerprint {
				return errors.New("not the certificate pinned")
			}
			return nil
		}}}}
}

// TestCommHeadServesHTTPSWithItsOwnCertificate checks that Comm Head
// answers over HTTPS with the certificate whose fingerprint it logs, the
// one Fingerprint gives, and not over plain HTTP.
func TestCommHeadServesHTTPSWithItsOwnCertificate(t *testing.T) {
	cfg := Config{}
	addr, fingerprint, client, _, _ := serving(t, cfg)
	res, err := client.Get("https://" + addr + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("health over HTTPS: %s", res.Status)
	}
	if _, err := pinnedClient(strings.Repeat("0", 64)).Get("https://" + addr + "/v1/health"); err == nil {
		t.Error("a client pinning another fingerprint was answered")
	}
	if res, err := http.Get("http://" + addr + "/v1/health"); err == nil {
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			t.Error("health was answered over plain HTTP")
		}
	}
	if len(fingerprint) != 64 {
		t.Errorf("the fingerprint logged: %q", fingerprint)
	}
}

// TestShuttingDownEndsTheEventStreamsAndTheSession checks that Comm Head
// shuts down at once though a Console still reads the events of a running
// session, and that the session ends failed, saying Comm Head stopped, as
// one cut short by a crash does.
func TestShuttingDownEndsTheEventStreamsAndTheSession(t *testing.T) {
	dir := t.TempDir()
	addr, _, client, cancel, served := serving(t, Config{SessionsDir: dir})

	// The pretend driver never answers find_windows, so the session's
	// first step waits on it until Comm Head stops.
	s := protocol.Session{Version: protocol.Version, ID: "s1", Agent: protocol.Agent{Model: "openai:gpt-5.5"},
		Workflow: &protocol.Workflow{ID: "wf_form", Version: 1, File: "name: new-form\nsystem: " + runtime.GOOS +
			"\nsteps:\n  - id: open\n    action: Open a new form.\n    click: {window: Form, role: button, name: New}\n"}}
	body, _ := json.Marshal(s)
	res, err := client.Post("https://"+addr+"/v1/sessions", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	// Read to its end, the connection goes back for the stream to use: a
	// spare one the client opened and never sent on would hold the
	// shutdown up for 5 seconds, as net/http waits that long for its
	// first request.
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("take the session: %s", res.Status)
	}
	stream, err := client.Get("https://" + addr + "/v1/sessions/s1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if _, err := bufio.NewReader(stream.Body).ReadString('\n'); err != nil {
		t.Fatalf("read the stream: %v", err)
	}

	start := time.Now()
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("shut down: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Comm Head never shut down")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("shutting down took %s with a stream open", took)
	}

	c, err := sessions.Open(dir, nil, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	l, _ := c.Log("s1")
	events, _, _ := l.After(0)
	if last := events[len(events)-1]; last.Outcome != protocol.OutcomeFailed || last.Text != "Comm Head stopped while the session ran" {
		t.Errorf("the session ended %+v", last)
	}
}

// TestServeRefusesAVaultItCannotUse checks that Comm Head does not start
// with a kind of vault it does not know, or with settings its vault
// cannot work with, and says which.
func TestServeRefusesAVaultItCannotUse(t *testing.T) {
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{Vault: "keychain"}, `vault "keychain": Comm Head knows azure, aws, env and local (COMMHEAD_VAULT)`},
		{Config{Vault: "azure", Azure: vault.AzureSettings{Address: "https://acme.example.com"}}, "the vault's address"},
		{Config{Vault: "aws", AWS: vault.AWSSettings{Region: "Europe"}}, "the AWS region"},
	} {
		c.cfg.Addr, c.cfg.SessionsDir = "127.0.0.1:0", t.TempDir()
		c.cfg.DriverCommand = []string{os.Args[0], "pretend-driver", "answer", filepath.Join(t.TempDir(), "record")}
		err := Serve(context.Background(), c.cfg, log.New(io.Discard, "", 0))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want an error saying %s", c.cfg, err, c.want)
		}
	}
}
