// The computer's vault, as Comm Head tells the Console of it, and the
// rules of a vault's address and region that both share.

package protocol

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// Vault is the vault a computer reads its secrets from, as its health shows
// it: which one, and how Comm Head signs in to it; never a credential.
type Vault struct {
	// Kind is the kind of vault: VaultAzure, VaultAWS, or VaultEnv on a
	// developer's computer.
	Kind string `json:"kind"`
	// Address is the vault's, such as "https://acme.vault.azure.net" or
	// "https://secretsmanager.eu-west-1.amazonaws.com".
	Address string `json:"address"`
	// SignIn is how Comm Head signs in to it: one of the SignIn ways.
	SignIn string `json:"sign_in"`
}

// The kinds of vault, as Comm Head's settings and Vault name them.
//
// VaultEnv is the development vault: secrets from Comm Head's own
// environment, for trying the agent on a developer's computer. Only Comm
// Head's settings name it, never the Console's.
//
// VaultLocal is the local vault: secrets in a file on the computer, which
// the Console beside Comm Head writes as a person enters a model's key.
// Only Comm Head's settings name it too.
const (
	VaultAzure = "azure"
	VaultAWS   = "aws"
	VaultEnv   = "env"
	VaultLocal = "local"
)

// How Comm Head signs in to its vault, as Vault says it: in Azure, as the
// machine's managed identity or with an app registration's credentials; in
// AWS, as the EC2 machine's instance role or with an access key; the
// development vault needs no sign-in.
const (
	SignInManagedIdentity = "managed identity"
	SignInAppCredentials  = "app credentials"
	SignInInstanceRole    = "instance role"
	SignInAccessKey       = "access key"
	SignInNone            = "none"
)

// VaultTest is the reply of POST /v1/vault/test: whether Comm Head signed
// in to its vault and may read from it, and when not, why.
type VaultTest struct {
	Connected bool   `json:"connected"`
	Problem   string `json:"problem,omitempty"`
}

// AzureVaultAddress checks that address is a vault's in Azure's public
// cloud, "https://<name>.vault.azure.net" and nothing after, since the
// token goes there and nowhere else, and returns it without a last "/".
// The Console checks a computer's settings with it, and Comm Head its own.
func AzureVaultAddress(address string) (string, error) {
	bad := fmt.Errorf("the vault's address %q: want https://<name>.vault.azure.net", address)
	u, err := url.Parse(address)
	if err != nil {
		return "", bad
	}
	name, inAzure := strings.CutSuffix(u.Hostname(), ".vault.azure.net")
	if u.Scheme != "https" || !inAzure || name == "" || strings.Contains(name, ".") || u.Port() != "" ||
		u.User != nil || strings.TrimSuffix(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", bad
	}
	return "https://" + u.Host, nil
}

// awsRegion is an AWS region's name, such as "eu-west-1" or
// "us-gov-west-1". It becomes part of the address the keys sign for, so
// nothing else is taken.
var awsRegion = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)

// otherPartitions start the regions of AWS's partitions with addresses of
// their own (China, the isolated US regions, the European sovereign
// cloud), which Comm Head does not reach.
var otherPartitions = []string{"cn-", "us-iso", "eusc-"}

// CheckAWSRegion checks that region is an AWS region Comm Head reaches.
// The Console checks a computer's settings with it, and Comm Head its own.
func CheckAWSRegion(region string) error {
	if !awsRegion.MatchString(region) {
		return fmt.Errorf("the AWS region %q: want one such as eu-west-1", region)
	}
	for _, p := range otherPartitions {
		if strings.HasPrefix(region, p) {
			return fmt.Errorf("the AWS region %q is in a partition of AWS with addresses of its own, which Comm Head does not reach", region)
		}
	}
	return nil
}

// VaultSettings are how a computer's Comm Head reaches its vault, as the
// Console keeps them and sends them to it: nothing secret. The secrets stay in the vault, read
// by the computer when a step needs one; a key, when it signs in with one,
// is set on the computer itself.
type VaultSettings struct {
	// Kind is "azure" (Key Vault) or "aws" (Secrets Manager); "" for none.
	Kind string `json:"kind"`
	// Address is an Azure vault's, such as "https://finance.vault.azure.net".
	Address string `json:"address,omitempty"`
	// Region is an AWS vault's, such as "eu-west-1".
	Region string `json:"region,omitempty"`
	// TenantID and ClientID are the Azure tenant and the app or managed
	// identity Comm Head signs in as.
	TenantID string `json:"tenant_id,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	// SignIn is how Comm Head signs in: "identity", as the machine's
	// managed identity or instance role, with no key anywhere; or "key", a
	// key set on the computer.
	SignIn string `json:"sign_in"`
}

// Check says what v lacks for its kind, or nil when it is whole. The
// Console checks settings it is given with it, and Comm Head settings the
// Console sends.
func (v VaultSettings) Check() error {
	if v.SignIn != "identity" && v.SignIn != "key" {
		return fmt.Errorf("its sign-in %q is not identity, the machine's own, nor key, set on the computer", v.SignIn)
	}
	switch v.Kind {
	case VaultAzure:
		if _, err := AzureVaultAddress(v.Address); err != nil {
			return err
		}
		if v.SignIn == "key" && (v.TenantID == "" || v.ClientID == "") {
			return errors.New("an Azure vault signed in to with a key needs the tenant and the app's client id")
		}
	case VaultAWS:
		if err := CheckAWSRegion(v.Region); err != nil {
			return err
		}
	default:
		return fmt.Errorf("its vault %q is neither azure nor aws", v.Kind)
	}
	return nil
}

// DecodeVaultSettings reads a computer's vault settings and checks them, as
// strictly as a session: a field it does not know, as one for a key, is
// refused. {"kind": ""} alone is no vault.
func DecodeVaultSettings(r io.Reader) (VaultSettings, error) {
	body, err := readBody(r, "vault settings", MaxVaultSettings)
	if err != nil {
		return VaultSettings{}, err
	}
	var v VaultSettings
	if err := decodeStrict(body, "vault settings", &v); err != nil {
		return VaultSettings{}, err
	}
	if v == (VaultSettings{}) {
		return v, nil // no vault
	}
	if err := v.Check(); err != nil {
		return VaultSettings{}, fmt.Errorf("vault settings: %w", err)
	}
	return v, nil
}
