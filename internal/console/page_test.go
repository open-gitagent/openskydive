// Tests for the Console's page: its files served to a browser without the
// access token, and a page not built yet.

package console

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// TestThePageIsServedWithoutTheToken checks that the page's files are
// served to a browser that has no access token yet, the page holding
// nothing secret, while every route under /api still asks for it; and that
// its script and stylesheet are served as such on every system, as a
// browser refuses to run a module or apply a stylesheet served as anything
// else.
func TestThePageIsServedWithoutTheToken(t *testing.T) {
	built := fstest.MapFS{
		"index.html":            {Data: []byte(`<!doctype html><title>Console</title><script type="module" src="/assets/index-4f1c.js"></script>`)},
		"assets/index-4f1c.js":  {Data: []byte(`console.log("computers")`)},
		"assets/index-9a2b.css": {Data: []byte(`body { margin: 0 }`)},
	}
	srv := httptest.NewServer(routes(testParts(t, nil), "s3cret", built))
	defer srv.Close()
	for _, c := range []struct{ path, body, kind string }{
		{"/", "<title>Console</title>", "text/html"},
		{"/assets/index-4f1c.js", `console.log("computers")`, "text/javascript"},
		{"/assets/index-9a2b.css", "body { margin: 0 }", "text/css"},
	} {
		res, err := http.Get(srv.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), c.body) {
			t.Errorf("%s: %s %s", c.path, res.Status, body)
		}
		if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, c.kind) {
			t.Errorf("%s: served as %s, want %s", c.path, got, c.kind)
		}
	}
	if status, _, err := send(srv, http.MethodGet, "/api/computers", "", ""); err != nil || status != http.StatusUnauthorized {
		t.Errorf("the API without the token: %d %v", status, err)
	}
}

// TestANewBuildOfThePageShowsAtTheNextLoad checks that the page itself is
// asked for again at each load, so a new build of it shows, while the files
// Vite names by their contents, which never change, are kept.
func TestANewBuildOfThePageShowsAtTheNextLoad(t *testing.T) {
	built := fstest.MapFS{
		"index.html":           {Data: []byte(`<!doctype html><script type="module" src="/assets/index-4f1c.js"></script>`)},
		"assets/index-4f1c.js": {Data: []byte(`console.log("computers")`)},
		"favicon.svg":          {Data: []byte(`<svg/>`)},
	}
	srv := httptest.NewServer(routes(testParts(t, nil), "", built))
	defer srv.Close()
	for _, c := range []struct{ path, cache string }{
		{"/", "no-cache"},
		{"/favicon.svg", "no-cache"},
		{"/assets/index-4f1c.js", "public, max-age=31536000, immutable"},
	} {
		res, err := http.Get(srv.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Cache-Control"); got != c.cache {
			t.Errorf("%s: Cache-Control %q, want %q", c.path, got, c.cache)
		}
	}
}

// TestAPageNotBuiltSaysHowToBuildIt checks that, before the page is built,
// the Console says how to build it, and its API still answers.
func TestAPageNotBuiltSaysHowToBuildIt(t *testing.T) {
	srv := httptest.NewServer(routes(testParts(t, nil), "", fstest.MapFS{}))
	defer srv.Close()
	status, body := do(t, srv, http.MethodGet, "/", "")
	if status != http.StatusNotFound || !strings.Contains(body, "make web") {
		t.Errorf("the page not built: %d %s", status, body)
	}
	if status, body := do(t, srv, http.MethodGet, "/api/computers", ""); status != http.StatusOK {
		t.Errorf("the API: %d %s", status, body)
	}
}

// TestThePageIsNeverFramedNorRunsAnotherSitesScript checks that every
// answer, the page and the API alike, forbids being shown in another
// site's frame, keeps the page to its own scripts and connections, and
// tells a browser not to guess a file's type.
func TestThePageIsNeverFramedNorRunsAnotherSitesScript(t *testing.T) {
	built := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><title>Console</title>`)}}
	srv := httptest.NewServer(routes(testParts(t, nil), "", built))
	defer srv.Close()
	for _, path := range []string{"/", "/api/computers", "/api/nothing"} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		csp := res.Header.Get("Content-Security-Policy")
		for _, want := range []string{"frame-ancestors 'none'", "script-src 'self'", "connect-src 'self'", "object-src 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: Content-Security-Policy %q lacks %q", path, csp, want)
			}
		}
		if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options %q", path, got)
		}
	}
}
