package connectors_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/docker"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/opencost"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/prometheus"
)

func configOf(t *testing.T, v connectors.View) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(v.Config, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestChangeWithNoConfigKeepsTheConfig checks that a change of only the name or the interval keeps the config and the secret.
func TestChangeWithNoConfigKeepsTheConfig(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cases := []struct {
		name   string
		conn   connectors.Connector
		config map[string]any
		secret bool
	}{
		{"prometheus", prometheus.New(log), map[string]any{"url": "https://prom.example.com", "auth": "bearer"}, true},
		{"opencost", opencost.New(log), map[string]any{"url": "https://opencost.example.com", "ca_file": "/etc/ssl/ca.pem", "currency": "EUR"}, false},
		{"docker", docker.New(log), map[string]any{"socket": filepath.Join(t.TempDir(), "fake.sock")}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newFetchEnv(t, tc.conn, time.Now())
			ctx := context.Background()
			id := e.create(t, tc.conn.ID(), tc.config)
			if tc.secret {
				if _, err := e.s.SetSecret(ctx, id, "s3cret"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := e.s.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			name, interval := "Renamed", 0
			for _, in := range []connectors.Input{{Name: &name}, {IntervalHours: &interval}} {
				v, removed, err := e.s.Change(ctx, id, in)
				if err != nil {
					t.Fatal(err)
				}
				if removed || v.SecretSet != tc.secret || string(v.Config) != string(before.Config) {
					t.Fatalf("got removed %v, secret %v, config %s; want config %s", removed, v.SecretSet, v.Config, before.Config)
				}
			}
			got, err := e.s.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			cfg := configOf(t, got)
			for k, want := range tc.config {
				if cfg[k] != want {
					t.Errorf("%s: got %v, want %v", k, cfg[k], want)
				}
			}
			if got.Name != name || got.IntervalHours != interval {
				t.Errorf("got name %q and interval %d", got.Name, got.IntervalHours)
			}
		})
	}
}
