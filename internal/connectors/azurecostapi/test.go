package azurecostapi

import (
	"context"
	"errors"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
)

// Test runs the checks of section 5.12.11. It sends one query of the type ActualCost for the last full UTC day and
// does not repeat it. The error is not nil only when ctx ends.
func (c *Connector) Test(ctx context.Context, conn connectors.Connection) (connectors.TestResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return failed(err), nil
	}
	s, err := scopeOf(cfg)
	if err != nil {
		res := failed(err)
		res.Lines[0].Field = "scope"
		return res, nil
	}
	today := c.now().UTC().Truncate(day)
	cl := c.client(conn, s, today.Add(-day), today, 1)
	_, err = cl.query(ctx, actualCost, today.Add(-day), today)
	var status *statusError
	var res connectors.TestResult
	switch {
	case ctx.Err() != nil:
		return connectors.TestResult{}, ctx.Err()
	case errors.Is(err, errThrottled) || (errors.As(err, &status) && status.code == 429):
		res = line(connectors.TestWarning, "Azure limits the cost queries of this scope now.", "Test again in one hour.")
	case err != nil:
		return failed(err), nil
	default:
		kind := "billing account"
		if s.profile {
			kind = "billing profile"
		}
		res = line(connectors.TestPassed, fmt.Sprintf("Connected to Cost Management for the %s %s.", kind, s.account), "")
	}
	other, ok, err := connectors.OtherAccount(ctx, conn, billing.AzureExport, s.account)
	if err != nil {
		return connectors.TestResult{}, err
	}
	if ok {
		res.Lines = append(res.Lines, connectors.TestLine{
			State: connectors.TestFailed,
			Text:  fmt.Sprintf("The export %s has the billing account %s, and this quick start has %s.", other.Name, other.Accounts[0], s.account),
			Fix:   "Use the scope of the export: the billing profile for an MCA, the enrollment for an EA.", Field: "scope",
		})
	}
	return res, nil
}

func line(state connectors.TestState, text, fix string) connectors.TestResult {
	return connectors.TestResult{Lines: []connectors.TestLine{{State: state, Text: text, Fix: fix}}}
}

func failed(err error) connectors.TestResult {
	return connectors.TestResult{Lines: []connectors.TestLine{httpclient.ErrorLine(err)}}
}
