package awsexport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// now is the start of the fetches of the tests. With history_months 3, the watched months are August to
// November 2026. The golden FOCUS export has July to October.
var now = time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

const secretMarker = "SECRETMARKERwJalrXUtnFEMI"

func month(m time.Month) time.Time { return time.Date(2026, m, 1, 0, 0, 0, 0, time.UTC) }

// setup starts the fake S3 server and returns a connector that sends its requests to it, with short waits, and
// its log. The AWS sign-in reads only test files.
func setup(t *testing.T) (*Connector, *fakes.S3, *bytes.Buffer) {
	t.Helper()
	fakes.AWSHome(t, "", "")
	s := fakes.NewS3(t)
	var logs bytes.Buffer
	c := New(slog.New(slog.NewTextHandler(&logs, nil)))
	c.endpoint = s.Server.URL
	c.waits = []time.Duration{time.Millisecond, time.Millisecond}
	return c, s, &logs
}

// connection is an access key connection to an export of the fake bucket.
func connection(t *testing.T, export string, fields map[string]any) connectors.Connection {
	t.Helper()
	config := map[string]any{
		"bucket": fakes.S3Bucket, "prefix": "billing", "export": export, "region": "us-east-1",
		"auth": "access_key", "access_key_id": "AKIDEXAMPLE",
	}
	maps.Copy(config, fields)
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "AWS billing", Config: b, Secret: secretMarker}
}

func fetch(t *testing.T, c *Connector, conn connectors.Connection, state json.RawMessage) (connectors.FetchResult, error) {
	t.Helper()
	return c.Fetch(context.Background(), conn, connectors.FetchRequest{To: now, State: state, Dir: t.TempDir()})
}

func mustFetch(t *testing.T, c *Connector, conn connectors.Connection, state json.RawMessage) connectors.FetchResult {
	t.Helper()
	res, err := fetch(t, c, conn, state)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	return res
}

// months returns the billing months of the files of a fetch.
func months(res connectors.FetchResult) []string {
	var out []string
	for _, f := range res.Files {
		out = append(out, billing.MonthKey(f.Month))
	}
	return out
}

// files returns the names of the files in the folder of a month.
func files(t *testing.T, f connectors.SourceFile) []string {
	t.Helper()
	entries, err := os.ReadDir(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func wantError(t *testing.T, err error, text, fix string) {
	t.Helper()
	e, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("want the error %q, got %v", text, err)
	}
	if e.Detail != text || (fix != "" && e.Fix != fix) {
		t.Fatalf("want %q with the fix %q, got %q with the fix %q", text, fix, e.Detail, e.Fix)
	}
}

func TestFetchReadsTheWatchedMonthsOfAFOCUSExport(t *testing.T) {
	c, s, logs := setup(t)
	res := mustFetch(t, c, connection(t, "ccd-focus", nil), nil)
	if got := months(res); !slices.Equal(got, []string{"2026-08", "2026-09", "2026-10"}) {
		t.Fatalf("months %v", got)
	}
	if len(res.Notes) != 0 {
		t.Fatalf("notes %v", res.Notes)
	}
	if !res.From.Equal(month(time.August)) {
		t.Fatalf("from %v", res.From)
	}
	for _, f := range res.Files {
		if f.Kind != domain.KindBilling || f.Rows != -1 || f.Profile != "generic" || f.TimeZone != "UTC" {
			t.Fatalf("file %+v", f)
		}
		if filepath.Base(f.Path) != billing.MonthKey(f.Month) {
			t.Fatalf("folder %s", f.Path)
		}
		dataDir := "billing/ccd-focus/data/BILLING_PERIOD=" + billing.MonthKey(f.Month) + "/"
		want := s.Keys(dataDir)
		got := files(t, f)
		if len(got) != len(want) {
			t.Fatalf("%s: files %v, want %v", f.Path, got, want)
		}
		for _, key := range want {
			b, err := os.ReadFile(filepath.Join(f.Path, filepath.Base(key)))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b, s.Object(key)) {
				t.Fatalf("%s: the bytes changed", key)
			}
		}
	}
	state, err := billing.DecodeState(res.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Months) != 3 {
		t.Fatalf("state %+v", state)
	}
	key := "billing/ccd-focus/metadata/BILLING_PERIOD=2026-10/ccd-focus-Manifest.json"
	if it, _ := state.Get(month(time.October)); it.Check["key"] != key || it.Check["etag"] != s.ETag(key) {
		t.Fatalf("state of October %+v", it)
	}
	for _, r := range s.Requests() {
		if r.Operation == "GetObject" && r.IfMatch == "" {
			t.Fatalf("a GetObject without If-Match: %s", r.Path)
		}
		if strings.Contains(r.Authorization, secretMarker) {
			t.Fatal("a request has the secret in a header")
		}
		if !strings.Contains(r.Authorization, "Credential=AKIDEXAMPLE/") {
			t.Fatalf("the request is not signed with the access key: %s", r.Path)
		}
	}
	if strings.Contains(logs.String(), secretMarker) {
		t.Fatal("the log has the secret")
	}
}

func TestSecondFetchWithNoChangeSendsOnlyLists(t *testing.T) {
	c, s, _ := setup(t)
	conn := connection(t, "ccd-focus", nil)
	first := mustFetch(t, c, conn, nil)
	s.ClearRequests()
	second := mustFetch(t, c, conn, first.State)
	if len(second.Files) != 0 || len(second.Notes) != 0 {
		t.Fatalf("second fetch: %+v", second)
	}
	if string(second.State) != string(first.State) {
		t.Fatalf("state changed: %s", second.State)
	}
	if ops := s.Operations(); len(ops) != 1 || !ops["GET ListObjectsV2"] {
		t.Fatalf("operations %v", ops)
	}
	if n := len(s.Requests()); n != 2 {
		t.Fatalf("want 2 list requests, got %d", n)
	}
}

func TestChangedManifestReadsTheMonthAgain(t *testing.T) {
	c, s, _ := setup(t)
	conn := connection(t, "ccd-focus", nil)
	first := mustFetch(t, c, conn, nil)
	key := "billing/ccd-focus/metadata/BILLING_PERIOD=2026-09/ccd-focus-Manifest.json"
	s.SetObject(key, append(s.Object(key), '\n'), fakes.S3Modified.Add(time.Hour))
	res := mustFetch(t, c, conn, first.State)
	if got := months(res); !slices.Equal(got, []string{"2026-09"}) {
		t.Fatalf("months %v", got)
	}
	state, _ := billing.DecodeState(res.State)
	if it, _ := state.Get(month(time.September)); it.Check["etag"] != s.ETag(key) {
		t.Fatalf("state %+v", it)
	}

	// The same bytes with a new ETag read the month again. The fetch then compares the fingerprint.
	s.Touch(key, fakes.S3Modified.Add(2*time.Hour))
	if got := months(mustFetch(t, c, conn, res.State)); !slices.Equal(got, []string{"2026-09"}) {
		t.Fatalf("months after a new ETag %v", got)
	}
}

func TestFormatsGiveTheirProfiles(t *testing.T) {
	cases := []struct {
		export, profile string
		files           []string
	}{
		{"ccd-focus-parquet", "generic", []string{"ccd-focus-parquet-00001.snappy.parquet"}},
		{"ccd-focus-10", "generic", []string{"ccd-focus-10-00001.csv.gz"}},
		{"ccd-cur2", "aws-cur-2", []string{"ccd-cur2-00001.csv.gz"}},
		{"ccd-legacy", "aws-cur", []string{"ccd-legacy-1.csv.gz"}},
	}
	for _, tc := range cases {
		t.Run(tc.export, func(t *testing.T) {
			c, s, _ := setup(t)
			res := mustFetch(t, c, connection(t, tc.export, nil), nil)
			last := res.Files[len(res.Files)-1]
			if !last.Month.Equal(month(time.October)) || last.Profile != tc.profile {
				t.Fatalf("file %+v", last)
			}
			if got := files(t, last); !slices.Equal(got, tc.files) {
				t.Fatalf("files %v", got)
			}
			if tc.export != "ccd-legacy" {
				return
			}
			// The manifest of the date folder names the newest assembly. The older assembly is not read.
			b, err := os.ReadFile(filepath.Join(last.Path, "ccd-legacy-1.csv.gz"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b, s.Object("billing/ccd-legacy/20261001-20261101/a1b2c3d4-1111-2222-3333-444455556666/ccd-legacy-1.csv.gz")) {
				t.Fatal("the fetch read another assembly")
			}
			if got := months(res); !slices.Equal(got, []string{"2026-09", "2026-10"}) {
				t.Fatalf("months %v", got)
			}
		})
	}
}

func TestNoDataBeforeNote(t *testing.T) {
	c, _, _ := setup(t)
	res := mustFetch(t, c, connection(t, "ccd-cur2", nil), nil)
	if !slices.Equal(res.Notes, []string{"The export has no data before October 2026. Import older months as files."}) {
		t.Fatalf("notes %v", res.Notes)
	}
	// Only the first fetch gives the note.
	again, err := c.Fetch(context.Background(), connection(t, "ccd-cur2", nil), connectors.FetchRequest{From: now, To: now, State: res.State, Dir: t.TempDir()})
	if err != nil || len(again.Notes) != 0 {
		t.Fatalf("second fetch: %v %v", again.Notes, err)
	}
}

func TestExportWithNoFilesYet(t *testing.T) {
	c, _, _ := setup(t)
	res := mustFetch(t, c, connection(t, "ccd-later", nil), nil)
	if len(res.Files) != 0 || !slices.Equal(res.Notes, []string{noFilesNote}) {
		t.Fatalf("result %+v", res)
	}
}

func TestOverwriteDuringTheReadDropsTheMonth(t *testing.T) {
	const (
		manifest = "billing/ccd-focus/metadata/BILLING_PERIOD=2026-10/ccd-focus-Manifest.json"
		data1    = "billing/ccd-focus/data/BILLING_PERIOD=2026-10/ccd-focus-00001.csv.gz"
		data2    = "billing/ccd-focus/data/BILLING_PERIOD=2026-10/ccd-focus-00002.csv.gz"
	)
	cases := []struct {
		name   string
		script func(s *fakes.S3)
	}{
		{"a data file newer than the manifest", func(s *fakes.S3) { s.Touch(data2, fakes.S3Modified.Add(time.Hour)) }},
		{"a 412 answer to If-Match", func(s *fakes.S3) {
			s.AfterGet(data1, func(s *fakes.S3) { s.SetObject(data2, []byte("new"), fakes.S3Modified) })
		}},
		{"a changed manifest", func(s *fakes.S3) {
			s.AfterGet(data2, func(s *fakes.S3) { s.Touch(manifest, fakes.S3Modified.Add(time.Hour)) })
		}},
		{"a missing data file", func(s *fakes.S3) { s.RemoveObject(data2) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, s, _ := setup(t)
			tc.script(s)
			res := mustFetch(t, c, connection(t, "ccd-focus", nil), nil)
			if got := months(res); !slices.Equal(got, []string{"2026-08", "2026-09"}) {
				t.Fatalf("months %v", got)
			}
			if !slices.Equal(res.Notes, []string{"AWS changed October 2026 during the fetch. The next fetch reads it."}) {
				t.Fatalf("notes %v", res.Notes)
			}
			state, _ := billing.DecodeState(res.State)
			if _, ok := state.Get(month(time.October)); ok {
				t.Fatal("the state has the dropped month")
			}
			dir := filepath.Dir(res.Files[0].Path)
			if _, err := os.Stat(filepath.Join(dir, "2026-10")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the folder of the dropped month stays: %v", err)
			}
		})
	}
}

func TestFetchFailures(t *testing.T) {
	region := func(code string, status int) *fakes.S3Failure {
		return &fakes.S3Failure{Status: status, Code: code, Header: map[string][]string{"X-Amz-Bucket-Region": {"eu-west-1"}}}
	}
	cases := []struct {
		name      string
		export    string
		failure   *fakes.S3Failure
		text, fix string
	}{
		{"403", "ccd-focus", &fakes.S3Failure{Status: 403, Code: "AccessDenied"},
			"AWS refused the list of s3://my-billing/billing/ccd-focus/ (403).", "Give this identity the read policy. Select Show the policy, then apply it."},
		{"no bucket", "ccd-focus", &fakes.S3Failure{Status: 404, Code: "NoSuchBucket"}, "The bucket my-billing does not exist.", "Check the name of the bucket."},
		{"301", "ccd-focus", region("PermanentRedirect", 301), "The bucket my-billing is in eu-west-1.", "Change the region to eu-west-1."},
		{"400 region", "ccd-focus", region("AuthorizationHeaderMalformed", 400), "The bucket my-billing is in eu-west-1.", "Change the region to eu-west-1."},
		{"access key", "ccd-focus", &fakes.S3Failure{Status: 403, Code: "InvalidAccessKeyId"}, "AWS refused the access key.", "Check the access key ID and the secret access key."},
		{"signature", "ccd-focus", &fakes.S3Failure{Status: 403, Code: "SignatureDoesNotMatch"}, "AWS refused the access key.", ""},
		{"503", "ccd-focus", &fakes.S3Failure{Status: 503, Code: "SlowDown"}, "AWS had an error (503).", "Try again later."},
		{"ZIP", "ccd-zip", nil, "The Cost and Usage Report uses ZIP files.", "Create a FOCUS export. Select How to create the export, then do the steps."},
		{"Athena", "ccd-athena", nil, "The Cost and Usage Report uses the Parquet form for Athena.", "Create a FOCUS export. Select How to create the export, then do the steps."},
		{"create-new mode", "ccd-new", nil, "The export makes new files at each update.", "Edit the export and select Overwrite existing data export file."},
		{"outside", "ccd-outside", nil, "The manifest of October 2026 names a file outside the export.", "Report this problem."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, s, _ := setup(t)
			s.FailAll(tc.failure)
			res, err := fetch(t, c, connection(t, tc.export, nil), nil)
			wantError(t, err, tc.text, tc.fix)
			if len(res.Files) != 0 {
				t.Fatalf("files %+v", res.Files)
			}
		})
	}
}

func TestRetryAfter503(t *testing.T) {
	c, s, _ := setup(t)
	s.FailNext(fakes.S3Failure{Status: 503, Code: "SlowDown"})
	res := mustFetch(t, c, connection(t, "ccd-focus", nil), nil)
	if len(res.Files) != 3 {
		t.Fatalf("files %+v", res.Files)
	}
}

func TestPagesOfTheList(t *testing.T) {
	c, s, _ := setup(t)
	s.SetPageSize(1)
	res := mustFetch(t, c, connection(t, "ccd-focus", nil), nil)
	if got := months(res); !slices.Equal(got, []string{"2026-08", "2026-09", "2026-10"}) {
		t.Fatalf("months %v", got)
	}
	tokens := 0
	for _, r := range s.Requests() {
		if r.Query.Get("continuation-token") != "" {
			tokens++
		}
	}
	if tokens == 0 {
		t.Fatal("no request used a continuation token")
	}
}

func TestSizeLimitStopsAtAWholeMonth(t *testing.T) {
	c, s, _ := setup(t)
	var aug int64
	for _, k := range s.Keys("billing/ccd-focus/data/BILLING_PERIOD=2026-08/") {
		aug += int64(len(s.Object(k)))
	}
	c.maxBytes = aug
	res := mustFetch(t, c, connection(t, "ccd-focus", nil), nil)
	if got := months(res); !slices.Equal(got, []string{"2026-08"}) {
		t.Fatalf("months %v", got)
	}
	if !slices.Equal(res.Notes, []string{"The fetch continues at the next run."}) {
		t.Fatalf("notes %v", res.Notes)
	}
	state, _ := billing.DecodeState(res.State)
	if len(state.Months) != 1 {
		t.Fatalf("state %+v", state)
	}
	// The next fetch continues with the next month.
	c.maxBytes = billing.MaxBytes
	if got := months(mustFetch(t, c, connection(t, "ccd-focus", nil), res.State)); !slices.Equal(got, []string{"2026-09", "2026-10"}) {
		t.Fatalf("next fetch: months %v", got)
	}

	c.maxBytes = aug - 1
	_, err := fetch(t, c, connection(t, "ccd-focus", nil), nil)
	wantError(t, err, "One month of the export has more than 10 GB.", "Use the Parquet format for the export. If the problem stays, report it.")
}

func TestTimeLimitStopsAtAWholeMonth(t *testing.T) {
	c, s, _ := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	// The read of September ends after the time limit.
	s.AfterGet("billing/ccd-focus/data/BILLING_PERIOD=2026-09/ccd-focus-00001.csv.gz", func(*fakes.S3) { <-ctx.Done() })
	dir := t.TempDir()
	res, err := c.Fetch(ctx, connection(t, "ccd-focus", nil), connectors.FetchRequest{To: now, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := months(res); !slices.Equal(got, []string{"2026-08"}) {
		t.Fatalf("months %v", got)
	}
	if !slices.Equal(res.Notes, []string{"The fetch continues at the next run."}) {
		t.Fatalf("notes %v", res.Notes)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-09")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the files of September stay: %v", err)
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel2()
	s.AfterGet("billing/ccd-focus/data/BILLING_PERIOD=2026-08/ccd-focus-00001.csv.gz", func(*fakes.S3) { <-ctx2.Done() })
	_, err = c.Fetch(ctx2, connection(t, "ccd-focus", nil), connectors.FetchRequest{To: now, Dir: t.TempDir()})
	wantError(t, err, "One month took more than 60 minutes.", "Fetch again when the network is faster.")
}

func TestCancelDeletesTheFiles(t *testing.T) {
	c, s, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.AfterGet("billing/ccd-focus/data/BILLING_PERIOD=2026-09/ccd-focus-00001.csv.gz", func(*fakes.S3) { cancel() })
	dir := t.TempDir()
	_, err := c.Fetch(ctx, connection(t, "ccd-focus", nil), connectors.FetchRequest{To: now, Dir: dir})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want a cancel, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files stay: %v", entries)
	}
}
