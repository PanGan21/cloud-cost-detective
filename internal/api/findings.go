package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// FindingSummary is one finding in a list.
type FindingSummary struct {
	Key                string                `json:"key" doc:"The stable identity of the finding: the rule ID and a hash of the scope, and of the event start for event rules."`
	RuleID             string                `json:"rule_id"`
	Type               domain.FindingType    `json:"type"`
	Title              string                `json:"title" doc:"One plain sentence, for example \"Object Storage grew 42 % in 3 weeks\"."`
	Scope              domain.Scope          `json:"scope" doc:"The costs that the finding is about."`
	EventStart         *domain.Date          `json:"event_start,omitempty" doc:"The first day of the event. Only for event rules."`
	EventEnd           *domain.Date          `json:"event_end,omitempty" doc:"The last day of the event. Only for event rules."`
	Impact             domain.Money          `json:"impact" doc:"Money over one month, or the total of a one-time event (section 5.4.4). For anomalies it is a cost increase, never savings."`
	ImpactLabel        domain.ImpactLabel    `json:"impact_label"`
	Priority           domain.Decimal        `json:"priority" doc:"Impact × confidence factor × risk factor. The list puts the findings whose cost continues first. Then it puts the events that ended more than 30 days before the reference date of their account. Inside each group it sorts by priority, highest first."`
	Confidence         domain.Confidence     `json:"confidence"`
	Risk               domain.Risk           `json:"risk"`
	Status             domain.ReviewStatus   `json:"status" doc:"The review status. It belongs to the user."`
	DetectionState     domain.DetectionState `json:"detection_state" doc:"It belongs to the tool. no_longer_detected: the latest run did not reproduce the finding."`
	NoLongerDetectedAt *time.Time            `json:"no_longer_detected_at,omitempty" doc:"When the finding became no_longer_detected."`
	EndedByLimits      bool                  `json:"ended_by_limits,omitempty" doc:"True when the run that ended the finding used other limits than the run that last found it. Only for no_longer_detected."`
	FirstSeenAt        time.Time             `json:"first_seen_at"`
	UpdatedAt          time.Time             `json:"updated_at" doc:"When an analysis run last changed the finding."`
	Suppression        *Suppression          `json:"suppression,omitempty" doc:"The suppression that hid the finding. The row shows it with its expiry date."`
	Review             *ReviewEvent          `json:"review,omitempty" doc:"The latest review action that is not undone, for example the dismissal with its reason. Absent when the finding has none."`
	SavingsRange       *SavingsRange         `json:"savings_range,omitempty" doc:"The savings range of an optimization finding. Absent for anomalies."`
}

// FindingDetail is one finding with everything that the finding page shows.
type FindingDetail struct {
	FindingSummary
	RuleVersion       string                    `json:"rule_version" doc:"The rule version that last updated the finding."`
	RuleName          string                    `json:"rule_name" doc:"The rule name, for example \"Sustained growth\"."`
	Observation       domain.Observation        `json:"observation"`
	WhyItMatters      string                    `json:"why_it_matters" doc:"A fixed text for each rule, with the numbers inserted."`
	Evidence          []domain.EvidenceItem     `json:"evidence" doc:"In mark order: E1, E2, and so on."`
	Params            map[string]domain.Decimal `json:"params" doc:"The limits that the rule used, by parameter name."`
	ConfidenceReasons []string                  `json:"confidence_reasons" doc:"One plain sentence for each reason."`
	RiskReasons       []string                  `json:"risk_reasons" doc:"One plain sentence for each trade-off."`
	MissingData       []string                  `json:"missing_data" doc:"Data that would increase confidence."`
	NextSteps         domain.NextSteps          `json:"next_steps"`
	History           []FindingHistoryEntry     `json:"history" doc:"The changes from analysis runs and the review actions, oldest first."`
	Savings           *Savings                  `json:"savings,omitempty" doc:"The savings estimate of an optimization finding, with its formula, assumptions, and measured savings. Absent for anomalies."`
}

// FindingHistoryEntry is one line of the history of a finding. Exactly one of Run and Review is set.
type FindingHistoryEntry struct {
	At         time.Time         `json:"at"`
	Run        *FindingRunChange `json:"run,omitempty" doc:"A change that an analysis run made."`
	Review     *ReviewEvent      `json:"review,omitempty" doc:"A review action of the user."`
	Assumption *AssumptionChange `json:"assumption,omitempty" doc:"A change of an assumption of the savings estimate by the user."`
}

// AssumptionChange is a change of an assumption by the user, as one line of the history.
type AssumptionChange struct {
	Note string `json:"note" doc:"The change in plain words, with the name of the assumption, the old value, and the new value."`
}

// FindingRunChange is a change that an analysis run made to a finding.
type FindingRunChange struct {
	RunID       int64                   `json:"run_id" minimum:"1"`
	Kind        domain.FindingEventKind `json:"kind"`
	Note        string                  `json:"note,omitempty" doc:"What changed, in plain words, for example \"Growth went from 38 % to 42 %\"."`
	FromVersion string                  `json:"from_version,omitempty" doc:"The earlier rule version. Only for rule_updated."`
	ToVersion   string                  `json:"to_version,omitempty" doc:"The new rule version. Only for rule_updated."`
}

// ReviewEvent is one review action of the user.
type ReviewEvent struct {
	ID            string               `json:"id"`
	At            time.Time            `json:"at"`
	Action        domain.ReviewAction  `json:"action"`
	Reason        domain.DismissReason `json:"reason,omitempty" doc:"Only for dismiss."`
	Note          string               `json:"note,omitempty" doc:"The reason in the words of the user. Only for the reason other."`
	SuppressionID string               `json:"suppression_id,omitempty" doc:"The suppression that the dismissal made."`
	UndoneAt      *time.Time           `json:"undone_at,omitempty" doc:"When the user undid the action."`
}

// FindingCounts are the number of findings in each list, for the tabs.
type FindingCounts struct {
	Open         int `json:"open" minimum:"0" doc:"Open findings that the latest run reproduced."`
	Acknowledged int `json:"acknowledged" minimum:"0"`
	Dismissed    int `json:"dismissed" minimum:"0" doc:"Includes the findings that a suppression hid."`
	Resolved     int `json:"resolved" minimum:"0"`
	Ended        int `json:"ended" minimum:"0" doc:"Open findings that the latest run did not reproduce."`
}

// FindingList is one list of findings, sorted by currency and then by priority, highest first.
type FindingList struct {
	Findings      []FindingSummary  `json:"findings" doc:"At most limit findings, after the offset."`
	Total         int               `json:"total" minimum:"0" doc:"All findings that match the filters, before the offset and the limit."`
	Counts        FindingCounts     `json:"counts" doc:"The findings in each list that match the type, confidence, and currency filters."`
	Currencies    []domain.Currency `json:"currencies" doc:"The currencies of all findings, for the currency filter."`
	SavingsTotals []SavingsTotal    `json:"savings_totals" doc:"The potential savings total of each currency: open, active optimization findings with an estimate, each resource one time. The main currency comes first. The totals use the same type, confidence, and currency filters as the list."`
	HasSavings    bool              `json:"has_savings" doc:"True when the workspace has optimization findings in some list, with no filter. With false, the list shows no savings line."`
}

// ReviewRequest is one review action.
type ReviewRequest struct {
	Action   domain.ReviewAction        `json:"action"`
	Reason   domain.DismissReason       `json:"reason,omitempty" doc:"Required for dismiss. Not allowed for other actions."`
	Note     string                     `json:"note,omitempty" maxLength:"500" doc:"Required for the reason other."`
	Suppress domain.SuppressionDuration `json:"suppress,omitempty" doc:"Only for the reason expected. Hides future findings of this rule for this scope for the duration. Absent makes no suppression."`
}

// ReviewResult is the answer to a review action.
type ReviewResult struct {
	Event   ReviewEvent   `json:"event" doc:"The new review event. Its ID undoes it."`
	Finding FindingDetail `json:"finding" doc:"The finding after the action."`
}

// Suppression hides new findings of one rule for one scope (section 5.6).
type Suppression struct {
	ID                 string               `json:"id"`
	RuleID             string               `json:"rule_id"`
	RuleName           string               `json:"rule_name"`
	Scope              domain.Scope         `json:"scope"`
	Reason             domain.DismissReason `json:"reason"`
	CreatedAt          time.Time            `json:"created_at"`
	ExpiresAt          *time.Time           `json:"expires_at,omitempty" doc:"Absent for a suppression with no expiry."`
	SourceFindingKey   string               `json:"source_finding_key" doc:"The finding whose dismissal made the suppression."`
	SourceFindingTitle string               `json:"source_finding_title"`
	HiddenCount        int                  `json:"hidden_count" minimum:"0" doc:"The findings that the suppression hid."`
}

// SuppressionList is the list of active suppressions, newest first.
type SuppressionList struct {
	Suppressions []Suppression `json:"suppressions"`
}

type findingPath struct {
	Key string `path:"key" doc:"The finding key. A key that names no finding gives 404."`
}

type listFindingsInput struct {
	Status        domain.FindingTab `query:"status" default:"open" doc:"The list to show."`
	Type          FindingTypeFilter `query:"type" doc:"increase: only cost increases (anomaly rules). savings: only potential savings (optimization rules). Absent gives all types."`
	MinConfidence domain.Confidence `query:"min_confidence" doc:"Only findings with this confidence or higher. Absent gives all."`
	Currency      domain.Currency   `query:"currency" doc:"Only findings in this currency. Absent gives all currencies. The Overview asks for the open findings of one currency with limit 3."`
	Limit         int               `query:"limit" default:"100" minimum:"1" maximum:"500"`
	Offset        int               `query:"offset" default:"0" minimum:"0" doc:"Skips this many findings of the list, for the next page."`
}

type reviewInput struct {
	Key  string `path:"key" doc:"The finding key. A key that names no finding gives 404."`
	Body ReviewRequest
}

type undoReviewInput struct {
	Key   string `path:"key" doc:"The finding key. A key that names no finding gives 404."`
	Event string `path:"event" doc:"The review event ID."`
}

type suppressionPath struct {
	ID string `path:"id" doc:"The suppression ID."`
}

type findingListOutput struct{ Body FindingList }
type findingOutput struct{ Body FindingDetail }
type reviewOutput struct{ Body ReviewResult }
type suppressionListOutput struct{ Body SuppressionList }
type suppressionOutput struct{ Body Suppression }

func registerFindings(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/findings", "list-findings", "Findings",
		"List findings",
		"One list of findings with the counts for each list. The open list holds only findings that the latest run reproduced.", []int{http.StatusUnprocessableEntity}),
		s.listFindings)
	huma.Register(api, operation(http.MethodGet, "/findings/{key}", "get-finding", "Findings",
		"Get a finding",
		"The observation, evidence, impact, confidence, risk, missing data, next steps, and history of one finding.", []int{http.StatusNotFound, http.StatusUnprocessableEntity}),
		s.getFinding)
	huma.Register(api, created(operation(http.MethodPost, "/findings/{key}/review", "review-finding", "Findings",
		"Review a finding",
		"Acknowledges, dismisses, or resolves a finding. A dismissal needs a reason. A dismissal with the reason expected can make a suppression.", []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity})),
		s.reviewFinding)
	huma.Register(api, operation(http.MethodDelete, "/findings/{key}/review/{event}", "undo-review", "Findings",
		"Undo a review action",
		"Restores the review status from before the action and deletes the suppression that the action made. You can undo only the latest action that is not undone. The answer is the finding.", []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity}),
		s.undoReview)
	huma.Register(api, operation(http.MethodGet, "/suppressions", "list-suppressions", "Suppressions",
		"List suppressions",
		"Active suppressions, newest first, with their rule, scope, and expiry date.", nil),
		s.listSuppressions)
	huma.Register(api, operation(http.MethodDelete, "/suppressions/{id}", "delete-suppression", "Suppressions",
		"Delete a suppression",
		"Deletes a suppression. The findings that it hid return to open. The finding whose dismissal made it stays dismissed.", []int{http.StatusNotFound}),
		s.deleteSuppression)
	huma.Register(api, operation(http.MethodPost, "/suppressions/{id}/restore", "restore-suppression", "Suppressions",
		"Restore a deleted suppression",
		"Undoes the delete of a suppression. It hides the findings that the delete opened again, if they are open now. The answer is the suppression.", []int{http.StatusNotFound, http.StatusConflict}),
		s.restoreSuppression)
}

func (s *server) listFindings(ctx context.Context, in *listFindingsInput) (*findingListOutput, error) {
	list, err := s.Findings.List(ctx, findings.Filter{
		Tab: in.Status, Type: in.Type.findingType(), MinConfidence: in.MinConfidence, Currency: in.Currency, Limit: in.Limit, Offset: in.Offset,
	})
	if err != nil {
		return nil, problemOf(err)
	}
	out := FindingList{
		Findings: make([]FindingSummary, len(list.Findings)), Total: list.Total, Currencies: list.Currencies,
		SavingsTotals: totalsOf(list.SavingsTotals),
		HasSavings:    list.HasSavings,
		Counts: FindingCounts{
			Open: list.Counts[domain.TabOpen], Acknowledged: list.Counts[domain.TabAcknowledged],
			Dismissed: list.Counts[domain.TabDismissed], Resolved: list.Counts[domain.TabResolved], Ended: list.Counts[domain.TabEnded],
		},
	}
	for i, f := range list.Findings {
		var sup *findings.SuppressionInfo
		if info, ok := list.Suppressions[f.SuppressionID]; ok {
			sup = &info
		}
		var review *storage.ReviewEvent
		if r, ok := list.Reviews[f.Key]; ok {
			review = &r
		}
		if out.Findings[i], err = summaryOf(f, sup, review); err != nil {
			return nil, problemOf(err)
		}
	}
	return &findingListOutput{Body: out}, nil
}

func summaryOf(f storage.Finding, sup *findings.SuppressionInfo, review *storage.ReviewEvent) (FindingSummary, error) {
	t, err := domain.FindingTypeOf(f.RuleID)
	if err != nil {
		return FindingSummary{}, err
	}
	out := FindingSummary{
		Key: f.Key, RuleID: f.RuleID, Type: t, Title: f.Title, Scope: f.Scope, EventStart: f.EventStart, EventEnd: f.EventEnd,
		Impact: f.Impact, ImpactLabel: f.ImpactLabel, Priority: f.Priority, Confidence: f.Confidence, Risk: f.Risk,
		Status: f.Status, DetectionState: f.DetectionState, NoLongerDetectedAt: f.NoLongerDetectedAt, EndedByLimits: f.EndedByLimits,
		FirstSeenAt: f.FirstSeenAt, UpdatedAt: f.UpdatedAt, SavingsRange: rangeOf(f.Savings),
	}
	if sup != nil {
		v := suppressionOf(*sup)
		out.Suppression = &v
	}
	if review != nil {
		v := reviewEventOf(*review)
		out.Review = &v
	}
	return out, nil
}

func suppressionOf(info findings.SuppressionInfo) Suppression {
	return Suppression{
		ID: info.ID, RuleID: info.RuleID, RuleName: info.RuleName, Scope: info.Scope, Reason: info.Reason,
		CreatedAt: info.CreatedAt, ExpiresAt: info.ExpiresAt, SourceFindingKey: info.SourceFindingKey,
		SourceFindingTitle: info.SourceTitle, HiddenCount: info.HiddenCount,
	}
}

func detailOf(d findings.Detail) (FindingDetail, error) {
	summary, err := summaryOf(d.Finding, d.Suppression, latestReview(d.Reviews))
	if err != nil {
		return FindingDetail{}, err
	}
	f := d.Finding
	f.NextSteps.Investigate, f.NextSteps.Change = nonNil(f.NextSteps.Investigate), nonNil(f.NextSteps.Change)
	out := FindingDetail{
		FindingSummary: summary, RuleVersion: f.RuleVersion, RuleName: d.RuleName, Observation: f.Observation,
		WhyItMatters: f.WhyItMatters, Evidence: f.Evidence, Params: f.Params, ConfidenceReasons: nonNil(f.ConfidenceReasons),
		RiskReasons: nonNil(f.RiskReasons), MissingData: nonNil(f.MissingData), NextSteps: f.NextSteps, History: history(d),
		Savings: savingsOf(f.Savings),
	}
	return out, nil
}

// latestReview returns the latest review action that is not undone, or nil.
func latestReview(reviews []storage.ReviewEvent) *storage.ReviewEvent {
	for i := len(reviews) - 1; i >= 0; i-- {
		if reviews[i].UndoneAt == nil {
			return &reviews[i]
		}
	}
	return nil
}

// history merges the changes of the analysis runs and the review actions, oldest first.
func history(d findings.Detail) []FindingHistoryEntry {
	out := make([]FindingHistoryEntry, 0, len(d.Runs)+len(d.Reviews))
	for _, e := range d.Runs {
		if e.Kind == domain.EventAssumptionChanged {
			out = append(out, FindingHistoryEntry{At: e.At, Assumption: &AssumptionChange{Note: e.Note}})
			continue
		}
		out = append(out, FindingHistoryEntry{At: e.At, Run: &FindingRunChange{
			RunID: e.RunID, Kind: e.Kind, Note: e.Note, FromVersion: e.FromVersion, ToVersion: e.ToVersion,
		}})
	}
	for _, e := range d.Reviews {
		r := reviewEventOf(e)
		out = append(out, FindingHistoryEntry{At: e.At, Review: &r})
	}
	slices.SortStableFunc(out, func(a, b FindingHistoryEntry) int { return a.At.Compare(b.At) })
	return out
}

func reviewEventOf(e storage.ReviewEvent) ReviewEvent {
	return ReviewEvent{
		ID: e.ID, At: e.At, Action: e.Action, Reason: e.Reason, Note: e.Note, SuppressionID: e.SuppressionID, UndoneAt: e.UndoneAt,
	}
}

func (s *server) findingOutput(ctx context.Context, key string) (*findingOutput, error) {
	d, err := s.Findings.Get(ctx, key)
	if err != nil {
		return nil, problemOf(err)
	}
	detail, err := detailOf(d)
	if err != nil {
		return nil, problemOf(err)
	}
	if detail.Savings != nil {
		if detail.Savings.TypeSuggestions, err = s.Findings.TypeSuggestions(ctx, d.Finding); err != nil {
			return nil, problemOf(err)
		}
	}
	return &findingOutput{Body: detail}, nil
}

func (s *server) getFinding(ctx context.Context, in *findingPath) (*findingOutput, error) {
	return s.findingOutput(ctx, in.Key)
}

func (s *server) reviewFinding(ctx context.Context, in *reviewInput) (*reviewOutput, error) {
	e, err := s.Findings.Review(ctx, in.Key, findings.ReviewRequest{
		Action: in.Body.Action, Reason: in.Body.Reason, Note: in.Body.Note, Suppress: in.Body.Suppress,
	})
	if err != nil {
		return nil, problemOf(err)
	}
	f, err := s.findingOutput(ctx, in.Key)
	if err != nil {
		return nil, err
	}
	return &reviewOutput{Body: ReviewResult{Event: reviewEventOf(e), Finding: f.Body}}, nil
}

func (s *server) undoReview(ctx context.Context, in *undoReviewInput) (*findingOutput, error) {
	if err := s.Findings.Undo(ctx, in.Key, in.Event); err != nil {
		return nil, problemOf(err)
	}
	return s.findingOutput(ctx, in.Key)
}

func (s *server) listSuppressions(ctx context.Context, _ *struct{}) (*suppressionListOutput, error) {
	infos, err := s.Findings.Suppressions(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &suppressionListOutput{Body: SuppressionList{Suppressions: make([]Suppression, len(infos))}}
	for i, info := range infos {
		out.Body.Suppressions[i] = suppressionOf(info)
	}
	return out, nil
}

func (s *server) deleteSuppression(ctx context.Context, in *suppressionPath) (*struct{}, error) {
	if err := s.Findings.DeleteSuppression(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	return &struct{}{}, nil
}

func (s *server) restoreSuppression(ctx context.Context, in *suppressionPath) (*suppressionOutput, error) {
	info, err := s.Findings.RestoreSuppression(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &suppressionOutput{Body: suppressionOf(info)}, nil
}
