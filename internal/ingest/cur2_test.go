package ingest

import (
	"context"
	"encoding/json"
	"maps"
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
