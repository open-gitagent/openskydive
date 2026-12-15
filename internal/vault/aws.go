// The AWS Secrets Manager adapter: signing in as the EC2 machine's
// instance role or with an access key, then reading secrets with
// GetSecretValue, every request signed (sign.go).

package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// AWSSettings are how Comm Head reaches AWS Secrets Manager, as set on the
// computer.
type AWSSettings struct {
	// Region is the secrets' region, such as "eu-west-1".
	Region string
	// AccessKeyID and SecretAccessKey are an IAM user's access key.
	// Without them, Comm Head signs in as the EC2 machine's instance role.
	AccessKeyID, SecretAccessKey string
}

// AWS is a vault in AWS Secrets Manager.
type AWS struct {
	region string
	signIn string // how it signs in, as About says it
	client *http.Client
	// keys signs in and returns the keys every request is signed with.
	keys func(ctx context.Context) (accessKeys, error)
}

// NewAWS returns AWS Secrets Manager in the region settings name. Its calls
// go through send, or over the computer's network when send is nil.
//
// It refuses settings that cannot work: a region that is not one, and an
// access key set only in part, which would otherwise sign in as the
// machine without saying so.
func NewAWS(settings AWSSettings, send http.RoundTripper) (*AWS, error) {
	if err := protocol.CheckAWSRegion(settings.Region); err != nil {
		return nil, err
	}
	if send == nil {
		send = network()
	}
	a := &AWS{region: settings.Region, client: newClient(send)}
	switch s := settings; {
	case s.AccessKeyID == "" && s.SecretAccessKey == "":
		a.signIn, a.keys = protocol.SignInInstanceRole, a.instanceRole
	case s.AccessKeyID == "":
		return nil, errors.New("an access key needs its id as well as its secret")
	case s.SecretAccessKey == "":
		return nil, errors.New("an access key needs its secret as well as its id")
	default:
		k := accessKeys{id: s.AccessKeyID, secret: s.SecretAccessKey}
		a.signIn, a.keys = protocol.SignInAccessKey, func(context.Context) (accessKeys, error) { return k, nil }
	}
	return a, nil
}

// About says which vault it is and how Comm Head signs in to it, for the
// health check.
func (a *AWS) About() protocol.Vault {
	return protocol.Vault{Kind: protocol.VaultAWS, Address: "https://" + a.host("secretsmanager"), SignIn: a.signIn}
}

// host is the region's address of an AWS service, such as
// "secretsmanager.eu-west-1.amazonaws.com".
func (a *AWS) host(service string) string {
	return service + "." + a.region + ".amazonaws.com"
}

// signingIn says how Comm Head signs in, for the errors of a sign-in that
// failed.
func (a *AWS) signingIn() string {
	if a.signIn == protocol.SignInAccessKey {
		return "sign in to AWS with the access key"
	}
	return "sign in to AWS as the machine's instance role"
}

// Read signs in once and reads each named secret.
func (a *AWS) Read(ctx context.Context, names []string) (map[string]string, error) {
	k, err := a.keys(ctx)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(names))
	for _, name := range names {
		v, err := a.secret(ctx, k, name)
		if err != nil {
			return nil, err
		}
		values[name] = v
	}
	return values, nil
}

// Test signs in, asks AWS who that is, and asks for a secret no vault
// should hold: "not found" shows the keys work and the policy lets them
// read. Asking who it is first tells keys that do not work from a policy
// that names its secrets one by one, which refuses the made-up name.
func (a *AWS) Test(ctx context.Context) error {
	k, err := a.keys(ctx)
	if err != nil {
		return err
	}
	who, err := a.whoAmI(ctx, k)
	if err != nil {
		return err
	}
	_, err = a.secret(ctx, k, testName)
	switch {
	case err == nil, errors.Is(err, ErrNotFound):
		return nil
	case errors.Is(err, ErrNoAccess):
		return fmt.Errorf("signed in as %s, but %w (if its policy names its secrets one by one, allow %s* too)", who, err, testName)
	default:
		return err
	}
}

// secret reads the secret named name with GetSecretValue, signed with k. A
// secret Secrets Manager does not hold, or would not give, is told apart
// (ErrNotFound, ErrNoAccess); one that is not plain text is refused, as a
// step types one value.
func (a *AWS) secret(ctx context.Context, k accessKeys, name string) (string, error) {
	body, _ := json.Marshal(map[string]string{"SecretId": name}) // a map of strings always encodes
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+a.host("secretsmanager")+"/", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("secret %q: %w", name, err)
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "secretsmanager.GetSecretValue")
	sign(req, body, k, a.region, "secretsmanager", time.Now())
	res, err := a.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("reach AWS Secrets Manager in %s: %w", a.region, cause(err))
	}
	defer res.Body.Close()
	var s struct {
		SecretString *string
		Type         string `json:"__type"`
		Message      string
	}
	err = json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&s)
	// AWS may name an error's type with its namespace before a #.
	kind := s.Type[strings.LastIndex(s.Type, "#")+1:]
	why := reason(kind, "", s.Message)
	switch {
	case res.StatusCode == http.StatusOK && err != nil:
		return "", fmt.Errorf("secret %q: read AWS's answer: %w", name, err)
	case res.StatusCode == http.StatusOK && s.SecretString == nil:
		return "", fmt.Errorf("secret %q holds binary data: store its value as plain text", name)
	case res.StatusCode == http.StatusOK && isObject(*s.SecretString):
		return "", fmt.Errorf("secret %q holds key/value pairs: store its value as plain text", name)
	case res.StatusCode == http.StatusOK:
		return *s.SecretString, nil
	case kind == "ResourceNotFoundException":
		return "", fmt.Errorf("secret %q: %w", name, ErrNotFound)
	case kind == "AccessDeniedException":
		return "", fmt.Errorf("secret %q: %w: %s", name, ErrNoAccess, why)
	case kind == "UnrecognizedClientException", kind == "InvalidSignatureException", kind == "ExpiredTokenException",
		kind == "IncompleteSignature":
		return "", fmt.Errorf("%s: %s", a.signingIn(), why)
	case kind != "":
		return "", fmt.Errorf("secret %q: AWS answered %s: %s", name, res.Status, why)
	default:
		return "", fmt.Errorf("secret %q: AWS answered %s", name, res.Status)
	}
}

// isObject reports whether a secret's text is a JSON object, as AWS's
// console stores a secret of key/value pairs.
func isObject(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "{") && json.Valid([]byte(text))
}

// whoAmI asks STS who the keys belong to (GetCallerIdentity, which needs no
// permission), and returns its ARN: a sign-in that works.
func (a *AWS) whoAmI(ctx context.Context, k accessKeys) (string, error) {
	body := []byte("Action=GetCallerIdentity&Version=2011-06-15")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+a.host("sts")+"/", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("%s: %w", a.signingIn(), err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	sign(req, body, k, a.region, "sts", time.Now())
	res, err := a.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s: reach AWS STS in %s: %w", a.signingIn(), a.region, cause(err))
	}
	defer res.Body.Close()
	var r struct {
		Arn   string `xml:"GetCallerIdentityResult>Arn"`
		Error struct {
			Code, Message string
		}
	}
	err = xml.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&r)
	switch {
	case res.StatusCode == http.StatusOK && err == nil && r.Arn != "":
		return r.Arn, nil
	case r.Error.Code != "":
		return "", fmt.Errorf("%s: %s", a.signingIn(), reason(r.Error.Code, "", r.Error.Message))
	default:
		return "", fmt.Errorf("%s: AWS STS answered %s", a.signingIn(), res.Status)
	}
}

// instanceRole takes the EC2 machine's instance role's keys from its
// metadata address, with IMDSv2: a session token first, then, with it, the
// role's name and its keys. The address answers at once on an EC2 machine,
// and never on another.
func (a *AWS) instanceRole(ctx context.Context) (accessKeys, error) {
	what := a.signingIn()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	token, err := a.metadata(ctx, http.MethodPut, "/latest/api/token", "")
	if err != nil {
		return accessKeys{}, fmt.Errorf("%s: %w", what, err)
	}
	role, err := a.metadata(ctx, http.MethodGet, rolesPath, token)
	if err != nil {
		return accessKeys{}, fmt.Errorf("%s: %w", what, err)
	}
	role, _, _ = strings.Cut(strings.TrimSpace(role), "\n")
	text, err := a.metadata(ctx, http.MethodGet, rolesPath+url.PathEscape(role), token)
	if err != nil {
		return accessKeys{}, fmt.Errorf("%s: %w", what, err)
	}
	var c struct {
		Code, AccessKeyId, SecretAccessKey, Token string
	}
	if err := json.Unmarshal([]byte(text), &c); err != nil {
		return accessKeys{}, fmt.Errorf("%s: read role %s's keys: %w", what, role, err)
	}
	if c.Code != "Success" {
		return accessKeys{}, fmt.Errorf("%s: the metadata address gave role %s no keys (%s)", what, role, c.Code)
	}
	return accessKeys{id: c.AccessKeyId, secret: c.SecretAccessKey, token: c.Token}, nil
}

// rolesPath is where the metadata address lists the machine's instance
// role, and, after it, gives that role's keys.
const rolesPath = "/latest/meta-data/iam/security-credentials/"

// metadata asks the machine's metadata address for path, carrying IMDSv2's
// session token, or asking for one when token is "", and returns the
// answer's text.
func (a *AWS) metadata(ctx context.Context, method, path, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+metadataAddress+path, nil)
	if err != nil {
		return "", err
	}
	if token == "" {
		req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "300")
	} else {
		req.Header.Set("X-aws-ec2-metadata-token", token)
	}
	res, err := a.client.Do(req)
	if err != nil {
		// No answer usually means a computer outside AWS, set up as if it
		// were in it.
		return "", fmt.Errorf("no answer from the metadata address (outside AWS, give an access key): %w", cause(err))
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	switch {
	case err != nil:
		return "", fmt.Errorf("read the metadata address's answer: %w", err)
	case res.StatusCode == http.StatusNotFound && strings.HasPrefix(path, rolesPath):
		return "", errors.New("the machine has no instance role")
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("the metadata address answered %s", res.Status)
	}
	return string(b), nil
}
