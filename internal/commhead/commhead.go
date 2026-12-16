// Comm Head's server: listening for the Console, running the driver, and
// shutting both down.

// Package commhead is Comm Head, the program on each computer that the
// Console talks to over HTTP. It answers the Console's health check, and
// starts the desktop driver, keeps it running and passes it tool calls
// (Driver).
package commhead

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/open-gitagent/openskydive/internal/sessions"
	"github.com/open-gitagent/openskydive/internal/vault"
)

// Config is how Comm Head runs.
type Config struct {
	// Addr is the address to listen on, such as "127.0.0.1:8080".
	Addr string
	// Token is the access token every route asks for; "" for none.
	Token string
	// DriverCommand starts the desktop driver.
	DriverCommand []string
	// SessionsDir is the folder that keeps each session's events.
	SessionsDir string
	// Build is Comm Head's version.
	Build string
	// Vault is the kind of vault the computer reads its secrets from:
	// "azure", "aws", "env", "local", or "" for none.
	Vault string
	// VaultKeys is the file the local vault reads its secrets from.
	VaultKeys string
	// Azure is how Comm Head reaches its vault in Azure Key Vault.
	Azure vault.AzureSettings
	// AWS is how Comm Head reaches its vault in AWS Secrets Manager.
	AWS vault.AWSSettings
	// GitagentCommand starts gitagent, the session's agent; empty when it
	// is not installed, and no step goes to an agent.
	GitagentCommand []string
	// ModelURLs holds, by connector, the address of a model service that
	// is not at its usual place, as gitagent asks it: with the version
	// after it, such as "https://models.example/v1".
	ModelURLs map[string]string
	// VaultFile keeps the vault settings the Console last set, which win
	// over Vault, Azure and AWS at the next start; "" keeps none.
	VaultFile string
	// SettingsFile keeps the computer's settings the Console last set, for
	// the next start; "" keeps none.
	SettingsFile string
	// CertFile and KeyFile keep Comm Head's certificate and its key, made
	// at the first start (Fingerprint).
	CertFile, KeyFile string
}

// Serve listens on cfg.Addr, starts the driver and answers the Console
// over HTTPS, with its own certificate, until ctx ends. It then stops
// taking requests, ends those under way within 5 seconds, ends the session
// running, failed, and stops the driver. A vault it cannot use, or a
// certificate, stops it before it starts anything.
//
// The certificate is made at the first start and signed by Comm Head
// itself: the Console knows it by its fingerprint, which Serve logs, so
// no one between them reads the access token or a session.
func Serve(ctx context.Context, cfg Config, lg *log.Logger) error {
	v, err := loadVault(cfg)
	switch {
	case errors.Is(err, errVaultFile):
		// The Console can send settings again only to a Comm Head that runs.
		lg.Printf("%v; starting with no vault until the Console sends one", err)
	case err != nil:
		return err
	}
	cert, fingerprint, err := certificate(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	d := StartDriver(cfg.DriverCommand, cfg.Build, lg)
	defer d.Stop()
	settings, err := loadSettings(cfg.SettingsFile)
	if err != nil {
		lg.Printf("%v; starting with screenshots off until the Console sends the settings again", err)
	}
	d.setSettings(settings)
	hv := holdVault(v)
	c, err := sessions.Open(cfg.SessionsDir, play(d, hv, d.Pictures, agentSetup{sinceInput: sinceInput, command: cfg.GitagentCommand, addresses: cfg.ModelURLs, tools: d.Tools, idle: chatIdle, lg: lg}), lg)
	if err != nil {
		return fmt.Errorf("open the sessions in %s: %w", cfg.SessionsDir, err)
	}
	defer c.Close()
	// A person at the computer starts and stops speaking to the chat's
	// agent with the talk key, whichever program is in front.
	go watchTalkKey(ctx, talkKey, func(start bool) { c.TalkKey(start) })
	// An event stream waits for its session's next event, which may never
	// come: every request's context ends as the server shuts down, so no
	// stream holds the shutdown up. The Console reads the rest on its
	// next connection.
	requests, endRequests := context.WithCancel(context.Background())
	defer endRequests()
	srv := &http.Server{Handler: routes(d, c, hv, cfg), ReadHeaderTimeout: 10 * time.Second, ErrorLog: lg,
		BaseContext: func(net.Listener) context.Context { return requests },
		TLSConfig:   &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	served := make(chan error, 1)
	go func() { served <- srv.ServeTLS(ln, "", "") }()
	lg.Printf("Comm Head %s is listening on https://%s, its certificate's fingerprint %s", cfg.Build, ln.Addr(), fingerprint)
	select {
	case err := <-served:
		return fmt.Errorf("serve on %s: %w", cfg.Addr, err)
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	endRequests()
	if err := srv.Shutdown(shut); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}
