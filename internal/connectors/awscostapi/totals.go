package awscostapi

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// groupTotal reads one group of a day: the keys SERVICE and LINKED_ACCOUNT, and the two metrics as text.
func groupTotal(d time.Time, keys []string, m map[string]types.MetricValue) (total, error) {
	if len(keys) != 2 {
		return total{}, errAnswer()
	}
	billed, currency, err := amount(m["UnblendedCost"])
	if err != nil {
		return total{}, err
	}
	effective, effectiveCurrency, err := amount(m["AmortizedCost"])
	if err != nil {
		return total{}, err
	}
	if currency == "" {
		currency = effectiveCurrency
	}
	if currency == "" || (effectiveCurrency != "" && effectiveCurrency != currency) {
		return total{}, errAnswer()
	}
	return total{day: d, service: keys[0], account: keys[1], currency: currency, billed: billed, effective: effective}, nil
}

// amount reads a metric as text and adds nothing. A missing metric is 0. A number with an exponent becomes a plain
// decimal text.
func amount(v types.MetricValue) (string, string, error) {
	s := aws.ToString(v.Amount)
	if s == "" {
		return "0", aws.ToString(v.Unit), nil
	}
	var d domain.Decimal
	if _, _, err := d.SetString(s); err != nil {
		return "", "", errAnswer()
	}
	if strings.ContainsAny(s, "eE") {
		s = d.Text('f')
	}
	return s, aws.ToString(v.Unit), nil
}

// record is the CSV row of a total (section 5.12.11, "Data of a quick start"). payer is the BillingAccountId.
func (t total) record(payer string) []string {
	category := "usage"
	switch {
	case t.service == "Tax":
		category = "tax"
	case negative(t.billed):
		category = "credit"
	}
	return []string{
		date(t.day), date(t.day.AddDate(0, 0, 1)), t.billed, t.effective, t.currency, t.service, t.account,
		providerName, payer, category, date(t.day.AddDate(0, 0, 1-t.day.Day())), "actual",
	}
}

func negative(s string) bool {
	var d domain.Decimal
	_, _, err := d.SetString(s)
	return err == nil && d.Sign() < 0
}

// removeAll deletes the folders of the months. It runs only after another error.
func removeAll(files []connectors.SourceFile) {
	for _, f := range files {
		_ = os.RemoveAll(filepath.Dir(f.Path))
	}
}
