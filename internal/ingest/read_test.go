package ingest

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func readAll(t *testing.T, db *sql.DB, name string, data []byte) ([]string, [][]string, []int64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, ok := formatOf(name)
	if !ok {
		t.Fatalf("%s has no supported format", name)
	}
	r, err := openReader(context.Background(), db, path, name, f)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var rows [][]string
	var lines []int64
	for {
		values, line, err := r.Next()
		if errors.Is(err, io.EOF) {
			return r.Header(), rows, lines
		}
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, values)
		lines = append(lines, line)
	}
}

func utf16LE(s string) []byte {
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xFE})
	for _, u := range utf16.Encode([]rune(s)) {
		_ = binary.Write(&b, binary.LittleEndian, u)
	}
	return b.Bytes()
}

func gzipped(t *testing.T, s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCSVEncodingsAndDelimiters(t *testing.T) {
	for name, c := range map[string]struct {
		file string
		data []byte
	}{
		"comma":     {"a.csv", []byte("cost,service\n1.5,Café\n")},
		"semicolon": {"a.csv", []byte("cost;service\n1.5;Café\n")},
		"tab":       {"a.csv", []byte("cost\tservice\n1.5\tCafé\n")},
		"utf-8 bom": {"a.csv", append([]byte{0xEF, 0xBB, 0xBF}, []byte("cost,service\n1.5,Café\n")...)},
		"utf-16":    {"a.csv", utf16LE("cost,service\r\n1.5,Café\r\n")},
		"latin-1":   {"a.csv", []byte("cost,service\n1.5,Caf\xe9\n")},
		"gzip":      {"a.csv.gz", gzipped(t, "cost,service\n1.5,Café\n")},
		"preamble":  {"a.csv", []byte("Billing report\n\ncost,service\n1.5,Café\n")},
	} {
		header, rows, _ := readAll(t, nil, c.file, c.data)
		if !slices.Equal(header, []string{"cost", "service"}) || len(rows) != 1 || !slices.Equal(rows[0], []string{"1.5", "Café"}) {
			t.Errorf("%s: got header %q and rows %q", name, header, rows)
		}
	}
}

func TestCSVRowNumbersAreFileLines(t *testing.T) {
	_, _, lines := readAll(t, nil, "a.csv", []byte("a,b\n1,2\n\"multi\nline\",3\n4,5\n"))
	if !slices.Equal(lines, []int64{2, 3, 5}) {
		t.Fatalf("got lines %v", lines)
	}
}

func TestRepeatedAndEmptyHeaderNames(t *testing.T) {
	header, _, _ := readAll(t, nil, "a.csv", []byte("cost,cost, ,x\n1,2,3,4\n"))
	if !slices.Equal(header, []string{"cost", "cost (2)", "Column 3", "x"}) {
		t.Fatalf("got %q", header)
	}
}

func TestEmptyFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.csv")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openCSV(path, "empty.csv", false); err == nil {
		t.Fatal("no error")
	}
}

func TestParquetFile(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	path := filepath.Join(t.TempDir(), "billing.parquet")
	q := `COPY (SELECT * FROM (VALUES
			(TIMESTAMPTZ '2026-09-01 07:00:00+00', CAST(12.5 AS DECIMAL(10, 2)), 'USD', MAP {'env': 'prod'}),
			(TIMESTAMPTZ '2026-09-02 07:00:00+00', CAST(-1 AS DECIMAL(10, 2)), 'USD', MAP {'env': 'dev'})
		) v(ChargePeriodStart, BilledCost, BillingCurrency, Tags)) TO ` + sqlString(path) + ` (FORMAT parquet)`
	if _, err := db.ExecContext(ctx, q); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	header, rows, lines := readAll(t, db, "billing.parquet", data)
	if !slices.Equal(header, []string{"ChargePeriodStart", "BilledCost", "BillingCurrency", "Tags"}) || len(rows) != 2 {
		t.Fatalf("got %q, %q", header, rows)
	}
	if !slices.Equal(rows[0], []string{"2026-09-01 07:00:00+00", "12.50", "USD", `{"env":"prod"}`}) || !slices.Equal(lines, []int64{1, 2}) {
		t.Fatalf("got %q, lines %v", rows[0], lines)
	}
	tv, ok := dateParser{}.parse(rows[0][0], mustZone(t, "America/Los_Angeles"))
	if !ok || tv.date.String() != "2026-09-01" {
		t.Fatalf("the Parquet time %q is not readable: %+v", rows[0][0], tv)
	}
}

func TestTableRejectsRowsWithExtraValuesAndSkipsEmptyRows(t *testing.T) {
	in, _ := newTestIngester(t)
	text := header +
		"2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,,extra\n" +
		",,,,,,,,,,,\n" +
		"2026-09-02,2,2,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	imp := receiveCSV(t, in, "extra.csv", text, "UTC")
	if imp.RowsRejected != 1 || imp.RowsNew != 1 {
		t.Fatalf("got %d rejected and %d new", imp.RowsRejected, imp.RowsNew)
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestProposalFromHeaderNames(t *testing.T) {
	m := proposeFromHeader([]string{"Usage Date", "Cost", "Currency", "Product Name", "Account ID", "Resource ID", "tag:env", "Region"}, domain.KindBilling)
	got := map[string]string{}
	for _, f := range m.Fields {
		if f.ColumnPrefix != "" {
			got[string(f.Field)] = f.ColumnPrefix + "*"
			continue
		}
		got[string(f.Field)] = f.Columns[0]
	}
	want := map[string]string{
		"ChargePeriodStart": "Usage Date", "BilledCost": "Cost", "BillingCurrency": "Currency", "ServiceName": "Product Name",
		"BillingAccountId": "Account ID", "ResourceId": "Resource ID", "RegionId": "Region", "Tags": "tag:*",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q", k, got[k], v)
		}
	}
	if m.Validate() != nil {
		t.Fatalf("the proposal is not valid: %v", m.Validate())
	}
}

func TestProposalPrefersAFittingProfile(t *testing.T) {
	_, store := newTestIngester(t)
	profiles, err := store.ListProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	columns := []string{"ChargePeriodStart", "BilledCost", "BillingCurrency", "ServiceName", "x_LineItemId"}
	m, id := propose(profiles, columns, domain.KindBilling)
	if id != "generic" || len(m.Fields) != 5 {
		t.Fatalf("got profile %q with %d fields", id, len(m.Fields))
	}
	_, id = propose(profiles, []string{"date", "cost", "currency", "service"}, domain.KindBilling)
	if id != "" {
		t.Fatalf("got profile %q for a file that no profile fits", id)
	}
}

func TestProposalPrefersTheBuiltInProfileWhenAUserProfileAddsNothing(t *testing.T) {
	_, store := newTestIngester(t)
	profiles, err := store.ListProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var generic storage.MappingProfile
	for _, p := range profiles {
		if p.ID == "generic" {
			generic = p
		}
	}
	columns := []string{"ChargePeriodStart", "BilledCost", "BillingCurrency", "ServiceName"}
	copyOf := storage.MappingProfile{ID: "copy", Name: "My AWS FOCUS EUR", Mapping: generic.Mapping}
	// The user profile comes first, so the order of the list does not decide.
	if _, id := propose(append([]storage.MappingProfile{copyOf}, profiles...), columns, domain.KindBilling); id != "generic" {
		t.Fatalf("got profile %q, want the built-in profile that reads the file the same way", id)
	}
	other := generic.Mapping
	other.SourceTimeZone = "Europe/Vienna"
	own := storage.MappingProfile{ID: "own", Name: "Vienna export", Mapping: other}
	if _, id := propose(append(profiles, own), columns, domain.KindBilling); id != "own" {
		t.Fatalf("got profile %q, want the user profile with its own time zone", id)
	}
}

func TestLatin1AndWindows1252HeadersAreText(t *testing.T) {
	header, rows, _ := readAll(t, nil, "a.csv", []byte("co\xfbt,\x80 \x93name\x94\n1,x\n"))
	if !slices.Equal(header, []string{"coût", "€ “name”"}) || len(rows) != 1 {
		t.Fatalf("got header %q and rows %q", header, rows)
	}
}
