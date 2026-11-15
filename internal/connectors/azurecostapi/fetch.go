package azurecostapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

const day = 24 * time.Hour

// Fetch reads the daily totals of the months that no other import holds, the oldest month first (section 5.12.11).
func (c *Connector) Fetch(ctx context.Context, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	s, err := scopeOf(cfg)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	state, err := billing.DecodeState(req.State)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	start := req.To
	if start.IsZero() {
		start = c.now()
	}
	today := start.UTC().Truncate(day)
	months := billing.QuickStartMonths(start, cfg.HistoryMonths, state)
	res := connectors.FetchResult{}
	if len(months) == 0 {
		return c.done(res, state)
	}
	res.From = months[0]
	var free []time.Time
	var held []string
	for _, m := range months {
		holder, err := holderOf(ctx, req, s.account, m)
		if err != nil {
			return connectors.FetchResult{}, err
		}
		if holder != "" {
			held = append(held, billing.HeldNote(m, holder))
			continue
		}
		free = append(free, m)
	}
	if len(free) == 0 {
		own, err := billing.OwnMonths(ctx, start, cfg.HistoryMonths, state, months, func(ctx context.Context, m time.Time) (bool, error) {
			holder, err := holderOf(ctx, req, s.account, m)
			return holder != "", err
		})
		if err != nil {
			return connectors.FetchResult{}, err
		}
		res.Notes = append(res.Notes, billing.EndNote(own))
		return c.done(res, state)
	}
	res.Notes = append(res.Notes, held...)
	cl := c.client(conn, s, months[0], today, maxTries)
	for i, m := range free {
		end := m.AddDate(0, 1, 0)
		if today.Before(end) {
			end = today
		}
		file, err := readMonth(ctx, cl, s, m, end, req.Dir, start)
		if errors.Is(err, errRequestLimit) {
			if i == 0 {
				return connectors.FetchResult{}, domain.Errorf(domain.KindUpstream, "Report this problem.", "One month needs more than %d requests.", maxRequests)
			}
			res.Notes = append(res.Notes, billing.NoteContinues)
			break
		}
		if err != nil {
			removeMonths(res.Files)
			return connectors.FetchResult{}, err
		}
		if file.Path != "" {
			res.Files = append(res.Files, file)
		} else {
			res.Notes = append(res.Notes, "Cost Management has no totals for "+billing.MonthName(m)+".")
		}
		state.SetCheck(m, map[string]string{})
	}
	return c.done(res, state)
}

func (c *Connector) done(res connectors.FetchResult, state billing.State) (connectors.FetchResult, error) {
	var err error
	if res.State, err = state.Encode(); err != nil {
		removeMonths(res.Files)
		return connectors.FetchResult{}, err
	}
	return res, nil
}

// removeMonths deletes the folders of the months that the fetch read before an error.
func removeMonths(files []connectors.SourceFile) {
	for _, f := range files {
		_ = os.RemoveAll(filepath.Dir(f.Path))
	}
}

func holderOf(ctx context.Context, req connectors.FetchRequest, account string, month time.Time) (string, error) {
	if req.Holder == nil {
		return "", nil
	}
	return req.Holder(ctx, providerName, account, month)
}

// scopeOf parses the scope of a connection, or gives the error of an empty or a wrong scope.
func scopeOf(cfg Config) (billingScope, error) {
	if cfg.Scope == "" {
		return billingScope{}, domain.Errorf(domain.KindInvalid, fixScope, "Add the billing scope.")
	}
	s, e := parseScope(cfg.Scope)
	if e != nil {
		return billingScope{}, domain.Errorf(domain.KindInvalid, e.Fix, "%s", e.Text)
	}
	return s, nil
}

const fixScope = "Type the billing scope, for example /providers/Microsoft.Billing/billingAccounts/1234567."

// readMonth queries the two types for the days [month, end) and writes the file of the month. A month with no rows
// gives no file. start is the start of the fetch, for the file name.
func readMonth(ctx context.Context, cl *client, s billingScope, month, end time.Time, dir string, start time.Time) (connectors.SourceFile, error) {
	actual, err := cl.query(ctx, actualCost, month, end)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	amortized, err := cl.query(ctx, amortizedCost, month, end)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	totals, err := join(actual, amortized)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	for _, t := range totals {
		if t.day.Before(month) || !t.day.Before(end) {
			return connectors.SourceFile{}, errNotQuery
		}
	}
	if len(totals) == 0 {
		return connectors.SourceFile{}, nil
	}
	folder := filepath.Join(dir, billing.MonthKey(month))
	if err := os.Mkdir(folder, 0o700); err != nil {
		return connectors.SourceFile{}, fmt.Errorf("make the folder of %s: %w", billing.MonthName(month), err)
	}
	file, err := writeMonth(folder, start, s, totals)
	if err != nil || file.Path == "" {
		_ = os.RemoveAll(folder)
		return connectors.SourceFile{}, err
	}
	file.Profile, file.TimeZone, file.Month = mappings.IDGeneric, "UTC", month
	return file, nil
}

// writeMonth writes the totals of a month into folder.
func writeMonth(folder string, start time.Time, s billingScope, totals []*total) (connectors.SourceFile, error) {
	w, err := sourcefile.Create(folder, ID, start, domain.KindBilling, header)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	rows := make([][]string, 0, len(totals))
	for _, t := range totals {
		rows = append(rows, t.record(s.account))
	}
	if err := w.Write(rows); err != nil {
		w.Discard()
		return connectors.SourceFile{}, err
	}
	file, ok, err := w.Close()
	if err != nil || !ok {
		return connectors.SourceFile{}, err
	}
	return file, nil
}
