package ingest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// latin1 encodes text with only ISO 8859-1 characters as ISO 8859-1 bytes.
func latin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, byte(r))
	}
	return out
}

func TestSemicolonFileWithDecimalCommaIsDetectedAndRead(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	text := "Date;Coût;Devise;Service;Compte\n2026-09-01;5,41;EUR;Calcul élastique;société-prod\n2026-09-02;-12;EUR;Calcul élastique;société-prod\n"
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "facture.csv", map[string][]byte{"facture.csv": latin1(text)})
	if err != nil {
		t.Fatal(err)
	}
	m := *got.Import.Mapping
	if m.DecimalSeparator != domain.DecimalComma {
		t.Fatalf("got decimal separator %q, want comma", m.DecimalSeparator)
	}
	// The French header names need a match by the user.
	m.Fields = append(m.Fields,
		domain.FieldMapping{Field: domain.FieldBilledCost, Columns: []string{"Coût"}},
		domain.FieldMapping{Field: domain.FieldBillingCurrency, Columns: []string{"Devise"}},
		domain.FieldMapping{Field: domain.FieldProviderName, Constant: "OVH"},
		domain.FieldMapping{Field: domain.FieldBillingAccountID, Columns: []string{"Compte"}})
	if _, err := in.SetMapping(ctx, got.Import.ID, m, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	imp, err := store.GetImport(ctx, got.Import.ID)
	if err != nil {
		t.Fatal(err)
	}
	if imp.RowsRejected != 0 || imp.RowsNew != 2 {
		t.Fatalf("got %d new and %d rejected rows", imp.RowsNew, imp.RowsRejected)
	}
	if err := in.Commit(ctx, imp.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	if got := summary(t, store, "2026-09-01", "2026-09-02", domain.MeasureBilled); got["EUR/actual"] != "-6.5900000000" {
		t.Fatalf("got totals %v, want -6.59 EUR", got)
	}
}

func TestDecimalCommaIsNotDetectedForPointsOrCommas(t *testing.T) {
	in, _ := newTestIngester(t)
	for name, text := range map[string]string{
		"semicolon with points":   "ChargePeriodStart;BilledCost;BillingCurrency;ServiceName\n2026-09-01;5.41;EUR;S\n",
		"comma with quoted comma": "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName\n2026-09-01,\"5,41\",EUR,S\n",
		// "1,234" can be 1234 with a thousands comma, so it proves nothing.
		"thousands comma": "ChargePeriodStart;BilledCost;BillingCurrency;ServiceName\n2026-09-01;1,234;EUR;S\n2026-09-02;12,500;EUR;S\n",
		// Only the mapped cost column decides. Another column with a comma does not.
		"comma in another column": "ChargePeriodStart;BilledCost;BillingCurrency;ServiceName;Ratio\n2026-09-01;5.41;EUR;S;0,5\n",
	} {
		got, err := in.ReceiveFiles(context.Background(), domain.InputUpload, name+".csv", map[string][]byte{name + ".csv": []byte(text)})
		if err != nil {
			t.Fatal(err)
		}
		if got.Import.Mapping.DecimalSeparator != "" {
			t.Errorf("%s: got decimal separator %q, want none", name, got.Import.Mapping.DecimalSeparator)
		}
	}
}

func TestDecimalCommaAmounts(t *testing.T) {
	m := testMapping("UTC")
	m.DecimalSeparator = domain.DecimalComma
	n, err := newNormalizer(m, testColumns)
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"5,41": "5.41", "-0,5": "-0.5", "12": "12", " 7,25 ": "7.25",
		"1.234,56": "1234.56", "1 234,5": "1234.5", "12\u00a0345": "12345", "1.234.567": "1234567",
	} {
		d, ok := n.amount(in)
		w := mustAmount(t, want)
		if !ok || d.Cmp(&w.Decimal) != 0 {
			t.Errorf("%q: got %v, %v, want %s", in, d, ok, want)
		}
	}
	// The parser does not read a decimal point, or a thousands separator outside strict groups of three.
	// Thus no value changes its meaning without a record.
	for _, in := range []string{"5.41", "1.23,5", "1234.567,5", "1,234,5", "abc", ""} {
		if _, ok := n.amount(in); ok {
			t.Errorf("%q: read as a number", in)
		}
	}
}

func mustAmount(t *testing.T, s string) domain.Decimal {
	t.Helper()
	d, ok := parseAmount(s)
	if !ok {
		t.Fatalf("%q is not a number", s)
	}
	return d
}

func TestAmountErrorGivesTheSeparatorThatFitsTheValue(t *testing.T) {
	message := func(separator, value string) string {
		m := testMapping("UTC")
		m.DecimalSeparator = separator
		n, err := newNormalizer(m, testColumns)
		if err != nil {
			t.Fatal(err)
		}
		row := make([]string, len(testColumns))
		row[0], row[2], row[4], row[5] = "2026-09-01", value, "USD", "S"
		_, issues := n.row(row)
		for _, is := range issues {
			if is.code == domain.ProblemAmountInvalid && is.field == domain.FieldBilledCost {
				return problemMessage(is.code, is.field, is.detail)
			}
		}
		t.Fatalf("%s %q: no amount error in %v", separator, value, issues)
		return ""
	}
	if got := message("", "5,41"); !strings.Contains(got, "Set the decimal separator of the mapping to comma.") {
		t.Errorf("point with 5,41: got %q", got)
	}
	if got := message(domain.DecimalComma, "5.41"); !strings.Contains(got, "Set the decimal separator of the mapping to point.") {
		t.Errorf("comma with 5.41: got %q", got)
	}
	if got := message("", "abc"); got != "Cost is not a number." {
		t.Errorf("point with abc: got %q", got)
	}
}

func TestTabFileWithDecimalCommaIsDetected(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "ChargePeriodStart\tBilledCost\tBillingCurrency\tServiceName\n2026-09-01\t1.234,56\tEUR\tS\n"
	got, err := in.ReceiveFiles(context.Background(), domain.InputUpload, "tab.csv", map[string][]byte{"tab.csv": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if got.Import.Mapping.DecimalSeparator != domain.DecimalComma {
		t.Fatalf("got decimal separator %q, want comma", got.Import.Mapping.DecimalSeparator)
	}
}

func TestDaysInUTCGetTheTimeZoneUTC(t *testing.T) {
	in, _ := newTestIngester(t)
	gcp := "usage_start_time,usage_end_time,cost,currency,service_description,billing_account_id\n"
	for name, c := range map[string]struct {
		rows, zone string
	}{
		"days in UTC":      {"2026-09-01 00:00:00 UTC,2026-09-02 00:00:00 UTC,10,EUR,S,BA\n2026-09-02T00:00:00Z,2026-09-03T00:00:00+00:00,10,EUR,S,BA\n", "UTC"},
		"hours":            {"2026-09-01 00:00:00 UTC,2026-09-01 01:00:00 UTC,10,EUR,S,BA\n", "America/Los_Angeles"},
		"Pacific midnight": {"2026-09-01T00:00:00-07:00,2026-09-02T00:00:00-07:00,10,EUR,S,BA\n", "America/Los_Angeles"},
		"no offset":        {"2026-09-01 00:00:00,2026-09-02 00:00:00,10,EUR,S,BA\n", "America/Los_Angeles"},
	} {
		got, err := in.ReceiveFiles(context.Background(), domain.InputUpload, name+".csv", map[string][]byte{name + ".csv": []byte(gcp + c.rows)})
		if err != nil {
			t.Fatal(err)
		}
		if got.Import.MappingProfileID != "google-cloud" || got.Import.Mapping.SourceTimeZone != c.zone {
			t.Errorf("%s: got profile %q with time zone %q, want %s", name, got.Import.MappingProfileID, got.Import.Mapping.SourceTimeZone, c.zone)
		}
	}
}

func TestDayThatCoversTwoDatesIsSplitNotLonger(t *testing.T) {
	m := testMapping("America/Los_Angeles")
	n, err := newNormalizer(m, testColumns)
	if err != nil {
		t.Fatal(err)
	}
	row := make([]string, len(testColumns))
	row[0], row[1], row[2], row[4], row[5] = "2026-09-01T00:00:00Z", "2026-09-02T00:00:00Z", "10", "USD", "S"
	rec, issues := n.row(row)
	if rec == nil || len(rec.Spread) != 2 {
		t.Fatalf("got %v, %v", rec, issues)
	}
	got := codes(issues)
	if !slices.Contains(got, domain.ProblemChargePeriodSplit) || slices.Contains(got, domain.ProblemChargePeriodSpread) {
		t.Fatalf("got %v, want the split information only", got)
	}
	if msg := problemMessage(domain.ProblemChargePeriodSplit, domain.FieldChargePeriodEnd, "America/Los_Angeles"); msg != "Charges of one day or less cover two dates in America/Los_Angeles. Daily totals split them." {
		t.Fatalf("got %q", msg)
	}
}

func TestRowsWithNoUsageDoNotWarnAboutUsageFields(t *testing.T) {
	m := testMapping("UTC")
	extra := []string{"sku", "quantity", "unit", "project", "region"}
	m.Fields = append(m.Fields,
		domain.FieldMapping{Field: domain.FieldSkuID, Columns: []string{"sku"}},
		domain.FieldMapping{Field: domain.FieldConsumedQuantity, Columns: []string{"quantity"}},
		domain.FieldMapping{Field: domain.FieldConsumedUnit, Columns: []string{"unit"}},
		domain.FieldMapping{Field: domain.FieldSubAccountID, Columns: []string{"project"}},
		domain.FieldMapping{Field: domain.FieldRegionID, Columns: []string{"region"}})
	columns := append(slices.Clone(testColumns), extra...)
	n, err := newNormalizer(m, columns)
	if err != nil {
		t.Fatal(err)
	}
	warnings := func(category string) []domain.BillingField {
		row := make([]string, len(columns))
		row[0], row[2], row[4], row[5], row[6] = "2026-09-01", "-1", "USD", "S", category
		rec, issues := n.row(row)
		if rec == nil {
			t.Fatalf("%s: the row is rejected: %v", category, issues)
		}
		if !slices.Contains(rec.MissingFields, domain.FieldSkuID) {
			t.Fatalf("%s: SKU is not in missing_fields", category)
		}
		var out []domain.BillingField
		for _, is := range issues {
			if is.code == domain.ProblemOptionalFieldEmpty && slices.Contains(usageFields, is.field) {
				out = append(out, is.field)
			}
		}
		return out
	}
	for _, category := range []string{"credit", "refund", "tax"} {
		if got := warnings(category); len(got) != 0 {
			t.Errorf("%s: got warnings for %v, want none", category, got)
		}
	}
	if got := warnings("usage"); len(got) != 5 {
		t.Errorf("usage: got warnings for %v, want SKU, quantity, unit, sub-account, and region", got)
	}
}

func TestProposalReadsGoogleCloudColumnNames(t *testing.T) {
	columns := []string{"usage_start_time", "cost", "currency", "service_description", "sku_description", "location_region", "label_env", "label_team"}
	m := proposeFromHeader(columns, domain.KindBilling)
	got := map[domain.BillingField]domain.FieldMapping{}
	for _, f := range m.Fields {
		got[f.Field] = f
	}
	if f := got[domain.FieldTags]; f.ColumnPrefix != "label_" || len(f.Columns) != 0 {
		t.Errorf("got tags %+v, want the prefix label_", f)
	}
	if f := got[domain.FieldRegionID]; !slices.Equal(f.Columns, []string{"location_region"}) {
		t.Errorf("got region %+v", f)
	}
	if f := got[domain.FieldSkuID]; !slices.Equal(f.Columns, []string{"sku_description"}) {
		t.Errorf("got SKU %+v", f)
	}
}

func TestBuiltInProfilesFitCloudExports(t *testing.T) {
	_, store := newTestIngester(t)
	profiles, err := store.ListProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gcp := []string{"usage_start_time", "usage_end_time", "cost", "currency", "service_description", "sku_description",
		"project_id", "billing_account_id", "location_region", "resource_name", "usage_amount", "usage_unit", "label_env"}
	m, id := propose(profiles, gcp, domain.KindBilling)
	if id != "google-cloud" || m.SourceTimeZone != "America/Los_Angeles" {
		t.Fatalf("got profile %q with time zone %q", id, m.SourceTimeZone)
	}
	sku := func(m domain.Mapping) []string {
		for _, f := range m.Fields {
			if f.Field == domain.FieldSkuID {
				return f.Columns
			}
		}
		return nil
	}
	// Without sku_id, the SKU comes from sku_description. With it, sku_id wins.
	if got := sku(m); !slices.Equal(got, []string{"sku_description"}) {
		t.Fatalf("got SKU columns %v", got)
	}
	m, _ = propose(profiles, append(slices.Clone(gcp), "sku_id"), domain.KindBilling)
	if got := sku(m); !slices.Equal(got, []string{"sku_id"}) {
		t.Fatalf("got SKU columns %v with sku_id", got)
	}
	cur := []string{"identity/LineItemId", "bill/PayerAccountId", "lineItem/UsageAccountId", "lineItem/UsageStartDate",
		"lineItem/UsageEndDate", "lineItem/UnblendedCost", "lineItem/CurrencyCode", "product/ProductName", "resourceTags/user:env"}
	m, id = propose(profiles, cur, domain.KindBilling)
	if id != "aws-cur" || m.SourceTimeZone != "UTC" {
		t.Fatalf("got profile %q with time zone %q", id, m.SourceTimeZone)
	}
}

func TestReceivePathExpandsTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "bill.csv"), []byte(header+"2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, _ := newTestIngester(t)
	got, err := in.ReceivePath(context.Background(), "~/bill.csv")
	if err != nil {
		t.Fatal(err)
	}
	if got.Import.SourceName != "bill.csv" {
		t.Fatalf("got %q", got.Import.SourceName)
	}
}

func TestCommitOfACommittedImportNamesTheFile(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := importCSV(t, in, "sep.csv", header+"2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n", "")
	e, ok := domain.AsError(in.CheckCommit(context.Background(), imp.ID, ""))
	if !ok || e.Kind != domain.KindConflict || e.Detail != "sep.csv is already imported." {
		t.Fatalf("got %+v", e)
	}
}

func TestReplacedByNamesTheLaterImport(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	row := func(cost string) string {
		return "2026-09-01," + cost + "," + cost + ",USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	}
	first := importCSV(t, in, "sep.csv", header+row("10")+row("5"), "")
	importCSV(t, in, "sep-restated.csv", header+row("11")+row("5"), domain.ConflictReplace)
	got, err := store.ReplacedBy(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SourceName != "sep-restated.csv" || got[0].Records != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestChargeDatesAfterTodayAreAWarning(t *testing.T) {
	in, _ := newTestIngester(t)
	in.now = func() time.Time { return time.Date(2026, 10, 25, 23, 0, 0, 0, time.UTC) }
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
		"2026-10-25,1,USD,Compute,aws,acct-1\n2026-10-26,2,USD,Compute,aws,acct-1\n2027-10-01,3,USD,Compute,aws,acct-1\n"
	imp := receiveCSV(t, in, "future.csv", text, "UTC")
	if imp.RowsNew != 3 || imp.RowsRejected != 0 {
		t.Fatalf("got %d new, %d rejected, want all 3 rows kept", imp.RowsNew, imp.RowsRejected)
	}
	var future *storage.Problem
	for i, p := range imp.Validation.Problems {
		if p.Code == domain.ProblemChargeDateFuture {
			future = &imp.Validation.Problems[i]
		}
	}
	if future == nil || future.RowCount != 2 || future.Level != domain.LevelWarning || future.CheckDate != "2026-10-25" ||
		future.Message != "Charge dates are after the day of the check, 2026-10-25. Check the year or the time zone." {
		t.Fatalf("got problem %+v", future)
	}
	// Today is a date in the source time zone: 23:00 UTC is already Oct 26 in Berlin.
	berlin := receiveCSV(t, in, "future-berlin.csv", text+"2026-10-01,4,USD,Compute,aws,acct-1\n", "Europe/Berlin")
	var rows int64
	for _, p := range berlin.Validation.Problems {
		if p.Code == domain.ProblemChargeDateFuture {
			rows = p.RowCount
		}
	}
	if rows != 1 {
		t.Fatalf("got %d future rows in Berlin, want 1", rows)
	}
}

func TestChargeDatesAfterTodayUseTheTimeZoneOfEachRow(t *testing.T) {
	in, _ := newTestIngester(t)
	// 20:00 UTC is 09:00 on Oct 26 in Auckland.
	in.now = func() time.Time { return time.Date(2026, 10, 25, 20, 0, 0, 0, time.UTC) }
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,x_SourceTimeZone\n" +
		"2026-10-26,1,NZD,Compute,aws,acct-1,Pacific/Auckland\n2026-10-27,2,NZD,Compute,aws,acct-1,Pacific/Auckland\n"
	imp := receiveCSV(t, in, "auckland.csv", text, "UTC")
	var future *storage.Problem
	for i, p := range imp.Validation.Problems {
		if p.Code == domain.ProblemChargeDateFuture {
			future = &imp.Validation.Problems[i]
		}
	}
	if future == nil || future.RowCount != 1 || future.CheckDate != "2026-10-26" {
		t.Fatalf("got problem %+v, want only the row of Oct 27 after the Auckland day of Oct 26", future)
	}
}

func TestAmountsWithAndWithoutASeparatorHintAreSeparateProblems(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
		"2026-09-01,abc,USD,Compute,aws,acct-1\n2026-09-02,\"6,50\",USD,Compute,aws,acct-1\n2026-09-03,\"7,25\",USD,Compute,aws,acct-1\n"
	imp := receiveCSV(t, in, "hints.csv", text, "UTC")
	var hints []string
	for _, p := range imp.Validation.Problems {
		if p.Code == domain.ProblemAmountInvalid {
			hints = append(hints, p.DecimalHint)
			if want := map[string]int64{"": 1, "comma": 2}[p.DecimalHint]; p.RowCount != want {
				t.Errorf("problem %q has %d rows, want %d", p.Message, p.RowCount, want)
			}
			if (p.DecimalHint == "comma") != strings.Contains(p.Message, "decimal comma") {
				t.Errorf("hint %q does not fit the message %q", p.DecimalHint, p.Message)
			}
		}
	}
	if !slices.Equal(hints, []string{"", "comma"}) {
		t.Fatalf("got hints %q, want one problem without a hint and one with the comma hint", hints)
	}
}

func TestAFewAmountsWithACommaGiveNoSeparatorHint(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
		"2026-09-01,\"6,50\",USD,Compute,aws,acct-1\n2026-09-02,abc,USD,Compute,aws,acct-1\n2026-09-03,1.5,USD,Compute,aws,acct-1\n"
	imp := receiveCSV(t, in, "few.csv", text, "UTC")
	for _, p := range imp.Validation.Problems {
		if p.Code == domain.ProblemAmountInvalid && (p.DecimalHint != "" || p.RowCount != 2 || len(p.Examples) != 2 || p.Examples[0].SourceRow != 2) {
			t.Errorf("got %+v, want one problem with 2 rows in file order and no hint", p)
		}
	}
}
