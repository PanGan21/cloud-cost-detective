package azurecostapi

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// AuthAzureCLI is the only value of the auth field (section 5.12.11).
const AuthAzureCLI = "azure_cli"

// Config holds the fields of an Azure cost totals connection.
type Config struct {
	Scope         string `json:"scope"`
	Auth          string `json:"auth"`
	HistoryMonths int    `json:"history_months"`
}

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{Auth: AuthAzureCLI, HistoryMonths: billing.DefaultHistoryMonths}
}

var scopeForm = regexp.MustCompile(`^/providers/Microsoft\.Billing/billingAccounts/([^/]+)(/billingProfiles/([^/]+))?$`)

// idChars are the characters of a billing account ID or a billing profile ID, for example
// "1a2b-...:3c4d-..._2019-05-31" or "AB12-CD34-EF5-GH6".
var idChars = regexp.MustCompile(`^[A-Za-z0-9_:.-]+$`)

// billingScope is a parsed scope.
type billingScope struct {
	path    string
	profile bool   // a billing profile of an MCA, else the billing account of an EA
	account string // the last ID of the scope: the BillingAccountId of the export
}

// parseScope reads a scope of the form of section 5.12.11. The text of the error names the rule.
func parseScope(s string) (billingScope, *connectors.FieldError) {
	m := scopeForm.FindStringSubmatch(s)
	if m == nil || !idChars.MatchString(m[1]) || (m[3] != "" && !idChars.MatchString(m[3])) {
		return billingScope{}, &connectors.FieldError{Field: "scope",
			Text: "The scope must be a billing account or a billing profile, for example /providers/Microsoft.Billing/billingAccounts/1234567.",
			Fix:  "Copy the ID of the billing account or the billing profile from az billing account list."}
	}
	if m[3] == "" && strings.Contains(m[1], ":") {
		return billingScope{}, &connectors.FieldError{Field: "scope",
			Text: "For a Microsoft Customer Agreement, use the scope of a billing profile.",
			Fix:  "Add /billingProfiles/<ID> to the scope. az billing profile list gives the ID."}
	}
	if m[3] != "" {
		return billingScope{path: s, profile: true, account: m[3]}, nil
	}
	return billingScope{path: s, account: m[1]}, nil
}

// costColumn is the aggregated column: Cost for an MCA billing profile, PreTaxCost for an EA billing account.
func (s billingScope) costColumn() string {
	if s.profile {
		return "Cost"
	}
	return "PreTaxCost"
}

// Describe gives the fields of an Azure cost totals connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	return connectors.Description{
		Name:                 name,
		Description:          "Daily totals from Cost Management, with no export",
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Group:                connectors.GroupQuickStart,
		LocalAuth:            []string{AuthAzureCLI},
		Fields: []connectors.Field{
			{Name: "scope", Label: "Billing scope", Type: connectors.FieldText, Default: "",
				Help: "The billing profile for a Microsoft Customer Agreement, or the billing account for an Enterprise Agreement, for example /providers/Microsoft.Billing/billingAccounts/1234567."},
			{Name: "auth", Label: "Sign-in", Type: connectors.FieldSelect, Default: d.Auth, Required: true, Options: []string{AuthAzureCLI},
				Help: "The Azure CLI sign-in of this computer."},
			{Name: "history_months", Label: "History", Type: connectors.FieldNumber, Default: d.HistoryMonths,
				Min: 0, Max: billing.MaxQuickStartMonths,
				Help: "The first fetch reads this month and these months before it."},
		},
	}
}

// Check applies the rules of section 5.12.11. A save accepts an empty scope. The test names it.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	var errs []connectors.FieldError
	if cfg.Scope != "" {
		if _, e := parseScope(cfg.Scope); e != nil {
			errs = append(errs, *e)
		}
	}
	if cfg.Auth != AuthAzureCLI {
		errs = append(errs, connectors.FieldError{Field: "auth", Text: "The sign-in must be azure_cli."})
	}
	if cfg.HistoryMonths < 0 || cfg.HistoryMonths > billing.MaxQuickStartMonths {
		errs = append(errs, connectors.FieldError{Field: "history_months", Text: "The history must be a whole number from 0 to 12."})
	}
	return errs
}

// Target is a short place in plain words, for example "Cost Management, billing profile AB12-CD34-EF5-GH6". The UI
// cuts a long target at the end, and the end of a scope has the ID. The config keeps the full scope.
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	s, e := parseScope(cfg.Scope)
	switch {
	case cfg.Scope == "" || e != nil:
		return "Cost Management"
	case s.profile:
		return "Cost Management, billing profile " + s.account
	}
	return "Cost Management, billing account " + s.account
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
