package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
)

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "ccd",
		Short:         "See where your cloud money goes",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().String("workspace", "", "use the workspace in this folder instead of the current workspace")
	root.PersistentFlags().Bool("json", false, "write the result as JSON")
	root.AddCommand(
		newOpenAPICommand(), newStartCommand(), newSampleCommand(), newImportCommand(), newImportsCommand(),
		newMappingsCommand(), newSummaryCommand(), newCompareCommand(), newAnalyzeCommand(), newFindingsCommand(),
		newReviewCommand(), newRulesCommand(), newSettingsCommand(), newReportCommand(), newJobsCommand(), newWorkspaceCommand(),
		newAskCommand(), newAICommand(), newResourcesCommand(), newPricesCommand(), newConnectionsCommand(), newFetchCommand(),
		newPluginsCommand(),
	)
	markCommandErrors(root)
	return root
}

func flagWorkspace(cmd *cobra.Command) string {
	v, _ := cmd.Flags().GetString("workspace")
	return v
}

func flagJSON(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")
	return v
}

func newOpenAPICommand() *cobra.Command {
	return &cobra.Command{
		Use:    "openapi",
		Short:  "Print the OpenAPI 3.1 document of the API as JSON",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return writeOpenAPI(cmd.OutOrStdout())
		},
	}
}

func writeOpenAPI(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(api.OpenAPI()); err != nil {
		return fmt.Errorf("write the OpenAPI document: %w", err)
	}
	return nil
}

// withClient runs fn with a client for the workspace and closes it after.
func withClient(cmd *cobra.Command, fn func(c *client) error) (err error) {
	c, err := connect(cmd)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := c.close(); err == nil {
			err = closeErr
		}
	}()
	return fn(c)
}

func printJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
