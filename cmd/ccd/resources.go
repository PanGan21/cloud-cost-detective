package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func newResourcesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "resources",
		Short: "Show and change the links of metrics and inventory resources to the bill",
		Args:  cobra.NoArgs,
		RunE:  listUnlinked,
	}
	cmd.PersistentFlags().String("source", string(domain.SourceMetrics), "the source of the resource names: metrics or inventory")
	cmd.AddCommand(&cobra.Command{
		Use:   "unlinked",
		Short: "List the resources with no link to the bill",
		Args:  cobra.NoArgs,
		RunE:  listUnlinked,
	}, &cobra.Command{
		Use:   "linked",
		Short: "List the resources with a link to the bill, with the method",
		Args:  cobra.NoArgs,
		RunE:  listLinked,
	}, &cobra.Command{
		Use:   "link ALIAS BILLING_ID",
		Short: "Link a resource name to a billing resource ID",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeLink(cmd, args[0], api.LinkManual, args[1], "Linked %s to %s.")
		},
	}, &cobra.Command{
		Use:   "unlink ALIAS",
		Short: "Store \"no link\" for a resource name, so that no method links it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeLink(cmd, args[0], api.LinkNoneManual, "", "%s has no link now.")
		},
	}, &cobra.Command{
		Use:   "reset ALIAS",
		Short: "Delete your decision for a resource name, so that the automatic methods apply again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeLink(cmd, args[0], api.LinkAutomatic, "", "The automatic methods link %s again.")
		},
	}, newPatternsCommand())
	return cmd
}

// flagSource returns the --source option.
func flagSource(cmd *cobra.Command) (domain.AliasSource, error) {
	v, _ := cmd.Flags().GetString("source")
	s := domain.AliasSource(v)
	if !s.Valid() {
		return "", fmt.Errorf("--source must be metrics or inventory, not %q", v)
	}
	return s, nil
}

func listUnlinked(cmd *cobra.Command, _ []string) error {
	source, err := flagSource(cmd)
	if err != nil {
		return err
	}
	return withClient(cmd, func(c *client) error {
		var list api.UnlinkedAliasList
		if err := c.do(cmd.Context(), http.MethodGet, "/resources/unlinked?source="+string(source), nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		if len(list.Aliases) == 0 {
			var links api.ResourceLinkList
			if err := c.do(cmd.Context(), http.MethodGet, "/resources/identity?source="+string(source), nil, &links); err != nil {
				return err
			}
			if len(links.Links) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No metrics or inventory yet. Import a file to match resources.")
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), "All resources have a link.")
			return nil
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "NAME\tSAMPLES\tLAST SEEN\tREASON\tCANDIDATES")
		for _, a := range list.Aliases {
			fmt.Fprintf(t, "%s\t%d\t%s\t%s\t%s\n", a.Alias, a.Samples, a.LastSample.Format("2006-01-02"), a.Reason, strings.Join(a.Candidates, ", "))
		}
		if err := t.Flush(); err != nil {
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Link a resource with \"ccd resources link NAME BILLING_ID\", or add a pattern with \"ccd resources patterns add\".")
		return nil
	})
}

// methodWords are the words of the UI for the match methods (section 13.5.9).
var methodWords = map[domain.MatchMethod]string{
	domain.MatchExact: "Same ID", domain.MatchSuffix: "End of ID", domain.MatchName: "Name",
	domain.MatchPattern: "Pattern", domain.MatchManual: "By you",
}

func listLinked(cmd *cobra.Command, _ []string) error {
	source, err := flagSource(cmd)
	if err != nil {
		return err
	}
	return withClient(cmd, func(c *client) error {
		var list api.ResourceLinkList
		if err := c.do(cmd.Context(), http.MethodGet, "/resources/identity?source="+string(source), nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		if len(list.Links) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No resource has a link yet. Import a metrics or inventory file, then match the resources.")
			return nil
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "NAME\tBILLING RESOURCE\tMETHOD")
		for _, l := range list.Links {
			fmt.Fprintf(t, "%s\t%s\t%s\n", l.Alias, l.BillingResourceID, methodWords[l.MatchMethod])
		}
		return t.Flush()
	})
}

func changeLink(cmd *cobra.Command, alias string, method api.LinkMethod, billingID, done string) error {
	source, err := flagSource(cmd)
	if err != nil {
		return err
	}
	return withClient(cmd, func(c *client) error {
		req := api.LinkChangeRequest{Changes: []api.LinkChange{{AliasSource: source, Alias: alias, Method: method, BillingResourceID: billingID}}}
		var res api.LinkChangeResult
		if err := c.do(cmd.Context(), http.MethodPut, "/resources/identity", req, &res); err != nil {
			// The API never repeats the values of the request, so the command names the resource itself.
			return fmt.Errorf("Cannot change the link of %s: %w", alias, invalidAsUsage(err))
		}
		if err := waitAnalysis(cmd, c); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, res)
		}
		if method == api.LinkManual {
			fmt.Fprintf(cmd.OutOrStdout(), done+"\n", alias, billingID)
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), done+"\n", alias)
		}
		return nil
	})
}

func newPatternsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "patterns",
		Short: "Show and change the patterns that change resource names into billing resource IDs",
		Args:  cobra.NoArgs,
		RunE:  listPatterns,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the patterns in the order that they apply",
		Args:  cobra.NoArgs,
		RunE:  listPatterns,
	}, &cobra.Command{
		Use:   "add FROM TO",
		Short: "Add a pattern, for example \"*:9100\" \"*\". Each text has exactly one *.",
		Args:  cobra.ExactArgs(2),
		RunE:  addPattern,
	}, &cobra.Command{
		Use:   "delete NUMBER",
		Short: "Delete the pattern with the number of \"ccd resources patterns list\"",
		Args:  cobra.ExactArgs(1),
		RunE:  deletePattern,
	})
	return cmd
}

func getPatterns(cmd *cobra.Command, c *client) ([]domain.IdentityPattern, error) {
	var list api.IdentityPatternList
	if err := c.do(cmd.Context(), http.MethodGet, "/resources/patterns", nil, &list); err != nil {
		return nil, err
	}
	return list.Patterns, nil
}

func listPatterns(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		patterns, err := getPatterns(cmd, c)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, api.IdentityPatternList{Patterns: patterns})
		}
		if len(patterns) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No patterns yet. Add one with \"ccd resources patterns add FROM TO\".")
			return nil
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "NUMBER\tSOURCE\tFROM\tTO")
		for i, p := range patterns {
			fmt.Fprintf(t, "%d\t%s\t%s\t%s\n", i+1, p.Source, p.From, p.To)
		}
		return t.Flush()
	})
}

func putPatterns(cmd *cobra.Command, c *client, patterns []domain.IdentityPattern) error {
	var res api.IdentityPatternResult
	if err := c.do(cmd.Context(), http.MethodPut, "/resources/patterns", api.IdentityPatternList{Patterns: patterns}, &res); err != nil {
		return invalidAsUsage(err)
	}
	return waitAnalysis(cmd, c)
}

func addPattern(cmd *cobra.Command, args []string) error {
	source, err := flagSource(cmd)
	if err != nil {
		return err
	}
	p := domain.IdentityPattern{Source: source, From: args[0], To: args[1]}
	return withClient(cmd, func(c *client) error {
		var preview api.PatternPreview
		if err := c.do(cmd.Context(), http.MethodPost, "/resources/patterns/preview", p, &preview); err != nil {
			return fmt.Errorf("Cannot add the pattern from %s to %s: %w", p.From, p.To, invalidAsUsage(err))
		}
		patterns, err := getPatterns(cmd, c)
		if err != nil {
			return err
		}
		if err := putPatterns(cmd, c, append(patterns, p)); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, preview)
		}
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Added the pattern from %s to %s. It links %s.\n", p.From, p.To, count(len(preview.Links), "resource"))
		for _, l := range preview.Links {
			fmt.Fprintf(out, "  %s -> %s\n", l.Alias, l.BillingResourceID)
		}
		return nil
	})
}

func deletePattern(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		patterns, err := getPatterns(cmd, c)
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 || n > len(patterns) {
			return fmt.Errorf("NUMBER must be a number from the list, 1 to %d, not %q", len(patterns), args[0])
		}
		deleted := patterns[n-1]
		if err := putPatterns(cmd, c, append(patterns[:n-1:n-1], patterns[n:]...)); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, deleted)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Deleted the pattern from %s to %s.\n", deleted.From, deleted.To)
		return nil
	})
}
