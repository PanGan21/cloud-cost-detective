package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Workspace describes the open workspace and the server.
type Workspace struct {
	Name             string `json:"name" doc:"The workspace name, for example \"default\"."`
	Path             string `json:"path" doc:"The workspace folder."`
	Version          string `json:"version" doc:"The version of the executable. The UI, the CLI, and the server always have the same version."`
	Empty            bool   `json:"empty" doc:"True when the workspace has no committed import. The UI then shows the first-start screen."`
	LocalPathImports bool   `json:"local_path_imports" doc:"True when POST /imports/from-path is available. It is false when the server binds to an address other than 127.0.0.1."`
	PathExample      string `json:"path_example,omitempty" doc:"An example path of a billing file in the home folder of the server, with the path separator of its system. Set when local_path_imports is true and the server knows its home folder."`
}

type workspaceOutput struct{ Body Workspace }
type coverageOutput struct{ Body Coverage }

func registerWorkspace(api huma.API, s *server) {
	huma.Register(api, operation(http.MethodGet, "/workspace", "get-workspace", "Workspace",
		"Get the workspace",
		"The open workspace, the version, and the features that the server allows.", nil),
		s.getWorkspace)
	huma.Register(api, operation(http.MethodGet, "/coverage", "get-coverage", "Workspace",
		"Get data coverage",
		"First date, data end date, reference date, missing days, accounts, currencies, time zones, and the part of the cost with resource IDs and tags.", nil),
		s.getCoverage)
}

func (s *server) getWorkspace(ctx context.Context, _ *struct{}) (*workspaceOutput, error) {
	imports, err := s.Store.ListImports(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	empty := !slices.ContainsFunc(imports, func(i storage.Import) bool { return i.State == domain.ImportCommitted })
	out := &workspaceOutput{Body: Workspace{
		Name: s.Workspace, Path: s.Store.Dir(), Version: s.Version, Empty: empty, LocalPathImports: s.LocalPathImports,
	}}
	// Without a home folder, the UI shows an example that starts with "~", which the server also reads.
	if home, err := os.UserHomeDir(); err == nil && s.LocalPathImports {
		out.Body.PathExample = filepath.Join(home, "billing", "2026-09.csv")
	}
	return out, nil
}

func (s *server) getCoverage(ctx context.Context, _ *struct{}) (*coverageOutput, error) {
	c, err := s.Analytics.Coverage(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	names, err := s.Store.TotalsConnections(ctx)
	if err != nil {
		return nil, problemOf(err)
	}
	for i := range c.Accounts {
		if a := &c.Accounts[i]; len(a.TotalsMonths) > 0 {
			a.TotalsConnection = names[storage.AccountKey{Provider: a.Provider, BillingAccountID: a.BillingAccountID}]
		}
	}
	return &coverageOutput{Body: c}, nil
}
