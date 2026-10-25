package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// ReportRequest holds the choices of a report. Absent fields use the defaults of section 5.7.
type ReportRequest struct {
	Period         *domain.Period        `json:"period,omitempty" doc:"The period of the report. Absent gives the last full month of the data: the month of the reference date if the reference date is its last day, and else the month before."`
	ComparePeriod  *domain.Period        `json:"compare_period,omitempty" doc:"The period to compare with. It must end before the period starts, else 422. When it is absent and the period is whole months, it is the same number of whole months just before the period, for example August for September. Else it is the same number of days just before the period."`
	Statuses       []domain.ReviewStatus `json:"statuses,omitempty" minItems:"1" uniqueItems:"true" doc:"The review statuses of the findings in the report. Absent gives open, acknowledged, and resolved. Open includes the open findings that the latest run no longer detects. An empty list is not valid."`
	Format         domain.ReportFormat   `json:"format,omitempty" default:"html" doc:"html: one self-contained file that prints to PDF. md: Markdown. csv: one row for each finding. json: the full snapshot."`
	Redact         bool                  `json:"redact,omitempty" doc:"Replace account IDs, resource IDs, and resource names with stand-in names, for example account-1 and resource-17, before the server stores the report."`
	AI             bool                  `json:"ai,omitempty" doc:"Include AI explanations: one paragraph for each currency, from the evidence of a guided Increase question. Export calls the model. The preview never calls it. Needs a ready assistant, and consent for a hosted endpoint: else 409, with the type consent-required for missing consent. If the AI provider fails or the model gives no valid answer, the answer is 502 and the server stores nothing."`
	AcceptProvider bool                  `json:"accept_provider,omitempty" doc:"With ai: the user accepted to send data to the endpoint. It records consent for the endpoint (section 5.8.3)."`
}

// Report is one stored report. Its snapshot keeps the numbers of the time of export.
type Report struct {
	ID            string                `json:"id"`
	CreatedAt     time.Time             `json:"created_at"`
	Format        domain.ReportFormat   `json:"format"`
	Period        domain.Period         `json:"period"`
	ComparePeriod domain.Period         `json:"compare_period"`
	Statuses      []domain.ReviewStatus `json:"statuses"`
	Redacted      bool                  `json:"redacted" doc:"True when the report has stand-in names in place of account IDs, resource IDs, and resource names."`
	Title         string                `json:"title" doc:"For example \"Cost report, September 2026\"."`
	FileName      string                `json:"file_name" doc:"The name of the downloaded file, for example \"report-2026-09.html\", or \"report-2026-09-ids-hidden.html\" for a redacted report."`
	FindingCount  int                   `json:"finding_count" minimum:"0" doc:"The findings in the report."`
	AIText        bool                  `json:"ai_text" doc:"True when the report has AI explanations."`
}

// ReportList is the list of stored reports, newest first.
type ReportList struct {
	Reports []Report `json:"reports"`
}

// ReportPreview is the start of a report with the current choices. The server stores nothing.
type ReportPreview struct {
	Title string `json:"title" doc:"For example \"Cost report, September 2026\"."`
	HTML  string `json:"html" doc:"A complete HTML document with the start of the report: the period, the data coverage, and the spend summary for each currency. It has no scripts and a strict Content-Security-Policy. Show it in a sandboxed iframe with srcdoc. It is the same for each format."`
}

type reportPath struct {
	ID string `path:"id" doc:"The report ID."`
}

type createReportInput struct{ Body ReportRequest }
type reportOutput struct{ Body Report }
type reportListOutput struct{ Body ReportList }
type reportPreviewOutput struct{ Body ReportPreview }

func registerReports(api huma.API, s *server) {
	errs := []int{http.StatusConflict, http.StatusUnprocessableEntity}
	huma.Register(api, created(operation(http.MethodPost, "/reports", "create-report", "Reports",
		"Export a report",
		"Makes a snapshot of the analytics results and of the findings of the period, and stores it with the choices. Download the file with GET /reports/{id}/download. The report shows the export time in the reporting time zone. A workspace with no cost data, or a period with no cost data, gives 409, and the server stores nothing. A comparison period that does not end before the period starts gives 422. With ai, export calls the model. It gives 409 when the assistant is not ready or the endpoint needs consent (type consent-required). It gives 422 for the format csv. It gives 502 when the AI provider fails or the model gives no valid answer. The server stores nothing after an error.", append(errs, http.StatusBadGateway))),
		s.createReport)
	huma.Register(api, operation(http.MethodPost, "/reports/preview", "preview-report", "Reports",
		"Preview a report",
		"The start of the report with the choices, as HTML. The server stores nothing, also no stand-in names. A workspace with no cost data gives 409.", errs),
		s.previewReport)
	huma.Register(api, operation(http.MethodGet, "/reports", "list-reports", "Reports",
		"List reports",
		"The stored reports, newest first. Deleted reports are not in the list.", nil),
		s.listReports)
	huma.Register(api, reportDownload(operation(http.MethodGet, "/reports/{id}/download", "download-report", "Reports",
		"Download a report",
		"Makes the file again from the stored snapshot, in the format of the report. The numbers never change.", []int{http.StatusNotFound})),
		s.downloadReport)
	huma.Register(api, operation(http.MethodDelete, "/reports/{id}", "delete-report", "Reports",
		"Delete a report",
		"Deletes a report. POST /reports/{id}/restore undoes the delete until the next delete of a report or the next server start (ccd start).", []int{http.StatusNotFound}),
		s.deleteReport)
	huma.Register(api, operation(http.MethodPost, "/reports/{id}/restore", "restore-report", "Reports",
		"Restore a deleted report",
		"Undoes the delete of a report. The answer is the report.", []int{http.StatusNotFound, http.StatusConflict}),
		s.restoreReport)
}

// reportDownload documents the file of a report in each of its formats.
func reportDownload(op huma.Operation) huma.Operation {
	content := map[string]*huma.MediaType{}
	for _, mediaType := range []string{"text/html", "text/markdown", "text/csv", "application/json"} {
		content[mediaType] = &huma.MediaType{Schema: &huma.Schema{Type: huma.TypeString}}
	}
	op.Responses = map[string]*huma.Response{
		"200": {
			Description: "The file in the format of the report. The Content-Disposition header gives its name.",
			Headers:     map[string]*huma.Header{"Content-Disposition": {Schema: &huma.Schema{Type: huma.TypeString}}},
			Content:     content,
		},
	}
	return op
}

func reportOf(r storage.Report) Report {
	return Report{
		ID: r.ID, CreatedAt: r.CreatedAt, Format: r.Format, Period: r.Period, ComparePeriod: r.ComparePeriod,
		Statuses: r.Statuses, Redacted: r.Redacted, Title: reports.Title(r.Period), FileName: reports.FileName(r.Period, r.Format, r.Redacted),
		FindingCount: r.FindingCount, AIText: r.AIText,
	}
}

func optionsOf(r ReportRequest) reports.Options {
	return reports.Options{
		Period: r.Period, ComparePeriod: r.ComparePeriod, Statuses: r.Statuses, Format: r.Format, Redact: r.Redact,
		AI: r.AI, AcceptProvider: r.AcceptProvider,
	}
}

func (s *server) createReport(ctx context.Context, in *createReportInput) (*reportOutput, error) {
	settings, err := s.settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	o := optionsOf(in.Body)
	o.TimeZone = settings.ReportingTimeZone
	r, err := s.Reports.Create(ctx, o)
	if err != nil {
		return nil, problemOf(err)
	}
	return &reportOutput{Body: reportOf(r)}, nil
}

func (s *server) previewReport(ctx context.Context, in *createReportInput) (*reportPreviewOutput, error) {
	settings, err := s.settings(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	o := optionsOf(in.Body)
	o.TimeZone = settings.ReportingTimeZone
	title, html, err := s.Reports.Preview(ctx, o)
	if err != nil {
		return nil, problemOf(err)
	}
	return &reportPreviewOutput{Body: ReportPreview{Title: title, HTML: string(html)}}, nil
}

func (s *server) listReports(ctx context.Context, _ *struct{}) (*reportListOutput, error) {
	list, err := s.Reports.List(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	out := &reportListOutput{Body: ReportList{Reports: make([]Report, len(list))}}
	for i, r := range list {
		out.Body.Reports[i] = reportOf(r)
	}
	return out, nil
}

func (s *server) downloadReport(ctx context.Context, in *reportPath) (*huma.StreamResponse, error) {
	f, err := s.Reports.Download(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", f.MediaType)
		hctx.SetHeader("Content-Disposition", attachment(f.Name))
		// The file comes from the API origin, so a browser that shows it must not run anything in that origin.
		hctx.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
		hctx.SetHeader("X-Content-Type-Options", "nosniff")
		_, _ = hctx.BodyWriter().Write(f.Body)
	}}, nil
}

func (s *server) deleteReport(ctx context.Context, in *reportPath) (*struct{}, error) {
	if err := s.Reports.Delete(ctx, in.ID); err != nil {
		return nil, problemOf(err)
	}
	return &struct{}{}, nil
}

func (s *server) restoreReport(ctx context.Context, in *reportPath) (*reportOutput, error) {
	r, err := s.Reports.Restore(ctx, in.ID)
	if err != nil {
		return nil, problemOf(err)
	}
	return &reportOutput{Body: reportOf(r)}, nil
}
