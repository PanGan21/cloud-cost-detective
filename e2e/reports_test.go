//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportCreationAndDownload(t *testing.T) {
	s := startServer(t)
	s.startJob(http.MethodPost, "/imports/sample", nil)
	s.waitAnalysis()

	preview := s.call(http.MethodPost, "/reports/preview", map[string]any{}, http.StatusOK)
	if !strings.Contains(preview.str("html"), "You spent") {
		t.Fatalf("the preview has no spend sentence: %s", preview.str("title"))
	}
	r := s.call(http.MethodPost, "/reports", map[string]any{"format": "html"}, http.StatusCreated)
	if r.str("file_name") != "report-2026-09.html" {
		t.Fatalf("got report %s", mustJSON(r))
	}
	d := s.api(http.MethodGet, "/reports/"+r.str("id")+"/download", nil)
	body := string(d.body)
	if d.status != http.StatusOK || !strings.HasPrefix(d.header.Get("Content-Type"), "text/html") ||
		d.header.Get("Content-Disposition") != `attachment; filename="report-2026-09.html"` ||
		!strings.Contains(body, `http-equiv="Content-Security-Policy"`) || strings.Contains(strings.ToLower(body), "<script") ||
		!strings.Contains(body, "Data Transfer") {
		t.Fatalf("download: status %d, headers %v", d.status, d.header)
	}

	// A period with no data stores no report, through the API and through the CLI.
	january := map[string]any{"period": map[string]string{"from": "2025-01-01", "to": "2025-01-31"}}
	if p := s.call(http.MethodPost, "/reports", january, http.StatusConflict); p.str("detail") != "No cost data in January 2025." {
		t.Fatalf("got %s", mustJSON(p))
	}
	if _, stderr, code := cli(t, "report", "--workspace", s.dir, "--period", "2025-01", "--out", filepath.Join(t.TempDir(), "jan.html")); code != 2 ||
		!strings.Contains(stderr, "No cost data in January 2025.") {
		t.Fatalf("ccd report of a period with no data: exit code %d, %s", code, stderr)
	}

	// The CLI goes through the running server.
	out := filepath.Join(t.TempDir(), "redacted.md")
	if stdout := cliOK(t, "report", "--workspace", s.dir, "--format", "md", "--redact", "--out", out); !strings.Contains(stdout, "Exported "+out) {
		t.Fatalf("ccd report printed %q", stdout)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"prod-main", "eu-prod", "logs-archive", "i-web-1", "vdb-prod"} {
		if strings.Contains(string(data), id) {
			t.Errorf("the redacted report has the real ID %s", id)
		}
	}
	if _, _, code := cli(t, "report", "--workspace", s.dir, "--format", "md", "--out", out); code != 1 {
		t.Errorf("ccd report to an existing file: exit code %d, want 1", code)
	}
	if n := len(s.call(http.MethodGet, "/reports", nil, http.StatusOK).list("reports")); n != 2 {
		t.Fatalf("got %d reports, want 2", n)
	}

	if d := s.api(http.MethodDelete, "/reports/"+r.str("id"), nil); d.status != http.StatusNoContent {
		t.Fatalf("delete: status %d", d.status)
	}
	if d := s.api(http.MethodGet, "/reports/"+r.str("id")+"/download", nil); d.status != http.StatusNotFound {
		t.Fatalf("download of a deleted report: status %d", d.status)
	}
	s.call(http.MethodPost, "/reports/"+r.str("id")+"/restore", nil, http.StatusOK)
	if again := s.api(http.MethodGet, "/reports/"+r.str("id")+"/download", nil); string(again.body) != body {
		t.Fatal("the restored report gives a different file")
	}
}
