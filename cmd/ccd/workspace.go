package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

type workspaceEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Current bool   `json:"current"`
}

func newWorkspaceCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workspace",
		Short: "List, create, select, or delete workspaces",
		Args:  cobra.NoArgs,
		RunE:  listWorkspaces,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the workspaces",
		Args:  cobra.NoArgs,
		RunE:  listWorkspaces,
	}, &cobra.Command{
		Use:   "create NAME",
		Short: "Make a new, empty workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := storage.DefaultRoot()
			if err != nil {
				return err
			}
			dir, err := storage.CreateWorkspace(root, args[0])
			if err != nil {
				return err
			}
			return report(cmd, workspaceEntry{Name: args[0], Path: dir}, "Made workspace %s in %s. Run \"ccd workspace use %s\" to use it.\n", args[0], dir, args[0])
		},
	}, &cobra.Command{
		Use:   "use NAME",
		Short: "Use a workspace for the next commands",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := storage.DefaultRoot()
			if err != nil {
				return err
			}
			if err := storage.UseWorkspace(root, args[0]); err != nil {
				return err
			}
			return report(cmd, workspaceEntry{Name: args[0], Path: filepath.Join(root, args[0]), Current: true}, "Now using workspace %s.\n", args[0])
		},
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a workspace with its database and import archive",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := storage.DefaultRoot()
			if err != nil {
				return err
			}
			if err := storage.DeleteWorkspace(root, args[0]); err != nil {
				return lockError(err)
			}
			return report(cmd, workspaceEntry{Name: args[0], Path: filepath.Join(root, args[0])}, "Deleted workspace %s.\n", args[0])
		},
	})
	return cmd
}

func report(cmd *cobra.Command, v any, format string, args ...any) error {
	if flagJSON(cmd) {
		return printJSON(cmd, v)
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), format, args...)
	return err
}

func listWorkspaces(cmd *cobra.Command, _ []string) error {
	root, err := storage.DefaultRoot()
	if err != nil {
		return err
	}
	names, err := storage.ListWorkspaces(root)
	if err != nil {
		return err
	}
	current, err := storage.CurrentWorkspace(root)
	if err != nil {
		return err
	}
	entries := make([]workspaceEntry, len(names))
	for i, n := range names {
		entries[i] = workspaceEntry{Name: n, Path: filepath.Join(root, n), Current: n == current}
	}
	if flagJSON(cmd) {
		return printJSON(cmd, entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "No workspaces yet. The first command makes the workspace \"default\".")
		return nil
	}
	for _, e := range entries {
		mark := " "
		if e.Current {
			mark = "*"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s\t%s\n", mark, e.Name, e.Path)
	}
	return nil
}
