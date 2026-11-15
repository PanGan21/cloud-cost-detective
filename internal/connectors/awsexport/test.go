package awsexport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsauth"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Test runs the checks of section 5.12.5. It reads the bucket and writes no data. It stops at the first failed
// check. The error is not nil only when ctx ends.
func (c *Connector) Test(ctx context.Context, conn connectors.Connection) (connectors.TestResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return failed(nil, err)
	}
	if lines := fieldLines(cfg, conn.Secret); len(lines) > 0 {
		return connectors.TestResult{Lines: lines}, nil
	}
	st, err := c.open(ctx, conn, cfg)
	if err != nil {
		return failed(ctx, err)
	}
	exp, err := st.discover(ctx, cfg.Export)
	if err != nil {
		return failed(ctx, err)
	}
	r := connectors.TestResult{Lines: []connectors.TestLine{{
		State: connectors.TestPassed, Text: fmt.Sprintf("Connected to the bucket %s in %s.", cfg.Bucket, cfg.Region),
	}}}
	lines, err := st.testExport(ctx, cfg, exp)
	if err != nil {
		res, err := failed(ctx, err)
		r.Lines = append(r.Lines, res.Lines...)
		return r, err
	}
	r.Lines = append(r.Lines, lines...)
	same, err := connectors.SameSourceLine(ctx, conn, "export", func(raw json.RawMessage) bool {
		o, err := ParseConfig(raw)
		return err == nil && o.Bucket == cfg.Bucket && o.exportPath() == cfg.exportPath()
	})
	if err != nil {
		return connectors.TestResult{}, err
	}
	if same != nil {
		r.Lines = append(r.Lines, *same)
	}
	return r, nil
}

// testExport runs the checks of the export and of the format (section 5.12.5, test steps 4 and 5).
func (s *store) testExport(ctx context.Context, cfg Config, exp export) ([]connectors.TestLine, error) {
	if exp.layout == layoutAthena {
		return nil, errAthena()
	}
	if len(exp.createNew) > 0 {
		return nil, errCreateNew()
	}
	months := exp.months()
	noFiles := []connectors.TestLine{{State: connectors.TestWarning, Text: noFilesNote}}
	if len(months) == 0 {
		return noFiles, nil
	}
	newest := months[len(months)-1]
	man, ok, err := s.manifest(ctx, exp, cfg.Export, newest)
	if err != nil {
		return nil, err
	}
	if !ok {
		return noFiles, nil
	}
	raw, err := s.readAll(ctx, man)
	if errors.Is(err, errChanged) {
		return []connectors.TestLine{{State: connectors.TestWarning, Text: billing.ChangedNote("AWS", newest)}}, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := s.parseManifest(raw, exp.layout == layoutLegacy, newest)
	if err != nil {
		return nil, err
	}
	found := fmt.Sprintf("Found %s with 1 month: %s.", files.format.name, billing.MonthName(newest))
	if len(months) > 1 {
		found = fmt.Sprintf("Found %s with %d months: %s to %s.", files.format.name, len(months), billing.MonthName(months[0]), billing.MonthName(newest))
	}
	lines := []connectors.TestLine{{State: connectors.TestPassed, Text: found}}
	if files.format.noEffectiveCost {
		lines = append(lines, connectors.TestLine{
			State: connectors.TestWarning, Text: "This export has no effective cost, so purchases are not spread.",
			Fix: "Create a FOCUS export to get the effective cost.",
		})
	}
	return lines, nil
}

// fieldLines returns the failed lines of the fields that the test needs (section 5.12.5, test step 1).
func fieldLines(cfg Config, secret string) []connectors.TestLine {
	var lines []connectors.TestLine
	if cfg.Bucket == "" {
		lines = append(lines, connectors.TestLine{State: connectors.TestFailed, Text: "Add the bucket of the export.", Fix: "Type the name of the bucket.", Field: "bucket"})
	}
	if cfg.Export == "" {
		lines = append(lines, connectors.TestLine{State: connectors.TestFailed, Text: "Add the name of the export.", Fix: "Type the name of the export.", Field: "export"})
	}
	if l := awsauth.MissingFields(cfg.signIn(secret)); l != nil {
		lines = append(lines, *l)
	}
	return lines
}

// fieldLine is the first failed line of the fields, or nil.
func fieldLine(cfg Config, secret string) *connectors.TestLine {
	if lines := fieldLines(cfg, secret); len(lines) > 0 {
		return &lines[0]
	}
	return nil
}

// failed is the result with the failed line of an error. A cancel of ctx stays an error.
func failed(ctx context.Context, err error) (connectors.TestResult, error) {
	if ctx != nil && ctx.Err() != nil {
		return connectors.TestResult{}, ctx.Err()
	}
	line := connectors.TestLine{State: connectors.TestFailed, Text: "The test had an error.", Fix: "Report this problem."}
	if e, ok := domain.AsError(err); ok {
		line = connectors.TestLine{State: connectors.TestFailed, Text: e.Detail, Fix: e.Fix, Transient: connectors.IsTransient(err)}
	}
	return connectors.TestResult{Lines: []connectors.TestLine{line}}, nil
}
