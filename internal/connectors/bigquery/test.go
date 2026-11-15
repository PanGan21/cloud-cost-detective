package bigquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// requiredColumns are the columns of a Cloud Billing export that the queries read (section 5.12.7, test step 4).
var requiredColumns = []string{
	"billing_account_id", "service", "sku", "usage_start_time", "usage_end_time", "project", "labels",
	"location", "cost", "currency", "usage", "credits", "invoice", "cost_type", "export_time",
}

// tableAnswer holds the fields of tables.get that the connector uses.
type tableAnswer struct {
	Location string `json:"location"`
	Schema   struct {
		Fields []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"fields"`
	} `json:"schema"`
	TimePartitioning *struct {
		Field string `json:"field"`
	} `json:"timePartitioning"`
}

var errNotBillingExport = domain.Errorf(domain.KindInvalid,
	"Use the table that the billing export makes, for example gcp_billing_export_resource_v1_<ID>.",
	"The table is not a Cloud Billing export.")

// describe reads the table with tables.get and makes the two query texts (section 5.12.7, request 1).
func (cl *client) describe(ctx context.Context) (table, error) {
	a, err := cl.getTable(ctx)
	if err != nil {
		var s *statusError
		if errors.As(err, &s) {
			switch s.code {
			case http.StatusNotFound:
				return table{}, domain.Errorf(domain.KindUpstream, "Give this account the role BigQuery Data Viewer on the dataset.", "The table does not exist, or this account cannot see it.")
			case http.StatusForbidden:
				return table{}, domain.Errorf(domain.KindUpstream, "Give this account the role BigQuery Data Viewer on the dataset.", "Google refused access to the table (403).")
			}
			return table{}, domain.Errorf(domain.KindUpstream, "Report this problem.", "BigQuery refused the request for the table (%d).", s.code)
		}
		return table{}, err
	}
	t, err := newTable(cl.ref, a)
	if err != nil {
		return table{}, err
	}
	cl.guard.allow(t.changeQuery(), t.monthQuery())
	return t, nil
}

// newTable reads the location, the partition column, and the columns of the table (section 5.12.7, test step 4).
func newTable(ref TableRef, a tableAnswer) (table, error) {
	types := map[string]string{}
	for _, f := range a.Schema.Fields {
		types[f.Name] = f.Type
	}
	for _, c := range requiredColumns {
		if _, ok := types[c]; !ok {
			return table{}, errNotBillingExport
		}
	}
	_, detailed := types["resource"]
	t := table{ref: ref, location: a.Location, partition: "_PARTITIONTIME", partitionType: "TIMESTAMP", detailed: detailed}
	if a.TimePartitioning == nil {
		return table{}, errNotBillingExport
	}
	if f := a.TimePartitioning.Field; f != "" {
		t.partition, t.partitionType = f, types[f]
	}
	if !columnName.MatchString(t.partition) || (t.partitionType != "TIMESTAMP" && t.partitionType != "DATE") || a.Location == "" {
		return table{}, errNotBillingExport
	}
	return t, nil
}

// Test runs the checks of section 5.12.7. It reads the table and runs one dry run, which is free, and writes no data.
// The error is not nil only when ctx ends.
func (c *Connector) Test(ctx context.Context, conn connectors.Connection) (connectors.TestResult, error) {
	var lines []connectors.TestLine
	fail := func(err error) (connectors.TestResult, error) {
		if ctx.Err() != nil {
			return connectors.TestResult{}, ctx.Err()
		}
		return connectors.TestResult{Lines: append(lines, errorLine(err))}, nil
	}
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return fail(err)
	}
	if lines := fieldLines(cfg, conn.Secret); len(lines) > 0 {
		return connectors.TestResult{Lines: lines}, nil
	}
	ref, _ := ParseTable(cfg.Table)
	cl, err := c.newClient(ctx, conn, cfg, ref)
	if err != nil {
		return fail(err)
	}
	if err := cl.signIn(ctx); err != nil {
		return fail(err)
	}
	t, err := cl.describe(ctx)
	if err != nil {
		return fail(err)
	}
	lines = append(lines, connectors.TestLine{
		State: connectors.TestPassed,
		Text:  fmt.Sprintf("Connected to the table %s.%s in the location %s.", ref.Dataset, ref.Table, t.location),
	})
	if !t.detailed {
		lines = append(lines, connectors.TestLine{
			State: connectors.TestWarning, Text: "This is the standard export. It has no resource IDs, so resource rules cannot run.",
			Fix: "Use the detailed export.",
		})
	}
	// The oldest watched month reads the most partitions of all month queries.
	line, err := cl.dryRun(ctx, t, cfg, billing.WatchedMonths(c.now(), cfg.HistoryMonths)[0])
	if err != nil {
		return fail(err)
	}
	lines = append(lines, line)
	if line.State == connectors.TestFailed {
		return connectors.TestResult{Lines: lines}, nil
	}
	same, err := connectors.SameSourceLine(ctx, conn, "table", func(raw json.RawMessage) bool {
		o, err := ParseConfig(raw)
		return err == nil && o.Table == cfg.Table
	})
	if err != nil {
		return connectors.TestResult{}, err
	}
	if same != nil {
		lines = append(lines, *same)
	}
	return connectors.TestResult{Lines: lines}, nil
}

// dryRun runs the month query of month with dryRun: true, which is free, and compares its size with the limit.
func (cl *client) dryRun(ctx context.Context, t table, cfg Config, month time.Time) (connectors.TestLine, error) {
	body := t.monthRequest(month, cfg.limitBytes())
	body.DryRun = true
	a, err := cl.query(ctx, body, func([]string) error { return nil })
	if err != nil {
		var s *statusError
		if errors.As(err, &s) && s.code == http.StatusForbidden {
			return connectors.TestLine{}, domain.Errorf(domain.KindUpstream,
				fmt.Sprintf("Give this account the role BigQuery Job User on the project %s.", t.ref.Project),
				"This account cannot run queries in the project %s (403).", t.ref.Project)
		}
		if errors.As(err, &s) {
			return connectors.TestLine{}, domain.Errorf(domain.KindUpstream, "Report this problem.", "BigQuery refused the test query (%d).", s.code)
		}
		return connectors.TestLine{}, err
	}
	n, err := strconv.ParseInt(a.TotalBytesProcessed, 10, 64)
	if err != nil {
		return connectors.TestLine{}, errNotBigQuery
	}
	if n > cfg.limitBytes() {
		return connectors.TestLine{
			State: connectors.TestFailed,
			Text:  fmt.Sprintf("One month reads %s. The query limit is %d GB.", size(n), cfg.QueryLimitGB),
			Fix:   FixDryRunLimit,
		}, nil
	}
	return connectors.TestLine{State: connectors.TestPassed, Text: fmt.Sprintf("One month reads %s.", size(n))}, nil
}

// size is a number of bytes in GB for a text, for example "about 2.4 GB" or "about 140 GB".
func size(n int64) string {
	gb := float64(n) / 1e9
	switch {
	case gb >= 10:
		return fmt.Sprintf("about %.0f GB", gb)
	case gb < 0.05:
		return "less than 0.1 GB"
	}
	return fmt.Sprintf("about %.1f GB", gb)
}

// fieldLines returns the failed lines of the fields that the test needs (section 5.12.7, test step 1).
func fieldLines(cfg Config, secret string) []connectors.TestLine {
	var lines []connectors.TestLine
	if l := tableLine(cfg); l != nil {
		lines = append(lines, *l)
	}
	if cfg.Auth == AuthKey && secret == "" {
		lines = append(lines, connectors.TestLine{State: connectors.TestFailed, Text: errNoKey.Detail, Fix: errNoKey.Fix, Field: "secret"})
	}
	return lines
}

// errorLine is the failed test line of an error.
func errorLine(err error) connectors.TestLine {
	if e, ok := domain.AsError(err); ok {
		return connectors.TestLine{State: connectors.TestFailed, Text: e.Detail, Fix: e.Fix, Transient: connectors.IsTransient(err)}
	}
	return connectors.TestLine{State: connectors.TestFailed, Text: "The test had an error.", Fix: "Report this problem."}
}
