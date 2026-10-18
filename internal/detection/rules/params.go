package rules

import (
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func param(name, label, explanation string, unit domain.ParamUnit, def, lowest, highest string) detection.Param {
	lo, hi := domain.MustDecimal(lowest), domain.MustDecimal(highest)
	return detection.Param{
		Name: name, Label: label, Explanation: explanation, Unit: unit, Default: domain.MustDecimal(def), Min: &lo, Max: &hi,
	}
}

// Parameters that more than one rule uses.
var (
	minAmountParam = func(def string) detection.Param {
		return param("min_amount", "Minimum amount", "Smaller amounts of money are not worth a finding.",
			domain.ParamCurrencyUnits, def, "0", "1000000")
	}
	minShareParam = func(def string) detection.Param {
		return param("min_share_of_monthly_percent", "Minimum share of monthly spend",
			"The amount must be at least this part of the monthly usage cost of its account in its currency.", domain.ParamPercent, def, "0", "100")
	}
	minHistoryParam = param("min_history_days", "Minimum history",
		"The days of data that the rule needs before it examines a day.", domain.ParamDays, "14", "7", "90")
)

// whole returns a parameter that must be a whole number, for example a number of days.
func whole(p detection.Params, name string) (int, error) {
	v, ok := p[name]
	if !ok {
		return 0, fmt.Errorf("parameter %s has no value", name)
	}
	n, err := v.Int64()
	if err != nil {
		return 0, fmt.Errorf("parameter %s must be a whole number, not %s", name, v)
	}
	return int(n), nil
}

// decimal returns a parameter value.
func decimal(p detection.Params, name string) (domain.Decimal, error) {
	v, ok := p[name]
	if !ok {
		return domain.Decimal{}, fmt.Errorf("parameter %s has no value", name)
	}
	return v, nil
}
