// Tests for the Console's program: its commands and its settings.

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// env returns a getenv that answers from a map, as the environment would.
func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// TestVersionPrintsTheBuild checks that version prints the version the
// build stamped.
func TestVersionPrintsTheBuild(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"version"}, env(nil), &out); err != nil || out.String() != version+"\n" {
		t.Errorf("version printed %q, %v", out.String(), err)
	}
}

// TestAnUnknownCommandShowsTheUsage checks that anything but serve or
// version is refused with the usage.
func TestAnUnknownCommandShowsTheUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"start"}, {"serve", "extra"}} {
		if err := run(args, env(nil), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: console serve | version") {
			t.Errorf("run %v: %v", args, err)
		}
	}
}

// longToken is an access token long enough to be taken.
const longToken = "k7Qm2Rx9Lp4Vz8Nw3Ht6Bc1Df5Gj0Sa2"

// TestAShortTokenIsRefused checks that an access token under 32
// characters, quick to guess, is refused, naming the setting and never
// saying the token.
func TestAShortTokenIsRefused(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8000", "127.0.0.1:8000"} {
		_, err := configFrom(env(map[string]string{"CONSOLE_ADDR": addr, "CONSOLE_TOKEN": "s3cret-but-short"}))
		if err == nil || !strings.Contains(err.Error(), "CONSOLE_TOKEN") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s with a short token: %v", addr, err)
		}
	}
}

// TestTheConsoleListensOnTheComputerOnlyUnlessGivenAToken checks that the
// Console listens on 127.0.0.1:8000 by default; that an address only this
// computer reaches needs no token; and that an address other computers
// reach is refused without one, naming the setting, and taken with one.
func TestTheConsoleListensOnTheComputerOnlyUnlessGivenAToken(t *testing.T) {
	cfg, err := configFrom(env(nil))
	if err != nil || cfg.Addr != "127.0.0.1:8000" || cfg.Token != "" || cfg.Build != version {
		t.Errorf("default: %+v, %v", cfg, err)
	}
	if _, err := configFrom(env(map[string]string{"CONSOLE_ADDR": "localhost:9000"})); err != nil {
		t.Errorf("localhost without a token: %v", err)
	}
	for _, addr := range []string{"0.0.0.0:8000", ":8000"} {
		_, err := configFrom(env(map[string]string{"CONSOLE_ADDR": addr}))
		if err == nil || !strings.Contains(err.Error(), "CONSOLE_TOKEN") {
			t.Errorf("%s without a token: %v; want it refused, naming CONSOLE_TOKEN", addr, err)
		}
		cfg, err := configFrom(env(map[string]string{"CONSOLE_ADDR": addr, "CONSOLE_TOKEN": longToken}))
		if err != nil || cfg.Addr != addr || cfg.Token != longToken {
			t.Errorf("%s with a token: %+v, %v", addr, cfg, err)
		}
	}
	if _, err := configFrom(env(map[string]string{"CONSOLE_ADDR": "8000"})); err == nil || !strings.Contains(err.Error(), "CONSOLE_ADDR") {
		t.Errorf("an address with no port: %v", err)
	}
}

// TestThePageComesFromItsFolder checks that the page's built files are
// served from CONSOLE_WEB when it is set, and from web/dist, where make web
// builds them, when not.
func TestThePageComesFromItsFolder(t *testing.T) {
	if cfg, err := configFrom(env(map[string]string{"CONSOLE_WEB": "/app/web"})); err != nil || cfg.Web != "/app/web" {
		t.Errorf("set: %q, %v", cfg.Web, err)
	}
	if cfg, err := configFrom(env(nil)); err != nil || cfg.Web != filepath.Join("web", "dist") {
		t.Errorf("not set: %q, %v", cfg.Web, err)
	}
}

// TestEachModelServiceComesFromItsSettings checks that the Console
// reaches each model service at its address setting with its key setting,
// at the service's own address when the first is not set, and with no key
// when the second is not.
func TestEachModelServiceComesFromItsSettings(t *testing.T) {
	cfg, err := configFrom(env(map[string]string{"CONSOLE_OPENAI_URL": "https://models.example", "CONSOLE_OPENAI_KEY": "oa-k3y",
		"CONSOLE_LYZR_URL": "https://lyzr.example", "CONSOLE_LYZR_KEY": "acct-k3y"}))
	if err != nil || cfg.OpenAIURL != "https://models.example" || cfg.OpenAIKey != "oa-k3y" || cfg.LyzrURL != "https://lyzr.example" || cfg.LyzrKey != "acct-k3y" {
		t.Errorf("set: %q %q %q %q, %v", cfg.OpenAIURL, cfg.OpenAIKey, cfg.LyzrURL, cfg.LyzrKey, err)
	}
	cfg, err = configFrom(env(nil))
	if err != nil || cfg.OpenAIURL != "https://api.openai.com" || cfg.OpenAIKey != "" || cfg.LyzrURL != "https://agent-prod.studio.lyzr.ai" || cfg.LyzrKey != "" {
		t.Errorf("not set: %q %q %q %q, %v", cfg.OpenAIURL, cfg.OpenAIKey, cfg.LyzrURL, cfg.LyzrKey, err)
	}
}

// TestAModelAddressThatCannotWorkIsRefused checks that the Console does
// not start with a model service's address the key should not go to, or
// one that would make every call's path wrong, naming the setting.
func TestAModelAddressThatCannotWorkIsRefused(t *testing.T) {
	for _, setting := range []string{"CONSOLE_OPENAI_URL", "CONSOLE_ANTHROPIC_URL", "CONSOLE_LYZR_URL"} {
		for _, address := range []string{"models.example", "http://models.example", "https://models.example/v1", "https://models.example/?x=1", "https://"} {
			_, err := configFrom(env(map[string]string{setting: address}))
			if err == nil || !strings.Contains(err.Error(), setting) {
				t.Errorf("%s=%q: %v", setting, address, err)
			}
		}
		if _, err := configFrom(env(map[string]string{setting: "https://models.example/"})); err != nil {
			t.Errorf("%s, an address ending in /: %v", setting, err)
		}
	}
}

// TestARefusedModelAddressKeepsItsPasswordOut checks that refusing a
// model service's address with a password in it says so without the
// password, whether the address can be read as one or not, as the error
// goes to the Console's log.
func TestARefusedModelAddressKeepsItsPasswordOut(t *testing.T) {
	for _, address := range []string{"https://user:s3cret@models.example", "https://user:s3cret word@models.example"} {
		_, err := configFrom(env(map[string]string{"CONSOLE_OPENAI_URL": address}))
		if err == nil || !strings.Contains(err.Error(), "CONSOLE_OPENAI_URL") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: %v, want it refused, naming CONSOLE_OPENAI_URL without the password", address, err)
		}
	}
}

// TestTheDatabaseNeedsTheKeyThatSealsTheTokens checks that with
// CONSOLE_DATABASE_URL the Console reads CONSOLE_KEY in hex or base64, and
// does not start without it or with a key of the wrong size.
func TestTheDatabaseNeedsTheKeyThatSealsTheTokens(t *testing.T) {
	db := "postgres://console@db/console"
	hexKey := strings.Repeat("ab", 32)
	cfg, err := configFrom(env(map[string]string{"CONSOLE_DATABASE_URL": db, "CONSOLE_KEY": hexKey}))
	if err != nil || cfg.DatabaseURL != db || len(cfg.Key) != 32 || cfg.Key[0] != 0xab {
		t.Errorf("a key in hex: %q %x, %v", cfg.DatabaseURL, cfg.Key, err)
	}
	b64 := "q6urq6urq6urq6urq6urq6urq6urq6urq6urq6urq6s="
	if cfg, err := configFrom(env(map[string]string{"CONSOLE_DATABASE_URL": db, "CONSOLE_KEY": b64})); err != nil || len(cfg.Key) != 32 {
		t.Errorf("a key in base64: %x, %v", cfg.Key, err)
	}
	for _, key := range []string{"", "abcd", "not a key"} {
		if _, err := configFrom(env(map[string]string{"CONSOLE_DATABASE_URL": db, "CONSOLE_KEY": key})); err == nil || !strings.Contains(err.Error(), "CONSOLE_KEY") {
			t.Errorf("key %q: %v", key, err)
		}
	}
	if cfg, err := configFrom(env(nil)); err != nil || cfg.DatabaseURL != "" || cfg.Key != nil {
		t.Errorf("no database: %q %x, %v", cfg.DatabaseURL, cfg.Key, err)
	}
}

// TestNotificationsComeFromTheirSettings checks that CONSOLE_NOTIFY_URL
// and CONSOLE_URL are taken as web addresses, and an address that is not
// one is refused, naming the setting without its value, which may hold
// the webhook's secret.
func TestNotificationsComeFromTheirSettings(t *testing.T) {
	cfg, err := configFrom(env(map[string]string{"CONSOLE_NOTIFY_URL": "https://hooks.example.com/abc", "CONSOLE_URL": "https://console.example.com"}))
	if err != nil || cfg.NotifyURL != "https://hooks.example.com/abc" || cfg.URL != "https://console.example.com" {
		t.Errorf("set: %q %q, %v", cfg.NotifyURL, cfg.URL, err)
	}
	for name, value := range map[string]string{"CONSOLE_NOTIFY_URL": "hooks.example.com/s3cret", "CONSOLE_URL": "ftp://console"} {
		_, err := configFrom(env(map[string]string{name: value}))
		if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s %q: %v", name, value, err)
		}
	}
}
