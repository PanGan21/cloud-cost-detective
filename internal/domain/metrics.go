package domain

import (
	"errors"
	"slices"
	"strings"
)

// ImportKind is the type of the data of an import (section 5.1.8).
type ImportKind string

const (
	KindBilling   ImportKind = "billing"
	KindMetrics   ImportKind = "metrics"
	KindInventory ImportKind = "inventory"
)

func (ImportKind) Values() []ImportKind { return []ImportKind{KindBilling, KindMetrics, KindInventory} }
func (k ImportKind) Valid() bool        { return slices.Contains(k.Values(), k) }

// Fields of the metrics format (section 5.1.8) and the inventory format
// (section 5.1.9). Both formats also use FieldResourceID for the alias.
const (
	FieldTimestamp     BillingField = "Timestamp"
	FieldMetricName    BillingField = "MetricName"
	FieldValue         BillingField = "Value"
	FieldUnit          BillingField = "Unit"
	FieldLabels        BillingField = "Labels"
	FieldResourceType  BillingField = "ResourceType"
	FieldObservedAt    BillingField = "ObservedAt"
	FieldState         BillingField = "State"
	FieldAttachedTo    BillingField = "AttachedTo"
	FieldSize          BillingField = "Size"
	FieldSizeUnit      BillingField = "SizeUnit"
	FieldInstanceType  BillingField = "InstanceType"
	FieldRetentionDays BillingField = "RetentionDays"
)

var (
	metricsFields   = []BillingField{FieldResourceID, FieldTimestamp, FieldMetricName, FieldValue, FieldUnit, FieldLabels}
	inventoryFields = []BillingField{
		FieldResourceID, FieldResourceType, FieldObservedAt, FieldState, FieldAttachedTo, FieldSize, FieldSizeUnit,
		FieldInstanceType, FieldRetentionDays, FieldLabels,
	}
)

// FieldsOf returns the fields of the format of a kind.
func FieldsOf(k ImportKind) []BillingField {
	switch k {
	case KindMetrics:
		return metricsFields
	case KindInventory:
		return inventoryFields
	}
	return billingFields
}

// RequiredIn reports whether each row of a file of kind k must have a value for the field.
func (f BillingField) RequiredIn(k ImportKind) bool {
	switch k {
	case KindMetrics:
		return f == FieldResourceID || f == FieldTimestamp || f == FieldMetricName || f == FieldValue
	case KindInventory:
		return f == FieldResourceID || f == FieldResourceType || f == FieldObservedAt
	}
	return f.Required()
}

// DetectKind returns the kind of a file from its header row (section 5.1.8).
// The comparison of the names ignores case. FOCUS billing files also have
// ResourceType, so ResourceType alone gives an inventory file only when the
// header has no billing columns.
func DetectKind(columns []string) ImportKind {
	has := func(name string) bool {
		return slices.ContainsFunc(columns, func(c string) bool { return strings.EqualFold(strings.TrimSpace(c), name) })
	}
	billing := has(string(FieldBilledCost)) || has(string(FieldChargePeriodStart))
	switch {
	case has("MetricName") && has("Value"):
		return KindMetrics
	case has("ObservedAt"), has("ResourceType") && !billing:
		return KindInventory
	}
	return KindBilling
}

// MetricType tells how the samples of a metric add up (section 5.1.8).
type MetricType string

const (
	// MetricGauge is a level at one time, for example CPU utilization.
	MetricGauge MetricType = "gauge"
	// MetricCount is the number of new events since the previous sample of the same series.
	MetricCount MetricType = "count"
)

// Metric is a metric name with its fixed unit and type.
type Metric struct {
	Name string
	Unit string
	Type MetricType
}

// Metric names that the rules use, with their units.
const (
	MetricCPU           = "cpu_utilization_pct"
	MetricMemory        = "memory_utilization_pct"
	MetricGPU           = "gpu_utilization_pct"
	MetricStorageUsed   = "storage_used_bytes"
	MetricLogIngested   = "log_ingested_bytes"
	MetricInferenceReqs = "inference_requests"
	MetricInferenceToks = "inference_tokens"
	MetricK8sCPURequest = "k8s_cpu_request_cores"
	MetricK8sCPUUsage   = "k8s_cpu_usage_cores"
	MetricK8sMemRequest = "k8s_memory_request_bytes"
	MetricK8sMemUsage   = "k8s_memory_usage_bytes"

	UnitPercent  = "percent"
	UnitBytes    = "bytes"
	UnitRequests = "requests"
	UnitTokens   = "tokens"
	UnitCores    = "cores"
)

// KnownMetrics are the metric names of section 5.1.8.
var KnownMetrics = []Metric{
	{MetricCPU, UnitPercent, MetricGauge},
	{MetricMemory, UnitPercent, MetricGauge},
	{MetricGPU, UnitPercent, MetricGauge},
	{MetricStorageUsed, UnitBytes, MetricGauge},
	{MetricLogIngested, UnitBytes, MetricCount},
	{MetricInferenceReqs, UnitRequests, MetricCount},
	{MetricInferenceToks, UnitTokens, MetricCount},
	{MetricK8sCPURequest, UnitCores, MetricGauge},
	{MetricK8sCPUUsage, UnitCores, MetricGauge},
	{MetricK8sMemRequest, UnitBytes, MetricGauge},
	{MetricK8sMemUsage, UnitBytes, MetricGauge},
}

// IsKubernetesMetric reports whether a metric name is one of the 4 Kubernetes names of section 5.1.8.
func IsKubernetesMetric(name string) bool {
	return name == MetricK8sCPURequest || name == MetricK8sCPUUsage || name == MetricK8sMemRequest || name == MetricK8sMemUsage
}

// MetricGroup returns the metric names that the origin rule of section 5.1.8 counts as one name: the two
// names of a Kubernetes pair, or else the name alone. Thus both samples of a pair come from one origin.
func MetricGroup(name string) []string {
	switch name {
	case MetricK8sCPURequest, MetricK8sCPUUsage:
		return []string{MetricK8sCPURequest, MetricK8sCPUUsage}
	case MetricK8sMemRequest, MetricK8sMemUsage:
		return []string{MetricK8sMemRequest, MetricK8sMemUsage}
	}
	return []string{name}
}

// MetricOf returns the known metric with the name.
func MetricOf(name string) (Metric, bool) {
	i := slices.IndexFunc(KnownMetrics, func(m Metric) bool { return m.Name == name })
	if i < 0 {
		return Metric{}, false
	}
	return KnownMetrics[i], true
}

var unitAliases = map[string]string{
	"%": UnitPercent, "pct": UnitPercent, "percent": UnitPercent,
	"b": UnitBytes, "byte": UnitBytes, "bytes": UnitBytes,
	"core": UnitCores, "cores": UnitCores,
	"request": UnitRequests, "requests": UnitRequests,
	"token": UnitTokens, "tokens": UnitTokens,
}

// CanonicalUnit returns the unit that a Unit value names, for example percent
// for "%". The comparison ignores case and the spaces at the ends.
func CanonicalUnit(text string) (string, bool) {
	u, ok := unitAliases[strings.ToLower(strings.TrimSpace(text))]
	return u, ok
}

// ResourceType is the type of an inventory record (section 5.1.9).
type ResourceType string

const (
	ResourceInstance ResourceType = "instance"
	ResourceVolume   ResourceType = "volume"
	ResourceBucket   ResourceType = "bucket"
	ResourceLogGroup ResourceType = "log_group"
	ResourceGPUNode  ResourceType = "gpu_node"
	ResourceOther    ResourceType = "other"
)

func (ResourceType) Values() []ResourceType {
	return []ResourceType{ResourceInstance, ResourceVolume, ResourceBucket, ResourceLogGroup, ResourceGPUNode, ResourceOther}
}
func (t ResourceType) Valid() bool { return slices.Contains(t.Values(), t) }

// sizeUnits gives the bytes of each SizeUnit. The comparison is case-sensitive, because KB and Kb differ.
var sizeUnits = map[string]float64{
	"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
	"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40,
}

// SizeUnitBytes returns the bytes of one SizeUnit, for example 1000 for KB.
func SizeUnitBytes(unit string) (float64, bool) {
	b, ok := sizeUnits[strings.TrimSpace(unit)]
	return b, ok
}

// AliasSource is the source of an alias: metrics or inventory. A connector ID is a source too (milestone M6).
type AliasSource string

const (
	SourceMetrics   AliasSource = "metrics"
	SourceInventory AliasSource = "inventory"
)

func (AliasSource) Values() []AliasSource { return []AliasSource{SourceMetrics, SourceInventory} }
func (s AliasSource) Valid() bool         { return slices.Contains(s.Values(), s) }

// MatchMethod is how resource identity linked an alias, or why it did not (section 5.1.10).
type MatchMethod string

const (
	MatchExact      MatchMethod = "exact"
	MatchSuffix     MatchMethod = "suffix"
	MatchName       MatchMethod = "name"
	MatchPattern    MatchMethod = "pattern"
	MatchManual     MatchMethod = "manual"
	MatchNone       MatchMethod = "none"
	MatchNoneManual MatchMethod = "none_manual"
)

func (MatchMethod) Values() []MatchMethod {
	return []MatchMethod{MatchExact, MatchSuffix, MatchName, MatchPattern, MatchManual, MatchNone, MatchNoneManual}
}
func (m MatchMethod) Valid() bool { return slices.Contains(m.Values(), m) }

// Linked reports whether the method gives a link to a billing resource.
func (m MatchMethod) Linked() bool { return m != MatchNone && m != MatchNoneManual }

// Manual reports whether the method is a decision of the user.
func (m MatchMethod) Manual() bool { return m == MatchManual || m == MatchNoneManual }

// IdentityPattern changes an alias into a billing resource ID (section 5.1.10).
// From and To each have exactly one "*".
type IdentityPattern struct {
	Source AliasSource `json:"source"`
	From   string      `json:"from" minLength:"1" doc:"The alias pattern, for example \"*:9100\". The * matches any text."`
	To     string      `json:"to" minLength:"1" doc:"The billing ID pattern, for example \"*\". The * gets the text that the * of from matched."`
}

// The reasons why a pattern is not valid. Each text completes a sentence
// that names the pattern, and it never repeats a value of the pattern (section 10.1).
var (
	ErrPatternSource = errors.New("does not have the source metrics or inventory")
	ErrPatternStar   = errors.New("does not have exactly one * in each text")
	ErrPatternSame   = errors.New("has the same name pattern and billing ID pattern, so it changes no name")
)

// Validate reports why a pattern is not valid.
func (p IdentityPattern) Validate() error {
	if !p.Source.Valid() {
		return ErrPatternSource
	}
	if strings.Count(p.From, "*") != 1 || strings.Count(p.To, "*") != 1 {
		return ErrPatternStar
	}
	if p.From == p.To {
		return ErrPatternSame
	}
	return nil
}

// Apply changes an alias with the pattern. It reports false when the alias does not match "from".
func (p IdentityPattern) Apply(alias string) (string, bool) {
	prefix, suffix, _ := strings.Cut(p.From, "*")
	if len(alias) < len(prefix)+len(suffix) || !strings.HasPrefix(alias, prefix) || !strings.HasSuffix(alias, suffix) {
		return "", false
	}
	middle := alias[len(prefix) : len(alias)-len(suffix)]
	return strings.Replace(p.To, "*", middle, 1), true
}

// IdentityPatternsSetting is the setting that holds the identity patterns (section 5.1.10).
const IdentityPatternsSetting = "identity_patterns"
