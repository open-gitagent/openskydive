// Tests for Comm Head's program: its commands and its settings.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// token is an access token long enough for Comm Head.
const token = "t0ken-of-exactly-thirty-two-char"

// env returns a getenv that answers from a map, as the environment would,
// with COMMHEAD_TOKEN set to token unless the map sets it.
func env(vars map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := vars[k]; ok || k != "COMMHEAD_TOKEN" {
			return v
		}
		return token
	}
}

// TestVersionPrintsTheBuild checks that version prints the version the
// build stamped.
func TestVersionPrintsTheBuild(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"version"}, env(nil), &out); err != nil || out.String() != version+"\n" {
		t.Errorf("version printed %q, %v", out.String(), err)
	}
}

// TestAnUnknownCommandShowsTheUsage checks that anything but serve,
// fingerprint or version is refused with the usage.
func TestAnUnknownCommandShowsTheUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"start"}, {"serve", "extra"}} {
		if err := run(args, env(nil), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: commhead serve | fingerprint | version") {
			t.Errorf("run %v: %v", args, err)
		}
	}
}

// TestCommHeadNeedsALongAccessToken checks that Comm Head listens on
// 127.0.0.1:8080 by default, on any address it is given, and that it
// refuses to start without an access token of at least 32 characters,
// whatever the address, naming the setting.
func TestCommHeadNeedsALongAccessToken(t *testing.T) {
	cfg, err := configFrom(env(nil))
	if err != nil || cfg.Addr != "127.0.0.1:8080" || cfg.Token != token || cfg.Build != version {
		t.Errorf("default: %+v, %v", cfg, err)
	}
	if len(token) != 32 {
		t.Fatalf("the test's token is %d characters", len(token))
	}
	for _, addr := range []string{"127.0.0.1:8080", "localhost:9000", "0.0.0.0:8080", ":8080", "10.0.0.59:8080"} {
		for _, short := range []string{"", token[:31]} {
			_, err := configFrom(env(map[string]string{"COMMHEAD_ADDR": addr, "COMMHEAD_TOKEN": short}))
			if err == nil || !strings.Contains(err.Error(), "COMMHEAD_TOKEN") {
				t.Errorf("%s with the token %q: %v; want it refused, naming COMMHEAD_TOKEN", addr, short, err)
			}
		}
		cfg, err := configFrom(env(map[string]string{"COMMHEAD_ADDR": addr}))
		if err != nil || cfg.Addr != addr || cfg.Token != token {
			t.Errorf("%s with a token: %+v, %v", addr, cfg, err)
		}
	}
	if _, err := configFrom(env(map[string]string{"COMMHEAD_ADDR": "8080"})); err == nil || !strings.Contains(err.Error(), "COMMHEAD_ADDR") {
		t.Errorf("an address with no port: %v", err)
	}
}

// TestSessionsAreKeptInTheirOwnFolder checks that each session's events go
// to COMMHEAD_SESSIONS when it is set, and to commhead/sessions in the
// user's cache folder when not.
func TestSessionsAreKeptInTheirOwnFolder(t *testing.T) {
	cfg, err := configFrom(env(map[string]string{"COMMHEAD_SESSIONS": "/var/commhead"}))
	if err != nil || cfg.SessionsDir != "/var/commhead" {
		t.Errorf("set: %q, %v", cfg.SessionsDir, err)
	}
	cfg, err = configFrom(env(nil))
	if err != nil || !strings.HasSuffix(cfg.SessionsDir, filepath.Join("commhead", "sessions")) {
		t.Errorf("default: %q, %v", cfg.SessionsDir, err)
	}
}

// TestTheVaultComesFromItsSettings checks that the vault's settings reach
// Comm Head as they are set, and that a computer without them has none.
func TestTheVaultComesFromItsSettings(t *testing.T) {
	cfg, err := configFrom(env(map[string]string{
		"COMMHEAD_VAULT":               "azure",
		"COMMHEAD_VAULT_URL":           "https://acme.vault.azure.net",
		"COMMHEAD_AZURE_TENANT_ID":     "tenant-1",
		"COMMHEAD_AZURE_CLIENT_ID":     "client-1",
		"COMMHEAD_AZURE_CLIENT_SECRET": "s3cret",
	}))
	a := cfg.Azure
	if err != nil || cfg.Vault != "azure" || a.Address != "https://acme.vault.azure.net" || a.TenantID != "tenant-1" ||
		a.ClientID != "client-1" || a.ClientSecret != "s3cret" {
		t.Errorf("set: %q %+v, %v", cfg.Vault, a, err)
	}
	cfg, err = configFrom(env(map[string]string{
		"COMMHEAD_VAULT":                 "aws",
		"COMMHEAD_AWS_REGION":            "eu-west-1",
		"COMMHEAD_AWS_ACCESS_KEY_ID":     "AKIAEXAMPLEKEY01",
		"COMMHEAD_AWS_SECRET_ACCESS_KEY": "aws-s3cret",
	}))
	if s := cfg.AWS; err != nil || cfg.Vault != "aws" || s.Region != "eu-west-1" || s.AccessKeyID != "AKIAEXAMPLEKEY01" || s.SecretAccessKey != "aws-s3cret" {
		t.Errorf("aws: %q %+v, %v", cfg.Vault, cfg.AWS, err)
	}
	if cfg, err := configFrom(env(nil)); err != nil || cfg.Vault != "" {
		t.Errorf("not set: %q, %v", cfg.Vault, err)
	}
}

// TestTheEnvVaultIsForThisComputerAlone checks that the development vault,
// which reads secrets from Comm Head's environment, is taken while Comm
// Head answers this computer alone and refused on an address others reach.
func TestTheEnvVaultIsForThisComputerAlone(t *testing.T) {
	if cfg, err := configFrom(env(map[string]string{"COMMHEAD_VAULT": "env"})); err != nil || cfg.Vault != "env" {
		t.Errorf("on 127.0.0.1: %q, %v", cfg.Vault, err)
	}
	_, err := configFrom(env(map[string]string{"COMMHEAD_VAULT": "env", "COMMHEAD_ADDR": "0.0.0.0:8080"}))
	if err == nil || !strings.Contains(err.Error(), "COMMHEAD_VAULT=env") {
		t.Errorf("on an address others reach: %v", err)
	}
	cfg, err := configFrom(env(map[string]string{"COMMHEAD_VAULT": "local", "COMMHEAD_VAULT_KEYS": "/keys.json"}))
	if err != nil || cfg.Vault != "local" || cfg.VaultKeys != "/keys.json" {
		t.Errorf("the local vault on 127.0.0.1: %+v, %v", cfg.Vault, err)
	}
	_, err = configFrom(env(map[string]string{"COMMHEAD_VAULT": "local", "COMMHEAD_ADDR": "0.0.0.0:8080"}))
	if err == nil || !strings.Contains(err.Error(), "COMMHEAD_VAULT=local") {
		t.Errorf("the local vault on an address others reach: %v", err)
	}
}

// TestAModelServicesAddressComesFromItsSetting checks that a model
// service is asked at its setting's address when one is set: OpenAI at
// its usual place when not, which gitagent knows, and Lyzr at its own
// /v4; and that an address that is not https://, a host and the service's
// version is refused, as the model's key goes to it with every call.
func TestAModelServicesAddressComesFromItsSetting(t *testing.T) {
	cfg, err := configFrom(env(map[string]string{"COMMHEAD_OPENAI_URL": "https://models.example/v1", "COMMHEAD_LYZR_URL": "https://lyzr.example/v4"}))
	if err != nil || cfg.ModelURLs["openai"] != "https://models.example/v1" || cfg.ModelURLs["lyzr"] != "https://lyzr.example/v4" {
		t.Errorf("set: %v, %v", cfg.ModelURLs, err)
	}
	cfg, err = configFrom(env(nil))
	if _, set := cfg.ModelURLs["openai"]; err != nil || set || cfg.ModelURLs["lyzr"] != "https://agent-prod.studio.lyzr.ai/v4" {
		t.Errorf("not set: %v, %v", cfg.ModelURLs, err)
	}
	for setting, version := range map[string]string{"COMMHEAD_OPENAI_URL": "/v1", "COMMHEAD_LYZR_URL": "/v4"} {
		for _, bad := range []string{"http://models.example" + version, "https://models.example", "https://models.example" + version + "/other",
			"https://user@models.example" + version, "https://models.example" + version + "?x=1", "models.example" + version} {
			if _, err := configFrom(env(map[string]string{setting: bad})); err == nil || !strings.Contains(err.Error(), setting) {
				t.Errorf("%s=%s: %v, want it refused, naming the setting", setting, bad, err)
			}
		}
	}
}

// TestARefusedModelAddressKeepsItsPasswordOut checks that refusing a
// model service's address with a password in it says so without the
// password, whether the address can be read as one or not, as the error
// goes to commhead.log.
func TestARefusedModelAddressKeepsItsPasswordOut(t *testing.T) {
	for _, bad := range []string{"https://user:s3cret@models.example/v1", "https://user:s3cret word@models.example/v1"} {
		_, err := configFrom(env(map[string]string{"COMMHEAD_OPENAI_URL": bad}))
		if err == nil || !strings.Contains(err.Error(), "COMMHEAD_OPENAI_URL") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v, want it refused, naming COMMHEAD_OPENAI_URL without the password", bad, err)
		}
	}
}

// TestTheProgramsBesideAreTakenByTheirExactName checks that a program
// beside Comm Head is taken by its name and the system's ending for a
// program alone, never by another file that would run in its place, such
// as "desktop-driver.com" on Windows, and never a folder.
func TestTheProgramsBesideAreTakenByTheirExactName(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"desktop-driver.com", "desktop-driver.bat"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := beside(dir, "desktop-driver"); err == nil {
		t.Errorf("took %s, with only other endings beside", got)
	}
	if err := os.Mkdir(filepath.Join(dir, "gitagent"+programEnding), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := beside(dir, "gitagent"); err == nil {
		t.Errorf("took the folder %s", got)
	}
	want := filepath.Join(dir, "desktop-driver"+programEnding)
	if err := os.WriteFile(want, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := beside(dir, "desktop-driver"); err != nil || got != want {
		t.Errorf("took %q, %v; want %s", got, err, want)
	}
}

// TestFingerprintPrintsTheCertificatesFingerprint checks that fingerprint
// prints the fingerprint of the certificate Comm Head serves with, made
// beside its settings when there is none yet, the same each time, and
// needs no access token, as the install asks it before Comm Head starts.
func TestFingerprintPrintsTheCertificatesFingerprint(t *testing.T) {
	sessions := filepath.Join(t.TempDir(), "commhead", "sessions")
	vars := map[string]string{"COMMHEAD_SESSIONS": sessions, "COMMHEAD_TOKEN": ""}
	var first, again bytes.Buffer
	if err := run([]string{"fingerprint"}, env(vars), &first); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"fingerprint"}, env(vars), &again); err != nil || again.String() != first.String() {
		t.Errorf("again: %q, %v; want %q", again.String(), err, first.String())
	}
	if got := strings.TrimSpace(first.String()); len(got) != 64 || strings.Trim(got, "0123456789abcdef") != "" {
		t.Errorf("printed %q", first.String())
	}
	cfg, err := configFrom(env(map[string]string{"COMMHEAD_SESSIONS": sessions}))
	if err != nil || filepath.Dir(cfg.CertFile) != filepath.Dir(sessions) || filepath.Dir(cfg.KeyFile) != filepath.Dir(sessions) {
		t.Errorf("serve keeps its certificate in %q and %q, %v", cfg.CertFile, cfg.KeyFile, err)
	}
	if _, err := os.Stat(cfg.CertFile); err != nil {
		t.Errorf("the certificate fingerprint made is not the one serve uses: %v", err)
	}
}
