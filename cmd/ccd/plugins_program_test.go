//go:build unix

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/web"
)

// programFolder builds the example program static_inventory into a plugin folder in a test folder.
func programFolder(t *testing.T) string {
	t.Helper()
	example := filepath.Join("..", "..", "examples", "plugins", "static_inventory")
	dir := filepath.Join(t.TempDir(), "static_inventory")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(example, "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "plugin.yaml", string(manifest))
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "static_inventory"), ".")
	build.Dir = example
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the example program: %v\n%s", err, out)
	}
	return dir
}

func TestPluginProgramEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	home := pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "plugins", "install", programFolder(t)); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "connections", "add", "--help")
	if err != nil || !strings.Contains(out, "The program types are: custom.static_inventory.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "plugins", "enable", "static_inventory", "--yes", "--workspace", ws)
	// The dialog of a program shows the full hash (section 10.6).
	if err != nil || !strings.Contains(out, "The program says it reads:") || !strings.Contains(out, "This program is third-party code.") ||
		!regexpLine(out, "^Fingerprint: [0-9a-f]{64}$") ||
		!strings.HasSuffix(out, "Enabled static_inventory. Add a connection with: ccd connections add custom.static_inventory\n") {
		t.Fatalf("got %v: %s", err, out)
	}
	resources, err := filepath.Abs(filepath.Join("..", "..", "examples", "plugins", "static_inventory", "testdata", "resources.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The connection has no file yet, so its first test fails and names the field.
	out, err = run(t, ctx, "connections", "add", "custom.static_inventory", "--name", "Inventory", "--workspace", ws)
	if exitCode(err) != exitConnection || !strings.Contains(out, "Run ccd connections set Inventory path PATH.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := run(t, ctx, "connections", "set", "Inventory", "path", resources, "--workspace", ws); err != nil {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := run(t, ctx, "connections", "test", "Inventory", "--workspace", ws); err != nil {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "fetch", "Inventory", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Inventory:") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "imports", "list", "--connection", "Inventory", "--workspace", ws)
	if err != nil || !strings.Contains(out, "inventory") {
		t.Fatalf("got %v: %s", err, out)
	}

	// The files change after the enable, so the connection cannot test or fetch until the next enable.
	writeFile(t, filepath.Join(home, ".cloud-cost-detective", "plugins", "static_inventory"), "notes.txt", "new")
	const changed = "The plugin files changed. Run ccd plugins enable static_inventory."
	_, err = run(t, ctx, "connections", "test", "Inventory", "--workspace", ws)
	var e *apiError
	if !errors.As(err, &e) || e.problem.Status != http.StatusConflict || errorText(err) != changed {
		t.Fatalf("got %v", err)
	}
	_, errOut, err := runWith(t, ctx, func(*cobra.Command) {}, "fetch", "Inventory", "--workspace", ws)
	if exitCode(err) != exitConnection || errOut != "Inventory: "+changed+"\n" {
		t.Fatalf("got %v: %s", err, errOut)
	}
	out, err = run(t, ctx, "connections", "list", "--workspace", ws)
	if err != nil || !regexpLine(out, `^Inventory\s+custom\.static_inventory\s+.*no, the plugin files changed`) {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "connections", "show", "Inventory", "--workspace", ws)
	if err != nil || !regexpLine(out, `^Type\s+custom\.static_inventory$`) || !regexpLine(out, `^path\s+`+regexp.QuoteMeta(resources)+`$`) ||
		!strings.HasSuffix(out, "\n"+changed+"\n") {
		t.Fatalf("got %v: %s", err, out)
	}
	// The program has a connection, so the result does not say to add one.
	out, err = run(t, ctx, "plugins", "enable", "static_inventory", "--yes", "--workspace", ws)
	if err != nil || !strings.HasSuffix(out, "\nEnabled static_inventory.\n") {
		t.Fatalf("got %v: %q", err, out)
	}

	out, err = run(t, ctx, "plugins", "disable", "static_inventory", "--workspace", ws)
	if err != nil || out != "Disabled static_inventory. Its connections do not fetch until you enable it again.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	out, err = run(t, ctx, "connections", "show", "Inventory", "--workspace", ws)
	if err != nil || !strings.HasSuffix(out, "\nNeeds the plugin static_inventory. Run ccd plugins enable static_inventory.\n") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = run(t, ctx, "plugins", "remove", "static_inventory", "--workspace", ws)
	if err != nil || out != "Removed static_inventory. Deleted 1 connection. Its imports stay.\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	out, err = run(t, ctx, "imports", "list", "--workspace", ws)
	if err != nil || !strings.Contains(out, "inventory") {
		t.Fatalf("got %v: %s", err, out)
	}
}

// flakyProgramFolder makes a plugin folder whose executable is a script that starts the example program only when
// the file marker exists.
func flakyProgramFolder(t *testing.T, marker string) string {
	t.Helper()
	built := programFolder(t)
	bin := filepath.Join(t.TempDir(), "static_inventory")
	if err := os.Rename(filepath.Join(built, "static_inventory"), bin); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ -e " + strconv.Quote(marker) + " ] || exit 1\nexec " + strconv.Quote(bin) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(built, "static_inventory"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return built
}

func TestProgramThatDidNotStartStartsAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()
	marker := filepath.Join(t.TempDir(), "marker")
	writeFile(t, filepath.Dir(marker), "marker", "")
	if _, err := run(t, ctx, "plugins", "install", flakyProgramFolder(t, marker)); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "plugins", "enable", "static_inventory", "--yes", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	var log syncBuffer
	c, err := openCore(ctx, ws, filepath.Base(ws), true, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.plugins.connectors(); len(got) != 0 {
		t.Fatalf("got %d programs, want 0", len(got))
	}
	c.plugins.connectors()
	if n := strings.Count(log.String(), "the connector program did not start"); n != 1 {
		t.Fatalf("got %d starts before the wait, want 1:\n%s", n, log.String())
	}

	writeFile(t, filepath.Dir(marker), "marker", "")
	c.plugins.mu.Lock()
	c.plugins.failed["static_inventory"] = time.Now().Add(-retryWait)
	c.plugins.mu.Unlock()
	if got := c.plugins.connectors(); len(got) != 1 || got[0].ID() != "custom.static_inventory" {
		t.Fatalf("got %v, want the program after the wait", got)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	// A look-up during the first start waits until the start ends.
	c, err = openCore(ctx, ws, filepath.Base(ws), true, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	var wg sync.WaitGroup
	counts := make([]int, 4)
	for i := range counts {
		wg.Go(func() { counts[i] = len(c.plugins.connectors()) })
	}
	wg.Wait()
	for _, n := range counts {
		if n != 1 {
			t.Fatalf("got %v programs for each look-up, want 1", counts)
		}
	}
}

// syncBuffer is a log buffer that two goroutines can use.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A server that runs during a change of the program files lists the change at once: the connector goes, and the
// connection keeps its target and its type name from the last start of the program.
func TestProgramWhoseFilesChangeLeavesTheConnectorsAtOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	home := pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "plugins", "install", programFolder(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "plugins", "enable", "static_inventory", "--yes", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	core, err := openCore(ctx, ws, filepath.Base(ws), true, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = core.Close() }()
	h := api.NewHandler(web.UI(), core.deps, api.Access{Token: "t", Hosts: []string{directHost}})
	c := &client{base: "http://" + directHost, host: directHost, token: "t", http: &http.Client{Transport: handlerTransport{h}}}
	var conn api.Connection
	body := api.ConnectionCreate{Connector: "custom.static_inventory", Config: map[string]any{"path": "/data/resources.json"}}
	if err := c.do(ctx, http.MethodPost, "/connections", body, &conn); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".cloud-cost-detective", "plugins", "static_inventory"), "notes.txt", "new")
	var types api.ConnectorList
	if err := c.do(ctx, http.MethodGet, "/connectors", nil, &types); err != nil {
		t.Fatal(err)
	}
	for _, x := range types.Connectors {
		if x.ID == "custom.static_inventory" {
			t.Fatal("the connectors list the program whose files changed")
		}
	}
	if err := c.do(ctx, http.MethodGet, "/connections/"+conn.ID, nil, &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Available || conn.Reason != "The plugin files changed. Enable the plugin again in Settings > Plugins." ||
		conn.Target != "/data/resources.json" || conn.ConnectorName != "Static inventory" {
		t.Fatalf("got %+v", conn)
	}
}

// The first test and the first fetch after a change of the program files give 409, also with no read of the
// connections in between (section 8.2).
func TestProgramWhoseFilesChangeGivesAConflictAtTheFirstTestAndFetch(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	home := pluginHome(t)
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "plugins", "install", programFolder(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "plugins", "enable", "static_inventory", "--yes", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	core, err := openCore(ctx, ws, filepath.Base(ws), true, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = core.Close() }()
	h := api.NewHandler(web.UI(), core.deps, api.Access{Token: "t", Hosts: []string{directHost}})
	c := &client{base: "http://" + directHost, host: directHost, token: "t", http: &http.Client{Transport: handlerTransport{h}}}
	var conn api.Connection
	body := api.ConnectionCreate{Connector: "custom.static_inventory", Config: map[string]any{"path": "/data/resources.json"}}
	if err := c.do(ctx, http.MethodPost, "/connections", body, &conn); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".cloud-cost-detective", "plugins", "static_inventory"), "notes.txt", "new")
	for _, path := range []string{"/connections/" + conn.ID + "/test", "/connections/" + conn.ID + "/fetch"} {
		err := c.do(ctx, http.MethodPost, path, nil, nil)
		var pe *apiError
		if !errors.As(err, &pe) || pe.problem.Status != http.StatusConflict || pe.problem.Detail != "The plugin files changed." {
			t.Fatalf("%s: got %v", path, err)
		}
	}
}
