// Comm Head's program: it runs on each computer, answers the Console, and
// starts the desktop driver beside it.

// Command commhead runs Comm Head:
//
//	commhead serve        answer the Console over HTTPS and run the desktop driver, until Ctrl+C
//	commhead fingerprint  print the fingerprint of the certificate it serves with, made if there is none
//	commhead version      print the version this build was stamped with
//
// Its settings come from the environment: COMMHEAD_ADDR, the address to
// listen on (127.0.0.1:8080 when not set); COMMHEAD_TOKEN, the access
// token, at least 32 characters, without which it does not start; and
// COMMHEAD_SESSIONS, the folder that keeps each session's events (the
// user's cache folder's commhead/sessions when not set); and the vault's:
// COMMHEAD_VAULT (azure, aws, env, local, or not set for none); for
// local, COMMHEAD_VAULT_KEYS, the file of keys the Console on this
// computer writes; for Azure,
// COMMHEAD_VAULT_URL and COMMHEAD_AZURE_CLIENT_ID, with
// COMMHEAD_AZURE_TENANT_ID and COMMHEAD_AZURE_CLIENT_SECRET outside Azure;
// for AWS, COMMHEAD_AWS_REGION, with COMMHEAD_AWS_ACCESS_KEY_ID and
// COMMHEAD_AWS_SECRET_ACCESS_KEY outside EC2; and, for a model service
// that is not at its usual place, its address with its version after it:
// COMMHEAD_OPENAI_URL (ending /v1) and COMMHEAD_LYZR_URL (ending /v4, the
// service's own when not set). env is the
// development vault, taken only on an address of this computer alone
// (127.0.0.1, ::1 or localhost): each secret is read from
// COMMHEAD_SECRET_ and its name in capitals with - as _, such as
// COMMHEAD_SECRET_OPENAI_API_KEY. The driver,
// desktop-driver, must sit beside it, as make build puts it; gitagent, the
// agent, may, as make gitagent puts it.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/commhead"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// main runs the command, and exits non-zero when it fails.
func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "commhead:", err)
		os.Exit(1)
	}
}

// run runs one command with its arguments, reading settings with getenv.
func run(args []string, getenv func(string) string, out io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "version":
		_, err := fmt.Fprintln(out, version)
		return err
	case len(args) == 1 && args[0] == "fingerprint":
		_, kept, err := folders(getenv)
		if err != nil {
			return err
		}
		cert, key := certFiles(kept)
		fp, err := commhead.Fingerprint(cert, key)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, fp)
		return err
	case len(args) != 1 || args[0] != "serve":
		return errors.New("usage: commhead serve | fingerprint | version")
	}
	cfg, err := configFrom(getenv)
	if err != nil {
		return err
	}
	// Started at sign-in, Comm Head has no useful PATH, so the driver is
	// the one beside it.
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find commhead's own program: %w", err)
	}
	driver, err := beside(filepath.Dir(exe), "desktop-driver")
	if err != nil {
		return fmt.Errorf("find desktop-driver beside commhead: %w", err)
	}
	cfg.DriverCommand = []string{driver, "mcp"}
	// gitagent is not needed to play a workflow: without it, no step goes
	// to an agent, and each session says so.
	if agent, err := beside(filepath.Dir(exe), "gitagent"); err == nil {
		cfg.GitagentCommand = []string{agent}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return commhead.Serve(ctx, cfg, log.New(os.Stderr, "commhead: ", log.LstdFlags))
}

// beside is the program name in the folder dir: exactly name with the
// system's ending for a program (programEnding). exec.LookPath alone would
// take another file in its place on Windows, as "desktop-driver.com"
// before "desktop-driver.exe", so the exact file is found first.
func beside(dir, name string) (string, error) {
	path := filepath.Join(dir, name+programEnding)
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a program", path)
	}
	return exec.LookPath(path) // on macOS and Linux, that it may be run
}

// minToken is the fewest characters an access token has: guessing one
// must be out of reach.
const minToken = 32

// configFrom reads Comm Head's settings from the environment. A missing
// or short access token is refused on any address, so Comm Head is never
// open to whoever reaches it by a missing setting.
func configFrom(getenv func(string) string) (commhead.Config, error) {
	cfg := commhead.Config{Addr: getenv("COMMHEAD_ADDR"), Token: getenv("COMMHEAD_TOKEN"), Build: version}
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:8080"
	}
	local, err := access.OnlyThisComputer(cfg.Addr)
	if err != nil {
		return cfg, fmt.Errorf("COMMHEAD_ADDR is %q: %w", cfg.Addr, err)
	}
	// Any address takes a token: every user and every web page the
	// computer's browser opens reaches even its own loopback address.
	if n := utf8.RuneCountInString(cfg.Token); n < minToken {
		return cfg, fmt.Errorf("COMMHEAD_TOKEN has %d characters: set an access token of at least %d, such as the install makes", n, minToken)
	}
	// gitagent knows where OpenAI is; Lyzr's address it must be given.
	cfg.ModelURLs = map[string]string{}
	for _, service := range []struct{ connector, setting, version, usual string }{
		{model.OpenAIConnector, "COMMHEAD_OPENAI_URL", "/v1", ""},
		{model.LyzrConnector, "COMMHEAD_LYZR_URL", "/v4", model.LyzrAddress + "/v4"},
	} {
		address := cmp.Or(getenv(service.setting), service.usual)
		if address == "" {
			continue
		}
		if err := checkModelURL(service.setting, address, service.version); err != nil {
			return cfg, err
		}
		cfg.ModelURLs[service.connector] = address
	}
	cfg.Vault = getenv("COMMHEAD_VAULT")
	if (cfg.Vault == protocol.VaultEnv || cfg.Vault == protocol.VaultLocal) && !local {
		return cfg, fmt.Errorf("COMMHEAD_VAULT=%s is for this computer alone: COMMHEAD_ADDR is %s", cfg.Vault, cfg.Addr)
	}
	cfg.VaultKeys = getenv("COMMHEAD_VAULT_KEYS")
	cfg.Azure.Address = getenv("COMMHEAD_VAULT_URL")
	cfg.Azure.TenantID = getenv("COMMHEAD_AZURE_TENANT_ID")
	cfg.Azure.ClientID = getenv("COMMHEAD_AZURE_CLIENT_ID")
	cfg.Azure.ClientSecret = getenv("COMMHEAD_AZURE_CLIENT_SECRET")
	cfg.AWS.Region = getenv("COMMHEAD_AWS_REGION")
	cfg.AWS.AccessKeyID = getenv("COMMHEAD_AWS_ACCESS_KEY_ID")
	cfg.AWS.SecretAccessKey = getenv("COMMHEAD_AWS_SECRET_ACCESS_KEY")
	sessions, kept, err := folders(getenv)
	if err != nil {
		return cfg, err
	}
	cfg.SessionsDir = sessions
	cfg.VaultFile = filepath.Join(kept, "vault.json")
	cfg.SettingsFile = filepath.Join(kept, "settings.json")
	cfg.CertFile, cfg.KeyFile = certFiles(kept)
	return cfg, nil
}

// folders are the folder that keeps each session's events,
// COMMHEAD_SESSIONS, or else commhead/sessions in the user's cache folder;
// and the folder that holds it, where Comm Head keeps its other files.
// Both are this computer's own: on Windows the local app data, which a
// pooled AVD's roaming profile does not carry to another host.
func folders(getenv func(string) string) (sessions, kept string, err error) {
	sessions = getenv("COMMHEAD_SESSIONS")
	if sessions == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", "", fmt.Errorf("find a folder for Comm Head's files (set COMMHEAD_SESSIONS): %w", err)
		}
		sessions = filepath.Join(cache, "commhead", "sessions")
	}
	return sessions, filepath.Dir(sessions), nil
}

// certFiles are where Comm Head keeps its certificate and its key, in the
// folder kept.
func certFiles(kept string) (cert, key string) {
	return filepath.Join(kept, "commhead.crt"), filepath.Join(kept, "commhead.key")
}

// checkModelURL refuses a model service's address, the value of setting,
// that is not https, a host and version: the model's key goes to it with
// every call, by Comm Head and by gitagent, which adds its own path after
// the version.
//
// The error goes to commhead.log, so it shows the address with any
// password hidden ("https://user:xxxxx@host/v1"), and one that cannot be
// read as an address not at all.
func checkModelURL(setting, address, version string) error {
	want := fmt.Sprintf("want https://, the service's host and %s, such as https://models.example%s", version, version)
	u, err := url.Parse(address)
	if err != nil {
		return fmt.Errorf("%s is not a web address: %s", setting, want)
	}
	if u.Scheme != "https" || u.Host == "" || strings.TrimSuffix(u.Path, "/") != version || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("%s is %q: %s", setting, u.Redacted(), want)
	}
	return nil
}
