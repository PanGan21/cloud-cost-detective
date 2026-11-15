package awsexport

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsauth"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Config holds the fields of an AWS billing export connection (section 5.12.5). It never holds the secret.
type Config struct {
	Bucket        string `json:"bucket"`
	Prefix        string `json:"prefix"`
	Export        string `json:"export"`
	Region        string `json:"region"`
	Auth          string `json:"auth"`
	Profile       string `json:"profile"`
	AccessKeyID   string `json:"access_key_id"`
	HistoryMonths int    `json:"history_months"`
}

// DefaultRegion is the default of the field region.
const DefaultRegion = "us-east-1"

var (
	bucketName = regexp.MustCompile(`^[a-z0-9.-]{3,63}$`)
	// exportName is the character set of AWS for the name of a data export and of a Cost and Usage Report.
	exportName = regexp.MustCompile(`^[0-9A-Za-z!_.*'()-]{1,256}$`)
	// prefixName is the same character set with slashes between the parts.
	prefixName = regexp.MustCompile(`^[0-9A-Za-z!_.*'()-]+(/[0-9A-Za-z!_.*'()-]+)*$`)
	regionName = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
)

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{
		Region: DefaultRegion, Auth: awsauth.AuthProfile, Profile: awsauth.DefaultProfile,
		HistoryMonths: billing.DefaultHistoryMonths,
	}
}

// Describe gives the fields of an AWS billing export connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	fields := []connectors.Field{
		{Name: "bucket", Label: "Bucket", Type: connectors.FieldText, Default: "", Help: "The S3 bucket of the export."},
		{Name: "prefix", Label: "Path prefix", Type: connectors.FieldText, Default: "", Help: "Empty when the export has no prefix."},
		{Name: "export", Label: "Export name", Type: connectors.FieldText, Default: "", Help: "The name of the data export or of the Cost and Usage Report."},
		{Name: "region", Label: "Region", Type: connectors.FieldText, Default: d.Region, Required: true, Help: "The region of the bucket, for example eu-west-1."},
	}
	fields = append(fields, awsauth.Fields()...)
	fields = append(fields, connectors.Field{
		Name: "history_months", Label: "History", Type: connectors.FieldNumber, Default: d.HistoryMonths,
		Min: 0, Max: billing.MaxHistoryMonths,
		Help: "The first fetch reads this month and these months before it. Later fetches read them again when they change.",
	})
	return connectors.Description{
		Name:                 name,
		Description:          "Cost and usage files in S3",
		Fields:               fields,
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Group:                connectors.GroupBilling,
		LocalAuth:            awsauth.LocalAuth(),
	}
}

// Check applies the rules of the connector to a config that has all keys (section 5.12.5). A save accepts an empty
// bucket and an empty export. The test then names the field.
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	var errs []connectors.FieldError
	if cfg.Bucket != "" && !bucketName.MatchString(cfg.Bucket) {
		errs = append(errs, connectors.FieldError{Field: "bucket", Text: "The bucket must have 3 to 63 lowercase letters, digits, dots, and hyphens.", Fix: "Type the name of the bucket, for example my-billing."})
	}
	if cfg.Prefix != "" && !validPrefix(cfg.Prefix) {
		errs = append(errs, connectors.FieldError{Field: "prefix", Text: "The path prefix can have only letters, digits, slashes, and the characters ! - _ . * ' ( ). It must not start or end with a slash. No part between slashes can be empty, . (a dot), or .. (two dots).", Fix: "Type the S3 path prefix of the export, for example billing."})
	}
	if cfg.Export != "" && (!exportName.MatchString(cfg.Export) || cfg.Export == "." || cfg.Export == "..") {
		errs = append(errs, connectors.FieldError{Field: "export", Text: "The export name can have only letters, digits, and the characters ! - _ . * ' ( ). It must not be . (a dot) or .. (two dots).", Fix: "Type only the name of the export, for example ccd-focus."})
	}
	if !regionName.MatchString(cfg.Region) {
		errs = append(errs, connectors.FieldError{Field: "region", Text: "The region must be an AWS region, for example eu-west-1.", Fix: "Type the region of the bucket."})
	}
	return append(errs, awsauth.CheckFields(cfg.signIn(""))...)
}

// validPrefix reports whether the prefix has the character set of an export name and no . or .. part.
func validPrefix(prefix string) bool {
	if len(prefix) > 256 || !prefixName.MatchString(prefix) {
		return false
	}
	for _, part := range strings.Split(prefix, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// CheckSecret examines the form of the secret access key (section 5.12.4, rule 7).
func (*Connector) CheckSecret(secret string) *connectors.FieldError {
	return awsauth.CheckSecret(secret)
}

// Target is the S3 address of the export, for example "s3://my-billing/billing/ccd-focus".
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	if cfg.Bucket == "" {
		return ""
	}
	return "s3://" + cfg.Bucket + "/" + strings.TrimSuffix(cfg.exportPath(), "/")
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

// exportPath is <prefix>/<export>/, or <export>/ with an empty prefix.
func (c Config) exportPath() string {
	if c.Prefix == "" {
		return c.Export + "/"
	}
	return c.Prefix + "/" + c.Export + "/"
}

func (c Config) signIn(secret string) awsauth.SignIn {
	return awsauth.SignIn{Auth: c.Auth, Profile: c.Profile, AccessKeyID: c.AccessKeyID, Secret: secret}
}
