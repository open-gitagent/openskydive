// Tests for the permission routes, against a pretend Comm Head.

package console

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-gitagent/openskydive/internal/access"
)

// TestPermissionsArePassedToTheComputer checks GET
// /api/computers/{id}/permissions and POST
// /api/computers/{id}/permissions/{name}: each is asked of the computer's
// Comm Head and its answer passed back; a computer the Console does not
// have is not found.
func TestPermissionsArePassedToTheComputer(t *testing.T) {
	var asked []string
	ch := httptest.NewTLSServer(access.Require("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/permissions":
			io.WriteString(w, `{"accessibility":true,"screen":false}`)
		case "POST /v1/permissions/screen":
			io.WriteString(w, `{"accessibility":true,"screen":true}`)
		default:
			http.NotFound(w, r)
		}
	})))
	defer ch.Close()
	srv := startConsole(t, "")
	pc := add(t, srv, `{"name": "pc", "address": "`+ch.URL+`", "access_token": "ch-token"}`)
	if status, body := do(t, srv, http.MethodGet, "/api/computers/"+pc.ID+"/permissions", ""); status != http.StatusOK || body != `{"accessibility":true,"screen":false}`+"\n" {
		t.Errorf("said: %d %s", status, body)
	}
	if status, body := do(t, srv, http.MethodPost, "/api/computers/"+pc.ID+"/permissions/screen", ""); status != http.StatusOK || body != `{"accessibility":true,"screen":true}`+"\n" {
		t.Errorf("asked: %d %s", status, body)
	}
	if status, body := do(t, srv, http.MethodGet, "/api/computers/c_0000000000000000/permissions", ""); status != http.StatusNotFound {
		t.Errorf("no such computer: %d %s", status, body)
	}
	if len(asked) < 2 || asked[len(asked)-2] != "GET /v1/permissions" || asked[len(asked)-1] != "POST /v1/permissions/screen" {
		t.Errorf("asked of Comm Head: %v", asked)
	}
}
