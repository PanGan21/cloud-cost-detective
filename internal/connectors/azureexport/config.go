package azureexport

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Values of the auth field.
const (
	AuthAzureCLI = "azure_cli"
	AuthSAS      = "sas"
)

const maxHistoryMonths = 36

// Config holds the fields of an Azure billing export connection. It never holds the SAS token.
type Config struct {
	Account       string `json:"account"`
	Container     string `json:"container"`
	Folder        string `json:"folder"`
	Export        string `json:"export"`
	Auth          string `json:"auth"`
	HistoryMonths int    `json:"history_months"`
}

var (
	accountName   = regexp.MustCompile(`^[a-z0-9]{3,24}$`)
	containerName = regexp.MustCompile(`^[a-z0-9-]{3,63}$`)
)

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{Auth: AuthAzureCLI, HistoryMonths: 3}
}

// ExportPath is <folder path><export>/ (section 5.12.6).
func (c Config) ExportPath() string {
	if c.Folder == "" {
		return c.Export + "/"
	}
	return c.Folder + "/" + c.Export + "/"
}

// Describe gives the fields of an Azure billing export connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	return connectors.Description{
		Name:                 name,
		Description:          "FOCUS cost files in Azure",
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Group:                connectors.GroupBilling,
		LocalAuth:            []string{AuthAzureCLI},
		Fields: []connectors.Field{
			{Name: "account", Label: "Storage account", Type: connectors.FieldText, Default: "", SecretBound: true,
				Help: "The storage account of the export."},
			{Name: "container", Label: "Container", Type: connectors.FieldText, Default: "", SecretBound: true,
				Help: "The container of the export in the storage account."},
			{Name: "folder", Label: "Folder", Type: connectors.FieldText, Default: "",
				Help: "The directory of the export in the container."},
			{Name: "export", Label: "Export name", Type: connectors.FieldText, Default: "",
				Help: "The name of the export in Cost Management."},
			{Name: "auth", Label: "Sign-in", Type: connectors.FieldSelect, Default: d.Auth, Required: true, SecretBound: true,
				Options: []string{AuthAzureCLI, AuthSAS}, Help: "The Azure CLI sign-in of this computer, or a SAS token in the secret store."},
			{Name: "secret", Label: "SAS token", Type: connectors.FieldSecret, When: map[string][]string{"auth": {AuthSAS}}},
			{Name: "history_months", Label: "History", Type: connectors.FieldNumber, Default: d.HistoryMonths,
				Min: 0, Max: maxHistoryMonths,
				Help: "The first fetch reads this month and these months before it. Later fetches read them again when they change."},
		},
	}
}

// Check applies the rules of section 5.12.6. A save accepts the empty account, container, and export. The test names them.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	var errs []connectors.FieldError
	if cfg.Account != "" && !accountName.MatchString(cfg.Account) {
		errs = append(errs, connectors.FieldError{Field: "account", Text: "The storage account must have 3 to 24 lowercase letters and digits.", Fix: "Type the name of the storage account, for example ccdbilling."})
	}
	if cfg.Container != "" && !containerName.MatchString(cfg.Container) {
		errs = append(errs, connectors.FieldError{Field: "container", Text: "The container must have 3 to 63 lowercase letters, digits, and hyphens.", Fix: "Type the name of the container, for example exports."})
	}
	if strings.HasPrefix(cfg.Folder, "/") || strings.HasSuffix(cfg.Folder, "/") || badPath(cfg.Folder) {
		errs = append(errs, connectors.FieldError{Field: "folder", Text: "The folder must not start or end with a slash, and must not have a backslash. No part between slashes can be empty, . (a dot), or .. (two dots).", Fix: "Type the directory of the export, for example billing."})
	}
	if strings.Contains(cfg.Export, "/") || badPath(cfg.Export) {
		errs = append(errs, connectors.FieldError{Field: "export", Text: "The export name must not have a slash or a backslash, and it must not be . (a dot) or .. (two dots).", Fix: "Type the name of the export in Cost Management, for example focus-daily."})
	}
	if cfg.Auth != AuthAzureCLI && cfg.Auth != AuthSAS {
		errs = append(errs, connectors.FieldError{Field: "auth", Text: "The sign-in must be azure_cli or sas."})
	}
	if cfg.HistoryMonths < 0 || cfg.HistoryMonths > maxHistoryMonths {
		errs = append(errs, connectors.FieldError{Field: "history_months", Text: "The history must be a whole number from 0 to 36."})
	}
	return errs
}

// badPath reports a path with an empty part, a part "." or "..", or a control character.
func badPath(p string) bool {
	if p == "" {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return true
		}
	}
	return strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' })
}

// Target is the account, the container, and the export path, for example "ccdbilling/exports/billing/focus-daily".
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	parts := []string{cfg.Account, cfg.Container, cfg.Folder, cfg.Export}
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), "/")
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
