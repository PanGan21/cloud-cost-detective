package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// run executes ccd with the arguments and returns its output and error.
func run(t *testing.T, ctx context.Context, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := newRootCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	return out.String(), err
}

func TestSampleThenSummaryInDirectMode(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "summary", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var res analytics.SummaryResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res.Period.Period.To.String() != "2026-10-08" || res.Period.DayCount != 30 || res.MainCurrency != "USD" || len(res.Groups) != 3 {
		t.Fatalf("got %+v", res)
	}
	out, err = run(t, ctx, "summary", "--workspace", ws, "--by", "service", "--period", "2026-09")
	if err != nil || !strings.Contains(out, "Compute") || !strings.Contains(out, "USD") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "summary", "--workspace", ws, "--period", "2026-09", "--measure", "list")
	if err != nil || !strings.Contains(out, "of costs have no list cost and are not in the totals.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "compare", "--workspace", ws, "--from", "2026-09", "--to", "2026-10")
	if err != nil || !strings.Contains(out, "Each day with data: 153.58 USD, then 157.16 USD. Change 3.57 USD (2.3 %).") ||
		!strings.Contains(out, "The averages do not include the last 2 days, which can still change.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "compare", "--workspace", ws, "--from", "2026-08", "--to", "2026-09", "--by", "service")
	if err != nil || !strings.Contains(out, "Vector DB") || !strings.Contains(out, "Usage") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := run(t, ctx, "sample", "--workspace", ws); exitCode(err) != exitData {
		t.Fatalf("second sample: got %v, want a data error", err)
	}
}

func TestCompareShowsTheExactChangeRoundedAsTheUIDoes(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	// The daily averages are 12.2950 and 12.3524 EUR. They show as 12.30 and 12.35, but the exact change 0.0573 shows as 0.06.
	out, err := run(t, ctx, "compare", "--workspace", ws, "--from", "2026-08", "--to", "2026-09")
	if err != nil || !strings.Contains(out, "Each day: 12.30 EUR, then 12.35 EUR. Change 0.06 EUR (0.5 %).") {
		t.Fatalf("got %v: %s", err, out)
	}
	// October is not complete, so the changes compare its settled days with the same days of September, as the UI does.
	out, err = run(t, ctx, "compare", "--workspace", ws, "--from", "2026-09", "--to", "2026-10", "--by", "service")
	if err != nil || !strings.Contains(out, "October 2026 is not complete, so the changes compare its first 8 days with the same days of September 2026.") ||
		!strings.Contains(out, "Usage ") || strings.Contains(out, "No usage and price split") {
		t.Fatalf("got %v: %s", err, out)
	}
	// With data on different shares of their days, the change is a change of totals, so it has no usage and price split.
	out, err = run(t, ctx, "compare", "--workspace", ws, "--from", "2026-06", "--to", "2026-07", "--by", "service")
	if err != nil || strings.Contains(out, "Usage ") || !strings.Contains(out, "No usage and price split: the periods have data on different shares of their days.") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestImportCommand(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "billing.csv")
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n2026-09-01,1.25,USD,Compute,aws,a1\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "import", file, "--workspace", ws, "--time-zone", "America/Los_Angeles", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d api.ImportDetail
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if d.State != domain.ImportCommitted || d.RowsNew != 1 || d.SourceTimeZone != "America/Los_Angeles" {
		t.Fatalf("got %+v", d.ImportSummary)
	}
	restated := strings.Replace(text, "1.25", "2.00", 1)
	if err := os.WriteFile(file, []byte(restated), 0o600); err != nil {
		t.Fatal(err)
	}
	// The same time zone gives the same row key, so the changed amount is a conflict.
	if _, err := run(t, ctx, "import", file, "--workspace", ws, "--time-zone", "America/Los_Angeles"); exitCode(err) != exitData {
		t.Fatalf("conflicts without --on-conflict: got %v", err)
	}
	if out, err := run(t, ctx, "import", file, "--workspace", ws, "--time-zone", "America/Los_Angeles", "--on-conflict", "replace"); err != nil || !strings.Contains(out, "replaced 1 earlier record.") {
		t.Fatalf("got %v: %s", err, out)
	}
	bad := filepath.Join(t.TempDir(), "bad.csv")
	if err := os.WriteFile(bad, []byte("ChargePeriodStart,BilledCost,BillingCurrency,ServiceName\nnot a date,x,USD,Compute\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "import", bad, "--workspace", ws, "--provider", "aws", "--account", "a1"); exitCode(err) != exitData {
		t.Fatalf("file with no valid rows: got %v, want a data error", err)
	}
	if _, err := run(t, ctx, "import", file, "--workspace", ws, "--on-conflict", "maybe"); exitCode(err) != exitUsage {
		t.Fatalf("bad option value: got %v, want a usage error", err)
	}
}

func TestImportSetsProviderAndAccount(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	dir := t.TempDir()
	x, y := filepath.Join(dir, "account-x.csv"), filepath.Join(dir, "account-y.csv")
	head := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName\n"
	if err := os.WriteFile(x, []byte(head+"2026-09-01,10,USD,Compute\n2026-09-02,20,USD,Storage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(y, []byte(head+"2026-09-01,11,USD,Compute\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, ctx, "import", x, "--workspace", ws, "--provider", "aws")
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "--account") {
		t.Fatalf("no account: got %v", err)
	}
	if _, err := run(t, ctx, "import", x, "--workspace", ws, "--provider", "aws", "--account", "x"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "import", y, "--workspace", ws, "--provider", "aws", "--account", "y", "--on-conflict", "replace", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d api.ImportDetail
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if d.RowsNew != 1 || d.SupersededRecords != 0 || len(d.Partitions) != 1 || d.Partitions[0].BillingAccountID != "y" {
		t.Fatalf("got %+v, partitions %+v", d.ImportSummary, d.Partitions)
	}
	out, err = run(t, ctx, "summary", "--workspace", ws, "--period", "2026-09", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var res analytics.SummaryResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || res.Groups[0].Net.Amount.String() != "41.0000000000" {
		t.Fatalf("got %+v", res.Groups)
	}
}

func TestImportFinishesAnUnfinishedImport(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "x.csv")
	if err := os.WriteFile(file, []byte("ChargePeriodStart,BilledCost,BillingCurrency,ServiceName\n2026-09-01,10,USD,Compute\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := newRootCommand()
	root.SetContext(ctx)
	if err := root.ParseFlags([]string{"--workspace", ws}); err != nil {
		t.Fatal(err)
	}
	var received api.ReceiveResult
	err := withClient(root, func(c *client) error {
		return c.do(ctx, http.MethodPost, "/imports/from-path", api.ImportFromPathRequest{Path: file}, &received)
	})
	if err != nil || received.Import.State != domain.ImportReceived {
		t.Fatalf("got %v, %+v", err, received.Import.ImportSummary)
	}
	if _, err := run(t, ctx, "import", file, "--workspace", ws, "--provider", "aws"); exitCode(err) != exitData {
		t.Fatalf("no account: got %v, want a data error", err)
	}
	var kept api.ImportDetail
	err = withClient(root, func(c *client) error {
		return c.do(ctx, http.MethodGet, "/imports/"+received.Import.ID, nil, &kept)
	})
	if err != nil || kept.State == domain.ImportCancelled {
		t.Fatalf("a failed run must not cancel an earlier import: got %v, %+v", err, kept.ImportSummary)
	}
	out, err := run(t, ctx, "import", file, "--workspace", ws, "--provider", "aws", "--account", "x", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d api.ImportDetail
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if d.ID != received.Import.ID || d.State != domain.ImportCommitted || d.RowsNew != 1 {
		t.Fatalf("got %+v", d.ImportSummary)
	}
	if out, err := run(t, ctx, "summary", "--workspace", ws, "--period", "2026-09"); err != nil || !strings.Contains(out, "USD") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := run(t, ctx, "import", file, "--workspace", ws); err != nil || !strings.Contains(out, "already imported") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestSettingsCommands(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, ctx, "settings", "set", "settle_window_days", "5", "--workspace", ws); err != nil || !strings.Contains(out, "Changed settle_window_days to 5") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := run(t, ctx, "settings", "get", "settle_window_days", "--workspace", ws); err != nil || strings.TrimSpace(out) != "5" {
		t.Fatalf("got %v: %q", err, out)
	}
	out, err := run(t, ctx, "summary", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var res analytics.SummaryResponse
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	// The sample data ends on 2026-10-10, so a settle window of 5 days moves the reference date back 3 days.
	if res.Period.Period.To.String() != "2026-10-05" {
		t.Fatalf("got reference date %s", res.Period.Period.To)
	}
	file := filepath.Join(t.TempDir(), "settings.yaml")
	if _, err := run(t, ctx, "settings", "export", file, "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), "settle_window_days: 5\n") || !strings.Contains(string(data), "upload_limit_bytes: 2147483648\n") {
		t.Fatalf("got %v: %s", err, data)
	}
	if err := os.WriteFile(file, []byte("settle_window_days: 7\ntheme: dark\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "settings", "import", file, "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "settings", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got api.Settings
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.SettleWindowDays != 7 || got.Theme != api.ThemeDark || got.UploadLimitBytes != 2<<30 {
		t.Fatalf("got %+v", got)
	}
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"settings", "get", "nope"}, exitUsage},
		{[]string{"settings", "set", "nope", "1"}, exitUsage},
		{[]string{"settings", "set", "settle_window_days", "two"}, exitUsage},
		{[]string{"settings", "set", "settle_window_days", "99"}, exitData},
		{[]string{"settings", "set", "reporting_time_zone", "Mars/Base"}, exitData},
		{[]string{"settings", "import", filepath.Join(t.TempDir(), "missing.yaml")}, exitData},
	} {
		if _, err := run(t, ctx, append(c.args, "--workspace", ws)...); err == nil || exitCode(err) != c.code {
			t.Errorf("%v: got %v, want exit code %d", c.args, err, c.code)
		}
	}
	// A negative value is a value, not a flag, so the error gives the range.
	if _, err := run(t, ctx, "settings", "set", "settle_window_days", "-1", "--workspace", ws); exitCode(err) != exitData ||
		!strings.HasPrefix(err.Error(), "settle_window_days must be 0 or more.") {
		t.Fatalf("a negative value: got %v", err)
	}
	if _, err := run(t, ctx, "settings", "set", "theme", "--workspace", ws); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), `"ccd settings set theme dark"`) {
		t.Fatalf("a missing value: got %v", err)
	}
	if _, err := run(t, ctx, "settings", "set", "number_format", "xx", "--workspace", ws); exitCode(err) != exitData ||
		!strings.HasPrefix(err.Error(), "number_format is not a known locale.") {
		t.Fatalf("an unknown locale: got %v", err)
	}
	if err := os.WriteFile(file, []byte("settle_window: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "settings", "import", file, "--workspace", ws); exitCode(err) != exitData {
		t.Fatalf("unknown key in the file: got %v", err)
	}
}

func TestLockedWorkspaceExitsWithCode3(t *testing.T) {
	ws := t.TempDir()
	lock, err := storage.AcquireLock(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	_, err = run(t, context.Background(), "summary", "--workspace", ws)
	if exitCode(err) != exitLocked || !strings.HasPrefix(err.Error(), "Another ccd command uses this workspace. Wait for the other command to end") {
		t.Fatalf("got %v", err)
	}
}

func TestEmptyWorkspaceSummaryIsADataError(t *testing.T) {
	if _, err := run(t, context.Background(), "summary", "--workspace", t.TempDir()); exitCode(err) != exitData {
		t.Fatalf("got %v", err)
	}
}

func TestUnknownOptionIsAUsageError(t *testing.T) {
	if _, err := run(t, context.Background(), "summary", "--nope"); exitCode(err) != exitUsage {
		t.Fatalf("got %v", err)
	}
}

func TestCLIUsesTheRunningServer(t *testing.T) {
	ws := t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		_, err := run(t, ctx, "start", "--workspace", ws, "--port", "0", "--no-browser")
		served <- err
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := storage.ReadServerInfo(ws); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not write server.json")
		}
		time.Sleep(20 * time.Millisecond)
	}
	info, err := os.Stat(filepath.Join(ws, storage.ServerFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("server.json: %v, mode %v", err, info.Mode())
	}
	// The server holds the lock, so this works only through the API.
	out, err := run(t, context.Background(), "imports", "--workspace", ws, "--json")
	if err != nil || !strings.Contains(out, `"imports": []`) {
		t.Fatalf("got %v: %s", err, out)
	}
	stop()
	if err := <-served; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, storage.ServerFile)); !os.IsNotExist(err) {
		t.Fatal("server.json still exists after the server stopped")
	}
}

func TestParsePeriod(t *testing.T) {
	ref := domain.MustDate("2026-10-08")
	for in, want := range map[string]string{
		"last-30-days":           "2026-09-09..2026-10-08",
		"last-1-days":            "2026-10-08..2026-10-08",
		"this-month":             "2026-10-01..2026-10-08",
		"last-month":             "2026-09-01..2026-09-30",
		"2026-02":                "2026-02-01..2026-02-28",
		"2026-09-15":             "2026-09-15..2026-09-15",
		"2026-09-01..2026-09-30": "2026-09-01..2026-09-30",
	} {
		p, err := parsePeriod(in, ref)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got := p.From.String() + ".." + p.To.String(); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
	// Data that ends on the last day of a month makes that month the last full month.
	if p, err := parsePeriod("last-month", domain.MustDate("2026-08-31")); err != nil || p.From.String() != "2026-08-01" {
		t.Errorf("last-month at the end of August: got %v, %v", p, err)
	}
	for _, in := range []string{"last-0-days", "2026-13", "yesterday", "2026-09-30..2026-09-01"} {
		if _, err := parsePeriod(in, ref); err == nil {
			t.Errorf("%s: no error", in)
		}
	}
}

func TestWorkspaceCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	for _, args := range [][]string{{"workspace", "create", "team"}, {"workspace", "use", "team"}} {
		if _, err := run(t, ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	out, err := run(t, ctx, "workspace", "list")
	if err != nil || !strings.Contains(out, "* team") {
		t.Fatalf("got %v: %s", err, out)
	}
	// --workspace chooses the current workspace of the command: one in the root, or a folder anywhere.
	root := filepath.Join(os.Getenv("HOME"), ".cloud-cost-detective")
	if _, err := run(t, ctx, "workspace", "create", "other"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "--workspace", filepath.Join(root, "other"), "workspace")
	if err != nil || !strings.Contains(out, "* other") || strings.Contains(out, "* team") {
		t.Fatalf("got %v: %s", err, out)
	}
	elsewhere := t.TempDir()
	out, err = run(t, ctx, "--workspace", elsewhere, "workspace")
	if err != nil || !strings.Contains(out, "* "+filepath.Base(elsewhere)+"\t"+elsewhere) || strings.Contains(out, "* team") {
		t.Fatalf("got %v: %s", err, out)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "other"), link); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "--workspace", link, "workspace")
	if err != nil || !strings.Contains(out, "* other") || strings.Count(out, "*") != 1 {
		t.Fatalf("a link to a workspace: got %v: %s", err, out)
	}
	out, err = run(t, ctx, "--workspace", filepath.Join(t.TempDir(), "missing"), "workspace")
	if err != nil || strings.Contains(out, "*") {
		t.Fatalf("a folder that does not exist: got %v: %s", err, out)
	}
	for _, name := range []string{"team", "other"} {
		if _, err := run(t, ctx, "workspace", "delete", name); err != nil {
			t.Fatal(err)
		}
	}
	out, err = run(t, ctx, "workspace", "list", "--json")
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Fatalf("got %v: %s", err, out)
	}
}
