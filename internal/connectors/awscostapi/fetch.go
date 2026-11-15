package awscostapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/sourcefile"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

const day = 24 * time.Hour

// providerName is the ProviderName of the AWS exports, so that the totals and an export have the same source partition.
const providerName = "AWS"

// header is the header of a file of the generic billing format (section 5.12.11, "Data of a quick start").
var header = []string{
	"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "EffectiveCost", "BillingCurrency", "ServiceName",
	"SubAccountId", "ProviderName", "BillingAccountId", "ChargeCategory", "BillingPeriodStart", "x_CostKind",
}

// Fetch reads the daily totals of the months that no other import holds, the oldest month first (section 5.12.11).
func (c *Connector) Fetch(ctx context.Context, conn connectors.Connection, req connectors.FetchRequest) (connectors.FetchResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	if lines := fieldLines(cfg, conn.Secret); len(lines) > 0 {
		return connectors.FetchResult{}, domain.Errorf(domain.KindInvalid, lines[0].Fix, "%s", lines[0].Text)
	}
	state, err := billing.DecodeState(req.State)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	start := req.To
	today := start.UTC().Truncate(day)
	months := billing.QuickStartMonths(start, cfg.HistoryMonths, state)
	res := connectors.FetchResult{}
	if len(months) == 0 {
		return done(res, state)
	}
	res.From = months[0]
	free, notes, err := c.free(ctx, req, cfg.PayerAccountID, months)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	res.Notes = append(res.Notes, notes...)
	if len(free) == 0 {
		own, err := billing.OwnMonths(ctx, start, cfg.HistoryMonths, state, months, func(ctx context.Context, m time.Time) (bool, error) {
			free, _, err := c.free(ctx, req, cfg.PayerAccountID, []time.Time{m})
			return len(free) == 0, err
		})
		if err != nil {
			return connectors.FetchResult{}, err
		}
		res.Notes = append(res.Notes, billing.EndNote(own))
		return done(res, state)
	}
	cl, err := c.open(ctx, conn, cfg, free[0], today, c.waits)
	if err != nil {
		return connectors.FetchResult{}, err
	}
	for i, m := range free {
		file, err := c.readMonth(ctx, cl, cfg.PayerAccountID, m, monthEnd(m, today), req.Dir, start)
		if errors.Is(err, errRequestLimit) {
			if i == 0 {
				return connectors.FetchResult{}, domain.Errorf(domain.KindUpstream, "Report this problem.", "One month needs more than %d requests.", cl.guard.limit)
			}
			res.Notes = append(res.Notes, billing.NoteContinues)
			break
		}
		if err != nil {
			removeAll(res.Files)
			return connectors.FetchResult{}, withCost(err, cl.guard.requests)
		}
		if file.Path != "" {
			res.Files = append(res.Files, file)
		} else {
			res.Notes = append(res.Notes, "Cost Explorer has no totals for "+billing.MonthName(m)+".")
		}
		state.SetCheck(m, map[string]string{})
	}
	res.Notes = append(res.Notes, costNote(cl.guard.requests))
	return done(res, state)
}

func done(res connectors.FetchResult, state billing.State) (connectors.FetchResult, error) {
	var err error
	res.State, err = state.Encode()
	return res, err
}

// costNote gives the number of requests and their cost (section 5.12.11, "Limits and cost").
func costNote(requests int) string {
	word := "requests"
	if requests == 1 {
		word = "request"
	}
	return fmt.Sprintf("The fetch sent %d %s to Cost Explorer. AWS bills about 0.01 USD for each request.", requests, word)
}

// withCost adds the cost of the sent requests to the error of a failed fetch, because AWS bills them also then.
func withCost(err error, requests int) error {
	e, ok := domain.AsError(err)
	if !ok || requests == 0 {
		return err
	}
	out := &domain.Error{Kind: e.Kind, Type: e.Type, Fix: e.Fix, Detail: e.Detail + " " + costNote(requests)}
	if connectors.IsTransient(err) {
		return connectors.Transient(out)
	}
	return out
}

// free returns the months that no other import holds, and the notes of the held months (section 5.12.11, rule 3).
// The quick start sends no request for a held month.
func (c *Connector) free(ctx context.Context, req connectors.FetchRequest, account string, months []time.Time) ([]time.Time, []string, error) {
	var free []time.Time
	var notes []string
	for _, m := range months {
		holder := ""
		if req.Holder != nil {
			var err error
			if holder, err = req.Holder(ctx, providerName, account, m); err != nil {
				return nil, nil, err
			}
		}
		if holder != "" {
			notes = append(notes, billing.HeldNote(m, holder))
			continue
		}
		free = append(free, m)
	}
	return free, notes, nil
}

// monthEnd is the exclusive end of the period of a month: the first day of the next month, or the current UTC day.
func monthEnd(month, today time.Time) time.Time {
	end := month.AddDate(0, 1, 0)
	if today.Before(end) {
		return today
	}
	return end
}

// total is one day, service, and account.
type total struct {
	day                        time.Time
	service, account, currency string
	billed, effective          string
}

// readMonth reads the pages of the days [month, end) and writes the file of the month. A month with no rows gives
// no file. start is the start of the fetch, for the file name.
func (c *Connector) readMonth(ctx context.Context, cl *client, payer string, month, end time.Time, dir string, start time.Time) (connectors.SourceFile, error) {
	totals, err := readTotals(ctx, cl, month, end)
	if err != nil || len(totals) == 0 {
		return connectors.SourceFile{}, err
	}
	folder := filepath.Join(dir, billing.MonthKey(month))
	if err := os.Mkdir(folder, 0o700); err != nil {
		return connectors.SourceFile{}, fmt.Errorf("make the folder of %s: %w", billing.MonthName(month), err)
	}
	w, err := sourcefile.Create(folder, ID, start, domain.KindBilling, header)
	if err != nil {
		return connectors.SourceFile{}, err
	}
	rows := make([][]string, 0, len(totals))
	for _, t := range totals {
		rows = append(rows, t.record(payer))
	}
	if err := w.Write(rows); err != nil {
		w.Discard()
		return connectors.SourceFile{}, err
	}
	file, ok, err := w.Close()
	if err != nil || !ok {
		return connectors.SourceFile{}, err
	}
	file.Profile, file.TimeZone, file.Month = mappings.IDGeneric, "UTC", month
	return file, nil
}

// readTotals reads the groups of each day of the pages, sorted by day, account, and service.
func readTotals(ctx context.Context, cl *client, from, to time.Time) ([]total, error) {
	var out []total
	var page *string
	for {
		res, err := cl.get(ctx, from, to, page)
		if err != nil {
			return nil, err
		}
		for _, r := range res.ResultsByTime {
			if r.TimePeriod == nil {
				return nil, errAnswer()
			}
			d, err := time.Parse(time.DateOnly, aws.ToString(r.TimePeriod.Start))
			if err != nil || d.Before(from) || !d.Before(to) {
				return nil, errAnswer()
			}
			for _, g := range r.Groups {
				t, err := groupTotal(d, g.Keys, g.Metrics)
				if err != nil {
					return nil, err
				}
				out = append(out, t)
			}
		}
		page = res.NextPageToken
		if aws.ToString(page) == "" {
			break
		}
	}
	slices.SortFunc(out, func(a, b total) int {
		return cmp.Or(a.day.Compare(b.day), cmp.Compare(a.account, b.account), cmp.Compare(a.service, b.service))
	})
	return out, nil
}

func errAnswer() error {
	return domain.Errorf(domain.KindUpstream, "Report this problem.", "Cost Explorer sent an answer that the tool cannot read.")
}
