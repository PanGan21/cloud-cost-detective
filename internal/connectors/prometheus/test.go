package prometheus

import (
	"context"
	"fmt"
	"net/url"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Test runs the checks of section 5.9.6. It reads Prometheus and writes no data.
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
	if _, err := get(ctx, cl, "/api/v1/query", url.Values{"query": {"1"}}, ""); err != nil {
		return failedOrDone(ctx, err)
	}
	res := connectors.TestResult{Lines: []connectors.TestLine{
		{State: connectors.TestPassed, Text: fmt.Sprintf("Connected to Prometheus at %s.", cl.Target())},
	}}
	for i, q := range cfg.Queries {
		ss, err := querySeries(ctx, cl, "/api/v1/query", url.Values{"query": {q.Expression}}, q, i+1, "vector")
		if ctx.Err() != nil {
			return connectors.TestResult{}, ctx.Err()
		}
		res.Lines = append(res.Lines, queryLine(i+1, q, len(ss), err))
	}
	return res, nil
}

func queryLine(n int, q Query, series int, err error) connectors.TestLine {
	if err != nil {
		return httpclient.ErrorLine(err)
	}
	if series > 0 {
		return connectors.TestLine{State: connectors.TestPassed, Text: fmt.Sprintf("Query %d (%s): %s series.", n, q.Label, count(series))}
	}
	switch q.Metric {
	case domain.MetricCPU, domain.MetricMemory:
		return connectors.TestLine{State: connectors.TestWarning, Text: fmt.Sprintf("Query %d (%s): no series.", n, q.Label), Fix: "Install the node exporter, or change the query."}
	case domain.MetricGPU:
		return connectors.TestLine{State: connectors.TestWarning, Text: fmt.Sprintf("Query %d (%s): no series. Without GPU nodes, this is normal.", n, q.Label)}
	}
	return connectors.TestLine{State: connectors.TestWarning, Text: fmt.Sprintf("Query %d (%s): no series.", n, q.Label), Fix: "Change the query."}
}

func failedOrDone(ctx context.Context, err error) (connectors.TestResult, error) {
	if ctx.Err() != nil {
		return connectors.TestResult{}, ctx.Err()
	}
	return failed(err), nil
}

func failed(err error) connectors.TestResult {
	return connectors.TestResult{Lines: []connectors.TestLine{httpclient.ErrorLine(err)}}
}
