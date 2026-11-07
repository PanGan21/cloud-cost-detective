package opencost

import (
	"context"
	"fmt"
	"net/url"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
)

// Test runs the checks of section 5.9.7. It reads OpenCost and writes no data.
// The error is not nil only when ctx ends.
func (c *Connector) Test(ctx context.Context, conn connectors.Connection) (connectors.TestResult, error) {
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		return failed(err), nil
	}
	if line, ok := httpclient.SecretLine(cfg.Auth, conn.Secret); !ok {
		return connectors.TestResult{Lines: []connectors.TestLine{line}}, nil
	}
	cl, err := c.client(conn, cfg)
	if err != nil {
		return failed(err), nil
	}
	all, err := allocations(ctx, cl, url.Values{"window": {"1d"}, "aggregate": {"cluster"}, "step": {"1d"}})
	if err != nil {
		if ctx.Err() != nil {
			return connectors.TestResult{}, ctx.Err()
		}
		return failed(err), nil
	}
	if len(all) == 0 {
		return connectors.TestResult{Lines: []connectors.TestLine{{
			State: connectors.TestWarning, Text: "OpenCost has no allocation data yet. It needs about 1 hour of data after its start.",
		}}}, nil
	}
	return connectors.TestResult{Lines: []connectors.TestLine{{
		State: connectors.TestPassed,
		Text:  fmt.Sprintf("Connected to OpenCost at %s. It has data for the cluster %s.", cl.Target(), all[0].cluster()),
	}}}, nil
}

func failed(err error) connectors.TestResult {
	return connectors.TestResult{Lines: []connectors.TestLine{httpclient.ErrorLine(err)}}
}
