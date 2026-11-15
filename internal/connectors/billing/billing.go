// Package billing holds the rules that all billing connectors and quick starts share (sections 5.12.2 and
// 5.12.3): the watched months, the state of each month, the change check, and the limits of a fetch.
package billing

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Fields and limits of section 5.12.
const (
	DefaultHistoryMonths = 3
	MaxHistoryMonths     = 36
	// MaxQuickStartMonths is the largest history_months of a quick start (section 5.12.11).
	MaxQuickStartMonths = 12
	// lateDay is the last day of a month on which the watched months also include the month before.
	lateDay = 15
)

// Connector IDs of section 6. A billing source reads an export. A quick start reads the totals of a cost API.
const (
	AWSExport    = "aws_export"
	AzureExport  = "azure_export"
	BigQuery     = "bigquery"
	AWSCostAPI   = "aws_cost_api"
	AzureCostAPI = "azure_cost_api"
)

// IsSource reports whether a connector reads a billing export.
func IsSource(connector string) bool {
	return connector == AWSExport || connector == AzureExport || connector == BigQuery
}

// IsQuickStart reports whether a connector reads the daily totals of a cost API.
func IsQuickStart(connector string) bool {
	return connector == AWSCostAPI || connector == AzureCostAPI
}

// MonthStart returns the first day of the calendar month of t in UTC.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// MonthName is the name of a month in texts, for example "September 2026".
func MonthName(month time.Time) string { return month.UTC().Format("January 2006") }

// MonthKey is the month in the state, for example "2026-09".
func MonthKey(month time.Time) string { return month.UTC().Format("2006-01") }

// WatchedMonths returns the first day of each watched month, the oldest first (section 5.12.2): the month of now
// in UTC and the history months before it. Until day 15, the months also include the month before the current
// month, because providers still change it.
func WatchedMonths(now time.Time, history int) []time.Time {
	now = now.UTC()
	if now.Day() <= lateDay {
		history = max(history, 1)
	}
	current := MonthStart(now)
	out := make([]time.Time, 0, history+1)
	for i := history; i >= 0; i-- {
		out = append(out, current.AddDate(0, -i, 0))
	}
	return out
}

// QuickStartMonths are the months that a fetch of a quick start reads (section 5.12.11, "Months and fetch"). The
// first fetch reads the watched months. A later fetch reads the current month, the month before it, and the watched
// months that no fetch read yet, for example after the request limit. On the first UTC day of a month, the current
// month has no full day.
func QuickStartMonths(start time.Time, history int, state State) []time.Time {
	current := MonthStart(start)
	var out []time.Time
	for _, m := range WatchedMonths(start, history) {
		_, read := state.Get(m)
		if !read || !m.Before(current.AddDate(0, -1, 0)) {
			out = append(out, m)
		}
	}
	if start.UTC().Day() == 1 {
		out = slices.DeleteFunc(out, func(m time.Time) bool { return m.Equal(current) })
	}
	return out
}

// Period is the period of the fetch_run row (section 5.12.3): from the first day of the oldest month to the first
// day of the month after the newest month. months is not empty and is sorted, the oldest first.
func Period(months []time.Time) (from, to time.Time) {
	return months[0], months[len(months)-1].AddDate(0, 1, 0)
}

// Item is the state of one month that the connection imported (section 5.12.2).
type Item struct {
	Month string `json:"month"` // MonthKey, for example "2026-09"
	// Check holds the values of the change check, for example the key and the ETag of the AWS manifest.
	Check       map[string]string `json:"check"`
	ImportID    string            `json:"import_id,omitempty"`
	Fingerprint string            `json:"fingerprint,omitempty"`
}

// State is the connection.state of a billing connection or a quick start.
type State struct {
	Months []Item `json:"months"`
}

// DecodeState reads a stored state. An empty state has no months.
func DecodeState(raw json.RawMessage) (State, error) {
	var s State
	if len(raw) == 0 || string(raw) == "null" {
		return s, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return State{}, fmt.Errorf("read the months of the connection: %w", err)
	}
	return s, nil
}

// Encode returns the state as JSON, with the months sorted.
func (s State) Encode() (json.RawMessage, error) {
	if s.Months == nil {
		s.Months = []Item{}
	}
	return json.Marshal(s)
}

// Get returns the item of a month.
func (s State) Get(month time.Time) (Item, bool) {
	i := slices.IndexFunc(s.Months, func(it Item) bool { return it.Month == MonthKey(month) })
	if i < 0 {
		return Item{}, false
	}
	return s.Months[i], true
}

// Changed reports whether the change check of a month has other values than the state. A month with no item changed.
func (s State) Changed(month time.Time, check map[string]string) bool {
	it, ok := s.Get(month)
	return !ok || !maps.Equal(it.Check, check)
}

// SetCheck stores the values of the change check of a month. It keeps the import ID and the fingerprint.
func (s *State) SetCheck(month time.Time, check map[string]string) {
	it, _ := s.Get(month)
	it.Month, it.Check = MonthKey(month), maps.Clone(check)
	s.put(it)
}

// SetImport stores the import of a month and its fingerprint.
func (s *State) SetImport(month time.Time, importID, fingerprint string) {
	it, _ := s.Get(month)
	it.Month, it.ImportID, it.Fingerprint = MonthKey(month), importID, fingerprint
	s.put(it)
}

func (s *State) put(it Item) {
	s.Months = slices.DeleteFunc(slices.Clone(s.Months), func(x Item) bool { return x.Month == it.Month })
	s.Months = append(s.Months, it)
	slices.SortFunc(s.Months, func(a, b Item) int { return cmp.Compare(a.Month, b.Month) })
}

// ReadingMonth is the job message of a month with no files, for example "Reading Google Cloud billing export:
// September 2026" (section 5.12.3, step 2).
func ReadingMonth(source string, month time.Time) string {
	return fmt.Sprintf("Reading %s: %s", source, MonthName(month))
}

// ReadingFile is the job message of one file of a month, for example "Reading AWS billing export: September 2026,
// file 3 of 12".
func ReadingFile(source string, month time.Time, file, files int) string {
	return fmt.Sprintf("%s, file %d of %d", ReadingMonth(source, month), file, files)
}

// Progress returns show, or a function that does nothing when show is nil.
func Progress(show func(string)) func(string) {
	if show == nil {
		return func(string) {}
	}
	return show
}

// Notes of a fetch (sections 5.12.3 and 5.12.11).

// ChangedNote is the note of a month that the provider changed during the read. The month gets no import.
func ChangedNote(provider string, month time.Time) string {
	return fmt.Sprintf("%s changed %s during the fetch. The next fetch reads it.", provider, MonthName(month))
}

// OneAccountNote is the note of an AWS month whose rows all have one sub-account that is not the billing account.
func OneAccountNote(month time.Time, account string) string {
	return fmt.Sprintf("%s has the cost of the account %s only. If the export is in a member account, create it in the management account.",
		MonthName(month), account)
}

// NoDataBeforeNote is the note of a first fetch whose oldest watched months have no data.
func NoDataBeforeNote(oldest time.Time) string {
	return fmt.Sprintf("The export has no data before %s. Import older months as files.", MonthName(oldest))
}

// HeldNote is the note of a quick start that skips a month that another import holds. holder is for example
// "the connection AWS billing" or "the file billing-sep.csv".
func HeldNote(month time.Time, holder string) string {
	return fmt.Sprintf("The quick start skips %s, because %s has it.", MonthName(month), holder)
}

// AllHeldNote is the note of a quick start whose watched months are all held.
const AllHeldNote = "Other imports have all watched months. This quick start sends no requests. You can delete it."

// EndNote is the note of a quick start that reads no month, because other imports hold each month that it reads now
// (section 5.12.11, rule 4). own are the watched months that only the quick start has.
func EndNote(own []time.Time) string {
	if len(own) == 0 {
		return AllHeldNote
	}
	return "Other imports have the months that this quick start reads now, so it sends no requests. It keeps the totals of " + MonthsText(own) + "."
}

// OwnMonths are the watched months that a quick start imported and that no other import holds. A month that the
// quick start read with no data has no import, so it is not in the list. read are the months that the fetch examined.
// They are all held. held reports whether another import holds a month.
func OwnMonths(ctx context.Context, start time.Time, history int, state State, read []time.Time, held func(context.Context, time.Time) (bool, error)) ([]time.Time, error) {
	var own []time.Time
	for _, m := range WatchedMonths(start, history) {
		if it, ok := state.Get(m); !ok || it.ImportID == "" || slices.ContainsFunc(read, m.Equal) {
			continue
		}
		h, err := held(ctx, m)
		if err != nil {
			return nil, err
		}
		if !h {
			own = append(own, m)
		}
	}
	return own, nil
}

// MonthsText names months in words, for example "September and October 2026", or "December 2025 and January 2026".
// months are sorted, the oldest first.
func MonthsText(months []time.Time) string {
	names := make([]string, len(months))
	sameYear := true
	for i, m := range months {
		names[i] = MonthName(m)
		sameYear = sameYear && m.Year() == months[0].Year()
	}
	year := ""
	if sameYear && len(months) > 1 {
		year = " " + months[0].Format("2006")
		for i, m := range months {
			names[i] = m.Format("January")
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1] + year
	}
	return strings.Join(names[:len(names)-1], ", ") + ", and " + names[len(names)-1] + year
}
