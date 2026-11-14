// Package azurecostapi is the Azure cost totals connector, a quick start (section 5.12.11). It reads the daily
// totals by service and subscription of the Cost Management Query API at a billing scope, and writes one gzip CSV
// file in the generic billing format for each month.
package azurecostapi

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azurecli"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the ID of the connector.
const ID = billing.AzureCostAPI

const name = "Azure cost totals"

var (
	_ connectors.Connector    = (*Connector)(nil)
	_ connectors.Configurable = (*Connector)(nil)
	_ connectors.SetupHelper  = (*Connector)(nil)
)

// Connector is the Azure cost totals connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	now         func() time.Time
	endpoint    url.URL // the scheme and the host of Azure Resource Manager
	waits       []time.Duration
	sleep       func(ctx context.Context, d time.Duration) error
	maxRequests int
}

// New returns the Azure cost totals connector.
func New(log *slog.Logger) *Connector {
	endpoint := url.URL{Scheme: "https", Host: "management.azure.com"}
	if u, ok := fakeEndpoint(); ok {
		endpoint = u
	}
	return &Connector{
		log: log, now: time.Now, endpoint: endpoint,
		waits: []time.Duration{time.Second, 4 * time.Second}, sleep: sleep, maxRequests: maxRequests,
	}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{"Daily totals by service and account, through one POST request type"}
}

func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{{Method: http.MethodPost, Path: "<scope>" + queryPath}}
}

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindBilling} }

// client returns the guarded client of a connection. A query can read only the days [from, to).
func (c *Connector) client(conn connectors.Connection, s billingScope, from, to time.Time, tries int) *client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext
	t.TLSHandshakeTimeout = retry.ConnectTimeout
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	// The tool ignores the proxy environment variables (section 5.12.4, rule 10).
	t.Proxy = nil
	g := &guard{next: t, host: c.endpoint.Host, scope: s, from: from, to: to, log: c.log, connectionID: conn.ID}
	return &client{
		base: c.endpoint, scope: s, tokens: azurecli.New(azurecli.Management),
		http: &http.Client{
			Transport:     g,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		waits: c.waits, sleep: c.sleep, timeout: retry.RequestTimeout, tries: tries, limit: c.maxRequests,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
