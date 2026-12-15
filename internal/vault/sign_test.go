// Tests for AWS's request signing, against AWS's own published examples.

package vault

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestSign signs two requests from AWS's Signature V4 test suite
// (get-vanilla and post-x-www-form-urlencoded) with its example key, and
// expects the Authorization header AWS published for each. The signature
// cannot be checked through the vault's interface, as a pretend AWS would
// have to sign the same way to check it: these examples are the
// independent answer.
func TestSign(t *testing.T) {
	at := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	key := accessKeys{id: "AKIDEXAMPLE", secret: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	for _, c := range []struct {
		name, method, body, contentType, want string
	}{
		{"get-vanilla", http.MethodGet, "", "",
			"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, " +
				"Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"},
		{"post-x-www-form-urlencoded", http.MethodPost, "Param1=value1", "application/x-www-form-urlencoded",
			"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=content-type;host;x-amz-date, " +
				"Signature=ff11897932ad3f4e8b18135d722051e5ac45fc38421b1da7b9d196a0fe09473a"},
	} {
		req, err := http.NewRequest(c.method, "https://example.amazonaws.com/", strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		if c.contentType != "" {
			req.Header.Set("Content-Type", c.contentType)
		}
		sign(req, []byte(c.body), key, "us-east-1", "service", at)
		if got := req.Header.Get("Authorization"); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
		if got := req.Header.Get("X-Amz-Date"); got != "20150830T123600Z" {
			t.Errorf("%s: X-Amz-Date %s", c.name, got)
		}
	}
}
