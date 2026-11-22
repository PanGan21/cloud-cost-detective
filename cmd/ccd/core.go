package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/docs/permissions"
	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// staleImportAge is how long an unfinished import waits before storage deletes it (section 5.1.2).
const staleImportAge = 7 * 24 * time.Hour

// core is an open workspace with the components that the API calls.
type core struct {
	store   *storage.Store
	queue   *jobs.Queue
	plugins *pluginRuntime
	deps    api.Deps
}

// workspaceDir returns the folder and the name of the workspace to use: the
// --workspace folder, or the current workspace in ~/.cloud-cost-detective.
func workspaceDir(flag string) (dir, name string, err error) {
	if flag != "" {
		dir, err := filepath.Abs(flag)
		if err != nil {
			return "", "", fmt.Errorf("find workspace folder %s: %w", flag, err)
		}
		if err := notPluginFolder(dir); err != nil {
			return "", "", err
		}
		return dir, filepath.Base(dir), nil
	}
	root, err := storage.DefaultRoot()
	if err != nil {
		return "", "", err
	}
	name, err = storage.CurrentWorkspace(root)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(root, name), name, nil
}

// notPluginFolder fails for a --workspace folder that is the plugin folder, also through a link or another case
// of the letters (section 5.11.1).
func notPluginFolder(dir string) error {
	root, err := storage.DefaultRoot()
	if err != nil {
		return err
	}
	plugins := filepath.Join(root, storage.PluginFolder)
	reserved := errors.New("plugins is a reserved name. Use another name.")
	if strings.EqualFold(filepath.Clean(dir), plugins) {
		return reserved
	}
	a, errA := os.Stat(dir)
	b, errB := os.Stat(plugins)
	if errA == nil && errB == nil && os.SameFile(a, b) {
		return reserved
	}
	return nil
}

// openCore locks and opens the workspace. Like each server start, it marks
// interrupted jobs and imports as failed and deletes old unfinished imports and the files of interrupted fetches.
func openCore(ctx context.Context, dir, name string, localPaths bool, log *slog.Logger) (*core, error) {
	store, err := storage.OpenWorkspace(ctx, dir)
	if err != nil {
		return nil, lockError(err)
	}
	if err := prepare(ctx, store); err != nil {
		return nil, errors.Join(err, store.Close())
	}
	queue := jobs.New(store, log)
	engine := analytics.New(store.DB())
	f := findings.New(store, engine, rules.All(), version)
	host, err := pluginHost()
	if err != nil {
		queue.Close()
		return nil, errors.Join(err, store.Close())
	}
	runtime := newPluginRuntime(host, store, log)
	f.SetPluginRules(runtime.rules)
	f.SetPluginRuleList(runtime.ruleList)
	// The scan at the open writes the profiles of the mapping plugins. An error of the plugin folder must not stop
	// the tool, so it is only a warning. GET /plugins gives the error again.
	if _, _, err := host.List(ctx, store); err != nil {
		log.Warn("cannot read the plugin folder", "error", err)
	}
	assistant := ai.New(store, engine, f, queue)
	in := ingest.New(store)
	conns, err := connectors.New(connectors.Options{
		Store: store, Ingest: in, Jobs: queue, Secrets: secrets.New(store.Dir()), Connectors: builtInConnectors(log), Programs: runtime.connectors,
		ProgramMissing: runtime.programMissing, ProgramReady: runtime.programReady, LastProgram: runtime.lastProgram,
		Analyze: analyzeJob(f), Policies: permissions.Files(), Local: localPaths, Log: log,
	})
	if err != nil {
		queue.Close()
		return nil, errors.Join(err, store.Close())
	}
	return &core{store: store, queue: queue, plugins: runtime, deps: api.Deps{
		Store: store, Ingest: in, Analytics: engine, Jobs: queue, Findings: f, Connections: conns,
		Reports: reports.New(store, engine, f, assistant), AI: assistant, Workspace: name, Version: version, LocalPathImports: localPaths,
		Plugins: host, StartProgram: runtime.startProgram, ProgramsChanged: runtime.programsChanged,
	}}, nil
}

// analyzeJob is the work of an analysis run.
func analyzeJob(f *findings.Service) jobs.Func {
	return func(ctx context.Context, r *jobs.Run) error {
		_, err := f.Analyze(ctx, r.ID(), r.Progress)
		return err
	}
}

func prepare(ctx context.Context, store *storage.Store) error {
	if err := store.FailInterruptedJobs(ctx); err != nil {
		return err
	}
	if err := store.FailInterruptedImports(ctx); err != nil {
		return err
	}
	if err := store.FailInterruptedFetches(ctx); err != nil {
		return err
	}
	// The lock of the workspace is ours, so no fetch runs and each fetch folder is from a process that stopped.
	if err := connectors.RemoveFetchFolders(store.Dir()); err != nil {
		return err
	}
	_, err := store.CleanupStaleImports(ctx, time.Now().Add(-staleImportAge))
	return err
}

// Close stops the jobs and closes the workspace.
func (c *core) Close() error {
	c.queue.Close()
	return errors.Join(c.plugins.close(context.Background()), c.store.Close())
}

// newToken returns a random access token.
func newToken() string {
	b := make([]byte, 32)
	// crypto/rand.Read never fails on supported platforms.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
