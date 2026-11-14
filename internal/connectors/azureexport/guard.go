package azureexport

import (
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

// listParams are the parameters of List Blobs that the connector sends.
var listParams = map[string]bool{"restype": true, "comp": true, "prefix": true, "marker": true, "maxresults": true}

// guard is the operation guard of section 5.12.8: GET List Blobs on the container and GET of the blobs
// under the export path, on the host of the storage account.
type guard struct {
	next         http.RoundTripper
	host         string
	container    string
	exportPath   string
	sasNames     map[string]bool // the parameter names of the stored SAS token, nil with azure_cli
	log          *slog.Logger
	connectionID string
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if !g.permits(req) {
		// The query holds the SAS token, so the log has only the path.
		g.log.Warn("operation blocked", "connector", ID, "connection", g.connectionID, "method", req.Method, "path", req.URL.Path)
		return nil, connectors.ErrBlocked
	}
	return g.next.RoundTrip(req)
}

func (g *guard) permits(req *http.Request) bool {
	u := req.URL
	if req.Method != http.MethodGet || u.Host != g.host || u.User != nil || u.Fragment != "" {
		return false
	}
	if strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || path.Clean(u.Path) != u.Path {
		return false
	}
	q := u.Query()
	for _, v := range q {
		if len(v) != 1 {
			return false
		}
	}
	containerPath := "/" + g.container
	switch {
	case u.Path == containerPath:
		if q.Get("restype") != "container" || q.Get("comp") != "list" || !strings.HasPrefix(q.Get("prefix"), g.exportPath) {
			return false
		}
		return g.onlyNames(q, listParams)
	case strings.HasPrefix(u.Path, containerPath+"/"+g.exportPath) && !strings.HasSuffix(u.Path, "/"):
		return !q.Has("comp") && g.onlyNames(q, nil)
	}
	return false
}

// onlyNames reports whether each parameter is in extra or is a parameter of the SAS token.
func (g *guard) onlyNames(q map[string][]string, extra map[string]bool) bool {
	for k := range q {
		if !extra[k] && !g.sasNames[k] {
			return false
		}
	}
	return true
}
