package ingest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// BenchmarkMetricsImport measures the import of 1 million metric samples. The target is less than 30 seconds (section 10.5).
func BenchmarkMetricsImport(b *testing.B) {
	var text strings.Builder
	text.WriteString("ResourceId,Timestamp,MetricName,Value,Unit,Labels\n")
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i := range 1_000_000 {
		fmt.Fprintf(&text, "i-%d:9100,%s,cpu_utilization_pct,%d.5,percent,job=node\n", i%500, start.Add(time.Duration(i/500)*time.Minute).Format(time.RFC3339), i%100)
	}
	data := []byte(text.String())
	for b.Loop() {
		in, _ := newTestIngester(b)
		ctx := context.Background()
		got, err := in.ReceiveFiles(ctx, domain.InputUpload, "m.csv", map[string][]byte{"m.csv": data})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
			b.Fatal(err)
		}
		if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
			b.Fatal(err)
		}
		if err := in.Commit(ctx, got.Import.ID, "", noProgress); err != nil {
			b.Fatal(err)
		}
	}
}
