// Tests for the AWS adapter, against a pretend AWS: Secrets Manager, STS
// and an EC2 machine's metadata address, answering as AWS does.

package vault_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/vault"
)

const (
	// secretsHost and stsHost are the region's Secrets Manager and STS.
	secretsHost = "secretsmanager.eu-west-1.amazonaws.com"
	stsHost     = "sts.eu-west-1.amazonaws.com"

	// The access key the pretend AWS knows, and the keys and session token
	// it gives the machine's instance role.
	accessKeyID = "AKIAEXAMPLEKEY01"
	secretKey   = "aws-s3cret/key+value"
	roleKeyID   = "ASIAEXAMPLEROLE1"
	roleSecret  = "role-s3cret/key"
	roleToken   = "role-session-token-value"
	imdsToken   = "imds-session-token"
)

// accessKey is an IAM user's access key, as the pretend AWS knows it.
var accessKey = vault.AWSSettings{Region: "eu-west-1", AccessKeyID: accessKeyID, SecretAccessKey: secretKey}

// authorization is a Signature V4 Authorization header: its key id, date,
// region, service, signed headers and signature.
var authorization = regexp.MustCompile(`^AWS4-HMAC-SHA256 Credential=([^/]+)/(\d{8})/([a-z0-9-]+)/([a-z]+)/aws4_request, ` +
	`SignedHeaders=([a-z0-9;-]+), Signature=([0-9a-f]{64})$`)

// pretendAWS answers as Secrets Manager, STS and an EC2 machine's metadata
// address do, telling them apart by the host a call is for. It checks that
// each request to AWS is signed with a key it knows, for the right region
// and service, and with the role's session token when signed with the
// role's key; it cannot check the signature itself, which TestSign does
// against AWS's own examples.
type pretendAWS struct {
	// role is the machine's instance role; "" for none.
	role string
	// allowed is whether the caller may read the secrets.
	allowed bool
	// badSignature is whether AWS finds every signature wrong, as with a
	// wrong secret key.
	badSignature bool
	// noToken is whether the metadata address answers 404 to the PUT for a
	// session token, as a host that is not EC2 may.
	noToken bool
	secrets map[string]string
	// binary are the secrets stored as binary data, by name.
	binary map[string][]byte

	mu    sync.Mutex
	calls []string // each call's host and path, in order
}

// newPretendAWS is a pretend AWS whose machine has the role "commhead-role",
// whose callers may read, and which holds two secrets and one stored as
// key/value JSON.
func newPretendAWS() *pretendAWS {
	return &pretendAWS{role: "commhead-role", allowed: true, secrets: map[string]string{
		"ebs-password": "Tr0ub4dor&3", "erp-pin": "4412", "erp-login": `{"username": "ops", "password": "x"}`},
		binary: map[string][]byte{"erp-cert": {0x30, 0x82}}}
}

// callsTo returns the paths of the calls made to host, in order.
func (p *pretendAWS) callsTo(host string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var paths []string
	for _, c := range p.calls {
		if h, path, _ := strings.Cut(c, " "); h == host {
			paths = append(paths, path)
		}
	}
	return paths
}

// ServeHTTP answers a call as its host would.
func (p *pretendAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.calls = append(p.calls, r.Host+" "+r.URL.Path)
	p.mu.Unlock()
	switch r.Host {
	case secretsHost:
		p.secretsManager(w, r)
	case stsHost:
		p.sts(w, r)
	case metadataHost:
		p.metadata(w, r)
	default:
		http.Error(w, "no such host", http.StatusBadGateway)
	}
}

// signed says what is wrong with r's signature for service, or "" when it
// is signed as AWS wants: AWS's own error code and message.
func (p *pretendAWS) signed(r *http.Request, service string) (code, message string) {
	m := authorization.FindStringSubmatch(r.Header.Get("Authorization"))
	switch {
	case m == nil || r.Header.Get("X-Amz-Date") == "" || !strings.HasPrefix(r.Header.Get("X-Amz-Date"), m[2]):
		return "IncompleteSignature", "Authorization header requires 'Credential', 'SignedHeaders' and 'Signature'."
	case m[1] != accessKeyID && m[1] != roleKeyID:
		return "UnrecognizedClientException", "The security token included in the request is invalid."
	case m[1] == roleKeyID && r.Header.Get("X-Amz-Security-Token") != roleToken:
		return "UnrecognizedClientException", "The security token included in the request is invalid."
	case m[3] != "eu-west-1" || m[4] != service || !strings.Contains(";"+m[5]+";", ";host;") || !strings.Contains(m[5], "x-amz-date"):
		return "IncompleteSignature", "Credential should be scoped to a valid region and service."
	case p.badSignature:
		return "InvalidSignatureException", "The request signature we calculated does not match the signature you provided."
	}
	return "", ""
}

// secretsManager answers GetSecretValue as Secrets Manager does, in its
// JSON protocol.
func (p *pretendAWS) secretsManager(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SecretID string `json:"SecretId"`
	}
	fail := func(status int, kind, message string) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"__type": kind, "Message": message})
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(http.StatusBadRequest, "SerializationException", err.Error())
		return
	}
	code, message := p.signed(r, "secretsmanager")
	value, held := p.secrets[body.SecretID]
	switch {
	case code != "":
		fail(http.StatusBadRequest, code, message)
	case p.binary[body.SecretID] != nil:
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		json.NewEncoder(w).Encode(map[string]any{"Name": body.SecretID, "SecretBinary": p.binary[body.SecretID]})
	case r.Method != http.MethodPost || r.Header.Get("X-Amz-Target") != "secretsmanager.GetSecretValue" ||
		r.Header.Get("Content-Type") != "application/x-amz-json-1.1":
		fail(http.StatusBadRequest, "UnknownOperationException", "")
	case !p.allowed:
		fail(http.StatusBadRequest, "AccessDeniedException", "User: arn:aws:iam::123456789012:user/commhead is not authorized to perform: "+
			"secretsmanager:GetSecretValue on resource: "+body.SecretID+" because no identity-based policy allows the secretsmanager:GetSecretValue action")
	case !held:
		fail(http.StatusBadRequest, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
	default:
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		json.NewEncoder(w).Encode(map[string]any{"ARN": "arn:aws:secretsmanager:eu-west-1:123456789012:secret:" + body.SecretID + "-AbCdEf",
			"Name": body.SecretID, "SecretString": value, "VersionId": "4f1c", "CreatedDate": 1.7632512e9})
	}
}

// sts answers GetCallerIdentity as STS does, in XML.
func (p *pretendAWS) sts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml")
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if code, message := p.signed(r, "sts"); code != "" || r.Form.Get("Action") != "GetCallerIdentity" {
		if code == "UnrecognizedClientException" {
			code = "InvalidClientTokenId"
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type>Sender</Type><Code>`+
			code+`</Code><Message>`+message+`</Message></Error><RequestId>1</RequestId></ErrorResponse>`)
		return
	}
	who := "arn:aws:iam::123456789012:user/commhead"
	if m := authorization.FindStringSubmatch(r.Header.Get("Authorization")); m[1] == roleKeyID {
		who = "arn:aws:sts::123456789012:assumed-role/commhead-role/i-0abc"
	}
	io.WriteString(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult>`+
		`<Arn>`+who+`</Arn><UserId>AIDAEXAMPLE</UserId><Account>123456789012</Account></GetCallerIdentityResult>`+
		`<ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></GetCallerIdentityResponse>`)
}

// metadata answers as an EC2 machine's metadata address does with IMDSv2:
// a session token for a PUT, then, with it, the role's name and its keys.
func (p *pretendAWS) metadata(w http.ResponseWriter, r *http.Request) {
	switch {
	case p.noToken:
		http.NotFound(w, r)
	case r.URL.Path == "/latest/api/token" && r.Method == http.MethodPut && r.Header.Get("X-aws-ec2-metadata-token-ttl-seconds") != "":
		io.WriteString(w, imdsToken)
	case r.Header.Get("X-aws-ec2-metadata-token") != imdsToken:
		http.Error(w, "", http.StatusUnauthorized)
	case p.role == "":
		http.NotFound(w, r)
	case r.URL.Path == "/latest/meta-data/iam/security-credentials/":
		io.WriteString(w, p.role)
	case r.URL.Path == "/latest/meta-data/iam/security-credentials/"+p.role:
		json.NewEncoder(w).Encode(map[string]string{"Code": "Success", "Type": "AWS-HMAC", "AccessKeyId": roleKeyID,
			"SecretAccessKey": roleSecret, "Token": roleToken, "Expiration": "2026-11-16T06:00:00Z"})
	default:
		http.NotFound(w, r)
	}
}

// aws starts p and returns the AWS adapter made from settings, sending its
// calls to p, with the hosts in down not answering.
func aws(t *testing.T, p *pretendAWS, settings vault.AWSSettings, down ...string) *vault.AWS {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	send := toPretend{srv: srv, down: map[string]bool{}}
	for _, h := range down {
		send.down[h] = true
	}
	v, err := vault.NewAWS(settings, send)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestAReadWithAnAccessKeyGivesEachSecret checks that the vault reads each
// named secret from Secrets Manager with requests signed with the access
// key.
func TestAReadWithAnAccessKeyGivesEachSecret(t *testing.T) {
	p := newPretendAWS()
	got, err := aws(t, p, accessKey).Read(context.Background(), []string{"ebs-password", "erp-pin"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"ebs-password": "Tr0ub4dor&3", "erp-pin": "4412"}; !maps.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
	if n := len(p.callsTo(secretsHost)); n != 2 {
		t.Errorf("asked Secrets Manager %d times, want twice", n)
	}
}

// TestAReadAsTheInstanceRoleGivesEachSecret checks that, given no access
// key, the vault takes the instance role's keys from the machine's
// metadata address, once, and signs its reads with them and their session
// token.
func TestAReadAsTheInstanceRoleGivesEachSecret(t *testing.T) {
	p := newPretendAWS()
	got, err := aws(t, p, vault.AWSSettings{Region: "eu-west-1"}).Read(context.Background(), []string{"ebs-password", "erp-pin"})
	if err != nil || got["erp-pin"] != "4412" || got["ebs-password"] != "Tr0ub4dor&3" {
		t.Fatalf("read %v, %v", got, err)
	}
	if calls := p.callsTo(metadataHost); len(calls) != 3 {
		t.Errorf("asked the metadata address %v, want a token, the role and its keys, once", calls)
	}
}

// TestAWSSettingsThatCannotWorkAreRefused checks that the vault refuses, at
// start, a region that is not one and an access key set only in part,
// saying which.
func TestAWSSettingsThatCannotWorkAreRefused(t *testing.T) {
	for _, c := range []struct {
		settings vault.AWSSettings
		want     string
	}{
		{vault.AWSSettings{}, "the AWS region"},
		{vault.AWSSettings{Region: "EU-WEST-1"}, "the AWS region"},
		{vault.AWSSettings{Region: "eu-west-1.example.com"}, "the AWS region"},
		{vault.AWSSettings{Region: "eu-west-1/x"}, "the AWS region"},
		{vault.AWSSettings{Region: "cn-north-1"}, "a partition of AWS with addresses of its own"},
		{vault.AWSSettings{Region: "us-iso-east-1"}, "a partition of AWS with addresses of its own"},
		{vault.AWSSettings{Region: "eu-west-1", AccessKeyID: accessKeyID}, "its secret"},
		{vault.AWSSettings{Region: "eu-west-1", SecretAccessKey: secretKey}, "its id"},
	} {
		_, err := vault.NewAWS(c.settings, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want an error naming %s", c.settings, err, c.want)
		}
		hidesSecrets(t, "settings", err)
	}
	if _, err := vault.NewAWS(vault.AWSSettings{Region: "us-gov-west-1"}, nil); err != nil {
		t.Errorf("a region with three parts refused: %v", err)
	}
}

// TestEachAWSFailureSaysWhatWentWrong checks that a read that fails says
// what it was doing and AWS's reason, on one line, naming the secret when
// Secrets Manager refused it, and never showing a key, the session token
// or a value; and that a secret that is not plain text is refused.
func TestEachAWSFailureSaysWhatWentWrong(t *testing.T) {
	other := accessKey
	other.AccessKeyID = "AKIAOTHERKEY0001"
	role := vault.AWSSettings{Region: "eu-west-1"}
	for _, c := range []struct {
		why      string
		settings vault.AWSSettings
		pretend  func(*pretendAWS)
		down     string
		secret   string
		want     string
		is       error
	}{
		{why: "an access key AWS does not know", settings: other,
			want: "sign in to AWS with the access key: UnrecognizedClientException: The security token included in the request is invalid."},
		{why: "a wrong secret key", settings: accessKey, pretend: func(p *pretendAWS) { p.badSignature = true },
			want: "sign in to AWS with the access key: InvalidSignatureException: The request signature we calculated does not match the signature you provided."},
		{why: "a machine with no instance role", settings: role, pretend: func(p *pretendAWS) { p.role = "" },
			want: "sign in to AWS as the machine's instance role: the machine has no instance role"},
		{why: "a metadata address that gives no session token", settings: role, pretend: func(p *pretendAWS) { p.noToken = true },
			want: "sign in to AWS as the machine's instance role: the metadata address answered 404 Not Found"},
		{why: "a machine that is not in AWS", settings: role, down: metadataHost,
			want: "sign in to AWS as the machine's instance role: no answer from the metadata address (outside AWS, give an access key): " +
				"lookup 169.254.169.254: no such host"},
		{why: "Secrets Manager not reached", settings: accessKey, down: secretsHost,
			want: "reach AWS Secrets Manager in eu-west-1: lookup secretsmanager.eu-west-1.amazonaws.com: no such host"},
		{why: "a policy that does not allow the read", settings: accessKey, pretend: func(p *pretendAWS) { p.allowed = false }, is: vault.ErrNoAccess,
			want: `secret "ebs-password": not allowed to read it: AccessDeniedException: User: arn:aws:iam::123456789012:user/commhead is not authorized ` +
				"to perform: secretsmanager:GetSecretValue on resource: ebs-password because no identity-based policy allows the secretsmanager:GetSecretValue action"},
		{why: "no such secret", settings: accessKey, secret: "erp-password", is: vault.ErrNotFound,
			want: `secret "erp-password": no such secret in the vault`},
		{why: "a secret of key/value pairs", settings: accessKey, secret: "erp-login",
			want: `secret "erp-login" holds key/value pairs: store its value as plain text`},
		{why: "a secret of binary data", settings: accessKey, secret: "erp-cert",
			want: `secret "erp-cert" holds binary data: store its value as plain text`},
	} {
		p := newPretendAWS()
		if c.pretend != nil {
			c.pretend(p)
		}
		var down []string
		if c.down != "" {
			down = append(down, c.down)
		}
		secret := "erp-pin"
		if c.secret != "" {
			secret = c.secret
		}
		got, err := aws(t, p, c.settings, down...).Read(context.Background(), []string{"ebs-password", secret})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: read %v, %v\nwant the error %s", c.why, got, err, c.want)
			continue
		}
		if c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("%s: %v is not %v", c.why, err, c.is)
		}
		hidesSecrets(t, c.why, err)
	}
}

// TestTheAWSConnectionTestSaysWhoItIs checks that the test asks STS who the
// keys belong to, then asks for a secret Secrets Manager does not hold:
// "not found" is a connection that works; a policy that refuses it says
// who was signed in and how to let the test read; keys AWS does not know
// fail at STS.
func TestTheAWSConnectionTestSaysWhoItIs(t *testing.T) {
	p := newPretendAWS()
	if err := aws(t, p, accessKey).Test(context.Background()); err != nil {
		t.Errorf("a policy that allows reads: %v", err)
	}
	if n := len(p.callsTo(stsHost)); n != 1 {
		t.Errorf("asked STS %d times, want once", n)
	}
	for _, path := range p.callsTo(secretsHost) {
		if path != "/" {
			t.Errorf("asked Secrets Manager at %s", path)
		}
	}

	p = newPretendAWS()
	p.allowed = false
	err := aws(t, p, accessKey).Test(context.Background())
	if !errors.Is(err, vault.ErrNoAccess) || !strings.Contains(err.Error(), "signed in as arn:aws:iam::123456789012:user/commhead, but") ||
		!strings.Contains(err.Error(), "allow commhead-connection-test* too") {
		t.Errorf("a policy that refuses the made-up name: %v", err)
	}
	hidesSecrets(t, "a policy that refuses", err)

	other := accessKey
	other.AccessKeyID = "AKIAOTHERKEY0001"
	err = aws(t, newPretendAWS(), other).Test(context.Background())
	if want := "sign in to AWS with the access key: InvalidClientTokenId: The security token included in the request is invalid."; err == nil || err.Error() != want {
		t.Errorf("an access key AWS does not know: %v, want %s", err, want)
	}
	if err := aws(t, newPretendAWS(), vault.AWSSettings{Region: "eu-west-1"}).Test(context.Background()); err != nil {
		t.Errorf("the instance role: %v", err)
	}
}

// TestAboutSaysWhichAWSVaultAndHowItSignsIn checks what the health check
// shows of an AWS vault: its kind, its region's address and how it signs
// in, and no key.
func TestAboutSaysWhichAWSVaultAndHowItSignsIn(t *testing.T) {
	for _, c := range []struct {
		settings vault.AWSSettings
		want     protocol.Vault
	}{
		{accessKey, protocol.Vault{Kind: "aws", Address: "https://secretsmanager.eu-west-1.amazonaws.com", SignIn: protocol.SignInAccessKey}},
		{vault.AWSSettings{Region: "eu-west-1"}, protocol.Vault{Kind: "aws", Address: "https://secretsmanager.eu-west-1.amazonaws.com", SignIn: protocol.SignInInstanceRole}},
	} {
		v, err := vault.NewAWS(c.settings, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := v.About(); got != c.want {
			t.Errorf("about %+v, want %+v", got, c.want)
		}
	}
}
