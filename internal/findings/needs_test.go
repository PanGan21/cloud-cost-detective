package findings

import (
	"context"
	"slices"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
)

// The need kubernetes is available only with the CPU requests, the CPU usage, and allocated cost (section 5.4.3).
func TestKubernetesNeedsAllocatedCost(t *testing.T) {
	ts := newTestService(t)
	ctx := context.Background()
	in := ingest.New(ts.store)
	commit := func(name, body string) {
		t.Helper()
		got, err := in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		none := func(int, string) {}
		if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
			t.Fatal(err)
		}
		if err := in.Validate(ctx, got.Import.ID, none); err != nil {
			t.Fatal(err)
		}
		if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
			t.Fatal(err)
		}
	}
	has := func() bool {
		t.Helper()
		needs, err := ts.available(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(needs, domain.NeedKubernetes)
	}
	const head = "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,ChargeCategory,x_CostKind\n"
	commit("bill.csv", head+"2026-09-01,5,5,USD,Kubernetes,Kubernetes,prod-eks,checkout,usage,actual\n")
	commit("metrics.csv", "ResourceId,Timestamp,MetricName,Value\n"+
		"checkout,2026-09-01T10:00:00Z,k8s_cpu_request_cores,4\ncheckout,2026-09-01T10:00:00Z,k8s_cpu_usage_cores,1\n")
	if has() {
		t.Fatal("samples with no allocated cost must not give the need kubernetes")
	}
	commit("allocated.csv", head+"2026-09-01,5,5,USD,Kubernetes,Kubernetes,prod-eks,checkout,usage,allocated\n")
	if !has() {
		t.Fatal("samples with allocated cost must give the need kubernetes")
	}
}
