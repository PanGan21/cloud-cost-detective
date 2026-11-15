package azureexport

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
)

// noFilesYet is the warning of an export with no manifest, and the note of a fetch of such an export.
const noFilesYet = "No export files yet. Azure writes the first files after the first run of the export."

// Test runs the checks of section 5.12.6. It reads the container and writes no data.
// The error is not nil only when ctx ends.
func (c *Connector) Test(ctx context.Context, conn connectors.Connection) (connectors.TestResult, error) {
	var res connectors.TestResult
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return failed(err), nil
	}
	if lines := fieldLines(cfg); len(lines) > 0 {
		return connectors.TestResult{Lines: lines}, nil
	}
	if cfg.Auth == AuthSAS {
		lines, ok := sasLines(conn.Secret, cfg.Account, cfg.Container, c.now())
		res.Lines = append(res.Lines, lines...)
		if !ok {
			return res, nil
		}
	}
	cl := c.client(conn, cfg)
	if _, err := cl.list(ctx, cfg.ExportPath(), 1, false); err != nil {
		return c.fail(ctx, res, err)
	}
	res.Lines = append(res.Lines, connectors.TestLine{
		State: connectors.TestPassed,
		Text:  fmt.Sprintf("Connected to the container %s in the storage account %s.", cfg.Container, cfg.Account),
	})
	lines, err := c.exportLines(ctx, cl)
	if err != nil {
		return c.fail(ctx, res, err)
	}
	res.Lines = append(res.Lines, lines...)
	same, err := connectors.SameSourceLine(ctx, conn, "export", func(raw json.RawMessage) bool {
		o, err := ParseConfig(raw)
		return err == nil && o.Account == cfg.Account && o.Container == cfg.Container && o.ExportPath() == cfg.ExportPath()
	})
	if err != nil {
		return connectors.TestResult{}, err
	}
	if same != nil {
		res.Lines = append(res.Lines, *same)
	}
	return res, nil
}

// fieldLines are the failed lines of the empty fields (test step 1).
func fieldLines(cfg Config) []connectors.TestLine {
	var out []connectors.TestLine
	add := func(field, value, text, fix string) {
		if value == "" {
			out = append(out, connectors.TestLine{State: connectors.TestFailed, Text: text, Fix: fix, Field: field})
		}
	}
	add("account", cfg.Account, "Add the storage account.", "Type the name of the storage account.")
	add("container", cfg.Container, "Add the container.", "Type the name of the container.")
	add("export", cfg.Export, "Add the name of the export.", "Type the name of the export in Cost Management.")
	return out
}

// exportLines are the lines of the export and of its scope (test steps 5 and 6).
func (c *Connector) exportLines(ctx context.Context, cl *client) ([]connectors.TestLine, error) {
	current := billing.MonthStart(c.now())
	list, err := cl.scan(ctx, current)
	if err != nil {
		return nil, err
	}
	if len(list.candidates) == 0 {
		return []connectors.TestLine{{State: connectors.TestWarning, Text: noFilesYet}}, nil
	}
	newest, otherTypes, err := cl.manifests(ctx, list.candidates, nil)
	if err != nil {
		return nil, err
	}
	if len(newest) == 0 && otherTypes {
		return []connectors.TestLine{notFocus(cl.cfg.Export)}, nil
	}
	months := make([]time.Time, 0, len(newest))
	for m := range newest {
		months = append(months, m)
	}
	sort.Slice(months, func(i, j int) bool { return months[i].Before(months[j]) })
	lines := []connectors.TestLine{{State: connectors.TestPassed, Text: foundText(months)}}
	latest := newest[months[len(months)-1]]
	if words := scopeWords(scope(latest.ExportConfig.ResourceID)); words != "" {
		lines = append(lines, connectors.TestLine{
			State: connectors.TestWarning,
			Text:  fmt.Sprintf("The export %s has the scope of %s. Its months replace the months of the full billing account.", cl.cfg.Export, words),
			Fix:   "Create the export at the scope of the billing account or the billing profile.",
		})
	}
	return lines, nil
}

func notFocus(export string) connectors.TestLine {
	return connectors.TestLine{
		State: connectors.TestFailed, Text: fmt.Sprintf("The export %s is not a FOCUS export.", export),
		Fix: "Create an export with the template Cost and usage (FOCUS).",
	}
}

// foundText is for example "Found a FOCUS export with 2 months: October 2026 to November 2026."
func foundText(months []time.Time) string {
	first, last := billing.MonthName(months[0]), billing.MonthName(months[len(months)-1])
	if len(months) == 1 {
		return fmt.Sprintf("Found a FOCUS export with 1 month: %s.", first)
	}
	return fmt.Sprintf("Found a FOCUS export with %d months: %s to %s.", len(months), first, last)
}

// fail adds the failed line of err. It returns the error of ctx when ctx ended.
func (c *Connector) fail(ctx context.Context, res connectors.TestResult, err error) (connectors.TestResult, error) {
	if ctx.Err() != nil {
		return connectors.TestResult{}, ctx.Err()
	}
	res.Lines = append(res.Lines, httpclient.ErrorLine(err))
	return res, nil
}

func failed(err error) connectors.TestResult {
	return connectors.TestResult{Lines: []connectors.TestLine{httpclient.ErrorLine(err)}}
}
