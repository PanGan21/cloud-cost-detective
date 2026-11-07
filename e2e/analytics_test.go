//go:build e2e

package e2e

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

type period struct {
	From string `json:"from"`
	To   string `json:"to"`
}

const dateLayout = "2006-01-02"

func parseDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(dateLayout, s)
	if err != nil {
		t.Fatalf("%q is not a date: %v", s, err)
	}
	return d
}

// months splits a period into calendar months, cut at both ends.
func months(t *testing.T, p period) []period {
	t.Helper()
	from, to := parseDate(t, p.From), parseDate(t, p.To)
	var out []period
	for start := from; !start.After(to); {
		end := time.Date(start.Year(), start.Month()+1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		if end.After(to) {
			end = to
		}
		out = append(out, period{start.Format(dateLayout), end.Format(dateLayout)})
		start = end.AddDate(0, 0, 1)
	}
	return out
}

func month(m string) period {
	from, _ := time.Parse("2006-01", m)
	return period{from.Format(dateLayout), from.AddDate(0, 1, -1).Format(dateLayout)}
}

// groupKey names a result group: one currency and one cost kind.
func groupKey(g obj) string { return g.str("currency") + "/" + g.str("cost_kind") }

// importSample imports the sample data through the API and returns the coverage.
func importSample(t *testing.T, s *server) obj {
	t.Helper()
	job := s.startJob(http.MethodPost, "/imports/sample", nil)
	if job.str("kind") != "sample_import" || !job.has("import_id") {
		t.Errorf("the sample job has unexpected fields: %s", mustJSON(job))
	}
	return s.call(http.MethodGet, "/coverage", nil, http.StatusOK)
}

func dataPeriod(c obj) period { return period{c.str("first_date"), c.str("data_end_date")} }

// query sends an analytics request and checks the money values of the answer.
func query(t *testing.T, s *server, fn string, req map[string]any) obj {
	t.Helper()
	res := s.call(http.MethodPost, "/query/"+fn, req, http.StatusOK)
	if checkMoney(t, fn+" "+mustJSON(req), map[string]any(res)) == 0 {
		t.Errorf("%s %s: the answer has no money values", fn, mustJSON(req))
	}
	if ref := res.obj("query_ref"); ref.str("function") != fn {
		t.Errorf("%s: query_ref.function is %q", fn, ref.str("function"))
	}
	return res
}

// netBySummary returns the net cost of each group of a summary.
func netBySummary(t *testing.T, s *server, p period, scope map[string]any) map[string]*big.Rat {
	t.Helper()
	req := map[string]any{"period": p}
	if scope != nil {
		req["scope"] = scope
	}
	out := map[string]*big.Rat{}
	for _, g := range query(t, s, "summary", req).list("groups") {
		out[groupKey(g)] = amount(t, g.obj("net"))
	}
	return out
}

func TestSampleAnalytics(t *testing.T) {
	s := startServer(t)
	if !s.call(http.MethodGet, "/workspace", nil, http.StatusOK).bool("empty") {
		t.Fatal("a new workspace is not empty")
	}
	cov := importSample(t, s)
	checkCoverage(t, cov)
	all := dataPeriod(cov)
	t.Run("summary", func(t *testing.T) { checkSummary(t, s, cov) })
	t.Run("breakdown", func(t *testing.T) { checkBreakdown(t, s, all) })
	t.Run("trend", func(t *testing.T) { checkTrend(t, s, cov) })
	t.Run("compare", func(t *testing.T) { checkCompare(t, s) })
	t.Run("contributors", func(t *testing.T) { checkContributors(t, s) })
	t.Run("provisional flags", func(t *testing.T) { checkProvisionalFlags(t, s, cov) })
	t.Run("records", func(t *testing.T) { checkRecordsUSD(t, s, all) })
	t.Run("records.csv", func(t *testing.T) { checkRecordsCSVUSD(t, s, all) })
}

func checkCoverage(t *testing.T, cov obj) {
	t.Helper()
	if cov.bool("empty") {
		t.Fatalf("coverage is empty after the sample import: %s", mustJSON(cov))
	}
	settle := cov.int("settle_window_days")
	end := parseDate(t, cov.str("data_end_date"))
	if ref := cov.str("reference_date"); ref != end.AddDate(0, 0, -int(settle)).Format(dateLayout) {
		t.Errorf("reference date %s, want data end date %s minus %d days", ref, end.Format(dateLayout), settle)
	}
	if cov.int("provisional_days") != settle || settle == 0 {
		t.Errorf("provisional_days %d, settle window %d: the sample ends with provisional days", cov.int("provisional_days"), settle)
	}
	var currencies []string
	for _, c := range cov.list("currencies") {
		currencies = append(currencies, c.str("currency"))
	}
	slices.Sort(currencies)
	if !slices.Equal(currencies, []string{"EUR", "USD"}) {
		t.Errorf("coverage currencies %v, want EUR and USD", currencies)
	}
	if n := len(cov.list("accounts")); n != 3 {
		t.Errorf("coverage has %d accounts, want 3", n)
	}
}

func checkSummary(t *testing.T, s *server, cov obj) {
	all := dataPeriod(cov)
	res := query(t, s, "summary", map[string]any{"period": all})
	st := res.obj("period")
	if !st.bool("partial") || st.int("provisional_days") != cov.int("provisional_days") {
		t.Errorf("summary of all data: period status %s, want partial with %d provisional days", mustJSON(st), cov.int("provisional_days"))
	}
	if res.str("main_currency") != "USD" {
		t.Errorf("main currency %q, want USD", res.str("main_currency"))
	}
	if len(res.list("groups")) < 2 {
		t.Fatalf("summary has %d groups, want one for each currency", len(res.list("groups")))
	}
	for _, g := range res.list("groups") {
		got := sum(amount(t, g.obj("gross")), amount(t, g.obj("credits")), amount(t, g.obj("refunds")))
		if got.Cmp(amount(t, g.obj("net"))) != 0 {
			t.Errorf("%s: gross + credits + refunds = %s, net = %s", groupKey(g), got.FloatString(10), g.obj("net").str("amount"))
		}
	}
	settled := query(t, s, "summary", map[string]any{"period": month("2026-08")}).obj("period")
	if settled.bool("partial") || settled.int("provisional_days") != 0 || settled.int("day_count") != 31 {
		t.Errorf("summary of August 2026: period status %s, want 31 complete days", mustJSON(settled))
	}
}

func checkBreakdown(t *testing.T, s *server, all period) {
	net := netBySummary(t, s, all, nil)
	for _, top := range []int{100, 3} {
		res := query(t, s, "breakdown", map[string]any{"period": all, "dimension": "service", "top_n": top})
		for _, g := range res.list("groups") {
			total := amount(t, g.obj("total"))
			if total.Cmp(net[groupKey(g)]) != 0 {
				t.Errorf("breakdown top %d %s: total %s, summary net %s", top, groupKey(g), total.FloatString(10), net[groupKey(g)].FloatString(10))
			}
			var rows []*big.Rat
			for _, r := range g.list("rows") {
				rows = append(rows, amount(t, r.obj("amount")))
			}
			if sum(rows...).Cmp(total) != 0 {
				t.Errorf("breakdown top %d %s: rows add up to %s, total %s", top, groupKey(g), sum(rows...).FloatString(10), total.FloatString(10))
			}
		}
	}
}

func checkTrend(t *testing.T, s *server, cov obj) {
	all := dataPeriod(cov)
	ref := parseDate(t, cov.str("reference_date"))
	net := netBySummary(t, s, all, nil)
	for _, grain := range []string{"day", "month"} {
		res := query(t, s, "trend", map[string]any{"period": all, "grain": grain})
		if !res.obj("period").bool("partial") {
			t.Errorf("trend by %s: the period with provisional days is not partial", grain)
		}
		for _, g := range res.list("groups") {
			var values []*big.Rat
			for _, series := range g.list("series") {
				points := series.list("points")
				if grain == "day" && len(points) != 120 {
					t.Errorf("trend by day %s: %d points, want 120", groupKey(g), len(points))
				}
				for _, p := range points {
					values = append(values, amount(t, p.obj("amount")))
					want := parseDate(t, p.str("end")).After(ref)
					if p.bool("provisional") != want {
						t.Errorf("trend by %s %s: bucket %s..%s has provisional=%t, want %t (reference date %s)",
							grain, groupKey(g), p.str("start"), p.str("end"), p.bool("provisional"), want, cov.str("reference_date"))
					}
				}
			}
			if sum(values...).Cmp(net[groupKey(g)]) != 0 {
				t.Errorf("trend by %s %s: points add up to %s, summary net %s", grain, groupKey(g), sum(values...).FloatString(10), net[groupKey(g)].FloatString(10))
			}
		}
	}
}

func checkCompare(t *testing.T, s *server) {
	a, b := month("2026-08"), month("2026-09")
	netA, netB := netBySummary(t, s, a, nil), netBySummary(t, s, b, nil)
	res := query(t, s, "compare", map[string]any{"period_a": a, "period_b": b, "dimension": "service", "top_n": 100})
	if len(res.list("groups")) < 2 {
		t.Fatalf("compare has %d groups, want one for each currency", len(res.list("groups")))
	}
	for _, g := range res.list("groups") {
		key := groupKey(g)
		total := g.obj("total")
		checkChange(t, "compare "+key+" total", total)
		if amount(t, total.obj("a")).Cmp(netA[key]) != 0 || amount(t, total.obj("b")).Cmp(netB[key]) != 0 {
			t.Errorf("compare %s: totals %s and %s, summary nets %s and %s", key,
				total.obj("a").str("amount"), total.obj("b").str("amount"), netA[key].FloatString(10), netB[key].FloatString(10))
		}
		var changes []*big.Rat
		for _, r := range g.list("rows") {
			checkChange(t, "compare "+key+" row "+mustJSON(r["key"]), r.obj("values"))
			changes = append(changes, amount(t, r.obj("values").obj("change")))
		}
		if sum(changes...).Cmp(amount(t, total.obj("change"))) != 0 {
			t.Errorf("compare %s: row changes add up to %s, total change %s", key, sum(changes...).FloatString(10), total.obj("change").str("amount"))
		}
	}
}

func checkChange(t *testing.T, where string, v obj) {
	t.Helper()
	if want := sub(amount(t, v.obj("b")), amount(t, v.obj("a"))); want.Cmp(amount(t, v.obj("change"))) != 0 {
		t.Errorf("%s: change %s, want b - a = %s", where, v.obj("change").str("amount"), want.FloatString(10))
	}
}

func checkContributors(t *testing.T, s *server) {
	a, b := month("2026-08"), month("2026-09")
	sawPrice, sawNew := false, false
	for _, dim := range []string{"", "service", "sku", "billing_account"} {
		req := map[string]any{"period_a": a, "period_b": b, "limit": 50}
		if dim != "" {
			req["dimension"] = dim
		}
		res := query(t, s, "contributors", req)
		for _, g := range res.list("groups") {
			price, isNew := checkContributorGroup(t, "contributors by "+dim+" "+groupKey(g), g, dim != "")
			sawPrice, sawNew = sawPrice || price, sawNew || isNew
		}
	}
	if !sawPrice || !sawNew {
		t.Errorf("contributors from August to September: price effect seen %t, new item seen %t; the sample plants both", sawPrice, sawNew)
	}
}

// checkContributorGroup checks the split of each contributor and, for one
// dimension, that A plus all changes plus the rest equals B.
func checkContributorGroup(t *testing.T, where string, g obj, oneDimension bool) (price, isNew bool) {
	t.Helper()
	checkChange(t, where, obj{"a": g["total_a"], "b": g["total_b"], "change": g["change"]})
	changes := []*big.Rat{amount(t, g.obj("total_a"))}
	for _, c := range g.list("contributors") {
		name := where + " " + c.str("dimension") + "=" + mustJSON(c["key"])
		checkChange(t, name, c)
		changes = append(changes, amount(t, c.obj("change")))
		if c.str("status") == "new" {
			isNew = true
			if amount(t, c.obj("a")).Sign() != 0 {
				t.Errorf("%s: status new with a = %s", name, c.obj("a").str("amount"))
			}
		}
		split := c.obj("split")
		if !split.bool("available") {
			if split.str("reason") == "" {
				t.Errorf("%s: the split is not available and has no reason", name)
			}
			continue
		}
		parts := sum(amount(t, split.obj("price")), amount(t, split.obj("volume")), amount(t, split.obj("new_or_removed")))
		if parts.Cmp(amount(t, c.obj("change"))) != 0 {
			t.Errorf("%s: price + volume + new_or_removed = %s, change = %s; split %s", name, parts.FloatString(10), c.obj("change").str("amount"), mustJSON(split))
		}
		price = price || amount(t, split.obj("price")).Sign() != 0
	}
	if !oneDimension {
		return price, isNew
	}
	if !g.has("rest") {
		t.Errorf("%s: no rest for a request with a dimension", where)
		return price, isNew
	}
	changes = append(changes, amount(t, g.obj("rest").obj("change")))
	if sum(changes...).Cmp(amount(t, g.obj("total_b"))) != 0 {
		t.Errorf("%s: A + changes + rest = %s, B = %s", where, sum(changes...).FloatString(10), g.obj("total_b").str("amount"))
	}
	return price, isNew
}

// checkProvisionalFlags checks that breakdown, compare, and contributors flag
// the period that ends in the provisional days and only that period.
func checkProvisionalFlags(t *testing.T, s *server, cov obj) {
	settled, last := month("2026-08"), month(cov.str("data_end_date")[:7])
	days := cov.int("provisional_days")
	checkStatus := func(where string, st obj, wantPartial bool, wantDays int64) {
		t.Helper()
		if st.bool("partial") != wantPartial || st.int("provisional_days") != wantDays {
			t.Errorf("%s: period status %s, want partial=%t with %d provisional days", where, mustJSON(st), wantPartial, wantDays)
		}
	}
	checkStatus("breakdown of the last month", query(t, s, "breakdown", map[string]any{"period": last, "dimension": "service"}).obj("period"), true, days)
	checkStatus("breakdown of August", query(t, s, "breakdown", map[string]any{"period": settled, "dimension": "service"}).obj("period"), false, 0)
	pair := map[string]any{"period_a": settled, "period_b": last}
	for _, fn := range []string{"compare", "contributors"} {
		res := query(t, s, fn, pair)
		checkStatus(fn+" period A (August)", res.obj("period_a"), false, 0)
		checkStatus(fn+" period B (last month)", res.obj("period_b"), true, days)
	}
}

var usdScope = map[string]any{"currencies": []string{"USD"}}

func checkRecordsUSD(t *testing.T, s *server, all period) {
	summary := query(t, s, "summary", map[string]any{"period": all, "scope": usdScope})
	var wantCount int64
	for _, g := range summary.list("groups") {
		if g.str("currency") != "USD" {
			t.Errorf("summary with scope USD has a %s group", g.str("currency"))
		}
		wantCount += g.int("record_count")
	}
	req := map[string]any{"period": all, "scope": usdScope, "limit": 1000}
	var seen int64
	for page := 0; ; page++ {
		res := query(t, s, "records", req)
		if res.int("total_count") != wantCount {
			t.Errorf("records: total_count %d, summary record count %d", res.int("total_count"), wantCount)
		}
		for _, r := range res.list("records") {
			seen++
			for _, field := range []string{"billed_cost", "effective_cost", "list_cost"} {
				if r.has(field) && r.obj(field).str("currency") != "USD" {
					t.Errorf("records with scope USD: record %s has %s in %s", r.str("id"), field, r.obj(field).str("currency"))
				}
			}
		}
		if !res.has("next_cursor") || page > 100 {
			break
		}
		req["cursor"] = res.str("next_cursor")
	}
	if seen != wantCount || seen == 0 {
		t.Errorf("records with scope USD: %d records on all pages, want %d", seen, wantCount)
	}
}

func checkRecordsCSVUSD(t *testing.T, s *server, all period) {
	body := map[string]any{"period": all, "scope": usdScope}
	r := s.api(http.MethodPost, "/query/records.csv", body)
	if r.status != http.StatusOK || !strings.HasPrefix(r.header.Get("Content-Type"), "text/csv") {
		t.Fatalf("records.csv: status %d, Content-Type %q; answer %.300s", r.status, r.header.Get("Content-Type"), r.body)
	}
	rows, err := csv.NewReader(bytes.NewReader(r.body)).ReadAll()
	if err != nil || len(rows) < 2 {
		t.Fatalf("records.csv is not a CSV file with rows (%v): %.300s", err, r.body)
	}
	col := slices.Index(rows[0], "currency")
	if col < 0 {
		t.Fatalf("records.csv has no currency column: %v", rows[0])
	}
	for i, row := range rows[1:] {
		if row[col] != "USD" {
			t.Errorf("records.csv with scope USD: row %d has currency %q", i+2, row[col])
		}
	}
	count := query(t, s, "records", map[string]any{"period": all, "scope": usdScope, "limit": 1}).int("total_count")
	if int64(len(rows)-1) != count {
		t.Errorf("records.csv has %d rows, records total_count %d", len(rows)-1, count)
	}
	if !strings.Contains(r.header.Get("Content-Disposition"), fmt.Sprintf("cost-records-%s-to-%s.csv", all.From, all.To)) {
		t.Errorf("records.csv: Content-Disposition %q", r.header.Get("Content-Disposition"))
	}
}
