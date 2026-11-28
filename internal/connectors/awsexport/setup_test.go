package awsexport

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
)

func TestSetupSteps(t *testing.T) {
	command := "aws iam put-user-policy --user-name USER --policy-name ccd-billing-read --policy-document file://aws-read-policy.json"
	steps := func(export, location string) []connectors.SetupStep {
		return []connectors.SetupStep{
			{Text: "Sign in to the management account of your AWS organization. Only an export in this account has the cost of all accounts."},
			{Text: "Open Billing and Cost Management, then Data Exports. Select Create export."},
			{Text: "Select the export type Standard data export. Type the export name " + export + ". A new export name can have only letters, digits, - and _, up to 128 characters."},
			{Text: "Select the table FOCUS 1.2 with AWS columns."},
			{Text: "Select the file versioning Overwrite existing data export file and the file format Parquet."},
			{Text: location + " If the console asks to change the bucket policy, accept. AWS needs this policy to write the files."},
			{Text: "Select Create. AWS writes the first files in up to 24 hours."},
			{Text: "Give the identity of the tool the read policy in aws-read-policy.json. For an IAM user, use this command:", Copy: command},
			{Text: "Test the connection."},
		}
	}
	cases := []struct {
		name   string
		config map[string]any
		steps  []connectors.SetupStep
		bucket string
		path   string
	}{
		{"values", map[string]any{"bucket": "my-billing", "prefix": "billing", "export": "ccd-focus", "region": "us-east-1"},
			steps("ccd-focus", "Select the S3 bucket my-billing in us-east-1, and type the S3 path prefix billing."), "my-billing", "billing/ccd-focus/"},
		{"placeholders", map[string]any{"region": "eu-west-1"},
			steps("EXPORT", "Select the S3 bucket BUCKET in eu-west-1, and leave the S3 path prefix empty."), "BUCKET", "EXPORT/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.config)
			if err != nil {
				t.Fatal(err)
			}
			got := New(slogDiscard()).Setup(b, time.Now())
			if len(got.Steps) != len(tc.steps) {
				t.Fatalf("steps %+v", got.Steps)
			}
			for i := range got.Steps {
				if got.Steps[i] != tc.steps[i] {
					t.Errorf("step %d\n got %+v\nwant %+v", i+1, got.Steps[i], tc.steps[i])
				}
			}
			want := strings.NewReplacer("BUCKET", tc.bucket, "EXPORT_PATH", tc.path).Replace(policyTemplate)
			if len(got.Files) != 1 || got.Files[0].Name != "aws-read-policy.json" || got.Files[0].Text != want {
				t.Fatalf("files %+v", got.Files)
			}
		})
	}
}

func TestCheckOfTheFields(t *testing.T) {
	c := New(slogDiscard())
	cases := []struct {
		config map[string]any
		field  string
	}{
		{map[string]any{"bucket": "My_Billing"}, "bucket"},
		{map[string]any{"bucket": "ab"}, "bucket"},
		{map[string]any{"prefix": "/billing"}, "prefix"},
		{map[string]any{"prefix": "billing/"}, "prefix"},
		{map[string]any{"prefix": "a//b"}, "prefix"},
		{map[string]any{"prefix": "a/../b"}, "prefix"},
		{map[string]any{"prefix": ".."}, "prefix"},
		{map[string]any{"prefix": "../evil"}, "prefix"},
		{map[string]any{"prefix": "./x"}, "prefix"},
		{map[string]any{"prefix": "x/."}, "prefix"},
		{map[string]any{"prefix": "%2E%2E"}, "prefix"},
		{map[string]any{"prefix": "a b"}, "prefix"},
		{map[string]any{"export": "a/b"}, "export"},
		{map[string]any{"export": `a"b`}, "export"},
		{map[string]any{"export": `a\b`}, "export"},
		{map[string]any{"export": "a?b"}, "export"},
		{map[string]any{"export": "a b"}, "export"},
		{map[string]any{"export": ".."}, "export"},
		{map[string]any{"region": "Europe"}, "region"},
		{map[string]any{"auth": "profile", "profile": " "}, "profile"},
	}
	for _, tc := range cases {
		cfg := DefaultConfig()
		b, _ := json.Marshal(cfg)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		for k, v := range tc.config {
			m[k] = v
		}
		b, _ = json.Marshal(m)
		errs := c.Check(b)
		if len(errs) != 1 || errs[0].Field != tc.field {
			t.Errorf("%v: errors %+v", tc.config, errs)
		}
	}
	if errs := c.Check(json.RawMessage(`{"export": "ccd_focus-1.0!*'()"}`)); len(errs) != 0 {
		t.Fatalf("an export name with all the AWS characters: %+v", errs)
	}
	if errs := c.Check(json.RawMessage(`{"prefix": "a.b/..c/ccd_focus-1.0!*'()"}`)); len(errs) != 0 {
		t.Fatalf("a prefix with all the AWS characters: %+v", errs)
	}
	b, _ := json.Marshal(map[string]any{"bucket": "my.billing", "prefix": "billing/aws", "export": "ccd-focus"})
	if errs := c.Check(b); len(errs) != 0 {
		t.Fatalf("a valid config: %+v", errs)
	}
	// A save accepts an empty bucket and an empty export. The test names them.
	if errs := c.Check(json.RawMessage(`{}`)); len(errs) != 0 {
		t.Fatalf("the default config: %+v", errs)
	}
	if got := c.Target(b); got != "s3://my.billing/billing/aws/ccd-focus" {
		t.Fatalf("target %s", got)
	}
	if e := c.CheckSecret(""); e == nil {
		t.Fatal("an empty secret must fail")
	}
}
