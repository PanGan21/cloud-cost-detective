package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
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
			return report(cmd, workspaceEntry{Name: args[0], Path: filepath.Join(root, args[0]), Current: true}, "Changed the current workspace to %s.\n", args[0])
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
			dir := filepath.Join(root, args[0])
			// The connection IDs are in the database, so their keychain items go before the folder (section 5.9.2).
			// A computer with no keychain fails each keychain call, so a failure is only a warning.
			forget := func(connectionIDs []string, readErr error) error {
				const fix = "Delete the items of the service \"cloud-cost-detective\" in the keychain, if they exist."
				if readErr != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "Warning: the tool cannot read the connections of the workspace, so their secrets can stay in the keychain.", fix)
				}
				if err := secrets.New(dir).Forget(connectionIDs); err != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "Warning: the tool deletes the workspace, but its secrets can stay in the keychain.", fix, err)
				}
				return nil
			}
			if err := storage.DeleteWorkspace(root, args[0], forget); err != nil {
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
	// --workspace chooses the current workspace for this command, also a folder outside the workspace root.
	current, name, err := workspaceDir(flagWorkspace(cmd))
	if err != nil {
		return err
	}
	// A --workspace folder that does not exist is no workspace, so it is not current.
	currentReal, currentExists := realPath(current)
	entries := make([]workspaceEntry, 0, len(names)+1)
	listed := false
	for _, n := range names {
		path := filepath.Join(root, n)
		real, _ := realPath(path)
		isCurrent := currentExists && real == currentReal
		entries = append(entries, workspaceEntry{Name: n, Path: path, Current: isCurrent})
		listed = listed || isCurrent
	}
	if !listed && currentExists && flagWorkspace(cmd) != "" {
		entries = append(entries, workspaceEntry{Name: name, Path: current, Current: true})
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

// realPath is the path with its symbolic links resolved, so that two paths of one folder compare equal.
// It is false when the path does not exist.
func realPath(path string) (string, bool) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path, false
	}
	return real, true
}
