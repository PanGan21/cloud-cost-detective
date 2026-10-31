package ingest

import (
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// A metric value above 1e15 is an error row. The message does not repeat the value.
func TestMetricValueAboveTheLimitIsRejected(t *testing.T) {
	in, _ := newTestIngester(t)
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	imp := receiveCSV(t, in, "m.csv", `ResourceId,Timestamp,MetricName,Value,Unit
i-web-2,2026-09-01T00:00:00Z,log_ingested_bytes,2000000000000000,bytes
i-web-2,2026-09-01T01:00:00Z,log_ingested_bytes,-2e300,bytes
i-web-2,2026-09-01T02:00:00Z,log_ingested_bytes,1000000000000000,bytes
`, "UTC")
	p := problemOf(imp, domain.ProblemValueTooLarge)
	if imp.RowsRejected != 2 || imp.RowsNew != 1 || p == nil || p.RowCount != 2 || p.Level != domain.LevelError ||
		!strings.HasPrefix(p.Message, "The value is too large.") || strings.Contains(p.Message, "2000000000000000") {
		t.Fatalf("got %d rejected, %d new, problem %+v", imp.RowsRejected, imp.RowsNew, p)
	}
}
