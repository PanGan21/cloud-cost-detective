package ingest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// receiveFile receives a file of testdata/realworld, accepts the proposed mapping with the constants, and validates it.
func receiveFile(t *testing.T, in *Ingester, name string, constants map[domain.BillingField]string) storage.Import {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "realworld", name))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: data})
	if err != nil {
		t.Fatal(err)
	}
	m := *got.Import.Mapping
	for f, v := range constants {
		m.Fields = append(m.Fields, domain.FieldMapping{Field: f, Constant: v})
	}
	if _, err := in.SetMapping(ctx, got.Import.ID, m, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	imp, err := in.store.GetImport(ctx, got.Import.ID)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

func fieldProblem(imp storage.Import, code domain.ProblemCode, f domain.BillingField) (storage.Problem, bool) {
	for _, p := range imp.Validation.Problems {
		if p.Code == code && p.Field == f {
			return p, true
		}
	}
	return storage.Problem{}, false
}

// FOCUS files of the FinOps Foundation and of Azure import all rows. The totals are the sums that DuckDB gives for
// the raw files, with NULL as empty. The tool keeps 10 decimals of each amount, so the Azure FOCUS 1.0 sums
// 0.459821876649 and 21.098821876649 end in 7.
func TestRealFOCUSFilesImportAllRows(t *testing.T) {
	for _, c := range []struct {
		file, from, to    string
		effective, billed string
	}{
		{"focus-1.0-sample.csv", "2024-09-01", "2024-10-31", "-1.4319511860", "0.5512263321"},
		{"azure-focus-1.0.csv", "2024-06-01", "2024-06-30", "0.4598218767", "21.0988218767"},
		{"azure-focus-1.0-preview.csv", "2024-06-01", "2024-06-30", "1.0805868100", "21.7195868100"},
	} {
		t.Run(c.file, func(t *testing.T) {
			in, store := newTestIngester(t)
			imp := receiveFile(t, in, c.file, nil)
			if imp.Kind != domain.KindBilling {
				t.Fatalf("got kind %s, want billing", imp.Kind)
			}
			if imp.RowsRejected != 0 {
				t.Fatalf("got %d rejected rows: %+v", imp.RowsRejected, imp.Validation.Problems)
			}
			if err := in.Commit(context.Background(), imp.ID, "", noProgress); err != nil {
				t.Fatal(err)
			}
			effective := summary(t, store, c.from, c.to, domain.MeasureEffective)
			billed := summary(t, store, c.from, c.to, domain.MeasureBilled)
			if len(effective) != 1 || effective["USD/actual"] != c.effective || billed["USD/actual"] != c.billed {
				t.Fatalf("got effective %v and billed %v, want %s and %s", effective, billed, c.effective, c.billed)
			}
		})
	}
}

// The FOCUS sample data writes NULL for each empty value. One line names it, and the rows keep their tags and costs.
func TestNULLTextIsEmpty(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := receiveFile(t, in, "focus-1.0-sample.csv", nil)
	var notes int
	for _, p := range imp.Validation.Problems {
		if p.Code == domain.ProblemNullAsEmpty {
			notes++
			if p.Level != domain.LevelInfo || p.Message != "The file writes empty values as NULL. The tool reads them as empty." || len(p.Examples) != 0 {
				t.Errorf("got %+v", p)
			}
		}
	}
	if notes != 1 {
		t.Fatalf("got %d lines about NULL, want 1: %+v", notes, imp.Validation.Problems)
	}
	if _, ok := fieldProblem(imp, domain.ProblemValueIgnored, domain.FieldTags); ok {
		t.Errorf("NULL tags must be no tags, not a value that the tool ignores")
	}
}

func TestNULLTextInAnyCaseIsEmpty(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ConsumedQuantity,Tags,ResourceName\n" +
		"2026-09-01,1,USD,Compute,aws,a1,NULL,null,Nullable\n" +
		"2026-09-02,2,USD,Compute,aws,a1, Null ,\"NULL\",web\n" +
		"2026-09-03,3,USD,Compute,aws,a1,4,,web\n"
	imp := receiveCSV(t, in, "nulls.csv", text, "UTC")
	if imp.RowsRejected != 0 {
		t.Fatalf("got %+v", imp.Validation.Problems)
	}
	p, ok := fieldProblem(imp, domain.ProblemNullAsEmpty, "")
	if !ok || p.RowCount != 2 {
		t.Fatalf("got %+v", imp.Validation.Problems)
	}
	if imp.Columns[8].Samples[0] != "Nullable" {
		t.Errorf("a value that only starts with NULL must stay: %v", imp.Columns[8].Samples)
	}
}

// The Azure FOCUS 1.0-preview export writes On-Demand and Commitment-Based. They are the FOCUS 1.0 values standard and committed.
func TestAzureFOCUSPreviewPricingCategories(t *testing.T) {
	in, store := newTestIngester(t)
	imp := receiveFile(t, in, "azure-focus-1.0-preview.csv", nil)
	if _, ok := fieldProblem(imp, domain.ProblemValueIgnored, domain.FieldPricingCategory); ok {
		t.Fatalf("got %+v", imp.Validation.Problems)
	}
	var committed int
	err := store.DB().QueryRowContext(context.Background(),
		"SELECT count(*) FROM staged_row WHERE import_id = ? AND pricing_category = 'committed'", imp.ID).Scan(&committed)
	if err != nil {
		t.Fatal(err)
	}
	if committed != 10 {
		t.Fatalf("got %d committed rows, want the 10 Commitment-Based rows", committed)
	}
}

// A native Azure cost export has dates such as 09/21/2023 and tags with no braces. The message says how to export a
// file that the tool reads.
func TestNativeAzureExportGivesTheFix(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := receiveFile(t, in, "azure-ea-actual-cost.csv", map[domain.BillingField]string{domain.FieldProviderName: "Microsoft"})
	p, ok := fieldProblem(imp, domain.ProblemDateInvalid, domain.FieldChargePeriodStart)
	if !ok || p.RowCount != imp.RowsRejected || imp.RowsRejected == 0 {
		t.Fatalf("got %d rejected, %+v", imp.RowsRejected, imp.Validation.Problems)
	}
	for _, want := range []string{"2026-09-01", "For Azure, export the type Cost and usage (FOCUS)."} {
		if !strings.Contains(p.Message, want) {
			t.Errorf("got %q, want %q in it", p.Message, want)
		}
	}
	if _, ok := fieldProblem(imp, domain.ProblemValueInvalid, domain.FieldTags); ok {
		t.Errorf("tags that the tool cannot read must not reject a row: %+v", imp.Validation.Problems)
	}
}

// A BigQuery download of the billing export table has nested columns. The import stops at once with the fix.
func TestNestedBigQueryColumnsStopTheImport(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "billing_account_id,service,sku,usage_start_time,project,labels,cost,currency\n" +
		"0A1B2C-3D4E5F-6A7B8C,\"{\n  \"\"id\"\": \"\"C7E2-9256-1C43\"\",\n  \"\"description\"\": \"\"Vertex AI\"\"\n}\",\"{\"\"id\"\": \"\"x\"\"}\"," +
		"2026-09-01 18:00:00 UTC,\"{\"\"id\"\": \"\"p1\"\"}\",\"[]\",0.05,USD\n"
	_, err := in.ReceiveFiles(context.Background(), domain.InputUpload, "bq.csv", map[string][]byte{"bq.csv": []byte(text)})
	var e *domain.Error
	if !errors.As(err, &e) || !strings.Contains(e.Error(), `"service" holds nested data`) || !strings.Contains(e.Fix, "flat columns") {
		t.Fatalf("got %v", err)
	}
	entries, err := os.ReadDir(in.store.ArchiveDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the archive keeps %d entries", len(entries))
	}
}

// The error of a Parquet file names the file, not its copy in the archive.
func TestEmptyParquetErrorNamesTheFile(t *testing.T) {
	in, _ := newTestIngester(t)
	_, err := in.ReceiveFiles(context.Background(), domain.InputUpload, "empty.parquet", map[string][]byte{"empty.parquet": {}})
	if err == nil || !strings.Contains(err.Error(), "empty.parquet") || strings.ContainsAny(err.Error(), "/\n") || strings.Contains(err.Error(), "file-1") {
		t.Fatalf("got %v", err)
	}
}
