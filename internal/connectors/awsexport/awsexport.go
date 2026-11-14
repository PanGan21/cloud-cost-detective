// Package awsexport is the AWS billing export connector (section 5.12.5). It reads the files of an export of AWS
// Data Exports (FOCUS 1.0 or 1.2, or CUR 2.0), or of a legacy Cost and Usage Report, in an S3 bucket.
package awsexport

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsauth"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the ID of the connector.
const ID = billing.AWSExport

const name = "AWS billing export"

// The two S3 operations of the connector (section 5.12.8).
const (
	opList = "ListObjectsV2"
	opGet  = "GetObject"
)

var (
	_ connectors.Configurable  = (*Connector)(nil)
	_ connectors.SecretChecker = (*Connector)(nil)
	_ connectors.SetupHelper   = (*Connector)(nil)
)

// Connector is the AWS billing export connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	maxBytes int64
	waits    []time.Duration
	pause    time.Duration
	// endpoint is the address of a fake S3 server, for example http://127.0.0.1:4566. Empty in a release build.
	endpoint string
}

// New returns the AWS billing export connector.
func New(log *slog.Logger) *Connector {
	return &Connector{log: log, maxBytes: billing.MaxBytes, waits: awsauth.Waits, pause: awsauth.PauseLimit, endpoint: fakeEndpoint()}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{"The list of files of the export, through GET only", "The export files, through GET only"}
}

// AllowedOperations gives the names of the SDK operations as the path (section 5.12.8).
func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{{Method: http.MethodGet, Path: opList}, {Method: http.MethodGet, Path: opGet}}
}

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindBilling} }
