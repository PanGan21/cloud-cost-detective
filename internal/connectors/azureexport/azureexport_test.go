package azureexport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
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
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// now is the clock of the tests: the watched months are August to November 2026.
var now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

var (
	sep = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	oct = sep.AddDate(0, 1, 0)
	nov = sep.AddDate(0, 2, 0)
)

const (
	daily     = "billing/focus-daily/"
	sepRun    = daily + "20260901-20260930/6a1b0001-0000-0000-0000-000000000001/"
	octRun1   = daily + "20261001-20261031/6a1b0002-0000-0000-0000-000000000001/"
	octRun2   = daily + "20261001-20261031/6a1b0002-0000-0000-0000-000000000002/"
	novRun    = daily + "20261101-20261130/6a1b0003-0000-0000-0000-000000000001/"
	sigValue  = "dGVzdC1zaWduYXR1cmU"
	sasParams = "sig="
)

// newConnector returns a connector for the fake storage, with the fixed clock and short waits, and its log.
func newConnector(t *testing.T, fake *fakes.AzureBlob) (*Connector, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	c := New(slog.New(slog.NewTextHandler(&logs, nil)))
	c.now = func() time.Time { return now }
	c.endpoint = func(string) url.URL { return fake.URL() }
	c.waits = []time.Duration{time.Millisecond, time.Millisecond}
	return c, &logs
}

func connection(t *testing.T, fields map[string]any, secret string) connectors.Connection {
	t.Helper()
	config := map[string]any{"account": fakes.AzureAccount, "container": fakes.AzureContainer, "folder": "billing", "export": "focus-daily"}
	for k, v := range fields {
		config[k] = v
	}
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return connectors.Connection{ID: "c1", Connector: ID, Name: "Azure billing", Config: b, Secret: secret}
}

func sasConnection(t *testing.T, fields map[string]any) connectors.Connection {
	t.Helper()
	f := map[string]any{"auth": AuthSAS}
	for k, v := range fields {
		f[k] = v
	}
	return connection(t, f, fakes.AzureSAS)
}

func test(t *testing.T, c *Connector, conn connectors.Connection) []connectors.TestLine {
	t.Helper()
	res, err := c.Test(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	return res.Lines
}

func wantLines(t *testing.T, got []connectors.TestLine, want ...connectors.TestLine) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got the lines\n%+v\nwant\n%+v", got, want)
	}
}

var connected = connectors.TestLine{State: connectors.TestPassed, Text: "Connected to the container exports in the storage account ccdbilling."}

func fetch(t *testing.T, c *Connector, conn connectors.Connection, state json.RawMessage) (connectors.FetchResult, error) {
	t.Helper()
	return c.Fetch(context.Background(), conn, connectors.FetchRequest{To: now, State: state, Dir: t.TempDir()})
}

func wantError(t *testing.T, err error, text, fix string) {
	t.Helper()
	e, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("want the error %q, got %v", text, err)
	}
	if e.Detail != text || e.Fix != fix {
		t.Errorf("want %q with the fix %q, got %q with the fix %q", text, fix, e.Detail, e.Fix)
	}
}

// files returns the names of the files in a month folder.
func files(t *testing.T, f connectors.SourceFile) []string {
	t.Helper()
	entries, err := os.ReadDir(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func dataGets(fake *fakes.AzureBlob) int {
	n := 0
	for _, r := range fake.Requests() {
		if !strings.HasSuffix(r.Path, "/manifest.json") && r.Path != "/"+fakes.AzureContainer {
			n++
		}
	}
	return n
}

func TestCheck(t *testing.T) {
	c := New(slog.Default())
	ok := []string{
		`{}`,
		`{"account":"ccdbilling","container":"exports","folder":"billing/azure","export":"focus-daily","auth":"sas","history_months":36}`,
	}
	for _, cfg := range ok {
		if errs := c.Check(json.RawMessage(cfg)); len(errs) != 0 {
			t.Errorf("%s: %+v", cfg, errs)
		}
	}
	bad := map[string]string{
		`{"account":"CCD"}`:              "account",
		`{"account":"a-b-c"}`:            "account",
		`{"container":"Ex"}`:             "container",
		`{"folder":"/billing"}`:          "folder",
		`{"folder":"billing/"}`:          "folder",
		`{"folder":"a//b"}`:              "folder",
		`{"folder":"a/../b"}`:            "folder",
		`{"export":"a/b"}`:               "export",
		`{"folder":".."}`:                "folder",
		`{"export":".."}`:                "export",
		`{"export":"."}`:                 "export",
		`{"auth":"key"}`:                 "auth",
		`{"history_months":37}`:          "history_months",
		`{"history_months":-1}`:          "history_months",
		`{"account":"x","unknown":true}`: "",
	}
	for cfg, field := range bad {
		errs := c.Check(json.RawMessage(cfg))
		if len(errs) != 1 || errs[0].Field != field {
			t.Errorf("%s: want one error of %q, got %+v", cfg, field, errs)
		}
	}
	// The texts of . and .. name the rule.
	for _, cfg := range []string{`{"folder":".."}`, `{"export":".."}`} {
		if errs := c.Check(json.RawMessage(cfg)); len(errs) != 1 || !strings.Contains(errs[0].Text, ".. (two dots)") {
			t.Errorf("%s: %+v", cfg, errs)
		}
	}
	d := c.Describe()
	if d.Group != connectors.GroupBilling || !slices.Equal(d.LocalAuth, []string{AuthAzureCLI}) || d.DefaultIntervalHours != 24 {
		t.Errorf("description: %+v", d)
	}
	if got := c.Target(json.RawMessage(`{"account":"ccdbilling","container":"exports","folder":"billing","export":"focus-daily"}`)); got != "ccdbilling/exports/billing/focus-daily" {
		t.Errorf("target %q", got)
	}
	if got := c.Target(json.RawMessage(`{"account":"ccdbilling","container":"exports","export":"focus-daily"}`)); got != "ccdbilling/exports/focus-daily" {
		t.Errorf("target with no folder %q", got)
	}
	if got := c.Target(json.RawMessage(`{"account":"","container":"","export":""}`)); got != "" {
		t.Errorf("target with empty fields %q", got)
	}
}

func TestCheckSecret(t *testing.T) {
	c := New(slog.Default())
	for _, s := range []string{fakes.AzureSAS, "?" + fakes.AzureSAS, "sv=2023-11-03&ss=bf&srt=co&sp=rl&se=2027-01-01&sig=x"} {
		if e := c.CheckSecret(s); e != nil {
			t.Errorf("%s: %+v", s, e)
		}
	}
	for s, text := range map[string]string{
		"":                                    "The secret is not a SAS token. A SAS token has the parameters sig, sp, and se.",
		"not a token":                         "The secret is not a SAS token. A SAS token has the parameters sig, sp, and se.",
		"sr=c&sp=rl&se=2027-01-01":            "The secret is not a SAS token. A SAS token has the parameters sig, sp, and se.",
		"sr=b&sp=rl&se=2027-01-01&sig=x":      "The SAS token is not for a container.",
		"ss=qt&srt=co&sp=rl&se=2027&sig=x":    "The SAS token is not for a container.",
		"%zz&sr=c&sp=rl&se=2027-01-01&sig=x":  "The secret is not a SAS token. A SAS token has the parameters sig, sp, and se.",
		"sr=c&sp=rl&se=2027-01-01&sig=secret": "",
		// Parameters that the tool sets, or that change the request, are not SAS parameters.
		"sr=c&sp=rl&se=2027-01-01&sig=x&comp=list":               "The SAS token has the parameter comp.",
		"sr=c&sp=rl&se=2027-01-01&sig=x&restype=container":       "The SAS token has the parameter restype.",
		"sr=c&sp=rl&se=2027-01-01&sig=x&prefix=other%2F":         "The SAS token has the parameter prefix.",
		"sr=c&sp=rl&se=2027-01-01&sig=x&rscd=attachment":         "The SAS token has the parameter rscd.",
		"sr=c&sp=rl&se=2027-01-01&sig=x&x-ms-version=2019-02-02": "The SAS token has the parameter x-ms-version.",
		"sr=c&sp=rl&sp=rwd&se=2027-01-01&sig=x":                  "The SAS token has the parameter sp more than one time.",
		"sr=c&sp=rl&se=2027-01-01&sig=x&%3Cb%3E=1":               "The SAS token has a parameter that is not a SAS parameter.",
		// A SAS URL of the Azure portal: the tool keeps only the query.
		"https://ccdbilling.blob.core.windows.net/exports?sr=c&sp=rl&se=2027-01-01&sig=x": "",
		"https://evil.example.com/exports?sr=c&sp=rl&se=2027-01-01&sig=x":                 "The SAS URL is not an address of Azure Blob Storage.",
	} {
		e := c.CheckSecret(s)
		switch {
		case text == "" && e != nil:
			t.Errorf("%q: %+v", s, e)
		case text != "" && (e == nil || e.Text != text):
			t.Errorf("%q: want %q, got %+v", s, text, e)
		case e != nil && strings.Contains(e.Text+e.Fix, "secret="):
			t.Errorf("%q: the text repeats the secret", s)
		}
	}
}

func TestTestOfTheSASToken(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	cases := []struct {
		name, secret string
		want         connectors.TestLine
	}{
		{"no secret", "", connectors.TestLine{State: connectors.TestFailed, Text: "Add the SAS token.", Fix: "Store the SAS token, then test again.", Field: "secret"}},
		{"write permission", "sr=c&sp=rwl&se=2027-01-01&sig=x", connectors.TestLine{State: connectors.TestFailed,
			Text: "The SAS token permits more than read and list.", Fix: "Make a SAS token with only the permissions Read and List.", Field: "secret"}},
		{"blob token", "sr=b&sp=r&se=2027-01-01&sig=x", connectors.TestLine{State: connectors.TestFailed,
			Text: "The SAS token is not for a container.", Fix: "Make a SAS token for the container exports.", Field: "secret"}},
		{"expired", "sr=c&sp=rl&se=2026-10-01T00:00:00Z&sig=x", connectors.TestLine{State: connectors.TestFailed,
			Text: "The SAS token expired on Oct 1, 2026.", Fix: "Make a new SAS token, then store it.", Field: "secret"}},
		{"stored with comp", "sr=c&sp=rl&se=2027-01-01&sig=x&comp=list", connectors.TestLine{State: connectors.TestFailed,
			Text: "The SAS token has the parameter comp.", Fix: "Paste only the SAS token from the Azure portal.", Field: "secret"}},
		{"URL of another account", "https://other.blob.core.windows.net/exports?" + fakes.AzureSAS, connectors.TestLine{State: connectors.TestFailed,
			Text: "The SAS URL is for another storage account.", Fix: "Make a SAS token for the storage account ccdbilling.", Field: "secret"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := connection(t, map[string]any{"auth": AuthSAS}, tc.secret)
			wantLines(t, test(t, c, conn), tc.want)
		})
	}
	if n := len(fake.Requests()); n != 0 {
		t.Fatalf("a SAS token that cannot work must send no request, got %d", n)
	}
}

// A pasted SAS URL of the Azure portal works: the requests get only its query.
func TestTestPassesWithASASURL(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	secret := "https://" + fakes.AzureAccount + ".blob.core.windows.net/" + fakes.AzureContainer + "?" + fakes.AzureSAS
	lines := test(t, c, connection(t, map[string]any{"auth": AuthSAS}, secret))
	if len(lines) == 0 || lines[0].State != connectors.TestPassed {
		t.Fatalf("got %+v", lines)
	}
}

func TestTestWarnsOfASASTokenThatExpiresSoon(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	secret := strings.Replace(fakes.AzureSAS, "se=2027-01-31T00%3A00%3A00Z", "se=2026-11-16", 1)
	// The fake checks the full token, so it refuses the changed token. The warning comes first.
	lines := test(t, c, connection(t, map[string]any{"auth": AuthSAS}, secret))
	want := connectors.TestLine{State: connectors.TestWarning, Text: "The SAS token expires on Nov 16, 2026.",
		Fix: "Make a new SAS token before that date, or use the Azure CLI sign-in."}
	if len(lines) == 0 || lines[0] != want {
		t.Fatalf("got %+v", lines)
	}
}

func TestTestPasses(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, logs := newConnector(t, fake)
	found := connectors.TestLine{State: connectors.TestPassed, Text: "Found a FOCUS export with 3 months: September 2026 to November 2026."}
	wantLines(t, test(t, c, sasConnection(t, nil)), connected, found)

	fakes.AzureCLI(t, false, now.Add(time.Hour))
	wantLines(t, test(t, c, connection(t, nil, "")), connected, found)
	for _, r := range fake.Requests() {
		if r.Path == "/"+fakes.AzureContainer && r.Query.Get("prefix") != daily && !strings.HasPrefix(r.Query.Get("prefix"), daily) {
			t.Errorf("a list outside the export path: %v", r.Query)
		}
	}
	if strings.Contains(logs.String(), "blocked") {
		t.Errorf("the test sent a blocked request:\n%s", logs)
	}
}

func TestTestOfTheExport(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	cases := []struct {
		export string
		want   []connectors.TestLine
	}{
		{"focus-ea", []connectors.TestLine{connected, {State: connectors.TestPassed, Text: "Found a FOCUS export with 1 month: October 2026."}}},
		{"focus-sub", []connectors.TestLine{connected, {State: connectors.TestPassed, Text: "Found a FOCUS export with 1 month: October 2026."}, {
			State: connectors.TestWarning, Text: "The export focus-sub has the scope of a subscription. Its months replace the months of the full billing account.",
			Fix: "Create the export at the scope of the billing account or the billing profile.",
		}}},
		{"actual-only", []connectors.TestLine{connected, {State: connectors.TestFailed, Text: "The export actual-only is not a FOCUS export.",
			Fix: "Create an export with the template Cost and usage (FOCUS)."}}},
		{"new-export", []connectors.TestLine{connected, {State: connectors.TestWarning, Text: noFilesYet}}},
	}
	for _, tc := range cases {
		t.Run(tc.export, func(t *testing.T) {
			wantLines(t, test(t, c, sasConnection(t, map[string]any{"export": tc.export})), tc.want...)
		})
	}
}

func TestTestOfTheFields(t *testing.T) {
	c, _ := newConnector(t, fakes.NewAzureBlob(t))
	lines := test(t, c, connection(t, map[string]any{"account": "", "container": "", "export": ""}, ""))
	wantLines(t, lines,
		connectors.TestLine{State: connectors.TestFailed, Text: "Add the storage account.", Fix: "Type the name of the storage account.", Field: "account"},
		connectors.TestLine{State: connectors.TestFailed, Text: "Add the container.", Fix: "Type the name of the container.", Field: "container"},
		connectors.TestLine{State: connectors.TestFailed, Text: "Add the name of the export.", Fix: "Type the name of the export in Cost Management.", Field: "export"},
	)
}

func TestTestOfTheAzureCLI(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, logs := newConnector(t, fake)
	fakes.NoAzureCLI(t)
	wantLines(t, test(t, c, connection(t, nil, "")), connectors.TestLine{State: connectors.TestFailed,
		Text: "The tool cannot find the az command in PATH.", Fix: "Add the folder of az to PATH in the cron job, or use a SAS token."})
	fakes.AzureCLI(t, true, time.Time{})
	wantLines(t, test(t, c, connection(t, nil, "")), connectors.TestLine{State: connectors.TestFailed,
		Text: "The Azure CLI did not give a token.", Fix: "Run az login. Then test again."})
	if strings.Contains(logs.String(), "secret-refresh-value") {
		t.Errorf("the log shows the output of az:\n%s", logs)
	}
	if len(fake.Requests()) != 0 {
		t.Errorf("no token must send no request")
	}
}

func TestTestOfTheAnswers(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	fakes.AzureCLI(t, false, now.Add(time.Hour))

	fake.SetStatus(http.StatusForbidden, "AuthorizationPermissionMismatch")
	wantLines(t, test(t, c, connection(t, nil, "")), connectors.TestLine{State: connectors.TestFailed,
		Text: "Azure refused the list of the container exports (403).",
		Fix:  "Give your account the role Storage Blob Data Reader on the container. Select Show the policy, then give the role."})
	wantLines(t, test(t, c, sasConnection(t, nil)), connectors.TestLine{State: connectors.TestFailed,
		Text: "Azure refused the list of the container exports (403).",
		Fix:  "Make a SAS token for this container with the permissions Read and List."})
	fake.SetStatus(0, "")

	wantLines(t, test(t, c, connection(t, map[string]any{"container": "other"}, "")), connectors.TestLine{State: connectors.TestFailed,
		Text: "The container other does not exist in ccdbilling.", Fix: "Check the name of the container."})

	fake.SetStatus(http.StatusServiceUnavailable, "ServerBusy")
	wantLines(t, test(t, c, connection(t, nil, "")), connectors.TestLine{State: connectors.TestFailed,
		Text: "Azure had an error (503).", Fix: "Try again later.", Transient: true})
	if n := len(fake.Requests()); n != 1+1+1+3 {
		t.Errorf("want 3 tries of the 503, got %d requests in all", n)
	}
	fake.SetStatus(0, "")
	fake.FailNext(http.StatusServiceUnavailable)
	if lines := test(t, c, connection(t, nil, "")); lines[0] != connected {
		t.Errorf("a 503 before a 200 must pass: %+v", lines)
	}
}

func TestTestOfAStorageAccountThatDoesNotExist(t *testing.T) {
	c := New(slog.Default())
	c.endpoint = func(string) url.URL { return url.URL{Scheme: "http", Host: "ccdbilling.invalid"} }
	c.waits = []time.Duration{time.Millisecond, time.Millisecond}
	c.online = func(context.Context) bool { return true }
	conn := sasConnection(t, nil)
	wantLines(t, test(t, c, conn), connectors.TestLine{State: connectors.TestFailed,
		Text: "The storage account ccdbilling does not exist.", Fix: "Check the name of the storage account."})

	// With no network, the DNS resolves no host. The text then names the network.
	c.online = func(context.Context) bool { return false }
	wantLines(t, test(t, c, conn), connectors.TestLine{State: connectors.TestFailed,
		Text: "Nothing answers at ccdbilling.invalid.", Fix: "Check the network of this computer. Then test again.", Transient: true})
}

func TestFetchReadsTheWatchedMonths(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	fakes.AzureCLI(t, false, now.Add(time.Hour))
	res, err := fetch(t, c, connection(t, nil, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 3 || !res.From.Equal(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("want 3 months from August, got %+v from %v", res.Files, res.From)
	}
	want := []struct {
		month time.Time
		files []string
		run   string
	}{
		{sep, []string{"part_0_0001.csv.gz"}, sepRun},
		// October has two runs. The newest run has two files.
		{oct, []string{"part_0_0001.csv.gz", "part_1_0001.csv.gz"}, octRun2},
		{nov, []string{"part_0_0001.csv"}, novRun},
	}
	for i, w := range want {
		f := res.Files[i]
		if f.Kind != domain.KindBilling || f.Rows != -1 || f.Profile != mappings.IDGeneric || f.TimeZone != "UTC" || !f.Month.Equal(w.month) ||
			filepath.Base(f.Path) != billing.MonthKey(w.month) {
			t.Errorf("file %d: %+v", i, f)
		}
		got := files(t, f)
		if !slices.Equal(got, w.files) {
			t.Errorf("%s: files %v, want %v", billing.MonthName(w.month), got, w.files)
		}
		for _, name := range got {
			b, err := os.ReadFile(filepath.Join(f.Path, name))
			if err != nil || !bytes.Equal(b, fake.Blob(w.run+name)) {
				t.Errorf("%s: %s does not have the bytes of the blob", billing.MonthName(w.month), name)
			}
		}
	}
	if !slices.Equal(res.Notes, []string{"The export has no data before September 2026. Import older months as files."}) {
		t.Errorf("notes %q", res.Notes)
	}
	state, err := billing.DecodeState(res.State)
	if err != nil || len(state.Months) != 3 {
		t.Fatalf("state %s, %v", res.State, err)
	}
	if it, _ := state.Get(oct); it.Check["blob"] != octRun2+"manifest.json" || it.Check["etag"] == "" {
		t.Errorf("October state: %+v", it)
	}
}

func TestFetchWithNoChangeReadsOnlyTheListAndTheManifests(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	conn := sasConnection(t, nil)
	first, err := fetch(t, c, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := len(fake.Requests())
	second, err := fetch(t, c, conn, first.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Files) != 0 || len(second.Notes) != 0 || string(second.State) != string(first.State) {
		t.Fatalf("want no files, no notes, and the same state, got %+v", second)
	}
	reqs := fake.Requests()[before:]
	for _, r := range reqs {
		if r.Path != "/"+fakes.AzureContainer && !strings.HasSuffix(r.Path, "/manifest.json") {
			t.Errorf("a fetch with no change read the data file %s", r.Path)
		}
	}

	// A new run of November replaces November only.
	fake.Touch(novRun + "manifest.json")
	third, err := fetch(t, c, conn, first.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Files) != 1 || !third.Files[0].Month.Equal(nov) {
		t.Fatalf("want November again, got %+v", third.Files)
	}
}

func TestFetchPagesTheList(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	fake.SetPageSize(2)
	c, _ := newConnector(t, fake)
	res, err := fetch(t, c, sasConnection(t, nil), nil)
	if err != nil || len(res.Files) != 3 {
		t.Fatalf("got %+v, %v", res.Files, err)
	}
	markers := 0
	for _, r := range fake.Requests() {
		if r.Query.Get("marker") != "" {
			markers++
		}
	}
	if markers == 0 {
		t.Error("the list did not use NextMarker")
	}
}

func TestFetchDropsAMonthThatChangesDuringTheRead(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	fake.AfterGet(func(name string) {
		if name == novRun+"part_0_0001.csv" {
			fake.Touch(novRun + "manifest.json")
		}
	})
	res, err := fetch(t, c, sasConnection(t, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 || !res.Files[1].Month.Equal(oct) {
		t.Fatalf("want September and October, got %+v", res.Files)
	}
	if !slices.Contains(res.Notes, "Azure changed November 2026 during the fetch. The next fetch reads it.") {
		t.Errorf("notes %q", res.Notes)
	}
	state, _ := billing.DecodeState(res.State)
	if _, ok := state.Get(nov); ok {
		t.Error("the state must not get the dropped month")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(res.Files[0].Path), "2026-11")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the files of the dropped month stay: %v", err)
	}
}

func TestFetchDropsAMonthWithADataFileThatDisappears(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	fake.AfterGet(func(name string) {
		if name == octRun2+"part_0_0001.csv.gz" {
			fake.Remove(octRun2 + "part_1_0001.csv.gz")
		}
	})
	res, err := fetch(t, c, sasConnection(t, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 || !slices.Contains(res.Notes, "Azure changed October 2026 during the fetch. The next fetch reads it.") {
		t.Fatalf("got %+v and %q", res.Files, res.Notes)
	}
}

func TestFetchStopsAtTheSizeLimit(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	sepSize := int64(len(fake.Blob(sepRun + "part_0_0001.csv.gz")))
	c.maxBytes = sepSize
	res, err := fetch(t, c, sasConnection(t, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || !res.Files[0].Month.Equal(sep) || !slices.Contains(res.Notes, billing.NoteContinues) {
		t.Fatalf("want September and the note, got %+v and %q", res.Files, res.Notes)
	}
	state, _ := billing.DecodeState(res.State)
	if len(state.Months) != 1 {
		t.Errorf("the state must have September only: %s", res.State)
	}

	c.maxBytes = sepSize - 1
	_, err = fetch(t, c, sasConnection(t, nil), nil)
	wantError(t, err, "One month of the export has more than 10 GB.", "Use the Parquet format for the export. If the problem stays, report it.")
}

func TestFetchStopsAtTheTimeLimit(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	fake.AfterGet(func(name string) {
		if name == octRun2+"part_0_0001.csv.gz" {
			fake.SetDelay(2 * time.Second)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, err := c.Fetch(ctx, sasConnection(t, nil), connectors.FetchRequest{To: now, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || !slices.Contains(res.Notes, billing.NoteContinues) {
		t.Fatalf("want September and the note, got %+v and %q", res.Files, res.Notes)
	}

	// The first month alone passes the time limit.
	fake.SetDelay(0)
	fake.AfterGet(func(name string) {
		if name == novRun+"manifest.json" {
			fake.SetDelay(2 * time.Second)
		}
	})
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	_, err = c.Fetch(ctx2, sasConnection(t, nil), connectors.FetchRequest{To: now, Dir: t.TempDir()})
	wantError(t, err, "One month took more than 60 minutes.", "Fetch again when the network is faster.")
}

func TestFetchStopsADataFileThatStalls(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	c.stall = 50 * time.Millisecond
	c.waits = nil
	// The data files come after the last manifest, November.
	fake.AfterGet(func(name string) {
		if name == novRun+"manifest.json" {
			fake.SetDelay(200 * time.Millisecond)
		}
	})
	_, err := fetch(t, c, sasConnection(t, nil), nil)
	wantError(t, err, fake.URL().Host+" did not answer in 30 seconds.", "Try again later.")
}

func TestFetchOfAnExportOfAnotherType(t *testing.T) {
	c, _ := newConnector(t, fakes.NewAzureBlob(t))
	_, err := fetch(t, c, sasConnection(t, map[string]any{"export": "actual-only"}), nil)
	wantError(t, err, "The export actual-only is not a FOCUS export.", "Create an export with the template Cost and usage (FOCUS).")

	res, err := fetch(t, c, sasConnection(t, map[string]any{"export": "new-export"}), nil)
	if err != nil || len(res.Files) != 0 || !slices.Equal(res.Notes, []string{noFilesYet}) {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestFetchOfTheLateChargesGivesTheMonth(t *testing.T) {
	// The period check of ingestion fails the month (section 5.12.2). The connector gives the month as it is.
	c, _ := newConnector(t, fakes.NewAzureBlob(t))
	res, err := fetch(t, c, sasConnection(t, map[string]any{"export": "focus-late"}), nil)
	if err != nil || len(res.Files) != 1 || !res.Files[0].Month.Equal(sep) {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestFetchRefusesAManifestWithAFileOutsideTheExport(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	var m map[string]any
	if err := json.Unmarshal(fake.Blob(novRun+"manifest.json"), &m); err != nil {
		t.Fatal(err)
	}
	m["blobs"] = []map[string]any{{"blobName": "billing/other/part_0_0001.csv", "byteCount": 10}}
	b, _ := json.Marshal(m)
	fake.Put(novRun+"manifest.json", b, fakes.AzureBlobModified)
	_, err := fetch(t, c, sasConnection(t, nil), nil)
	wantError(t, err, "The manifest of November 2026 names a file outside the export.", "Report this problem.")
}

func TestNoSASTokenInErrorsOrLogs(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, logs := newConnector(t, fake)
	conn := sasConnection(t, nil)
	var texts []string
	for _, code := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest, http.StatusServiceUnavailable} {
		fake.SetStatus(code, "ContainerNotFound")
		for _, l := range test(t, c, conn) {
			texts = append(texts, l.Text, l.Fix)
		}
		if _, err := fetch(t, c, conn, nil); err != nil {
			texts = append(texts, err.Error())
		}
	}
	fake.SetStatus(0, "")
	fake.Server.Close()
	_, err := fetch(t, c, conn, nil)
	texts = append(texts, err.Error())
	cl := c.client(conn, mustConfig(t, conn))
	_, err = cl.read(context.Background(), "other/blob")
	texts = append(texts, err.Error(), logs.String())
	for _, text := range texts {
		if strings.Contains(text, sigValue) || strings.Contains(text, sasParams) || strings.Contains(text, "se=2027") {
			t.Errorf("a text shows the SAS token: %s", text)
		}
	}
	if !strings.Contains(logs.String(), "operation blocked") {
		t.Error("the blocked request has no log entry")
	}
}

func mustConfig(t *testing.T, conn connectors.Connection) Config {
	t.Helper()
	cfg, err := ParseConfig(conn.Config)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestGuardBlocksOtherRequests(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	conn := sasConnection(t, nil)
	cl := c.client(conn, mustConfig(t, conn))
	host := fake.URL().Host
	sas := fakes.AzureSAS
	blocked := []struct{ method, url string }{
		{http.MethodPut, "/exports/" + daily + "x.csv?" + sas},
		{http.MethodDelete, "/exports/" + daily + "x.csv?" + sas},
		{http.MethodHead, "/exports/" + daily + "x.csv?" + sas},
		{http.MethodGet, "/exports/" + daily + "x.csv?comp=metadata&" + sas},
		{http.MethodGet, "/exports/" + daily + "x.csv?timeout=30&" + sas},
		{http.MethodGet, "/exports/billing/other/x.csv?" + sas},
		{http.MethodGet, "/exports/" + daily + "../other/x.csv?" + sas},
		{http.MethodGet, "/exports/" + daily + "a%2Fb?" + sas},
		{http.MethodGet, "/other/" + daily + "x.csv?" + sas},
		{http.MethodGet, "/other?restype=container&comp=list&prefix=" + daily + "&" + sas},
		{http.MethodGet, "/exports?restype=container&comp=list&prefix=billing/&" + sas},
		{http.MethodGet, "/exports?restype=container&comp=metadata&prefix=" + daily + "&" + sas},
		{http.MethodGet, "/exports?restype=container&comp=list&prefix=" + daily + "&include=metadata&" + sas},
		{http.MethodGet, "/exports?restype=container&comp=list&comp=list&prefix=" + daily + "&" + sas},
	}
	for _, b := range blocked {
		req, err := http.NewRequest(b.method, "http://"+host+b.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("x-ms-version", apiVersion)
		if _, err := cl.lists.Do(req); !errors.Is(err, connectors.ErrBlocked) {
			t.Errorf("%s %s: want blocked, got %v", b.method, b.url, err)
		}
	}
	other, _ := http.NewRequest(http.MethodGet, "http://127.0.0.2:1/exports/"+daily+"x.csv?"+sas, nil)
	if _, err := cl.files.Do(other); !errors.Is(err, connectors.ErrBlocked) {
		t.Errorf("another host: want blocked, got %v", err)
	}
	if n := len(fake.Requests()); n != 0 {
		t.Fatalf("the fake recorded %d blocked requests", n)
	}
	// The allowed forms pass.
	allowed := []string{
		"/exports?restype=container&comp=list&prefix=" + daily + "&maxresults=1&" + sas,
		"/exports/" + novRun + "manifest.json?" + sas,
	}
	for _, u := range allowed {
		req, _ := http.NewRequest(http.MethodGet, "http://"+host+u, nil)
		req.Header.Set("x-ms-version", apiVersion)
		res, err := cl.lists.Do(req)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Errorf("%s: %v %v", u, err, res)
			continue
		}
		res.Body.Close()
	}
}

func TestGuardWithTheAzureCLIPermitsNoOtherParameter(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	conn := connection(t, nil, "")
	cl := c.client(conn, mustConfig(t, conn))
	req, _ := http.NewRequest(http.MethodGet, fake.Server.URL+"/exports/"+novRun+"manifest.json?sig=x", nil)
	if _, err := cl.lists.Do(req); !errors.Is(err, connectors.ErrBlocked) {
		t.Errorf("want blocked, got %v", err)
	}
}

func TestOnlyAllowedOperations(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, logs := newConnector(t, fake)
	fakes.AzureCLI(t, false, now.Add(time.Hour))
	conn := connection(t, nil, "")
	if lines := test(t, c, conn); len(lines) != 2 {
		t.Fatalf("test: %+v", lines)
	}
	if _, err := fetch(t, c, conn, nil); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, op := range c.AllowedOperations() {
		want[op.Method+" "+op.Path] = true
	}
	got := fake.Operations()
	if len(got) != len(want) {
		t.Fatalf("operations %v, want %v", got, want)
	}
	for op := range got {
		if !want[op] {
			t.Errorf("the operation %s is not allowed", op)
		}
	}
	for _, r := range fake.Requests() {
		if r.Authorization != "Bearer "+fakes.AzureToken || r.Method != http.MethodGet {
			t.Errorf("request %s %s: %q", r.Method, r.Path, r.Authorization)
		}
	}
	if strings.Contains(logs.String(), "blocked") {
		t.Errorf("blocked requests:\n%s", logs)
	}
}

func TestMonthOf(t *testing.T) {
	cases := map[string]time.Time{
		"20261001-20261031/run/manifest.json":     oct,
		"20261101-20261130/run/manifest.json":     nov,
		"20261101-20261113/run/manifest.json":     nov,
		"20261001-20261015/run/manifest.json":     {},
		"20261015-20261031/run/manifest.json":     {},
		"20261001-20261130/run/manifest.json":     {},
		"20261001-20261031/manifest.json":         {},
		"20261001-20261031/run/x/manifest.json":   {},
		"20261001-20261031/run/manifest.json.tmp": {},
	}
	for name, want := range cases {
		got, ok := monthOf(name, nov)
		if ok != !want.IsZero() || !got.Equal(want) {
			t.Errorf("%s: got %v %v", name, got, ok)
		}
	}
}

func TestNewestManifest(t *testing.T) {
	t1 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	a, b := &manifest{}, &manifest{}
	a.RunInfo.SubmittedTime, b.RunInfo.SubmittedTime = t1, t1
	a.blob.LastModified, b.blob.LastModified = t1, t1.Add(time.Second)
	if !newer(b, a) || newer(a, b) {
		t.Error("for an equal time, the latest Last-Modified wins")
	}
	a.RunInfo.SubmittedTime = t1.Add(time.Hour)
	if !newer(a, b) {
		t.Error("the latest submittedTime wins")
	}
}

func TestScope(t *testing.T) {
	cases := map[string]string{
		"/providers/Microsoft.Billing/billingAccounts/1234567/providers/Microsoft.CostManagement/exports/focus-daily":                     "",
		"/providers/Microsoft.Billing/billingAccounts/a:b_2019-05-31/billingProfiles/AB12/providers/Microsoft.CostManagement/exports/x":   "",
		"/subscriptions/s1/providers/Microsoft.CostManagement/exports/x":                                                                  "a subscription",
		"/subscriptions/s1/resourceGroups/rg/providers/Microsoft.CostManagement/exports/x":                                                "a resource group",
		"/providers/Microsoft.Management/managementGroups/mg/providers/Microsoft.CostManagement/exports/x":                                "a management group",
		"/providers/Microsoft.Billing/billingAccounts/a/billingProfiles/p/invoiceSections/i/providers/Microsoft.CostManagement/exports/x": "an invoice section",
		"/providers/Microsoft.Billing/billingAccounts/1234567/departments/d/providers/Microsoft.CostManagement/exports/x":                 "a department",
	}
	for id, want := range cases {
		if got := scopeWords(scope(id)); got != want {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
	if got := scope("/providers/Microsoft.Billing/billingAccounts/1234567/providers/Microsoft.CostManagement/exports/focus-daily"); got != "/providers/Microsoft.Billing/billingAccounts/1234567" {
		t.Errorf("scope %q", got)
	}
}

func TestSetup(t *testing.T) {
	c := New(slog.Default())
	day := time.Date(2026, 11, 14, 22, 0, 0, 0, time.UTC)
	got := c.Setup(json.RawMessage(`{"account":"ccdbilling","container":"exports","folder":"billing","export":"focus-daily","auth":"sas"}`), day)
	want := []connectors.SetupStep{
		{Text: "Open Cost Management in the Azure portal, at the scope of your billing account. Select Exports, then Create."},
		{Text: "Select the template Cost and usage (FOCUS) and the frequency Daily export of month-to-date costs. Type the export name focus-daily."},
		{Text: "Select the storage account ccdbilling, the container exports, and the directory billing."},
		{Text: "Select the format Parquet with Snappy compression, and select Overwrite data. Select Create, then Run now."},
		{Text: "For each earlier month that you want, open the export, select Export selected dates, and select the month."},
		{
			Text: "Make a user delegation SAS token for the container with only Read and List. The token is valid for at most 7 days. For a longer time, use the Azure CLI sign-in. Use this command, then store the token as the secret:",
			Copy: "az storage container generate-sas --account-name ccdbilling --name exports --permissions rl --https-only --expiry 2026-11-21 --as-user --auth-mode login --output tsv",
		},
		{Text: "Test the connection."},
	}
	if !slices.Equal(got.Steps, want) || len(got.Files) != 0 {
		t.Fatalf("got\n%+v", got)
	}
	empty := c.Setup(json.RawMessage(`{}`), day)
	role := `az role assignment create --assignee USER --role "Storage Blob Data Reader" --scope /subscriptions/SUBSCRIPTION/resourceGroups/GROUP/providers/Microsoft.Storage/storageAccounts/ACCOUNT/blobServices/default/containers/CONTAINER`
	if empty.Steps[1].Text != "Select the template Cost and usage (FOCUS) and the frequency Daily export of month-to-date costs. Type the export name EXPORT." ||
		empty.Steps[2].Text != "Select the storage account ACCOUNT and the container CONTAINER." ||
		empty.Steps[5] != (connectors.SetupStep{Text: "Give your account the role Storage Blob Data Reader on the container. Use this command:", Copy: role}) {
		t.Fatalf("placeholders:\n%+v", empty.Steps)
	}
}

func TestTestWarnsOfAnotherConnectionOfTheSameExport(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	conn := sasConnection(t, nil)
	conn.Others = func(context.Context) ([]connectors.Other, error) {
		return []connectors.Other{
			{ID: "c2", Connector: ID, Name: "Other folder", Config: connection(t, map[string]any{"folder": "other"}, "").Config},
			{ID: "c3", Connector: ID, Name: "Azure billing 2", Config: connection(t, nil, "").Config},
		}, nil
	}
	wantLines(t, test(t, c, conn), connected,
		connectors.TestLine{State: connectors.TestPassed, Text: "Found a FOCUS export with 3 months: September 2026 to November 2026."},
		connectors.TestLine{State: connectors.TestWarning, Text: "Another connection reads the same export: Azure billing 2.", Fix: "Delete one of the two connections."})
}

func TestFetchShowsTheFileItReads(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	var messages []string
	_, err := c.Fetch(context.Background(), sasConnection(t, nil), connectors.FetchRequest{
		To: now, Dir: t.TempDir(), Progress: func(m string) { messages = append(messages, m) },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Reading Azure billing export: September 2026, file 1 of 1",
		"Reading Azure billing export: October 2026, file 1 of 2",
		"Reading Azure billing export: October 2026, file 2 of 2",
		"Reading Azure billing export: November 2026, file 1 of 1",
	}
	if !slices.Equal(messages, want) {
		t.Fatalf("got %q", messages)
	}
}

func TestFailedFetchDeletesTheEarlierMonths(t *testing.T) {
	fake := fakes.NewAzureBlob(t)
	c, _ := newConnector(t, fake)
	fake.AfterGet(func(name string) {
		if name == octRun2+"part_0_0001.csv.gz" {
			fake.SetStatus(http.StatusForbidden, "AuthorizationFailure")
		}
	})
	dir := t.TempDir()
	_, err := c.Fetch(context.Background(), sasConnection(t, nil), connectors.FetchRequest{To: now, Dir: dir})
	if err == nil {
		t.Fatal("want an error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files stay: %v", entries)
	}
}
