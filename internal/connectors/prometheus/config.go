package prometheus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Config holds the fields of a Prometheus connection. It never holds the secret.
type Config struct {
	URL      string  `json:"url"`
	Auth     string  `json:"auth"`
	Username string  `json:"username"`
	CAFile   string  `json:"ca_file"`
	Queries  []Query `json:"queries"`
}

// Query is one PromQL query and the metric that it gives.
type Query struct {
	Label      string `json:"label"`
	Metric     string `json:"metric"`
	Expression string `json:"expression"`
	AliasLabel string `json:"alias_label"`
}

const (
	maxQueries          = 20
	maxExpressionLength = 4000
	maxLabelLength      = 64
)

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// DefaultConfig is the configuration of a new connection.
func DefaultConfig() Config {
	return Config{
		URL:  "http://127.0.0.1:9090",
		Auth: httpclient.AuthNone,
		Queries: []Query{
			{"CPU", domain.MetricCPU, `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))`, "instance"},
			{"Memory", domain.MetricMemory, `100 * (1 - avg by (instance) (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes))`, "instance"},
			{"GPU", domain.MetricGPU, `avg by (Hostname) (DCGM_FI_DEV_GPU_UTIL)`, "Hostname"},
		},
	}
}

// Describe gives the fields of a Prometheus connection (section 8.2).
func (*Connector) Describe() connectors.Description {
	d := DefaultConfig()
	return connectors.Description{
		Name:                 name,
		Description:          "CPU, memory, and GPU use of servers",
		DefaultIntervalHours: 24,
		MaxIntervalHours:     168,
		Fields: append(httpclient.Fields(d.URL, "Prometheus on this computer, or a port forward."),
			connectors.Field{
				Name: "queries", Label: "Queries", Type: connectors.FieldQueries, Default: d.Queries, Required: true,
				Help: "1 to 20 queries. Each query has a label, a metric name, an expression, and the label that gives the alias. " +
					"For a count metric, use increase(...[5m]), so that each sample counts the events of one step.",
			}),
	}
}

// Check applies the rules of the connector to a config that has all keys (section 5.9.6).
func (*Connector) Check(config json.RawMessage) []connectors.FieldError {
	cfg, err := ParseConfig(config)
	if err != nil {
		return []connectors.FieldError{{Text: err.Error()}}
	}
	errs := httpclient.CheckAuth(cfg.Auth, cfg.Username)
	if len(cfg.Queries) < 1 || len(cfg.Queries) > maxQueries {
		errs = append(errs, connectors.FieldError{Field: "queries", Text: fmt.Sprintf("queries must have 1 to %d queries.", maxQueries)})
	}
	for i, q := range cfg.Queries {
		errs = append(errs, q.check(i+1)...)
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

func (q Query) check(n int) []connectors.FieldError {
	var errs []connectors.FieldError
	fail := func(format string, args ...any) {
		errs = append(errs, connectors.FieldError{Field: "queries", Text: fmt.Sprintf("Query %d: ", n) + fmt.Sprintf(format, args...)})
	}
	if q.Label == "" || utf8.RuneCountInString(q.Label) > maxLabelLength {
		fail("label must have 1 to %d characters.", maxLabelLength)
	}
	if _, ok := domain.MetricOf(q.Metric); !ok {
		fail("metric must be a metric name of the tool, for example %s.", domain.MetricCPU)
	}
	if q.Expression == "" || utf8.RuneCountInString(q.Expression) > maxExpressionLength {
		fail("expression must have 1 to %s characters.", count(maxExpressionLength))
	}
	if !labelName.MatchString(q.AliasLabel) {
		fail("alias_label must be a Prometheus label name, for example instance.")
	}
	return errs
}

// ParseConfig reads a stored config. A missing key gets its default.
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
