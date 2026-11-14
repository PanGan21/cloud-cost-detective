//go:build fakecloud

package connectors_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azurecostapi"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// The build tag fakecloud makes the Azure cost totals send the queries to CCD_FAKE_CLOUD_URL. The fake az in PATH
// gives the token, as for the Azure billing export.
func TestAzureCostTotalsFetchThroughTheFakeCloud(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	t.Setenv(secrets.StoreEnvVar, "file")
	calls := fakes.AzureCLI(t, false, now.Add(time.Hour))
	fake := fakes.NewCostManagement(t)
	t.Setenv("CCD_FAKE_CLOUD_URL", fake.Server.URL)
	w := openWorkspace(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := connectors.New(connectors.Options{
		Store: w.store, Ingest: w.in, Jobs: w.queue, Secrets: secrets.New(w.store.Dir()),
		Connectors: []connectors.Connector{azurecostapi.New(log)},
		Analyze:    func(context.Context, *jobs.Run) error { return nil }, Local: true, Log: log,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	name := "Azure cost totals"
	v, err := s.Create(ctx, connectors.Input{Connector: azurecostapi.ID, Name: &name,
		Config: map[string]any{"scope": fakes.AzureMCAScope, "auth": azurecostapi.AuthAzureCLI}})
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.Fetch(ctx, v.ID, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.queue.Wait(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	runs, err := w.store.ListFetchRuns(ctx, v.ID, 1)
	if err != nil || len(runs) != 1 || runs[0].Status != domain.JobSucceeded || len(runs[0].ImportIDs) == 0 {
		t.Fatalf("got %+v, %v", runs, err)
	}
	for _, id := range runs[0].ImportIDs {
		imp, err := w.store.GetImport(ctx, id)
		if err != nil || imp.State != domain.ImportCommitted {
			t.Fatalf("import %s: %+v, %v", id, imp, err)
		}
	}
	if len(fake.Queries()) == 0 {
		t.Fatal("the fake Cost Management got no query")
	}
	totals, err := w.store.PartitionTotals(ctx, []storage.PartitionKey{{Provider: "Microsoft", BillingAccountID: "AB12-CD34-EF5-GH6",
		BillingPeriodStart: domain.DateOf(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))}})
	if err != nil || len(totals) != 1 || totals[0].Amount.Round(2).String() != "10.40" {
		t.Fatalf("October: %+v, %v", totals, err)
	}
	b, err := os.ReadFile(calls)
	if err != nil || !strings.Contains(string(b), "account get-access-token --resource https://management.azure.com/") {
		t.Fatalf("az calls %q, %v", b, err)
	}
}
