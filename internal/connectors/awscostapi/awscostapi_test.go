package awscostapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var update = flag.Bool("update", false, "write the golden files")

// now is the start of the fetches of the tests. With history_months 3, the watched months are August to
// November 2026.
var now = time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

const secretMarker = "SECRETMARKERwJalrXUtnFEMI"

func month(m time.Month) time.Time { return time.Date(2026, m, 1, 0, 0, 0, 0, time.UTC) }

func setup(t *testing.T) (*Connector, *fakes.CostExplorer, *bytes.Buffer) {
	t.Helper()
	fakes.AWSHome(t, "", "")
	ce := fakes.NewCostExplorer(t)
	var logs bytes.Buffer
	c := New(slog.New(slog.NewTextHandler(&logs, nil)))
	c.endpoint = ce.Server.URL
	c.waits = []time.Duration{time.Millisecond, time.Millisecond}
	c.now = func() time.Time { return now }
	return c, ce, &logs
}

func connection(t *testing.T, fields map[string]any) connectors.Connection {
	t.Helper()
	config := map[string]any{"payer_account_id": "111122223333", "auth": "access_key", "access_key_id": "AKIDEXAMPLE"}
	maps.Copy(config, fields)
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "AWS cost totals", Config: b, Secret: secretMarker}
}

// noHolder is the Holder of a workspace with no other import.
func noHolder(context.Context, string, string, time.Time) (string, error) { return "", nil }

func fetch(t *testing.T, c *Connector, state json.RawMessage, from time.Time, holder func(context.Context, string, string, time.Time) (string, error)) (connectors.FetchResult, error) {
	t.Helper()
	return c.Fetch(context.Background(), connection(t, nil), connectors.FetchRequest{From: from, To: now, State: state, Dir: t.TempDir(), Holder: holder})
}

func months(res connectors.FetchResult) []string {
	var out []string
	for _, f := range res.Files {
		out = append(out, billing.MonthKey(f.Month))
	}
	return out
}

func gunzip(t *testing.T, p string) []byte {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func wantError(t *testing.T, err error, text, fix string) {
	t.Helper()
	e, ok := domain.AsError(err)
	if !ok || e.Detail != text || e.Fix != fix {
		t.Fatalf("want %q with the fix %q, got %v", text, fix, err)
	}
}

// A watched month with no totals gives a note, so that "No new data" has a reason.
func TestFetchNotesAMonthWithNoTotals(t *testing.T) {
	c, ce, _ := setup(t)
	ce.SetGroups(nil)
	res, err := fetch(t, c, nil, time.Time{}, noHolder)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || !slices.Contains(res.Notes, "Cost Explorer has no totals for August 2026.") {
		t.Fatalf("files %+v, notes %q", res.Files, res.Notes)
	}
}

func TestFetchWritesTheGoldenFiles(t *testing.T) {
	c, ce, logs := setup(t)
	res, err := fetch(t, c, nil, time.Time{}, noHolder)
	if err != nil {
		t.Fatal(err)
	}
	if got := months(res); !slices.Equal(got, []string{"2026-08", "2026-09", "2026-10", "2026-11"}) {
		t.Fatalf("months %v", got)
	}
	wantCostNote(t, ce, logs, res.Notes, 8)
	for _, f := range res.Files {
		if f.Kind != domain.KindBilling || f.Profile != "generic" || f.TimeZone != "UTC" || f.Rows <= 0 {
			t.Fatalf("file %+v", f)
		}
		golden := filepath.Join("testdata", billing.MonthKey(f.Month)+".csv")
		got := gunzip(t, f.Path)
		if *update {
			if err := os.WriteFile(golden, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs:\n%s", golden, got)
		}
	}
	// The current month ends at the current UTC day.
	reqs := ce.Requests()
	last := reqs[len(reqs)-1]
	if last.Start != "2026-11-01" || last.End != "2026-11-20" {
		t.Fatalf("last request %+v", last)
	}
	for _, r := range reqs {
		if r.Method != http.MethodPost || r.Path != "/" || r.Granularity != "DAILY" || r.HasFilter ||
			!slices.Equal(r.Metrics, []string{"UnblendedCost", "AmortizedCost"}) ||
			!slices.Equal(r.GroupBy, []string{"DIMENSION:SERVICE", "DIMENSION:LINKED_ACCOUNT"}) {
			t.Fatalf("request %+v", r)
		}
		if strings.Contains(r.Authorization, secretMarker) || !strings.Contains(r.Authorization, "Credential=AKIDEXAMPLE/") ||
			!strings.Contains(r.Authorization, "/us-east-1/ce/") {
			t.Fatalf("authorization %s", r.Authorization)
		}
	}
	if strings.Contains(logs.String(), secretMarker) {
		t.Fatal("the log has the secret")
	}
}

func TestLaterFetchReadsTheCurrentAndThePreviousMonth(t *testing.T) {
	c, ce, _ := setup(t)
	first, err := fetch(t, c, nil, time.Time{}, noHolder)
	if err != nil {
		t.Fatal(err)
	}
	ce.ClearRequests()
	second, err := fetch(t, c, first.State, now.Add(-24*time.Hour), noHolder)
	if err != nil {
		t.Fatal(err)
	}
	if got := months(second); !slices.Equal(got, []string{"2026-10", "2026-11"}) {
		t.Fatalf("months %v", got)
	}
	// The same totals give the same bytes, so the fingerprint finds them.
	for i, f := range second.Files {
		if !bytes.Equal(gunzip(t, f.Path), gunzip(t, first.Files[i+2].Path)) {
			t.Fatalf("%s: other bytes for the same totals", f.Path)
		}
	}
	if got := distinct(ce.Requests()); len(got) != 4 {
		t.Fatalf("want 4 different requests, got %d: %v", len(got), ce.Requests())
	}
}

// wantCostNote checks that the only note gives the requests that the server got, at least min. On a busy computer
// the SDK can send a request again after a broken connection, and AWS bills that request too.
func wantCostNote(t *testing.T, ce *fakes.CostExplorer, logs *bytes.Buffer, notes []string, min int) {
	t.Helper()
	sent := len(ce.Requests())
	want := fmt.Sprintf("The fetch sent %d requests to Cost Explorer. AWS bills about 0.01 USD for each request.", sent)
	if sent < min || !slices.Equal(notes, []string{want}) {
		t.Fatalf("notes %v, server got %d requests (at least %d): %v\nlog:\n%s", notes, sent, min, ce.Requests(), logs)
	}
}

// distinct gives the different requests. On a busy computer the SDK can send a request again after a broken
// connection, so a test of the months and the pages counts each request one time.
func distinct(reqs []fakes.CostExplorerRequest) []string {
	var out []string
	for _, r := range reqs {
		key := r.Start + " " + r.End + " " + r.PageToken
		if !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

func TestFirstUTCDayDoesNotReadTheCurrentMonth(t *testing.T) {
	c, ce, _ := setup(t)
	day1 := time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	res, err := c.Fetch(context.Background(), connection(t, map[string]any{"history_months": 0}), connectors.FetchRequest{To: day1, Dir: t.TempDir(), Holder: noHolder})
	if err != nil {
		t.Fatal(err)
	}
	if got := months(res); !slices.Equal(got, []string{"2026-11"}) {
		t.Fatalf("months %v", got)
	}
	for _, r := range ce.Requests() {
		if r.Start >= "2026-12-01" || r.End > "2026-12-01" {
			t.Fatalf("a request for December: %+v", r)
		}
	}
}

func TestHeldMonths(t *testing.T) {
	c, ce, _ := setup(t)
	held := func(_ context.Context, provider, account string, m time.Time) (string, error) {
		if provider != "AWS" || account != "111122223333" {
			t.Errorf("partition %s %s", provider, account)
		}
		if m.Equal(month(time.September)) {
			return "the connection AWS billing", nil
		}
		return "", nil
	}
	res, err := fetch(t, c, nil, time.Time{}, held)
	if err != nil {
		t.Fatal(err)
	}
	if got := months(res); !slices.Equal(got, []string{"2026-08", "2026-10", "2026-11"}) {
		t.Fatalf("months %v", got)
	}
	if res.Notes[0] != "The quick start skips September 2026, because the connection AWS billing has it." {
		t.Fatalf("notes %v", res.Notes)
	}
	for _, r := range ce.Requests() {
		if strings.HasPrefix(r.Start, "2026-09") {
			t.Fatalf("a request for a held month: %+v", r)
		}
	}

	ce.ClearRequests()
	all := func(context.Context, string, string, time.Time) (string, error) {
		return "the connection AWS billing", nil
	}
	empty := res.State
	read := imported(t, res.State)
	res, err = fetch(t, c, nil, time.Time{}, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || res.Notes[len(res.Notes)-1] != "Other imports have all watched months. This quick start sends no requests. You can delete it." {
		t.Fatalf("result %+v", res)
	}
	if n := len(ce.Requests()); n != 0 {
		t.Fatalf("the fetch sent %d requests", n)
	}

	// Other imports hold the months that a later fetch reads, but only the quick start has August.
	recent := func(_ context.Context, _, _ string, m time.Time) (string, error) {
		if m.Equal(month(time.August)) {
			return "", nil
		}
		return "the file billing.csv", nil
	}
	res, err = fetch(t, c, read, time.Time{}, recent)
	if err != nil {
		t.Fatal(err)
	}
	want := "Other imports have the months that this quick start reads now, so it sends no requests. It keeps the totals of August 2026."
	if len(res.Files) != 0 || res.Notes[len(res.Notes)-1] != want || len(ce.Requests()) != 0 {
		t.Fatalf("result %+v", res)
	}

	// A month that the quick start read with no data has no import, so the quick start does not keep its totals.
	res, err = fetch(t, c, empty, time.Time{}, recent)
	if err != nil {
		t.Fatal(err)
	}
	if res.Notes[len(res.Notes)-1] != billing.AllHeldNote {
		t.Fatalf("result %+v", res)
	}
}

// imported gives each month of a state an import, as the fetch of the connection does for each month file.
func imported(t *testing.T, raw json.RawMessage) json.RawMessage {
	t.Helper()
	state, err := billing.DecodeState(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range state.Months {
		m, err := time.Parse("2006-01", it.Month)
		if err != nil {
			t.Fatal(err)
		}
		state.SetImport(m, "imp-"+it.Month, "fp")
	}
	out, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRequestLimitStopsAtAWholeMonth(t *testing.T) {
	c, ce, _ := setup(t)
	c.maxRequests = 5
	res, err := fetch(t, c, nil, time.Time{}, noHolder)
	if err != nil {
		t.Fatal(err)
	}
	if got := months(res); !slices.Equal(got, []string{"2026-08", "2026-09"}) {
		t.Fatalf("months %v", got)
	}
	want := []string{"The fetch continues at the next run.", "The fetch sent 5 requests to Cost Explorer. AWS bills about 0.01 USD for each request."}
	if !slices.Equal(res.Notes, want) {
		t.Fatalf("notes %v", res.Notes)
	}
	// The next fetch reads the months that the first fetch did not read.
	c.maxRequests = maxRequests
	next, err := fetch(t, c, res.State, now.Add(-time.Hour), noHolder)
	if err != nil {
		t.Fatal(err)
	}
	if got := months(next); !slices.Equal(got, []string{"2026-10", "2026-11"}) {
		t.Fatalf("next fetch: months %v", got)
	}

	ce.SetPageDays(1)
	_, err = fetch(t, c, nil, time.Time{}, noHolder)
	wantError(t, err, "One month needs more than 20 requests.", "Report this problem.")
}

func TestLimitExceededTriesAgain(t *testing.T) {
	c, ce, _ := setup(t)
	limit := fakes.CostExplorerFailure{Status: 400, Type: "LimitExceededException"}
	ce.FailNext(limit, limit)
	res, err := fetch(t, c, nil, time.Time{}, noHolder)
	if err != nil {
		t.Fatal(err)
	}
	// AWS bills each try, so the note and the request limit count the retries. On a busy computer the SDK can also
	// send a request again after a broken connection, so the note must give the requests that the server got.
	sent := len(ce.Requests())
	if note := res.Notes[len(res.Notes)-1]; sent < 10 || note != fmt.Sprintf("The fetch sent %d requests to Cost Explorer. AWS bills about 0.01 USD for each request.", sent) {
		t.Fatalf("note %q, server got %d requests", note, sent)
	}
	c.maxRequests = 2
	ce.FailNext(limit, limit)
	before := len(ce.Requests())
	_, err = fetch(t, c, nil, time.Time{}, noHolder)
	wantError(t, err, "One month needs more than 2 requests.", "Report this problem.")
	if n := len(ce.Requests()) - before; n != 2 {
		t.Fatalf("the fetch sent %d requests, want 2", n)
	}
	c.maxRequests = maxRequests
	ce.FailNext(limit, limit, limit)
	_, err = fetch(t, c, nil, time.Time{}, noHolder)
	// AWS bills the tries of a failed fetch too, so the error gives their cost.
	wantError(t, err, "Cost Explorer limits the requests now. The fetch sent 3 requests to Cost Explorer. AWS bills about 0.01 USD for each request.", "Fetch again in one hour.")
	if !connectors.IsTransient(err) {
		t.Fatal("the limit is not transient")
	}
}

func TestTest(t *testing.T) {
	cases := []struct {
		name    string
		failure *fakes.CostExplorerFailure
		want    connectors.TestLine
	}{
		{"passed", nil, connectors.TestLine{State: connectors.TestPassed, Text: "Connected to Cost Explorer. This test request costs about 0.01 USD."}},
		{"403", &fakes.CostExplorerFailure{Status: 403, Type: "AccessDeniedException"},
			connectors.TestLine{State: connectors.TestFailed, Text: "AWS refused the cost request (403).", Fix: "Give this identity the policy of this connection. Select Show the policy, then apply it."}},
		{"no data", &fakes.CostExplorerFailure{Status: 400, Type: "DataUnavailableException"},
			connectors.TestLine{State: connectors.TestWarning, Text: "Cost Explorer has no data yet.", Fix: "Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data."}},
		{"limit", &fakes.CostExplorerFailure{Status: 400, Type: "LimitExceededException"},
			connectors.TestLine{State: connectors.TestFailed, Text: "Cost Explorer limits the requests now.", Fix: "Fetch again in one hour.", Transient: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, ce, _ := setup(t)
			ce.FailAll(tc.failure)
			r, err := c.Test(context.Background(), connection(t, nil))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(r.Lines, []connectors.TestLine{tc.want}) {
				t.Fatalf("lines %+v", r.Lines)
			}
			// The test does not repeat the request, so each test costs one request.
			reqs := ce.Requests()
			if len(reqs) != 1 || reqs[0].Start != "2026-11-19" || reqs[0].End != "2026-11-20" {
				t.Fatalf("requests %+v", reqs)
			}
		})
	}
}

func TestTestOfTheFields(t *testing.T) {
	c, ce, _ := setup(t)
	r, err := c.Test(context.Background(), connection(t, map[string]any{"payer_account_id": ""}))
	if err != nil {
		t.Fatal(err)
	}
	want := connectors.TestLine{State: connectors.TestFailed, Text: "Add the ID of the management account.", Fix: "Type the ID of the management account, for example 111122223333.", Field: "payer_account_id"}
	if !slices.Equal(r.Lines, []connectors.TestLine{want}) || len(ce.Requests()) != 0 {
		t.Fatalf("lines %+v", r.Lines)
	}
}

func TestOperations(t *testing.T) {
	c, ce, _ := setup(t)
	if _, err := c.Test(context.Background(), connection(t, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t, c, nil, time.Time{}, noHolder); err != nil {
		t.Fatal(err)
	}
	got := ce.Operations()
	if len(got) != 1 || !got["POST GetCostAndUsage"] {
		t.Fatalf("operations %v", got)
	}
	for _, op := range c.AllowedOperations() {
		if !got[op.Method+" "+op.Path] {
			t.Fatalf("operations %v", got)
		}
	}
}

func openClient(t *testing.T, c *Connector) *client {
	t.Helper()
	cfg, err := ParseConfig(connection(t, nil).Config)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := c.open(context.Background(), connection(t, nil), cfg, month(time.August), now.Truncate(24*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestGuardsBlockOtherRequests(t *testing.T) {
	c, ce, logs := setup(t)
	cl := openClient(t, c)
	ctx := context.Background()
	period := &types.DateInterval{Start: aws.String("2026-09-01"), End: aws.String("2026-10-01")}
	input := func(change func(*costexplorer.GetCostAndUsageInput)) *costexplorer.GetCostAndUsageInput {
		in := &costexplorer.GetCostAndUsageInput{TimePeriod: period, Granularity: types.GranularityDaily, Metrics: slices.Clone(metrics), GroupBy: slices.Clone(groupBy)}
		change(in)
		return in
	}
	calls := map[string]func() error{
		"CreateAnomalyMonitor": func() error {
			_, err := cl.api.CreateAnomalyMonitor(ctx, &costexplorer.CreateAnomalyMonitorInput{AnomalyMonitor: &types.AnomalyMonitor{MonitorName: aws.String("x"), MonitorType: types.MonitorTypeDimensional}})
			return err
		},
		"UpdateCostAllocationTagsStatus": func() error {
			_, err := cl.api.UpdateCostAllocationTagsStatus(ctx, &costexplorer.UpdateCostAllocationTagsStatusInput{CostAllocationTagsStatus: []types.CostAllocationTagStatusEntry{{TagKey: aws.String("x"), Status: types.CostAllocationTagStatusActive}}})
			return err
		},
		"a filter": func() error {
			_, err := cl.api.GetCostAndUsage(ctx, input(func(in *costexplorer.GetCostAndUsageInput) {
				in.Filter = &types.Expression{Dimensions: &types.DimensionValues{Key: types.DimensionService, Values: []string{"x"}}}
			}))
			return err
		},
		"another GroupBy": func() error {
			_, err := cl.api.GetCostAndUsage(ctx, input(func(in *costexplorer.GetCostAndUsageInput) {
				in.GroupBy = []types.GroupDefinition{{Type: types.GroupDefinitionTypeTag, Key: aws.String("team")}}
			}))
			return err
		},
		"other metrics": func() error {
			_, err := cl.api.GetCostAndUsage(ctx, input(func(in *costexplorer.GetCostAndUsageInput) { in.Metrics = []string{"UsageQuantity"} }))
			return err
		},
		"monthly": func() error {
			_, err := cl.api.GetCostAndUsage(ctx, input(func(in *costexplorer.GetCostAndUsageInput) { in.Granularity = types.GranularityMonthly }))
			return err
		},
		"a period outside the watched months": func() error {
			_, err := cl.api.GetCostAndUsage(ctx, input(func(in *costexplorer.GetCostAndUsageInput) {
				in.TimePeriod = &types.DateInterval{Start: aws.String("2026-07-01"), End: aws.String("2026-08-01")}
			}))
			return err
		},
		"a period after the current day": func() error {
			_, err := cl.api.GetCostAndUsage(ctx, input(func(in *costexplorer.GetCostAndUsageInput) {
				in.TimePeriod = &types.DateInterval{Start: aws.String("2026-11-01"), End: aws.String("2026-12-01")}
			}))
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s: want blocked, got %v", name, err)
		}
	}
	if n := len(ce.Requests()); n != 0 {
		t.Fatalf("the fake recorded %d requests", n)
	}
	if n := strings.Count(logs.String(), "operation blocked"); n != len(calls) {
		t.Fatalf("want %d log entries, got %d", len(calls), n)
	}
}

// TestMiddlewareBlocksEachOtherOperation calls each operation of the Cost Explorer client other than
// GetCostAndUsage. Each call fails, and the fake records no request.
func TestMiddlewareBlocksEachOtherOperation(t *testing.T) {
	c, ce, _ := setup(t)
	cl := openClient(t, c)
	api := reflect.ValueOf(cl.api)
	ctxType := reflect.TypeFor[context.Context]()
	calls, blocked := 0, 0
	for i := range api.NumMethod() {
		m := api.Type().Method(i)
		mt := api.Method(i).Type()
		if m.Name == operation || mt.NumIn() != 3 || mt.In(0) != ctxType || mt.In(1).Kind() != reflect.Pointer {
			continue
		}
		in := reflect.New(mt.In(1).Elem())
		fill(in.Elem(), 0)
		out := api.Method(i).Call([]reflect.Value{reflect.ValueOf(context.Background()), in})
		err, _ := out[1].Interface().(error)
		calls++
		var invalid smithy.InvalidParamsError
		switch {
		case errors.Is(err, connectors.ErrBlocked):
			blocked++
		case !errors.As(err, &invalid):
			t.Errorf("%s: want blocked, got %v", m.Name, err)
		}
	}
	if calls < 40 || blocked < calls/2 {
		t.Fatalf("the guard blocked %d of %d operations", blocked, calls)
	}
	if n := len(ce.Requests()); n != 0 {
		t.Fatalf("the fake recorded %d requests", n)
	}
}

// fill gives each field of an input a value, so that the validation of the SDK passes for most operations and the
// guard decides.
func fill(v reflect.Value, depth int) {
	if depth > 4 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Pointer:
		if v.Type().Elem().Kind() == reflect.Struct && v.Type().Elem().PkgPath() == "time" {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), depth+1)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), depth+1)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fill(v.Field(i), depth+1)
			}
		}
	}
}

func TestTransportGuard(t *testing.T) {
	g := &transportGuard{host: host, limit: maxRequests, log: slog.New(slog.DiscardHandler), next: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	cases := []struct {
		method, url, target string
		ok                  bool
	}{
		{http.MethodPost, "https://ce.us-east-1.amazonaws.com/", target, true},
		{http.MethodPost, "https://ce.us-east-1.amazonaws.com/", "AWSInsightsIndexService.CreateAnomalyMonitor", false},
		{http.MethodGet, "https://ce.us-east-1.amazonaws.com/", target, false},
		{http.MethodPost, "https://ce.us-east-1.amazonaws.com/x", target, false},
		{http.MethodPost, "https://ce.us-east-1.amazonaws.com/?a=b", target, false},
		{http.MethodPost, "https://ce.us-west-2.amazonaws.com/", target, false},
		{http.MethodPost, "https://ce.amazonaws.com.cn/", target, false},
	}
	for _, tc := range cases {
		u, _ := url.Parse(tc.url)
		req := &http.Request{Method: tc.method, URL: u, Header: http.Header{"X-Amz-Target": {tc.target}}}
		_, err := g.RoundTrip(req)
		if (err == nil) != tc.ok {
			t.Errorf("%s %s %s: want %v, got %v", tc.method, tc.url, tc.target, tc.ok, err)
		}
	}
}

// A try that gets no response does not reach AWS, so the cost note does not count it. The limit counts it.
func TestTransportGuardCountsOnlyAnswers(t *testing.T) {
	fail := true
	g := &transportGuard{host: host, limit: 3, log: slog.New(slog.DiscardHandler), next: roundTripFunc(func(*http.Request) (*http.Response, error) {
		if fail {
			return nil, errors.New("dial tcp: lookup ce.us-east-1.amazonaws.com: no such host")
		}
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	u, _ := url.Parse("https://ce.us-east-1.amazonaws.com/")
	try := func() error {
		_, err := g.RoundTrip(&http.Request{Method: http.MethodPost, URL: u, Header: http.Header{"X-Amz-Target": {target}}})
		return err
	}
	if try() == nil {
		t.Fatal("want the error of the transport")
	}
	fail = false
	if err := try(); err != nil {
		t.Fatal(err)
	}
	if err := try(); err != nil {
		t.Fatal(err)
	}
	if err := try(); !errors.Is(err, errRequestLimit) {
		t.Fatalf("want the request limit, got %v", err)
	}
	if g.requests != 2 || g.tries != 3 {
		t.Fatalf("requests %d, tries %d", g.requests, g.tries)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestOnlyTheFixedEndpoint shows that the shared config and the AWS variables do not change the address of the requests.
func TestOnlyTheFixedEndpoint(t *testing.T) {
	config := "[profile prod]\nendpoint_url = http://127.0.0.1:1\nuse_dualstack_endpoint = true\nuse_fips_endpoint = true\n"
	fakes.AWSHome(t, config, "[prod]\naws_access_key_id = AKIDPROD\naws_secret_access_key = x\n")
	t.Setenv("AWS_ENDPOINT_URL", "http://127.0.0.1:2")
	t.Setenv("AWS_ENDPOINT_URL_COST_EXPLORER", "http://127.0.0.1:3")
	t.Setenv("AWS_REGION", "eu-west-1")
	c := New(slog.New(slog.DiscardHandler))
	c.endpoint = ""
	conn := connection(t, map[string]any{"auth": "profile", "profile": "prod"})
	cfg, _ := ParseConfig(conn.Config)
	cl, err := c.open(context.Background(), conn, cfg, month(time.August), now, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got *url.URL
	capture := func(o *costexplorer.Options) {
		o.APIOptions = append(o.APIOptions, func(s *middleware.Stack) error {
			return s.Deserialize.Add(middleware.DeserializeMiddlewareFunc("Capture", func(ctx context.Context, in middleware.DeserializeInput, next middleware.DeserializeHandler) (middleware.DeserializeOutput, middleware.Metadata, error) {
				got = in.Request.(*smithyhttp.Request).URL
				return middleware.DeserializeOutput{}, middleware.Metadata{}, errors.New("captured")
			}), middleware.After)
		})
	}
	_, _ = cl.api.GetCostAndUsage(context.Background(), &costexplorer.GetCostAndUsageInput{
		TimePeriod: &types.DateInterval{Start: aws.String("2026-09-01"), End: aws.String("2026-10-01")}, Granularity: types.GranularityDaily,
		Metrics: slices.Clone(metrics), GroupBy: slices.Clone(groupBy),
	}, capture)
	if got == nil || got.String() != "https://ce.us-east-1.amazonaws.com/" || cl.host != host {
		t.Fatalf("the request goes to %v", got)
	}
}

func TestPolicyAndSetup(t *testing.T) {
	b, err := os.ReadFile("../../../docs/permissions/aws-cost-api.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != policy {
		t.Fatal("docs/permissions/aws-cost-api.json and the policy of the setup helper differ")
	}
	var p struct {
		Statement []struct{ Action, Resource string }
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	ops := New(slog.New(slog.DiscardHandler)).AllowedOperations()
	if len(p.Statement) != len(ops) || p.Statement[0].Action != "ce:"+ops[0].Path || p.Statement[0].Resource != "*" {
		t.Fatalf("policy %+v, operations %+v", p, ops)
	}
	command := "aws iam put-user-policy --user-name USER --policy-name ccd-cost-read --policy-document file://aws-cost-api-policy.json"
	want := []connectors.SetupStep{
		{Text: "Sign in to the management account of your AWS organization. Its Cost Explorer has the cost of all accounts."},
		{Text: "Open Cost Explorer in the console one time. AWS then needs up to 24 hours to prepare the data."},
		{Text: "Give the identity of the tool the policy in aws-cost-api-policy.json. For an IAM user, use this command:", Copy: command},
		{Text: "Set Management account (payer_account_id) to the ID of the management account."},
		{Text: "Test the connection. Each test request costs about 0.01 USD."},
	}
	s := New(slog.New(slog.DiscardHandler)).Setup(nil, now)
	if !slices.Equal(s.Steps, want) || len(s.Files) != 1 || s.Files[0].Name != "aws-cost-api-policy.json" || s.Files[0].Text != policy {
		t.Fatalf("setup %+v", s)
	}
}

func TestCheck(t *testing.T) {
	c := New(slog.New(slog.DiscardHandler))
	if errs := c.Check(json.RawMessage(`{"payer_account_id":"1234"}`)); len(errs) != 1 || errs[0].Field != "payer_account_id" {
		t.Fatalf("errors %+v", errs)
	}
	if errs := c.Check(json.RawMessage(`{}`)); len(errs) != 0 {
		t.Fatalf("errors %+v", errs)
	}
	if got := c.Target(json.RawMessage(`{"payer_account_id":"111122223333"}`)); got != "Cost Explorer, account 111122223333" {
		t.Fatalf("target %s", got)
	}
}

func TestTestFailsForAnExportOfAnotherAccount(t *testing.T) {
	c, _, _ := setup(t)
	connected := connectors.TestLine{State: connectors.TestPassed, Text: "Connected to Cost Explorer. This test request costs about 0.01 USD."}
	for _, tc := range []struct {
		name  string
		other connectors.Other
		want  []connectors.TestLine
	}{
		{"same account", connectors.Other{Connector: billing.AWSExport, Name: "AWS billing", Accounts: []string{"111122223333"}}, []connectors.TestLine{connected}},
		{"export with no data", connectors.Other{Connector: billing.AWSExport, Name: "AWS billing"}, []connectors.TestLine{connected}},
		{"other account", connectors.Other{Connector: billing.AWSExport, Name: "AWS billing", Accounts: []string{"222233334444"}}, []connectors.TestLine{connected, {
			State: connectors.TestFailed, Text: "The export AWS billing has the account 222233334444, and this quick start has 111122223333.",
			Fix: "Use 222233334444, the account of the export AWS billing.", Field: "payer_account_id", Value: "222233334444",
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := connection(t, nil)
			conn.Others = func(context.Context) ([]connectors.Other, error) { return []connectors.Other{tc.other}, nil }
			r, err := c.Test(context.Background(), conn)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(r.Lines, tc.want) {
				t.Fatalf("got %+v", r.Lines)
			}
		})
	}
}
