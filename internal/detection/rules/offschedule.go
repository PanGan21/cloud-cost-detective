package rules

import (
	"context"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// offSchedule compares the cost per hour inside and outside a schedule of
// working hours (section 5.4.2). The workspace has only daily costs and no
// schedules yet, so the runner reports missing_data and never calls Evaluate.
type offSchedule struct{}

func (offSchedule) ID() string            { return "anomaly.off_schedule" }
func (offSchedule) Version() string       { return "1.0" }
func (offSchedule) Kind() domain.RuleKind { return domain.RuleContinuous }
func (offSchedule) Name() string          { return "Spending outside working hours" }
func (offSchedule) Description() string {
	return "Cost outside a schedule of working hours, for example servers that run at night."
}
func (offSchedule) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedCostDaily, domain.NeedHourlyCost, domain.NeedSchedule}
}
func (offSchedule) DefaultParams() []detection.Param { return nil }

func (offSchedule) Evaluate(context.Context, detection.RuleContext) (detection.Result, error) {
	needs := []domain.DataNeed{domain.NeedHourlyCost, domain.NeedSchedule}
	return detection.Result{Status: domain.RuleMissingData, Needs: needs, Reason: "Needs hourly cost data and a schedule of working hours."}, nil
}
