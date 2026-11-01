package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// ResourceLink is the link of one alias to a billing resource (section 5.1.10).
type ResourceLink struct {
	AliasSource       domain.AliasSource `json:"alias_source"`
	Alias             string             `json:"alias" doc:"The name of the resource in the metrics or the inventory."`
	BillingResourceID string             `json:"billing_resource_id"`
	MatchMethod       domain.MatchMethod `json:"match_method"`
}

// UnlinkedAlias is an alias with no link to a billing resource.
type UnlinkedAlias struct {
	AliasSource domain.AliasSource `json:"alias_source"`
	Alias       string             `json:"alias"`
	Samples     int64              `json:"samples" minimum:"1" doc:"The samples of the alias, or for inventory its records."`
	LastSample  time.Time          `json:"last_sample" doc:"The time of the newest sample, or for inventory the newest observation."`
	MatchMethod domain.MatchMethod `json:"match_method" doc:"none: no method gave exactly one billing resource. none_manual: the user chose \"no link\"."`
	Reason      string             `json:"reason" doc:"Why the alias has no link, for example \"Matches 3 billing resources\"."`
	Candidates  []string           `json:"candidates" doc:"The billing resource IDs that matched when the reason is an ambiguous match."`
}

// LinkMethod is the method of a change of a link.
type LinkMethod string

const (
	LinkManual     LinkMethod = "manual"
	LinkNoneManual LinkMethod = "none_manual"
	LinkAutomatic  LinkMethod = "automatic"
)

func (LinkMethod) Values() []LinkMethod {
	return []LinkMethod{LinkManual, LinkNoneManual, LinkAutomatic}
}

// LinkChange is a manual decision for one alias.
type LinkChange struct {
	AliasSource       domain.AliasSource `json:"alias_source"`
	Alias             string             `json:"alias" minLength:"1"`
	Method            LinkMethod         `json:"method" doc:"manual: a link to billing_resource_id. none_manual: no link. automatic: delete the manual decision, so that the automatic methods apply again."`
	BillingResourceID string             `json:"billing_resource_id,omitempty" doc:"Required for the method manual."`
}

// LinkChangeRequest changes the links of some aliases in one step.
type LinkChangeRequest struct {
	Changes []LinkChange `json:"changes" minItems:"1" maxItems:"1000"`
}

// LinkChangeResult has the earlier state of each alias, in the form of the request. Send it back to undo the change.
type LinkChangeResult struct {
	Earlier []LinkChange `json:"earlier"`
	Job     *Job         `json:"job,omitempty" doc:"The analysis run that the change started. Absent when the workspace has no cost data."`
}

// IdentityPatternList is the full list of identity patterns, in the order that they apply.
type IdentityPatternList struct {
	Patterns []domain.IdentityPattern `json:"patterns" maxItems:"100"`
}

// IdentityPatternResult is the stored list of patterns and the analysis run that the change started.
type IdentityPatternResult struct {
	Patterns []domain.IdentityPattern `json:"patterns"`
	Job      *Job                     `json:"job,omitempty" doc:"Absent when the workspace has no cost data."`
}

// PatternPreview is the aliases with no link now that a pattern would link.
type PatternPreview struct {
	Links           []ResourceLink `json:"links"`
	ManualDecisions int            `json:"manual_decisions" doc:"The aliases that the pattern would link but that have a manual decision. The decision stays."`
}

// BillingResource is a billing resource for a manual link.
type BillingResource struct {
	ID               string         `json:"id"`
	Name             string         `json:"name,omitempty"`
	Service          string         `json:"service"`
	BillingAccountID string         `json:"billing_account_id"`
	Cost30Days       []domain.Money `json:"cost_30_days" doc:"The effective cost of the 30 days that end at the data end date, for each currency."`
}

type sourceQuery struct {
	Source domain.AliasSource `query:"source" doc:"metrics or inventory. Empty gives both."`
}

// UnlinkedAliasList is the aliases with no link to a billing resource.
type UnlinkedAliasList struct {
	Aliases []UnlinkedAlias `json:"aliases" doc:"Sorted by source, metrics first, then by alias."`
}

// ResourceLinkList is the aliases with a link to a billing resource.
type ResourceLinkList struct {
	Links []ResourceLink `json:"links" doc:"Sorted by source, metrics first, then by alias."`
}

type unlinkedOutput struct{ Body UnlinkedAliasList }
type linksOutput struct{ Body ResourceLinkList }
type linkChangeInput struct{ Body LinkChangeRequest }
type linkChangeOutput struct{ Body LinkChangeResult }
type billingResourcesInput struct {
	Search string `query:"search" maxLength:"200" doc:"Text in the resource ID or the resource name. The comparison ignores case."`
	Limit  int    `query:"limit" default:"20" minimum:"1" maximum:"200"`
}
type billingResourcesOutput struct {
	Body struct {
		Resources []BillingResource `json:"resources" doc:"The largest cost of the last 30 days first."`
		Total     int               `json:"total" doc:"The number of billing resources that match the search. It can be more than the limit."`
	}
}
type patternsOutput struct{ Body IdentityPatternList }
type patternsInput struct{ Body IdentityPatternList }
type patternsResultOutput struct{ Body IdentityPatternResult }
type patternPreviewInput struct{ Body domain.IdentityPattern }
type patternPreviewOutput struct{ Body PatternPreview }

func registerResources(api huma.API, s *server) {
	invalid := []int{http.StatusUnprocessableEntity}
	huma.Register(api, operation(http.MethodGet, "/resources/unlinked", "list-unlinked-resources", "Resources",
		"List aliases with no link",
		"One row for each alias of the metrics or the inventory with no link to a billing resource (section 5.1.10).", invalid),
		s.listUnlinked)
	huma.Register(api, operation(http.MethodGet, "/resources/identity", "list-resource-links", "Resources",
		"List resource links",
		"The aliases with a link to a billing resource, with the match method.", invalid),
		s.listLinks)
	huma.Register(api, operation(http.MethodPut, "/resources/identity", "change-resource-links", "Resources",
		"Change resource links",
		"Stores manual decisions for some aliases, matches all aliases again, and starts an analysis run. The answer gives the earlier state of each alias. Send it back to undo the change. An unknown alias or billing resource ID gives 422 with the type unknown-alias or unknown-billing-resource.", invalid),
		s.changeLinks)
	huma.Register(api, operation(http.MethodGet, "/resources/billing", "list-billing-resources", "Resources",
		"Find billing resources",
		"Billing resource IDs and names for a manual link, with the service, the account, and the cost of the last 30 days.", invalid),
		s.listBillingResources)
	huma.Register(api, operation(http.MethodGet, "/resources/patterns", "list-identity-patterns", "Resources",
		"List identity patterns",
		"The patterns that change an alias into a billing resource ID, in the order that they apply.", nil),
		s.listPatterns)
	huma.Register(api, operation(http.MethodPut, "/resources/patterns", "replace-identity-patterns", "Resources",
		"Replace identity patterns",
		"Replaces the full list of patterns, matches all aliases again, and starts an analysis run. A text without exactly one * gives 422. A new or changed pattern with the same name pattern and billing ID pattern, or one equal to another pattern, also gives 422. Stored patterns that stay unchanged do not.", invalid),
		s.replacePatterns)
	huma.Register(api, operation(http.MethodPost, "/resources/patterns/preview", "preview-identity-pattern", "Resources",
		"Preview a pattern",
		"The aliases with no link now that one pattern would link, each with its billing resource ID, and the number of aliases that keep a manual decision. It stores nothing.", invalid),
		s.previewPattern)
}

func (s *server) listUnlinked(ctx context.Context, in *sourceQuery) (*unlinkedOutput, error) {
	rows, err := s.Store.IdentityRows(ctx, in.Source)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &unlinkedOutput{}
	out.Body.Aliases = []UnlinkedAlias{}
	for _, r := range rows {
		if !r.Method.Linked() {
			out.Body.Aliases = append(out.Body.Aliases, UnlinkedAlias{
				AliasSource: r.Source, Alias: r.Alias, Samples: r.Observations, LastSample: r.Last.UTC(),
				MatchMethod: r.Method, Reason: r.Reason, Candidates: r.Candidates,
			})
		}
	}
	return out, nil
}

func (s *server) listLinks(ctx context.Context, in *sourceQuery) (*linksOutput, error) {
	rows, err := s.Store.IdentityRows(ctx, in.Source)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &linksOutput{}
	out.Body.Links = []ResourceLink{}
	for _, r := range rows {
		if r.Method.Linked() {
			out.Body.Links = append(out.Body.Links, ResourceLink{AliasSource: r.Source, Alias: r.Alias, BillingResourceID: r.BillingResourceID, MatchMethod: r.Method})
		}
	}
	return out, nil
}

func (s *server) changeLinks(ctx context.Context, in *linkChangeInput) (*linkChangeOutput, error) {
	changes := make([]storage.IdentityChange, len(in.Body.Changes))
	for i, c := range in.Body.Changes {
		if c.Method == LinkManual && c.BillingResourceID == "" {
			return nil, NewProblem(http.StatusUnprocessableEntity, fmt.Sprintf("Change %d has the method manual but no billing resource ID.", i+1),
				"Send billing_resource_id with the method manual.")
		}
		changes[i] = storage.IdentityChange{Source: c.AliasSource, Alias: c.Alias, Method: domain.MatchMethod(c.Method), BillingResourceID: c.BillingResourceID}
	}
	earlier, err := s.Store.SetIdentity(ctx, changes)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &linkChangeOutput{Body: LinkChangeResult{Earlier: make([]LinkChange, len(earlier))}}
	for i, e := range earlier {
		out.Body.Earlier[i] = LinkChange{AliasSource: e.Source, Alias: e.Alias, Method: LinkMethod(e.Method), BillingResourceID: e.BillingResourceID}
	}
	if out.Body.Job, err = s.startAnalysis(ctx); err != nil {
		return nil, problemOf(err)
	}
	return out, nil
}

// startAnalysis starts an analysis run when the workspace has cost data and returns its job.
func (s *server) startAnalysis(ctx context.Context) (*Job, error) {
	j, err := s.analyzeIfData(ctx)
	if err != nil || j == nil {
		return nil, err
	}
	job := jobOf(*j)
	return &job, nil
}

func (s *server) listBillingResources(ctx context.Context, in *billingResourcesInput) (*billingResourcesOutput, error) {
	list, total, err := s.Store.BillingResources(ctx, in.Search, in.Limit)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &billingResourcesOutput{}
	out.Body.Total = total
	out.Body.Resources = make([]BillingResource, len(list))
	for i, r := range list {
		out.Body.Resources[i] = BillingResource{ID: r.ID, Name: r.Name, Service: r.Service, BillingAccountID: r.AccountID, Cost30Days: r.Cost30Days}
	}
	return out, nil
}

func (s *server) listPatterns(ctx context.Context, _ *struct{}) (*patternsOutput, error) {
	patterns, err := s.Store.IdentityPatterns(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	return &patternsOutput{Body: IdentityPatternList{Patterns: patterns}}, nil
}

func (s *server) replacePatterns(ctx context.Context, in *patternsInput) (*patternsResultOutput, error) {
	patterns := slices.Clone(in.Body.Patterns)
	if patterns == nil {
		patterns = []domain.IdentityPattern{}
	}
	if err := s.Store.SetIdentityPatterns(ctx, patterns); err != nil {
		return nil, problemOf(err)
	}
	out := &patternsResultOutput{Body: IdentityPatternResult{Patterns: patterns}}
	var err error
	if out.Body.Job, err = s.startAnalysis(ctx); err != nil {
		return nil, problemOf(err)
	}
	return out, nil
}

func (s *server) previewPattern(ctx context.Context, in *patternPreviewInput) (*patternPreviewOutput, error) {
	links, kept, err := s.Store.PreviewPattern(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &patternPreviewOutput{Body: PatternPreview{Links: make([]ResourceLink, len(links)), ManualDecisions: kept}}
	for i, l := range links {
		out.Body.Links[i] = ResourceLink{AliasSource: l.Source, Alias: l.Name, BillingResourceID: l.BillingResourceID, MatchMethod: l.Method}
	}
	return out, nil
}
