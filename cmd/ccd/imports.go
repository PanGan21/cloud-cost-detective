package main

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func newSampleCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "sample",
		Short: "Import the synthetic sample data",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withClient(cmd, func(c *client) error {
				var accepted api.JobAccepted
				if err := c.do(cmd.Context(), http.MethodPost, "/imports/sample", nil, &accepted); err != nil {
					return err
				}
				job, err := c.wait(cmd, accepted.Job)
				if err != nil {
					return err
				}
				if err := waitAnalysis(cmd, c); err != nil {
					return err
				}
				if flagJSON(cmd) {
					return printJSON(cmd, job)
				}
				fmt.Fprintln(cmd.OutOrStdout(), "Imported the sample data: 120 days of made-up costs. Run \"ccd summary\" to see them.")
				return nil
			})
		},
	}
}

type importOptions struct {
	kind              string
	mapping, timeZone string
	provider, account string
	onConflict        string
}

func newImportCommand() *cobra.Command {
	var o importOptions
	cmd := &cobra.Command{
		Use:   "import PATH",
		Short: "Import a billing, metrics, or inventory file, or a folder of files",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if k := domain.ImportKind(o.kind); k != "" && !k.Valid() {
				return fmt.Errorf("--kind must be billing, metrics, or inventory, not %q", o.kind)
			}
			choice := domain.ConflictChoice(o.onConflict)
			if choice != "" && !choice.Valid() {
				return fmt.Errorf("--on-conflict must be replace, skip, or cancel, not %q", o.onConflict)
			}
			if o.timeZone != "" {
				if err := domain.ValidateTimeZone(o.timeZone); err != nil {
					return err
				}
			}
			path, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			return withClient(cmd, func(c *client) error { return importPath(cmd, c, path, o, choice) })
		},
	}
	cmd.Flags().StringVar(&o.kind, "kind", "", "the file type: billing, metrics, or inventory. Without it, the tool finds the type from the header row")
	cmd.Flags().StringVar(&o.mapping, "mapping", "", "the name or ID of the mapping profile to use instead of the proposed mapping")
	cmd.Flags().StringVar(&o.timeZone, "time-zone", "", "the IANA time zone of the source, for example America/Los_Angeles")
	cmd.Flags().StringVar(&o.provider, "provider", "", "the cloud provider of all rows, for a file with no ProviderName column")
	cmd.Flags().StringVar(&o.account, "account", "", "the billing account of all rows, for a file with no BillingAccountId column")
	cmd.Flags().StringVar(&o.onConflict, "on-conflict", "", "what to do with rows that changed since an earlier import: replace, skip, or cancel")
	return cmd
}

// importPath runs the import flow of section 7.2 without questions: the
// options give the mapping and the conflict choice. If an import that this
// run created cannot finish, importPath cancels it, so that it can start again.
// It does not change an unfinished earlier import.
func importPath(cmd *cobra.Command, c *client, path string, o importOptions, choice domain.ConflictChoice) error {
	ctx := cmd.Context()
	var received api.ReceiveResult
	if err := c.do(ctx, http.MethodPost, "/imports/from-path", api.ImportFromPathRequest{Path: path}, &received); err != nil {
		return err
	}
	imp := received.Import
	if received.Outcome == api.ReceiveDuplicate {
		switch imp.State {
		case domain.ImportCommitted:
			if flagJSON(cmd) {
				return printJSON(cmd, received)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "This file is already imported (import %s of %s). Nothing new to add.\n",
				imp.ID, imp.CreatedAt.Format("2006-01-02"))
			return nil
		case domain.ImportReceived, domain.ImportMapped, domain.ImportValidated:
			// An earlier import of the file did not finish, so finish it now.
		default:
			return dataError(fmt.Errorf("Import %s of this file is in the %s state. Wait until the import ends, then run the command again", imp.ID, imp.State))
		}
	}
	err := mapValidateCommit(cmd, c, imp, o, choice)
	if err != nil {
		if received.Outcome != api.ReceiveNew {
			return err
		}
		if cancelErr := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/cancel", nil, nil); cancelErr != nil {
			var e *apiError
			if !errors.As(cancelErr, &e) || e.problem.Status != http.StatusConflict {
				err = errors.Join(err, cancelErr)
			}
		}
		return err
	}
	var detail api.ImportDetail
	if err := c.do(ctx, http.MethodGet, "/imports/"+imp.ID, nil, &detail); err != nil {
		return err
	}
	if flagJSON(cmd) {
		return printJSON(cmd, detail)
	}
	printImportResult(cmd, detail)
	return nil
}

func mapValidateCommit(cmd *cobra.Command, c *client, imp api.ImportDetail, o importOptions, choice domain.ConflictChoice) error {
	ctx := cmd.Context()
	if k := domain.ImportKind(o.kind); k != "" && k != imp.Kind {
		// The request needs a mapping, but the server ignores it when the kind changes.
		change := api.SetMappingRequest{Kind: k, Mapping: *imp.Mapping}
		if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/mapping", change, &imp); err != nil {
			return err
		}
	}
	req, err := chooseMapping(cmd, c, imp, o)
	if err != nil {
		return err
	}
	if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/mapping", req, nil); err != nil {
		return err
	}
	var accepted api.JobAccepted
	if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/validate", nil, &accepted); err != nil {
		return err
	}
	if _, err := c.wait(cmd, accepted.Job); err != nil {
		return err
	}
	var detail api.ImportDetail
	if err := c.do(ctx, http.MethodGet, "/imports/"+imp.ID, nil, &detail); err != nil {
		return err
	}
	if detail.RowsNew+detail.RowsDuplicate+detail.RowsConflict == 0 {
		return dataError(fmt.Errorf("The file has no valid rows: %d rows have errors. Run \"ccd imports show %s\" to see the problems, then try again", detail.RowsRejected, imp.ID))
	}
	if detail.RowsConflict > 0 && choice == "" {
		return dataError(fmt.Errorf("%d rows changed since an earlier import. Run the command again with --on-conflict replace, skip, or cancel", detail.RowsConflict))
	}
	if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/commit", api.CommitRequest{ConflictChoice: choice}, &accepted); err != nil {
		return err
	}
	if _, err := c.wait(cmd, accepted.Job); err != nil {
		return err
	}
	return waitAnalysis(cmd, c)
}

// chooseMapping returns the mapping of the --mapping profile, or the
// proposed mapping, with the values of the options.
func chooseMapping(cmd *cobra.Command, c *client, imp api.ImportDetail, o importOptions) (api.SetMappingRequest, error) {
	req := api.SetMappingRequest{MappingProfileID: imp.MappingProfileID}
	if imp.Mapping != nil {
		req.Mapping = *imp.Mapping
	}
	if o.mapping != "" {
		p, err := findProfile(cmd, c, o.mapping)
		if err != nil {
			return req, err
		}
		req.Mapping, req.MappingProfileID = p.Mapping, p.ID
	}
	if o.timeZone != "" {
		req.Mapping.SourceTimeZone = o.timeZone
	}
	if req.Mapping.ImportKind() != domain.KindBilling {
		return req, nil
	}
	for _, v := range []struct {
		field       domain.BillingField
		value, flag string
	}{{domain.FieldProviderName, o.provider, "--provider"}, {domain.FieldBillingAccountID, o.account, "--account"}} {
		if v.value != "" {
			req.Mapping.Fields = withConstant(req.Mapping.Fields, v.field, v.value)
		}
		if !slices.ContainsFunc(req.Mapping.Fields, func(f domain.FieldMapping) bool { return f.Field == v.field }) {
			return req, dataError(fmt.Errorf("The file has no %s column. Run the command again with %s", v.field, v.flag))
		}
	}
	return req, nil
}

// withConstant returns the field mappings with one value for all rows of the field.
func withConstant(fields []domain.FieldMapping, f domain.BillingField, value string) []domain.FieldMapping {
	out := slices.DeleteFunc(slices.Clone(fields), func(m domain.FieldMapping) bool { return m.Field == f })
	return append(out, domain.FieldMapping{Field: f, Constant: value})
}

func findProfile(cmd *cobra.Command, c *client, nameOrID string) (api.MappingProfile, error) {
	var list api.MappingProfileList
	if err := c.do(cmd.Context(), http.MethodGet, "/mappings", nil, &list); err != nil {
		return api.MappingProfile{}, err
	}
	for _, p := range list.Profiles {
		if p.ID == nameOrID || strings.EqualFold(p.Name, nameOrID) {
			return p, nil
		}
	}
	return api.MappingProfile{}, dataError(fmt.Errorf("No mapping profile has the name or ID %q. Run \"ccd mappings list\" to see them", nameOrID))
}

func printImportResult(cmd *cobra.Command, d api.ImportDetail) {
	out := cmd.OutOrStdout()
	switch d.State {
	case domain.ImportCancelled:
		fmt.Fprintln(out, "Cancelled. The tool wrote nothing.")
		return
	case domain.ImportCommitted:
		if d.Kind != domain.KindBilling {
			printObservationResult(cmd, d)
			return
		}
		fmt.Fprintf(out, "Imported %s: %d new rows, %d already in the workspace, %d changed, %d rejected.\n",
			d.SourceName, d.RowsNew, d.RowsDuplicate, d.RowsConflict, d.RowsRejected)
		if d.SupersededRecords > 0 {
			fmt.Fprintf(out, "It replaced %d earlier records. If you delete this import, the tool restores them.\n", d.SupersededRecords)
		}
		return
	}
	fmt.Fprintf(out, "Import %s is %s.\n", d.ID, d.State)
}

// printObservationResult prints the result of a metrics or an inventory import (section 13.5.2, step 4).
func printObservationResult(cmd *cobra.Command, d api.ImportDetail) {
	out := cmd.OutOrStdout()
	word, source, command := "sample", "metric", "ccd resources"
	if d.Kind == domain.KindInventory {
		word, source, command = "record", "inventory", "ccd resources --source inventory"
	}
	fmt.Fprintf(out, "Imported %s: %s, %d already in the workspace, %d rejected.\n",
		d.SourceName, count(int(d.RowsNew), "new "+word), d.RowsDuplicate, d.RowsRejected)
	switch {
	case d.UnlinkedAliases == 1:
		fmt.Fprintf(out, "1 %s resource has no link to the bill. Rules cannot use it. Run \"%s\" to match it.\n", source, command)
	case d.UnlinkedAliases > 1:
		fmt.Fprintf(out, "%d %s resources have no link to the bill. Rules cannot use them. Run \"%s\" to match them.\n",
			d.UnlinkedAliases, source, command)
	}
}

func newImportsCommand() *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: "List imports, newest first",
		Args:  cobra.NoArgs,
		RunE:  listImports,
	}
	cmd := &cobra.Command{
		Use:   "imports",
		Short: "List, show, or delete imports",
		Args:  cobra.NoArgs,
		RunE:  listImports,
	}
	cmd.AddCommand(list, &cobra.Command{
		Use:   "show ID",
		Short: "Show one import with its problems and partitions",
		Args:  cobra.ExactArgs(1),
		RunE:  showImport,
	}, &cobra.Command{
		Use:   "delete ID",
		Short: "Delete an import and restore the records that it replaced",
		Args:  cobra.ExactArgs(1),
		RunE:  deleteImport,
	})
	return cmd
}

func listImports(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var list api.ImportList
		if err := c.do(cmd.Context(), http.MethodGet, "/imports", nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		if len(list.Imports) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No imports yet. Run \"ccd sample\" or \"ccd import PATH\".")
			return nil
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "ID\tFILE\tIMPORTED\tSTATE\tPERIOD\tRECORDS\tREJECTED")
		for _, i := range list.Imports {
			period := "-"
			if i.ChargePeriod != nil {
				period = i.ChargePeriod.From.String() + " to " + i.ChargePeriod.To.String()
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%d\t%d\n", i.ID, i.SourceName, i.CreatedAt.Format("2006-01-02 15:04"),
				i.State, period, i.RecordCount, i.RowsRejected)
		}
		return t.Flush()
	})
}

func showImport(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		var d api.ImportDetail
		if err := c.do(cmd.Context(), http.MethodGet, "/imports/"+args[0], nil, &d); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, d)
		}
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Import %s: %s\nState: %s\nFingerprint: %s\nTime zone: %s\n", d.ID, d.SourceName, d.State, d.Fingerprint, d.SourceTimeZone)
		fmt.Fprintf(out, "Rows: %d new, %d already in the workspace, %d changed, %d rejected\n", d.RowsNew, d.RowsDuplicate, d.RowsConflict, d.RowsRejected)
		fmt.Fprintf(out, "Records: %d active, %d earlier records replaced\n", d.RecordCount, d.SupersededRecords)
		for _, t := range d.Totals {
			fmt.Fprintf(out, "Effective cost (%s): %s\n", t.CostKind, money(t.Amount))
		}
		if d.Validation != nil {
			for _, p := range d.Validation.Problems {
				fmt.Fprintf(out, "%s: %d rows. %s\n", p.Level, p.RowCount, p.Message)
			}
		}
		for _, p := range d.Partitions {
			fmt.Fprintf(out, "Partition %s %s %s: %d new, %d duplicate, %d changed, replaced: %t\n", p.Provider, p.BillingAccountID,
				p.BillingPeriodStart, p.RowsNew, p.RowsDuplicate, p.RowsConflict, p.Replaced)
		}
		return nil
	})
}

func deleteImport(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		var accepted api.JobAccepted
		if err := c.do(cmd.Context(), http.MethodDelete, "/imports/"+args[0], nil, &accepted); err != nil {
			return err
		}
		job, err := c.wait(cmd, accepted.Job)
		if err != nil {
			return err
		}
		if err := waitAnalysis(cmd, c); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, job)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Deleted import %s. Records that it replaced are active again.\n", args[0])
		return nil
	})
}
