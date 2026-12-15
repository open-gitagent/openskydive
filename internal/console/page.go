// The Console's page: the files Vite builds from web/, served to a browser.

package console

import (
	"io/fs"
	"log"
	"net/http"
	"path"
	"strings"
)

// builtTypes are the types of the files Vite builds that a browser checks
// before it uses them: it runs a module only when it comes as JavaScript,
// and applies a stylesheet only when it comes as CSS. Go asks Windows'
// registry for a file's type, which on some computers names .js text/plain,
// so the page's own types do not depend on it.
var builtTypes = map[string]string{
	".js":  "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8",
}

// page serves the page's built files from built, to GET and HEAD; any
// other method is no route, answered as answerErrors does with lg. The files hold nothing secret, so a browser
// loads them before it has the access token, which the page then asks for.
// Before the page is built it says how to build it, and the API still
// answers.
//
// A file under assets/ is named by its contents, so it never changes and a
// browser keeps it; every other file, the page that names them first, is
// asked for again at each load, so a new build shows at once.
func page(built fs.FS, lg *log.Logger) http.Handler {
	files := http.FileServerFS(built)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch _, err := fs.Stat(built, "index.html"); {
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			answerErrors(lg, noRoute).ServeHTTP(w, r)
		case err != nil:
			http.Error(w, "the Console's page is not built: run make web", http.StatusNotFound)
		default:
			if kind, ok := builtTypes[path.Ext(r.URL.Path)]; ok {
				w.Header().Set("Content-Type", kind)
			}
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			files.ServeHTTP(w, r)
		}
	})
}
