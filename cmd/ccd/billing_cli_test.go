package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awscostapi"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsexport"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azurecostapi"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azureexport"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/bigquery"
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
	if _, err := cli("connections", "set", "AWS billing", "history_months", "six"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "The history must be a whole number, for example 3") {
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

// Two imports of a fetch can give the same problem line, so the output has each line one time.
func TestFetchPrintsEachNoteOneTime(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	r := fetchResult{Connection: "AWS billing", Fetch: &api.FetchRun{
		Rows: map[string]int64{"billing": 5}, Notes: []string{"Note A.", "Note A."},
		Imports: []api.FetchImport{{Month: "2026-09", Problems: []string{"Problem B.", "Note A."}}, {Month: "2026-10", Problems: []string{"Problem B."}}},
	}}
	printFetch(cmd, api.Connection{Name: "AWS billing", Connector: "aws_export"}, r, time.UTC)
	want := "AWS billing: 5 cost records for September and October 2026.\n  Note A.\n  Problem B.\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

// The CLI reads the secret from standard input, so the fix of a SAS token with other parameters is a command.
func TestSecretFixOfASASTokenWithOtherParameters(t *testing.T) {
	conn := api.Connection{Name: "Azure billing", Connector: "azure_export"}
	err := secretFix(&apiError{problem: api.Problem{Fix: azureexport.FixOnlyToken}}, conn)
	var e *apiError
	if !errors.As(err, &e) || e.problem.Fix != "Run ccd connections set-secret 'Azure billing' with only the SAS token from the Azure portal on standard input." {
		t.Fatalf("got %v", err)
	}
}

func TestCostExplorerTestWithNoRequestNamesNoCost(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	isolateCloud(t)
	ws := t.TempDir()
	// The empty payer account fails the test before a request, so the test names no cost.
	out, err := run(t, context.Background(), "connections", "add", "aws_cost_api", "--name", "Totals", "--workspace", ws)
	if exitCode(err) != exitConnection || strings.Contains(out, "0.01 USD") ||
		!strings.Contains(out, "Failed: Add the ID of the management account. Run ccd connections set Totals payer_account_id ACCOUNT_ID.") {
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

func TestCLIFixesNameTheCommands(t *testing.T) {
	conn := api.Connection{Name: "AWS billing", Connector: "aws_export"}
	cases := map[string]string{
		awsexport.FixRegion + "eu-west-1.": "Run ccd connections set 'AWS billing' region eu-west-1.",
		awsexport.FixReadPolicy:            "Give this identity the read policy. Run ccd connections setup 'AWS billing' to see the policy.",
		bigquery.FixQueryLimit:             "Run ccd connections set 'AWS billing' query_limit_gb N with a larger limit N.",
		awscostapi.FixPolicy:               "Give this identity the policy of this connection. Run ccd connections setup 'AWS billing' to see the policy.",
		awsexport.FixFOCUS:                 "Create a FOCUS export. Run ccd connections setup 'AWS billing' to see the steps.",
		azureexport.FixRole:                "Give your account the role Storage Blob Data Reader on the container. Run ccd connections setup 'AWS billing' to see the steps.",
		azurecostapi.FixRole:               "Give your account a reader role on this billing scope. Run ccd connections setup 'AWS billing' to see the steps.",
		azureexport.FixOnlyToken:           "Run ccd connections set-secret 'AWS billing' with only the SAS token from the Azure portal on standard input.",
		"Try again later.":                 "Try again later.",
	}
	for fix, want := range cases {
		if got := cliFix(conn, fix); got != want {
			t.Errorf("%q: got %q, want %q", fix, got, want)
		}
	}
	// A fetch that fails on an empty field gives the command of the failed check of the stored test.
	conn.TestResult = []api.TestCheck{{State: connectors.TestFailed, Text: "Add the bucket of the export.", Fix: "Type the name of the bucket.", Field: "bucket"}}
	if got := cliFix(conn, "Type the name of the bucket."); got != "Run ccd connections set 'AWS billing' bucket BUCKET." {
		t.Errorf("got %q", got)
	}
}

func TestCheckFixKeepsASpecificFix(t *testing.T) {
	cases := []struct {
		conn  api.Connection
		check api.TestCheck
		want  string
	}{
		{api.Connection{Name: "Totals", Connector: "aws_cost_api"},
			api.TestCheck{State: connectors.TestFailed, Fix: "Use 111122223333, the account of the export AWS billing.", Field: "payer_account_id", Value: "111122223333"},
			"Use 111122223333, the account of the export AWS billing. Run ccd connections set Totals payer_account_id 111122223333."},
		{api.Connection{Name: "Azure billing", Connector: "azure_export"},
			api.TestCheck{State: connectors.TestFailed, Fix: "Make a new SAS token, then store it.", Field: "secret"},
			`Make a new SAS token, then store it. Run "ccd connections set-secret 'Azure billing'", then test again.`},
		{api.Connection{Name: "Azure billing", Connector: "azure_export"},
			api.TestCheck{State: connectors.TestFailed, Fix: azureexport.FixOnlyToken, Field: "secret"},
			"Run ccd connections set-secret 'Azure billing' with only the SAS token from the Azure portal on standard input."},
		{api.Connection{Name: "Google billing", Connector: "bigquery"},
			api.TestCheck{State: connectors.TestFailed, Fix: "Store the key, then test again.", Field: "secret"},
			"Run ccd connections set-secret 'Google billing' < key.json, then test again."},
		{api.Connection{Name: "Google billing", Connector: "bigquery"},
			api.TestCheck{State: connectors.TestFailed, Fix: "Type the full ID of the table.", Field: "table"},
			"Run ccd connections set 'Google billing' table PROJECT.DATASET.TABLE."},
	}
	for _, c := range cases {
		if got := checkFix(c.conn, c.check); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestShortTargetAndShownFields(t *testing.T) {
	scope := "/providers/Microsoft.Billing/billingAccounts/1a2b3c4d-0000-0000-0000-000000000000:5e6f_2019-05-31/billingProfiles/ABCD-EFGH-IJK-LMN"
	got := shortTarget(scope)
	if len([]rune(got)) != maxTarget || !strings.HasPrefix(got, "/providers/") || !strings.HasSuffix(got, "IJK-LMN") || !strings.Contains(got, "…") {
		t.Fatalf("got %q", got)
	}
	if shortTarget("s3://my-billing/ccd") != "s3://my-billing/ccd" {
		t.Fatal("a short target changed")
	}
	profile := api.ConnectorField{Name: "profile", When: map[string][]string{"auth": {"profile"}}}
	if shown(profile, map[string]any{"auth": "access_key"}) || !shown(profile, map[string]any{"auth": "profile"}) {
		t.Fatal("wrong when")
	}
}

func TestBillingConnectionCommandsOfTheCLI(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	isolateCloud(t)
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }

	if _, err := cli("connections", "show", "Nope"); exitCode(err) != exitData {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("fetch", "Nope"); exitCode(err) != exitData {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "add", "bigquery", "--name", "Google billing"); exitCode(err) != exitConnection {
		t.Fatalf("got %v", err)
	}
	// A negative value is a value, not a flag, and the error names the range once.
	_, err := cli("connections", "set", "Google billing", "query_limit_gb", "-5")
	if exitCode(err) != exitUsage || errorText(err) != "The query limit must be a whole number from 1 to 10000. Use the default 100, or another whole number in this range." {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "set", "Google billing", "query_limit_gb", "1e3"); exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "The query limit must be a whole number") {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "set", "Google billing", "auth", "nosuch"); exitCode(err) != exitUsage || !strings.HasSuffix(errorText(err), "Use one of these values.") {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "add", "nosuch"); exitCode(err) != exitUsage || !strings.HasSuffix(errorText(err), "Use one of these types.") {
		t.Fatalf("got %v", err)
	}
	if out, err := cli("connections", "set", "Google billing", "--help"); err != nil || !strings.Contains(out, "The fields of each type") {
		t.Fatalf("got %v: %s", err, out)
	}

	// A connection that is not ready gives a line, and the command exits with 5.
	out, err := cli("fetch")
	if exitCode(err) != exitConnection || errorText(err) != "No connection is ready." ||
		!strings.Contains(out, "Google billing: skipped. The last test failed. Run ccd connections test 'Google billing'.") {
		t.Fatalf("got %v: %s", err, out)
	}

	// The access key fields show only with the sign-in access_key, and a sign-in with no secret gives no set-secret hint.
	if _, err := cli("connections", "add", "aws_export", "--name", "AWS billing"); exitCode(err) != exitConnection {
		t.Fatalf("got %v", err)
	}
	if out, err := cli("connections", "show", "AWS billing"); err != nil || strings.Contains(out, "Access key ID") || !strings.Contains(out, "Profile") {
		t.Fatalf("got %v: %s", err, out)
	}
	for _, args := range [][]string{{"auth", "access_key"}, {"access_key_id", "AKIDEXAMPLE"}} {
		if _, err := cli("connections", "set", "AWS billing", args[0], args[1]); err != nil {
			t.Fatal(err)
		}
	}
	key := func(cmd *cobra.Command) { cmd.SetIn(strings.NewReader("secret-key\n")) }
	if _, _, err := runWith(t, ctx, key, "connections", "set-secret", "AWS billing", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err = cli("connections", "set", "AWS billing", "auth", "profile")
	if err != nil || !strings.Contains(out, "so the tool deleted it.\n") || strings.Contains(out, "set-secret") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := cli("connections", "delete", "AWS billing"); err != nil || out != "Deleted the connection AWS billing. Its imports stay.\n" {
		t.Fatalf("got %v: %s", err, out)
	}

	// setup --out with a file gives a plain error, and steps.md has the commands in code blocks.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cli("connections", "setup", "Google billing", "--out", file); exitCode(err) != exitUsage || errorText(err) != "The path is a file. Use a folder." {
		t.Fatalf("got %v", err)
	}
	dir := filepath.Join(t.TempDir(), "setup")
	if _, err := cli("connections", "setup", "Google billing", "--out", dir); err != nil {
		t.Fatal(err)
	}
	if steps, err := os.ReadFile(filepath.Join(dir, "steps.md")); err != nil || !strings.Contains(string(steps), "\n   ```\n   ") {
		t.Fatalf("got %v: %s", err, steps)
	}
}
