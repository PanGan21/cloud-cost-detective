package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// replaceFlow uploads a restated file, validates it, and commits it with the choice replace.
func replaceFlow(t *testing.T, s testServer, name string, data []byte) string {
	t.Helper()
	body, ct := multipartBody(t, name, data)
	rec := s.do(t, http.MethodPost, "/api/v1/imports", ct, body)
	var received ReceiveResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &received) != nil {
		t.Fatalf("upload: got %d %s", rec.Code, rec.Body)
	}
	id := received.Import.ID
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/mapping", SetMappingRequest{Mapping: *received.Import.Mapping}, http.StatusOK, nil)
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/validate", nil, http.StatusAccepted, &accepted)
	s.waitJob(t, accepted.Job.ID)
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/commit", CommitRequest{ConflictChoice: domain.ConflictReplace}, http.StatusAccepted, &accepted)
	if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("commit job: %+v", j)
	}
	return id
}

func TestReplacedImportNamesItsReplacementAndSkipsNothing(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	head := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n"
	first := importFlow(t, s, "sep.csv", []byte(head+"2026-09-01,10,USD,Compute,aws,acct-1\n2026-09-02,5,USD,Compute,aws,acct-1\n"))
	restated := replaceFlow(t, s, "sep-restated.csv", []byte(head+"2026-09-01,11,USD,Compute,aws,acct-1\n2026-09-02,5,USD,Compute,aws,acct-1\n"))

	var detail ImportDetail
	s.json(t, http.MethodGet, "/api/v1/imports/"+restated, nil, http.StatusOK, &detail)
	// One row is the same as before, but the replace writes it again, so the commit skips nothing.
	if detail.RowsDuplicate != 1 || detail.RowsSkipped != 0 || detail.RecordCount != 2 {
		t.Fatalf("got %+v", detail.ImportSummary)
	}
	s.json(t, http.MethodGet, "/api/v1/imports/"+first.ID, nil, http.StatusOK, &detail)
	want := []ImportReplacement{{ImportID: restated, SourceName: "sep-restated.csv", Records: 2}}
	if detail.RecordCount != 0 || len(detail.ReplacedBy) != 1 || detail.ReplacedBy[0] != want[0] {
		t.Fatalf("got %+v", detail.ImportSummary)
	}
}

func TestCommitOfAnImportedFileNamesTheFile(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	imp := importFlow(t, s, "sep.csv", []byte("ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n2026-09-01,10,USD,Compute,aws,acct-1\n"))
	p := decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports/"+imp.ID+"/commit", "application/json", strings.NewReader("{}")), http.StatusConflict)
	if p.Detail != "sep.csv is already imported." {
		t.Fatalf("got %+v", p)
	}
}

func TestReplacedPartitionNamesTheLaterImport(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	head := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n"
	first := importFlow(t, s, "aug-sep.csv", []byte(head+"2026-08-01,7,USD,Compute,aws,acct-1\n2026-09-01,10,USD,Compute,aws,acct-1\n"))
	restated := replaceFlow(t, s, "sep-restated.csv", []byte(head+"2026-09-01,11,USD,Compute,aws,acct-1\n"))

	var detail ImportDetail
	s.json(t, http.MethodGet, "/api/v1/imports/"+first.ID, nil, http.StatusOK, &detail)
	byMonth := map[string][]ImportReplacement{}
	for _, p := range detail.Partitions {
		byMonth[p.BillingPeriodStart.String()] = p.ReplacedBy
	}
	want := ImportReplacement{ImportID: restated, SourceName: "sep-restated.csv", Records: 1}
	if len(byMonth["2026-08-01"]) != 0 || len(byMonth["2026-09-01"]) != 1 || byMonth["2026-09-01"][0] != want {
		t.Fatalf("got partitions %+v", detail.Partitions)
	}
}

func TestChangedRowsDownloadHasAllChangedRows(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	head := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n"
	var before, after strings.Builder
	before.WriteString(head)
	after.WriteString(head)
	// A credit and an amount below one cent stay plain numbers at full precision.
	before.WriteString("2026-09-01,-5.001,USD,Compute,aws,acct-1\n")
	after.WriteString("2026-09-01,-5.004,USD,Compute,aws,acct-1\n")
	for day := 2; day <= 25; day++ {
		fmt.Fprintf(&before, "2026-09-%02d,10,USD,Compute,aws,acct-1\n", day)
		fmt.Fprintf(&after, "2026-09-%02d,12,USD,Compute,aws,acct-1\n", day)
	}
	importFlow(t, s, "sep.csv", []byte(before.String()))
	body, ct := multipartBody(t, "sep-restated.csv", []byte(after.String()))
	var received ReceiveResult
	if rec := s.do(t, http.MethodPost, "/api/v1/imports", ct, body); json.Unmarshal(rec.Body.Bytes(), &received) != nil {
		t.Fatalf("upload: %s", rec.Body)
	}
	id := received.Import.ID
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/mapping", SetMappingRequest{Mapping: *received.Import.Mapping}, http.StatusOK, nil)
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/validate", nil, http.StatusAccepted, &accepted)
	s.waitJob(t, accepted.Job.ID)

	rec := s.do(t, http.MethodGet, "/api/v1/imports/"+id+"/changed.csv", "", nil)
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if rec.Code != http.StatusOK || len(lines) != 26 || lines[0] != "source_file,source_row,charge_date,service,currency,cost,cost_before" ||
		lines[1] != "sep-restated.csv,2,2026-09-01,Compute,USD,-5.0040000000,-5.0010000000" || !strings.Contains(rec.Header().Get("Content-Disposition"), "sep-restated-changed.csv") {
		t.Fatalf("got %d with %d lines: %s", rec.Code, len(lines), rec.Body)
	}
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/cancel", nil, http.StatusOK, nil)
	decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/imports/"+id+"/changed.csv", "", nil), http.StatusConflict)
}

func TestWorkspaceGivesAPathExampleOnlyForLocalPaths(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder")
	}
	var ws Workspace
	newTestServer(t, fstest.MapFS{}, true).json(t, http.MethodGet, "/api/v1/workspace", nil, http.StatusOK, &ws)
	if ws.PathExample != filepath.Join(home, "billing", "2026-09.csv") {
		t.Fatalf("got path example %q", ws.PathExample)
	}
	var remote Workspace
	newTestServer(t, fstest.MapFS{}, false).json(t, http.MethodGet, "/api/v1/workspace", nil, http.StatusOK, &remote)
	if remote.PathExample != "" {
		t.Fatalf("got path example %q without local paths", remote.PathExample)
	}
}
