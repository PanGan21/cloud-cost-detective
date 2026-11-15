// Package azureexport is the Azure billing export connector (section 5.12.6). It reads the FOCUS exports of
// Cost Management in a blob container with List Blobs and Get Blob, and gives one folder of data files for each
// changed month.
package azureexport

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
const ID = billing.AzureExport

const name = "Azure billing export"

var (
	_ connectors.Connector        = (*Connector)(nil)
	_ connectors.Configurable     = (*Connector)(nil)
	_ connectors.SecretChecker    = (*Connector)(nil)
	_ connectors.SecretNormalizer = (*Connector)(nil)
	_ connectors.SetupHelper      = (*Connector)(nil)
)

// Connector is the Azure billing export connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	now      func() time.Time
	endpoint func(account string) url.URL // the scheme and the host of a storage account
	maxBytes int64
	waits    []time.Duration // the waits before the second and the third try of a request
	stall    time.Duration
	online   func(ctx context.Context) bool // reports whether the DNS resolves a known host of Azure
}

// New returns the Azure billing export connector.
func New(log *slog.Logger) *Connector {
	return &Connector{
		log: log, now: time.Now, maxBytes: billing.MaxBytes, stall: stallTimeout,
		endpoint: func(account string) url.URL {
			if u, ok := fakeEndpoint(); ok {
				return u
			}
			return url.URL{Scheme: "https", Host: account + ".blob.core.windows.net"}
		},
		waits:  []time.Duration{time.Second, 4 * time.Second},
		online: dnsWorks,
	}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{"The list of files of the export, through GET only", "The export files, through GET only"}
}

func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{
		{Method: http.MethodGet, Path: "/<container>?restype=container&comp=list"},
		{Method: http.MethodGet, Path: "/<container>/<export path><blob>"},
	}
}

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindBilling} }

// client returns the guarded client of a connection. The sign-in is valid: a SAS token passed sasLines.
func (c *Connector) client(conn connectors.Connection, cfg Config) *client {
	base := c.endpoint(cfg.Account)
	g := &guard{host: base.Host, container: cfg.Container, exportPath: cfg.ExportPath(), log: c.log, connectionID: conn.ID}
	cl := &client{base: base, cfg: cfg, fileWaits: c.waits, stall: c.stall, online: c.online, connection: conn.ID}
	if cfg.Auth == AuthSAS {
		s, _ := parseSAS(conn.Secret)
		g.sasNames = s.names()
		cl.sas = s.raw
	} else {
		cl.tokens = azurecli.New(azurecli.Storage)
	}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r := retry.New(transport())
	r.Waits = c.waits
	g.next = r
	cl.lists = &http.Client{Transport: g, CheckRedirect: noRedirect}
	files := *g
	// The stall timer of downloadOnce is the only time limit of a data file. A second timer in the transport could
	// end the request first, with an error that is not a stall.
	files.next = transport()
	cl.files = &http.Client{Transport: &files, CheckRedirect: noRedirect}
	return cl
}

// transport is the network transport.
func transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: retry.ConnectTimeout}).DialContext
	t.TLSHandshakeTimeout = retry.ConnectTimeout
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	// The tool ignores the proxy environment variables (section 5.12.4, rule 10).
	t.Proxy = nil
	return t
}
