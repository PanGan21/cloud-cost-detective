package ingest

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// rejectedFile is the name of the rejected-rows CSV file in the archive folder of an import.
const rejectedFile = "rejected.csv"

// maxExamples is the number of example rows of each problem.
const maxExamples = 20

// Validate validates, normalizes, and stages all rows of a mapped import
// (section 5.1, steps 5 to 7). It compares them with the active records and
// writes the rejected rows to a CSV file in the archive.
func (in *Ingester) Validate(ctx context.Context, id string, progress storage.Progress) error {
	imp, err := in.store.GetImport(ctx, id)
	if err != nil {
		return err
	}
	if imp.State != domain.ImportMapped || imp.Mapping == nil {
		return domain.Errorf(domain.KindConflict, "Accept a mapping first.", "Import %s is %s, not mapped.", id, imp.State)
	}
	dir := in.store.ImportArchiveDir(id)
	t, err := openTable(ctx, in.store.DB(), dir, imp.Files)
	if err != nil {
		return err
	}
	n, err := newNormalizer(*imp.Mapping, t.columns)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, rejectedFile+".tmp")
	fail := func(err error) error {
		_ = os.Remove(tmp)
		return errors.Join(err, in.store.DiscardStaged(context.WithoutCancel(ctx), id))
	}
	n.checkedAt = in.now()
	files := newFileCheck(t, *imp.Mapping)
	if imp.Kind != domain.KindBilling {
		if err := in.validateObservations(ctx, imp, t, n, files, tmp, progress); err != nil {
			return fail(err)
		}
		return os.Rename(tmp, filepath.Join(dir, rejectedFile))
	}
	result, err := in.stage(ctx, id, t, n, files, tmp, progress)
	if err != nil {
		return fail(err)
	}
	progress(92, "Comparing rows with the workspace")
	if _, err := in.store.FinishValidation(ctx, id, result); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, rejectedFile)); err != nil {
		return fmt.Errorf("write the rejected rows: %w", err)
	}
	return nil
}

// stage reads every row once, writes the staged rows and the rejected-rows
// file, and collects the problems.
func (in *Ingester) stage(ctx context.Context, id string, t *table, n *normalizer, files *fileCheck, rejectedPath string, progress storage.Progress) (storage.ValidationResult, error) {
	rejected, err := newRejectedWriter(rejectedPath, t.columns)
	if err != nil {
		return storage.ValidationResult{}, err
	}
	stager, err := in.store.BeginStaging(ctx, id)
	if err != nil {
		return storage.ValidationResult{}, errors.Join(err, rejected.close())
	}
	problems := newProblemSet()
	var result storage.ValidationResult
	var ordinal, valid int64
	currencies := map[domain.Currency]bool{}
	err = t.each(ctx, func(r sourceRow, done float64) error {
		ordinal++
		if ordinal%1000 == 0 {
			progress(int(done*90), "Checking rows")
		}
		var rec *storage.Record
		var issues []issue
		if is, bad := files.row(r.file); bad {
			issues = []issue{is}
		} else if r.extra > 0 {
			issues = []issue{{code: domain.ProblemValueInvalid, value: strconv.Itoa(r.extra)}}
		} else {
			rec, issues = n.row(r.values)
		}
		problems.add(issues, n.example(r, rec))
		row := storage.StagedRow{Ordinal: ordinal, SourceFile: r.file, SourceRow: r.row, Record: rec}
		if rec == nil {
			result.RowsRejected++
			row.Values, row.Problems = rowValues(t.columns, r.values), rowProblems(issues)
			if err := rejected.write(r, row.Problems); err != nil {
				return err
			}
			return stager.Add(row)
		}
		valid++
		currencies[rec.Currency] = true
		result.ChargePeriod = widen(result.ChargePeriod, rec.ChargeDate, rec.LastChargeDate)
		return stager.Add(row)
	})
	err = errors.Join(err, stager.Close(), rejected.close())
	if err != nil {
		return storage.ValidationResult{}, err
	}
	files.lines(problems)
	problems.dropRareHints(ordinal)
	result.Currencies = sortedCurrencies(currencies)
	if len(result.Currencies) > 1 {
		problems.addCount(issue{code: domain.ProblemMultipleCurrencies, field: domain.FieldBillingCurrency}, valid, currencyList(result.Currencies))
	}
	result.Problems = problems.list()
	return result, nil
}

func widen(p *domain.Period, from, to domain.Date) *domain.Period {
	if p == nil {
		return &domain.Period{From: from, To: to}
	}
	if from.Compare(p.From) < 0 {
		p.From = from
	}
	if to.Compare(p.To) > 0 {
		p.To = to
	}
	return p
}

func sortedCurrencies(set map[domain.Currency]bool) []domain.Currency {
	out := make([]domain.Currency, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

func currencyList(cs []domain.Currency) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = string(c)
	}
	return strings.Join(parts, ", ")
}

func rowValues(columns, values []string) map[string]string {
	out := make(map[string]string, len(columns))
	for i, c := range columns {
		out[c] = values[i]
	}
	return out
}

func rowProblems(issues []issue) []storage.RowProblem {
	var out []storage.RowProblem
	for _, is := range issues {
		if is.code.Level() == domain.LevelError {
			out = append(out, storage.RowProblem{Code: is.code, Field: is.field, Message: problemMessage(is.code, is.field, is.detail)})
		}
	}
	return out
}

// problemSet counts the rows of each problem and keeps examples.
type problemSet struct {
	byKey map[issue]*storage.Problem
}

func newProblemSet() *problemSet { return &problemSet{byKey: map[issue]*storage.Problem{}} }

func (s *problemSet) add(issues []issue, example storage.ProblemExample) {
	for _, is := range issues {
		key := issue{code: is.code, field: is.field}
		// An amount with a separator hint has its own problem, so that other bad amounts do not hide the hint.
		// Each metric name with a wrong unit has its own problem too, because the message names the unit.
		// A file without the columns of the mapping has its own problem, which names the file.
		if is.code == domain.ProblemAmountInvalid || is.code == domain.ProblemUnitInvalid || is.code == domain.ProblemFileColumnsMissing {
			key.detail = is.detail
		}
		p := s.problem(key, is.detail)
		p.RowCount++
		if len(p.Examples) < maxExamples {
			example.Value = is.value
			p.Examples = append(p.Examples, example)
		}
	}
}

// example is a source row as the user knows it: its row number, charge date, service, and cost. A row that the
// tool could read shows its charge date and cost like the changed rows do. A rejected row shows them as in the source.
func (n *normalizer) example(r sourceRow, rec *storage.Record) storage.ProblemExample {
	e := storage.ProblemExample{
		SourceFile: r.file, SourceRow: r.row, ChargeDate: n.value(domain.FieldChargePeriodStart, r.values),
		Service: n.value(domain.FieldServiceName, r.values), Cost: n.value(domain.FieldBilledCost, r.values),
	}
	if rec != nil {
		e.ChargeDate = rec.ChargeDate.String()
		e.Cost = domain.Money{Amount: rec.BilledCost, Currency: rec.Currency}.Rounded().String() + " " + string(rec.Currency)
	}
	return e
}

// observationExample is a metric sample or an inventory record as it is in the source.
func (n *normalizer) observationExample(kind domain.ImportKind, r sourceRow) storage.ProblemExample {
	e := storage.ProblemExample{SourceFile: r.file, SourceRow: r.row, Resource: n.value(domain.FieldResourceID, r.values)}
	if kind == domain.KindMetrics {
		e.Time, e.Metric = n.value(domain.FieldTimestamp, r.values), n.value(domain.FieldMetricName, r.values)
		e.MetricValue, e.Unit = n.value(domain.FieldValue, r.values), n.value(domain.FieldUnit, r.values)
		return e
	}
	e.ResourceType, e.State = n.value(domain.FieldResourceType, r.values), n.value(domain.FieldState, r.values)
	e.ObservedAt = n.value(domain.FieldObservedAt, r.values)
	return e
}

// dropRareHints removes the separator hint of the bad amounts of a field when fewer than half of all rows have it.
// A few values such as "1,000" do not show that the file uses a decimal comma.
func (s *problemSet) dropRareHints(rows int64) {
	for key, p := range s.byKey {
		if key.code != domain.ProblemAmountInvalid || key.detail == "" || p.RowCount*2 > rows {
			continue
		}
		delete(s.byKey, key)
		plain := s.problem(issue{code: key.code, field: key.field}, "")
		plain.RowCount += p.RowCount
		for _, e := range p.Examples {
			if len(plain.Examples) < maxExamples {
				plain.Examples = append(plain.Examples, e)
			}
		}
		slices.SortFunc(plain.Examples, func(a, b storage.ProblemExample) int {
			return cmp.Or(cmp.Compare(a.SourceFile, b.SourceFile), cmp.Compare(a.SourceRow, b.SourceRow))
		})
	}
}

// fileCheck finds the files of an import that the mapping cannot read, and the files with no data rows.
type fileCheck struct {
	table   *table
	missing map[string][]string
	rows    map[string]int64
}

func newFileCheck(t *table, m domain.Mapping) *fileCheck {
	return &fileCheck{table: t, missing: t.missingColumns(m), rows: map[string]int64{}}
}

// row counts a data row of the file. It returns the problem of the file when the file does not have the columns of
// the mapping. Then the tool skips each row of the file.
func (c *fileCheck) row(file string) (issue, bool) {
	c.rows[file]++
	columns, bad := c.missing[file]
	if !bad {
		return issue{}, false
	}
	return issue{code: domain.ProblemFileColumnsMissing,
		detail: fmt.Sprintf("%s does not have the columns of this mapping: %s.", file, strings.Join(columns, ", "))}, true
}

// lines adds a line for each file with a header row and no data rows, and one line when the files write NULL for
// empty values. The table counts these rows when it has read all of them.
func (c *fileCheck) lines(p *problemSet) {
	for _, f := range c.table.files {
		if c.rows[f.Name] == 0 {
			msg := fmt.Sprintf("%s has a header row but no data rows.", f.Name)
			p.problem(issue{code: domain.ProblemFileNoRows, detail: msg}, msg)
		}
	}
	if n := c.table.nullRows; n > 0 {
		p.line(domain.ProblemNullAsEmpty, "", n, problemMessage(domain.ProblemNullAsEmpty, "", ""))
	}
}

func (s *problemSet) addCount(is issue, rows int64, detail string) {
	s.problem(is, detail).RowCount += rows
}

// line adds a problem with a message that the caller writes, because it counts all rows of the file.
func (s *problemSet) line(code domain.ProblemCode, f domain.BillingField, rows int64, message string) {
	p := s.problem(issue{code: code, field: f}, "")
	p.RowCount, p.Message = rows, message
}

func (s *problemSet) problem(key issue, detail string) *storage.Problem {
	p, ok := s.byKey[key]
	if !ok {
		p = &storage.Problem{
			Code: key.code, Level: key.code.Level(), Field: key.field,
			Message: problemMessage(key.code, key.field, detail), Examples: []storage.ProblemExample{},
		}
		switch key.code {
		case domain.ProblemAmountInvalid:
			p.DecimalHint = detail
		case domain.ProblemChargeDateFuture, domain.ProblemTimeFuture:
			p.CheckDate = detail
		}
		s.byKey[key] = p
	}
	return p
}

// list returns the problems: errors first, then warnings, then information.
func (s *problemSet) list() []storage.Problem {
	out := make([]storage.Problem, 0, len(s.byKey))
	for _, p := range s.byKey {
		out = append(out, *p)
	}
	levels := domain.ProblemLevel("").Values()
	codes := domain.ProblemCode("").Values()
	fields := domain.BillingField("").Values()
	slices.SortFunc(out, func(a, b storage.Problem) int {
		if c := cmp.Compare(slices.Index(levels, a.Level), slices.Index(levels, b.Level)); c != 0 {
			return c
		}
		if c := cmp.Compare(slices.Index(codes, a.Code), slices.Index(codes, b.Code)); c != 0 {
			return c
		}
		if c := cmp.Compare(slices.Index(fields, a.Field), slices.Index(fields, b.Field)); c != 0 {
			return c
		}
		return cmp.Compare(a.DecimalHint, b.DecimalHint)
	})
	return out
}

// fieldWords names each field with the word of the UI (section 13.5.2), not the column name of the generic format.
var fieldWords = map[domain.BillingField]string{
	domain.FieldChargePeriodStart: "Charge date", domain.FieldChargePeriodEnd: "Charge end",
	domain.FieldBilledCost: "Cost", domain.FieldEffectiveCost: "Effective cost", domain.FieldListCost: "List cost",
	domain.FieldBillingCurrency: "Currency", domain.FieldServiceName: "Service", domain.FieldServiceCategory: "Service category",
	domain.FieldProviderName: "Cloud provider", domain.FieldBillingAccountID: "Account", domain.FieldSubAccountID: "Sub-account",
	domain.FieldResourceID: "Resource ID", domain.FieldResourceName: "Resource name", domain.FieldRegionID: "Region",
	domain.FieldSkuID: "SKU", domain.FieldSkuPriceID: "SKU price ID", domain.FieldPricingCategory: "Pricing category",
	domain.FieldConsumedQuantity: "Usage quantity", domain.FieldConsumedUnit: "Usage unit",
	domain.FieldChargeCategory: "Charge category", domain.FieldChargeFrequency: "Charge frequency",
	domain.FieldBillingPeriodStart: "Invoice month", domain.FieldTags: "Tags", domain.FieldLineItemID: "Line ID",
	domain.FieldCostKind: "Cost kind", domain.FieldSourceTimeZone: "Time zone",
	domain.FieldTimestamp: "Time", domain.FieldMetricName: "Metric name", domain.FieldValue: "Value", domain.FieldUnit: "Unit",
	domain.FieldLabels: "Labels", domain.FieldResourceType: "Resource type", domain.FieldObservedAt: "Observation time",
	domain.FieldState: "State", domain.FieldAttachedTo: "Attached to", domain.FieldSize: "Size", domain.FieldSizeUnit: "Size unit",
	domain.FieldInstanceType: "Instance type", domain.FieldRetentionDays: "Retention days",
}

// problemMessage says what happened, in plain words.
func problemMessage(code domain.ProblemCode, f domain.BillingField, value string) string {
	field := fieldWords[f]
	switch code {
	case domain.ProblemRequiredFieldEmpty:
		return fmt.Sprintf("%s is empty.", field)
	case domain.ProblemAmountInvalid:
		switch value {
		case hintComma:
			return fmt.Sprintf("%s is not a number. The file seems to write amounts with a decimal comma, for example 5,41. Set the decimal separator of the mapping to comma.", field)
		case hintPoint:
			return fmt.Sprintf("%s is not a number. The file seems to write amounts with a decimal point, for example 5.41. Set the decimal separator of the mapping to point.", field)
		}
		return fmt.Sprintf("%s is not a number.", field)
	case domain.ProblemDateInvalid:
		switch f {
		case domain.FieldChargePeriodEnd:
			return "Charge end is not a valid date, or it is not after the charge date."
		case domain.FieldTimestamp:
			return "Metric samples need a time. Use ISO 8601 times, for example 2026-09-01T10:00:00Z."
		case domain.FieldObservedAt:
			return "Observation time is not a valid date. Use ISO 8601 dates or times, for example 2026-09-01 or 2026-09-01T10:00:00Z."
		}
		if f == domain.FieldChargePeriodStart {
			return "Charge date is not a valid date. The tool reads ISO 8601 dates, for example 2026-09-01 or 2026-09-01T10:00:00Z, " +
				"or the date format of the mapping. For Azure, export the type Cost and usage (FOCUS)."
		}
		return fmt.Sprintf("%s is not a valid date.", field)
	case domain.ProblemCurrencyInvalid:
		return "Currency is not a known currency code, for example USD."
	case domain.ProblemValueInvalid:
		if f == "" {
			return "The row has more values than the header has columns."
		}
		switch f {
		case domain.FieldTags, domain.FieldLabels:
			return fmt.Sprintf(`%s is not a JSON object, for example {"team":"api"}, or key=value text, for example team=api;env=prod.`, field)
		case domain.FieldSizeUnit:
			return "Size unit is missing or unknown. Use B, KB, MB, GB, TB, KiB, MiB, GiB, or TiB."
		case domain.FieldRetentionDays:
			return "Retention days is not a whole number of 0 or more."
		}
		return fmt.Sprintf("%s has a value that the tool does not know.", field)
	case domain.ProblemValueIgnored:
		switch f {
		case domain.FieldTags:
			return `Tags is not a JSON object, for example {"team":"api"}, or key=value text, for example team=api;env=prod. The tool keeps the rows with no tags from this value.`
		case domain.FieldChargeCategory:
			return "Charge category has a value that the tool does not know. The tool treats positive amounts as usage and negative amounts as adjustments."
		}
		return fmt.Sprintf("%s has a value that the tool does not know. The tool keeps the rows and leaves the field empty.", field)
	case domain.ProblemNullAsEmpty:
		return "The file writes empty values as NULL. The tool reads them as empty."
	case domain.ProblemOptionalFieldEmpty:
		return fmt.Sprintf("%s is empty.", field)
	case domain.ProblemChargeCategoryInferred:
		return "Charge category is not in the file. The tool treats positive amounts as usage and negative amounts as adjustments."
	case domain.ProblemChargeDateFuture:
		return fmt.Sprintf("Charge dates are after the day of the check, %s. Check the year or the time zone.", value)
	case domain.ProblemPurchaseNotSpread:
		return "Purchases have no effective cost. The tool uses the billed cost and does not spread the purchases over the months they cover."
	case domain.ProblemChargePeriodSplit:
		return fmt.Sprintf("Charges of one day or less cover two dates in %s. Daily totals split them.", value)
	case domain.ProblemChargePeriodSpread:
		return "Charges are longer than one day. Daily totals spread them over their days."
	case domain.ProblemMultipleCurrencies:
		return fmt.Sprintf("The file has more than one currency: %s. They stay separate.", value)
	case domain.ProblemValueTooLarge:
		return "The value is too large. Use values from -1,000,000,000,000,000 to 1,000,000,000,000,000."
	case domain.ProblemCountNegative:
		return "Value is below 0. Counts and Kubernetes requests and usage cannot be below 0."
	case domain.ProblemUnitInvalid, domain.ProblemFileColumnsMissing, domain.ProblemFileNoRows:
		return value
	case domain.ProblemPercentOutOfRange:
		return "Percent values are below 0 or above 100. The tool keeps them."
	case domain.ProblemTimeFuture:
		return fmt.Sprintf("%s values are after the day of the check, %s. Check the year or the time zone.", field, value)
	case domain.ProblemTagKeysMerged:
		return "Two tag keys became the same key after the tool cleaned them, for example \"Env\" and \"env\". The tool keeps the last value."
	}
	return string(code)
}

// rejectedWriter writes the rejected rows with their reasons as CSV.
type rejectedWriter struct {
	f *os.File
	w *csv.Writer
}

func newRejectedWriter(path string, columns []string) (*rejectedWriter, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("write the rejected rows: %w", err)
	}
	w := csv.NewWriter(f)
	header := append([]string{"source_file", "source_row", "reason"}, safeAll(columns)...)
	if err := w.Write(header); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write the rejected rows: %w", err)
	}
	return &rejectedWriter{f: f, w: w}, nil
}

func (r *rejectedWriter) write(row sourceRow, problems []storage.RowProblem) error {
	reasons := make([]string, len(problems))
	for i, p := range problems {
		reasons[i] = p.Message
	}
	rec := append([]string{domain.SafeCSVText(row.file), strconv.FormatInt(row.row, 10), strings.Join(reasons, " ")}, safeAll(row.values)...)
	if err := r.w.Write(rec); err != nil {
		return fmt.Errorf("write the rejected rows: %w", err)
	}
	return nil
}

func (r *rejectedWriter) close() error {
	r.w.Flush()
	return errors.Join(r.w.Error(), r.f.Close())
}

func safeAll(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = domain.SafeCSVText(v)
	}
	return out
}
