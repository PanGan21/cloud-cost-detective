package ingest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// obsState collects the issues of one row of a metrics or an inventory file.
type obsState struct {
	n      *normalizer
	kind   domain.ImportKind
	values []string
	issues []issue
}

// maxMetricValue is the largest absolute value of a metric sample.
const maxMetricValue = 1e15

func (o *obsState) add(code domain.ProblemCode, f domain.BillingField, value, detail string) {
	o.issues = append(o.issues, issue{code: code, field: f, value: value, detail: detail})
}

// text returns a field value. An empty required field is an error.
func (o *obsState) text(f domain.BillingField) string {
	v := o.n.value(f, o.values)
	if v == "" && f.RequiredIn(o.kind) {
		o.add(domain.ProblemRequiredFieldEmpty, f, "", "")
	}
	return v
}

func (o *obsState) rejected() bool {
	return slices.ContainsFunc(o.issues, func(is issue) bool { return is.code.Level() == domain.LevelError })
}

// errors returns the errors of a rejected row. Its warnings and information
// lines do not count, because the tool does not keep the row.
func (o *obsState) errors() []issue {
	return slices.DeleteFunc(o.issues, func(is issue) bool { return is.code.Level() != domain.LevelError })
}

// number reads a decimal number with the decimal separator of the mapping. It records the problem when it cannot.
func (o *obsState) number(f domain.BillingField, text string) (float64, bool) {
	s := text
	if o.n.decimalComma {
		var ok bool
		if s, ok = commaToPoint(s); !ok {
			o.issues = append(o.issues, o.n.amountIssue(f, text))
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		o.issues = append(o.issues, o.n.amountIssue(f, text))
		return 0, false
	}
	return v, true
}

// instant reads a date-time field. A value with no offset uses the source time zone.
func (o *obsState) instant(f domain.BillingField, text string, needTime bool) (time.Time, bool) {
	tv, ok := o.n.dates[f].parse(text, o.n.loc)
	if !ok || (needTime && tv.dateOnly) {
		o.add(domain.ProblemDateInvalid, f, text, "")
		return time.Time{}, false
	}
	if !o.n.checkedAt.IsZero() {
		checked := domain.DateOf(o.n.checkedAt.In(o.n.loc))
		if tv.date.Compare(checked) > 0 {
			o.add(domain.ProblemTimeFuture, f, text, checked.String())
		}
	}
	return tv.instant, true
}

// labels reads the Labels field, in the format of Tags (section 5.1.5). It returns the labels and their sorted text.
func (o *obsState) labels() (map[string]string, string) {
	text := o.text(domain.FieldLabels)
	raw, err := parseTagText(text)
	var labels map[string]string
	if err == nil {
		labels, _, _, err = normalizeTags(raw, tagRules{})
	}
	if err != nil {
		o.add(domain.ProblemValueInvalid, domain.FieldLabels, text, "")
		return nil, ""
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + labels[k]
	}
	return labels, strings.Join(parts, ";")
}

// metricRow normalizes one row of a metrics file (section 5.1.8). It returns
// the sample, or nil if the row has an error, and all issues of the row.
func (n *normalizer) metricRow(values []string) (*storage.MetricSample, []issue) {
	o := &obsState{n: n, kind: domain.KindMetrics, values: values}
	m := &storage.MetricSample{Alias: o.text(domain.FieldResourceID), MetricName: o.text(domain.FieldMetricName)}
	if ts := o.text(domain.FieldTimestamp); ts != "" {
		m.Time, _ = o.instant(domain.FieldTimestamp, ts, true)
	}
	valueOK := false
	valueText := o.text(domain.FieldValue)
	if valueText != "" {
		m.Value, valueOK = o.number(domain.FieldValue, valueText)
	}
	// The rules add metric values as decimals, so a value above the limit is an error, not a sum that cannot be stored.
	if valueOK && math.Abs(m.Value) > maxMetricValue {
		o.add(domain.ProblemValueTooLarge, domain.FieldValue, valueText, "")
		valueOK = false
	}
	unit := o.text(domain.FieldUnit)
	m.Unit = strings.TrimSpace(unit)
	if known, ok := domain.MetricOf(m.MetricName); ok {
		if canonical, found := domain.CanonicalUnit(unit); unit != "" && (!found || canonical != known.Unit) {
			o.add(domain.ProblemUnitInvalid, domain.FieldUnit, unit,
				fmt.Sprintf("Use %s for %s. The tool does not convert units.", known.Unit, known.Name))
		}
		m.Unit = known.Unit
		switch {
		case valueOK && (known.Type == domain.MetricCount || domain.IsKubernetesMetric(known.Name)) && m.Value < 0:
			o.add(domain.ProblemCountNegative, domain.FieldValue, valueText, "")
		case valueOK && known.Unit == domain.UnitPercent && (m.Value < 0 || m.Value > 100):
			o.add(domain.ProblemPercentOutOfRange, domain.FieldValue, strconv.FormatFloat(m.Value, 'f', -1, 64), "")
		}
	} else if canonical, found := domain.CanonicalUnit(unit); found {
		m.Unit = canonical
	}
	m.Labels, m.LabelKey = o.labels()
	if o.rejected() {
		return nil, o.errors()
	}
	return m, o.issues
}

// inventoryRow normalizes one row of an inventory file (section 5.1.9). It
// returns the record, or nil if the row has an error, and all issues of the row.
func (n *normalizer) inventoryRow(values []string) (*storage.InventoryRecord, []issue) {
	o := &obsState{n: n, kind: domain.KindInventory, values: values}
	r := &storage.InventoryRecord{
		Alias: o.text(domain.FieldResourceID), State: strings.ToLower(o.text(domain.FieldState)),
		AttachedTo: o.text(domain.FieldAttachedTo), InstanceType: o.text(domain.FieldInstanceType),
	}
	if t := o.text(domain.FieldResourceType); t != "" {
		r.ResourceType = domain.ResourceType(strings.ToLower(t))
		if !r.ResourceType.Valid() {
			r.ResourceType = domain.ResourceOther
			o.add(domain.ProblemResourceTypeUnknown, domain.FieldResourceType, t, "")
		}
	}
	if at := o.text(domain.FieldObservedAt); at != "" {
		r.ObservedAt, _ = o.instant(domain.FieldObservedAt, at, false)
	}
	o.size(r)
	if v := o.text(domain.FieldRetentionDays); v != "" {
		days, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || days < 0 {
			o.add(domain.ProblemValueInvalid, domain.FieldRetentionDays, v, "")
		} else {
			r.RetentionDays = &days
		}
	}
	r.Labels, _ = o.labels()
	if o.rejected() {
		return nil, o.errors()
	}
	return r, o.issues
}

// size reads Size and SizeUnit and stores the size in bytes. A size needs a known unit.
func (o *obsState) size(r *storage.InventoryRecord) {
	text, unit := o.text(domain.FieldSize), o.text(domain.FieldSizeUnit)
	bytes, known := domain.SizeUnitBytes(unit)
	if (text != "" || unit != "") && !known {
		o.add(domain.ProblemValueInvalid, domain.FieldSizeUnit, unit, "")
	}
	if text == "" {
		return
	}
	if v, ok := o.number(domain.FieldSize, text); ok && known {
		v *= bytes
		r.SizeBytes = &v
	}
}

// series is the sample times of one series: one alias, one metric name, and one set of labels. A time is in Unix seconds.
type series struct {
	times []int64
}

// usualStep is the median time between two samples of the series, so that one gap in the data does not change it.
func (sr *series) usualStep() time.Duration {
	if len(sr.times) < 2 {
		return 0
	}
	slices.Sort(sr.times)
	steps := make([]int64, len(sr.times)-1)
	for i := range steps {
		steps[i] = sr.times[i+1] - sr.times[i]
	}
	slices.Sort(steps)
	return time.Duration(steps[len(steps)/2]) * time.Second
}

// observationStats collects the facts of the valid rows that the validation summary gives as one line each.
type observationStats struct {
	unknownNames map[string]int64
	unknownTypes map[string]int64
	series       map[string]*series
	period       *domain.Period
}

func newObservationStats() *observationStats {
	return &observationStats{unknownNames: map[string]int64{}, unknownTypes: map[string]int64{}, series: map[string]*series{}}
}

func (s *observationStats) add(row storage.StagedObservation, issues []issue) {
	if m := row.Metric; m != nil {
		if _, ok := domain.MetricOf(m.MetricName); !ok {
			s.unknownNames[m.MetricName]++
		}
		key := m.Alias + "\x1f" + m.MetricName + "\x1f" + m.LabelKey
		sr, ok := s.series[key]
		if !ok {
			sr = &series{}
			s.series[key] = sr
		}
		sr.times = append(sr.times, m.Time.Unix())
		d := domain.DateOf(m.Time.UTC())
		s.period = widen(s.period, d, d)
	}
	if r := row.Inventory; r != nil {
		for _, is := range issues {
			if is.code == domain.ProblemResourceTypeUnknown {
				s.unknownTypes[strings.TrimSpace(is.value)]++
			}
		}
		d := domain.DateOf(r.ObservedAt.UTC())
		s.period = widen(s.period, d, d)
	}
}

// lines adds the information lines of section 5.1.8 that count all rows.
func (s *observationStats) lines(p *problemSet, kind domain.ImportKind) {
	if n, names := countNames(s.unknownNames); n > 0 {
		p.line(domain.ProblemMetricNameUnknown, domain.FieldMetricName, n,
			fmt.Sprintf("%s metric names that no rule uses: %s.", rowsVerb(n, kind, "has", "have"), names))
	}
	if n, values := countNames(s.unknownTypes); n > 0 {
		p.line(domain.ProblemResourceTypeUnknown, domain.FieldResourceType, n,
			fmt.Sprintf("%s resource types that the tool does not know: %s. The tool stores them with the type other.", rowsVerb(n, kind, "has", "have"), values))
	}
	var sparse int64
	for _, sr := range s.series {
		if sr.usualStep() > time.Hour {
			sparse += int64(len(sr.times))
		}
	}
	if sparse > 0 {
		p.line(domain.ProblemSamplesSparse, domain.FieldTimestamp, sparse, "Samples are more than 1 hour apart. Coverage counts whole hours.")
	}
}

// maxNames is the number of names that one problem line lists.
const maxNames = 10

// countNames returns the number of rows and the first sorted names, for
// example "disk_io, net_rx" or "a, b, ..., j, and 3 more".
func countNames(counts map[string]int64) (int64, string) {
	var n int64
	names := make([]string, 0, len(counts))
	for name, c := range counts {
		n += c
		names = append(names, name)
	}
	slices.Sort(names)
	if len(names) <= maxNames {
		return n, strings.Join(names, ", ")
	}
	return n, fmt.Sprintf("%s, and %d more", strings.Join(names[:maxNames], ", "), len(names)-maxNames)
}

// rowsVerb names a number of rows with the word of the kind and the verb that
// agrees with it, for example "1,200 samples have" or "1 record has".
func rowsVerb(n int64, kind domain.ImportKind, singular, plural string) string {
	word := rowWord(kind)
	if n == 1 {
		return "1 " + word + " " + singular
	}
	return domain.Grouped(strconv.FormatInt(n, 10), "-") + " " + word + "s " + plural
}

// rowWord is the word for one row of a kind: sample or record.
func rowWord(kind domain.ImportKind) string {
	if kind == domain.KindInventory {
		return "record"
	}
	return "sample"
}

// validateObservations validates, normalizes, and stages all rows of a mapped
// metrics or inventory import. It compares them with the workspace and writes
// the rejected rows to a CSV file in the archive.
func (in *Ingester) validateObservations(ctx context.Context, imp storage.Import, t *table, n *normalizer, files *fileCheck, rejectedPath string, progress storage.Progress) error {
	rejected, err := newRejectedWriter(rejectedPath, t.columns)
	if err != nil {
		return err
	}
	stager, err := in.store.BeginObservationStaging(ctx, imp.ID, imp.Kind)
	if err != nil {
		return errors.Join(err, rejected.close())
	}
	problems, stats := newProblemSet(), newObservationStats()
	var result storage.ValidationResult
	var ordinal int64
	err = t.each(ctx, func(r sourceRow, done float64) error {
		ordinal++
		if ordinal%1000 == 0 {
			progress(int(done*90), "Checking rows")
		}
		row := storage.StagedObservation{Ordinal: ordinal, SourceFile: r.file, SourceRow: r.row}
		var issues []issue
		is, bad := files.row(r.file)
		switch {
		case bad:
			issues = []issue{is}
		case r.extra > 0:
			issues = []issue{{code: domain.ProblemValueInvalid, value: strconv.Itoa(r.extra)}}
		case imp.Kind == domain.KindMetrics:
			row.Metric, issues = n.metricRow(r.values)
		default:
			row.Inventory, issues = n.inventoryRow(r.values)
		}
		if len(issues) > 0 {
			problems.add(issues, n.observationExample(imp.Kind, r))
		}
		if row.Metric == nil && row.Inventory == nil {
			result.RowsRejected++
			row.Values, row.Problems = rowValues(t.columns, r.values), rowProblems(issues)
			if err := rejected.write(r, row.Problems); err != nil {
				return err
			}
			return stager.Add(row)
		}
		stats.add(row, issues)
		return stager.Add(row)
	})
	err = errors.Join(err, stager.Close(), rejected.close())
	if err != nil {
		return err
	}
	// Each unknown resource type has one line with all values, not one line for each row.
	delete(problems.byKey, issue{code: domain.ProblemResourceTypeUnknown, field: domain.FieldResourceType})
	files.lines(problems)
	problems.dropRareHints(ordinal)
	stats.lines(problems, imp.Kind)
	progress(92, "Comparing rows with the workspace")
	counts, err := in.store.CompareObservations(ctx, imp.ID, imp.Kind)
	if err != nil {
		return err
	}
	compareLines(problems, imp.Kind, counts)
	result.Problems, result.ChargePeriod = problems.list(), stats.period
	_, err = in.store.FinishObservationValidation(ctx, imp.ID, counts, result)
	return err
}

// compareLines adds the information lines that come from the comparison with the workspace.
func compareLines(p *problemSet, kind domain.ImportKind, c storage.ObservationCounts) {
	source := map[domain.ImportKind]string{domain.KindMetrics: "metric", domain.KindInventory: "inventory"}[kind]
	if c.Differs > 0 {
		p.line(domain.ProblemDiffersFromWorkspace, "", c.Differs,
			fmt.Sprintf("%s from %ss already in the workspace. The tool keeps the earlier values.",
				rowsVerb(c.Differs, kind, "differs", "differ"), rowWord(kind)))
	}
	switch {
	case c.UnlinkedAliases == 1:
		p.line(domain.ProblemAliasUnlinked, domain.FieldResourceID, c.UnlinkedRows,
			fmt.Sprintf("1 %s resource has no link to the bill. Rules cannot use it. You can match it after the import.", source))
	case c.UnlinkedAliases > 1:
		p.line(domain.ProblemAliasUnlinked, domain.FieldResourceID, c.UnlinkedRows,
			fmt.Sprintf("%s %s resources have no link to the bill. Rules cannot use them. You can match them after the import.",
				domain.Grouped(strconv.FormatInt(c.UnlinkedAliases, 10), "-"), source))
	}
	if c.OutsideBilling > 0 {
		p.line(domain.ProblemOutsideBillingDates, domain.FieldTimestamp, c.OutsideBilling,
			fmt.Sprintf("%s outside the dates of the billing data.", rowsVerb(c.OutsideBilling, kind, "is", "are")))
	}
}
