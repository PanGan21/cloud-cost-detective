package api

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

const missingUIPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Cloud Cost Detective</title></head>
<body><p>The web UI is not in this build. Run "make build" to build it, or use the CLI.</p></body></html>
`

// compressible are the file types that gzip makes smaller. Fonts and images are compressed already.
var compressible = map[string]bool{".js": true, ".css": true, ".svg": true, ".json": true, ".txt": true}

// uiHandler serves the built web UI. Paths that are not files get index.html,
// because the UI routes in the browser. If the build has no UI, it answers
// with a short HTML page that says so. The build puts a content hash in the
// names of the files in assets, so the browser can keep them forever.
func uiHandler(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)
	var gzipped sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A path under /api/ is never a UI route, also when it has the wrong version, such as /api/findings.
		if clean := path.Clean(r.URL.Path); clean == "/api" || strings.HasPrefix(clean, "/api/") {
			apiNotFound(nil)(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && isFile(ui, name) {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			if !compressible[path.Ext(name)] {
				files.ServeHTTP(w, r)
				return
			}
			w.Header().Add("Vary", "Accept-Encoding")
			if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				files.ServeHTTP(w, r)
				return
			}
			body, err := gzipFile(ui, name, &gzipped)
			if err != nil {
				http.Error(w, "Cannot read the web UI file "+name+": "+err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
			w.Header().Set("Content-Encoding", "gzip")
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
			return
		}
		// A missing asset is a file of an older build, not a UI route. The UI reloads the page when it gets 404.
		// The UI declares an SVG icon, so a request for favicon.ico is not a route either.
		if name == "assets" || strings.HasPrefix(name, "assets/") || name == "favicon.ico" {
			http.NotFound(w, r)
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

// gzipFile compresses a UI file once and keeps the result, because the files do not change while the server runs.
func gzipFile(ui fs.FS, name string, cache *sync.Map) ([]byte, error) {
	if body, ok := cache.Load(name); ok {
		return body.([]byte), nil
	}
	data, err := fs.ReadFile(ui, name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	cache.Store(name, buf.Bytes())
	return buf.Bytes(), nil
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}

// apiNotFound answers paths under the API prefix that have no operation.
// apiNotFound answers a path under Prefix that has no endpoint for the method. A path with an endpoint for another
// method gets 405 with the methods in Allow. A nil mux gives only 404. The text never repeats the path, because it is
// a value of the request.
func apiNotFound(mux *http.ServeMux) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var allow []string
		for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			if mux == nil {
				break
			}
			probe := r.Clone(r.Context())
			probe.Method = m
			if _, pattern := mux.Handler(probe); m != r.Method && pattern != Prefix+"/" && pattern != "/" && pattern != "" {
				allow = append(allow, m)
			}
		}
		fix := "Check the path against the OpenAPI document at " + Prefix + "/openapi.json."
		if len(allow) > 0 {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			writeProblem(w, NewProblem(http.StatusMethodNotAllowed, "This API endpoint does not accept this method.",
				"Check the method against the OpenAPI document at "+Prefix+"/openapi.json."))
			return
		}
		writeProblem(w, NewProblem(http.StatusNotFound, "No API endpoint has this path.", fix))
	}
}
