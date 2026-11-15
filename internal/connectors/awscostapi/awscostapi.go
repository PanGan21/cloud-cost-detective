// Package awscostapi is the AWS cost totals connector, a quick start (section 5.12.11). It reads the daily totals by
// service and by account of GetCostAndUsage of the AWS Cost Explorer API, and writes one gzip CSV file in the generic
// billing format for each month.
package awscostapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsauth"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// ID is the ID of the connector.
const ID = billing.AWSCostAPI

const (
	name = "AWS cost totals"
	// operation is the one operation of the connector.
	operation = "GetCostAndUsage"
	// maxRequests is the largest number of requests of one fetch. A page of a result counts as a request.
	maxRequests = 20
)

var (
	_ connectors.Configurable  = (*Connector)(nil)
	_ connectors.SecretChecker = (*Connector)(nil)
	_ connectors.SetupHelper   = (*Connector)(nil)
)

// Connector is the AWS cost totals connector.
type Connector struct {
	log *slog.Logger
	// The fields below are variables only so that tests can change them.
	now         func() time.Time
	waits       []time.Duration
	pause       time.Duration
	maxRequests int
	// endpoint is the address of a fake Cost Explorer, for example http://127.0.0.1:4566. Empty in a release build.
	endpoint string
}

// New returns the AWS cost totals connector.
func New(log *slog.Logger) *Connector {
	return &Connector{log: log, now: time.Now, waits: awsauth.Waits, pause: awsauth.PauseLimit, maxRequests: maxRequests, endpoint: fakeEndpoint()}
}

func (*Connector) ID() string { return ID }

func (*Connector) Permissions() []string {
	return []string{"Daily totals by service and account, through one POST request type"}
}

// AllowedOperations gives the name of the SDK operation as the path (section 5.12.11, "Guards").
func (*Connector) AllowedOperations() []connectors.Operation {
	return []connectors.Operation{{Method: http.MethodPost, Path: operation}}
}

func (*Connector) Produces() []domain.ImportKind { return []domain.ImportKind{domain.KindBilling} }

// Config holds the fields of an AWS cost totals connection. It never holds the secret.
type Config struct {
	PayerAccountID string `json:"payer_account_id"`
	Auth           string `json:"auth"`
	Profile        string `json:"profile"`
	AccessKeyID    string `json:"access_key_id"`
	HistoryMonths  int    `json:"history_months"`
}

var accountID = regexp.MustCompile(`^[0-9]{12}$`)

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{Auth: awsauth.AuthProfile, Profile: awsauth.DefaultProfile, HistoryMonths: billing.DefaultHistoryMonths}
}

// Describe gives the fields of an AWS cost totals connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	fields := []connectors.Field{{
		Name: "payer_account_id", Label: "Management account", Type: connectors.FieldText, Default: "",
		Help: "The ID of the management account of your AWS organization, for example 111122223333.",
	}}
	fields = append(fields, awsauth.Fields()...)
	fields = append(fields, connectors.Field{
		Name: "history_months", Label: "History", Type: connectors.FieldNumber, Default: d.HistoryMonths,
		Min: 0, Max: billing.MaxQuickStartMonths,
		Help: "The first fetch reads this month and these months before it.",
	})
	return connectors.Description{
		Name:                 name,
		Description:          "Daily totals from Cost Explorer, with no export",
		Fields:               fields,
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Group:                connectors.GroupQuickStart,
		LocalAuth:            awsauth.LocalAuth(),
	}
}

// Check applies the rules of the connector to a config that has all keys. A save accepts an empty management account.
// The test then names the field.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	var errs []connectors.FieldError
	if cfg.PayerAccountID != "" && !accountID.MatchString(cfg.PayerAccountID) {
		errs = append(errs, connectors.FieldError{Field: "payer_account_id", Text: "The management account must be an AWS account ID of 12 digits.", Fix: "Type the ID of the management account, for example 111122223333."})
	}
	return append(errs, awsauth.CheckFields(cfg.signIn(""))...)
}

// CheckSecret examines the form of the secret access key (section 5.12.4, rule 7).
func (*Connector) CheckSecret(secret string) *connectors.FieldError {
	return awsauth.CheckSecret(secret)
}

// Target is, for example, "Cost Explorer, account 111122223333".
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	if cfg.PayerAccountID == "" {
		return "Cost Explorer"
	}
	return "Cost Explorer, account " + cfg.PayerAccountID
}

// ParseConfig reads the stored fields. A missing key gets its default.
func ParseConfig(raw json.RawMessage) (Config, error) {
	cfg := DefaultConfig()
	if len(raw) == 0 {
		return cfg, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return Config{}, domain.Errorf(domain.KindInvalid, "Save the connection again.", "The configuration has an unknown field or a value of the wrong type.")
	}
	return cfg, nil
}

func (c Config) signIn(secret string) awsauth.SignIn {
	return awsauth.SignIn{Auth: c.Auth, Profile: c.Profile, AccessKeyID: c.AccessKeyID, Secret: secret}
}

// fieldLines returns the failed lines of the fields that the test and the fetch need.
func fieldLines(cfg Config, secret string) []connectors.TestLine {
	var lines []connectors.TestLine
	if cfg.PayerAccountID == "" {
		lines = append(lines, connectors.TestLine{
			State: connectors.TestFailed, Text: "Add the ID of the management account.",
			Fix: "Type the ID of the management account, for example 111122223333.", Field: "payer_account_id",
		})
	}
	if l := awsauth.MissingFields(cfg.signIn(secret)); l != nil {
		lines = append(lines, *l)
	}
	return lines
}
