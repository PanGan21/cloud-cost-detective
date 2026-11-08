package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/docs/permissions"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func TestEachConnectorHasAPolicy(t *testing.T) {
	for _, c := range builtInConnectors(slog.Default()) {
		if _, err := fs.Stat(permissions.Files(), connectors.PolicyFile(c.ID())); err != nil {
			t.Errorf("%s: %v", c.ID(), err)
		}
	}
}

func TestConnectionsAndFetchInTheCLI(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if out, err := cli("connections"); err != nil || !strings.Contains(out, "No connections yet.") {
		t.Fatalf("got %v: %s", err, out)
	}
	// Nothing answers at the default address, so the test after the add fails.
	if out, err := cli("connections", "add", "prometheus", "--name", "Prom"); exitCode(err) != exitConnection || !strings.Contains(out, "Added the connection Prom.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("connections", "set", "Prom", "url", "http://user:pw@127.0.0.1:1"); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), "The address must not contain a user name or a password.") || strings.Contains(err.Error(), "pw") {
		t.Fatalf("got %v", err)
	}
	if _, err := cli("connections", "set", "Prom", "nosuch", "x"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "The fields are: name, interval_hours, url") {
		t.Fatalf("got %v", err)
	}
	// The command changes one field, so the fix tells the user to add the user name first.
	if _, err := cli("connections", "set", "Prom", "auth", "basic"); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), `A sign-in with a password needs a user name. Add the user name, for example "ccd connections set Prom username USER".`) {
		t.Fatalf("got %v", err)
	}
	fake := fakes.NewPrometheus(t)
	if _, err := cli("connections", "set", "Prom", "url", fake.Server.URL); err != nil {
		t.Fatal(err)
	}
	out, err := cli("connections", "test", "Prom")
	if err != nil || !strings.Contains(out, "Passed: Connected to Prometheus at ") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = cli("connections", "show", "prom")
	if err != nil || !strings.Contains(out, "Secret variable") || !strings.Contains(out, "CCD_SECRET_CONNECTION_") || !strings.Contains(out, "Ready            yes") {
		t.Fatalf("got %v: %s", err, out)
	}
	fake.SetStatus(http.StatusUnauthorized)
	if _, err := cli("fetch", "Prom"); exitCode(err) != exitConnection {
		t.Fatalf("a failed fetch: got %v", err)
	}
	fake.SetStatus(0)
	out, err = cli("fetch")
	if err != nil || !strings.HasPrefix(out, "Prom: ") || !strings.Contains(out, " samples from ") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("imports"); err != nil || !strings.Contains(out, "prometheus-") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("connections", "delete", "Prom"); err != nil || !strings.Contains(out, "Its imports stay.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("connections"); err != nil || !strings.Contains(out, "No connections yet.") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestConnectorsInTheCLI(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	// The sample data makes the analysis run of a fetch take longer than the end of the command.
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}

	// The default kubeconfig is the file of $KUBECONFIG, so the test after the add reads the fake.
	k8s := fakes.NewKubernetes(t)
	t.Setenv("KUBECONFIG", k8s.Kubeconfig(t))
	if out, err := cli("connections", "add", "kubernetes"); err != nil || !strings.Contains(out, "Added the connection Kubernetes.") || !strings.Contains(out, "Passed: ") {
		t.Fatalf("got %v: %s", err, out)
	}

	oc := fakes.NewOpenCost(t)
	if out, err := cli("connections", "add", "opencost", "--name", "Costs"); exitCode(err) != exitConnection || !strings.Contains(out, "Added the connection Costs.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("connections", "set", "Costs", "url", oc.Server.URL); err != nil {
		t.Fatal(err)
	}
	if out, err := cli("connections", "test", "Costs"); err != nil || strings.Contains(out, "Failed: ") {
		t.Fatalf("got %v: %s", err, out)
	}

	// A Docker connection gets its socket in the database, because the test after an add would read the default socket of this computer.
	d := fakes.NewDocker(t)
	addDocker(t, ws, d.Socket)
	if out, err := cli("connections", "test", "Docker"); err != nil || !strings.Contains(out, "Passed: ") {
		t.Fatalf("got %v: %s", err, out)
	}

	before := len(analysisJobs(t, ws))
	out, err := cli("fetch")
	if err != nil || !strings.Contains(out, "Kubernetes: ") || !strings.Contains(out, "Costs: ") ||
		!strings.Contains(out, "Docker: 1 sample") || !strings.Contains(out, "CPU samples start with the next fetch.") {
		t.Fatalf("got %v: %s", err, out)
	}
	// The fetches start no analysis run. The command starts one after the last fetch, and waits until it ends.
	if runs := analysisJobs(t, ws); len(runs) != before+1 || runs[0].Status != domain.JobSucceeded {
		t.Fatalf("got the analysis jobs %+v", runs)
	}

	// A failed fetch gives the exit code 5, and the command still fetches from the next connection.
	k8s.Forbid("/api/v1/nodes")
	if out, err := cli("fetch", "Kubernetes", "Docker"); exitCode(err) != exitConnection || !strings.Contains(out, "Docker: ") {
		t.Fatalf("a failed fetch: got %v: %s", err, out)
	}
}

func addDocker(t *testing.T, ws, socket string) {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	config, err := json.Marshal(map[string]string{"socket": socket})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	c := storage.Connection{ID: storage.NewID(), Connector: "docker", Name: "Docker", Config: config, IntervalHours: 1, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
}

func analysisJobs(t *testing.T, ws string) []storage.Job {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	jobs, err := store.ListJobs(ctx, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(jobs, func(j storage.Job) bool { return j.Kind != domain.JobAnalysisRun })
}

// A hint with a command quotes a connection name that a shell splits or changes, so the user can copy the command.
func TestHintsQuoteTheConnectionName(t *testing.T) {
	for name, want := range map[string]string{
		"Prom": "Prom", "prod-eks.eu_1": "prod-eks.eu_1", "Prometheus ü": "'Prometheus ü'", "Prom main": "'Prom main'",
		"it's": `'it'\''s'`, "$HOME": "'$HOME'", "": "''",
	} {
		if got := shellArg(name); got != want {
			t.Errorf("%q: got %s, want %s", name, got, want)
		}
	}
	conn := api.Connection{Name: "Prom main", Config: map[string]any{"auth": "bearer"}}
	if got := cliFix(conn, httpclient.FixStoreToken); got != `Run "ccd connections set-secret 'Prom main'", then test again.` {
		t.Fatalf("got %s", got)
	}
}
