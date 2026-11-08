package rules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/stats"
)

// unattachedStorage finds volumes with no attachment (section 5.4.3).
type unattachedStorage struct{}

func (unattachedStorage) ID() string            { return savings.RuleUnattachedStorage }
func (unattachedStorage) Version() string       { return "1.0" }
func (unattachedStorage) Kind() domain.RuleKind { return domain.RuleContinuous }
func (unattachedStorage) Name() string          { return "Unattached storage" }
func (unattachedStorage) Description() string {
	return "Volumes that no server uses, but that still cost money each day."
}
func (unattachedStorage) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedResourceID, domain.NeedInventory, domain.NeedIdentityLinks}
}
func (unattachedStorage) DefaultParams() []detection.Param {
	return []detection.Param{minSavingsParam()}
}

// recentCostDays is the number of days up to the reference date in which an unattached volume must have cost.
const recentCostDays = 7

func (r unattachedStorage) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	minSavings, err := decimal(rc.Params, "min_savings")
	if err != nil {
		return detection.Result{}, err
	}
	resources, err := rc.Analytics.InventoryResources(ctx)
	if err != nil {
		return detection.Result{}, err
	}
	if len(resources) == 0 {
		return noLinks(r), nil
	}
	costs, err := targets(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, id := range resources {
		records, err := inventory(ctx, rc, id)
		if err != nil {
			return detection.Result{}, err
		}
		if len(records) == 0 || records[0].ResourceType != "volume" || records[0].AttachedTo != "" {
			continue
		}
		for _, t := range costs[id] {
			d := t.group.days
			recent := sum(d.cost, d.index(t.cov.ReferenceDate.AddDays(1-recentCostDays)), d.index(t.cov.ReferenceDate))
			if recent.Sign() <= 0 {
				continue
			}
			t, err := named(ctx, rc, t)
			if err != nil {
				return detection.Result{}, err
			}
			dr, ok, err := r.draft(ctx, rc, t, records, minSavings)
			if err != nil {
				return detection.Result{}, err
			}
			if !ok {
				continue
			}
			if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
				return detection.Result{}, err
			}
		}
	}
	unlinked, err := rc.Analytics.UnlinkedInventoryAliases(ctx)
	if err != nil {
		return detection.Result{}, err
	}
	res.Notes = coverage{}.notes(0, unlinked, "inventory records")
	// The rule reads the newest record of each linked resource, so it examines each of them.
	for _, id := range resources {
		res.Examined = append(res.Examined, savings.AnyAccountKey(id))
	}
	return res, nil
}

// earlierUnattached returns the earlier record that also shows no attachment:
// 7 or more days before the newest record, with no record between them that
// shows an attachment.
func earlierUnattached(records []analytics.InventoryRecord) (analytics.InventoryRecord, bool) {
	newest := records[0]
	for _, o := range records[1:] {
		if o.AttachedTo != "" {
			return analytics.InventoryRecord{}, false
		}
		if newest.ObservedAt.Sub(o.ObservedAt) >= 7*24*time.Hour {
			return o, true
		}
	}
	return analytics.InventoryRecord{}, false
}

func observedDay(o analytics.InventoryRecord) string { return o.ObservedAt.Format("Jan 2") }

func (r unattachedStorage) draft(ctx context.Context, rc detection.RuleContext, t target, records []analytics.InventoryRecord, minSavings domain.Decimal) (draft, bool, error) {
	e, ok, err := estimate(r.ID(), t, nil, minSavings, "")
	if err != nil || !ok {
		return draft{}, false, err
	}
	res, newest := t.name, records[0]
	rf := &refs{}
	dr := draft{
		group: t.group, riskPeriod: t.window, baseRisk: domain.RiskHigh,
		title:      fmt.Sprintf("Volume %s is not attached", res),
		why:        fmt.Sprintf("A volume that no server uses still costs money each day. The volume %s costs about %s a month.", res, moneyText(t.money(t.baseline))),
		riskReason: "A delete of the volume deletes its data. Take a snapshot first.",
		strength:   fmt.Sprintf("The inventory record of %s shows no attachment.", observedDay(newest)),
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("The newest inventory record of %s, on %s, shows no attachment. The volume cost %s %s.", res, observedDay(newest), moneyText(t.money(t.cost)), fullSpanText(t.window)),
		// The volume has no usual level to compare with, so the observation has the cost and no baseline or difference.
		Observed: costValue(t),
		Period:   t.window, Method: "The newest inventory record of the volume, and the cost of the last 30 days.",
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: "Attachment, " + observedDay(newest), Value: textValue("Not attached"), QueryRef: rf.inventory(t.resource())},
	}
	if earlier, ok := earlierUnattached(records); ok {
		dr.strength = fmt.Sprintf("The inventory records of %s and %s show no attachment.", observedDay(earlier), observedDay(newest))
		dr.evidence = append(dr.evidence, domain.EvidenceItem{
			ID: "E2", Label: "Attachment, " + observedDay(earlier), Value: textValue("Not attached"), QueryRef: rf.inventory(t.resource()),
		})
	} else {
		dr.lower = append(dr.lower, fmt.Sprintf("One inventory observation on %s.", observedDay(newest)))
		dr.missingData = append(dr.missingData, "An inventory record of "+res+" from 7 or more days earlier")
	}
	// The rule has no utilization points, so this reason does not lower the confidence.
	dr.strength += " The rule uses the inventory, not metrics."
	dr.evidence = append(dr.evidence, t.costEvidence(rf, fmt.Sprintf("E%d", len(dr.evidence)+1)))
	dr.withSavings(e)
	return dr, true, rf.err
}

// logRetention finds log storage that keeps logs longer than needed (section 5.4.3).
type logRetention struct{}

func (logRetention) ID() string            { return savings.RuleLogRetention }
func (logRetention) Version() string       { return "1.0" }
func (logRetention) Kind() domain.RuleKind { return domain.RuleContinuous }
func (logRetention) Name() string          { return "Log retention" }
func (logRetention) Description() string {
	return "Log storage that grows each week and keeps logs longer than needed, or for ever."
}
func (logRetention) Requires() []domain.DataNeed {
	return []domain.DataNeed{domain.NeedResourceID, domain.NeedInventory, domain.NeedMetricStorage, domain.NeedIdentityLinks}
}
func (logRetention) DefaultParams() []detection.Param {
	return []detection.Param{
		param("growth_weeks", "Weeks with growth", "Of the last 6 changes from week to week, at least this many must grow.",
			domain.ParamWeeks, "4", "1", "6"),
		minSavingsParam(),
	}
}

// storageWeeks is the number of weeks of stored size that the rule reads: 6 changes from week to week.
const storageWeeks = 7

// isLogStorage reports whether an inventory record is log storage. The rule makes no guess from names.
func isLogStorage(o analytics.InventoryRecord) bool {
	return o.ResourceType == "log_group" || (o.ResourceType == "bucket" && strings.EqualFold(o.Labels["purpose"], "logs"))
}

// keepLogsDefault is the default of the assumption "Keep logs for".
func keepLogsDefault() domain.Decimal {
	for _, a := range savings.Assumptions(savings.RuleLogRetention) {
		if a.ID == savings.KeepLogsDays {
			return domain.MustDecimal(a.Default)
		}
	}
	return domain.DecimalOf(90)
}

func (r logRetention) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	growthWeeks, err1 := whole(rc.Params, "growth_weeks")
	minSavings, err2 := decimal(rc.Params, "min_savings")
	if err := errors.Join(err1, err2); err != nil {
		return detection.Result{}, err
	}
	resources, err := rc.Analytics.InventoryResources(ctx)
	if err != nil {
		return detection.Result{}, err
	}
	withStorage, err := metricResources(ctx, rc, []string{domain.MetricStorageUsed}, "")
	if err != nil {
		return detection.Result{}, err
	}
	if len(resources) == 0 || len(withStorage) == 0 {
		return noLinks(r), nil
	}
	costs, err := targets(ctx, rc)
	if err != nil {
		return detection.Result{}, err
	}
	keep := keepLogsDefault()
	var cov coverage
	res := detection.Result{Status: domain.RuleEvaluated}
	for _, id := range resources {
		records, err := inventory(ctx, rc, id)
		if err != nil {
			return detection.Result{}, err
		}
		cov.examineResource(id)
		if len(records) == 0 || !isLogStorage(records[0]) {
			continue
		}
		retention := records[0].RetentionDays
		if retention != nil && *retention > 0 && domain.DecimalOf(*retention).CmpTo(keep) <= 0 {
			continue
		}
		for _, t := range costs[id] {
			if t.cost.Sign() <= 0 {
				cov.examine(t)
				continue
			}
			weeks, err := weeklySize(ctx, rc, id, t.window.To)
			if err != nil {
				return detection.Result{}, err
			}
			if weeks == nil {
				cov.omit(t)
				cov.short = appendNew(cov.short, id)
				continue
			}
			cov.examine(t)
			if growing(weeks) < growthWeeks {
				continue
			}
			t, err := named(ctx, rc, t)
			if err != nil {
				return detection.Result{}, err
			}
			dr, ok, err := r.draft(ctx, rc, t, records[0], weeks, minSavings)
			if err != nil {
				return detection.Result{}, err
			}
			if !ok {
				continue
			}
			if err := addFinding(ctx, rc, r.ID(), &res, dr); err != nil {
				return detection.Result{}, err
			}
		}
	}
	unlinked, err := rc.Analytics.UnlinkedMetricAliases(ctx, []string{domain.MetricStorageUsed})
	if err != nil {
		return detection.Result{}, err
	}
	if err := cov.useNames(ctx, rc); err != nil {
		return detection.Result{}, err
	}
	var notes []string
	if len(cov.short) > 0 {
		notes = append(notes, fmt.Sprintf("%s %s no storage size samples in one of the last %d weeks: %s.",
			plural(len(cov.short), "resource"), hasHave(len(cov.short)), storageWeeks, nameList(cov.short)))
	}
	cov.short = nil
	notes = append(notes, cov.notes(0, unlinked, "storage size samples")...)
	if len(cov.examinedOnly()) == 0 && len(cov.omitted) > 0 {
		out := detection.NotEnoughHistory(0, storageWeeks*7)
		out.Reason = fmt.Sprintf("Needs storage size samples in each of the last %d weeks.", storageWeeks)
		return out, nil
	}
	return cov.result(res, 0, notes), nil
}

// weeklySize returns the average stored size of each of the 7 weeks that end
// on the day, oldest first, or nil when a week has no samples.
func weeklySize(ctx context.Context, rc detection.RuleContext, resource string, end domain.Date) ([]domain.Decimal, error) {
	p := domain.Period{From: end.AddDays(1 - 7*storageWeeks), To: end}
	hours, err := rc.Analytics.MetricHours(ctx, resource, domain.MetricStorageUsed, p)
	if err != nil {
		return nil, err
	}
	sums, counts := make([]domain.Decimal, storageWeeks), make([]int, storageWeeks)
	for _, h := range hours {
		w := p.From.DaysUntil(h.Day) / 7
		if w < 0 || w >= storageWeeks {
			continue
		}
		sums[w] = sums[w].Add(h.Sum)
		counts[w] += h.Count
	}
	out := make([]domain.Decimal, storageWeeks)
	for i := range out {
		if counts[i] == 0 {
			return nil, nil
		}
		out[i] = sums[i].Quo(domain.DecimalOf(int64(counts[i])))
	}
	return out, nil
}

// growing counts the changes from week to week with growth.
func growing(weeks []domain.Decimal) int {
	n := 0
	for i := 1; i < len(weeks); i++ {
		if weeks[i].CmpTo(weeks[i-1]) > 0 {
			n++
		}
	}
	return n
}

// dailyLogs returns the daily log volume I: the sum of the log_ingested_bytes
// samples of the window ÷ the days with samples. With no such samples, it is
// the Theil-Sen slope of the daily stored size, and observed is false.
func dailyLogs(ctx context.Context, rc detection.RuleContext, resource string, window domain.Period) (domain.Decimal, bool, error) {
	hours, err := rc.Analytics.MetricHours(ctx, resource, domain.MetricLogIngested, window)
	if err != nil {
		return zero, false, err
	}
	if days := analytics.MetricDays(hours); len(days) > 0 {
		total := zero
		for _, d := range days {
			total = total.Add(d.Sum)
		}
		return total.Quo(domain.DecimalOf(int64(len(days)))), true, nil
	}
	hours, err = rc.Analytics.MetricHours(ctx, resource, domain.MetricStorageUsed, window)
	if err != nil {
		return zero, false, err
	}
	var points []stats.Point
	for _, d := range analytics.MetricDays(hours) {
		points = append(points, stats.Point{X: domain.DecimalOf(int64(window.From.DaysUntil(d.Day))), Y: d.Sum.Quo(domain.DecimalOf(int64(d.Count)))})
	}
	slope, _, err := stats.TheilSen(points)
	if err != nil {
		return zero, false, nil
	}
	if slope.Sign() < 0 {
		slope = zero
	}
	return slope, false, nil
}

func (r logRetention) draft(ctx context.Context, rc detection.RuleContext, t target, record analytics.InventoryRecord, weeks []domain.Decimal, minSavings domain.Decimal) (draft, bool, error) {
	res := t.name
	stored, ok, err := rc.Analytics.LatestSample(ctx, t.resource(), domain.MetricStorageUsed, t.window.To)
	if err != nil || !ok {
		return draft{}, false, err
	}
	daily, measured, err := dailyLogs(ctx, rc, t.resource(), t.window)
	if err != nil {
		return draft{}, false, err
	}
	observed := []savings.Assumption{
		observedValue(savings.ObservedStoredSize, "Stored size, newest sample", savings.UnitBytes, stored),
		observedValue(savings.ObservedDailyLogs, "New logs each day", savings.UnitBytes, daily),
	}
	if !measured {
		observed = append(observed, observedText("no_logs_expire", "No logs expire now", "The daily log volume is the growth of the stored size each day."))
	}
	e, ok, err := estimate(r.ID(), t, observed, minSavings, "")
	if err != nil || !ok {
		return draft{}, false, err
	}
	rf := &refs{}
	first, last := weeks[0], weeks[len(weeks)-1]
	grown := growing(weeks)
	weeksPeriod := domain.Period{From: t.window.To.AddDays(1 - 7*storageWeeks), To: t.window.To}
	dr := draft{
		group: t.group, riskPeriod: t.window, baseRisk: domain.RiskMedium,
		title: fmt.Sprintf("Logs in %s may be kept too long", res),
		why: fmt.Sprintf("Storage cost often continues to grow until someone sets a retention or lifecycle rule. The cost of %s is about %s a month.",
			res, moneyText(t.money(t.baseline))),
		riskReason: "A retention rule deletes old logs. Make sure that nothing reads them.",
		strength:   fmt.Sprintf("The stored size grew in %d of the last %d changes from week to week.", grown, storageWeeks-1),
	}
	retention := "Not in inventory"
	switch {
	case record.RetentionDays == nil:
		dr.lower = append(dr.lower, fmt.Sprintf("The inventory has no retention setting for %s, so the tool cannot tell if the growth is planned.", res))
		dr.missingData = append(dr.missingData, "The retention setting of "+res)
	case *record.RetentionDays == 0:
		retention = "Never expires"
	default:
		retention = plural(int(*record.RetentionDays), "day")
	}
	if !measured {
		dr.lower = append(dr.lower, fmt.Sprintf("The tool has no log volume samples of %s, so it uses the growth of the stored size.", res))
		dr.missingData = append(dr.missingData, "The daily log volume of "+res)
	}
	dr.observation = domain.Observation{
		Summary: fmt.Sprintf("The weekly average of stored logs in %s grew from %s in the first week to %s in the last week of the last %d weeks. "+
			"They grew in %d of the %d changes from week to week. New logs arrive at %s each day.",
			res, savings.BytesText(first), savings.BytesText(last), storageWeeks, grown, storageWeeks-1, savings.BytesText(daily)),
		Observed: cleanValue(last, "bytes"), Baseline: ptr(cleanValue(first, "bytes")), Difference: ptr(cleanValue(last.Sub(first), "bytes")),
		ChangeRatio: ratio(first, last), Period: weeksPeriod, Method: "Average stored size of each 7-day week, and the newest inventory record.",
		Chart: rf.daily(t.resource(), domain.MetricStorageUsed, weeksPeriod),
	}
	dr.evidence = []domain.EvidenceItem{
		{ID: "E1", Label: fmt.Sprintf("Stored size, weekly average, first and last of the last %d weeks", storageWeeks), Value: cleanValue(last, "bytes"),
			Previous: ptr(cleanValue(first, "bytes")), QueryRef: rf.samples(t.resource(), domain.MetricStorageUsed, weeksPeriod)},
		{ID: "E2", Label: "New logs each day", Value: cleanValue(daily, "bytes"), QueryRef: rf.samples(t.resource(), logsMetric(measured), t.window)},
		{ID: "E3", Label: "Retention setting", Value: textValue(retention), QueryRef: rf.inventory(t.resource())},
		t.costEvidence(rf, "E4"),
	}
	dr.withSavings(e)
	return dr, true, rf.err
}

func logsMetric(measured bool) string {
	if measured {
		return domain.MetricLogIngested
	}
	return domain.MetricStorageUsed
}
