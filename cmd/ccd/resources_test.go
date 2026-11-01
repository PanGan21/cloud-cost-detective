package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResourcesCommandsInDirectMode(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if out, err := cli("resources"); err != nil || !strings.Contains(out, "No metrics or inventory yet. Import a file to match resources.") {
		t.Fatalf("an empty workspace: got %v: %s", err, out)
	}
	// The inventory source names its own data.
	if out, err := cli("resources", "--source", "inventory"); err != nil || !strings.Contains(out, "No inventory yet. Import an inventory file to match resources.") {
		t.Fatalf("no inventory: got %v: %s", err, out)
	}
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}
	out, err := cli("resources")
	if err != nil || !strings.Contains(out, "10.0.3.4:9100") || !strings.Contains(out, "No match") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = cli("resources", "linked")
	if err != nil || !strings.Contains(out, "i-web-2:9100") || !strings.Contains(out, "Pattern") || !strings.Contains(out, "End of ID") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "link", "10.0.3.4:9100", "i-web-1"); err != nil || !strings.Contains(out, "Linked 10.0.3.4:9100 to i-web-1.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "unlinked"); err != nil || !strings.Contains(out, "All resources have a link.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "reset", "10.0.3.4:9100"); err != nil || !strings.Contains(out, "The automatic methods link 10.0.3.4:9100 again.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err = cli("resources", "link", "10.0.3.4:9100", "i-nothing"); exitCode(err) != exitUsage ||
		err.Error() != `No billing resource has the ID "i-nothing". Run "ccd summary --by resource" to see the IDs.` {
		t.Fatalf("unknown billing ID: got %v", err)
	}
	if _, err = cli("resources", "unlink", "nosuch"); exitCode(err) != exitUsage ||
		err.Error() != `No metrics resource has the name "nosuch". Run "ccd resources" to see the names.` {
		t.Fatalf("unknown name: got %v", err)
	}
	if _, err = cli("resources", "reset", "nosuch", "--source", "inventory"); exitCode(err) != exitUsage ||
		err.Error() != `No inventory resource has the name "nosuch". Run "ccd resources --source inventory" to see the names.` {
		t.Fatalf("unknown inventory name: got %v", err)
	}
	if _, err = cli("resources", "link", "10.0.3.4:9100"); exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "Name a resource and a billing resource ID, for example") {
		t.Fatalf("a missing argument: got %v", err)
	}
	if _, err = cli("resources", "--source", "logs"); exitCode(err) != exitUsage {
		t.Fatalf("unknown source: got %v", err)
	}

	out, err = cli("resources", "patterns", "add", "10.0.3.*:9100", "i-web-*")
	if err != nil || !strings.Contains(out, "It links 0 resources.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns"); err != nil || !strings.Contains(out, "*:9100") || !strings.Contains(out, "10.0.3.*:9100") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns", "delete", "2"); err != nil || !strings.Contains(out, "Deleted the pattern from 10.0.3.*:9100 to i-web-*.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err = cli("resources", "patterns", "delete", "5"); exitCode(err) != exitUsage {
		t.Fatalf("delete of a number that is not in the list: got %v", err)
	}
	if _, err = cli("resources", "patterns", "add", "*:*", "*"); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), "Cannot add the pattern: The pattern does not have exactly one * in each text.") {
		t.Fatalf("a pattern with two *: got %v, want a usage error", err)
	}
	if _, err = cli("resources", "patterns", "add", "*", "*"); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), "Cannot add the pattern: The pattern has the same name pattern and billing ID pattern, so it changes no name.") {
		t.Fatalf("a pattern that changes no name: got %v, want a usage error", err)
	}
	if _, err = cli("resources", "patterns", "add", "*:9100", "*"); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), "Cannot add the pattern: Pattern 2 is the same as pattern 1. Use other texts in pattern 2.") {
		t.Fatalf("a pattern that is in the list: got %v, want a usage error", err)
	}
	if _, err = cli("resources", "patterns", "add", "*:9100"); exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "Give a name pattern and a billing ID pattern") {
		t.Fatalf("a missing argument: got %v", err)
	}
	if out, err = cli("resources", "patterns", "list", "--source", "inventory"); err != nil || !strings.Contains(out, "No patterns for inventory. 1 pattern for metrics.") {
		t.Fatalf("no pattern of the source: got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns", "add", "inv-*", "i-*", "--source", "inventory"); err != nil {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns", "list", "--source", "inventory"); err != nil || strings.Contains(out, "*:9100") || !strings.Contains(out, "2  ") || !strings.Contains(out, "inv-*") {
		t.Fatalf("the list of one source keeps the numbers of the full list: got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns", "list", "--source", "inventory", "--json"); err != nil || !strings.Contains(out, `"number": 2`) {
		t.Fatalf("the JSON of one source keeps the numbers of the full list: got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns", "delete", "2"); err != nil {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err = cli("resources", "patterns", "add", "*0.0.3.4:9100", "i-web-*"); err != nil || !strings.Contains(out, "It links 1 resource.") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestImportWithKind(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "metrics.csv")
	text := "ResourceId,Time,Metric,Value\na,2026-09-01T00:00:00Z,cpu_utilization_pct,5\nb,2026-09-01T00:00:00Z,cpu_utilization_pct,6\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "import", path, "--kind", "logs", "--workspace", ws); exitCode(err) != exitUsage {
		t.Fatalf("unknown kind: got %v", err)
	}
	out, err := run(t, ctx, "import", path, "--kind", "metrics", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Imported metrics.csv: 2 new samples") ||
		!strings.Contains(out, "2 metric resources have no link to the bill.") {
		t.Fatalf("got %v: %s", err, out)
	}
	inventory := filepath.Join(t.TempDir(), "inventory.csv")
	if err := os.WriteFile(inventory, []byte("ResourceId,ResourceType,ObservedAt\nvol-1,volume,2026-09-01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "import", inventory, "--workspace", ws)
	if err != nil || !strings.Contains(out, "Imported inventory.csv: 1 new record,") ||
		!strings.Contains(out, "1 inventory resource has no link to the bill. Rules cannot use it. The workspace has no billing data yet. Import a billing file.") {
		t.Fatalf("got %v: %s", err, out)
	}
}
