package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func storedReports(t *testing.T, ws string) int {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	list, err := store.Reports(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func TestReportCommandInDirectMode(t *testing.T) {
	ws := t.TempDir()
	t.Chdir(t.TempDir())
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if _, err := cli("report"); exitCode(err) != exitData {
		t.Fatalf("report of an empty workspace: got %v, want a data error", err)
	}
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}

	out, err := cli("report")
	if err != nil || out != "Exported report-2026-09.html\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	data, err := os.ReadFile("report-2026-09.html")
	if err != nil || !strings.Contains(string(data), "Cost report, September 2026") {
		t.Fatalf("got %v", err)
	}

	// The command never replaces an existing file, and it stores no report.
	if _, err := cli("report"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second report to the same file: got %v", err)
	}
	if after, _ := os.ReadFile("report-2026-09.html"); string(after) != string(data) {
		t.Fatal("the existing file changed")
	}

	out, err = cli("report", "--format", "csv", "--period", "2026-09-01..2026-09-15", "--compare", "2026-08", "--status", "open,dismissed", "--redact", "--json")
	if err != nil {
		t.Fatal(err)
	}
	res := decodeJSON[reportResult](t, out)
	if res.Path != "report-2026-09-01-to-2026-09-15-ids-hidden.csv" || !res.Report.Redacted || res.Report.ComparePeriod.To.String() != "2026-08-31" ||
		len(res.Report.Statuses) != 2 {
		t.Fatalf("got %+v", res)
	}
	file := filepath.Join(t.TempDir(), "r.md")
	if out, err := cli("report", "--format", "md", "--out", file); err != nil || !strings.Contains(out, file) {
		t.Fatalf("got %v: %s", err, out)
	}
	if n := storedReports(t, ws); n != 3 {
		t.Fatalf("got %d stored reports, want 3", n)
	}

	// A period with no data and a file that the command cannot write store no report and leave no file.
	if _, err := cli("report", "--period", "2025-01"); exitCode(err) != exitData || !strings.HasPrefix(err.Error(), "No cost data in January 2025.") {
		t.Fatalf("a period with no data: got %v", err)
	}
	if _, err := os.Stat("report-2025-01.html"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused report left a file: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "no-such-folder", "r.html")
	if _, err := cli("report", "--out", missing); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "ccd cannot write the file") {
		t.Fatalf("a folder that does not exist: got %v", err)
	}
	if n := storedReports(t, ws); n != 3 {
		t.Fatalf("got %d stored reports, want still 3", n)
	}
	for _, args := range [][]string{{"report", "--format", "pdf"}, {"report", "--status", "closed"}, {"report", "--period", "soon"}} {
		if _, err := cli(args...); exitCode(err) != exitUsage {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

func deletedReports(t *testing.T, ws string) int {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var n int
	if err := store.DB().QueryRow("SELECT count(*) FROM report WHERE deleted_at IS NOT NULL").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// startServer runs "ccd start" until the test ends and waits for server.json.
func startServer(t *testing.T, ws string) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		_, err := run(t, ctx, "start", "--workspace", ws, "--port", "0", "--no-browser")
		served <- err
	}()
	t.Cleanup(func() {
		stop()
		if err := <-served; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := storage.ReadServerInfo(ws); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not write server.json")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestServerStartRemovesDeletedReports(t *testing.T) {
	ws := t.TempDir()
	dir := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "report", "--workspace", ws, "--json", "--out", filepath.Join(dir, "a.html"))
	if err != nil {
		t.Fatal(err)
	}
	r := decodeJSON[reportResult](t, out)
	store, err := storage.OpenWorkspace(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteReport(ctx, r.Report.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	// A command in direct mode keeps the deleted report, so that the user can still undo its delete.
	if _, err := run(t, ctx, "imports", "--workspace", ws, "--json"); err != nil {
		t.Fatal(err)
	}
	if n := deletedReports(t, ws); n != 1 {
		t.Fatalf("got %d deleted reports after a direct command, want 1", n)
	}

	t.Run("server", func(t *testing.T) {
		startServer(t, ws)
		// The server holds the lock, so the report goes through the API.
		out, err := run(t, ctx, "report", "--workspace", ws, "--json", "--format", "json", "--out", filepath.Join(dir, "b.json"))
		if err != nil {
			t.Fatal(err)
		}
		if res := decodeJSON[reportResult](t, out); res.Path != filepath.Join(dir, "b.json") || res.Report.FileName != "report-2026-09.json" {
			t.Fatalf("got %+v", res)
		}
		if _, err := os.Stat(filepath.Join(dir, "b.json")); err != nil {
			t.Fatal(err)
		}
	})
	if n := deletedReports(t, ws); n != 0 {
		t.Fatalf("got %d deleted reports after the server start, want 0", n)
	}
	if n := storedReports(t, ws); n != 1 {
		t.Fatalf("got %d reports, want the one that the server made", n)
	}
}

func TestReportRefusesWrongChoicesAsUsageErrors(t *testing.T) {
	ws := t.TempDir()
	t.Chdir(t.TempDir())
	ctx := context.Background()
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--ai", "--format", "csv"}, "--ai needs --format html, md, or json"},
		{[]string{"--period", "2026-09", "--compare", "2026-09"}, "The comparison period is the same as the report period. Choose a comparison period that ends before Sep 1, 2026."},
		{[]string{"--period", "2026-09", "--compare", "2026-08-15..2026-09-10"}, "The comparison period overlaps the report period."},
		{[]string{"--period", "2026-08", "--compare", "2026-09"}, "The comparison period comes after the report period."},
	} {
		_, err := run(t, ctx, append([]string{"report", "--workspace", ws}, tc.args...)...)
		if exitCode(err) != exitUsage || !strings.Contains(errorText(err), tc.want) {
			t.Errorf("%v: got %v, want a usage error with %q", tc.args, err, tc.want)
		}
	}
	if n := storedReports(t, ws); n != 0 {
		t.Fatalf("got %d stored reports, want none", n)
	}
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Fatalf("got files %v, want none", entries)
	}
}

func TestReportHelpNamesTheRedactedFile(t *testing.T) {
	out, err := run(t, context.Background(), "report", "--help")
	if err != nil || !strings.Contains(out, "report-2026-09-ids-hidden.html") || !strings.Contains(out, "-ids-hidden.<format> with --redact") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestErrorTextEndsWithAFullStop(t *testing.T) {
	for in, want := range map[string]string{
		"the job was cancelled":                  "the job was cancelled.",
		"No cost data in January 2025.":          "No cost data in January 2025.",
		"%q is not a period: use \"last-month\"": "%q is not a period: use \"last-month\".",
	} {
		if got := errorText(commandError{errors.New(in)}); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	ctx := context.Background()
	ws := t.TempDir()
	// The errors of the commands get a full stop. The usage errors of cobra stay as cobra writes them.
	_, err := run(t, ctx, "report", "--workspace", ws, "--format", "pdf")
	if got := errorText(err); got != `--format must be html, md, csv, or json, not "pdf".` || exitCode(err) != exitUsage {
		t.Errorf("got %q", got)
	}
	_, err = run(t, ctx, "findings", "--limit", "3")
	if got := errorText(err); got != "unknown flag: --limit" {
		t.Errorf("got %q", got)
	}
	_, err = run(t, ctx, "analyse")
	if got := errorText(err); strings.HasSuffix(got, ".") || !strings.Contains(got, "Did you mean this?") {
		t.Errorf("got %q", got)
	}
	if _, err := run(t, ctx, "report", "--workspace", ws); exitCode(err) != exitData {
		t.Errorf("a data error lost its exit code: %v", err)
	}
}
