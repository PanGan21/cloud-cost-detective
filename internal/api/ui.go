package api

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const missingUIPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Cloud Cost Detective</title></head>
<body><p>The web UI is not in this build. Run "make build" to build it, or use the CLI.</p></body></html>
`

// uiHandler serves the built web UI. Paths that are not files get index.html,
// because the UI routes in the browser. If the build has no UI, it answers
// with a short HTML page that says so.
func uiHandler(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && isFile(ui, name) {
			files.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(ui, "index.html")
		if errors.Is(err, fs.ErrNotExist) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(missingUIPage))
			return
		}
		if err != nil {
			http.Error(w, "Cannot read the web UI: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}

// apiNotFound answers paths under the API prefix that have no operation.
func apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeProblem(w, NewProblem(http.StatusNotFound, "No API endpoint has the path "+r.URL.Path+".",
		"Check the path against the OpenAPI document at "+Prefix+"/openapi.json."))
}
