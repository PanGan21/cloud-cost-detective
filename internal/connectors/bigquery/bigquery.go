// Package bigquery is the Google Cloud billing export connector (section 5.12.7). It reads the Cloud Billing
// export table in BigQuery with two fixed queries and writes one gzip CSV file in the generic billing format for
// each changed month.
package bigquery

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the ID of the connector.
const ID = billing.BigQuery

const name = "Google Cloud billing export"

var (
	_ connectors.Configurable  = (*Connector)(nil)
	_ connectors.SecretChecker = (*Connector)(nil)
	_ connectors.SetupHelper   = (*Connector)(nil)
)

// Connector is the BigQuery connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	now       func() time.Time
	maxRows   int64
	transport func() http.RoundTripper // the network transport under the guards and the retries
	tune      func(*retry.Transport)
}

// New returns the BigQuery connector.
func New(log *slog.Logger) connectors.Connector {
	return newConnector(log)
}

func newConnector(log *slog.Logger) *Connector {
	return &Connector{log: log, now: time.Now, maxRows: billing.MaxRows, transport: networkTransport, tune: func(*retry.Transport) {}}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{
		"The schema of the table, through GET only",
		"Two fixed SELECT queries, through POST, each with the query limit of the connection",
	}
}

// AllowedOperations are the operations of section 5.12.8. The token request goes to oauth2.googleapis.com, the
// other requests to bigquery.googleapis.com.
func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{
		{Method: http.MethodGet, Path: tablePath},
		{Method: http.MethodPost, Path: queriesPath},
		{Method: http.MethodGet, Path: resultsPath},
		{Method: http.MethodPost, Path: tokenPath},
	}
}

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindBilling} }
