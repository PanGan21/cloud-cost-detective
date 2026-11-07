//go:build e2e

package e2e

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/sample"
)

// writeSampleFiles writes the files of the sample and returns the paths of the two billing files.
func writeSampleFiles(t *testing.T) (billing, restated string) {
	t.Helper()
	dir := t.TempDir()
	for name, data := range sample.Files() {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, sample.BillingFile), filepath.Join(dir, sample.RestatedFile)
}

// totals is the cost of each measure, month, account, currency, and cost
// kind, plus the record count of each month and group, as exact strings.
type totals map[string]string

func snapshot(t *testing.T, s *server, all period) totals {
	t.Helper()
	out := totals{}
	for _, m := range months(t, all) {
		for _, measure := range []string{"effective", "billed", "list"} {
			res := query(t, s, "breakdown", map[string]any{"period": m, "measure": measure, "dimension": "billing_account", "top_n": 100})
			for _, g := range res.list("groups") {
				for _, r := range g.list("rows") {
					out[strings.Join([]string{measure, m.From, mustJSON(r["key"]), groupKey(g)}, " ")] = r.obj("amount").str("amount")
				}
			}
		}
		for _, g := range query(t, s, "summary", map[string]any{"period": m}).list("groups") {
			out["records "+m.From+" "+groupKey(g)] = mustJSON(g["record_count"])
		}
	}
	return out
}

// diff returns the keys whose values differ between two snapshots.
func diff(a, b totals) []string {
	var keys []string
	for k := range maps.Keys(a) {
		if a[k] != b[k] {
			keys = append(keys, k)
		}
	}
	for k := range maps.Keys(b) {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func committedImports(t *testing.T, s *server) []obj {
	t.Helper()
	var out []obj
	for _, imp := range s.call(http.MethodGet, "/imports", nil, http.StatusOK).list("imports") {
		if imp.str("state") == "committed" {
			out = append(out, imp)
		}
	}
	return out
}

func TestSampleImportTwiceChangesNothing(t *testing.T) {
	s := startServer(t)
	all := dataPeriod(importSample(t, s))
	before := snapshot(t, s, all)
	importsBefore := committedImports(t, s)
	if len(importsBefore) != 6 {
		t.Fatalf("after the sample import: %d committed imports, want 6 (billing, restated September, metrics, inventory, and 2 Kubernetes files)", len(importsBefore))
	}
	switch r := s.api(http.MethodPost, "/imports/sample", nil); r.status {
	case http.StatusAccepted:
		s.waitJob(obj(decode(t, r.body).(map[string]any)).obj("job").str("id"))
	case http.StatusConflict:
		if p := obj(decode(t, r.body).(map[string]any)); p.str("fix") == "" {
			t.Errorf("the second sample import answered 409 with no fix: %s", r.body)
		}
	default:
		t.Fatalf("the second sample import: status %d, want 202 or 409; answer %s", r.status, r.body)
	}
	if d := diff(before, snapshot(t, s, all)); len(d) > 0 {
		t.Errorf("a second sample import changed these totals: %v", d)
	}
	if n := len(committedImports(t, s)); n != len(importsBefore) {
		t.Errorf("a second sample import made %d committed imports, want %d", n, len(importsBefore))
	}
	billing, _ := writeSampleFiles(t)
	again := s.call(http.MethodPost, "/imports/from-path", map[string]any{"path": billing}, http.StatusOK)
	if again.str("outcome") != "already_imported" {
		t.Errorf("the same billing file from a path: outcome %q, want already_imported", again.str("outcome"))
	}
	if d := diff(before, snapshot(t, s, all)); len(d) > 0 {
		t.Errorf("the same billing file from a path changed these totals: %v", d)
	}
}

// sampleMapping returns the mapping of the built-in sample profile.
func sampleMapping(t *testing.T, s *server) any {
	t.Helper()
	for _, p := range s.call(http.MethodGet, "/mappings", nil, http.StatusOK).list("profiles") {
		if p.str("id") == "sample" {
			return p["mapping"]
		}
	}
	t.Fatal("no mapping profile has the ID sample")
	return nil
}

func TestRestatedImportReplaceAndDelete(t *testing.T) {
	s := startServer(t)
	billing, restated := writeSampleFiles(t)
	ws := []string{"--workspace", s.dir}

	cliOK(t, append([]string{"import", billing, "--mapping", "sample"}, ws...)...)
	all := dataPeriod(s.call(http.MethodGet, "/coverage", nil, http.StatusOK))
	original := snapshot(t, s, all)

	out := cliOK(t, append([]string{"import", billing, "--mapping", "sample"}, ws...)...)
	if !strings.Contains(out, "already imported") {
		t.Errorf("a second ccd import of the same file printed:\n%s", out)
	}
	if d := diff(original, snapshot(t, s, all)); len(d) > 0 {
		t.Fatalf("a second import of the same file changed these totals: %v", d)
	}

	id := validateRestated(t, s, restated)
	r := s.api(http.MethodPost, "/imports/"+id+"/commit", map[string]any{})
	if r.status < 400 || r.status >= 500 {
		t.Errorf("commit of an import with conflicts and no choice: status %d, want a 4xx problem; answer %s", r.status, r.body)
	}
	s.startJob(http.MethodPost, "/imports/"+id+"/commit", map[string]any{"conflict_choice": "replace"})
	replaced := snapshot(t, s, all)
	changed := diff(original, replaced)
	if len(changed) == 0 {
		t.Fatal("the replace of September for prod-main changed no total")
	}
	for _, k := range changed {
		if !strings.Contains(k, " 2026-09-01 ") || !(strings.Contains(k, `"prod-main"`) || strings.HasPrefix(k, "records ")) {
			t.Errorf("the replace of September for prod-main changed a total outside that partition: %s: %s -> %s", k, original[k], replaced[k])
		}
	}
	t.Logf("the replace changed %d totals: %v", len(changed), changed)
	detail := s.call(http.MethodGet, "/imports/"+id, nil, http.StatusOK)
	if detail.int("superseded_records") == 0 || detail.str("conflict_choice") != "replace" {
		t.Errorf("the restated import after commit: %s", mustJSON(detail))
	}
	viaSample := startServer(t)
	importSample(t, viaSample)
	// The sample also has the allocated cost of the Kubernetes cluster, which the two billing files do not have.
	billingOnly := totals{}
	for k, v := range snapshot(t, viaSample, all) {
		if !strings.HasSuffix(k, "/allocated") {
			billingOnly[k] = v
		}
	}
	if d := diff(replaced, billingOnly); len(d) > 0 {
		t.Errorf("the sample import and the two file imports with replace give different totals: %v", d)
	}

	cliOK(t, append([]string{"imports", "delete", id}, ws...)...)
	if d := diff(original, snapshot(t, s, all)); len(d) > 0 {
		for _, k := range d {
			t.Errorf("after the deletion of the restated import, %s is %s, want %s", k, snapshot(t, s, all)[k], original[k])
		}
	}
	for _, imp := range committedImports(t, s) {
		if imp.str("id") == id {
			t.Errorf("the deleted import is still committed: %s", mustJSON(imp))
		}
	}
}

// validateRestated imports the restated September file up to validation
// and checks that only the September partition of prod-main has conflicts.
func validateRestated(t *testing.T, s *server, path string) string {
	t.Helper()
	received := s.call(http.MethodPost, "/imports/from-path", map[string]any{"path": path}, http.StatusOK)
	if received.str("outcome") != "received" {
		t.Fatalf("the restated file: outcome %q, want received", received.str("outcome"))
	}
	id := received.obj("import").str("id")
	s.call(http.MethodPost, "/imports/"+id+"/mapping", map[string]any{"mapping": sampleMapping(t, s), "mapping_profile_id": "sample"}, http.StatusOK)
	s.startJob(http.MethodPost, "/imports/"+id+"/validate", nil)
	detail := s.call(http.MethodGet, "/imports/"+id, nil, http.StatusOK)
	if detail.int("rows_conflict") != sample.RestatedRows || detail.int("rows_new") != 0 {
		t.Errorf("the restated file: %d conflicts and %d new rows, want %d and 0", detail.int("rows_conflict"), detail.int("rows_new"), sample.RestatedRows)
	}
	for _, p := range detail.list("partitions") {
		inSeptember := p.str("billing_account_id") == "prod-main" && p.str("billing_period_start") == "2026-09-01"
		if !inSeptember || p.int("rows_conflict") != sample.RestatedRows {
			t.Errorf("the restated file has an unexpected partition: %s", mustJSON(p))
		}
	}
	return id
}

// A metrics file from a path: the kind comes from the header, the commit links
// the aliases, and the deletion of the import changes no cost total (section 5.1.8).
func TestMetricsImportFromAPathWithTheCLI(t *testing.T) {
	s := startServer(t)
	billing, _ := writeSampleFiles(t)
	ws := []string{"--workspace", s.dir}
	cliOK(t, append([]string{"import", billing, "--mapping", "sample"}, ws...)...)
	all := dataPeriod(s.call(http.MethodGet, "/coverage", nil, http.StatusOK))
	before := snapshot(t, s, all)

	metrics := filepath.Join(filepath.Dir(billing), sample.MetricsFile)
	out := cliOK(t, append([]string{"import", metrics}, ws...)...)
	if !strings.Contains(out, "21,840 new samples") || !strings.Contains(out, "4 metric resources have no link to the bill.") {
		t.Errorf("ccd import of the metrics file printed:\n%s", out)
	}
	out = cliOK(t, append([]string{"resources", "patterns", "add", "*:9100", "*"}, ws...)...)
	if !strings.Contains(out, "It links 3 resources.") || !strings.Contains(out, "i-web-2:9100 -> i-web-2") {
		t.Errorf("ccd resources patterns add printed:\n%s", out)
	}
	unlinked := s.call(http.MethodGet, "/resources/unlinked?source=metrics", nil, http.StatusOK).list("aliases")
	if len(unlinked) != 1 || unlinked[0].str("alias") != "10.0.3.4:9100" {
		t.Errorf("after the pattern: %s", mustJSON(unlinked))
	}
	if d := diff(before, snapshot(t, s, all)); len(d) > 0 {
		t.Errorf("the metrics import changed these cost totals: %v", d)
	}
	var id string
	for _, imp := range committedImports(t, s) {
		if imp.str("kind") == "metrics" {
			id = imp.str("id")
		}
	}
	if id == "" {
		t.Fatal("no committed metrics import")
	}
	cliOK(t, append([]string{"imports", "delete", id}, ws...)...)
	if d := diff(before, snapshot(t, s, all)); len(d) > 0 {
		t.Errorf("the deletion of the metrics import changed these cost totals: %v", d)
	}
	if n := len(s.call(http.MethodGet, "/resources/identity", nil, http.StatusOK).list("links")); n != 0 {
		t.Errorf("after the deletion of the metrics: %d links, want 0", n)
	}
}
