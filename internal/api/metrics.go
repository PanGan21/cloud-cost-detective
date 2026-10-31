package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
)

// Package analytics defines and fills the metrics types.
type (
	MetricSummaryRequest     = analytics.MetricSummaryRequest
	MetricSummary            = analytics.MetricSummary
	MetricSamplesRequest     = analytics.MetricSamplesRequest
	MetricSamplesResponse    = analytics.MetricSamplesResponse
	InventoryRecordsRequest  = analytics.InventoryRecordsRequest
	InventoryRecordsResponse = analytics.InventoryRecordsResponse
)

type metricSummaryInput struct{ Body MetricSummaryRequest }
type metricSummaryOutput struct{ Body MetricSummary }
type metricSamplesInput struct{ Body MetricSamplesRequest }
type metricSamplesOutput struct{ Body MetricSamplesResponse }
type inventoryRecordsInput struct{ Body InventoryRecordsRequest }
type inventoryRecordsOutput struct{ Body InventoryRecordsResponse }

func registerMetrics(api huma.API, s *server) {
	errs := []int{http.StatusUnprocessableEntity}
	huma.Register(api, operation(http.MethodPost, "/query/metric-summary", "query-metric-summary", "Analytics",
		"Summarize a metric of a resource",
		"Average, p50, p95, maximum, sample count, and the percent of whole hours with samples of one metric of one billing resource. The samples of all its aliases and labels are one set.", errs),
		s.queryMetricSummary)
	huma.Register(api, operation(http.MethodPost, "/query/metric-samples", "query-metric-samples", "Analytics",
		"List the samples behind a metric number",
		"The samples of one metric of one billing resource in the period, with the alias, the source file, and the source row of each sample.", errs),
		s.queryMetricSamples)
	huma.Register(api, download(operation(http.MethodPost, "/query/metric-samples.csv", "export-metric-samples-csv", "Analytics",
		"Export metric samples as CSV",
		"All samples of one metric of one billing resource in the period as a CSV file. The file escapes text that a spreadsheet could run as a formula.", errs), "text/csv"),
		s.exportMetricSamplesCSV)
	huma.Register(api, operation(http.MethodPost, "/query/inventory-records", "query-inventory-records", "Analytics",
		"List the inventory records of a resource",
		"The inventory records of all aliases of one billing resource, the newest first, with the source file and the source row.", errs),
		s.queryInventoryRecords)
}

func (s *server) queryMetricSummary(ctx context.Context, in *metricSummaryInput) (*metricSummaryOutput, error) {
	res, err := s.Analytics.MetricSummary(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &metricSummaryOutput{Body: res}, nil
}

func (s *server) queryMetricSamples(ctx context.Context, in *metricSamplesInput) (*metricSamplesOutput, error) {
	res, err := s.Analytics.MetricSamples(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &metricSamplesOutput{Body: res}, nil
}

func (s *server) exportMetricSamplesCSV(_ context.Context, in *metricSamplesInput) (*huma.StreamResponse, error) {
	p := in.Body.Period
	name := "metric-samples-" + p.From.String() + "-to-" + p.To.String() + ".csv"
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
		hctx.SetHeader("Content-Disposition", attachment(name))
		if err := s.Analytics.WriteMetricSamplesCSV(hctx.Context(), in.Body, hctx.BodyWriter()); err != nil {
			// The server already sent the status line, so the error can only end the file early.
			slog.Error("export metric samples", "error", err)
		}
	}}, nil
}

func (s *server) queryInventoryRecords(ctx context.Context, in *inventoryRecordsInput) (*inventoryRecordsOutput, error) {
	res, err := s.Analytics.InventoryRecords(ctx, in.Body)
	if err != nil {
		return nil, problemOf(err)
	}
	return &inventoryRecordsOutput{Body: res}, nil
}
