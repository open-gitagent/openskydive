// The Console's program: people reach it, and it reaches each computer's
// Comm Head.

// Command console runs the Console:
//
//	console serve    answer people and reach the computers, until Ctrl+C
//	console version  print the version this build was stamped with
//
// Its settings come from the environment: CONSOLE_ADDR, the address to
// listen on (127.0.0.1:8000 when not set); CONSOLE_TOKEN, the access
// token, at least 32 characters, needed on an address other computers can
// reach; CONSOLE_WEB, the
// folder of the page's built files (web/dist, where make web builds them,
// when not set); for each model service, its address (its own when not
// set) and the account's key there: CONSOLE_OPENAI_URL and
// CONSOLE_OPENAI_KEY, whose key also turns speech into text for the
// microphone in a chat's message box (no microphone when not set),
// CONSOLE_ANTHROPIC_URL and CONSOLE_ANTHROPIC_KEY, and
// CONSOLE_LYZR_URL and CONSOLE_LYZR_KEY; CONSOLE_KEYS_FILE, a file that
// keeps the OpenAI and Anthropic keys a person enters on the Setup screen,
// for a Console on one person's own computer (no key is entered there
// when not set); and CONSOLE_DATABASE_URL,
// the Postgres database the Console keeps its records in (in memory, lost
// when it stops, when not set), with CONSOLE_KEY, the 32-byte key, in hex
// or base64, that seals the Comm Head access tokens and trigger secrets
// kept there. CONSOLE_TRIGGER_ALLOW_PRIVATE=1 lets triggers call back over
// http and to private addresses, for a development box. CONSOLE_NOTIFY_URL
// is a webhook told of each run that needs a person or failed, and
// CONSOLE_URL the Console's own address, for the link in what it is told.
package main

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/open-gitagent/openskydive/internal/access"
	"github.com/open-gitagent/openskydive/internal/console"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/store"
)

// minToken is the fewest characters an access token may have.
const minToken = 32

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// main runs the command, and exits non-zero when it fails.
func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "console:", err)
		os.Exit(1)
	}
}

// run runs one command with its arguments, reading settings with getenv.
func run(args []string, getenv func(string) string, out io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "version":
		_, err := fmt.Fprintln(out, version)
		return err
	case len(args) != 1 || args[0] != "serve":
		return errors.New("usage: console serve | version")
	}
	cfg, err := configFrom(getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return console.Serve(ctx, cfg, log.New(os.Stderr, "console: ", log.LstdFlags))
}

// configFrom reads the Console's settings from the environment. An address
// other computers can reach is refused without an access token, so the
// Console is never open to a network by a missing setting.
func configFrom(getenv func(string) string) (console.Config, error) {
	cfg := console.Config{Addr: getenv("CONSOLE_ADDR"), Token: getenv("CONSOLE_TOKEN"), Build: version, Web: getenv("CONSOLE_WEB")}
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:8000"
	}
	if cfg.Web == "" {
		cfg.Web = filepath.Join("web", "dist")
	}
	cfg.OpenAIURL, cfg.OpenAIKey = cmp.Or(getenv("CONSOLE_OPENAI_URL"), model.OpenAIAddress), getenv("CONSOLE_OPENAI_KEY")
	cfg.AnthropicURL, cfg.AnthropicKey = cmp.Or(getenv("CONSOLE_ANTHROPIC_URL"), model.AnthropicAddress), getenv("CONSOLE_ANTHROPIC_KEY")
	cfg.LyzrURL, cfg.LyzrKey = cmp.Or(getenv("CONSOLE_LYZR_URL"), model.LyzrAddress), getenv("CONSOLE_LYZR_KEY")
	cfg.KeysFile = getenv("CONSOLE_KEYS_FILE")
	// A service's key goes to its address with every call, and each call's
	// path is the service's own, after it.
	//
	// The error goes to the log, so it shows the address with any password
	// hidden ("https://user:xxxxx@host"), and one that cannot be read as an
	// address not at all.
	for _, s := range []struct{ name, value string }{{"CONSOLE_OPENAI_URL", cfg.OpenAIURL}, {"CONSOLE_ANTHROPIC_URL", cfg.AnthropicURL}, {"CONSOLE_LYZR_URL", cfg.LyzrURL}} {
		const want = "want https:// and the service's host alone, such as https://models.example"
		u, err := url.Parse(s.value)
		if err != nil {
			return cfg, fmt.Errorf("%s is not a web address: %s", s.name, want)
		}
		if u.Scheme != "https" || u.Host == "" || strings.TrimSuffix(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return cfg, fmt.Errorf("%s is %q: %s", s.name, u.Redacted(), want)
		}
	}
	switch v := getenv("CONSOLE_TRIGGER_ALLOW_PRIVATE"); v {
	case "", "0":
	case "1":
		cfg.AllowPrivateCallbacks = true
	default:
		return cfg, fmt.Errorf("CONSOLE_TRIGGER_ALLOW_PRIVATE is %q: give 1 to allow private callback addresses, or leave it out", v)
	}
	cfg.NotifyURL, cfg.URL = getenv("CONSOLE_NOTIFY_URL"), getenv("CONSOLE_URL")
	for _, s := range []struct{ name, value string }{{"CONSOLE_NOTIFY_URL", cfg.NotifyURL}, {"CONSOLE_URL", cfg.URL}} {
		if u, err := url.Parse(s.value); s.value != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "") {
			return cfg, fmt.Errorf("%s is not a web address: give one starting https://", s.name) // its value may hold a secret
		}
	}
	cfg.DatabaseURL = getenv("CONSOLE_DATABASE_URL")
	if cfg.DatabaseURL != "" {
		key, err := keyFrom(getenv("CONSOLE_KEY"))
		if err != nil {
			return cfg, fmt.Errorf("CONSOLE_KEY: %w", err)
		}
		cfg.Key = key
	}
	local, err := access.OnlyThisComputer(cfg.Addr)
	if err != nil {
		return cfg, fmt.Errorf("CONSOLE_ADDR is %q: %w", cfg.Addr, err)
	}
	switch {
	case cfg.Token == "" && !local:
		return cfg, fmt.Errorf("CONSOLE_ADDR is %s, which other computers can reach: set an access token in CONSOLE_TOKEN", cfg.Addr)
	case cfg.Token != "" && len(cfg.Token) < minToken:
		return cfg, fmt.Errorf("CONSOLE_TOKEN is under %d characters, quick to guess: give a longer one (openssl rand -hex 24 makes one)", minToken)
	}
	return cfg, nil
}

// keyFrom reads the key that seals the access tokens the Console keeps:
// store.KeySize bytes, written in hex or base64.
func keyFrom(text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("not set: with CONSOLE_DATABASE_URL, give the key that seals the access tokens kept there, 32 bytes in hex or base64 (openssl rand -hex 32 makes one)")
	}
	for _, decode := range []func(string) ([]byte, error){hex.DecodeString, base64.StdEncoding.DecodeString} {
		if key, err := decode(text); err == nil && len(key) == store.KeySize {
			return key, nil
		}
	}
	return nil, fmt.Errorf("not %d bytes in hex or base64 (openssl rand -hex 32 makes one)", store.KeySize)
}
