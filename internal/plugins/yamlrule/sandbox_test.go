package yamlrule

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func TestSandboxIsLocked(t *testing.T) {
	ctx := context.Background()
	s, err := openEmpty(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.close() }()
	want := map[string]string{
		"enable_external_access": "false", "lock_configuration": "true", "threads": "2", "temp_directory": "",
		"autoinstall_known_extensions": "false", "autoload_known_extensions": "false",
		"home_directory": "/nonexistent", "secret_directory": "/nonexistent",
	}
	for name, v := range want {
		var got string
		if err := s.conn.QueryRowContext(ctx, "SELECT CAST(current_setting(?) AS VARCHAR)", name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != v {
			t.Errorf("%s is %q, want %q", name, got, v)
		}
	}
	for _, q := range []string{"SET enable_external_access = true", "RESET enable_external_access", "SET memory_limit = '8GB'", "SET lock_configuration = false"} {
		if _, err := s.conn.ExecContext(ctx, q); err == nil || !strings.Contains(err.Error(), "locked") {
			t.Errorf("%s: got %v, want a locked configuration", q, err)
		}
	}
}

func TestEmptyTablesMatchTheCopies(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	dir, err := store.WriteRuleTables(ctx, nil, domain.MustDate("2026-10-31"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	copied, err := openFiles(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = copied.close() }()
	empty, err := openEmpty(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = empty.close() }()
	for _, table := range storage.RuleTables {
		if a, b := describe(t, copied, table), describe(t, empty, table); !slices.Equal(a, b) {
			t.Errorf("%s: the copy has %v, the empty table has %v", table, a, b)
		}
	}
}

func describe(t *testing.T, s *sandbox, table string) []string {
	t.Helper()
	rows, err := s.conn.QueryContext(context.Background(), "SELECT column_name, column_type FROM (DESCRIBE "+table+")")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			t.Fatal(err)
		}
		out = append(out, name+" "+typ)
	}
	return out
}

func TestTemplateValues(t *testing.T) {
	f := filler{
		row: row{
			"cost": float64(1234.5), "gb": float64(1234.5), "day": time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC),
			"name": "nat-1", "none": nil, "count": int64(12345),
		},
		money: []string{"cost"}, currency: "USD", params: detection.Params{"min": domain.MustDecimal("10.000")}, window: 30,
	}
	got := f.text("{{cost}} {{gb}} {{day}} {{name}} {{none}} {{count}} {{param.min}} {{window_days}}")
	if want := "1,234.50 1,234.5 Oct 3, 2026 nat-1 none 12,345 10 30"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	f.row["name"] = "nat\x1b]0;x\x07-1\u200b"
	if got := f.text("Gateway {{name}}\x1b[2J"); got != "Gateway nat]0;x-1[2J" {
		t.Fatalf("the control characters stay: got %q", got)
	}
}
