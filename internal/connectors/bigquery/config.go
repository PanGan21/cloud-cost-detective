package bigquery

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Values of the auth field.
const (
	AuthADC = "adc"
	AuthKey = "key"
)

// Range of the field query_limit_gb.
const (
	defaultQueryLimitGB = 100
	maxQueryLimitGB     = 10_000
)

// Config holds the fields of a BigQuery connection. It never holds the service account key.
type Config struct {
	Table         string `json:"table"`
	Auth          string `json:"auth"`
	QueryLimitGB  int    `json:"query_limit_gb"`
	HistoryMonths int    `json:"history_months"`
}

// The parts of the field table (section 5.12.7). The dataset and the table have 1 to 1,024 characters, which is
// above the largest repeat count of package regexp.
var (
	projectID = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	datasetID = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

const maxNameLength = 1024

func validName(s string) bool { return len(s) <= maxNameLength && datasetID.MatchString(s) }

// TableRef is the table of a connection: <project>.<dataset>.<table>.
type TableRef struct {
	Project, Dataset, Table string
}

// String is the full table ID with no backticks.
func (t TableRef) String() string { return t.Project + "." + t.Dataset + "." + t.Table }

// ParseTable reads the field table. ok is false for each other form, also for a project with a domain.
func ParseTable(s string) (TableRef, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 || !projectID.MatchString(parts[0]) || !validName(parts[1]) || !validName(parts[2]) {
		return TableRef{}, false
	}
	return TableRef{Project: parts[0], Dataset: parts[1], Table: parts[2]}, true
}

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{Auth: AuthADC, QueryLimitGB: defaultQueryLimitGB, HistoryMonths: billing.DefaultHistoryMonths}
}

// limitBytes gives maximumBytesBilled: query_limit_gb × 10^9.
func (c Config) limitBytes() int64 { return int64(c.QueryLimitGB) * 1_000_000_000 }

// Describe gives the fields of a BigQuery connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	return connectors.Description{
		Name:                 name,
		Description:          "Billing table in BigQuery",
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Group:                connectors.GroupBilling,
		LocalAuth:            []string{AuthADC},
		Fields: []connectors.Field{
			{Name: "table", Label: "Table", Type: connectors.FieldText, Default: "",
				Help: "project.dataset.table, for example billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9."},
			{Name: "auth", Label: "Sign-in", Type: connectors.FieldSelect, Default: d.Auth, Required: true, SecretBound: true,
				Options: []string{AuthADC, AuthKey}, Help: "The gcloud sign-in of this computer, or a service account key in the secret store."},
			{Name: "secret", Label: "Service account key", Type: connectors.FieldSecret, When: map[string][]string{"auth": {AuthKey}}},
			{Name: "query_limit_gb", Label: "Query limit", Type: connectors.FieldNumber, Default: d.QueryLimitGB, Required: true,
				Min: 1, Max: maxQueryLimitGB,
				Help: "BigQuery stops a query that would read more. The tool reads one month with one query."},
			{Name: "history_months", Label: "History", Type: connectors.FieldNumber, Default: d.HistoryMonths,
				Min: 0, Max: billing.MaxHistoryMonths,
				Help: "The first fetch reads this month and these months before it. Later fetches read them again when they change."},
		},
	}
}

// Check applies the rules of section 5.12.7. A save accepts an empty table. The test names it.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	var errs []connectors.FieldError
	if _, ok := ParseTable(cfg.Table); cfg.Table != "" && !ok {
		errs = append(errs, tableFormError())
	}
	if cfg.Auth != AuthADC && cfg.Auth != AuthKey {
		errs = append(errs, connectors.FieldError{Field: "auth", Text: "The sign-in must be adc or key."})
	}
	if cfg.QueryLimitGB < 1 || cfg.QueryLimitGB > maxQueryLimitGB {
		errs = append(errs, connectors.FieldError{Field: "query_limit_gb", Text: "The query limit must be a whole number from 1 to 10000."})
	}
	if cfg.HistoryMonths < 0 || cfg.HistoryMonths > billing.MaxHistoryMonths {
		errs = append(errs, connectors.FieldError{Field: "history_months", Text: "The history must be a whole number from 0 to 36."})
	}
	return errs
}

// tableRef is the table of a config for the fetch, with the error of test step 1.
func (c Config) tableRef() (TableRef, error) {
	if l := tableLine(c); l != nil {
		return TableRef{}, domain.Errorf(domain.KindInvalid, l.Fix, "%s", l.Text)
	}
	ref, _ := ParseTable(c.Table)
	return ref, nil
}

// tableLine is the failed line of an empty or invalid table, or nil (section 5.12.7, test step 1).
func tableLine(c Config) *connectors.TestLine {
	if c.Table == "" {
		return &connectors.TestLine{State: connectors.TestFailed, Text: "Add the table of the billing export.",
			Fix: "Type the full ID of the table: project.dataset.table.", Field: "table"}
	}
	if _, ok := ParseTable(c.Table); !ok {
		e := tableFormError()
		return &connectors.TestLine{State: connectors.TestFailed, Text: e.Text, Fix: e.Fix, Field: "table"}
	}
	return nil
}

func tableFormError() connectors.FieldError {
	return connectors.FieldError{
		Field: "table", Text: "The table must have the form project.dataset.table.",
		Fix: "Type the full ID of the table with no backticks, for example billing-admin.billing_export.gcp_billing_export_resource_v1_01A2B3_C4D5E6_F7A8B9.",
	}
}

// exportTable is the name of a table of the Cloud Billing export: the detailed export has "resource_".
var exportTable = regexp.MustCompile(`^gcp_billing_export_(resource_)?v1_([0-9A-Fa-f]{6})_([0-9A-Fa-f]{6})_([0-9A-Fa-f]{6})$`)

// Target is a short place in plain words. The part that tells two tables apart comes first, because the UI cuts a long
// target at the end. Examples: "BigQuery, billing account 01A2B3-C4D5E6-F7A8B9, detailed export" and
// "BigQuery table costs in billing-admin.billing_export". The config keeps the full table ID.
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil || cfg.Table == "" {
		return ""
	}
	ref, ok := ParseTable(cfg.Table)
	if !ok {
		return cfg.Table
	}
	if m := exportTable.FindStringSubmatch(ref.Table); m != nil {
		kind := "standard export"
		if m[1] != "" {
			kind = "detailed export"
		}
		return "BigQuery, billing account " + m[2] + "-" + m[3] + "-" + m[4] + ", " + kind
	}
	return "BigQuery table " + ref.Table + " in " + ref.Project + "." + ref.Dataset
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
