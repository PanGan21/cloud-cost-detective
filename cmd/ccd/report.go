package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
)

// reportResult is the --json output of ccd report.
type reportResult struct {
	Report api.Report `json:"report"`
	Path   string     `json:"path"`
}

func newReportCommand() *cobra.Command {
	var period, compare, status, format, out string
	var redact, withAI, yes bool
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Export a report of the spend and the findings",
		Long: "Export a report and store its snapshot in the workspace. The defaults are the same as in the Reports screen.\n" +
			"The default file is report-<period>.<format> in the current folder, for example report-2026-09.html.\n" +
			"With --redact, -ids-hidden comes before the extension, for example report-2026-09-ids-hidden.html.\n" +
			"The command never replaces a file: if the file exists, it stops with an error and exports nothing.\n" +
			"A period with no cost data stops with exit code 2 and exports nothing.\n" +
			"With --ai, the report has one AI paragraph for each currency. A hosted endpoint needs consent: a terminal asks \"Send? [y/N]\", and --yes gives it.\n" +
			"If the AI assistant is not ready or the AI provider fails, the command stops with exit code 4 and exports nothing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := domain.ReportFormat(format)
			if !f.Valid() {
				return fmt.Errorf("--format must be html, md, csv, or json, not %q", format)
			}
			if withAI && f == domain.ReportCSV {
				return errors.New("--ai needs --format html, md, or json, because a CSV report has one row for each finding and no AI explanations")
			}
			statuses, err := parseStatuses(status)
			if err != nil {
				return err
			}
			return withClient(cmd, func(c *client) error {
				req := api.ReportRequest{Statuses: statuses, Format: f, Redact: redact, AI: withAI, AcceptProvider: yes}
				if err := reportPeriods(cmd, c, period, compare, &req); err != nil {
					return err
				}
				return exportReport(cmd, c, req, out)
			})
		},
	}
	cmd.Flags().StringVar(&period, "period", "", "the period of the report: "+periodHelp+". The default is the last full month")
	cmd.Flags().StringVar(&compare, "compare", "", "the period to compare with, in the same form. The default is the same number of whole months just before the period, or else the same number of days")
	defaults := make([]string, 0, 3)
	for _, st := range reports.DefaultStatuses() {
		defaults = append(defaults, string(st))
	}
	cmd.Flags().StringVar(&status, "status", strings.Join(defaults, ","), "the review statuses of the findings in the report, separated by commas")
	cmd.Flags().StringVar(&format, "format", string(domain.ReportHTML), "the file format: html, md, csv, or json")
	cmd.Flags().StringVar(&out, "out", "", "the file to write. The default is report-<period>.<format> in the current folder, or report-<period>-ids-hidden.<format> with --redact")
	cmd.Flags().BoolVar(&withAI, "ai", false, "include AI explanations: one paragraph for each currency, made by the AI assistant at export")
	cmd.Flags().BoolVar(&yes, "yes", false, "with --ai, accept to send the evidence of the report to a hosted endpoint")
	cmd.Flags().BoolVar(&redact, "redact", false, "replace account IDs, resource IDs, and resource names with stand-in names, such as account-1. The file name gets -ids-hidden before the extension")
	return cmd
}

func parseStatuses(s string) ([]domain.ReviewStatus, error) {
	var out []domain.ReviewStatus
	for part := range strings.SplitSeq(s, ",") {
		st := domain.ReviewStatus(strings.TrimSpace(part))
		if !st.Valid() {
			return nil, fmt.Errorf("--status must list open, acknowledged, dismissed, or resolved, not %q", part)
		}
		out = append(out, st)
	}
	return out, nil
}

// reportPeriods reads --period and --compare. Relative periods end at the reference date of the
// workspace. It always sets the period, so that the file name is known before the server stores the report.
func reportPeriods(cmd *cobra.Command, c *client, period, compare string, req *api.ReportRequest) error {
	ref, err := referenceDate(cmd, c)
	if err != nil {
		return err
	}
	p := reports.LastFullMonth(ref)
	if period != "" {
		if p, err = parsePeriod(period, ref); err != nil {
			return err
		}
	}
	req.Period = &p
	if compare != "" {
		cp, err := parsePeriod(compare, ref)
		if err != nil {
			return err
		}
		if err := reports.CheckPeriods(p, cp); err != nil {
			if e, ok := domain.AsError(err); ok {
				return fmt.Errorf("--compare: %s %s", e.Detail, e.Fix)
			}
			return err
		}
		req.ComparePeriod = &cp
	}
	return nil
}

// exportReport makes the report, downloads its file, and writes the file. It
// makes the new, empty file first, so that a file that exists or that it
// cannot write stores no report. If the export fails, it removes the empty file.
func exportReport(cmd *cobra.Command, c *client, req api.ReportRequest, out string) error {
	name := out
	if name == "" {
		name = reports.FileName(*req.Period, req.Format, req.Redact)
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s already exists. Delete it, or give another file with --out", name)
	}
	if err != nil {
		return fmt.Errorf("the file %s cannot be written: %w. Give a file in a folder that exists and that you can write to", name, err)
	}
	created, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("check the file %s: %w", name, err)
	}
	// discard removes the file of this run only, also when another process put a file at the same path since.
	discard := func(err error) error {
		_ = f.Close()
		if now, statErr := os.Stat(name); statErr == nil && os.SameFile(created, now) {
			_ = os.Remove(name)
		}
		return err
	}
	// Ctrl+C cancels the requests, so that discard runs and leaves no empty file.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	var r api.Report
	err = c.do(ctx, http.MethodPost, "/reports", req, &r)
	if isConsentRequired(err) {
		if err := confirm(cmd, []string{"The AI explanations send the evidence of each currency of the report to the AI provider."}); err != nil {
			return discard(err)
		}
		req.AcceptProvider = true
		err = c.do(ctx, http.MethodPost, "/reports", req, &r)
	}
	if err != nil {
		return discard(aiExit(ctx, c, err))
	}
	body, err := c.download(ctx, "/reports/"+r.ID+"/download")
	if err != nil {
		return discard(err)
	}
	if _, err := f.Write(body); err != nil {
		return discard(fmt.Errorf("the report is stored, but the file %s cannot be written: %w. Download it again from the Reports screen", name, err))
	}
	if err := f.Close(); err != nil {
		return discard(fmt.Errorf("the report is stored, but the file %s cannot be written: %w. Download it again from the Reports screen", name, err))
	}
	if flagJSON(cmd) {
		return printJSON(cmd, reportResult{Report: r, Path: name})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Exported %s\n", name)
	return nil
}
