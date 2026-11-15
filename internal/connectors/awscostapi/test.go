package awscostapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Test runs the checks of section 5.12.11. It sends one request for the last full UTC day and does not repeat it,
// so each test costs one request. It stops at the first failed check. The error is not nil only when ctx ends.
func (c *Connector) Test(ctx context.Context, conn connectors.Connection) (connectors.TestResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return failed(ctx, err)
	}
	if lines := fieldLines(cfg, conn.Secret); len(lines) > 0 {
		return connectors.TestResult{Lines: lines}, nil
	}
	today := c.now().UTC().Truncate(day)
	cl, err := c.open(ctx, conn, cfg, today.Add(-day), today, nil)
	if err != nil {
		return failed(ctx, err)
	}
	_, err = cl.get(ctx, today.Add(-day), today, nil)
	line := connectors.TestLine{State: connectors.TestPassed, Text: "Connected to Cost Explorer. This test request costs about 0.01 USD."}
	if errors.Is(err, errNoData) {
		line = connectors.TestLine{State: connectors.TestWarning, Text: errNoData.Detail, Fix: errNoData.Fix}
	} else if err != nil {
		return failed(ctx, err)
	}
	r := connectors.TestResult{Lines: []connectors.TestLine{line}}
	other, ok, err := connectors.OtherAccount(ctx, conn, billing.AWSExport, cfg.PayerAccountID)
	if err != nil {
		return connectors.TestResult{}, err
	}
	if ok {
		r.Lines = append(r.Lines, connectors.TestLine{
			State: connectors.TestFailed,
			Text:  fmt.Sprintf("The export %s has the account %s, and this quick start has %s.", other.Name, other.Accounts[0], cfg.PayerAccountID),
			Fix:   fmt.Sprintf("Use %s, the account of the export %s.", other.Accounts[0], other.Name), Field: "payer_account_id", Value: other.Accounts[0],
		})
	}
	return r, nil
}

// failed is the result with the failed line of an error. A cancel of ctx stays an error.
func failed(ctx context.Context, err error) (connectors.TestResult, error) {
	if ctx.Err() != nil {
		return connectors.TestResult{}, ctx.Err()
	}
	line := connectors.TestLine{State: connectors.TestFailed, Text: "The test had an error.", Fix: "Report this problem."}
	if e, ok := domain.AsError(err); ok {
		line = connectors.TestLine{State: connectors.TestFailed, Text: e.Detail, Fix: e.Fix, Transient: connectors.IsTransient(err)}
	}
	return connectors.TestResult{Lines: []connectors.TestLine{line}}, nil
}

// PolicyFile is the name of the file of the policy that the setup helper gives (section 5.12.11).
const PolicyFile = "aws-cost-api-policy.json"

// policy is the IAM policy of docs/permissions/aws-cost-api.json.
const policy = `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ReadDailyCostTotals",
      "Effect": "Allow",
      "Action": "ce:GetCostAndUsage",
      "Resource": "*"
    }
  ]
}
`

// Setup gives the steps of section 5.12.11 ("Setup helper and permissions"). The steps have no field values.
func (*Connector) Setup(json.RawMessage, time.Time) connectors.Setup {
	command := "aws iam put-user-policy --user-name USER --policy-name ccd-cost-read --policy-document file://" + PolicyFile
	return connectors.Setup{
		Steps: []connectors.SetupStep{
			{Text: "Sign in to the management account of your AWS organization. Its Cost Explorer has the cost of all accounts."},
			{Text: "Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data."},
			{Text: "Give the identity of the tool the policy in " + PolicyFile + ". For an IAM user, use this command:", Copy: command},
			{Text: "Set Management account (payer_account_id) to the ID of the management account."},
			{Text: "Test the connection. Each test request costs about 0.01 USD."},
		},
		Files: []connectors.SetupFile{{Name: PolicyFile, Text: policy}},
	}
}
