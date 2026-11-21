package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

const schemaPrefix = "#/components/schemas/"

// namedSchema stores a schema under a fixed name and returns a reference to
// it, so that the generated TypeScript types keep the domain names.
func namedSchema(r huma.Registry, name string, s *huma.Schema) *huma.Schema {
	if _, ok := r.Map()[name]; !ok {
		s.PrecomputeMessages()
		r.Map()[name] = s
	}
	return &huma.Schema{Ref: schemaPrefix + name}
}

type enum[E interface {
	~string
	Values() []E
}] struct{}

func (enum[E]) Schema(r huma.Registry) *huma.Schema {
	var zero E
	values := zero.Values()
	s := &huma.Schema{Type: huma.TypeString, Enum: make([]any, len(values))}
	for i, v := range values {
		s.Enum[i] = string(v)
	}
	return namedSchema(r, reflect.TypeFor[E]().Name(), s)
}

type decimalSchema struct{}

func (decimalSchema) Schema(r huma.Registry) *huma.Schema {
	return namedSchema(r, "Decimal", &huma.Schema{
		Type:        huma.TypeString,
		Pattern:     domain.DecimalPattern,
		Description: "An exact decimal number as a string, for example \"-12.5000000000\". Never change it into a floating-point number for calculations.",
		Examples:    []any{"412.2000000000"},
	})
}

type currencySchema struct{}

func (currencySchema) Schema(r huma.Registry) *huma.Schema {
	return namedSchema(r, "Currency", &huma.Schema{
		Type:        huma.TypeString,
		Pattern:     domain.CurrencyPattern,
		Description: "An ISO 4217 currency code.",
		Examples:    []any{"USD"},
	})
}

type dateSchema struct{}

func (dateSchema) Schema(r huma.Registry) *huma.Schema {
	return namedSchema(r, "Date", &huma.Schema{
		Type:        huma.TypeString,
		Format:      "date",
		Description: "A calendar date with no time zone.",
		Examples:    []any{"2026-09-30"},
	})
}

type dimensionSchema struct{}

func (dimensionSchema) Schema(r huma.Registry) *huma.Schema {
	return namedSchema(r, "Dimension", &huma.Schema{
		Type:        huma.TypeString,
		Pattern:     domain.DimensionPattern,
		Description: "A dimension to group by or filter on. A tag key is \"tag:<key>\" with the normalized (lowercase) key.",
		Examples:    []any{"service", "tag:env"},
	})
}

// registerSchemas makes the domain types appear in the OpenAPI document with
// their JSON form. It must run before the registration of the first operation.
func registerSchemas(r huma.Registry) {
	aliases := map[reflect.Type]reflect.Type{
		reflect.TypeFor[domain.Decimal]():             reflect.TypeFor[decimalSchema](),
		reflect.TypeFor[domain.Currency]():            reflect.TypeFor[currencySchema](),
		reflect.TypeFor[domain.Date]():                reflect.TypeFor[dateSchema](),
		reflect.TypeFor[domain.Dimension]():           reflect.TypeFor[dimensionSchema](),
		reflect.TypeFor[domain.Measure]():             reflect.TypeFor[enum[domain.Measure]](),
		reflect.TypeFor[domain.CostKind]():            reflect.TypeFor[enum[domain.CostKind]](),
		reflect.TypeFor[domain.ChargeCategory]():      reflect.TypeFor[enum[domain.ChargeCategory]](),
		reflect.TypeFor[domain.ChargeFrequency]():     reflect.TypeFor[enum[domain.ChargeFrequency]](),
		reflect.TypeFor[domain.PricingCategory]():     reflect.TypeFor[enum[domain.PricingCategory]](),
		reflect.TypeFor[domain.Grain]():               reflect.TypeFor[enum[domain.Grain]](),
		reflect.TypeFor[domain.TagValues]():           reflect.TypeFor[enum[domain.TagValues]](),
		reflect.TypeFor[domain.QueryFunction]():       reflect.TypeFor[enum[domain.QueryFunction]](),
		reflect.TypeFor[domain.JobStatus]():           reflect.TypeFor[enum[domain.JobStatus]](),
		reflect.TypeFor[domain.JobKind]():             reflect.TypeFor[enum[domain.JobKind]](),
		reflect.TypeFor[domain.ImportState]():         reflect.TypeFor[enum[domain.ImportState]](),
		reflect.TypeFor[domain.ConflictChoice]():      reflect.TypeFor[enum[domain.ConflictChoice]](),
		reflect.TypeFor[domain.InputMethod]():         reflect.TypeFor[enum[domain.InputMethod]](),
		reflect.TypeFor[domain.BillingField]():        reflect.TypeFor[enum[domain.BillingField]](),
		reflect.TypeFor[domain.ProblemLevel]():        reflect.TypeFor[enum[domain.ProblemLevel]](),
		reflect.TypeFor[domain.ProblemCode]():         reflect.TypeFor[enum[domain.ProblemCode]](),
		reflect.TypeFor[domain.RuleKind]():            reflect.TypeFor[enum[domain.RuleKind]](),
		reflect.TypeFor[domain.RuleStatus]():          reflect.TypeFor[enum[domain.RuleStatus]](),
		reflect.TypeFor[domain.DataNeed]():            reflect.TypeFor[enum[domain.DataNeed]](),
		reflect.TypeFor[domain.ParamUnit]():           reflect.TypeFor[enum[domain.ParamUnit]](),
		reflect.TypeFor[domain.FindingType]():         reflect.TypeFor[enum[domain.FindingType]](),
		reflect.TypeFor[domain.Confidence]():          reflect.TypeFor[enum[domain.Confidence]](),
		reflect.TypeFor[domain.Risk]():                reflect.TypeFor[enum[domain.Risk]](),
		reflect.TypeFor[domain.ReviewStatus]():        reflect.TypeFor[enum[domain.ReviewStatus]](),
		reflect.TypeFor[domain.DetectionState]():      reflect.TypeFor[enum[domain.DetectionState]](),
		reflect.TypeFor[domain.FindingTab]():          reflect.TypeFor[enum[domain.FindingTab]](),
		reflect.TypeFor[domain.ReviewAction]():        reflect.TypeFor[enum[domain.ReviewAction]](),
		reflect.TypeFor[domain.DismissReason]():       reflect.TypeFor[enum[domain.DismissReason]](),
		reflect.TypeFor[domain.SuppressionDuration](): reflect.TypeFor[enum[domain.SuppressionDuration]](),
		reflect.TypeFor[domain.ImpactLabel]():         reflect.TypeFor[enum[domain.ImpactLabel]](),
		reflect.TypeFor[domain.FindingEventKind]():    reflect.TypeFor[enum[domain.FindingEventKind]](),
		reflect.TypeFor[domain.ReportFormat]():        reflect.TypeFor[enum[domain.ReportFormat]](),
		reflect.TypeFor[domain.ImportKind]():          reflect.TypeFor[enum[domain.ImportKind]](),
		reflect.TypeFor[domain.AliasSource]():         reflect.TypeFor[enum[domain.AliasSource]](),
		reflect.TypeFor[domain.MatchMethod]():         reflect.TypeFor[enum[domain.MatchMethod]](),
		reflect.TypeFor[LinkMethod]():                 reflect.TypeFor[enum[LinkMethod]](),
		reflect.TypeFor[KeyKind]():                    reflect.TypeFor[enum[KeyKind]](),
		reflect.TypeFor[ContributorStatus]():          reflect.TypeFor[enum[ContributorStatus]](),
		reflect.TypeFor[SplitUnavailableReason]():     reflect.TypeFor[enum[SplitUnavailableReason]](),
		reflect.TypeFor[ReceiveOutcome]():             reflect.TypeFor[enum[ReceiveOutcome]](),
		reflect.TypeFor[Theme]():                      reflect.TypeFor[enum[Theme]](),
		reflect.TypeFor[AssistantMode]():              reflect.TypeFor[enum[AssistantMode]](),
		reflect.TypeFor[JSONMethod]():                 reflect.TypeFor[enum[JSONMethod]](),
		reflect.TypeFor[QuestionType]():               reflect.TypeFor[enum[QuestionType]](),
		reflect.TypeFor[AnswerStatus]():               reflect.TypeFor[enum[AnswerStatus]](),
		reflect.TypeFor[LogSource]():                  reflect.TypeFor[enum[LogSource]](),
		reflect.TypeFor[KeyStore]():                   reflect.TypeFor[enum[KeyStore]](),
		reflect.TypeFor[FindingTypeFilter]():          reflect.TypeFor[enum[FindingTypeFilter]](),
		reflect.TypeFor[savings.PriceSource]():        reflect.TypeFor[enum[savings.PriceSource]](),
		reflect.TypeFor[savings.Unit]():               reflect.TypeFor[enum[savings.Unit]](),
		reflect.TypeFor[savings.Source]():             reflect.TypeFor[enum[savings.Source]](),
		reflect.TypeFor[savings.Status]():             reflect.TypeFor[enum[savings.Status]](),
		reflect.TypeFor[savings.MeasuredStatus]():     reflect.TypeFor[enum[savings.MeasuredStatus]](),
		reflect.TypeFor[analytics.MetricDailyKind]():  reflect.TypeFor[enum[analytics.MetricDailyKind]](),
		reflect.TypeFor[connectors.FieldType]():       reflect.TypeFor[enum[connectors.FieldType]](),
		reflect.TypeFor[connectors.TestState]():       reflect.TypeFor[enum[connectors.TestState]](),
		reflect.TypeFor[connectors.Group]():           reflect.TypeFor[enum[connectors.Group]](),
		reflect.TypeFor[StoredConflictChoice]():       reflect.TypeFor[enum[StoredConflictChoice]](),
		reflect.TypeFor[storage.HolderKind]():         reflect.TypeFor[enum[storage.HolderKind]](),
		reflect.TypeFor[connectors.Trigger]():         reflect.TypeFor[enum[connectors.Trigger]](),
		reflect.TypeFor[FetchTrigger]():               reflect.TypeFor[enum[FetchTrigger]](),
		reflect.TypeFor[PluginType]():                 reflect.TypeFor[enum[PluginType]](),
		reflect.TypeFor[PluginState]():                reflect.TypeFor[enum[PluginState]](),
	}
	for t, alias := range aliases {
		r.RegisterTypeAlias(t, alias)
	}
}
