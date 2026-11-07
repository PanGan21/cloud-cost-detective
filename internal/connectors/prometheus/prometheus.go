// Package prometheus is the Prometheus connector (section 5.9.6). It reads the
// HTTP query API of Prometheus or of a compatible server and writes metrics.
package prometheus

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/daily"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the ID of the connector.
const ID = "prometheus"

const (
	name            = "Prometheus"
	step            = 5 * time.Minute
	maxSeries       = 2000
	bodyTooLargeFix = `Add a filter to the query, for example {job="node"}.`
	dayLimitFix     = `Add a filter to the queries, for example {job="node"}, or use fewer queries.`
)

var _ connectors.Configurable = (*Connector)(nil)

// Connector is the Prometheus connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	now     func() time.Time
	maxRows int
	tune    func(*httpclient.Client)
}

// New returns the Prometheus connector.
func New(log *slog.Logger) *Connector {
	return &Connector{log: log, now: time.Now, maxRows: daily.MaxRows, tune: func(*httpclient.Client) {}}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{
		"Run PromQL queries at one time (GET /api/v1/query).",
		"Run PromQL queries over a period (GET /api/v1/query_range).",
	}
}

func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{
		{Method: http.MethodGet, Path: "<base>/api/v1/query"},
		{Method: http.MethodGet, Path: "<base>/api/v1/query_range"},
	}
}

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindMetrics} }

func (c *Connector) client(conn connectors.Connection, cfg Config) (*httpclient.Client, error) {
	u, err := httpclient.ParseAddress("url", cfg.URL)
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Change the address of the connection.", "%s", err.Error())
	}
	cl, err := httpclient.New(httpclient.Options{
		Address: u, Auth: cfg.Auth, Username: cfg.Username, Secret: conn.Secret, CAFile: cfg.CAFile,
		Name: name, Connector: ID, ConnectionID: conn.ID, Operations: c.AllowedOperations(),
		BodyTooLargeFix: bodyTooLargeFix, Log: c.log,
	})
	if err != nil {
		return nil, err
	}
	c.tune(cl)
	return cl, nil
}
