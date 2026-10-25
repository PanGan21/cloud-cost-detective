package findings_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// testerFile is a billing file of a user test, with the mapping that the user chose.
type testerFile struct{ name, mapping, account string }

var (
	awsAug = testerFile{"aws-focus-2026-08.csv", "aws-mapping.yaml", "123456789012"}
	awsSep = testerFile{"aws-focus-2026-09.csv", "aws-mapping.yaml", "123456789012"}
	awsOct = testerFile{"aws-focus-2026-10.csv.gz", "aws-mapping.yaml", "123456789012"}
	gcpSep = testerFile{"gcp-billing-export-2026-09.csv", "gcp-mapping.yaml", "01A2B3-C4D5E6-F7A8B9"}
)

func importTesterFile(t *testing.T, in *ingest.Ingester, f testerFile) {
	t.Helper()
	ctx := context.Background()
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("testdata", "tester", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	profile, err := mappings.Parse(read(f.mapping))
	if err != nil {
		t.Fatal(err)
	}
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, f.name, map[string][]byte{f.name: read(f.name)})
	if err != nil {
		t.Fatal(err)
	}
	none := func(int, string) {}
	if _, err := in.SetMapping(ctx, got.Import.ID, profile.Mapping, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, none); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
		t.Fatal(err)
	}
}

// account returns the billing account of a finding.
func account(f storage.Finding) string {
	a, _ := detection.AccountOf(f.Scope)
	return a.ID
}

// summary is what a user sees of a finding: its state, its title, and its impact.
func summary(f storage.Finding) string {
	return string(f.DetectionState) + " " + f.Title + " " + f.Impact.Amount.Round(2).String()
}

// The files of a user test, in the order that showed the problem. A file of
// one account must not find, change, or end a finding of another account.
func TestImportOfOneAccountKeepsTheFindingsOfOtherAccounts(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	in := ingest.New(store)
	svc := findings.New(store, analytics.New(store.DB()), rules.All(), "test")
	before := map[string]storage.Finding{}
	for _, f := range []testerFile{gcpSep, awsOct, awsAug, awsSep} {
		importTesterFile(t, in, f)
		run, err := svc.Analyze(ctx, "", func(int, string) {})
		if err != nil {
			t.Fatal(err)
		}
		all, err := store.Findings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		after := map[string]storage.Finding{}
		for _, x := range all {
			after[x.Key] = x
			if old, ok := before[x.Key]; account(x) != f.account && (!ok || summary(old) != summary(x)) {
				t.Errorf("import of %s: the finding of another account changed: %q, before %q", f.name, summary(x), summary(old))
			}
			if strings.Contains(x.Title, "Amazon EC2") && strings.Contains(x.Title, "week of Sep 21") {
				t.Errorf("import of %s: the credit of Sep 20 made the finding %q", f.name, x.Title)
			}
		}
		for key, old := range before {
			if _, ok := after[key]; !ok && account(old) != f.account {
				t.Errorf("import of %s: the finding of another account is gone: %q", f.name, summary(old))
			}
		}
		runs, err := store.AnalysisRuns(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for key, x := range after {
			if _, ok := before[key]; !ok && x.FirstSeenRun == run.ID {
				found++
			}
		}
		if runs[0].NewFindings != found {
			t.Errorf("import of %s: the run counts %d new findings, but %d findings are new", f.name, runs[0].NewFindings, found)
		}
		before = after
	}
	accounts := map[string]bool{}
	for _, x := range before {
		accounts[account(x)] = true
	}
	if !accounts[gcpSep.account] || !accounts[awsSep.account] {
		t.Fatalf("the test needs findings of both accounts: got %v", accounts)
	}
}
