package opencost

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Config holds the fields of an OpenCost connection. It never holds the secret.
type Config struct {
	URL       string   `json:"url"`
	Auth      string   `json:"auth"`
	Username  string   `json:"username"`
	CAFile    string   `json:"ca_file"`
	Currency  string   `json:"currency"`
	LabelKeys []string `json:"label_keys"`
}

const (
	maxLabelKeys      = 20
	maxLabelKeyLength = 128
)

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{
		URL:       "http://127.0.0.1:9003",
		Auth:      httpclient.AuthNone,
		Currency:  "USD",
		LabelKeys: []string{"app", "application", "team", "env", "environment", "project"},
	}
}

// Describe gives the fields of an OpenCost connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	return connectors.Description{
		Name:                 name,
		Description:          "Kubernetes requests, use, and cost",
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Fields: append(httpclient.Fields(d.URL, "kubectl port-forward -n opencost service/opencost 9003"),
			connectors.Field{
				Name: "currency", Label: "Currency", Type: connectors.FieldText, Default: d.Currency, Required: true,
				Help: "The currency of your OpenCost configuration.",
			},
			connectors.Field{
				Name: "label_keys", Label: "Label keys", Type: connectors.FieldList, Default: d.LabelKeys,
				Help: "At most 20 keys. Only the labels with these keys become tags.",
			}),
	}
}

// Check applies the rules of the connector to a config that has all keys (section 5.9.7).
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	errs := httpclient.CheckAuth(cfg.Auth, cfg.Username)
	if !domain.Currency(cfg.Currency).Known() {
		errs = append(errs, connectors.FieldError{Field: "currency", Text: "currency must be an ISO 4217 code, for example USD."})
	}
	if len(cfg.LabelKeys) > maxLabelKeys {
		errs = append(errs, connectors.FieldError{Field: "label_keys", Text: fmt.Sprintf("label_keys must have at most %d keys.", maxLabelKeys)})
	}
	for _, k := range cfg.LabelKeys {
		if k == "" || len(k) > maxLabelKeyLength {
			errs = append(errs, connectors.FieldError{Field: "label_keys", Text: fmt.Sprintf("label_keys must have keys of 1 to %d characters.", maxLabelKeyLength)})
			break
		}
	}
	return errs
}

// Target is the host and the port of the address.
func (*Connector) Target(config json.RawMessage) string {
	cfg, err := ParseConfig(config)
	if err != nil {
		return ""
	}
	return httpclient.Target(cfg.URL)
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
