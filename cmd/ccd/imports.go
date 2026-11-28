package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func newSampleCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "sample",
		Short: "Import the synthetic sample data, or the parts of it that the workspace does not have",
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
				fmt.Fprintln(cmd.OutOrStdout(), job.Summary, "Run \"ccd summary\" to see them.")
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
	// The import stays, so that the next run with --kind continues it and leaves no cancelled attempt.
	if o.kind == "" && o.mapping == "" && imp.SuggestedKind != "" {
		return dataError(fmt.Errorf("The file has no cost or date columns, but it has the columns of a %s file. Run the command again with --kind %s", imp.SuggestedKind, imp.SuggestedKind))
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
	billing := true
	if detail.Kind != domain.KindBilling && detail.UnlinkedAliases > 0 {
		if billing, err = hasBilling(cmd, c); err != nil {
			return err
		}
	}
	printImportResult(cmd, detail, billing)
	return nil
}

// hasBilling reports whether the workspace has a committed billing import. Without one, no resource can have a link.
func hasBilling(cmd *cobra.Command, c *client) (bool, error) {
	var list api.ImportList
	if err := c.do(cmd.Context(), http.MethodGet, "/imports", nil, &list); err != nil {
		return false, err
	}
	return slices.ContainsFunc(list.Imports, func(i api.ImportSummary) bool {
		return i.Kind == domain.KindBilling && i.State == domain.ImportCommitted
	}), nil
}

// noBillingText says why no resource has a link before the first billing import.
const noBillingText = "The workspace has no billing data yet. Import a billing file. The tool links the resources after the import."

func mapValidateCommit(cmd *cobra.Command, c *client, imp api.ImportDetail, o importOptions, choice domain.ConflictChoice) error {
	ctx := cmd.Context()
	if k := domain.ImportKind(o.kind); k != "" && k != imp.Kind {
		// The request needs a mapping, but the server ignores it when the kind changes. The answer goes into a new
		// value, because JSON decoding into the old one keeps the fields that the new proposal omits, such as its kind.
		change := api.SetMappingRequest{Kind: k, Mapping: *imp.Mapping}
		var changed api.ImportDetail
		if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/mapping", change, &changed); err != nil {
			return err
		}
		imp = changed
		if o.mapping == "" && imp.SuggestedKind != "" {
			return dataError(fmt.Errorf("The file has no cost or date columns, but it has the columns of a %s file. Run the command again with --kind %s",
				imp.SuggestedKind, imp.SuggestedKind))
		}
	}
	req, err := chooseMapping(cmd, c, imp, o)
	if err != nil {
		return err
	}
	if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/mapping", req, nil); err != nil {
		return mappingError(err)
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
	valid := detail.RowsNew + detail.RowsDuplicate + detail.RowsConflict
	if valid == 0 {
		return dataError(fmt.Errorf("The file has no valid rows: %s errors. Run \"ccd imports show %s\" to see the problems, then try again",
			rowsVerb(detail.RowsRejected, detail.Kind, "has", "have"), imp.ID))
	}
	// Most rows with errors show a mapping that does not fit the file, so the import does not commit the rest (section 5.1.6).
	if detail.RowsRejected > valid {
		return dataError(fmt.Errorf("%s of %s have errors, so the tool imported nothing. Run \"ccd imports show %s\" to see the problems, then correct the file or the mapping and try again",
			digits(detail.RowsRejected), countOf(valid+detail.RowsRejected, rowWord(detail.Kind)), imp.ID))
	}
	if choice == "" {
		if err := choiceNeeded(detail); err != nil {
			return err
		}
	}
	if err := c.do(ctx, http.MethodPost, "/imports/"+imp.ID+"/commit", api.CommitRequest{ConflictChoice: choice}, &accepted); err != nil {
		return err
	}
	if _, err := c.wait(cmd, accepted.Job); err != nil {
		return err
	}
	return waitAnalysis(cmd, c)
}

// choiceNeeded returns the error of an import that needs --on-conflict: it has changed rows, or a month of a billing
// connection (section 5.1.7).
func choiceNeeded(d api.ImportDetail) error {
	var reasons []string
	if d.RowsConflict > 0 {
		reasons = append(reasons, rowsVerb(d.RowsConflict, domain.KindBilling, "changed", "changed")+" since an earlier import.")
	}
	for _, p := range d.Partitions {
		if p.ConnectionKind == storage.HolderBillingConnection {
			reasons = append(reasons, fmt.Sprintf("%s of account %s comes from the connection %s.", monthName(p.BillingPeriodStart),
				p.BillingAccountID, p.ConnectionName))
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	return dataError(fmt.Errorf("%s Run the command again with --on-conflict replace, skip, or cancel", strings.Join(reasons, " ")))
}

// totalsLines are the lines of the quick-start months that the import replaces, for example "September 2026 replaces
// the totals of the quick start AWS cost totals." (section 5.12.11, "Partitions", rule 2).
func totalsLines(d api.ImportDetail) []string {
	var lines []string
	for _, p := range d.Partitions {
		line := fmt.Sprintf("%s replaces the totals of the quick start %s.", monthName(p.BillingPeriodStart), p.ConnectionName)
		if p.ConnectionKind == storage.HolderQuickStart && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return lines
}

func monthName(d domain.Date) string { return d.Time().Format("January 2006") }

// mappingError gives a mapping that cannot read the file the fix of the CLI. The API tells a client to send a new mapping.
func mappingError(err error) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Status == http.StatusUnprocessableEntity {
		e.problem.Fix = mappingFix
	}
	return err
}

const mappingFix = "Run the command again with the right --kind, or with --mapping and a profile that fits the file."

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
	// A file that the mapping cannot read fails first, so that the user does not add --provider and --account for nothing.
	if err := req.Mapping.Validate(); err != nil {
		return req, dataError(fmt.Errorf("The mapping cannot read this file: %v. %s", err, strings.TrimSuffix(mappingFix, ".")))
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

func printImportResult(cmd *cobra.Command, d api.ImportDetail, billing bool) {
	out := cmd.OutOrStdout()
	switch d.State {
	case domain.ImportCancelled:
		fmt.Fprintln(out, "Cancelled. The tool wrote nothing.")
		return
	case domain.ImportCommitted:
		if d.Kind != domain.KindBilling {
			printObservationResult(cmd, d, billing)
			return
		}
		if d.ConflictChoice == api.StoredConflictChoice(domain.ConflictSkip) {
			printSkipResult(out, d)
		} else {
			fmt.Fprintf(out, "Imported %s: %s, %s already in the workspace, %s changed, %s rejected.\n",
				d.SourceName, countOf(d.RowsNew, "new row"), digits(d.RowsDuplicate), digits(d.RowsConflict), digits(d.RowsRejected))
		}
		for _, line := range totalsLines(d) {
			fmt.Fprintln(out, line)
		}
		switch {
		case d.SupersededRecords == 1:
			fmt.Fprintln(out, "It replaced 1 earlier record. If you delete this import, the tool restores it.")
		case d.SupersededRecords > 1:
			fmt.Fprintf(out, "It replaced %s earlier records. If you delete this import, the tool restores them.\n", digits(d.SupersededRecords))
		}
		return
	}
	fmt.Fprintf(out, "Import %s is %s.\n", d.ID, d.State)
}

// printSkipResult prints what an import with the choice skip wrote, and the months of billing connections that it
// left unchanged (section 5.1.7).
func printSkipResult(out io.Writer, d api.ImportDetail) {
	fmt.Fprintf(out, "Imported %s: %s, %s skipped, %s rejected.\n",
		d.SourceName, countOf(d.RecordCount, "row"), digits(d.RowsSkipped), digits(d.RowsRejected))
	for _, p := range d.Partitions {
		if p.ConnectionKind == storage.HolderBillingConnection && !p.Replaced {
			fmt.Fprintf(out, "The tool kept the data of the connection %s for %s of account %s.\n",
				p.ConnectionName, monthName(p.BillingPeriodStart), p.BillingAccountID)
		}
	}
}

// printObservationResult prints the result of a metrics or an inventory import (section 13.5.2, step 4).
func printObservationResult(cmd *cobra.Command, d api.ImportDetail, billing bool) {
	out := cmd.OutOrStdout()
	source, command := "metric", "ccd resources"
	if d.Kind == domain.KindInventory {
		source, command = "inventory", "ccd resources --source inventory"
	}
	fmt.Fprintf(out, "Imported %s: %s, %s already in the workspace, %s rejected.\n",
		d.SourceName, countOf(d.RowsNew, "new "+rowWord(d.Kind)), digits(d.RowsDuplicate), digits(d.RowsRejected))
	if d.UnlinkedAliases == 0 {
		return
	}
	fix := fmt.Sprintf("Run \"%s\" to match them.", command)
	if d.UnlinkedAliases == 1 {
		fix = fmt.Sprintf("Run \"%s\" to match it.", command)
	}
	if !billing {
		fix = noBillingText
	}
	if d.UnlinkedAliases == 1 {
		fmt.Fprintf(out, "1 %s resource has no link to the bill. Rules cannot use it. %s\n", source, fix)
		return
	}
	fmt.Fprintf(out, "%s %s resources have no link to the bill. Rules cannot use them. %s\n", digits(d.UnlinkedAliases), source, fix)
}

// rowWord is the word for one row of a kind: row, sample, or record.
func rowWord(kind domain.ImportKind) string {
	switch kind {
	case domain.KindMetrics:
		return "sample"
	case domain.KindInventory:
		return "record"
	}
	return "row"
}

// digits groups the digits of a count, for example 600,000.
func digits(n int64) string { return domain.Grouped(strconv.FormatInt(n, 10), "-") }

// countOf is a count with grouped digits and its word, for example "1 sample" or "600,000 samples".
func countOf(n int64, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return digits(n) + " " + word + "s"
}

// rowsVerb is a count of rows of a kind with the verb that agrees with it, for example "1 sample has".
func rowsVerb(n int64, kind domain.ImportKind, singular, plural string) string {
	if n == 1 {
		return "1 " + rowWord(kind) + " " + singular
	}
	return countOf(n, rowWord(kind)) + " " + plural
}

func newImportsCommand() *cobra.Command {
	var connection string
	run := func(cmd *cobra.Command, _ []string) error { return listImports(cmd, connection) }
	list := &cobra.Command{
		Use:   "list",
		Short: "List imports, newest first",
		Args:  cobra.NoArgs,
		RunE:  run,
	}
	cmd := &cobra.Command{
		Use:   "imports",
		Short: "List, show, or delete imports",
		Args:  cobra.NoArgs,
		RunE:  run,
	}
	for _, c := range []*cobra.Command{cmd, list} {
		c.Flags().StringVar(&connection, "connection", "", "list only the imports of this connection")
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

// listImports lists the imports, or with a connection name only the imports of that connection.
func listImports(cmd *cobra.Command, connection string) error {
	return withClient(cmd, func(c *client) error {
		path := "/imports"
		if connection != "" {
			conn, err := findConnection(cmd, c, connection)
			if err != nil {
				return err
			}
			path, connection = path+"?connection="+url.QueryEscape(conn.ID), conn.Name
		}
		var list api.ImportList
		if err := c.do(cmd.Context(), http.MethodGet, path, nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		switch {
		case len(list.Imports) == 0 && connection != "":
			fmt.Fprintf(cmd.OutOrStdout(), "The connection %s has no imports yet. Run \"ccd fetch %s\".\n", connection, shellArg(connection))
			return nil
		case len(list.Imports) == 0:
			fmt.Fprintln(cmd.OutOrStdout(), "No imports yet. Run \"ccd sample\" or \"ccd import PATH\".")
			return nil
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "ID\tFILE\tIMPORTED\tSTATE\tPERIOD\tRECORDS\tREJECTED")
		for _, i := range list.Imports {
			period := "-"
			if i.ChargePeriod != nil {
				period = i.ChargePeriod.From.String() + " to " + i.ChargePeriod.To.String()
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%d\t%d\n", i.ID, i.SourceName, localTime(i.CreatedAt, zone),
				listState(i), period, i.RecordCount, i.RowsRejected)
		}
		return t.Flush()
	})
}

// listState is the state of an import in the list. An import whose records later imports replaced in full is "replaced".
func listState(i api.ImportSummary) string {
	if i.Replaced {
		return "replaced"
	}
	return string(i.State)
}

func showImport(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		var d api.ImportDetail
		if err := c.do(cmd.Context(), http.MethodGet, "/imports/"+args[0], nil, &d); err != nil {
			return missingID(err, "ccd imports")
		}
		if flagJSON(cmd) {
			return printJSON(cmd, d)
		}
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Import %s: %s\nFile type: %s\nState: %s\n", d.ID, d.SourceName, d.Kind, stateText(d))
		if d.ConnectionID != "" {
			zone, err := reportingZone(cmd.Context(), c)
			if err != nil {
				return err
			}
			for _, line := range originLines(d, zone) {
				fmt.Fprintln(out, line)
			}
		}
		fmt.Fprintf(out, "Fingerprint: %s\nTime zone: %s\n", d.Fingerprint, d.SourceTimeZone)
		if d.MappingProfileID != "" {
			name, err := profileName(cmd, c, d.MappingProfileID)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Mapping profile: %s\n", name)
		}
		word := rowWord(d.Kind)
		if d.Kind == domain.KindBilling {
			fmt.Fprintf(out, "Rows: %s new, %s already in the workspace, %s changed, %s rejected\n",
				digits(d.RowsNew), digits(d.RowsDuplicate), digits(d.RowsConflict), digits(d.RowsRejected))
			fmt.Fprintf(out, "Records: %s active, %s earlier records replaced\n", digits(d.RecordCount), digits(d.SupersededRecords))
		} else {
			fmt.Fprintf(out, "%ss: %s new, %s already in the workspace, %s rejected\n",
				strings.ToUpper(word[:1])+word[1:], digits(d.RowsNew), digits(d.RowsDuplicate), digits(d.RowsRejected))
			fmt.Fprintf(out, "Active %ss: %s\n", word, digits(d.RecordCount))
		}
		for _, t := range d.Totals {
			fmt.Fprintf(out, "Effective cost (%s): %s\n", t.CostKind, money(t.Amount))
		}
		if len(d.MetricCounts) > 0 {
			fmt.Fprintln(out, "Samples for each metric:")
			t := newTable(out)
			for _, m := range d.MetricCounts {
				fmt.Fprintf(t, "  %s\t%s\n", m.MetricName, digits(m.Samples))
			}
			if err := t.Flush(); err != nil {
				return err
			}
		}
		if d.Kind != domain.KindBilling && d.State == domain.ImportCommitted {
			fmt.Fprintf(out, "Resources with no link: %s\n", digits(d.UnlinkedAliases))
		}
		for _, line := range totalsLines(d) {
			fmt.Fprintln(out, line)
		}
		if d.Validation != nil && len(d.Validation.Problems) > 0 {
			fmt.Fprintln(out, "Problems:")
			// The fetch writes the files of the import, so a row number does not help the user. The rows name their month.
			month := ""
			if m, ok := importMonth(d); ok && d.ConnectionID != "" {
				month = monthName(m)
			}
			for _, p := range d.Validation.Problems {
				if note, ok := fileNote(d, p); ok {
					fmt.Fprintf(out, "  %s\n", note)
					continue
				}
				if err := printProblem(out, d.Kind, p, month); err != nil {
					return err
				}
			}
		}
		if len(d.Partitions) > 0 {
			fmt.Fprintln(out, "Partitions:")
		}
		for _, p := range d.Partitions {
			fmt.Fprintf(out, "  %s: %s new, %s already in the workspace, %s changed\n", partitionText(p),
				digits(p.RowsNew), digits(p.RowsDuplicate), digits(p.RowsConflict))
		}
		return nil
	})
}

// profileName is the name of a mapping profile, or "a deleted profile".
func profileName(cmd *cobra.Command, c *client, id string) (string, error) {
	var list api.MappingProfileList
	if err := c.do(cmd.Context(), http.MethodGet, "/mappings", nil, &list); err != nil {
		return "", err
	}
	for _, p := range list.Profiles {
		if p.ID == id {
			return p.Name, nil
		}
	}
	return "a deleted profile", nil
}

// fileNote is a problem that is true for the whole file, as one note with no rows, the same as in the import flow
// (section 13.5.2): a charge category that the mapping does not have, or an optional field that is empty in each row.
func fileNote(d api.ImportDetail, p api.ValidationProblem) (string, bool) {
	switch {
	case p.Code == domain.ProblemChargeCategoryInferred && d.Mapping != nil &&
		!slices.ContainsFunc(d.Mapping.Fields, func(f domain.FieldMapping) bool { return f.Field == domain.FieldChargeCategory }):
		return p.Message, true
	case p.Code == domain.ProblemOptionalFieldEmpty && p.RowCount == d.RowsNew+d.RowsDuplicate+d.RowsConflict+d.RowsRejected:
		return strings.TrimSuffix(p.Message, ".") + " in this file.", true
	}
	return "", false
}

// userDeleteNote is the note of the event of a deletion by the user (storage.DeleteImport).
const userDeleteNote = "user deleted the import"

// stateText is the state of an import. A deleted import also says why, for example "deleted. Replaced by a later fetch.".
func stateText(d api.ImportDetail) string {
	if d.State != domain.ImportDeleted {
		return string(d.State)
	}
	for _, e := range slices.Backward(d.Events) {
		switch {
		case e.ToState != domain.ImportDeleted:
			continue
		case e.Note == userDeleteNote || e.Note == "":
			return "deleted. You deleted it."
		}
		return "deleted. " + strings.TrimSuffix(e.Note, ".") + "."
	}
	return string(d.State)
}

// originLines name the connection, the fetch time, and the month of an import of a fetch.
func originLines(d api.ImportDetail, zone *time.Location) []string {
	name := d.ConnectionName
	if name == "" {
		name = "a deleted connection"
	}
	lines := []string{"Connection: " + name}
	if d.FetchStartedAt != nil {
		lines = append(lines, "Fetch: "+localTime(*d.FetchStartedAt, zone))
	}
	if m, ok := importMonth(d); ok {
		lines = append(lines, "Month: "+monthName(m))
	}
	return lines
}

// importMonth is the billing month of an import whose partitions all have the same month.
func importMonth(d api.ImportDetail) (domain.Date, bool) {
	if len(d.Partitions) == 0 {
		return domain.Date{}, false
	}
	m := d.Partitions[0].BillingPeriodStart
	for _, p := range d.Partitions[1:] {
		if p.BillingPeriodStart != m {
			return domain.Date{}, false
		}
	}
	return m, true
}

// partitionText names a source partition in words, for example "AWS, account 111122223333, September 2026, replaced".
func partitionText(p api.SourcePartition) string {
	text := fmt.Sprintf("%s, account %s, %s", p.Provider, p.BillingAccountID, monthName(p.BillingPeriodStart))
	if p.Replaced {
		text += ", replaced"
	}
	return text
}

// fullLines are the problems whose message already counts the rows, so the line is the message.
var fullLines = []domain.ProblemCode{
	domain.ProblemMetricNameUnknown, domain.ProblemResourceTypeUnknown, domain.ProblemSamplesSparse, domain.ProblemDiffersFromWorkspace,
	domain.ProblemAliasUnlinked, domain.ProblemOutsideBillingDates, domain.ProblemFileNoRows, domain.ProblemNullAsEmpty,
}

// maxShownExamples is the number of example rows of each problem that "ccd imports show" prints.
const maxShownExamples = 5

// problemText is one problem as full sentences, for example
// "2 samples have an error. The value is too large. The import skips them."
func problemText(kind domain.ImportKind, p api.ValidationProblem) string {
	if slices.Contains(fullLines, p.Code) {
		return p.Message
	}
	switch p.Level {
	case domain.LevelError:
		them := "them"
		if p.RowCount == 1 {
			them = "it"
		}
		return fmt.Sprintf("%s an error. %s The import skips %s.", rowsVerb(p.RowCount, kind, "has", "have"), p.Message, them)
	case domain.LevelWarning:
		return fmt.Sprintf("%s a warning. %s", rowsVerb(p.RowCount, kind, "has", "have"), p.Message)
	}
	return fmt.Sprintf("%s a note. %s", rowsVerb(p.RowCount, kind, "has", "have"), p.Message)
}

// printProblem prints one problem and its first example rows, with the columns of the kind (section 13.5.9). With a
// month, each row says "a row of September 2026" in place of its file and row number.
func printProblem(out io.Writer, kind domain.ImportKind, p api.ValidationProblem, month string) error {
	fmt.Fprintf(out, "  %s\n", problemText(kind, p))
	if len(p.Examples) == 0 {
		return nil
	}
	shown := p.Examples[:min(len(p.Examples), maxShownExamples)]
	folder := month == "" && slices.ContainsFunc(shown, func(e api.ProblemExample) bool { return e.SourceFile != "" })
	columns := exampleColumns[kind]
	extra := !slices.Contains(columns.fields, p.Field) && slices.ContainsFunc(shown, func(e api.ProblemExample) bool { return e.Value != "" })
	t := newTable(out)
	head := "    "
	if folder {
		head += "FILE\t"
	}
	head += "ROW\t" + strings.Join(columns.names, "\t")
	if extra {
		head += "\tVALUE"
	}
	fmt.Fprintln(t, head)
	for _, e := range shown {
		line := "    "
		if folder {
			line += e.SourceFile + "\t"
		}
		if month != "" {
			line += "a row of " + month
		} else {
			line += digits(e.SourceRow)
		}
		for _, v := range columns.values(e) {
			if v == "" {
				v = "-"
			}
			line += "\t" + v
		}
		if extra {
			line += "\t" + e.Value
		}
		fmt.Fprintln(t, line)
	}
	if err := t.Flush(); err != nil {
		return err
	}
	if more := p.RowCount - int64(len(shown)); more > 0 {
		fmt.Fprintf(out, "    And %s more.\n", countOf(more, "row"))
	}
	return nil
}

// exampleColumn lists the columns of the example rows of a kind and the fields that they show.
type exampleColumn struct {
	names  []string
	fields []domain.BillingField
	values func(api.ProblemExample) []string
}

var exampleColumns = map[domain.ImportKind]exampleColumn{
	domain.KindBilling: {
		names:  []string{"CHARGE DATE", "SERVICE", "COST"},
		fields: []domain.BillingField{domain.FieldChargePeriodStart, domain.FieldServiceName, domain.FieldBilledCost},
		values: func(e api.ProblemExample) []string { return []string{e.ChargeDate, e.Service, e.Cost} },
	},
	domain.KindMetrics: {
		names: []string{"RESOURCE", "TIME", "METRIC", "VALUE", "UNIT"},
		fields: []domain.BillingField{domain.FieldResourceID, domain.FieldTimestamp, domain.FieldMetricName, domain.FieldValue,
			domain.FieldUnit},
		values: func(e api.ProblemExample) []string {
			return []string{e.Resource, e.Time, e.Metric, e.MetricValue, e.Unit}
		},
	},
	domain.KindInventory: {
		names:  []string{"RESOURCE", "TYPE", "STATE", "OBSERVED AT"},
		fields: []domain.BillingField{domain.FieldResourceID, domain.FieldResourceType, domain.FieldState, domain.FieldObservedAt},
		values: func(e api.ProblemExample) []string {
			return []string{e.Resource, e.ResourceType, e.State, e.ObservedAt}
		},
	},
}

func deleteImport(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		var detail api.ImportDetail
		if err := c.do(cmd.Context(), http.MethodGet, "/imports/"+args[0], nil, &detail); err != nil {
			return missingID(err, "ccd imports")
		}
		var accepted api.JobAccepted
		if err := c.do(cmd.Context(), http.MethodDelete, "/imports/"+args[0], nil, &accepted); err != nil {
			return missingID(err, "ccd imports")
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
		out := cmd.OutOrStdout()
		if detail.SupersededRecords == 0 {
			fmt.Fprintf(out, "Deleted import %s.\n", args[0])
		} else {
			fmt.Fprintf(out, "Deleted import %s. Records that it replaced are active again.\n", args[0])
		}
		// The server names the months that the deletion left with no records, also for a file of the user.
		if job.Summary != "" {
			fmt.Fprintln(out, job.Summary)
			return nil
		}
		if detail.ConnectionID == "" {
			return nil
		}
		var list api.ConnectionList
		if err := c.do(cmd.Context(), http.MethodGet, "/connections", nil, &list); err != nil {
			return err
		}
		i := slices.IndexFunc(list.Connections, func(conn api.Connection) bool { return conn.ID == detail.ConnectionID })
		if i >= 0 {
			fmt.Fprintln(out, nextFetchNote(detail, connectorGroup(list.Connections[i].Connector)))
		}
		return nil
	})
}

// nextFetchNote says what the next fetch reads after the deletion of an import of a connection that left records in
// the month, the same as the dialog of the Data screen (section 13.5.9).
func nextFetchNote(d api.ImportDetail, group connectors.Group) string {
	m, ok := importMonth(d)
	switch {
	case group == connectors.GroupUsage || !ok:
		return "The next fetch does not read these days again."
	case group == connectors.GroupQuickStart:
		return fmt.Sprintf("The next fetch reads %s again only when it is the current month or the month before it.", monthName(m))
	}
	return fmt.Sprintf("The next fetch reads %s again only when the export of that month changes.", monthName(m))
}
