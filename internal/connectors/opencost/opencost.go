// Package opencost is the OpenCost connector (section 5.9.7). It reads the
// allocation API of OpenCost and writes Kubernetes metrics and allocated cost.
package opencost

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
const ID = "opencost"

const (
	name            = "OpenCost"
	maxWorkloads    = 10_000
	bodyTooLargeFix = "Report this problem. One hour of OpenCost data is more than 100 MB."
	dayLimitFix     = "Fetch again when OpenCost is less busy."
)

var _ connectors.Configurable = (*Connector)(nil)

// Connector is the OpenCost connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	now     func() time.Time
	maxRows int
	tune    func(*httpclient.Client)
}

// New returns the OpenCost connector.
func New(log *slog.Logger) *Connector {
	return &Connector{log: log, now: time.Now, maxRows: daily.MaxRows, tune: func(*httpclient.Client) {}}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{"Read the cost allocation of the cluster (GET /allocation)."}
}

func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{{Method: http.MethodGet, Path: "<base>/allocation"}}
}

func (*Connector) Produces() []domain.ImportKind {
	return []domain.ImportKind{domain.KindMetrics, domain.KindBilling}
}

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
