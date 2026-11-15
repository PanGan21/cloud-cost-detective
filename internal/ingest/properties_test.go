package ingest

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
	"pgregory.net/rapid"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// billingRow is one generated row of the generic billing format.
type billingRow struct {
	date, account, service, currency, amount, category string
}

var propColumns = []string{"ChargePeriodStart", "BilledCost", "BillingCurrency", "ServiceName", "ProviderName", "BillingAccountId", "ChargeCategory"}

func (r billingRow) values() map[string]string {
	return map[string]string{
		"ChargePeriodStart": r.date, "BilledCost": r.amount, "BillingCurrency": r.currency,
		"ServiceName": r.service, "ProviderName": "aws", "BillingAccountId": r.account, "ChargeCategory": r.category,
	}
}

// csvText writes the rows with the columns in the given order.
func csvText(columns []string, rows []billingRow) string {
	var b strings.Builder
	b.WriteString(strings.Join(columns, ",") + "\n")
	for _, r := range rows {
		v := r.values()
		cells := make([]string, len(columns))
		for i, c := range columns {
			cells[i] = v[c]
		}
		b.WriteString(strings.Join(cells, ",") + "\n")
	}
	return b.String()
}

func genAmount(t *rapid.T, label string) string {
	cents := rapid.Int64Range(-5000, 50000).Draw(t, label)
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

func genRow(t *rapid.T) billingRow {
	return billingRow{
		date:     fmt.Sprintf("2026-%02d-%02d", rapid.IntRange(9, 10).Draw(t, "month"), rapid.IntRange(1, 28).Draw(t, "day")),
		account:  rapid.SampledFrom([]string{"acct-1", "acct-2"}).Draw(t, "account"),
		service:  rapid.SampledFrom([]string{"Compute", "Storage", "Transfer"}).Draw(t, "service"),
		currency: rapid.SampledFrom([]string{"USD", "EUR"}).Draw(t, "currency"),
		amount:   genAmount(t, "amount"),
		category: rapid.SampledFrom([]string{"usage", "credit", "tax"}).Draw(t, "category"),
	}
}

func genRows(t *rapid.T, label string) []billingRow {
	return rapid.Custom(func(t *rapid.T) []billingRow {
		n := rapid.IntRange(1, 25).Draw(t, "n")
		rows := make([]billingRow, n)
		for i := range rows {
			rows[i] = genRow(t)
		}
		return rows
	}).Draw(t, label)
}

// propWorkspace opens a new workspace for one rapid check.
func propWorkspace(t *rapid.T) (*Ingester, *storage.Store) {
	dir, err := os.MkdirTemp("", "ccd-prop-")
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.OpenWorkspace(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
		_ = os.RemoveAll(dir)
	})
	return New(store), store
}

// propImport runs the pipeline on one file. With conflicts and no choice, it fails the check.
func propImport(t *rapid.T, in *Ingester, name, text string, choice domain.ConflictChoice) string {
	ctx := context.Background()
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyImported {
		return got.Import.ID
	}
	id := got.Import.ID
	if _, err := in.SetMapping(ctx, id, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, id, noProgress); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, id, choice, noProgress); err != nil {
		t.Fatal(err)
	}
	return id
}

// totals returns the net cost and the record count of each group, for all measures.
func totals(t *rapid.T, store *storage.Store) map[string]string {
	period := domain.Period{From: domain.MustDate("2026-01-01"), To: domain.MustDate("2026-12-31")}
	out := map[string]string{}
	for _, m := range domain.Measure("").Values() {
		res, err := analytics.New(store.DB()).Summary(context.Background(), analytics.SummaryRequest{
			QueryOptions: analytics.QueryOptions{Measure: m}, Period: period,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range res.Groups {
			out[fmt.Sprintf("%s/%s/%s", m, g.Currency, g.CostKind)] = fmt.Sprintf("%s %s %s %d", g.Gross.Amount, g.Credits.Amount, g.Net.Amount, g.RecordCount)
		}
	}
	return out
}

func TestPropertyReimportNeverChangesTotals(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in, store := propWorkspace(t)
		rows := genRows(t, "rows")
		propImport(t, in, "first.csv", csvText(propColumns, rows), "")
		before := totals(t, store)
		// The same rows again in a different file: other column order and maybe fewer rows.
		prefix := rapid.IntRange(1, len(rows)).Draw(t, "prefix")
		columns := rapid.Permutation(propColumns).Draw(t, "columns")
		propImport(t, in, "second.csv", csvText(columns, rows[:prefix]), "")
		if after := totals(t, store); !maps.Equal(before, after) {
			t.Fatalf("totals changed:\nbefore %v\nafter  %v", before, after)
		}
	})
}

func TestPropertyImportThenDeleteRestoresTotals(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in, store := propWorkspace(t)
		base := genRows(t, "base")
		propImport(t, in, "base.csv", csvText(propColumns, base), "")
		before := totals(t, store)
		// A restated file: some base rows with new amounts, and some new rows.
		var restated []billingRow
		for i, r := range base {
			if rapid.Bool().Draw(t, fmt.Sprintf("keep %d", i)) {
				if rapid.Bool().Draw(t, fmt.Sprintf("change %d", i)) {
					r.amount = genAmount(t, fmt.Sprintf("new amount %d", i))
				}
				restated = append(restated, r)
			}
		}
		restated = append(restated, genRows(t, "added")...)
		choice := rapid.SampledFrom([]domain.ConflictChoice{domain.ConflictReplace, domain.ConflictSkip}).Draw(t, "choice")
		id := propImport(t, in, "restated.csv", csvText(propColumns, restated), choice)
		if _, err := in.Delete(context.Background(), id, noProgress); err != nil {
			t.Fatal(err)
		}
		if after := totals(t, store); !maps.Equal(before, after) {
			t.Fatalf("totals after the deletion differ:\nbefore %v\nafter  %v", before, after)
		}
	})
}

func TestPropertyDeleteOfAReplacedImportKeepsTheLaterImport(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in, store := propWorkspace(t)
		row := genRow(t)
		first := propImport(t, in, "a.csv", csvText(propColumns, []billingRow{row}), "")
		second := row
		second.amount = genAmount(t, "second")
		if second.amount == row.amount {
			second.amount += "1"
		}
		propImport(t, in, "b.csv", csvText(propColumns, []billingRow{second}), domain.ConflictReplace)
		afterSecond := totals(t, store)
		third := row
		third.amount = row.amount + "9"
		thirdID := propImport(t, in, "c.csv", csvText(propColumns, []billingRow{third}), domain.ConflictReplace)
		// Deletion of the first import must not restore its records.
		if _, err := in.Delete(context.Background(), first, noProgress); err != nil {
			t.Fatal(err)
		}
		if _, err := in.Delete(context.Background(), thirdID, noProgress); err != nil {
			t.Fatal(err)
		}
		if got := totals(t, store); !maps.Equal(afterSecond, got) {
			t.Fatalf("got %v, want the totals of the second import %v", got, afterSecond)
		}
	})
}

func TestPropertyEqualRowsInOneFileAreSeparateCharges(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in, store := propWorkspace(t)
		row := genRow(t)
		n := rapid.IntRange(2, 6).Draw(t, "copies")
		rows := make([]billingRow, n)
		for i := range rows {
			rows[i] = row
		}
		propImport(t, in, "same.csv", csvText(propColumns, rows), "")
		res, err := analytics.New(store.DB()).Summary(context.Background(), analytics.SummaryRequest{
			Period: domain.Period{From: domain.MustDate("2026-01-01"), To: domain.MustDate("2026-12-31")},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Groups) != 1 || res.Groups[0].RecordCount != int64(n) {
			t.Fatalf("got %+v, want one group with %d records", res.Groups, n)
		}
		want := mulInt(domain.MustDecimal(row.amount), n)
		if res.Groups[0].Net.Amount.Cmp(&want.Decimal) != 0 {
			t.Fatalf("got net %s, want %s", res.Groups[0].Net.Amount, want)
		}
	})
}

func mulInt(d domain.Decimal, n int) domain.Decimal {
	out := domain.MustDecimal("0")
	for range n {
		var r domain.Decimal
		if _, err := apd.BaseContext.WithPrecision(50).Add(&r.Decimal, &out.Decimal, &d.Decimal); err != nil {
			panic(err)
		}
		out = r
	}
	return out
}
