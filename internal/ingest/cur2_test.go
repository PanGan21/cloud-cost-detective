package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/mappings"
)

func TestCUR2ProfileReadsTheExportAndRemovesTheTagPrefix(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	text := "identity_line_item_id,bill_payer_account_id,bill_billing_period_start_date,line_item_usage_account_id," +
		"line_item_usage_start_date,line_item_usage_end_date,line_item_product_code,line_item_usage_type,line_item_unblended_cost," +
		"line_item_currency_code,line_item_usage_amount,line_item_resource_id,product_region_code,product_sku,pricing_unit," +
		"pricing_public_on_demand_cost,resource_tags\n" +
		`id-1,111122223333,2026-09-01T00:00:00Z,222233334444,2026-09-03T00:00:00Z,2026-09-04T00:00:00Z,AmazonEC2,BoxUsage:m5.large,2.40,USD,24,i-1,us-east-1,SKU1,Hrs,2.40,"{""user_cost_center"": ""42"", ""User_Team"": ""web"", ""aws:createdBy"": ""me""}"` + "\n"
	got, err := in.ReceiveFiles(ctx, "upload", "cur2.csv", map[string][]byte{"cur2.csv": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if got.Import.MappingProfileID != mappings.IDAWSCUR2 {
		t.Fatalf("the proposal uses the profile %q", got.Import.MappingProfileID)
	}
	if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, mappings.IDAWSCUR2, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, got.Import.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	var service, account, sub, period, tags string
	err = store.DB().QueryRowContext(ctx, `SELECT service_name, billing_account_id, sub_account_id, CAST(billing_period_start AS VARCHAR),
		CAST(to_json(tags) AS VARCHAR) FROM cost_record`).Scan(&service, &account, &sub, &period, &tags)
	if err != nil {
		t.Fatal(err)
	}
	if service != "AmazonEC2" || account != "111122223333" || sub != "222233334444" || period != "2026-09-01" {
		t.Fatalf("got %s %s %s %s", service, account, sub, period)
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(tags), &parsed); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(parsed, map[string]string{"aws:createdby": "me", "cost_center": "42", "team": "web"}) {
		t.Fatalf("got the tags %v", tags)
	}
}

// The line item type gives the charge category, and a tax row gets the service name Tax (section 5.1.3). A type that
// is not in the list of the profile gives no charge category, so ingestion infers it.
func TestCURProfilesReadTheLineItemType(t *testing.T) {
	for _, tc := range []struct {
		profile, header, row string
	}{
		{mappings.IDAWSCUR2,
			"identity_line_item_id,bill_payer_account_id,line_item_usage_start_date,line_item_product_code,line_item_line_item_type,line_item_unblended_cost,line_item_currency_code\n",
			"id-%d,111122223333,2026-09-0%dT00:00:00Z,AmazonEC2,%s,%s,USD\n"},
		{mappings.IDAWSCUR,
			"identity/LineItemId,bill/PayerAccountId,lineItem/UsageStartDate,product/ProductName,lineItem/LineItemType,lineItem/UnblendedCost,lineItem/CurrencyCode\n",
			"id-%d,111122223333,2026-09-0%dT00:00:00Z,Amazon Elastic Compute Cloud,%s,%s,USD\n"},
	} {
		in, store := newTestIngester(t)
		ctx := context.Background()
		text := tc.header
		for i, r := range [][2]string{{"Usage", "10"}, {"Tax", "2"}, {"Credit", "-3"}, {"Refund", "-1"}, {"RIFee", "5"}, {"NewType", "-4"}} {
			text += fmt.Sprintf(tc.row, i, i+1, r[0], r[1])
		}
		got, err := in.ReceiveFiles(ctx, "upload", "cur.csv", map[string][]byte{"cur.csv": []byte(text)})
		if err != nil {
			t.Fatal(err)
		}
		if got.Import.MappingProfileID != tc.profile {
			t.Fatalf("the proposal uses the profile %q, want %q", got.Import.MappingProfileID, tc.profile)
		}
		if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, tc.profile, ""); err != nil {
			t.Fatal(err)
		}
		if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
			t.Fatal(err)
		}
		if err := in.Commit(ctx, got.Import.ID, "", noProgress); err != nil {
			t.Fatal(err)
		}
		rows, err := store.DB().QueryContext(ctx, `SELECT charge_category || ':' || CASE WHEN service_name = 'Tax' THEN 'Tax' ELSE 'service' END
			FROM cost_record ORDER BY charge_date`)
		if err != nil {
			t.Fatal(err)
		}
		var cats []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			cats = append(cats, s)
		}
		_ = rows.Close()
		want := []string{"usage:service", "tax:Tax", "credit:service", "refund:service", "purchase:service", "adjustment:service"}
		if !slices.Equal(cats, want) {
			t.Errorf("%s: got %v, want %v", tc.profile, cats, want)
		}
	}
}
