package domain

import "testing"

func TestDetectKind(t *testing.T) {
	for name, c := range map[string]struct {
		columns []string
		want    ImportKind
	}{
		"metrics":                       {[]string{"ResourceId", "Timestamp", "MetricName", "Value"}, KindMetrics},
		"inventory":                     {[]string{"ResourceId", "ResourceType", "ObservedAt"}, KindInventory},
		"inventory with no time column": {[]string{"resourceid", "resourcetype", "state"}, KindInventory},
		"inventory with a cost column":  {[]string{"ResourceId", "ObservedAt", "BilledCost"}, KindInventory},
		// FOCUS 1.0 has the column ResourceType, so a FOCUS file is a bill.
		"FOCUS 1.0":           {[]string{"BilledCost", "ChargePeriodStart", "ResourceId", "ResourceType", "ServiceName"}, KindBilling},
		"FOCUS with no dates": {[]string{"billedcost", "ResourceType"}, KindBilling},
		"FOCUS with no cost":  {[]string{"ChargePeriodStart", " ResourceType "}, KindBilling},
		"generic billing":     {[]string{"ChargePeriodStart", "BilledCost"}, KindBilling},
	} {
		if got := DetectKind(c.columns); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}
