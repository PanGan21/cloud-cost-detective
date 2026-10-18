package api

import (
	"encoding/json"
	"net/http"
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
	// One row is the same as before, but the replace writes it again, so nothing is skipped.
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
