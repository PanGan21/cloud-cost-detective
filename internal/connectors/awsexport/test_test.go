package awsexport

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

func runTest(t *testing.T, c *Connector, conn connectors.Connection) []connectors.TestLine {
	t.Helper()
	r, err := c.Test(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	return r.Lines
}

func line(state connectors.TestState, text, fix string) connectors.TestLine {
	return connectors.TestLine{State: state, Text: text, Fix: fix}
}

func wantLines(t *testing.T, got []connectors.TestLine, want ...connectors.TestLine) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("lines\n got %+v\nwant %+v", got, want)
	}
}

var connected = line(connectors.TestPassed, "Connected to the bucket my-billing in us-east-1.", "")

func TestTestOfEachExport(t *testing.T) {
	fixFOCUS := "Create a FOCUS export. Select How to create the export, then do the steps."
	noEffective := line(connectors.TestWarning, "This export has no effective cost, so purchases are not spread.", "Create a FOCUS export to get the effective cost.")
	cases := []struct {
		export string
		want   []connectors.TestLine
	}{
		{"ccd-focus", []connectors.TestLine{connected, line(connectors.TestPassed, "Found a FOCUS export with 4 months: July 2026 to October 2026.", "")}},
		{"ccd-focus-parquet", []connectors.TestLine{connected, line(connectors.TestPassed, "Found a FOCUS export with 1 month: October 2026.", "")}},
		{"ccd-cur2", []connectors.TestLine{connected, line(connectors.TestPassed, "Found a CUR 2.0 export with 1 month: October 2026.", ""), noEffective}},
		{"ccd-legacy", []connectors.TestLine{connected, line(connectors.TestPassed, "Found a Cost and Usage Report with 2 months: September 2026 to October 2026.", ""), noEffective}},
		{"ccd-zip", []connectors.TestLine{connected, line(connectors.TestFailed, "The Cost and Usage Report uses ZIP files.", fixFOCUS)}},
		{"ccd-athena", []connectors.TestLine{connected, line(connectors.TestFailed, "The Cost and Usage Report uses the Parquet form for Athena.", fixFOCUS)}},
		{"ccd-new", []connectors.TestLine{connected, line(connectors.TestFailed, "The export makes new files at each update.", "Edit the export and select Overwrite existing data export file.")}},
		{"ccd-later", []connectors.TestLine{connected, line(connectors.TestWarning, "No export files yet. AWS writes the first files up to 24 hours after you create the export.", "")}},
	}
	for _, tc := range cases {
		t.Run(tc.export, func(t *testing.T) {
			c, _, _ := setup(t)
			wantLines(t, runTest(t, c, connection(t, tc.export, nil)), tc.want...)
		})
	}
}

func TestTestOfUnknownColumns(t *testing.T) {
	c, s, _ := setup(t)
	key := "billing/ccd-focus/metadata/BILLING_PERIOD=2026-10/ccd-focus-Manifest.json"
	s.SetObject(key, []byte(`{"dataFiles":[],"columns":[{"name":"cost","type":"string"}]}`), fakes.S3Modified)
	wantLines(t, runTest(t, c, connection(t, "ccd-focus", nil)), connected,
		line(connectors.TestFailed, "The files are not a FOCUS export or a Cost and Usage Report.", "Create a FOCUS export. Select How to create the export, then do the steps."))
}

func TestTestOfTheFields(t *testing.T) {
	c, s, _ := setup(t)
	conn := connection(t, "", map[string]any{"bucket": ""})
	wantLines(t, runTest(t, c, conn),
		connectors.TestLine{State: connectors.TestFailed, Text: "Add the bucket of the export.", Fix: "Type the name of the bucket.", Field: "bucket"},
		connectors.TestLine{State: connectors.TestFailed, Text: "Add the name of the export.", Fix: "Type the name of the export.", Field: "export"})
	conn = connection(t, "ccd-focus", nil)
	conn.Secret = ""
	wantLines(t, runTest(t, c, conn), connectors.TestLine{State: connectors.TestFailed, Text: "Add the secret access key.", Fix: "Store the secret access key, then test again.", Field: "secret"})
	if n := len(s.Requests()); n != 0 {
		t.Fatalf("the test sent %d requests", n)
	}
}

func TestTestOfTheBucket(t *testing.T) {
	c, s, _ := setup(t)
	s.FailAll(&fakes.S3Failure{Status: 403, Code: "AccessDenied"})
	wantLines(t, runTest(t, c, connection(t, "ccd-focus", nil)),
		line(connectors.TestFailed, "AWS refused the list of s3://my-billing/billing/ccd-focus/ (403).", "Give this identity the read policy. Select Show the policy, then apply it."))
}

func TestTestSendsOnlyAllowedOperations(t *testing.T) {
	c, s, _ := setup(t)
	runTest(t, c, connection(t, "ccd-focus", nil))
	mustFetch(t, c, connection(t, "ccd-focus", nil), nil)
	want := map[string]bool{}
	for _, op := range c.AllowedOperations() {
		want[op.Method+" "+op.Path] = true
	}
	got := s.Operations()
	if len(got) != len(want) {
		t.Fatalf("operations %v, want %v", got, want)
	}
	for op := range got {
		if !want[op] {
			t.Fatalf("operations %v, want %v", got, want)
		}
	}
}

func TestProfileSignIn(t *testing.T) {
	config := strings.Join([]string{
		"[default]", "region = eu-central-1",
		"[profile prod]", "region = eu-west-1", "endpoint_url = http://127.0.0.1:1",
		"[profile broken]", "credential_process = /nonexistent/ccd-test-command --marker SECRETOUTPUT",
		"[profile sso]", "sso_session = corp", "sso_account_id = 111122223333", "sso_role_name = Billing",
		"[sso-session corp]", "sso_start_url = https://corp.awsapps.com/start", "sso_region = us-east-1",
		"[profile nokeys]", "region = us-east-1",
	}, "\n")
	credentials := strings.Join([]string{
		"[default]", "aws_access_key_id = AKIDDEFAULT", "aws_secret_access_key = " + secretMarker,
		"[prod]", "aws_access_key_id = AKIDPROD", "aws_secret_access_key = " + secretMarker,
	}, "\n")
	signIn := func(t *testing.T, profile string) (*Connector, *fakes.S3, []connectors.TestLine) {
		c, s, _ := setup(t)
		fakes.AWSHome(t, config, credentials)
		// The key variables and AWS_PROFILE do not change the connection.
		t.Setenv("AWS_ACCESS_KEY_ID", "AKIDENVIRONMENT")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "environment")
		t.Setenv("AWS_PROFILE", "prod")
		conn := connection(t, "ccd-focus", map[string]any{"auth": "profile", "profile": profile, "access_key_id": ""})
		conn.Secret = ""
		return c, s, runTest(t, c, conn)
	}
	t.Run("named profile", func(t *testing.T) {
		_, s, lines := signIn(t, "default")
		if lines[0] != connected {
			t.Fatalf("lines %+v", lines)
		}
		for _, r := range s.Requests() {
			if !strings.Contains(r.Authorization, "Credential=AKIDDEFAULT/") || !strings.Contains(r.Authorization, "/us-east-1/s3/") {
				t.Fatalf("the request does not use the profile and the region of the field: %s", r.Authorization)
			}
		}
	})
	cases := []struct{ profile, text, fix string }{
		{"dev", "No AWS profile with the name dev.", "Use one of these profiles: broken, default, nokeys, prod, sso."},
		{"sso", "The AWS sign-in of the profile sso expired.", "Run aws sso login --profile sso. Then test again."},
		{"broken", "The credential_process command of the profile broken failed.", "Run the command in a terminal to see the error."},
		{"nokeys", "The profile nokeys has no credentials.", "Run aws configure --profile nokeys, or use an access key."},
	}
	for _, tc := range cases {
		t.Run(tc.profile, func(t *testing.T) {
			_, s, lines := signIn(t, tc.profile)
			wantLines(t, lines, line(connectors.TestFailed, tc.text, tc.fix))
			if len(s.Requests()) != 0 {
				t.Fatal("the fake got a request")
			}
		})
	}
}

func TestTestWarnsOfAnotherConnectionOfTheSameExport(t *testing.T) {
	c, _, _ := setup(t)
	conn := connection(t, "ccd-later", nil)
	conn.Others = func(context.Context) ([]connectors.Other, error) {
		return []connectors.Other{
			{ID: "c2", Connector: ID, Name: "Other prefix", Config: connection(t, "ccd-later", map[string]any{"prefix": "other"}).Config},
			{ID: "c3", Connector: ID, Name: "AWS billing 2", Config: connection(t, "ccd-later", map[string]any{"region": "eu-west-1", "auth": "profile"}).Config},
		}, nil
	}
	wantLines(t, runTest(t, c, conn), connected,
		line(connectors.TestWarning, "No export files yet. AWS writes the first files up to 24 hours after you create the export.", ""),
		line(connectors.TestWarning, "Another connection reads the same export: AWS billing 2.", "Delete one of the two connections."))
}

func TestFetchShowsTheFileItReads(t *testing.T) {
	c, _, _ := setup(t)
	var messages []string
	_, err := c.Fetch(context.Background(), connection(t, "ccd-focus", nil), connectors.FetchRequest{
		To: now, Dir: t.TempDir(), Progress: func(m string) { messages = append(messages, m) },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Reading AWS billing export: August 2026, file 1 of 1",
		"Reading AWS billing export: September 2026, file 1 of 2",
		"Reading AWS billing export: September 2026, file 2 of 2",
		"Reading AWS billing export: October 2026, file 1 of 2",
		"Reading AWS billing export: October 2026, file 2 of 2",
	}
	if !slices.Equal(messages, want) {
		t.Fatalf("got %q", messages)
	}
}
