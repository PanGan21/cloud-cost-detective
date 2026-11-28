package ingest

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cockroachdb/apd/v3"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

var testContext = apd.BaseContext.WithPrecision(50)

var testColumns = []string{"start", "end", "cost", "effective", "currency", "service", "category", "tags", "tag:Team", "zone"}

func testMapping(zone string) domain.Mapping {
	col := func(f domain.BillingField, c string) domain.FieldMapping {
		return domain.FieldMapping{Field: f, Columns: []string{c}}
	}
	return domain.Mapping{SourceTimeZone: zone, TagAliases: map[string]string{"Environment": "env"}, Fields: []domain.FieldMapping{
		col(domain.FieldChargePeriodStart, "start"), col(domain.FieldChargePeriodEnd, "end"), col(domain.FieldBilledCost, "cost"),
		col(domain.FieldEffectiveCost, "effective"), col(domain.FieldBillingCurrency, "currency"), col(domain.FieldServiceName, "service"),
		col(domain.FieldChargeCategory, "category"), col(domain.FieldTags, "tags"), col(domain.FieldSourceTimeZone, "zone"),
		{Field: domain.FieldProviderName, Constant: "aws"}, {Field: domain.FieldBillingAccountID, Constant: "acct"},
	}}
}

// normalizeRow normalizes one row with the given values by column name.
func normalizeRow(t *testing.T, zone string, values map[string]string) (*storage.Record, []issue) {
	t.Helper()
	n, err := newNormalizer(testMapping(zone), testColumns)
	if err != nil {
		t.Fatal(err)
	}
	row := make([]string, len(testColumns))
	for i, c := range testColumns {
		row[i] = values[c]
	}
	return n.row(row)
}

func codes(issues []issue) []domain.ProblemCode {
	var out []domain.ProblemCode
	for _, is := range issues {
		out = append(out, is.code)
	}
	return out
}

func TestDateOnlyValueStaysTheChargeDate(t *testing.T) {
	for _, zone := range []string{"UTC", "America/Los_Angeles", "Pacific/Kiritimati"} {
		rec, issues := normalizeRow(t, zone, map[string]string{"start": "2026-03-08", "cost": "1", "currency": "USD", "service": "S"})
		if rec == nil {
			t.Fatalf("%s: rejected: %v", zone, issues)
		}
		if rec.ChargeDate.String() != "2026-03-08" || rec.LastChargeDate.String() != "2026-03-08" || len(rec.Spread) != 0 {
			t.Errorf("%s: got charge date %s to %s, %d parts", zone, rec.ChargeDate, rec.LastChargeDate, len(rec.Spread))
		}
		loc, _ := time.LoadLocation(zone)
		if !rec.ChargePeriodStart.Equal(time.Date(2026, 3, 8, 0, 0, 0, 0, loc)) {
			t.Errorf("%s: got start instant %s", zone, rec.ChargePeriodStart)
		}
	}
}

func TestDateTimeGetsTheChargeDateInTheSourceZone(t *testing.T) {
	for _, c := range []struct{ zone, start, date string }{
		{"UTC", "2026-09-01T03:00:00Z", "2026-09-01"},
		{"America/Los_Angeles", "2026-09-01T03:00:00Z", "2026-08-31"},
		{"America/Los_Angeles", "2026-09-01 03:00:00", "2026-09-01"},
		{"UTC", "2026-09-01 03:00:00 UTC", "2026-09-01"},
	} {
		rec, issues := normalizeRow(t, c.zone, map[string]string{"start": c.start, "end": c.start, "cost": "1", "currency": "USD", "service": "S"})
		if rec != nil || !slices.Contains(codes(issues), domain.ProblemDateInvalid) {
			t.Errorf("an end equal to the start must be rejected: %v", issues)
		}
		rec, issues = normalizeRow(t, c.zone, map[string]string{"start": c.start, "cost": "1", "currency": "USD", "service": "S"})
		if rec == nil {
			t.Fatalf("%v: rejected: %v", c, issues)
		}
		if rec.ChargeDate.String() != c.date {
			t.Errorf("%v: got charge date %s", c, rec.ChargeDate)
		}
	}
}

func TestRowTimeZoneOverridesTheMapping(t *testing.T) {
	rec, _ := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01T03:00:00Z", "cost": "1", "currency": "USD", "service": "S", "zone": "America/Los_Angeles"})
	if rec == nil || rec.ChargeDate.String() != "2026-08-31" || rec.SourceTimeZone != "America/Los_Angeles" {
		t.Fatalf("got %+v", rec)
	}
	rec, issues := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "cost": "1", "currency": "USD", "service": "S", "zone": "Mars/Base"})
	if rec != nil || !slices.Contains(codes(issues), domain.ProblemValueInvalid) {
		t.Fatalf("got %+v, %v", rec, issues)
	}
}

// A day across a daylight saving change has 23 or 25 hours in Los Angeles.
func TestSpreadUsesTheHoursOfEachDay(t *testing.T) {
	rec, issues := normalizeRow(t, "America/Los_Angeles", map[string]string{
		"start": "2026-03-07", "end": "2026-03-10", "cost": "71.00", "effective": "71.00", "currency": "USD", "service": "S",
	})
	if rec == nil {
		t.Fatalf("rejected: %v", issues)
	}
	if !slices.Contains(codes(issues), domain.ProblemChargePeriodSpread) {
		t.Errorf("no spread information: %v", issues)
	}
	// 24 + 23 + 24 = 71 hours.
	want := map[string]string{"2026-03-07": "24.0000000000", "2026-03-08": "23.0000000000", "2026-03-09": "24.0000000000"}
	if len(rec.Spread) != 3 || rec.LastChargeDate.String() != "2026-03-09" {
		t.Fatalf("got %d parts to %s", len(rec.Spread), rec.LastChargeDate)
	}
	for _, p := range rec.Spread {
		if p.BilledCost.String() != want[p.Date.String()] || p.EffectiveCost.String() != want[p.Date.String()] {
			t.Errorf("%s: got %s", p.Date, p.BilledCost)
		}
	}
}

func TestSpreadPartsAddUpExactly(t *testing.T) {
	rec, _ := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "end": "2026-10-01", "cost": "100.00", "currency": "USD", "service": "S"})
	sum := domain.MustDecimal("0")
	for _, p := range rec.Spread {
		var r domain.Decimal
		if _, err := testContext.Add(&r.Decimal, &sum.Decimal, &p.BilledCost.Decimal); err != nil {
			t.Fatal(err)
		}
		sum = r
	}
	hundred := domain.MustDecimal("100")
	if len(rec.Spread) != 30 || sum.Cmp(&hundred.Decimal) != 0 {
		t.Fatalf("got %d parts with sum %s", len(rec.Spread), sum)
	}
	if rec.Spread[0].BilledCost.String() != "3.3333333333" {
		t.Fatalf("got first part %s", rec.Spread[0].BilledCost)
	}
}

func TestPurchaseWithNoEffectiveCostIsNotSpread(t *testing.T) {
	rec, issues := normalizeRow(t, "UTC", map[string]string{
		"start": "2026-09-01", "end": "2026-10-01", "cost": "300", "currency": "USD", "service": "S", "category": "purchase",
	})
	if rec == nil {
		t.Fatalf("rejected: %v", issues)
	}
	if len(rec.Spread) != 0 || rec.LastChargeDate.String() != "2026-09-01" {
		t.Fatalf("got %d parts to %s", len(rec.Spread), rec.LastChargeDate)
	}
	got := codes(issues)
	if !slices.Contains(got, domain.ProblemPurchaseNotSpread) || slices.Contains(got, domain.ProblemChargePeriodSpread) {
		t.Fatalf("got %v", got)
	}
	rec, issues = normalizeRow(t, "UTC", map[string]string{
		"start": "2026-09-01", "end": "2026-10-01", "cost": "300", "effective": "300", "currency": "USD", "service": "S", "category": "purchase",
	})
	if rec == nil || len(rec.Spread) != 30 || !slices.Contains(codes(issues), domain.ProblemChargePeriodSpread) {
		t.Fatalf("a purchase with effective cost must be spread: %+v, %v", rec, issues)
	}
}

func TestChargeCategoryInference(t *testing.T) {
	for cost, want := range map[string]domain.ChargeCategory{"5": domain.ChargeCategoryUsage, "-5": domain.ChargeCategoryAdjustment} {
		rec, issues := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "cost": cost, "currency": "USD", "service": "S"})
		if rec.ChargeCategory != want || !slices.Contains(codes(issues), domain.ProblemChargeCategoryInferred) {
			t.Errorf("%s: got %s, %v", cost, rec.ChargeCategory, issues)
		}
	}
	rec, issues := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "cost": "5", "currency": "usd", "service": "S", "category": "Purchase"})
	if rec.ChargeCategory != domain.ChargeCategoryPurchase || rec.Currency != "USD" || !slices.Contains(codes(issues), domain.ProblemPurchaseNotSpread) {
		t.Errorf("got %s %s, %v", rec.ChargeCategory, rec.Currency, issues)
	}
}

func TestRowErrors(t *testing.T) {
	base := map[string]string{"start": "2026-09-01", "cost": "1", "currency": "USD", "service": "S"}
	for name, c := range map[string]struct {
		field, value string
		code         domain.ProblemCode
	}{
		"no service":     {"service", "", domain.ProblemRequiredFieldEmpty},
		"bad amount":     {"cost", "1,5", domain.ProblemAmountInvalid},
		"infinite":       {"cost", "Infinity", domain.ProblemAmountInvalid},
		"too large":      {"cost", strings.Repeat("9", 29), domain.ProblemAmountInvalid},
		"bad date":       {"start", "2026-02-30", domain.ProblemDateInvalid},
		"bad currency":   {"currency", "XYZ", domain.ProblemCurrencyInvalid},
		"no start value": {"start", "", domain.ProblemRequiredFieldEmpty},
	} {
		values := map[string]string{}
		for k, v := range base {
			values[k] = v
		}
		values[c.field] = c.value
		rec, issues := normalizeRow(t, "UTC", values)
		if rec != nil || !slices.Contains(codes(issues), c.code) {
			t.Errorf("%s: got %+v, %v", name, rec, issues)
		}
	}
}

// A value of an optional field that the tool cannot use must not drop the cost of the row.
func TestUnusableOptionalValueKeepsTheRow(t *testing.T) {
	base := map[string]string{"start": "2026-09-01", "cost": "-2", "currency": "USD", "service": "S", "tag:Team": "api"}
	for name, c := range map[string]struct {
		field, value string
		check        func(*storage.Record) bool
	}{
		"unknown category": {"category", "fee", func(r *storage.Record) bool { return r.ChargeCategory == domain.ChargeCategoryAdjustment }},
		"tags with no braces": {"tags", `"env": "prod"`, func(r *storage.Record) bool {
			return len(r.Tags) == 1 && r.Tags["team"] == "api"
		}},
		"tags with an empty key": {"tags", "=prod", func(r *storage.Record) bool { return len(r.Tags) == 0 }},
	} {
		values := maps.Clone(base)
		values[c.field] = c.value
		rec, issues := normalizeRow(t, "UTC", values)
		if rec == nil || !c.check(rec) || rec.BilledCost.String() != "-2.0000000000" {
			t.Errorf("%s: got %+v, %v", name, rec, issues)
			continue
		}
		got := codes(issues)
		if !slices.Contains(got, domain.ProblemValueIgnored) {
			t.Errorf("%s: got %v, want a warning about the value", name, got)
		}
		// The warning of the value already says that the tool infers the category.
		if c.field == "category" && slices.Contains(got, domain.ProblemChargeCategoryInferred) {
			t.Errorf("%s: got %v, want one warning", name, got)
		}
	}
}

func TestFOCUSPreviewValuesAreRead(t *testing.T) {
	columns := []string{"ChargePeriodStart", "BilledCost", "BillingCurrency", "ServiceName", "ChargeFrequency", "PricingCategory"}
	m := domain.Mapping{SourceTimeZone: "UTC", Fields: []domain.FieldMapping{
		{Field: domain.FieldProviderName, Constant: "Microsoft"}, {Field: domain.FieldBillingAccountID, Constant: "a"},
	}}
	for _, c := range columns {
		m.Fields = append(m.Fields, domain.FieldMapping{Field: domain.BillingField(c), Columns: []string{c}})
	}
	n, err := newNormalizer(m, columns)
	if err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]domain.PricingCategory{
		"On-Demand": domain.PricingCategoryStandard, "Commitment-Based": domain.PricingCategoryCommitted,
		"Dynamic": domain.PricingCategoryDynamic, "Standard": domain.PricingCategoryStandard, "Spot": "",
	} {
		rec, issues := n.row([]string{"2024-06-07", "1", "USD", "Storage", "Usage-Based", value})
		if rec == nil || rec.PricingCategory != want || rec.ChargeFrequency != domain.ChargeFrequencyUsageBased {
			t.Errorf("%s: got %+v, %v", value, rec, issues)
		}
		if ignored := slices.Contains(codes(issues), domain.ProblemValueIgnored); ignored != (want == "") {
			t.Errorf("%s: got %v", value, issues)
		}
	}
}

func TestAmountsInExponentFormAreExact(t *testing.T) {
	rec, issues := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "cost": "1.5E-05", "currency": "USD", "service": "S"})
	if rec == nil || rec.BilledCost.String() != "0.0000150000" {
		t.Fatalf("got %+v, %v", rec, issues)
	}
}

func TestTagsAreNormalized(t *testing.T) {
	rec, issues := normalizeRow(t, "UTC", map[string]string{
		"start": "2026-09-01", "cost": "1", "currency": "USD", "service": "S",
		"tags": `{" Environment ":" prod ","user:Owner":"ana","aws:createdBy":"x","Empty":"","env":"dev"}`, "tag:Team": "web",
	})
	if rec == nil {
		t.Fatalf("rejected: %v", issues)
	}
	want := map[string]string{"env": "dev", "owner": "ana", "aws:createdby": "x", "empty": "(empty)", "team": "web"}
	if len(rec.Tags) != len(want) {
		t.Fatalf("got %v, want %v", rec.Tags, want)
	}
	for k, v := range want {
		if rec.Tags[k] != v {
			t.Errorf("tag %s: got %q, want %q", k, rec.Tags[k], v)
		}
	}
	if rec.TagsRaw[" Environment "] != " prod " || rec.TagsRaw["env"] != "dev" {
		t.Errorf("raw tags lost the originals: %v", rec.TagsRaw)
	}
	if !slices.Contains(codes(issues), domain.ProblemTagKeysMerged) {
		t.Errorf("no merge information: %v", issues)
	}
	rec, _ = normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "cost": "1", "currency": "USD", "service": "S", "tags": "a=1;b=;c=x=y"})
	if rec.Tags["a"] != "1" || rec.Tags["b"] != "(empty)" || rec.Tags["c"] != "x=y" {
		t.Errorf("got %v", rec.Tags)
	}
}

func TestEmptyTagsAreNoProblem(t *testing.T) {
	rec, issues := normalizeRow(t, "UTC", map[string]string{"start": "2026-09-01", "cost": "1", "currency": "USD", "service": "S"})
	if rec == nil {
		t.Fatalf("rejected: %v", issues)
	}
	for _, is := range issues {
		if is.field == domain.FieldTags {
			t.Errorf("an untagged row has a problem: %v", is)
		}
	}
}

func TestTagColumnPrefixReplacesTheTagColumn(t *testing.T) {
	m := testMapping("UTC")
	for i, f := range m.Fields {
		if f.Field == domain.FieldTags {
			m.Fields[i] = domain.FieldMapping{Field: domain.FieldTags, ColumnPrefix: " label_ "}
		}
	}
	columns := append(slices.Clone(testColumns), "label_Team", "label_env")
	n, err := newNormalizer(m, columns)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"start": "2026-09-01", "cost": "1", "currency": "USD", "service": "S", "tags": "a=1", "tag:Team": "web", "label_Team": "api"}
	row := make([]string, len(columns))
	for i, c := range columns {
		row[i] = values[c]
	}
	rec, issues := n.row(row)
	if rec == nil {
		t.Fatalf("rejected: %v", issues)
	}
	if len(rec.Tags) != 1 || rec.Tags["team"] != "api" {
		t.Fatalf("got tags %v, want only team=api: an empty value, the tags column, and other prefixes are no tags", rec.Tags)
	}
}

func TestInvalidTagsMessageGivesTheFormat(t *testing.T) {
	msg := problemMessage(domain.ProblemValueIgnored, domain.FieldTags, "")
	if !strings.Contains(msg, `{"team":"api"}`) || !strings.Contains(msg, "team=api") {
		t.Fatalf("got %q", msg)
	}
}

func TestProblemMessagesUseTheWordsOfTheUI(t *testing.T) {
	fields := domain.BillingField("").Values()
	for _, f := range fields {
		if fieldWords[f] == "" {
			t.Errorf("field %s has no word", f)
		}
		for _, code := range domain.ProblemCode("").Values() {
			msg := problemMessage(code, f, "")
			for _, name := range fields {
				// Some column names are also plain words, for example "Tags" and "Value".
				plain := []domain.BillingField{domain.FieldTags, domain.FieldLabels, domain.FieldValue, domain.FieldUnit, domain.FieldSize, domain.FieldState}
				if !slices.Contains(plain, name) && strings.Contains(msg, string(name)) {
					t.Errorf("%s of %s: the message %q has the column name %s", code, f, msg, name)
				}
			}
		}
	}
}

func TestEqualRowsGetOccurrenceNumbers(t *testing.T) {
	n, err := newNormalizer(testMapping("UTC"), testColumns)
	if err != nil {
		t.Fatal(err)
	}
	row := []string{"2026-09-01", "", "1", "", "USD", "S", "", "", "", ""}
	a, _ := n.row(row)
	b, _ := n.row(row)
	if a.Occurrence != 1 || b.Occurrence != 2 || a.RowKey == b.RowKey || a.RowFingerprint == b.RowFingerprint {
		t.Fatalf("got %d %d, keys equal: %t", a.Occurrence, b.Occurrence, a.RowKey == b.RowKey)
	}
}

func TestMappingWithUnknownColumnFails(t *testing.T) {
	m := testMapping("UTC")
	m.Fields[0].Columns = []string{"missing"}
	if _, err := newNormalizer(m, testColumns); err == nil {
		t.Fatal("no error")
	}
	m = testMapping("UTC")
	m.Fields[0].DateFormat = "%Q"
	if _, err := newNormalizer(m, testColumns); err == nil {
		t.Fatal("no error for an unknown date directive")
	}
}

func TestStrptimeDateFormat(t *testing.T) {
	m := testMapping("America/Los_Angeles")
	m.Fields[0].DateFormat = "%d/%m/%Y"
	n, err := newNormalizer(m, testColumns)
	if err != nil {
		t.Fatal(err)
	}
	rec, issues := n.row([]string{"31/08/2026", "", "1", "", "USD", "S", "", "", "", ""})
	if rec == nil || rec.ChargeDate.String() != "2026-08-31" {
		t.Fatalf("got %+v, %v", rec, issues)
	}
}

// Golden test with sources in UTC and in Los Angeles, over the change from
// daylight saving time on 2026-11-01.
func TestDailyTotalsAcrossDaylightSavingChange(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	text := "ChargePeriodStart,ChargePeriodEnd,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
		"2026-10-31T07:00:00Z,2026-11-02T08:00:00Z,49.00,USD,Compute,gcp,la\n" +
		"2026-11-01T06:30:00Z,2026-11-01T06:45:00Z,1.00,USD,Storage,gcp,la\n"
	imp := receiveCSV(t, in, "la.csv", text, "America/Los_Angeles")
	if err := in.Commit(ctx, imp.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	utc := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n2026-11-01,3.00,USD,Compute,aws,utc\n"
	importCSV(t, in, "utc.csv", utc, "")
	res, err := analytics.New(store.DB()).Trend(ctx, analytics.TrendRequest{
		Period: domain.Period{From: domain.MustDate("2026-10-30"), To: domain.MustDate("2026-11-02")},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range res.Groups[0].Series[0].Points {
		got[p.Start.String()] = p.Amount.Amount.String()
	}
	// The LA charge covers Oct 31 00:00 to Nov 2 00:00 local time: 24 hours, then 25 hours.
	// The second LA row starts Oct 31 23:30 local time, so its charge date is Oct 31.
	want := map[string]string{
		"2026-10-30": "0.0000000000", "2026-10-31": "25.0000000000", "2026-11-01": "28.0000000000", "2026-11-02": "0.0000000000",
	}
	for d, w := range want {
		if got[d] != w {
			t.Errorf("%s: got %s, want %s", d, got[d], w)
		}
	}
	cov, err := analytics.New(store.DB()).Coverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cov.TimeZones, []string{"America/Los_Angeles", "UTC"}) {
		t.Fatalf("got time zones %v", cov.TimeZones)
	}
}

func TestRowWithNoResourceWarnsOnlyAboutTheID(t *testing.T) {
	m := testMapping("UTC")
	m.Fields = append(m.Fields,
		domain.FieldMapping{Field: domain.FieldResourceID, Columns: []string{"resource"}},
		domain.FieldMapping{Field: domain.FieldResourceName, Columns: []string{"name"}})
	columns := append(slices.Clone(testColumns), "resource", "name")
	n, err := newNormalizer(m, columns)
	if err != nil {
		t.Fatal(err)
	}
	row := make([]string, len(columns))
	row[0], row[2], row[4], row[5] = "2026-09-01", "1", "USD", "S"
	_, issues := n.row(row)
	var fields []domain.BillingField
	for _, is := range issues {
		if is.code == domain.ProblemOptionalFieldEmpty && (is.field == domain.FieldResourceID || is.field == domain.FieldResourceName) {
			fields = append(fields, is.field)
		}
	}
	if !slices.Equal(fields, []domain.BillingField{domain.FieldResourceID}) {
		t.Fatalf("got warnings for %v, want only the resource ID", fields)
	}
}
