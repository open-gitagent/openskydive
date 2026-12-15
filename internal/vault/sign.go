// AWS's request signing, Signature Version 4: how every call to Secrets
// Manager and STS proves which key sent it, and that nothing in it changed
// on the way.

package vault

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// accessKeys are AWS's keys: an access key, or an instance role's keys with
// their session token.
type accessKeys struct {
	id, secret, token string
}

// sign adds X-Amz-Date, X-Amz-Security-Token when the keys have a session
// token, and the Authorization header to req, a call to service in region
// at the time at, as Signature Version 4 says. body is req's body, which
// the signature covers. Every header req carries is signed, the host's
// among them. The calls here carry no query, so none is signed.
func sign(req *http.Request, body []byte, k accessKeys, region, service string, at time.Time) {
	stamp := at.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	req.Header.Set("X-Amz-Date", stamp)
	if k.token != "" {
		req.Header.Set("X-Amz-Security-Token", k.token)
	}
	values := map[string]string{"host": req.URL.Host}
	// A value is signed with its runs of spaces made one, as AWS reads it.
	for name, v := range req.Header {
		values[strings.ToLower(name)] = strings.Join(strings.Fields(strings.Join(v, ",")), " ")
	}
	names := slices.Sorted(maps.Keys(values))
	var headers strings.Builder
	for _, n := range names {
		headers.WriteString(n + ":" + values[n] + "\n")
	}
	signed := strings.Join(names, ";")
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	request := strings.Join([]string{req.Method, path, "", headers.String(), signed, sha256Hex(body)}, "\n")

	scope := day + "/" + region + "/" + service + "/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + sha256Hex([]byte(request))
	key := []byte("AWS4" + k.secret)
	for _, part := range []string{day, region, service, "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		k.id, scope, signed, hex.EncodeToString(hmacSHA256(key, toSign))))
}

// sha256Hex is the SHA-256 of b, in lower-case hex.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// hmacSHA256 is the HMAC-SHA256 of text with key.
func hmacSHA256(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}
