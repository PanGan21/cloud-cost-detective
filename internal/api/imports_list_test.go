package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// An import whose records a later import replaced in full is replaced. The list of all imports leaves out the
// cancelled imports of a fetch, and the imports of the connection keep them.
func TestImportListShowsReplacedAndHidesCancelledFetches(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	first := importFlow(t, s, "first.csv", []byte(billingCSV))
	restated := strings.NewReplacer("10.00", "11.00", "5.50", "6.00").Replace(billingCSV)
	body, ct := multipartBody(t, "second.csv", []byte(restated))
	var received ReceiveResult
	if err := json.Unmarshal(s.do(t, http.MethodPost, "/api/v1/imports", ct, body).Body.Bytes(), &received); err != nil {
		t.Fatal(err)
	}
	id := received.Import.ID
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/mapping", SetMappingRequest{Mapping: *received.Import.Mapping}, http.StatusOK, nil)
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/validate", nil, http.StatusAccepted, &accepted)
	s.waitJob(t, accepted.Job.ID)
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/commit", CommitRequest{ConflictChoice: domain.ConflictReplace}, http.StatusAccepted, &accepted)
	s.waitJob(t, accepted.Job.ID)

	ctx := context.Background()
	in := ingest.New(s.store)
	p := filepath.Join(t.TempDir(), "fetch.csv")
	if err := os.WriteFile(p, []byte(strings.Replace(billingCSV, "acct-1", "acct-2", -1)), 0o600); err != nil {
		t.Fatal(err)
	}
	fetched, err := in.ReceiveFetched(ctx, storage.ImportOrigin{ConnectionID: "c1", Connector: "fake_billing"}, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Cancel(ctx, fetched.Import.ID, "Another connection has the month."); err != nil {
		t.Fatal(err)
	}

	states := func(path string) map[string]string {
		var list ImportList
		s.json(t, http.MethodGet, path, nil, http.StatusOK, &list)
		out := map[string]string{}
		for _, i := range list.Imports {
			out[i.ID] = string(i.State)
			if i.Replaced {
				out[i.ID] += ", replaced"
			}
		}
		return out
	}
	all := states("/api/v1/imports")
	if len(all) != 2 || all[first.ID] != "committed, replaced" || all[id] != "committed" {
		t.Fatalf("got %v", all)
	}
	if got := states("/api/v1/imports?connection=c1"); got[fetched.Import.ID] != "cancelled" {
		t.Fatalf("the imports of the connection must keep the cancelled import: got %v", got)
	}
}
