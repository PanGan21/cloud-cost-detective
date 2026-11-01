package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestImportOfAMetricsFileAsABillSuggestsTheKind(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "prom.csv")
	text := "instance,timestamp,metric,value\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, ctx, "import", path, "--workspace", ws)
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "Run the command again with --kind metrics") {
		t.Fatalf("got %v", err)
	}
	// The next run continues the same import, so no cancelled attempt stays.
	if _, err := run(t, ctx, "import", path, "--workspace", ws, "--kind", "metrics"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "imports", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list api.ImportList
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Imports) != 1 || list.Imports[0].State != domain.ImportCommitted || list.Imports[0].Kind != domain.KindMetrics {
		t.Fatalf("got %+v", list.Imports)
	}
}

func TestImportsShowGivesTheSamplesAndTheProblemRows(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.csv")
	text := "ResourceId,Timestamp,MetricName,Value,Unit\n" +
		"i-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5,percent\ni-1,2026-09-01T01:00:00Z,cpu_utilization_pct,2e15,percent\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "import", path, "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "imports", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list api.ImportList
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "imports", "show", list.Imports[0].ID, "--workspace", ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Samples: 1 new, 0 already in the workspace, 1 rejected",
		"Samples for each metric:",
		"1 sample has an error. The value is too large.",
		"The import skips it.",
		"ROW  RESOURCE  TIME",
		"2e15",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output has no %q:\n%s", want, out)
		}
	}
}

func TestImportWithTheWrongKindSuggestsTheRightOne(t *testing.T) {
	ws := t.TempDir()
	path := filepath.Join(t.TempDir(), "m.csv")
	if err := os.WriteFile(path, []byte("ResourceId,Timestamp,MetricName,Value,Unit\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5,percent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, context.Background(), "import", path, "--workspace", ws, "--kind", "billing")
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "Run the command again with --kind metrics") || strings.Contains(err.Error(), "metrics format") {
		t.Fatalf("got %v", err)
	}
}

func TestMissingImportNamesTheListOfIDs(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	for _, args := range [][]string{{"imports", "show", "1"}, {"imports", "delete", "1"}} {
		_, err := run(t, ctx, append(args, "--workspace", ws)...)
		if exitCode(err) != exitData || !strings.HasSuffix(err.Error(), `Run "ccd imports" to see the IDs.`) || strings.Contains(err.Error(), "address") {
			t.Errorf("%v: got %v", args, err)
		}
	}
}
