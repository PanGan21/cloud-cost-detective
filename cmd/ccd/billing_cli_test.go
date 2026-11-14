package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// isolateCloud keeps the tests from the cloud sign-in of this computer (section 10.4, item 14).
func isolateCloud(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "aws-config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(home, "aws-credentials"))
	for _, name := range []string{"AWS_PROFILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "GOOGLE_APPLICATION_CREDENTIALS"} {
		t.Setenv(name, "")
	}
}

func TestSetupCommand(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	isolateCloud(t)
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }

	// The test after the add names the empty bucket and sends no request.
	if out, err := cli("connections", "add", "aws_export", "--name", "AWS billing"); exitCode(err) != exitConnection || !strings.Contains(out, "Added the connection AWS billing.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err := cli("connections", "setup", "AWS billing")
	if err != nil || !strings.HasPrefix(out, "1. ") || !strings.Contains(out, "BUCKET") ||
		!strings.Contains(out, `Run "ccd connections setup 'AWS billing' --out DIR" to write aws-read-policy.json.`) {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("connections", "set", "AWS billing", "bucket", "my-billing"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "setup")
	if out, err = cli("connections", "setup", "AWS billing", "--out", dir); err != nil || !strings.Contains(out, "my-billing") {
		t.Fatalf("got %v: %s", err, out)
	}
	steps, err := os.ReadFile(filepath.Join(dir, "steps.md"))
	if err != nil || !strings.HasPrefix(string(steps), "# Setup steps of AWS billing\n\n1. ") {
		t.Fatalf("got %v: %s", err, steps)
	}
	if policy, err := os.ReadFile(filepath.Join(dir, "aws-read-policy.json")); err != nil || !strings.Contains(string(policy), "arn:aws:s3:::my-billing") {
		t.Fatalf("got %v: %s", err, policy)
	}
	// A second run never replaces a file.
	if err := os.Remove(filepath.Join(dir, "steps.md")); err != nil {
		t.Fatal(err)
	}
	_, err = cli("connections", "setup", "AWS billing", "--out", dir)
	if exitCode(err) != exitUsage || errorText(err) != "The file aws-read-policy.json already exists. Use another folder." {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "steps.md")); !os.IsNotExist(err) {
		t.Fatalf("the command wrote a file before it stopped: %v", err)
	}

	if _, err := cli("connections", "add", "prometheus", "--name", "Prom"); exitCode(err) != exitConnection {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "setup", "Prom"); exitCode(err) != exitUsage || errorText(err) != "Prometheus has no setup steps." {
		t.Fatalf("got %v", err)
	}
}

func TestSetNumberField(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	isolateCloud(t)
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if _, err := cli("connections", "add", "aws_export", "--name", "AWS billing"); exitCode(err) != exitConnection {
		t.Fatalf("got %v", err)
	}
	if out, err := cli("connections", "set", "AWS billing", "history_months", "6"); err != nil || !strings.Contains(out, "Changed history_months of AWS billing.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := cli("connections", "set", "AWS billing", "history_months", "6"); err != nil || !strings.HasPrefix(out, "No change.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("connections", "set", "AWS billing", "history_months", "six"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "history_months must be a whole number, for example 3") {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "set", "AWS billing", "history_months", "37"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "The history must be a whole number from 0 to 36.") {
		t.Fatalf("got %v", err)
	}
}

func TestSecretFromStandardInputHasAllLines(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader("{\n  \"type\": \"service_account\"\n}\n"))
	got, err := readConnectionSecret(cmd)
	if err != nil || got != "{\n  \"type\": \"service_account\"\n}" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckFixNamesTheField(t *testing.T) {
	conn := api.Connection{Name: "AWS billing"}
	cases := []struct {
		check api.TestCheck
		want  string
	}{
		{api.TestCheck{State: connectors.TestFailed, Text: "Add the bucket of the export.", Fix: "Type the bucket.", Field: "bucket"}, "Run ccd connections set 'AWS billing' bucket BUCKET."},
		{api.TestCheck{State: connectors.TestFailed, Text: "Add the secret access key.", Fix: "Store it.", Field: "secret"}, `Run "ccd connections set-secret 'AWS billing'", then test again.`},
		{api.TestCheck{State: connectors.TestWarning, Text: "No export files yet.", Fix: "Wait.", Field: "export"}, "Wait."},
	}
	for _, c := range cases {
		if got := checkFix(conn, c.check); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestMonthsText(t *testing.T) {
	cases := map[string][]string{
		"":                                    nil,
		"September 2026":                      {"2026-09"},
		"September and October 2026":          {"2026-09", "2026-10"},
		"August, September, and October 2026": {"2026-08", "2026-09", "2026-10"},
		"December 2025 and January 2026":      {"2025-12", "2026-01"},
	}
	for want, months := range cases {
		if got := monthsText(months); got != want {
			t.Errorf("%v: got %q, want %q", months, got, want)
		}
	}
}

func TestFetchSummaryOfABillingConnection(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	from, to := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	r := fetchResult{Connection: "AWS billing", Fetch: &api.FetchRun{
		Rows: map[string]int64{"billing": 1204332}, PeriodFrom: &from, PeriodTo: &to,
		Imports: []api.FetchImport{{Month: "2026-10", Problems: []string{}}, {Month: "2026-09"}, {Month: "2026-08", State: domain.ImportDeleted}},
	}}
	printFetch(cmd, api.Connection{Name: "AWS billing", Connector: "aws_export"}, r, time.UTC)
	if want := "AWS billing: 1,204,332 cost records for September and October 2026.\n"; out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

func TestCostExplorerTestPrintsTheCost(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	isolateCloud(t)
	ws := t.TempDir()
	// The empty payer account fails the test before a request.
	out, err := run(t, context.Background(), "connections", "add", "aws_cost_api", "--name", "Totals", "--workspace", ws)
	if exitCode(err) != exitConnection || !strings.Contains(out, "This test sends one request to Cost Explorer. AWS bills about 0.01 USD for it.\n") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestFetchSummaryOfAQuickStart(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	r := fetchResult{Connection: "AWS cost totals", Fetch: &api.FetchRun{
		Rows: map[string]int64{"billing": 2340}, Imports: []api.FetchImport{{Month: "2026-10"}, {Month: "2026-11"}},
	}}
	printFetch(cmd, api.Connection{Name: "AWS cost totals", Connector: "aws_cost_api"}, r, time.UTC)
	if want := "AWS cost totals: 2,340 daily totals for October and November 2026.\n"; out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}
