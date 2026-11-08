//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIWithRunningServer(t *testing.T) {
	s := startServer(t)
	ws := func(args ...string) []string { return append(args, "--workspace", s.dir) }
	cliOK(t, ws("sample")...)

	t.Run("summary --json", func(t *testing.T) {
		out := cliOK(t, ws("summary", "--json", "--period", "2026-08")...)
		v := decode(t, []byte(out))
		checkNoFractionalNumbers(t, "ccd summary --json", v)
		if checkMoney(t, "ccd summary --json", v) == 0 {
			t.Fatalf("ccd summary --json has no money values:\n%s", out)
		}
		api := query(t, s, "summary", map[string]any{"period": month("2026-08")})
		if mustJSON(v.(map[string]any)["groups"]) != mustJSON(api["groups"]) {
			t.Errorf("ccd summary --json and POST /query/summary differ:\nCLI %s\nAPI %s", mustJSON(v.(map[string]any)["groups"]), mustJSON(api["groups"]))
		}
	})

	t.Run("compare", func(t *testing.T) {
		out := cliOK(t, ws("compare", "--from", "2026-08", "--to", "2026-09")...)
		for _, want := range []string{"USD", "EUR", "price", "Vector DB"} {
			if !strings.Contains(out, want) {
				t.Errorf("ccd compare output has no %q:\n%s", want, out)
			}
		}
		res := obj(decode(t, []byte(cliOK(t, ws("compare", "--from", "2026-08", "--to", "2026-09", "--by", "service", "--json")...))).(map[string]any))
		checkMoney(t, "ccd compare --json", map[string]any(res))
		groups := res.obj("contributors").list("groups")
		if len(groups) == 0 || len(res.obj("compare").list("groups")) == 0 {
			t.Fatalf("ccd compare --json has no groups: %s", mustJSON(res))
		}
		for _, g := range groups {
			checkContributorGroup(t, "ccd compare --json "+groupKey(g), g, true)
		}
	})

	t.Run("imports list", func(t *testing.T) {
		out := cliOK(t, ws("imports", "list")...)
		for _, want := range []string{"sample-billing.csv", "sample-billing-2026-09-restated.csv", "sample-metrics.csv", "sample-inventory.csv", "committed"} {
			if !strings.Contains(out, want) {
				t.Errorf("ccd imports list has no %q:\n%s", want, out)
			}
		}
		list := obj(decode(t, []byte(cliOK(t, ws("imports", "list", "--json")...))).(map[string]any))
		if n := len(list.list("imports")); n != 6 {
			t.Errorf("ccd imports list --json has %d imports, want 6", n)
		}
	})

	t.Run("exit codes", func(t *testing.T) { checkExitCodes(t, s) })
}

func checkExitCodes(t *testing.T, s *server) {
	all := dataPeriod(s.call(http.MethodGet, "/coverage", nil, http.StatusOK))
	before := snapshot(t, s, all)
	dir := t.TempDir()
	files := map[string]string{
		"no-provider.csv": "foo,bar\n1,2\n",
		"binary.bin":      "not a billing file \x00\x01",
		"empty.csv":       "",
		"bad-rows.csv": "ChargePeriodStart,ChargePeriodEnd,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
			"not-a-date,also-bad,abc,xyz,XXX,Compute,Sample Cloud,acct-1\n",
	}
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"unknown option", []string{"summary", "--bogus"}, 1},
		{"missing file", []string{"import", filepath.Join(dir, "missing.csv")}, 2},
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, struct {
			name string
			args []string
			code int
		}{"bad file " + name, []string{"import", path}, 2})
	}
	for _, c := range cases {
		_, stderr, code := cli(t, append(c.args, "--workspace", s.dir)...)
		if code != c.code || !strings.HasPrefix(stderr, "Error: ") && !strings.Contains(stderr, "\nError: ") {
			t.Errorf("%s: ccd %v exited with %d, want %d; stderr:\n%s", c.name, c.args, code, c.code, stderr)
		}
	}
	if d := diff(before, snapshot(t, s, all)); len(d) > 0 {
		t.Errorf("failed imports changed these totals: %v", d)
	}
	checkLockedWorkspace(t, s)
}

func checkLockedWorkspace(t *testing.T, s *server) {
	_, stderr, code := cli(t, "start", "--workspace", s.dir, "--port", "0", "--no-browser")
	if code != 3 {
		t.Errorf("a second ccd start on a used workspace exited with %d, want 3; stderr:\n%s", code, stderr)
	}
	// Without server.json the CLI cannot reach the server, so it tries to open the locked workspace itself.
	info := filepath.Join(s.dir, "server.json")
	hidden := filepath.Join(t.TempDir(), "server.json")
	if err := os.Rename(info, hidden); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(hidden, info); err != nil {
			t.Error(err)
		}
	}()
	_, stderr, code = cli(t, "summary", "--workspace", s.dir)
	if code != 3 || !strings.Contains(stderr, "Another ccd command") {
		t.Errorf("ccd summary on a locked workspace exited with %d, want 3; stderr:\n%s", code, stderr)
	}
}
