package main

import (
	"fmt"
	"net/http"
	"os"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
)

func newMappingsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mappings",
		Short: "List, export, or import mapping profiles",
		Args:  cobra.NoArgs,
		RunE:  listMappings,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the mapping profiles",
		Args:  cobra.NoArgs,
		RunE:  listMappings,
	}, &cobra.Command{
		Use:   "export ID FILE",
		Short: "Write a mapping profile to a YAML file",
		Args:  cobra.ExactArgs(2),
		RunE:  exportMapping,
	}, &cobra.Command{
		Use:   "import FILE",
		Short: "Save a mapping profile from a YAML file",
		Args:  cobra.ExactArgs(1),
		RunE:  importMapping,
	})
	return cmd
}

func listMappings(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var list api.MappingProfileList
		if err := c.do(cmd.Context(), http.MethodGet, "/mappings", nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintln(t, "ID\tNAME\tVERSION\tBUILT IN\tTIME ZONE")
		for _, p := range list.Profiles {
			fmt.Fprintf(t, "%s\t%s\t%d\t%t\t%s\n", p.ID, p.Name, p.Version, p.BuiltIn, p.Mapping.SourceTimeZone)
		}
		return t.Flush()
	})
}

func exportMapping(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		p, err := findProfile(cmd, c, args[0])
		if err != nil {
			return err
		}
		data, err := c.download(cmd.Context(), "/mappings/"+p.ID+"/export")
		if err != nil {
			return err
		}
		if err := os.WriteFile(args[1], data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", args[1], err)
		}
		if flagJSON(cmd) {
			return printJSON(cmd, p)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Wrote mapping profile %q to %s.\n", p.Name, args[1])
		return nil
	})
}

func importMapping(cmd *cobra.Command, args []string) error {
	data, err := os.ReadFile(args[0])
	if err != nil {
		return dataError(fmt.Errorf("read %s: %w", args[0], err))
	}
	return withClient(cmd, func(c *client) error {
		var p api.MappingProfile
		if err := c.do(cmd.Context(), http.MethodPost, "/mappings/import", api.MappingProfileImportRequest{Definition: string(data)}, &p); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, p)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Saved mapping profile %q with ID %s.\n", p.Name, p.ID)
		return nil
	})
}
