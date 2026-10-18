package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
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
	var redact bool
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Export a report of the spend and the findings",
		Long: "Export a report and store its snapshot in the workspace. The defaults are the same as in the Reports screen.\n" +
			"The command never replaces a file: if the file exists, it stops with an error and exports nothing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := domain.ReportFormat(format)
			if !f.Valid() {
				return fmt.Errorf("--format must be html, md, csv, or json, not %q", format)
			}
			statuses, err := parseStatuses(status)
			if err != nil {
				return err
			}
			return withClient(cmd, func(c *client) error {
				req := api.ReportRequest{Statuses: statuses, Format: f, Redact: redact}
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
	cmd.Flags().StringVar(&out, "out", "", "the file to write. The default is report-<period>.<format> in the current folder")
	cmd.Flags().BoolVar(&redact, "redact", false, "replace account IDs, resource IDs, and resource names with pseudonyms")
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
// workspace. The period is always set, so that the file name is known before the report is stored.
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
		req.ComparePeriod = &cp
	}
	return nil
}

// exportReport makes the report, downloads its file, and writes the file. It
// checks the file first, so that a file that exists stores no report.
func exportReport(cmd *cobra.Command, c *client, req api.ReportRequest, out string) error {
	name := out
	if name == "" {
		name = reports.FileName(*req.Period, req.Format, req.Redact)
	}
	if _, err := os.Lstat(name); err == nil {
		return fmt.Errorf("%s already exists. Delete it, or give another file with --out", name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check the file %s: %w", name, err)
	}
	var r api.Report
	if err := c.do(cmd.Context(), http.MethodPost, "/reports", req, &r); err != nil {
		return err
	}
	body, err := c.download(cmd.Context(), "/reports/"+r.ID+"/download")
	if err != nil {
		return err
	}
	if err := writeNew(name, body); err != nil {
		return fmt.Errorf("the report is stored, but %w. Download it again from the Reports screen", err)
	}
	if flagJSON(cmd) {
		return printJSON(cmd, reportResult{Report: r, Path: name})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Exported %s\n", name)
	return nil
}

// writeNew writes a new file. It fails if the file exists.
func writeNew(name string, body []byte) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("the file %s cannot be written: %w", name, err)
	}
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return fmt.Errorf("the file %s cannot be written: %w", name, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("the file %s cannot be written: %w", name, err)
	}
	return nil
}
