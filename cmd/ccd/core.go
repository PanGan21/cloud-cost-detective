package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// staleImportAge is how long an unfinished import waits before storage deletes it (section 5.1.2).
const staleImportAge = 7 * 24 * time.Hour

// core is an open workspace with the components that the API calls.
type core struct {
	store *storage.Store
	queue *jobs.Queue
	deps  api.Deps
}

// workspaceDir returns the folder and the name of the workspace to use: the
// --workspace folder, or the current workspace in ~/.cloud-cost-detective.
func workspaceDir(flag string) (dir, name string, err error) {
	if flag != "" {
		dir, err := filepath.Abs(flag)
		if err != nil {
			return "", "", fmt.Errorf("find workspace folder %s: %w", flag, err)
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

// openCore locks and opens the workspace. Like each server start, it marks
// interrupted jobs and imports as failed and deletes old unfinished imports.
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
	assistant := ai.New(store, engine, f, queue)
	return &core{store: store, queue: queue, deps: api.Deps{
		Store: store, Ingest: ingest.New(store), Analytics: engine, Jobs: queue, Findings: f,
		Reports: reports.New(store, engine, f, assistant), AI: assistant, Workspace: name, Version: version, LocalPathImports: localPaths,
	}}, nil
}

func prepare(ctx context.Context, store *storage.Store) error {
	if err := store.FailInterruptedJobs(ctx); err != nil {
		return err
	}
	if err := store.FailInterruptedImports(ctx); err != nil {
		return err
	}
	_, err := store.CleanupStaleImports(ctx, time.Now().Add(-staleImportAge))
	return err
}

// Close stops the jobs and closes the workspace.
func (c *core) Close() error {
	c.queue.Close()
	return c.store.Close()
}

// newToken returns a random access token.
func newToken() string {
	b := make([]byte, 32)
	// crypto/rand.Read never fails on supported platforms.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
