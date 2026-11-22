package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/kubernetes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// runWith executes ccd with a standard input and returns the standard output and the standard error.
func runWith(t *testing.T, ctx context.Context, setIn func(*cobra.Command), args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := newRootCommand()
	setIn(cmd)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	return out.String(), errOut.String(), err
}

func TestConnectionCommandsInDetail(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }

	// A fetch that stopped with its process leaves its folder. The next command that opens the workspace deletes it.
	stale := filepath.Join(ws, ".fetch-123")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := cli("fetch", "--json"); err != nil || strings.TrimSpace(out) != `{
  "fetches": []
}` {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the fetch folder stays: %v", err)
	}

	fake := fakes.NewPrometheus(t)
	out, err := cli("connections", "add", "prometheus", "--name", "Prom", "--json")
	var added addResult
	if jsonErr := json.Unmarshal([]byte(out), &added); jsonErr != nil || added.ID == "" || added.Name != "Prom" || len(added.Checks) == 0 {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := cli("connections", "set", "Prom", "url", fake.Server.URL); err != nil ||
		!strings.Contains(out, "Changed url of Prom.") || !strings.Contains(out, `Run "ccd connections test Prom" to test the changed connection.`) {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := cli("connections", "set", "Prom", "url", fake.Server.URL); err != nil || !strings.HasPrefix(out, "No change.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := cli("connections", "test", "Prom"); err != nil || strings.Contains(out, "Failed") {
		t.Fatalf("got %v: %s", err, out)
	}

	// A file of queries names the query and the field that is wrong.
	queries := filepath.Join(t.TempDir(), "q.yaml")
	if err := os.WriteFile(queries, []byte("- label: x\n  metric: cpu_utilization_pct\n  expr: up\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cli("connections", "set", "Prom", "queries", "@"+queries); exitCode(err) != exitUsage || !strings.Contains(err.Error(), `Query 1 in `+queries+` has the field "expr"`) {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "set", "Prom", "queries", "@nofile.yaml"); err == nil || err.Error() != "The file nofile.yaml does not exist. Check the path" {
		t.Fatalf("got %v", err)
	}

	// /dev/null is not a terminal, so the command reads it and finds no secret.
	devNull := func(cmd *cobra.Command) {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		cmd.SetIn(f)
	}
	if _, _, err := runWith(t, ctx, devNull, "connections", "set-secret", "Prom", "--workspace", ws); exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "Standard input has no secret.") {
		t.Fatalf("got %v", err)
	}
	token := func(cmd *cobra.Command) { cmd.SetIn(strings.NewReader("tok-123\n")) }
	out, errOut, err := runWith(t, ctx, token, "connections", "set-secret", "Prom", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Stored the secret of Prom in secrets.yaml.") ||
		!strings.Contains(errOut, "Prom uses no sign-in, so the tool does not send this secret. Set auth to basic or bearer") {
		t.Fatalf("got %v: %s %s", err, out, errOut)
	}
	out, err = cli("connections", "show", "Prom")
	for _, want := range []string{"Type             prometheus (Prometheus)", "Address          " + fake.Server.URL, "Queries          3 queries", "Secret           set, in secrets.yaml", "Sign-in          None"} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("got %v: %s, want %q", err, out, want)
		}
	}

	// The same name two times fetches one time.
	out, err = cli("fetch", "Prom", "prom")
	if err != nil || strings.Count(out, "Prom: ") != 1 {
		t.Fatalf("got %v: %s", err, out)
	}

	k8s := fakes.NewKubernetes(t)
	t.Setenv("KUBECONFIG", k8s.Kubeconfig(t))
	if _, err := cli("connections", "add", "kubernetes"); err != nil {
		t.Fatal(err)
	}
	if _, err := runIn(t, "x", "connections", "set-secret", "Kubernetes", "--workspace", ws); exitCode(err) != exitUsage || err.Error() != "A Kubernetes connection has no secret" {
		t.Fatalf("got %v", err)
	}
	if out, err := cli("connections", "show", "Kubernetes"); err != nil || !strings.Contains(out, "Kubeconfig  $KUBECONFIG or ~/.kube/config") {
		t.Fatalf("got %v: %s", err, out)
	}

	out, err = cli("connections", "delete", "Prom", "--json")
	var deleted deleteResult
	if jsonErr := json.Unmarshal([]byte(out), &deleted); err != nil || jsonErr != nil || deleted.ID != added.ID || deleted.Name != "Prom" || !deleted.Deleted {
		t.Fatalf("got %v: %s", err, out)
	}
}

// Ctrl+C cancels the fetch that runs. The fetch deletes its files and the command exits with the code 5.
func TestStoppedFetchCancelsTheJob(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	ws := t.TempDir()
	cli := func(args ...string) (string, error) {
		return run(t, context.Background(), append(args, "--workspace", ws)...)
	}
	fake := fakes.NewPrometheus(t)
	if _, err := cli("connections", "add", "prometheus"); err == nil {
		t.Fatal("the test of the default address passed")
	}
	if _, err := cli("connections", "set", "Prometheus", "url", fake.Server.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := cli("connections", "test", "Prometheus"); err != nil {
		t.Fatal(err)
	}
	fake.SetDelay(5 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Second, cancel)
	if _, err := run(t, ctx, "fetch", "--workspace", ws); exitCode(err) != exitConnection || err.Error() != "Cancelled the fetch of Prometheus. The fetch writes no data" {
		t.Fatalf("got %v", err)
	}
	entries, err := os.ReadDir(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".fetch-") {
			t.Fatalf("the fetch left %s", e.Name())
		}
	}
}

func TestFetchTargets(t *testing.T) {
	all := []api.Connection{
		{ID: "1", Name: "Prometheus", Ready: true, Available: true},
		{ID: "2", Name: "Docker", Ready: true, Reason: "Needs a server on 127.0.0.1."},
		{ID: "3", Name: "Kubernetes"},
	}
	targets, skipped, err := fetchTargets(all, nil)
	if err != nil || len(targets) != 1 || targets[0].ID != "1" || len(skipped) != 2 || skipped[0].ID != "2" || skipped[1].ID != "3" {
		t.Fatalf("got %v %v %v", targets, skipped, err)
	}
	if got := skipReason(skipped[1]); got != "Not tested. Run ccd connections test Kubernetes." {
		t.Fatalf("got %q", got)
	}
	tested := time.Now()
	if got := skipReason(api.Connection{Name: "AWS billing", TestedAt: &tested}); got != "The last test failed. Run ccd connections test 'AWS billing'." {
		t.Fatalf("got %q", got)
	}
	targets, _, err = fetchTargets(all, []string{"docker", "Docker", "2"})
	if err != nil || len(targets) != 1 {
		t.Fatalf("got %v %v", targets, err)
	}
	if readyText(all[1]) != "no, needs a server on 127.0.0.1" {
		t.Fatalf("got %q", readyText(all[1]))
	}
}

func TestPeriodText(t *testing.T) {
	zone := time.FixedZone("EET", 2*3600)
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		from, to time.Time
		want     string
	}{
		{day(9, 9), day(11, 8), " from Sep 9 to Nov 7"},
		{day(11, 7), day(11, 8), " on Nov 7"},
		{day(11, 7).Add(9*time.Hour + 45*time.Minute), day(11, 8).Add(8 * time.Hour), " from Nov 7, 11:45 to Nov 8, 10:00"},
	} {
		if got := periodText(c.from, c.to, zone); got != c.want {
			t.Errorf("%v-%v: got %q, want %q", c.from, c.to, got, c.want)
		}
	}
}

func TestFetchSummaryHasTheProblemsOfTheImports(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	r := fetchResult{Connection: "OpenCost", Fetch: &api.FetchRun{
		Rows:    map[string]int64{"billing": 12},
		Notes:   []string{"The fetch continues at the next run."},
		Imports: []api.FetchImport{{Problems: []string{"2 cost records have an error. The import skips them."}}},
	}}
	printFetch(cmd, api.Connection{Name: "OpenCost"}, r, time.UTC)
	want := "OpenCost: 12 cost records.\n  The fetch continues at the next run.\n  2 cost records have an error. The import skips them.\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

func TestFetchSummarySaysNoNewDataOneTime(t *testing.T) {
	for _, notes := range [][]string{nil, {connectors.NoNewData}} {
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		printFetch(cmd, api.Connection{Name: "Prom"}, fetchResult{Connection: "Prom", Fetch: &api.FetchRun{Notes: notes}}, time.UTC)
		if out.String() != "Prom: No new data.\n" {
			t.Errorf("notes %v: got %q", notes, out.String())
		}
	}
}

func TestCLIFixNamesTheCommand(t *testing.T) {
	none := api.Connection{Name: "Prom", Config: map[string]any{"auth": "none"}}
	bearer := api.Connection{Name: "Prom", Config: map[string]any{"auth": "bearer"}}
	if got := cliFix(none, httpclient.FixAddSecret); !strings.Contains(got, `"ccd connections set Prom auth bearer"`) {
		t.Errorf("got %q", got)
	}
	for _, fix := range []string{httpclient.FixAddSecret, httpclient.FixStorePassword, httpclient.FixStoreToken} {
		if got := cliFix(bearer, fix); got != `Run "ccd connections set-secret Prom", then test again.` {
			t.Errorf("%q: got %q", fix, got)
		}
	}
	kube := api.Connection{Name: "Kube"}
	if got := cliFix(kube, kubernetes.FixNoKubeconfig); got != `Run "ccd connections set Kube kubeconfig PATH" with the path of your kubeconfig file.` {
		t.Errorf("got %q", got)
	}
	if got := cliFix(kube, kubernetes.FixNoAccess); !strings.Contains(got, "ClusterRole") {
		t.Errorf("got %q", got)
	}
	if got := cliFix(bearer, "Try again later."); got != "Try again later." {
		t.Errorf("got %q", got)
	}
}

func TestStepsTextShowsTheTextToCopy(t *testing.T) {
	setup := api.ConnectorSetup{Steps: []api.SetupStep{
		{Text: "For an IAM user, use this command:", Copy: "aws iam put-user-policy \\\n  --user-name ccd"},
		{Text: "Run aws s3 ls.", Copy: "aws s3 ls"},
		{Text: "Open the console."},
	}}
	want := "1. For an IAM user, use this command:\n   aws iam put-user-policy \\\n     --user-name ccd\n2. Run aws s3 ls.\n3. Open the console.\n"
	if got := stepsText(setup); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFieldTextShowsOptionLabelsAndUnits(t *testing.T) {
	for _, tc := range []struct {
		field api.ConnectorField
		value any
		want  string
	}{
		{api.ConnectorField{Name: "auth", Type: connectors.FieldSelect}, "access_key", "Access key"},
		{api.ConnectorField{Name: "history_months", Type: connectors.FieldNumber}, float64(3), "3 months"},
		{api.ConnectorField{Name: "query_limit_gb", Type: connectors.FieldNumber}, nil, "-"},
		{api.ConnectorField{Name: "prefix", Type: connectors.FieldText}, "key", "key"},
	} {
		if got := fieldText(tc.field, tc.value); got != tc.want {
			t.Errorf("%s %v: got %q, want %q", tc.field.Name, tc.value, got, tc.want)
		}
	}
}

// A fetch that ended before Ctrl+C gives its result with the error, so that the command prints its result line.
func TestStopAfterTheEndOfTheFetchGivesTheResult(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case api.Prefix + "/jobs/j1/cancel":
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(api.Problem{Status: http.StatusConflict, Detail: "The job has ended."})
		case api.Prefix + "/jobs/j1":
			_ = json.NewEncoder(w).Encode(api.Job{ID: "j1", Status: domain.JobSucceeded, FetchRunID: "f1"})
		case api.Prefix + "/connections/c1/fetches":
			_ = json.NewEncoder(w).Encode(api.FetchList{Fetches: []api.FetchRun{{ID: "f1", Notes: []string{"No new data."}}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	c := &client{base: "http://" + directHost, host: directHost, http: &http.Client{Transport: handlerTransport{handler}}}
	r, err := cancelFetch(c, api.Connection{ID: "c1", Name: "Prometheus"}, "j1")
	if exitCode(err) != exitConnection || err.Error() != "Stopped the command. The fetch of Prometheus ended before the stop" {
		t.Fatalf("got %v", err)
	}
	if r.Connection != "Prometheus" || r.Fetch == nil || r.Fetch.ID != "f1" || r.Error != nil {
		t.Fatalf("got %+v", r)
	}
}
