package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// monthFetch imports the months of a fetch of a billing source or a quick start (sections 5.12.2 and 5.12.3).
type monthFetch struct {
	s      *Service
	run    *jobs.Run
	c      storage.Connection
	origin storage.ImportOrigin
	// before is the state of the previous fetch. state is the state of this fetch: the connector gives the change
	// check of each month that it read, and the imports add the import ID and the fingerprint.
	before, state billing.State
	f             *storage.FetchRun
}

func newMonthFetch(s *Service, run *jobs.Run, c storage.Connection, origin storage.ImportOrigin, before, after json.RawMessage,
	f *storage.FetchRun) (*monthFetch, error) {
	old, err := billing.DecodeState(before)
	if err != nil {
		return nil, err
	}
	state, err := billing.DecodeState(after)
	if err != nil {
		return nil, fmt.Errorf("the connector gave a state that is not valid: %w", err)
	}
	return &monthFetch{s: s, run: run, c: c, origin: origin, before: old, state: state, f: f}, nil
}

// importMonth imports one month with the choice replace_all. It cancels the import when the month has no new data.
func (m *monthFetch) importMonth(ctx context.Context, file SourceFile, progress storage.Progress) error {
	got, err := m.s.opts.Ingest.ReceiveMonth(ctx, m.origin, file.Path, m.c.Name+", "+billing.MonthName(file.Month))
	if err != nil {
		return err
	}
	id, fingerprint := got.Import.ID, got.Import.Fingerprint
	m.run.SetImport(id)
	earlier, _ := m.before.Get(file.Month)
	// The provider wrote the same bytes again (section 5.12.3, "No new data").
	if earlier.Fingerprint == fingerprint {
		return m.dropNoData(ctx, id)
	}
	imp, err := m.s.validateFetched(ctx, got.Import, file, progress)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		return errors.Join(err, m.s.opts.Ingest.Cancel(context.WithoutCancel(ctx), id, "the fetch failed"))
	}
	if err := otherPeriod(imp, file.Month); err != nil {
		return fail(err)
	}
	if billing.IsQuickStart(m.c.Connector) {
		if h := firstHolder(imp.Partitions); h != nil {
			// A quick start never replaces other data. Another import took the month after the read (section 5.12.11, rule 3).
			m.f.Notes = append(m.f.Notes, billing.HeldNote(file.Month, h.Phrase()))
			m.keepEarlier(file.Month)
			return m.s.opts.Ingest.Cancel(context.WithoutCancel(ctx), id, "another import has this month")
		}
	} else if err := otherConnection(imp, file.Month); err != nil {
		return fail(err)
	}
	if sameAsActive(imp) {
		m.state.SetImport(file.Month, earlier.ImportID, fingerprint)
		return m.dropNoData(ctx, id)
	}
	held := heldPartitions(imp.Partitions)
	before, err := m.s.opts.Store.PartitionTotals(ctx, keysOf(held))
	if err != nil {
		return fail(err)
	}
	if err := m.s.commit(ctx, id, domain.ConflictReplaceAll, progress); err != nil {
		return err
	}
	after, err := m.s.opts.Store.PartitionTotals(ctx, keysOf(held))
	if err != nil {
		return err
	}
	m.f.Notes = append(m.f.Notes, replacedNotes(file.Month, held, before, after)...)
	if m.c.Connector == billing.AWSExport {
		if err := m.oneAccountNote(ctx, id, file.Month); err != nil {
			return err
		}
	}
	active, _, err := m.s.opts.Store.ImportRecordCounts(ctx, id)
	if err != nil {
		return err
	}
	m.f.ImportIDs = append(m.f.ImportIDs, id)
	m.f.Rows[imp.Kind] += active
	m.state.SetImport(file.Month, id, fingerprint)
	return nil
}

// dropNoData cancels the import of a month with no new data and then deletes it, so that the daily fetches leave no
// rows in the list of imports (section 5.12.3, "No new data").
func (m *monthFetch) dropNoData(ctx context.Context, id string) error {
	if err := m.s.cancelNoData(ctx, id); err != nil {
		return err
	}
	return m.s.opts.Store.DeleteCancelledImport(context.WithoutCancel(ctx), id)
}

// watchedMonths returns the watched months of a billing or quick-start connection at now, oldest first, for example
// "2026-08" (section 5.12.2).
func watchedMonths(config json.RawMessage, now time.Time) ([]string, error) {
	c := struct {
		HistoryMonths int `json:"history_months"`
	}{billing.DefaultHistoryMonths}
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range billing.WatchedMonths(now, c.HistoryMonths) {
		out = append(out, billing.MonthKey(m))
	}
	return out, nil
}

// oneAccountNote adds the note of an AWS month whose rows all have one sub-account that is not the billing account.
// The export is then in a member account and has the cost of that account only (section 5.12.3, "Notes").
func (m *monthFetch) oneAccountNote(ctx context.Context, importID string, month time.Time) error {
	pairs, err := m.s.opts.Store.ImportAccounts(ctx, importID)
	if err != nil {
		return err
	}
	if len(pairs) == 1 && pairs[0].SubAccountID != "" && pairs[0].SubAccountID != pairs[0].BillingAccountID {
		m.f.Notes = append(m.f.Notes, billing.OneAccountNote(month, pairs[0].SubAccountID))
	}
	return nil
}

// keepEarlier gives a month of the state its values of the previous fetch, so that the next fetch reads it again.
func (m *monthFetch) keepEarlier(month time.Time) {
	if earlier, ok := m.before.Get(month); ok {
		m.state.SetCheck(month, earlier.Check)
		m.state.SetImport(month, earlier.ImportID, earlier.Fingerprint)
		return
	}
	key := billing.MonthKey(month)
	m.state.Months = slices.DeleteFunc(m.state.Months, func(it billing.Item) bool { return it.Month == key })
}

// otherPeriod fails when a partition of a month import has another billing period (section 5.12.2, rule 4).
func otherPeriod(imp storage.Import, month time.Time) error {
	for _, p := range imp.Partitions {
		if p.BillingPeriodStart.Compare(domain.DateOf(month)) != 0 {
			return domain.Errorf(domain.KindInvalid, "Import this month as a file.", "%s has charges of another billing period.", billing.MonthName(month))
		}
	}
	return nil
}

// otherConnection fails when another billing connection holds a partition of the import (section 5.12.2).
func otherConnection(imp storage.Import, month time.Time) error {
	for _, p := range imp.Partitions {
		if p.HeldBy != nil && p.HeldBy.Kind == storage.HolderBillingConnection {
			return domain.Errorf(domain.KindConflict, "Delete one of the two connections.", "%s of account %s comes from the connection %s.",
				billing.MonthName(month), p.BillingAccountID, p.HeldBy.Name)
		}
	}
	return nil
}

func firstHolder(parts []storage.Partition) *storage.Holder {
	for _, p := range parts {
		if p.HeldBy != nil {
			return p.HeldBy
		}
	}
	return nil
}

// sameAsActive reports whether the rows of an import equal the active records of its partitions: no new row, no
// conflict, and the duplicates are all the active records. All these records must come from the connection, so
// that the import replaces a user file with the same rows (section 5.12.3, "No new data").
func sameAsActive(imp storage.Import) bool {
	if imp.RowsNew > 0 || imp.RowsConflict > 0 || firstHolder(imp.Partitions) != nil {
		return false
	}
	for _, p := range imp.Partitions {
		if p.RowsDuplicate != p.ActiveRecords {
			return false
		}
	}
	return true
}

// heldPartitions are the partitions of a file of the user or of a quick start that the import replaces. The notes
// give the change of their totals.
func heldPartitions(parts []storage.Partition) []storage.Partition {
	var out []storage.Partition
	for _, p := range parts {
		if p.HeldBy != nil && (p.HeldBy.Kind == storage.HolderFile || p.HeldBy.Kind == storage.HolderQuickStart) {
			out = append(out, p)
		}
	}
	return out
}

func keysOf(parts []storage.Partition) []storage.PartitionKey {
	out := make([]storage.PartitionKey, len(parts))
	for i, p := range parts {
		out[i] = p.PartitionKey
	}
	return out
}

// replacedNotes gives one note for each holder of the replaced partitions, with the change of the effective cost
// in each currency, for example "The fetch replaced September 2026 of the file billing-sep.csv. Totals changed by
// −1,204.10 USD." (section 5.12.2).
func replacedNotes(month time.Time, held []storage.Partition, before, after []storage.PartitionTotal) []string {
	var phrases []string
	changes := map[string]map[domain.Currency]domain.Decimal{}
	add := func(phrase string, t storage.PartitionTotal, sign int64) {
		old, ok := changes[phrase][t.Currency]
		if !ok {
			old = domain.DecimalOf(0)
		}
		changes[phrase][t.Currency] = old.Add(t.Amount.Mul(domain.DecimalOf(sign)))
	}
	for _, p := range held {
		phrase := p.HeldBy.Phrase()
		if !slices.Contains(phrases, phrase) {
			phrases = append(phrases, phrase)
			changes[phrase] = map[domain.Currency]domain.Decimal{}
		}
		for _, t := range before {
			if t.PartitionKey == p.PartitionKey {
				add(phrase, t, -1)
			}
		}
		for _, t := range after {
			if t.PartitionKey == p.PartitionKey {
				add(phrase, t, 1)
			}
		}
	}
	notes := make([]string, 0, len(phrases))
	for _, phrase := range phrases {
		notes = append(notes, fmt.Sprintf("The fetch replaced %s of %s. Totals changed by %s.", billing.MonthName(month), phrase, changeText(changes[phrase])))
	}
	return notes
}

// changeText is the change of each currency, sorted by currency, for example "−1,204.10 USD and +3.00 EUR". A
// change of 0 has no sign.
func changeText(change map[domain.Currency]domain.Decimal) string {
	currencies := make([]domain.Currency, 0, len(change))
	for c := range change {
		currencies = append(currencies, c)
	}
	slices.Sort(currencies)
	texts := make([]string, len(currencies))
	for i, c := range currencies {
		amount := change[c].Round(c.MinorUnits())
		sign := ""
		if amount.CmpTo(domain.DecimalOf(0)) > 0 {
			sign = "+"
		}
		texts[i] = sign + domain.Grouped(amount.String(), "−") + " " + string(c)
	}
	if len(texts) < 2 {
		return strings.Join(texts, "")
	}
	return strings.Join(texts[:len(texts)-1], ", ") + " and " + texts[len(texts)-1]
}
