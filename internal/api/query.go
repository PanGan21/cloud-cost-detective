package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Package analytics defines and fills the analytics types.
type (
	KeyKind                = analytics.KeyKind
	CostGroup              = analytics.CostGroup
	SummaryRequest         = analytics.SummaryRequest
	SummaryResponse        = analytics.SummaryResponse
	BreakdownRequest       = analytics.BreakdownRequest
	BreakdownResponse      = analytics.BreakdownResponse
	TrendRequest           = analytics.TrendRequest
	TrendResponse          = analytics.TrendResponse
	CompareRequest         = analytics.CompareRequest
	CompareResponse        = analytics.CompareResponse
	ContributorsRequest    = analytics.ContributorsRequest
	ContributorsResponse   = analytics.ContributorsResponse
	ContributorStatus      = analytics.ContributorStatus
	SplitUnavailableReason = analytics.SplitUnavailableReason
	RecordsRequest         = analytics.RecordsRequest
	RecordsCSVRequest      = analytics.RecordsCSVRequest
	RecordsResponse        = analytics.RecordsResponse
	Coverage               = analytics.Coverage
)

type summaryInput struct{ Body SummaryRequest }
type summaryOutput struct{ Body SummaryResponse }
type breakdownInput struct{ Body BreakdownRequest }
type breakdownOutput struct{ Body BreakdownResponse }
type trendInput struct{ Body TrendRequest }
type trendOutput struct{ Body TrendResponse }
type compareInput struct{ Body CompareRequest }
type compareOutput struct{ Body CompareResponse }
type contributorsInput struct{ Body ContributorsRequest }
type contributorsOutput struct{ Body ContributorsResponse }
type recordsInput struct{ Body RecordsRequest }
type recordsCSVInput struct{ Body RecordsCSVRequest }
type recordsOutput struct{ Body RecordsResponse }

func registerQuery(api huma.API, s *server) {
	errs := []int{http.StatusUnprocessableEntity}
	huma.Register(api, operation(http.MethodPost, "/query/summary", "query-summary", "Analytics",
		"Summarize cost",
		"Gross cost, credits, refunds, net cost, and record count for each currency and each cost kind.", errs),
		s.querySummary)
	huma.Register(api, operation(http.MethodPost, "/query/breakdown", "query-breakdown", "Analytics",
		"Break down cost by a dimension",
		"Cost for each value of one dimension. One \"other\" row holds the values below the top N. The \"missing\" row holds the cost with no value.", errs),
		s.queryBreakdown)
	huma.Register(api, operation(http.MethodPost, "/query/trend", "query-trend", "Analytics",
		"Cost over time",
		"Cost for each day, week, or month, optionally split by the top values of a dimension. Provisional buckets have a flag.", errs),
		s.queryTrend)
	huma.Register(api, operation(http.MethodPost, "/query/compare", "query-compare", "Analytics",
		"Compare two periods",
		"For each period: total, day count, and daily average. Then the absolute, relative, and daily average differences, and the share of the total change.", errs),
		s.queryCompare)
	huma.Register(api, operation(http.MethodPost, "/query/contributors", "query-contributors", "Analytics",
		"Explain a change between two periods",
		"The changes of the largest size, with the price and volume split. When the split is not available, the reason says why.", errs),
		s.queryContributors)
	huma.Register(api, operation(http.MethodPost, "/query/records", "query-records", "Analytics",
		"List the cost records behind a number",
		"One page of the active cost records in the scope and the period, with the import and source row of each record.", errs),
		s.queryRecords)
	huma.Register(api, download(operation(http.MethodPost, "/query/records.csv", "export-records-csv", "Analytics",
		"Export cost records as CSV",
		"All active cost records in the scope and the period as a CSV file. The file escapes text that a spreadsheet could run as a formula.", errs), "text/csv"),
		s.exportRecordsCSV)
}

func (s *server) querySummary(ctx context.Context, in *summaryInput) (*summaryOutput, error) {
	res, err := s.Analytics.Summary(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &summaryOutput{Body: res}, nil
}

func (s *server) queryBreakdown(ctx context.Context, in *breakdownInput) (*breakdownOutput, error) {
	res, err := s.Analytics.Breakdown(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &breakdownOutput{Body: res}, nil
}

func (s *server) queryTrend(ctx context.Context, in *trendInput) (*trendOutput, error) {
	res, err := s.Analytics.Trend(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &trendOutput{Body: res}, nil
}

func (s *server) queryCompare(ctx context.Context, in *compareInput) (*compareOutput, error) {
	res, err := s.Analytics.Compare(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	if err := s.nameTotals(ctx, res.TotalsAccounts); err != nil {
		return nil, problemOf(err)
	}
	return &compareOutput{Body: res}, nil
}

func (s *server) queryContributors(ctx context.Context, in *contributorsInput) (*contributorsOutput, error) {
	res, err := s.Analytics.Contributors(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	if err := s.nameTotals(ctx, res.TotalsAccounts); err != nil {
		return nil, problemOf(err)
	}
	return &contributorsOutput{Body: res}, nil
}

// nameTotals gives each account with the totals of a quick start the name of that quick start.
func (s *server) nameTotals(ctx context.Context, accounts []analytics.TotalsAccount) error {
	if len(accounts) == 0 {
		return nil
	}
	names, err := s.Store.TotalsConnections(ctx)
	if err != nil {
		return err
	}
	for i := range accounts {
		accounts[i].Connection = names[storage.AccountKey{Provider: accounts[i].Provider, BillingAccountID: accounts[i].BillingAccountID}]
	}
	return nil
}

func (s *server) queryRecords(ctx context.Context, in *recordsInput) (*recordsOutput, error) {
	res, err := s.Analytics.Records(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &recordsOutput{Body: res}, nil
}

func (s *server) exportRecordsCSV(_ context.Context, in *recordsCSVInput) (*huma.StreamResponse, error) {
	if err := in.Body.Scope.Validate(); err != nil {
		return nil, NewProblem(http.StatusUnprocessableEntity, err.Error(), "Correct the scope and send the request again.")
	}
	name := "cost-records-" + in.Body.Period.From.String() + "-to-" + in.Body.Period.To.String() + ".csv"
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
		hctx.SetHeader("Content-Disposition", attachment(name))
		if err := s.Analytics.WriteRecordsCSV(hctx.Context(), in.Body, hctx.BodyWriter()); err != nil {
			// The server already sent the status line, so the error can only end the file early.
			slog.Error("export cost records", "error", err)
		}
	}}, nil
}
