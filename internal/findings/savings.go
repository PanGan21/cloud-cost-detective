package findings

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// applyOverrides calculates the estimate of each optimization finding of the
// run again with the stored overrides of the user, and sets the impact.
func (s *Service) applyOverrides(ctx context.Context, outcomes []detection.Outcome, shared map[string]bool) error {
	overrides, err := s.store.Overrides(ctx)
	if err != nil {
		return err
	}
	for i := range outcomes {
		o := &outcomes[i]
		for j := range o.Result.Findings {
			d := &o.Result.Findings[j]
			if d.Savings == nil {
				continue
			}
			scopeKey, err := domain.ScopeKey(d.Scope)
			if err != nil {
				return err
			}
			key, err := domain.FindingKey(o.Rule.ID(), o.Rule.Kind(), scopeKey, domain.Date{})
			if err != nil {
				return err
			}
			if len(overrides[key]) == 0 {
				continue
			}
			e, err := savings.Calculate(savings.InputOf(o.Rule.ID(), *d.Savings), overrides[key], s.priceFinder(ctx, d.Scope, d.Observation.Period))
			if err != nil {
				return err
			}
			d.Savings = &e
			d.Impact = impactOf(e)
			steps, err := s.estimateSteps(ctx, o.Rule, d.Scope, e, shared)
			if err != nil {
				return err
			}
			if steps != nil {
				d.NextSteps = *steps
			}
		}
	}
	return nil
}

// estimateSteps fills the next steps of a finding again with a new estimate, when the steps of its rule use values of
// the estimate. Else it returns nil. shared are the resource names that more than one resource has.
func (s *Service) estimateSteps(ctx context.Context, rule detection.Rule, scope domain.Scope, e savings.Estimate,
	shared map[string]bool) (*domain.NextSteps, error) {
	r, ok := rule.(detection.EstimateSteps)
	if !ok {
		return nil, nil
	}
	resource := scopeValue(scope, domain.DimensionResource)
	names, err := s.engine.DisplayNames(ctx, []string{resource}, shared)
	if err != nil {
		return nil, err
	}
	steps, err := r.StepsOf(scope, names[resource], e)
	if err != nil {
		return nil, err
	}
	return &steps, nil
}

// impactOf returns the impact of an optimization finding: the expected value of
// its estimate, or zero when the price source is none (section 5.4.4).
func impactOf(e savings.Estimate) domain.Money {
	if !e.Estimated() {
		return domain.Money{Amount: domain.DecimalOf(0), Currency: e.Baseline.Currency}
	}
	return domain.Money{Amount: e.Expected.Round(10), Currency: e.Baseline.Currency}
}

// priceFinder finds the price of a smaller type for the resource of a scope,
// in the order of section 5.5: the observed rate of that SKU in the window, then a user price.
func (s *Service) priceFinder(ctx context.Context, scope domain.Scope, window domain.Period) savings.PriceFinder {
	return func(typeName string) (savings.TypePrice, error) {
		provider, account := scopeValue(scope, domain.DimensionProvider), scopeValue(scope, domain.DimensionBillingAccount)
		resource := scopeValue(scope, domain.DimensionResource)
		currency := scope.Currencies[0]
		usage, err := s.engine.UsageOf(ctx, provider, account, resource, currency, window, false)
		if err != nil {
			return savings.TypePrice{}, err
		}
		regions, err := s.engine.RegionOf(ctx, provider, account, resource)
		if err != nil {
			return savings.TypePrice{}, err
		}
		region := ""
		if len(regions) == 1 {
			region = regions[0]
		}
		rate, ok, err := s.engine.SKURate(ctx, analytics.RateQuery{
			Provider: provider, Account: account, Region: region, Currency: currency, SKU: typeName, Unit: usage.Unit, Period: window,
		})
		if err != nil {
			return savings.TypePrice{}, err
		}
		if ok {
			return savings.TypePrice{Source: savings.PriceObserved, Rate: rate, Detail: savings.RateDetail(typeName, rate, currency, usage.Unit)}, nil
		}
		prices, err := s.store.Prices(ctx)
		if err != nil {
			return savings.TypePrice{}, err
		}
		p, ok, note := savings.MatchPrice(prices, savings.PriceQuery{
			Provider: provider, SKUOrType: typeName, Region: region, Unit: usage.Unit, Currency: currency,
		})
		if !ok {
			if note == "" {
				note = fmt.Sprintf("No price for %s.", typeName)
			}
			return savings.TypePrice{Note: note}, nil
		}
		return savings.TypePrice{Source: savings.PriceUser, Rate: p.Amount.Amount, Detail: savings.RateDetail(typeName, p.Amount.Amount, currency, usage.Unit)}, nil
	}
}

// SavingsChange is the answer to a change of an assumption: the new estimate, impact, and priority.
type SavingsChange struct {
	Savings  storage.Savings
	Impact   domain.Money
	Priority domain.Decimal
}

// errNoAssumption is the error of an assumption that the finding does not have. It does not repeat the ID of the request (section 10.1).
var errNoAssumption = domain.Errorf(domain.KindNotFound, "Open the finding to see the assumptions that you can change.",
	"This finding has no assumption with this ID that you can change.")

// ChangeAssumption stores the value of an assumption of an optimization
// finding, or deletes the override when value is nil. It calculates the
// estimate, the impact, and the priority again at once (section 5.5).
func (s *Service) ChangeAssumption(ctx context.Context, key, id string, value *string) (SavingsChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.finding(ctx, key)
	if err != nil {
		return SavingsChange{}, err
	}
	if f.Savings == nil {
		return SavingsChange{}, domain.Errorf(domain.KindNotFound, "Only optimization findings have assumptions.",
			"This finding has no savings estimate.")
	}
	i := slices.IndexFunc(savings.Assumptions(f.RuleID), func(a savings.Assumption) bool { return a.ID == id })
	if i < 0 {
		return SavingsChange{}, errNoAssumption
	}
	def := savings.Assumptions(f.RuleID)[i]
	if value != nil {
		v, err := validAssumption(def, *value)
		if err != nil {
			return SavingsChange{}, err
		}
		value = &v
	}
	all, err := s.store.Overrides(ctx)
	if err != nil {
		return SavingsChange{}, err
	}
	overrides := all[key]
	if overrides == nil {
		overrides = map[string]string{}
	}
	// A save of the value that the estimate uses already, or a reset with no override, changes no value, so the history gets no line.
	// The estimate still uses the prices of now.
	stored, hasOverride := overrides[id]
	if value != nil && !hasOverride && *value == def.Default {
		value = nil
	}
	same := (value == nil && !hasOverride) || (value != nil && hasOverride && *value == stored)
	old := currentValue(f.Savings.Estimate, def)
	if value == nil {
		delete(overrides, id)
	} else {
		overrides[id] = *value
	}
	e, err := savings.Calculate(savings.InputOf(f.RuleID, f.Savings.Estimate), overrides, s.priceFinder(ctx, f.Scope, f.Observation.Period))
	if err != nil {
		return SavingsChange{}, err
	}
	out := SavingsChange{Savings: storage.Savings{Estimate: e, Measured: f.Savings.Measured}, Impact: impactOf(e)}
	out.Priority = Priority(out.Impact.Amount, f.Confidence, f.Risk)
	change := storage.SavingsChange{Key: key, Savings: out.Savings, Impact: out.Impact, Priority: out.Priority}
	if change.NextSteps, err = s.ruleSteps(ctx, f, e); err != nil {
		return SavingsChange{}, err
	}
	if !same {
		note := changedText(def, old, currentValue(e, def), value == nil)
		change.Event = &storage.FindingEvent{FindingKey: key, RunID: f.LastSeenRun, At: s.now(), Kind: domain.EventAssumptionChanged, Note: note}
	}
	err = s.store.SaveOverride(ctx, storage.OverrideChange{AssumptionID: id, Value: value, At: s.now(), SavingsChange: change})
	if err != nil {
		return SavingsChange{}, err
	}
	return out, nil
}

// ruleSteps fills the next steps of a stored finding again with a new estimate, or returns nil (estimateSteps).
func (s *Service) ruleSteps(ctx context.Context, f storage.Finding, e savings.Estimate) (*domain.NextSteps, error) {
	i := slices.IndexFunc(s.rules, func(r detection.Rule) bool { return r.ID() == f.RuleID })
	if i < 0 {
		return nil, nil
	}
	shared, err := s.engine.SharedNames(ctx)
	if err != nil {
		return nil, err
	}
	return s.estimateSteps(ctx, s.rules[i], f.Scope, e, shared)
}

// validAssumption checks a value against the unit and the range of an assumption.
func validAssumption(def savings.Assumption, value string) (string, error) {
	value = strings.TrimSpace(value)
	if def.Unit == savings.UnitText {
		if value == "" {
			return "", domain.Errorf(domain.KindInvalid, "Type a name, or reset the assumption.", "%s cannot be empty.", def.Text)
		}
		return value, nil
	}
	// The errors name the assumption and its range, never the value of the request (section 10.1).
	fix := fmt.Sprintf("Use a value from %s to %s.", domain.Grouped(def.Min.String(), "-"), domain.Grouped(def.Max.String(), "-"))
	v, err := domain.ParseDecimal(value)
	if err != nil {
		return "", domain.Errorf(domain.KindInvalid, fix, "The value of %q is not a number.", def.Text)
	}
	if _, err := v.Int64(); err != nil && def.Unit == savings.UnitDays {
		return "", domain.Errorf(domain.KindInvalid, "Enter a whole number of days, for example 30.", "The value of %q is not a whole number of days.", def.Text)
	}
	if v.CmpTo(*def.Min) < 0 || v.CmpTo(*def.Max) > 0 {
		return "", domain.Errorf(domain.KindInvalid, fix, "The value of %q is outside the allowed range.", def.Text)
	}
	return savings.Plain(v), nil
}

func currentValue(e savings.Estimate, def savings.Assumption) string {
	for _, a := range e.Assumptions {
		if a.ID == def.ID {
			return a.Value
		}
	}
	return def.Default
}

// changedText is the history line of a change, for example `Changed "Keep logs for" from 90 to 30 days.`.
func changedText(def savings.Assumption, from, to string, reset bool) string {
	unit := map[savings.Unit]string{savings.UnitPercent: " %", savings.UnitDays: " days"}[def.Unit]
	show := func(v string) string {
		if v == "" {
			return "Not set"
		}
		return v
	}
	if reset {
		return fmt.Sprintf("Reset %q to the default %s%s.", def.Text, show(def.Default), unit)
	}
	return fmt.Sprintf("Changed %q from %s to %s%s.", def.Text, show(from), show(to), unit)
}

// Totals returns the potential savings totals of the open, active
// optimization findings in each currency (section 5.5).
func Totals(all []storage.Finding) []savings.Total {
	var items []savings.Item
	for _, f := range all {
		t, err := domain.FindingTypeOf(f.RuleID)
		if err != nil || t != domain.FindingOptimize || f.Status != domain.ReviewOpen || f.DetectionState != domain.DetectionActive {
			continue
		}
		it := savings.Item{RuleID: f.RuleID, Currency: f.Impact.Currency, Resource: savings.ResourceKey(f.Scope)}
		if f.Savings != nil {
			it.Estimate = &f.Savings.Estimate
		}
		items = append(items, it)
	}
	return savings.Totals(items)
}

// reportingZoneSetting is the setting of the reporting time zone, in which the resolve date is a calendar date.
const reportingZoneSetting = "reporting_time_zone"

// reportingZone returns the reporting time zone of the settings, or the time zone of the computer.
func reportingZone(stored map[string]json.RawMessage) (*time.Location, error) {
	raw, ok := stored[reportingZoneSetting]
	if !ok {
		return time.Local, nil
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return nil, fmt.Errorf("read setting %s: %w", reportingZoneSetting, err)
	}
	return time.LoadLocation(name)
}

// resolveDate returns the resolve date R of a resolve at the time: its date in the reporting time zone.
func (s *Service) resolveDate(ctx context.Context, at time.Time) (domain.Date, error) {
	stored, err := s.store.Settings(ctx)
	if err != nil {
		return domain.Date{}, err
	}
	zone, err := reportingZone(stored)
	if err != nil {
		return domain.Date{}, err
	}
	local := at.In(zone)
	return domain.NewDate(local.Year(), local.Month(), local.Day()), nil
}

// measurements calculates the measured savings of each resolved finding with
// an estimate (section 5.5). current are the stored findings, reviews their latest review actions.
func (s *Service) measurements(ctx context.Context, accounts []detection.AccountCoverage, current []storage.Finding,
	reviews map[string]storage.ReviewEvent) (map[string]savings.Measurement, error) {
	resolved, err := s.resolveDates(ctx, current, reviews)
	if err != nil {
		return nil, err
	}
	out := map[string]savings.Measurement{}
	for _, f := range current {
		r, ok := resolved[f.Key]
		if !ok || f.Savings == nil {
			continue
		}
		m, err := s.measure(ctx, f, r, accounts, current, resolved)
		if err != nil {
			return nil, err
		}
		out[f.Key] = m
	}
	return out, nil
}

// resolveDates returns the resolve date of each resolved finding, by key: the
// stored date of its measurement, or the date of its latest resolve action.
// Anomaly findings have a resolve date too, for the caveats of the other findings of their resource.
func (s *Service) resolveDates(ctx context.Context, current []storage.Finding, reviews map[string]storage.ReviewEvent) (map[string]domain.Date, error) {
	out := map[string]domain.Date{}
	for _, f := range current {
		if f.Status != domain.ReviewResolved {
			continue
		}
		if f.Savings != nil && f.Savings.Measured != nil {
			out[f.Key] = f.Savings.Measured.ResolvedOn
			continue
		}
		review, ok := reviews[f.Key]
		if !ok || review.Action != domain.ActionResolve {
			continue
		}
		r, err := s.resolveDate(ctx, review.At)
		if err != nil {
			return nil, err
		}
		out[f.Key] = r
	}
	return out, nil
}

// measure calculates the measured savings of one finding that the user resolved on r.
func (s *Service) measure(ctx context.Context, f storage.Finding, r domain.Date, accounts []detection.AccountCoverage,
	all []storage.Finding, resolved map[string]domain.Date) (savings.Measurement, error) {
	m := savings.Waiting(r)
	acc, ok := detection.AccountOf(f.Scope)
	if !ok {
		return m, nil
	}
	i := slices.IndexFunc(accounts, func(a detection.AccountCoverage) bool { return a.Account == acc })
	if i < 0 {
		return m, nil
	}
	cov := accounts[i]
	if m.After.To.Compare(cov.ReferenceDate) > 0 {
		return m, nil
	}
	resource := scopeValue(f.Scope, domain.DimensionResource)
	in := savings.MeasureInput{ResolvedOn: r, ReferenceDate: cov.ReferenceDate, Account: acc.ID}
	var skus []string
	for _, w := range []struct {
		dst *savings.Window
		p   domain.Period
	}{{&in.Before, m.Before}, {&in.After, m.After}} {
		u, err := s.engine.UsageOf(ctx, acc.Provider, acc.ID, resource, acc.Currency, w.p, f.RuleID == savings.RuleK8sRequests)
		if err != nil {
			return m, err
		}
		*w.dst = savings.Window{Cost: u.Cost, Quantity: u.Quantity, Unit: u.Unit, MissingDays: missingIn(cov, w.p)}
		skus = append(skus, u.SKUs...)
		if f.RuleID == savings.RuleInferenceUnitCost {
			if err := s.driverQuantity(ctx, resource, w.p, w.dst); err != nil {
				return m, err
			}
		}
	}
	in.Caveats = caveats(f, resource, skus, domain.Period{From: m.Before.From, To: m.After.To}, all, resolved)
	return savings.Measure(in, s.now()), nil
}

// driverQuantity sets the quantity of a window of an inference finding to the sum of the samples of its driver metric.
func (s *Service) driverQuantity(ctx context.Context, resource string, p domain.Period, w *savings.Window) error {
	for _, metric := range []string{domain.MetricInferenceToks, domain.MetricInferenceReqs} {
		hours, err := s.engine.MetricHours(ctx, resource, metric, p)
		if err != nil {
			return err
		}
		if len(hours) == 0 {
			continue
		}
		total := domain.DecimalOf(0)
		for _, h := range hours {
			total = total.Add(h.Sum)
		}
		w.Quantity, w.Unit = &total, metric
		return nil
	}
	w.Quantity, w.Unit = nil, ""
	return nil
}

// missingIn counts the days of the period with no data of the account, also the days before its first date.
func missingIn(cov detection.AccountCoverage, p domain.Period) int {
	n := 0
	for d := p.From; d.Compare(p.To) <= 0; d = d.AddDays(1) {
		if d.Compare(cov.FirstDate) < 0 || slices.Contains(cov.MissingDays, d) {
			n++
		}
	}
	return n
}

// caveats are the other resolves of the resource and the price changes of its SKUs inside the windows.
func caveats(f storage.Finding, resource string, skus []string, span domain.Period, all []storage.Finding, resolved map[string]domain.Date) []string {
	var out []string
	acc, _ := detection.AccountOf(f.Scope)
	for _, o := range all {
		if o.Key == f.Key {
			continue
		}
		other, ok := detection.AccountOf(o.Scope)
		if !ok || other != acc {
			continue
		}
		r, isResolved := resolved[o.Key]
		switch {
		case isResolved && scopeValue(o.Scope, domain.DimensionResource) == resource && span.Contains(r):
			out = append(out, fmt.Sprintf("Another finding of %s was resolved on %s.", resource, r.Time().Format("Jan 2, 2006")))
		case o.RuleID == "anomaly.unit_rate_change" && o.EventStart != nil && o.EventEnd != nil &&
			slices.Contains(skus, scopeValue(o.Scope, domain.DimensionSKU)) &&
			o.EventStart.Compare(span.To) <= 0 && span.From.Compare(*o.EventEnd) <= 0:
			out = append(out, fmt.Sprintf("The price of %s changed on %s.", scopeValue(o.Scope, domain.DimensionSKU), o.EventStart.Time().Format("Jan 2, 2006")))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// measuredNote is the history line of a new measurement, or "" when the result did not change.
func measuredNote(old *savings.Measurement, m savings.Measurement, currency domain.Currency) string {
	text := func(m savings.Measurement) string {
		switch m.Status {
		case savings.MeasuredDone:
			return fmt.Sprintf("Measured savings: %s %s a month.", domain.Grouped(m.Value.Round(currency.MinorUnits()).String(), "−"), currency)
		case savings.MeasuredNotMeasurable:
			return "Not measurable: " + m.Reason
		}
		return ""
	}
	now := text(m)
	if now == "" || (old != nil && text(*old) == now) {
		return ""
	}
	return now
}

// addMeasurements adds the measured savings of the resolved findings to the
// changes of a run, with a history line for each new result.
func (s *Service) addMeasurements(ctx context.Context, c *storage.AnalysisChanges, current []storage.Finding) error {
	if c.Run.ReferenceDate == nil {
		return nil
	}
	accounts, err := s.accounts(ctx)
	if err != nil {
		return err
	}
	reviews, err := s.store.LatestReviews(ctx)
	if err != nil {
		return err
	}
	measured, err := s.measurements(ctx, accounts, current, reviews)
	if err != nil {
		return err
	}
	c.Measured = measured
	for _, f := range current {
		m, ok := measured[f.Key]
		if !ok {
			continue
		}
		if note := measuredNote(f.Savings.Measured, m, f.Impact.Currency); note != "" {
			c.Events = append(c.Events, event(c.Run, f.Key, domain.EventMeasured, note))
		}
	}
	return nil
}

// TypeSuggestions returns the types that "Smaller type" of an oversized finding suggests: the SKUs of the bill in the
// services of the resource with its consumed unit, and the types of the user prices of its provider with that unit. The current type is not one of them.
func (s *Service) TypeSuggestions(ctx context.Context, f storage.Finding) ([]string, error) {
	if f.RuleID != savings.RuleOversized || f.Savings == nil {
		return nil, nil
	}
	unit, current := "", ""
	for _, a := range f.Savings.Estimate.Assumptions {
		switch a.ID {
		case savings.ObservedConsumedUnit:
			unit = a.Value
		case savings.ObservedInstanceType:
			current = a.Value
		}
	}
	if unit == "" {
		return []string{}, nil
	}
	provider := scopeValue(f.Scope, domain.DimensionProvider)
	out, err := s.engine.SKUsLike(ctx, provider, scopeValue(f.Scope, domain.DimensionResource), unit)
	if err != nil {
		return nil, err
	}
	prices, err := s.store.Prices(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range prices {
		if p.Provider == provider && strings.EqualFold(strings.TrimSpace(p.Unit), unit) {
			out = append(out, p.SKUOrType)
		}
	}
	out = slices.DeleteFunc(out, func(name string) bool { return name == current })
	slices.Sort(out)
	return slices.Compact(out), nil
}
